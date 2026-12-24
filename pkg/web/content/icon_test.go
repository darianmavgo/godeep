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
		wait := func() {
			for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				p.Tick()
			}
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
