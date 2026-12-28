package parity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"godeep/pkg/web/content"
	"godeep/pkg/web/devtools"
	"godeep/pkg/web/fetch"
)

// wire is a connection to Chromium: each test has one, and its sessions end with it.
type wire struct {
	conn *websocket.Conn
	stop context.CancelFunc
	ctx  context.Context
}

func (w *wire) send(m []byte) {
	if err := w.conn.Write(w.ctx, websocket.MessageText, m); err != nil {
		log.Printf("Chromium: %v", err)
	}
}
func (w *wire) tick()  {}
func (w *wire) close() { w.stop(); _ = w.conn.CloseNow() }

// chromium starts one without a window and with a new profile, and again after 100 tests.
func chromium(t *testing.T) func(func([]byte)) (inspected, error) {
	program := os.Getenv("DEVTOOLS_CHROME")
	if program == "" {
		t.Fatal("DEVTOOLS_CHROME isn't set")
	}
	var cmd *exec.Cmd
	var at string
	used, kept := 0, ""
	end := func() {
		if cmd != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			cmd = nil
			for wait := 50 * time.Millisecond; wait < 2*time.Second && os.RemoveAll(kept) != nil; wait *= 2 {
				time.Sleep(wait) // its other processes end a little later
			}
		}
	}
	t.Cleanup(end)
	start := func() error {
		end()
		profile, err := os.MkdirTemp("", "devtools-parity")
		if err != nil {
			return err
		}
		kept = profile
		cmd = exec.Command(program, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile, "--no-first-run",
			"--no-default-browser-check", "--ignore-certificate-errors", "--mute-audio", "--hide-scrollbars", "--force-device-scale-factor=1",
			"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-popup-blocking", "--window-size=800,600",
			"--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", "--disable-background-timer-throttling",
			"--host-resolver-rules=MAP *.test 127.0.0.1", "about:blank")
		if err := cmd.Start(); err != nil {
			cmd = nil
			return err
		}
		for wait := 100 * time.Millisecond; wait < 10*time.Second; wait *= 2 {
			time.Sleep(wait)
			if b, _ := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); len(b) > 0 {
				l := strings.Fields(string(b))
				at, used = "ws://127.0.0.1:"+l[0]+l[1], 0
				return nil
			}
		}
		return fmt.Errorf("Chromium doesn't answer")
	}
	return func(hear func([]byte)) (inspected, error) {
		for try := 0; ; try++ {
			if cmd == nil || used >= 100 {
				if err := start(); err != nil {
					return nil, err
				}
			}
			ctx, stop := context.WithCancel(t.Context())
			conn, _, err := websocket.Dial(ctx, at, nil)
			if err != nil { // it crashed in the last test
				stop()
				if end(); try > 1 {
					return nil, err
				}
				continue
			}
			used++
			conn.SetReadLimit(256 << 20)
			go func() {
				for {
					_, b, err := conn.Read(ctx)
					if err != nil {
						return
					}
					hear(b)
				}
			}()
			return &wire{conn: conn, stop: stop, ctx: ctx}, nil
		}
	}
}

// gomium has Gomium's tabs of a test. It answers the few commands that Chromium's
// browser has for tabs, as nothing else has them yet: what is measured are the
// sessions with tabs.
type gomium struct {
	t        *testing.T
	fetcher  *fetch.Fetcher
	bus      *content.BroadcastBus
	hear     func([]byte)
	tabs     map[string]*tab
	sessions map[string]*devtools.Session

	mu     sync.Mutex
	within map[string]*devtools.Session // the connection of a session that Gomium itself began
	last   int
}

func newGomium(t *testing.T, hear func([]byte)) *gomium {
	return &gomium{t: t, fetcher: fetcher(t), bus: content.NewBroadcastBus(), hear: hear, tabs: map[string]*tab{}, sessions: map[string]*devtools.Session{}, within: map[string]*devtools.Session{}}
}

func (g *gomium) tick() {}

func (g *gomium) close() {
	for _, s := range g.sessions {
		s.Close()
	}
	for _, b := range g.tabs {
		b.stop()
		b.loads.Wait()
		<-b.done
		b.answer(b.page)
		for _, p := range []*content.Page{b.next, b.page} {
			if p != nil {
				_ = p.Close()
			}
		}
	}
}

