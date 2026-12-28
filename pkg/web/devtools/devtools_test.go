package devtools

import (
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/mode"
)

// tab is a tab without a window: its page, and what is to be done with it.
type tab struct {
	t       *testing.T
	fetcher *fetch.Fetcher
	page    *content.Page
	bus     *content.BroadcastBus
	workers bool // service workers get the requests for pages, as in the browser
	store   *settings.Store
	mu      sync.Mutex
	queue   []func(*content.Page)
	shown   func()
	watch   fetch.Watch
	watched bool // the client asked for it
	ctx     context.Context
	idle    func()              // while a script has stopped
	early   func(*content.Page) // before the first script of a page
	fronted atomic.Int32
	device  *content.Emulation
	icons   *content.Icons
	window  *content.Window
	visit   string // content.Options.Visit and Cache, for Reload
	cache   string
}

func (t *tab) Idle() {
	if t.idle != nil {
		t.idle()
	}
	time.Sleep(200 * time.Microsecond)
}

func (t *tab) Emulate(e *content.Emulation) { t.device = e }

func (t *tab) Do(fn func(*content.Page)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.queue = append(t.queue, fn)
}

func (t *tab) Watch() *fetch.Watch {
	t.watched = true
	return &t.watch
}

func (t *tab) Reload(anew bool) {
	t.visit, t.cache = "reload", "no-cache"
	if anew {
		t.cache = "reload"
	}
	t.Navigate(t.page.URL)
	t.visit, t.cache = "", ""
}

func (t *tab) Navigate(address string) { t.NavigateFrom(address, "") }

func (t *tab) NavigateFrom(address, referrer string) {
	was := t.page
	opt := content.Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: t.fetcher, Broadcast: t.bus, Store: t.store, WallClock: true, Emulation: t.device, Icons: t.icons, Window: t.window, Referrer: referrer, Visit: t.visit, Cache: t.cache}
	if t.early != nil {
		opt.Begins = func(p *content.Page) func(bool) { t.early(p); return nil }
	}
	load := func() (*content.Page, error) {
		if file, ok := strings.CutPrefix(address, "file:///"); ok {
			b, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			return content.LoadHTMLWithOptions(fetch.WithWatch(t.ctx, &t.watch), address, string(b), opt)
		}
		if t.workers {
			ctx, in := fetch.WithWatch(t.ctx, &t.watch), content.NewIncoming()
			opt.FetchPage(in)(ctx, fetch.Request{Method: http.MethodGet, URL: address, Mode: "navigate", Dest: "document"})
			res, _, err := in.Begin(ctx, nil)
			if err != nil {
				return nil, err
			}
			opt.Answer = res
			return content.LoadHTMLWithOptions(ctx, address, opt.ShowAnswer(res.Header, address, res.Body), opt)
		}
		return content.LoadWithOptions(fetch.WithWatch(t.ctx, &t.watch), address, opt)
	}
	if t.device != nil && t.device.Time.Steers() { // it may have to wait for that
		go func() {
			p, err := load()
			t.Do(func(*content.Page) { t.shows(was, p, err) })
		}()
		return
	}
	p, err := load()
	t.shows(was, p, err)
}

func (t *tab) shows(was, p *content.Page, err error) {
	if err != nil {
		t.t.Error(err)
		return
	}
	if t.page = p; was != nil {
		_ = was.Close()
	}
	if t.shown != nil {
		t.shown()
	}
}

func (t *tab) tick() {
	for {
		t.mu.Lock()
		l := t.queue
		t.queue = nil
		t.mu.Unlock()
		if len(l) == 0 {
			break
		}
		for _, fn := range l {
			fn(t.page)
		}
	}
	t.page.Tick()
}

func newTab(t *testing.T, address string) *tab {
	m, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	f := &fetch.Fetcher{Cookies: cookies.NewCookieJar()}
	f.SetMode(m)
	b := &tab{t: t, fetcher: f, ctx: t.Context()}
	if address != "" { // else the test goes somewhere once the tab is as it wants
		b.Navigate(address)
		if b.page == nil {
			t.FailNow()
		}
	}
	t.Cleanup(func() {
		if b.page != nil {
			_ = b.page.Close()
		}
	})
	return b
}

