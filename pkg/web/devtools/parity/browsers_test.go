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

// gomium is Gomium with the tabs of a test. A tab has no window, but all else is as there:
// the session with the browser, those with its tabs, and what pages do with each other.
type gomium struct {
	workers sync.WaitGroup // service workers
	t       *testing.T
	browser *devtools.Browser
	root    *devtools.Session
	hear    func([]byte)

	mu       sync.Mutex
	queue    []func()
	profiles []*devtools.Profile
	tabs     map[*content.Window]*tab
	windows  int // how many there have been
}

func newGomium(t *testing.T, hear func([]byte)) *gomium {
	g := &gomium{t: t, hear: hear, tabs: map[*content.Window]*tab{}}
	p, _ := g.NewProfile()
	g.browser = devtools.NewBrowser(g, p)
	g.root = g.browser.NewSession(hear)
	return g
}

// Do and what follows are devtools.Host's. All but Do run in tick.
func (g *gomium) Do(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queue = append(g.queue, fn)
}

func (g *gomium) NewProfile() (*devtools.Profile, error) {
	windows := content.NewWindows(nil)
	p := &devtools.Profile{Windows: windows, Bus: content.NewBroadcastBus(), Fetcher: fetcher(g.t)}
	p.Bus.Outlive(g.t.Context(), func(fn func(context.Context)) { g.workers.Go(func() { fn(g.t.Context()) }) })
	windows.AllowPopups = true
	windows.Shares(p.Bus)
	g.profiles = append(g.profiles, p)
	return p, nil
}

func (g *gomium) EndProfile(p *devtools.Profile) {
	for w, b := range g.tabs {
		if b.of == p {
			g.shut(w)
		}
	}
	p.Bus.Close()
	g.profiles = slices.DeleteFunc(g.profiles, func(o *devtools.Profile) bool { return o == p })
}

func (g *gomium) Open(p *devtools.Profile, wish devtools.TabWish) (*content.Window, error) {
	b := g.tab(p, p.Windows.(*content.Windows).New())
	b.win.Goes(wish.URL)
	b.first(wish.URL)
	return b.win, nil
}

func (g *gomium) Tab(w *content.Window) devtools.Target {
	if b := g.tabs[w]; b != nil {
		return b
	}
	return nil
}

// WindowOf and PutWindow are devtools.Placer's: each tab counts as a window of its own.
func (g *gomium) WindowOf(id int, w *content.Window) (devtools.WindowPlace, bool) {
	for of, b := range g.tabs {
		if of == w || w == nil && b.place.ID == id {
			return b.place, true
		}
	}
	return devtools.WindowPlace{}, false
}

func (g *gomium) PutWindow(id int, p devtools.WindowPlace, moves bool) error {
	for _, b := range g.tabs {
		if b.place.ID != id {
			continue
		}
		if b.place.State = p.State; moves {
			p.ContentsW, p.ContentsH = p.Width, p.Height // it has no borders
			b.place = p
			b.Do(func(*content.Page) { b.width, b.height = float64(p.Width), float64(p.Height) })
		}
		return nil
	}
	return devtools.ErrNoWindow
}

func (g *gomium) tab(p *devtools.Profile, w *content.Window) *tab {
	ctx, stop := context.WithCancel(g.t.Context())
	b := &tab{g: g, of: p, win: w, ctx: ctx, stop: stop, width: 800, height: 600, done: make(chan struct{})}
	b.watch.Of = w.ID()
	g.windows++
	b.place = devtools.WindowPlace{ID: g.windows, Left: 10, Top: 10, Width: 800, Height: 600, State: "normal", ContentsW: 800, ContentsH: 600}
	g.tabs[w] = b
	go b.run()
	return b
}

func (g *gomium) shut(w *content.Window) {
	b := g.tabs[w]
	if b == nil {
		return
	}
	delete(g.tabs, w)
	w.Closed()
	b.shut()
}

// asked does what the scripts and the clients want of the tabs.
func (g *gomium) asked() {
	for _, p := range g.profiles {
		for _, a := range p.Windows.(*content.Windows).Take() {
			b := g.tabs[a.Window]
			switch {
			case a.Do == content.WindowOpen:
				g.tab(p, a.Window).first(a.URL)
			case b == nil:
			case a.Do == content.WindowGo:
				b.open(a.URL, nil)
			case a.Do == content.WindowClose:
				g.shut(a.Window)
			}
		}
	}
}

