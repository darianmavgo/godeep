package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/apps/gomium/gomiumgio"
	"godeep/board/computer"
	"godeep/pkg/panel"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

const viewW, viewH = 800, 600

// result is what came of a test in one browser.
type result struct {
	URL     string    `json:"url"`
	Status  int       `json:"status"` // of the harness: 0 is OK, 2 a timeout, -1 that it never ended
	Message string    `json:"message,omitempty"`
	Tests   []subtest `json:"tests"`
	Crash   string    `json:"crash,omitempty"`
	MS      int64     `json:"ms"`
}

type subtest struct {
	Name    string `json:"name"`
	Status  int    `json:"status"` // 0 is a pass
	Message string `json:"message,omitempty"`
}

func (t test) limit() time.Duration {
	if t.Long {
		return 30 * time.Second
	}
	return 12 * time.Second
}

func (t test) address() string { return address(t.URL) }

// address is where the suite's server has url, as its own runner finds it.
func address(url string) string {
	file, _, _ := strings.Cut(url, "?")
	switch {
	case strings.Contains(file, ".h2."):
		return "https://web-platform.test:9000" + url
	case strings.Contains(file, ".https.") || strings.Contains(file, ".serviceworker."):
		return "https://web-platform.test:8443" + url
	}
	return "http://web-platform.test:8000" + url
}

// browser is Gomium's window without a screen, in the mode that is to be as Chromium.
type browser struct {
	win    *gomiumgio.Window
	router input.Router
	ops    op.Ops
	size   image.Point
	seen   image.Point // the viewport that size was last corrected for
}

func openGomium(target string) *browser {
	local := net.Dialer{Timeout: 5 * time.Second}
	jar := cookies.NewCookieJar()
	f := &fetch.Fetcher{
		Cookies: jar, UserAgent: fetch.ResolveUserAgent("chrome"),
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if !strings.HasSuffix(host, "web-platform.test") || strings.HasPrefix(host, "nonexistent.") {
				if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
					return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
				}
				return local.DialContext(ctx, network, addr)
			}
			return local.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		},
	}
	f.SetMode(mode.Chromium().On(mode.Computer{Memory: computer.Memory(), System: computer.SystemVersion()}))
	th := panel.Theme(color.NRGBA{R: 0x2b, G: 0x2d, B: 0x31, A: 255}, color.NRGBA{G: 0xbc, B: 0xd7, A: 255}, color.NRGBA{G: 0xbc, B: 0xd7, A: 255}, nil, nil)
	b := &browser{size: image.Pt(viewW, viewH+80)}
	b.win = gomiumgio.New(th, gomiumgio.Options{
		FreeSound:   true,
		Fetcher:     f,
		AllowPopups: true,
		Close:       func() {},
	}, target)
	return b
}

// step draws a frame, and waits until the window wants the next one, but not
// longer than most.
func (b *browser) step(most time.Duration) {
	now := time.Now()
	b.router.WakeupTime()
	b.ops.Reset()
	b.win.Frame(layout.Context{Ops: &b.ops, Now: now, Source: b.router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(b.size)})
	b.router.Frame(&b.ops)
	wait := most
	if at, ok := b.router.WakeupTime(); ok {
		wait = min(most, time.Until(at))
	}
	// A screen has 60 frames a second.
	wait = max(wait, time.Until(now.Add(time.Second/60)))
	select {
	case <-b.win.Wake():
		time.Sleep(time.Until(now.Add(time.Second / 60)))
	case <-time.After(wait):
	}
}

// page is the test's page, which nobody else uses until the next step.
func (b *browser) page() *content.Page {
	p := b.win.Tab(0).WebPage()
	if p != nil {
		if w, h, _, _ := p.Viewport(); w > 0 && h > 0 && b.win.Tabs() == 1 && b.seen != image.Pt(int(w), int(h)) {
			// Once: a window that is being resized lays its page out a moment later.
			b.seen = image.Pt(int(w), int(h))
			b.size = b.size.Add(image.Pt(viewW-int(w), viewH-int(h)))
		}
	}
	return p
}

