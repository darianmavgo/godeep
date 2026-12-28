package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// A picture that isn't there is marked, with and without scripts, and no
// longer once it has one.
func TestBrokenPictureIsMarked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><img id=i src=/none.png alt=x>`))
		case "/ok.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><rect width="8" height="8"/></svg>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, async := range []bool{false, true} {
		p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true, AsyncImages: async})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		n := p.Doc.ByID("i")
		until := func(broken bool) {
			t.Helper()
			for range 600 {
				p.Tick()
				p.LayoutBox(800, nil)
				if (n.State&dom.Broken != 0) == broken {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("async %v: broken is still %v", async, !broken)
		}
		until(true)
		if _, err := p.EvalV8(t.Context(), `i.src = "/ok.svg"; ""`); err != nil {
			t.Fatal(err)
		}
		until(false)
	}
}

func TestBrokenClearsOnSrcReload(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><img id=i src=/none.png width=64 height=64>`))
		case "/slow.svg":
			<-release
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><rect width="8" height="8"/></svg>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(release)

	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true, AsyncImages: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	n := p.Doc.ByID("i")
	for range 400 {
		p.Tick()
		p.LayoutBox(800, nil)
		if n.State&dom.Broken != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n.State&dom.Broken == 0 {
		t.Fatal("expected initial missing image to be marked broken")
	}
	// Changing src to a slow image must clear dom.Broken immediately while loading.
	if _, err := p.EvalV8(t.Context(), `i.src = "/slow.svg"; ""`); err != nil {
		t.Fatal(err)
	}
	p.Tick()
	if n.State&dom.Broken != 0 {
		t.Fatal("expected dom.Broken to clear immediately while new src is loading")
	}
}
