package content

import (
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The pictures in a page's HTML tell its scripts when they have loaded.
func TestImageEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			time.Sleep(20 * time.Millisecond)
			w.Header().Set("Content-Type", "image/png")
			png.Encode(w, image.NewNRGBA(image.Rect(0, 0, 3, 2)))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!DOCTYPE html><body><img id=a src=/a.png onload="L('inline')"><img id=b src=/none.png><img id=c src=/a.png><script>
var log = [], a = document.getElementById("a"), b = document.getElementById("b"), c = document.getElementById("c");
function L(s) { log.push(s); if (log.length == 5) out = log.sort().join(); }
var out;
a.addEventListener("load", () => L("a " + a.complete + a.naturalWidth));
b.addEventListener("load", () => L("b loaded"));
b.addEventListener("error", () => L("b error " + b.complete + b.naturalWidth));
c.addEventListener("load", () => { L("c"); if (c.src.endsWith("a.png")) c.src = c.src; });
</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, async := range []bool{true, false} {
		p, err := LoadWithOptions(context.Background(), srv.URL, Options{Fetcher: fetch.New(), WallClock: true, Settle: time.Millisecond, AsyncImages: async})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for end := time.Now().Add(5 * time.Second); got == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
			p.Tick()
			if v, ok := p.Runtime.V8().GetGlobal("out"); ok && v.ToString() != "undefined" {
				got = v.ToString()
			}
		}
		if want := "a true3,b error true0,c,c,inline"; got != want {
			t.Errorf("async %v: %q, want %q", async, got, want)
		}
		p.Close()
	}
}

// A page without scripts knows of its pictures too, when the Console asks.
func TestImagesWithoutScripts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			png.Encode(w, image.NewNRGBA(image.Rect(0, 0, 3, 2)))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!DOCTYPE html><body><img src=/none.png><img src=/a.png>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, async := range []bool{true, false} {
		p, err := LoadWithOptions(context.Background(), srv.URL, Options{Fetcher: fetch.New(), WallClock: true, AsyncImages: async})
		if err != nil {
			t.Fatal(err)
		}
		if p.Runtime != nil {
			t.Fatal("the page has scripts")
		}
		got, want := "", "true 0,true 3"
		for end := time.Now().Add(5 * time.Second); got != want && time.Now().Before(end); time.Sleep(time.Millisecond) {
			p.Tick()
			if got, err = p.EvalV8(context.Background(), `Array.from(document.images, i => i.complete + " " + i.naturalWidth).join()`); err != nil {
				t.Fatal(err)
			}
		}
		if got != want {
			t.Errorf("async %v: %q, want %q", async, got, want)
		}
		p.Close()
	}
}