// site is a server with the pages by their paths.
func site(t *testing.T, pages map[string]string) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/slow") {
			time.Sleep(time.Second)
		}
		text, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", types[filepath.Ext(r.URL.Path)])
		if filepath.Ext(r.URL.Path) == "" {
			w.Header().Set("Content-Type", "text/html")
		}
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// deepText is the text that the frontend shows, that in shadow trees too.
const deepText = `(() => { const l = []; const walk = (n) => {
  if (n.nodeType === 3) { const t = n.data.trim(); if (t) l.push(t); return; }
  if (n.tagName === "STYLE" || n.tagName === "SCRIPT") return;
  if (n.shadowRoot) for (const c of n.shadowRoot.childNodes) walk(c);
  for (const c of n.childNodes) walk(c);
}; walk(document.body); return l.join("\n"); })()`

// shot saves what p looks like, if DEVTOOLS_SHOTS names a folder.
func shot(t *testing.T, p *content.Page, name string) {
	t.Helper()
	shotOf(t, p, name, 1200, 700)
}

func shotOf(t *testing.T, p *content.Page, name string, width, height int) {
	t.Helper()
	dir := os.Getenv("DEVTOOLS_SHOTS")
	if dir == "" {
		return
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	p.RenderViewport(img, 1, nil)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// TestFrontend opens Chromium's page for a page of a local server and goes to another.
func TestFrontend(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title><h1>One</h1>", "/two": "<title>Two</title><h1>Two</h1>"})
	b := newTab(t, at+"/")
	loaded, address := false, ""
	var sent []string
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, OnCopy: func(string) {}}, b,
		Window{Loaded: func() { loaded = true }, SetDocked: func(bool) {}, Inspects: func(at string) { address = at }}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); {
			if time.Now().After(end) {
				t.Errorf("no %s", what)
				return
			}
			b.tick()
			f.Page.Tick()
			time.Sleep(2 * time.Millisecond)
		}
	}
	text := func() string {
		s, _, err := f.Page.Runtime.EvalText(deepText, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	until("panels", func() bool {
		if !loaded {
			return false
		}
		s := text()
		for _, name := range []string{"Elements", "Console", "Sources", "Network", "Styles"} {
			if !strings.Contains(s, name) {
				return false
			}
		}
		return true
	})
	end := time.Now().Add(time.Second)
	until("time", func() bool { return time.Now().After(end) })
	shot(t, f.Page, "frontend")
	for _, c := range f.Page.ConsoleSnapshot() {
		sent = append(sent, c.Level+": "+c.Text)
	}
	t.Logf("console:\n%s", strings.Join(sent, "\n"))
	b.Navigate(at + "/two")
	until("second page", func() bool { return strings.HasSuffix(address, "/two") })
}

func TestProtocol(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>One</title>"})+"/")
	var got []string
	s := NewSession(b, func(m []byte) { got = append(got, string(m)) })
	for _, c := range []struct{ send, want string }{
		{`{"id":1,"method":"Page.enable"}`, `{"id":1,"result":{}}`},
		{`{"id":2,"method":"Page.nothing"}`, `{"error":{"code":-32601,"message":"'Page.nothing' wasn't found"},"id":2}`},
		{`{"id":3,"method":"Nothing.enable"}`, `{"error":{"code":-32601,"message":"'Nothing.enable' wasn't found"},"id":3}`},
		{`{"id":4}`, `{"error":{"code":-32600,"message":"Message must have string 'method' property"},"id":4}`},
		{`{"method":"Page.enable"}`, `{"error":{"code":-32600,"message":"Message must have integer 'id' property"}}`},
		{`{"id":5,"method":"Page.navigate","params":{"url":"x"}}`, `{"error":{"code":-32000,"message":"Cannot navigate to invalid URL"},"id":5}`},
	} {
		got = nil
		s.Receive([]byte(c.send))
		b.tick()
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.send, got, c.want)
		}
	}
	got = nil
	s.Close()
	s.Receive([]byte(`{"id":6,"method":"Page.enable"}`))
	b.tick()
	if len(got) != 0 {
		t.Errorf("a closed session answers: %s", got)
	}
}

// All files are there and unpack, and the page of the browser's own opens for nobody else.
func TestFiles(t *testing.T) {
	for name := range files() {
		if _, ok := File(strings.TrimSuffix(name, ".br")); !ok {
			t.Errorf("%s doesn't unpack", name)
		}
	}
	text, _ := File("LICENSES.txt")
	for _, part := range []string{"devtools-frontend", "lit", "lighthouse", "axe-core", "codemirror.next", "acorn"} {
		if !strings.Contains(string(text), "==== "+part+" ====") {
			t.Errorf("no license of %s", part)
		}
	}
	if _, err := (&fetch.Fetcher{}).Get(t.Context(), app); err == nil {
		t.Error("a site's fetcher has devtools: addresses")
	}
}
