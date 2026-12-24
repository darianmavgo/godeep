package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/layout"
)

// A page whose script never comes is shown, moves, scrolls and is gone when
// another one is.
func TestPageLivesWhileItsScriptIsToCome(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(`document.title = "After JS"`))
		case "/never.js":
			<-r.Context().Done()
		case "/frames":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>Frames</title><iframe id=f src=/never></iframe><iframe id=g width=0 height=0 style="border:0" src=/never></iframe>`))
		case "/next":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>Next</title>next`))
		default:
			src := map[string]string{"/": "/slow.js", "/never": "/never.js"}[r.URL.Path]
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>Before</title><style>@keyframes m { to { margin-left: 300px } }
				body { height: 3000px } #m { width: 40px; height: 40px; background: orange; animation: m 3s linear infinite alternate }</style>
				<div id=m></div><script>var n = 0; setInterval(() => n++, 20); addEventListener("scroll", () => window.scrolled = scrollY)</script><script src=` + src + `></script>`))
		}
	}))
	defer srv.Close()
	var closed bool
	win := New(theme(), localOptions(&closed), srv.URL+"/")
	defer win.Closed()
	w := win.tab()
	r := newRig(image.Pt(800, 600))
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s", what)
			}
			r.frame(16*time.Millisecond, func(gtx layout.Context) { win.Frame(gtx) })
		}
	}
	lives := func(y float64) {
		t.Helper()
		until("page", func() bool { return w.live && w.title() == "Before" })
		seen := map[int]bool{}
		until("animation", func() bool {
			if p := w.web.page; p != nil {
				x, _, _, _, _ := p.Rect(p.Doc.ByID("m"))
				seen[int(x)] = true
			}
			return len(seen) > 10
		})
		w.web.scrollY = y
		until("timers and scroll events", func() bool {
			if w.web.page == nil {
				return false
			}
			got, err := w.web.page.EvalV8(t.Context(), fmt.Sprintf(`(n > 5 && scrolled == %v) + document.readyState`, y))
			return err == nil && got == "trueloading"
		})
		if !w.loading || !w.answered.Load() {
			t.Error("the tab doesn't show that the page loads")
		}
	}
	lives(200)
	close(release)
	until("end of the load", func() bool { return !w.loading })
	until("title of the script", func() bool { return w.title() == "After JS" })
	if y := w.web.scrollY; y != 200 {
		t.Errorf("the end of the load has scrolled the page to %v", y)
	}
	w.navigate(srv.URL+"/never", true)
	lives(300)
	never := w.web.shown()
	w.navigate(srv.URL+"/next", true)
	until("next page", func() bool { return !w.loading && w.title() == "Next" })
	if w.web.shown() == never || w.live {
		t.Error("the page before is still there")
	}
	w.navigate(srv.URL+"/frames", true)
	until("frame that lives while it loads", func() bool {
		if w.web.page == nil || w.title() != "Frames" {
			return false
		}
		got, err := w.web.page.EvalV8(t.Context(), `[f, g].every(f => f.contentWindow.n > 2 && f.contentDocument.readyState == "loading")`)
		return err == nil && got == "true"
	})
	w.goBack(-1)
	until("next page again", func() bool { return !w.loading && w.title() == "Next" })
	w.goBack(-1)
	lives(400)
	w.stopLoad()
	until("stop", func() bool { return !w.loading })
	if w.title() != "Before" {
		t.Errorf("the page stopped is %q", w.title())
	}
}