func eval(p *content.Page, src string) string {
	if p.Runtime == nil {
		return ""
	}
	v, err := p.Runtime.EvalAny(src)
	if err != nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func runGomium(t test) (r result) {
	r = result{URL: t.URL, Status: -1}
	begun := time.Now()
	defer func() { r.MS = time.Since(begun).Milliseconds() }()
	if t.Ref != "" {
		got, err := gomiumPicture(t.address(), t.limit())
		if err != nil {
			r.Message = err.Error()
			return r
		}
		want, err := gomiumPicture(address(t.Ref), t.limit())
		if err != nil {
			r.Message = "reference: " + err.Error()
			return r
		}
		return t.judge(r, got, want)
	}
	b := openGomium(t.address())
	defer b.win.Closed()
	for end := begun.Add(t.limit()); time.Now().Before(end); {
		b.step(100 * time.Millisecond)
		p := b.page()
		if p == nil {
			continue
		}
		if s := eval(p, `typeof __wptrun === "string" ? __wptrun : ""`); s != "" {
			if json.Unmarshal([]byte(s), &r); r.Status >= 0 {
				return r
			}
		}
	}
	if len(r.Tests) == 0 {
		r.Message = "nothing was reported"
		if p := b.page(); p != nil {
			for _, c := range p.Console {
				if c.Level == "error" {
					r.Message = c.Text[:min(300, len(c.Text))]
					break
				}
			}
		} else if err := b.win.Err(); err != nil {
			r.Message = err.Error()
		}
	}
	return r
}

// gomiumPicture is what the window shows at address when it is ready.
func gomiumPicture(address string, limit time.Duration) (*image.NRGBA, error) {
	b := openGomium(address)
	defer b.win.Closed()
	quiet := 0
	for end := time.Now().Add(limit); time.Now().Before(end); {
		b.step(50 * time.Millisecond)
		p := b.page()
		if p == nil || b.win.Loading() || p.Doc == nil {
			continue
		}
		waits := false
		for _, n := range p.Doc.Children {
			for _, c := range strings.Fields(n.Get("class")) {
				waits = waits || c == "reftest-wait"
			}
		}
		if eval(p, `document.readyState === "complete" && document.fonts.status !== "loading" ? "yes" : ""`) == "" && p.Runtime != nil {
			waits = true
		}
		if quiet++; waits {
			quiet = 0
		} else if quiet >= 8 {
			img := image.NewNRGBA(image.Rect(0, 0, viewW, viewH))
			_, _, _, y := p.Viewport()
			img.Rect = img.Rect.Add(image.Pt(0, int(y)))
			p.RenderViewport(img, 1, nil)
			img.Rect = image.Rect(0, 0, viewW, viewH)
			return img, nil
		}
	}
	return nil, fmt.Errorf("not ready after %v", limit)
}

// worker runs the tests that come on its input.
func worker() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var t test
		if err := json.Unmarshal(in.Bytes(), &t); err != nil {
			panic(err)
		}
		out, _ := json.Marshal(runGomium(t))
		fmt.Printf("\nRESULT %s\n", out)
	}
}

// gomiumAll runs tests in n processes: one that hangs or crashes costs only
// itself.
func gomiumAll(tests []test, n int, done func(result)) {
	queue := make(chan test)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			var w *child
			defer func() { w.stop() }()
			ran := 0
			for t := range queue {
				if ran++; w == nil || ran%40 == 0 {
					w.stop()
					w = newChild()
				}
				r, ok := w.run(t)
				if !ok {
					w = nil
				}
				done(r)
			}
		})
	}
	for _, t := range tests {
		queue <- t
	}
	close(queue)
	wg.Wait()
}

type child struct {
	cmd   *exec.Cmd
	in    *json.Encoder
	lines chan string
	errs  *tail
}

func newChild() *child {
	cmd := exec.Command(os.Args[0], "-worker")
	cmd.Env = append(os.Environ(), "GOMAXPROCS=2", "GOMEMLIMIT=1500MiB")
	c := &child{cmd: cmd, lines: make(chan string, 16), errs: &tail{}}
	cmd.Stderr = c.errs
	in, err := cmd.StdinPipe()
	if err != nil {
		panic(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		panic(err)
	}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	c.in = json.NewEncoder(in)
	go func() {
		s := bufio.NewScanner(out)
		s.Buffer(nil, 64<<20)
		for s.Scan() {
			if l, ok := strings.CutPrefix(s.Text(), "RESULT "); ok {
				c.lines <- l
			}
		}
		close(c.lines)
	}()
	return c
}

func (c *child) stop() {
	if c != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

func (c *child) run(t test) (r result, ok bool) {
	r = result{URL: t.URL, Status: -1}
	most := t.limit() + 8*time.Second
	if t.Ref != "" {
		most += t.limit()
	}
	if c.in.Encode(t) == nil {
		select {
		case l, more := <-c.lines:
			if more && json.Unmarshal([]byte(l), &r) == nil {
				return r, true
			}
			c.stop()
			r.Crash = "crash: " + c.errs.first()
			return r, false
		case <-time.After(most):
			r.MS = most.Milliseconds()
			r.Crash = "hang"
			c.stop()
			return r, false
		}
	}
	c.stop()
	r.Crash = "crash: " + c.errs.first()
	return r, false
}

// tail keeps what a worker says as it dies.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.buf) < 1<<20 {
		t.buf = append(t.buf, b...)
	}
	return len(b), nil
}

func (t *tail) first() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := string(t.buf)
	for _, mark := range []string{"panic:", "fatal error:", "runtime:"} {
		if i := strings.Index(s, mark); i >= 0 {
			return s[i:min(len(s), i+1200)]
		}
	}
	return s[max(0, len(s)-600):]
}