func (g *gomium) send(b []byte) {
	var m struct {
		ID      int64           `json:"id"`
		Session string          `json:"sessionId"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		g.t.Error(err)
		return
	}
	var in struct {
		TargetID  string  `json:"targetId"`
		SessionID string  `json:"sessionId"`
		URL       string  `json:"url"`
		HTML      string  `json:"html"`
		Width     float64 `json:"width"`
		Height    float64 `json:"height"`
	}
	_ = json.Unmarshal(m.Params, &in)
	answer := func(key string, v any) {
		b, err := json.Marshal(map[string]any{"id": m.ID, key: v})
		if err != nil {
			g.t.Error(err)
		}
		g.hear(b)
	}
	none := struct{}{}
	if m.Method == "Target.detachFromTarget" && in.SessionID != "" {
		if s := g.sessions[in.SessionID]; s != nil {
			s.Close()
			delete(g.sessions, in.SessionID)
		}
		answer("result", none)
		return
	}
	if m.Session != "" {
		s := g.sessions[m.Session]
		if s != nil {
			// It is the first of its connection, whose messages name none.
			var all map[string]json.RawMessage
			_ = json.Unmarshal(b, &all)
			delete(all, "sessionId")
			b, _ = json.Marshal(all)
		} else {
			g.mu.Lock()
			s = g.within[m.Session]
			g.mu.Unlock()
		}
		if s == nil {
			answer("error", &devtools.Error{Code: -32001, Message: "Session with given id not found."})
			return
		}
		s.Receive(b)
		return
	}
	b0 := g.tabs[in.TargetID]
	switch g.last++; m.Method {
	case "Target.createBrowserContext":
		answer("result", map[string]any{"browserContextId": fmt.Sprint("context", g.last)})
	case "Target.createTarget":
		ctx, stop := context.WithCancel(g.t.Context())
		id := fmt.Sprintf("%032X", g.last)
		b := &tab{g: g, id: id, ctx: ctx, stop: stop, width: 800, height: 600, done: make(chan struct{})}
		if in.Width > 0 && in.Height > 0 {
			b.width, b.height = in.Width, in.Height
		}
		g.tabs[id] = b
		go b.run()
		b.open("about:blank", func() { answer("result", map[string]any{"targetId": id}) })
	case "Target.attachToTarget":
		if b0 == nil {
			answer("error", &devtools.Error{Code: -32602, Message: "No target with given id found"})
			return
		}
		id := fmt.Sprintf("%032X", g.last)
		var s *devtools.Session
		s = devtools.NewSession(b0, func(b []byte) {
			var m struct {
				Session string `json:"sessionId"`
				Method  string `json:"method"`
				Params  struct {
					Session string `json:"sessionId"`
				} `json:"params"`
			}
			_ = json.Unmarshal(b, &m)
			if m.Method == "Target.attachedToTarget" {
				g.mu.Lock()
				g.within[m.Params.Session] = s
				g.mu.Unlock()
			}
			if m.Session == "" {
				// The message is an object with something in it.
				b = []byte(`{"sessionId":"` + id + `",` + string(b[1:]))
			}
			g.hear(b)
		})
		g.sessions[id] = s
		b0.mu.Lock()
		b0.sessions = append(b0.sessions, s)
		b0.mu.Unlock()
		answer("result", map[string]any{"sessionId": id})
	case "Parity.navigate":
		if u, err := url.Parse(in.URL); err == nil && u.Host+u.Path != "" { // without .. in it, as Chromium asks for it
			in.URL = fetch.Resolve(u, u).String()
		}
		// The commands before it come first, unless a script has stopped the page they wait for.
		var once sync.Once
		open := func() { once.Do(func() { b0.open(in.URL, func() { answer("result", none) }) }) }
		b0.Do(func(*content.Page) { open() })
		time.AfterFunc(2*time.Second, open)
	case "Parity.write":
		b0.Do(func(p *content.Page) {
			text, _ := json.Marshal(in.HTML)
			if err := p.EnsureJS(); err != nil {
				g.t.Logf("write: %v", err)
				return
			}
			if err := p.Runtime.Eval("document.write("+string(text)+"); document.close()", "parity"); err != nil {
				g.t.Logf("write: %v", err)
			}
			b0.whole, b0.wrote = func() { answer("result", none) }, strings.Contains(in.HTML, "src=")
		})
	default:
		answer("error", &devtools.Error{Code: -32601, Message: "'" + m.Method + "' wasn't found"})
	}
}

// tab is a tab without a window. As in the browser its page has a goroutine of its own,
// so that a script can stop there, and the next page loads on another one, which has
// the sessions go over to it before its first script runs (gomiumgio's toolsBegin).
type tab struct {
	g             *gomium
	id            string
	ctx           context.Context
	stop          context.CancelFunc
	width, height float64
	watch         fetch.Watch
	done          chan struct{} // the goroutine of the page has ended
	device        atomic.Pointer[content.Emulation]
	at            atomic.Value // the address of the page that has the sessions, a string

	// Of the goroutine of the page.
	page  *content.Page
	whole func() // to call when the page has loaded
	wrote bool   // it is one that a test wrote, with files

	loads    sync.WaitGroup
	loading  atomic.Pointer[content.Page] // it has the sessions, and its load has it
	mu       sync.Mutex
	queue    []func(*content.Page)
	with     *content.Page // the only page that does what is in queue; nil: any
	sessions []*devtools.Session
	next     *content.Page // to show
	then     func()
	end      context.CancelFunc // of the last load, until its page is there
	last     int                // counts the loads
}

func (b *tab) ID() string                   { return b.id }
func (b *tab) Watch() *fetch.Watch          { return &b.watch }
func (b *tab) Navigate(address string)      { b.open(address, nil) }
func (b *tab) Emulate(e *content.Emulation) { b.device.Store(e) }

// Reload asks the server whether what is kept is still so, and anew for all of it.
func (b *tab) Reload(anew bool) {
	address, cache := b.at.Load().(string), "no-cache"
	if anew {
		cache = "reload"
	}
	b.load(address, nil, func(ctx context.Context, opt content.Options) (*content.Page, error) {
		opt.Cache = cache
		return content.LoadWithOptions(ctx, address, opt)
	})
}

func (b *tab) Do(fn func(*content.Page)) {
	b.mu.Lock()
	b.queue = append(b.queue, fn)
	b.mu.Unlock()
	if p := b.loading.Load(); p != nil {
		p.Runtime.PostAll(func() { b.answer(p) })
	}
}

// answer does what waits, on the goroutine of p, and reports whether there was something.
func (b *tab) answer(p *content.Page) (did bool) {
	for {
		b.mu.Lock()
		if len(b.queue) == 0 || b.with != nil && b.with != p {
			b.mu.Unlock()
			return did
		}
		fn := b.queue[0]
		b.queue = b.queue[1:]
		b.mu.Unlock()
		did = true
		fn(p)
	}
}

func (b *tab) all() []*devtools.Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.sessions)
}

// begins is content.Options.Begins.
func (b *tab) begins(p *content.Page) func(bool) {
	l := b.all()
	if len(l) == 0 {
		return nil
	}
	if p.Live() {
		for _, s := range l {
			s.Goes(p)
		}
		return nil
	}
	for _, s := range l {
		s.Leaves(nil)
	}
	left := make(chan struct{})
	var once atomic.Bool
	b.Do(func(*content.Page) {
		if once.Swap(true) {
			return
		}
		for _, s := range l {
			s.Goes(nil)
		}
		b.mu.Lock()
		b.with = p
		b.mu.Unlock()
		close(left)
	})
	select {
	case <-left:
	case <-time.After(2 * time.Second):
		if !once.Swap(true) {
			return nil
		}
		<-left
	}
	b.at.Store(p.URL)
	b.loading.Store(p)
	for _, s := range l {
		s.Goes(p)
	}
	b.answer(p)
	return nil
}

func (b *tab) open(address string, then func()) {
	b.load(address, then, func(ctx context.Context, opt content.Options) (*content.Page, error) {
		return content.LoadWithOptions(ctx, address, opt)
	})
}

func (b *tab) load(address string, then func(), load func(context.Context, content.Options) (*content.Page, error)) {
	b.loads.Add(1)
	ctx, end := context.WithCancel(b.ctx)
	b.mu.Lock()
	if b.end != nil {
		b.end() // another page takes its place
	}
	b.end = end
	b.last++
	last := b.last
	b.mu.Unlock()
	go func() {
		defer b.loads.Done()
		p, err := load(fetch.WithWatch(ctx, &b.watch), content.Options{Broadcast: b.g.bus, ViewportWidth: b.width, ViewportHeight: b.height,
			Fetcher: b.g.fetcher, WallClock: true, Emulation: b.device.Load(), Begins: b.begins})
		had := b.loading.Swap(nil)
		if err != nil {
			b.mu.Lock()
			if had != nil && b.with == had {
				b.with = nil
			}
			b.mu.Unlock()
			for _, s := range b.all() {
				s.Shows()
			}
			if ctx.Err() == nil {
				log.Printf("%s: %v", address, err)
			}
			if then != nil {
				b.Do(func(*content.Page) { then() })
			}
			return
		}
		if had != p { // it came without begins, and a script of the page before may have stopped
			for _, s := range b.all() {
				s.Leaves(nil)
			}
		}
		b.mu.Lock()
		if b.last == last {
			b.end = nil // the page is there, and its context goes on until the tab ends
		}
		was := b.next
		b.next = p
		if then != nil {
			b.then = then
		}
		b.mu.Unlock()
		if was != nil {
			_ = was.Close()
		}
	}()
}

// run is the goroutine of the page.
func (b *tab) run() {
	defer close(b.done)
	for {
		b.mu.Lock()
		next, then := b.next, b.then
		b.next = nil
		if next != nil {
			b.then = nil
			if b.with == next {
				b.with = nil
			}
		}
		b.mu.Unlock()
		if next != nil {
			was := b.page
			b.at.Store(next.URL)
			if b.page = next; was != nil {
				for _, s := range b.all() {
					s.Leaves(was)
				}
				_ = was.Close()
			}
			for _, s := range b.all() {
				s.Shows()
			}
			if then != nil {
				b.whole, b.wrote = then, false
			}
		}
		asked := b.answer(b.page)
		if b.ctx.Err() != nil {
			return
		}
		if b.page != nil {
			dirty, _, _ := b.page.Tick()
			if asked {
				dirty = b.page.ConsumeDOMChanged() || dirty
			}
			if dirty || next != nil {
				b.paint()
			}
			b.leads()
			if b.whole != nil {
				if b.complete() {
					f := b.whole
					b.whole = nil
					f()
				}
			}
		}
		time.Sleep(time.Millisecond)
	}
}

// complete reports whether the page has loaded. The debugger would tell of a script that
// asks, so one does only where nothing else knows.
func (b *tab) complete() bool {
	if b.page.Runtime == nil || !b.wrote {
		return b.page.Runtime == nil || b.page.Loaded()
	}
	s, err := b.page.EvalV8(b.ctx, "document.readyState")
	return err != nil || s == "complete"
}

// paint shows the page as a window does when it has changed: frames, paint entries and
// what waits for them come from that.
func (b *tab) paint() {
	p := b.page
	w, h, x, y := p.Viewport()
	if ew, eh, ok := p.ViewSize(); ok {
		w, h = ew, eh
	}
	if w < 1 || h < 1 || w > 4096 || h > 4096 {
		w, h = b.width, b.height
	}
	p.RenderViewport(image.NewNRGBA(image.Rect(int(x), int(y), int(x)+int(w), int(y)+int(h))), 1, nil)
}

// leads goes where a script of the page has said.
func (b *tab) leads() {
	p := b.page
	if p.PendingReload {
		p.PendingReload = false
		b.Reload(false)
		return
	}
	if p.PendingPost != nil {
		sub := *p.PendingPost
		p.PendingPost = nil
		b.load(sub.URL, nil, func(ctx context.Context, opt content.Options) (*content.Page, error) {
			return content.LoadFormPost(ctx, sub, opt)
		})
		return
	}
	next := strings.TrimSpace(p.PendingNav)
	p.PendingNav = ""
	if next != "" && p.Leads(next) {
		b.led(next, p.Referral(next, nil))
	}
}

// led goes to address for the page that from is about (gomiumgio's loadTarget).
func (b *tab) led(address string, from content.Referral) {
	if s := fetch.SchemeOf(address); from.Origin == "" || s != "http" && s != "https" {
		b.open(address, nil)
		return
	}
	b.load(address, nil, func(ctx context.Context, opt content.Options) (*content.Page, error) {
		res, err := opt.Fetcher.Do(opt.Emulation.Context(ctx, fetch.Screen{Width: b.width, Height: b.height, Ratio: 1}), fetch.Request{Method: http.MethodGet, URL: address, Mode: "navigate", Dest: "document",
			InitiatorOrigin: from.Origin, Referrer: from.Referrer, Unasked: from.Alone, By: from.By})
		var status *fetch.StatusError
		if err != nil && !(errors.As(err, &status) && res != nil && len(res.Body) > 0) {
			return nil, err // an error with a page shows that
		}
		if res.URL != "" {
			address = res.URL
		}
		opt.Referrer, opt.Answer, opt.ReferrerPolicy = from.Referrer, res, res.Header.Get("Referrer-Policy")
		return content.LoadHTMLWithOptions(ctx, address, opt.ShowAnswer(res.Header, address, res.Body), opt)
	})
}