func (g *gomium) tick() {
	for {
		g.asked()
		g.mu.Lock()
		if len(g.queue) == 0 {
			g.mu.Unlock()
			return
		}
		fn := g.queue[0]
		g.queue = g.queue[1:]
		g.mu.Unlock()
		fn()
	}
}

func (g *gomium) close() {
	g.root.Close()
	g.tick()
	for w := range g.tabs {
		g.shut(w)
	}
	g.tick()
	for _, p := range g.profiles {
		p.Bus.Close()
	}
	g.workers.Wait()
}

func (g *gomium) send(b []byte) {
	var m struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
		Params struct {
			TargetID string `json:"targetId"`
			URL      string `json:"url"`
			HTML     string `json:"html"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		g.t.Error(err)
		return
	}
	if !strings.HasPrefix(m.Method, "Parity.") {
		g.root.Receive(b)
		return
	}
	done := func() { g.hear(fmt.Appendf(nil, `{"id":%d,"result":{}}`, m.ID)) }
	g.Do(func() {
		for w, b := range g.tabs {
			if w.ID() != m.Params.TargetID {
				continue
			}
			if m.Method == "Parity.navigate" {
				at := m.Params.URL
				if u, err := url.Parse(at); err == nil && u.Host+u.Path != "" { // without .. in it, as Chromium asks for it
					at = fetch.Resolve(u, u).String()
				}
				// The commands before it come first, unless a script has stopped the page they wait for.
				var once sync.Once
				open := func() { once.Do(func() { b.open(at, done) }) }
				b.Do(func(*content.Page) { open() })
				time.AfterFunc(2*time.Second, open)
				return
			}
			b.Do(func(p *content.Page) {
				text, _ := json.Marshal(m.Params.HTML)
				if err := p.EnsureJS(); err != nil {
					g.t.Error(err)
				} else if err := p.Runtime.Eval("document.write("+string(text)+"); document.close()", "parity"); err != nil {
					g.t.Logf("write: %v", err)
				}
				b.whole, b.wrote = done, strings.Contains(m.Params.HTML, "src=")
			})
			return
		}
		g.hear(fmt.Appendf(nil, `{"id":%d,"error":{"code":-32602,"message":"No target with given id found"}}`, m.ID))
	})
}

// tab is a tab without a window. As in the browser its page has a goroutine of its own,
// so that a script can stop there, and the next page loads on another one, which has
// the sessions go over to it before its first script runs (gomiumgio's toolsBegin).
type tab struct {
	g             *gomium
	of            *devtools.Profile
	win           *content.Window
	ctx           context.Context
	stop          context.CancelFunc
	width, height float64
	place         devtools.WindowPlace // of the browser's goroutine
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
	shown    *content.Page
	goes     bool       // it is to end
	over     bool       // its goroutine has ended
	late     sync.Mutex // held for what is to be done since then
	then     func()
	end      context.CancelFunc // of the load under way
	turn     int                // counts the loads
}

func (b *tab) ID() string                   { return b.win.ID() }
func (b *tab) Browser() *devtools.Browser   { return b.g.browser }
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
		opt.Cache, opt.Visit = cache, "reload"
		return b.show(ctx, address, content.Referral{}, opt)
	})
}

func (b *tab) Do(fn func(*content.Page)) {
	b.mu.Lock()
	b.queue = append(b.queue, fn)
	over := b.over
	b.mu.Unlock()
	if over {
		go func() {
			b.late.Lock()
			defer b.late.Unlock()
			b.answer(nil)
		}()
		return
	}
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

// Beside is devtools.Tabs's.
func (b *tab) Beside(id string, then func(devtools.Target)) {
	b.g.Do(func() {
		if w := b.of.Windows.Tab(id); w != nil && b.g.tabs[w] != nil {
			then(b.g.tabs[w])
		} else {
			then(nil)
		}
	})
}

// Joined and Left are devtools.Visited's.
func (b *tab) Joined(s *devtools.Session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sessions = append(b.sessions, s)
}

func (b *tab) Left(s *devtools.Session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sessions = slices.DeleteFunc(slices.Clone(b.sessions), func(o *devtools.Session) bool { return o == s })
}

// first shows the empty page that every tab begins with, and then address once nobody holds
// the tab.
func (b *tab) first(address string) {
	b.open("about:blank", func() {
		b.win.WhenFree(func() {
			b.mu.Lock()
			first := b.turn == 1 // nothing else has been wanted of it
			b.mu.Unlock()
			if first && address != "about:blank" {
				b.open(address, nil)
			}
		})
	})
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
		b.until(func() bool {
			select {
			case <-left:
				return true
			default:
				return false
			}
		})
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
	if strings.Contains(address, "#") {
		b.Do(func(p *content.Page) {
			if p != nil {
				if _, ok := p.GoToFragment(address); ok {
					if then != nil {
						then()
					}
					return
				}
			}
			b.sent(address, then)
		})
		return
	}
	b.sent(address, then)
}

func (b *tab) sent(address string, then func()) {
	b.load(address, then, func(ctx context.Context, opt content.Options) (*content.Page, error) {
		return b.show(ctx, address, content.Referral{}, opt)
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
	b.turn++
	turn := b.turn
	b.mu.Unlock()
	go func() {
		defer b.loads.Done()
		p, err := load(fetch.WithWatch(ctx, &b.watch), content.Options{Broadcast: b.of.Bus, Window: b.win, ViewportWidth: b.width, ViewportHeight: b.height,
			Fetcher: b.of.Fetcher, WallClock: true, Emulation: b.device.Load(), Begins: b.begins})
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
		if b.turn == turn {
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
		taken := func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.next != p
		}
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && !taken(); time.Sleep(time.Millisecond) {
		}
		b.until(taken)
	}()
}

// until ends what the script of the page shown does, as that is over with its page, until so
// is true or the tab ends.
func (b *tab) until(so func() bool) {
	for !so() && b.ctx.Err() == nil {
		b.mu.Lock()
		was := b.shown
		b.mu.Unlock()
		if was != nil && was.Runtime != nil {
			was.Runtime.StopScript()
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// run is the goroutine of the page.
func (b *tab) run() {
	defer close(b.done)
	for {
		b.mu.Lock()
		next, then := b.next, b.then
		b.next = nil
		if next != nil {
			b.then, b.shown = nil, next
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
		asked := b.page != nil && b.answer(b.page)
		b.mu.Lock()
		goes := b.goes
		b.mu.Unlock()
		if goes || b.ctx.Err() != nil {
			b.finish()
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
	b.load(address, nil, func(ctx context.Context, opt content.Options) (*content.Page, error) {
		return b.show(ctx, address, from, opt)
	})
}

// show gets the page at address, from its service worker if it has one (gomiumgio's loadWeb).
func (b *tab) show(ctx context.Context, address string, from content.Referral, opt content.Options) (*content.Page, error) {
	if s := fetch.SchemeOf(address); s != "http" && s != "https" {
		return content.LoadWithOptions(ctx, address, opt)
	}
	ask := fetch.Request{Method: http.MethodGet, URL: address, Cache: opt.Cache}
	if from.Origin != "" {
		ask.Mode, ask.Dest, ask.InitiatorOrigin, ask.Referrer, ask.Unasked, ask.By = "navigate", "document", from.Origin, from.Referrer, from.Alone, from.By
	}
	in := content.NewIncoming()
	opt.FetchPage(in)(opt.Emulation.Context(ctx, fetch.Screen{Width: b.width, Height: b.height, Ratio: 1}), ask)
	res, _, err := in.Begin(ctx, func(*fetch.Response, []byte) bool { return true })
	var status *fetch.StatusError
	if err != nil && !(errors.As(err, &status) && res != nil && len(res.Body) > 0) {
		return nil, err // an error with a page shows that
	}
	if res.URL != "" {
		address = res.URL
	}
	opt.Referrer, opt.Answer, opt.ReferrerPolicy = from.Referrer, res, res.Header.Get("Referrer-Policy")
	return content.LoadHTMLWithOptions(ctx, address, opt.ShowAnswer(res.Header, address, res.Body), opt)
}

// finish ends the page, on its goroutine.
func (b *tab) finish() {
	b.loads.Wait()
	b.mu.Lock()
	next := b.next
	b.next, b.with, b.over = nil, nil, true
	b.mu.Unlock()
	b.late.Lock()
	defer b.late.Unlock()
	b.answer(b.page)
	for _, p := range []*content.Page{next, b.page} {
		if p != nil {
			_ = p.Close()
		}
	}
}

// shut closes the tab, whatever its page does.
func (b *tab) shut() {
	b.mu.Lock()
	b.goes = true
	b.mu.Unlock()
	hurry := time.After(200 * time.Millisecond) // the script that closes it comes to its end
	select {
	case <-b.done:
	case <-hurry:
	}
	b.stop()
	for _, s := range b.all() {
		s.Close()
	}
	for {
		b.mu.Lock()
		p := b.shown
		b.mu.Unlock()
		if p != nil && p.Runtime != nil {
			p.Runtime.StopScript()
		}
		select {
		case <-b.done:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
