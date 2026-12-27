package devtools

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// parityWire is a connection to Chromium: each test has one, and its sessions end with it.
type parityWire struct {
	conn *websocket.Conn
	stop context.CancelFunc
	ctx  context.Context
}

func (w *parityWire) send(m []byte) {
	if err := w.conn.Write(w.ctx, websocket.MessageText, m); err != nil {
		log.Printf("Chromium: %v", err)
	}
}
func (w *parityWire) tick()  {}
func (w *parityWire) close() { w.stop(); _ = w.conn.CloseNow() }

// parityChromium starts one without a window and with a new profile, and again after 100 tests.
func parityChromium(t *testing.T) func(func([]byte)) (inspected, error) {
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
			return &parityWire{conn: conn, stop: stop, ctx: ctx}, nil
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
	tabs     map[string]*parityTab
	sessions map[string]*Session
	of       map[string]*parityTab
	last     int
}

func newGomium(t *testing.T, hear func([]byte)) *gomium {
	return &gomium{t: t, fetcher: fetcher(t), bus: content.NewBroadcastBus(), hear: hear, tabs: map[string]*parityTab{}, sessions: map[string]*Session{}, of: map[string]*parityTab{}}
}

func (g *gomium) tick() {
	for _, b := range g.tabs {
		b.tick()
	}
}

func (g *gomium) close() {
	for _, s := range g.sessions {
		s.Close()
	}
	g.tick()
	for _, b := range g.tabs {
		b.stop()
		b.loads.Wait()
		if b.next != nil {
			_ = b.next.Close()
		}
		if b.page != nil {
			_ = b.page.Close()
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
		if s == nil {
			answer("error", &Error{Code: -32001, Message: "Session with given id not found."})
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
		b := &parityTab{g: g, ctx: ctx, stop: stop, width: 800, height: 600}
		if in.Width > 0 && in.Height > 0 {
			b.width, b.height = in.Width, in.Height
		}
		id := fmt.Sprintf("%032X", g.last)
		g.tabs[id] = b
		b.open("about:blank", func() { answer("result", map[string]any{"targetId": id}) })
	case "Target.attachToTarget":
		if b0 == nil {
			answer("error", &Error{Code: invalidParams, Message: "No target with given id found"})
			return
		}
		id := fmt.Sprintf("%032X", g.last)
		s := NewSession(b0, func(b []byte) {
			// The message is an object with something in it.
			g.hear([]byte(`{"sessionId":"` + id + `",` + string(b[1:])))
		})
		g.sessions[id] = s
		b0.sessions = append(b0.sessions, s)
		answer("result", map[string]any{"sessionId": id})
	case "Parity.navigate":
		b0.open(in.URL, func() { answer("result", none) })
	case "Parity.write":
		b0.Do(func(p *content.Page) {
			text, _ := json.Marshal(in.HTML)
			if err := p.Runtime.Eval("document.write("+string(text)+"); document.close()", "parity"); err != nil {
				g.t.Logf("write: %v", err)
			}
			b0.whole = func() { answer("result", none) }
		})
	default:
		answer("error", &Error{Code: notFound, Message: "'" + m.Method + "' wasn't found"})
	}
}

// parityTab is a tab without a window. Pages load beside it, as in the browser.
type parityTab struct {
	g             *gomium
	ctx           context.Context
	stop          context.CancelFunc
	width, height float64
	page          *content.Page
	sessions      []*Session
	whole         func() // to call when the page has loaded
	watch         fetch.Watch

	loads sync.WaitGroup
	mu    sync.Mutex
	queue []func(*content.Page)
	next  *content.Page // to show
	then  func()
}

func (b *parityTab) Do(fn func(*content.Page)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queue = append(b.queue, fn)
}

func (b *parityTab) Watch() *fetch.Watch     { return &b.watch }
func (b *parityTab) Navigate(address string) { b.open(address, nil) }
func (b *parityTab) Reload(bool)             { b.open(b.page.URL, nil) }

func (b *parityTab) open(address string, then func()) {
	b.loads.Add(1)
	go func() {
		defer b.loads.Done()
		p, err := content.LoadWithOptions(fetch.WithWatch(b.ctx, &b.watch), address, content.Options{Broadcast: b.g.bus, ViewportWidth: b.width, ViewportHeight: b.height, Fetcher: b.g.fetcher, WallClock: true})
		if err != nil {
			if b.ctx.Err() == nil {
				log.Printf("%s: %v", address, err)
			}
			if then != nil {
				then()
			}
			return
		}
		b.mu.Lock()
		was := b.next
		b.next, b.then = p, then
		b.mu.Unlock()
		if was != nil {
			_ = was.Close()
		}
	}()
}

func (b *parityTab) tick() {
	b.mu.Lock()
	l, next, then := b.queue, b.next, b.then
	b.queue, b.next, b.then = nil, nil, nil
	b.mu.Unlock()
	for _, fn := range l {
		fn(b.page)
	}
	if next != nil {
		was := b.page
		if b.page = next; was != nil {
			_ = was.Close()
		}
		for _, s := range b.sessions {
			s.Shows()
		}
		if then != nil {
			b.whole = then
		}
	}
	if b.page == nil {
		return
	}
	b.page.Tick()
	if b.whole != nil {
		if s, err := b.page.EvalV8(b.ctx, "document.readyState"); err != nil || s == "complete" {
			f := b.whole
			b.whole = nil
			f()
		}
	}
}
