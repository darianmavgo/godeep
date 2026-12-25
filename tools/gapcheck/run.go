package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"godeep/apps/gomium"
	"godeep/tools/webref"
)

const viewW, viewH = 800, 600

// extra is added to the time that each page gets in Gomium.
var extra time.Duration

// page is one page with many questions. A script in it leaves the answers, by
// the names of the questions, as JSON in the global __done.
type page struct {
	ID    string // also its address
	HTML  string
	File  bool // it is a file of Chromium's, and HTML only says which version of it
	Limit time.Duration
}

type answers = map[string]string

// outcome is what a browser made of a page.
type outcome struct {
	Answers answers `json:"answers,omitempty"`
	Broken  string  `json:"broken,omitempty"` // why there are none: crash, hang, late
	MS      int64   `json:"ms"`
}

const isDone = `typeof __done === "string" ? __done : ""`

// server serves pages to this computer alone, and what of Chromium's files
// they ask for below /blink/.
type server struct {
	base  string
	l     net.Listener
	blink string // the folder web_tests

	mu    sync.Mutex
	pages map[string]page
}

func newServer(port int, blink string) (*server, error) {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	s := &server{l: l, base: fmt.Sprintf("http://localhost:%d/", l.Addr().(*net.TCPAddr).Port), blink: blink, pages: map[string]page{}}
	go func() { _ = http.Serve(l, s) }()
	return s, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	w.Header().Set("Cache-Control", "no-store")
	if rest, ok := strings.CutPrefix(name, "blink/"); ok {
		s.serveBlink(w, r, rest)
		return
	}
	s.mu.Lock()
	p, ok := s.pages[name]
	s.mu.Unlock()
	if !ok { // the Web Platform Tests name each other from the root
		s.serveBlink(w, r, wpt+name)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, p.HTML)
}

func (s *server) add(pages []page) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range pages {
		if !p.File {
			s.pages[p.ID] = p
		}
	}
}

// each hands pages to n workers, which start returns a function of.
func each(pages []page, n int, start func() (run func(page) outcome, stop func())) map[string]outcome {
	out := map[string]outcome{}
	queue := make(chan page)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range min(n, max(1, len(pages))) {
		wg.Go(func() {
			run, stop := start()
			defer stop()
			for p := range queue {
				begun := time.Now()
				o := run(p)
				o.MS = time.Since(begun).Milliseconds()
				mu.Lock()
				out[p.ID] = o
				mu.Unlock()
			}
		})
	}
	for _, p := range pages {
		queue <- p
	}
	close(queue)
	wg.Wait()
	return out
}

func inChromium(s *server, t *webref.Tabs, pages []page, n int) map[string]outcome {
	return each(pages, n, func() (func(page) outcome, func()) {
		return func(p page) (o outcome) {
			tab, err := t.Open(s.base+p.ID, viewW, viewH)
			if err != nil {
				return outcome{Broken: err.Error()}
			}
			defer tab.Close()
			wait := 5 * time.Millisecond
			for end := time.Now().Add(p.Limit); time.Now().Before(end); time.Sleep(wait) {
				if v := tab.Eval(isDone); v != "" {
					if err := json.Unmarshal([]byte(v), &o.Answers); err != nil {
						o.Broken = err.Error()
					}
					return o
				}
				wait = min(2*wait, 100*time.Millisecond)
			}
			return outcome{Broken: "late"}
		}, func() {}
	})
}

type job struct {
	URL   string
	Limit time.Duration
}

// inGomium runs pages in n processes: one that hangs or crashes costs only its
// page.
func inGomium(s *server, pages []page, n int) map[string]outcome {
	return each(pages, n, func() (func(page) outcome, func()) {
		var w *child
		ran := 0
		return func(p page) outcome {
			if ran++; w == nil || ran%50 == 0 {
				w.stop()
				w = newChild()
			}
			o, ok := w.run(job{s.base + p.ID, p.Limit + extra})
			if !ok {
				w = nil
			}
			return o
		}, func() { w.stop() }
	})
}

