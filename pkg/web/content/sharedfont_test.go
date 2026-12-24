package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Rules for several weights and families may name one file, which is asked for once.
func TestFontAskedForOnce(t *testing.T) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/one.woff2" {
			asked.Add(1)
			time.Sleep(20 * time.Millisecond)
			w.WriteHeader(http.StatusOK) // no font: the page does without
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><style>@font-face{font-family:f;font-weight:400;src:url(one.woff2)}
@font-face{font-family:f;font-weight:500;src:url(one.woff2)}@font-face{font-family:g;src:url(one.woff2)}</style>
<p style="font:400 20px f">a</p><p style="font:500 20px f">b</p><p style="font:20px g">c</p>`)
	}))
	defer s.Close()
	p, err := LoadWithOptions(t.Context(), s.URL, Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	for range 20 {
		p.Tick()
		p.LayoutBox(800, nil)
		time.Sleep(10 * time.Millisecond)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times", n)
	}
}
