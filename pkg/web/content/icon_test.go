package content

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

func iconPNG(t *testing.T, side int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Which icons are asked for, and in which order, is as Chromium 162.0.8227.0
// did it with the same page on 2026-12-24.
func TestSiteIcon(t *testing.T) {
	const page = `<!doctype html><title>x</title><link rel=icon sizes=64x64 href=/64.png><link rel=icon sizes="16x16 32x32" href=/ideal.png><link rel="shortcut icon" href=/plain.png>
		<link rel=icon media=print href=/print.png><link rel=apple-touch-icon href=/touch.png><body><iframe src="/frame"></iframe>`
	var mu sync.Mutex
	var asked []string
	pictures := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(page))
			return
		case "/bare", "/frame":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html><title>x</title>"))
			return
		}
		asked = append(asked, r.URL.Path+" "+r.Header.Get("Sec-Fetch-Dest")+" "+r.Header.Get("Sec-Fetch-Mode")+" "+strings.TrimPrefix(r.Header.Get("Referer"), "http://"+r.Host))
		if b := pictures[r.URL.Path]; b != nil {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	now := time.Now()
	visit := func(icons *Icons, path, script string, want ...string) (side int) {
		t.Helper()
		mu.Lock()
		asked = nil
		mu.Unlock()
		f := fetch.New()
		defer f.Close()
		f.Now = func() time.Time { return now }
		p, err := LoadWithOptions(t.Context(), srv.URL+path, Options{Fetcher: f, Icons: icons, ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		ticks := func() {
			for range 20 {
				p.Tick()
				time.Sleep(2 * time.Millisecond)
			}
		}
		wait := func() { // for the search to begin, to end, and to be told
			ticks()
			if icons == nil {
				return
			}
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); ticks() {
				select {
				case <-p.icon.done:
					ticks()
					return
				default:
				}
			}
			t.Error(path, "still looks for its icon")
		}
		wait()
		if script != "" {
			if _, err := p.EvalV8(t.Context(), script); err != nil {
				t.Fatal(err)
			}
			wait()
		}
		mu.Lock()
		defer mu.Unlock()
		for i := range want {
			want[i] += " image no-cors " + path
		}
		if !slices.Equal(asked, want) {
			t.Errorf("%s asked for %q, want %q", path, asked, want)
		}
		if img := p.Icon(); img != nil {
			side = img.Bounds().Dx()
		}
		return side
	}
	const another = `{ const l = document.createElement("link"); l.rel = "icon"; l.href = "/new.png"; document.head.append(l) }`
	visit(NewIcons(st), "/page", another, "/plain.png", "/ideal.png", "/64.png", "/new.png")

	pictures["/plain.png"], pictures["/ideal.png"] = iconPNG(t, 48), iconPNG(t, 16)
	icons := NewIcons(st)
	if got := visit(icons, "/page", "", "/plain.png", "/ideal.png"); got != 16 {
		t.Errorf("the icon is %d wide, want that of 16", got)
	}
	visit(icons, "/bare", "", "/favicon.ico")
	visit(icons, "/bare", "") // it isn't there
	if got := visit(NewIcons(st), "/page", ""); got != 16 {
		t.Errorf("after a restart the icon is %d wide", got)
	}
	now = now.Add(8 * 24 * time.Hour)
	visit(NewIcons(st), "/page", "", "/plain.png", "/ideal.png")
	visit(nil, "/page", "")
}

// The page's policy and its service worker have their say about icons, as in
// Chromium 162's Document::IconURLs and MultiResolutionImageResourceFetcher.
func TestSiteIconRules(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	site := func(name string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			switch r.URL.Path {
			case "/sw.js":
				w.Header().Set("Content-Type", "text/javascript")
				_, _ = w.Write([]byte(`addEventListener("activate", (e) => e.waitUntil(clients.claim())); addEventListener("fetch", (e) => e.respondWith(new Response("", {status: 404})))`))
			case "/none", "/named", "/order", "/worker":
				if r.URL.Path != "/order" && r.URL.Path != "/worker" {
					w.Header().Set("Content-Security-Policy", "img-src 'none'")
				}
				head := map[string]string{
					"/named":  `<link rel=icon href=/named.png>`,
					"/order":  `<link rel=icon href=/1.png><link rel=icon href=/2.png><link rel=icon href=/3.png>`,
					"/worker": `<link rel=icon href="data:,">`,
				}[r.URL.Path]
				_, _ = w.Write([]byte("<!doctype html><title>x</title>" + head))
			default:
				mu.Lock()
				asked = append(asked, name+r.URL.Path)
				mu.Unlock()
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	own, other := site("own"), site("other")
	for _, c := range []struct {
		path, script string
		want         []string
		told         int // violations
	}{
		{"/none", "", nil, 0}, // the page didn't ask for favicon.ico
		{"/named", "", nil, 1},
		{"/order", "", []string{"own/3.png", "own/2.png", "own/1.png"}, 0},
		{"/worker", `navigator.serviceWorker.addEventListener("controllerchange", () => {
			for (const at of ["/own.png", "` + other.URL + `/other.png"]) { const l = document.createElement("link"); l.rel = "icon"; l.href = at; document.head.append(l) }
		}); navigator.serviceWorker.register("/sw.js")`, []string{"other/other.png"}, 0},
	} {
		mu.Lock()
		asked = nil
		mu.Unlock()
		f := fetch.New()
		p, err := LoadWithOptions(t.Context(), own.URL+c.path, Options{Fetcher: f, Icons: NewIcons(nil), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.EvalV8(t.Context(), c.script+";0"); err != nil {
			t.Fatal(err)
		}
		came := func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(asked) >= len(c.want)
		}
		start := time.Now()
		for least, most := start.Add(400*time.Millisecond), start.Add(10*time.Second); time.Now().Before(least) || !came() && time.Now().Before(most); time.Sleep(2 * time.Millisecond) {
			p.Tick()
		}
		mu.Lock()
		if !slices.Equal(asked, c.want) {
			t.Errorf("%s asked for %q, want %q", c.path, asked, c.want)
		}
		mu.Unlock()
		told := 0
		for _, l := range p.ConsoleSnapshot() {
			if strings.Contains(l.Text, "Content Security Policy") {
				told++
			}
		}
		if told != c.told {
			t.Errorf("%s: %d messages about the policy, want %d", c.path, told, c.told)
		}
		p.Close()
		f.Close()
	}
}

// An icon in a data: address is remembered with its page, as in Chromium.
func TestDataIconKept(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	const page = "https://icons.example/a"
	const at = `data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'><circle cx='8' cy='8' r='8' fill='red'/></svg>`
	NewIcons(st).note(t.Context(), page, at)
	ic := NewIcons(st)
	if ic.Of(t.Context(), page) == nil {
		t.Error("the picture is gone")
	}
	if got := ic.DataOf(t.Context(), page); !strings.HasPrefix(got, "data:image/svg+xml;base64,") {
		t.Errorf("its address is %q", got)
	}
	NewIcons(st).note(t.Context(), page+"b", at+strings.Repeat(" ", dataIconMost))
	if ic.Of(t.Context(), page+"b") != nil {
		t.Error("a long one is kept")
	}
}