type child struct {
	cmd   *exec.Cmd
	in    *json.Encoder
	lines chan string
	errs  *tail
}

func newChild() *child {
	cmd := exec.Command(os.Args[0], "-worker")
	cmd.Env = append(os.Environ(), "GOMAXPROCS=2", "GOMEMLIMIT=1200MiB",
		"HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9") // there is nothing there: only this computer is reached
	c := &child{cmd: cmd, lines: make(chan string, 1), errs: &tail{}}
	cmd.Stderr = c.errs
	in, err := cmd.StdinPipe()
	check(err)
	out, err := cmd.StdoutPipe()
	check(err)
	check(cmd.Start())
	c.in = json.NewEncoder(in)
	go func() {
		defer close(c.lines)
		r := bufio.NewReaderSize(out, 1<<16)
		for {
			l, err := r.ReadString('\n')
			if v, ok := strings.CutPrefix(l, "RESULT "); ok {
				c.lines <- v
			}
			if err != nil {
				return
			}
		}
	}()
	return c
}

func (c *child) stop() {
	if c != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

func (c *child) run(j job) (o outcome, ok bool) {
	if c.in.Encode(j) == nil {
		select {
		case l, more := <-c.lines:
			if more && json.Unmarshal([]byte(l), &o) == nil {
				return o, true
			}
		case <-time.After(j.Limit + 5*time.Second):
			c.stop()
			return outcome{Broken: "hang"}, false
		}
	}
	c.stop()
	return outcome{Broken: "crash: " + c.errs.first()}, false
}

// worker opens the pages that come on its input in Gomium.
func worker() {
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var j job
		check(json.Unmarshal(in.Bytes(), &j))
		b, _ := json.Marshal(ask(j))
		fmt.Printf("\nRESULT %s\n", b)
	}
}

func ask(j job) (o outcome) {
	ctx, cancel := context.WithTimeout(context.Background(), j.Limit)
	defer cancel()
	s, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: viewW, Height: viewH, Scale: 1, Settle: time.Millisecond, AsyncImages: true, Motion: true, NoDB: true, Mode: "chromium162"}, gomium.WebTermEnv{})
	check(err)
	defer s.Close()
	if err := s.Open(ctx, j.URL, true); err != nil {
		return outcome{Broken: err.Error()}
	}
	for ctx.Err() == nil {
		if v, err := s.Eval(isDone); err == nil && v != "" {
			var quoted string
			if json.Unmarshal([]byte(v), &quoted) == nil {
				v = quoted
			}
			if v == "" {
				s.Tick(ctx, 20*time.Millisecond)
				continue
			}
			if err := json.Unmarshal([]byte(v), &o.Answers); err != nil {
				o.Broken = err.Error()
			}
			return o
		}
		s.Tick(ctx, 20*time.Millisecond)
	}
	return outcome{Broken: "late"}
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
	for _, mark := range []string{"panic:", "fatal error:"} {
		if i := strings.Index(s, mark); i >= 0 {
			return s[i:min(len(s), i+1500)]
		}
	}
	return s[max(0, len(s)-500):]
}

// kept is Chromium's answers of earlier runs, which stay right as long as the
// page and the browser are the same.
type kept struct{ dir string }

func (k kept) file(p page) string {
	return filepath.Join(k.dir, hash(webref.ChromiumVersion+p.HTML+p.ID)+".json")
}

func (k kept) get(p page) (o outcome, ok bool) {
	b, err := os.ReadFile(k.file(p))
	return o, err == nil && json.Unmarshal(b, &o) == nil
}

func (k kept) put(p page, o outcome) {
	b, err := json.Marshal(o)
	check(err)
	check(os.MkdirAll(k.dir, 0o755))
	check(os.WriteFile(k.file(p), b, 0o644))
}
