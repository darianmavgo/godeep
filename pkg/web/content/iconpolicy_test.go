package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A page is told of its policy against an icon it names, but never of one
// against favicon.ico, which it has not asked for.
func TestIconPolicy(t *testing.T) {
	var named, plain atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/named.png":
			named.Add(1)
		case "/favicon.ico":
			plain.Add(1)
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set(r.URL.Query().Get("h"), "img-src https://cdn.test")
			link := ""
			if r.URL.Path == "/named" {
				link = "<link rel=icon href=/named.png>"
			}
			_, _ = w.Write([]byte("<!doctype html><title>x</title>" + link + `<script>window.told = 0; document.addEventListener("securitypolicyviolation", () => told++)</script>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	const enforced, reported = "Content-Security-Policy", "Content-Security-Policy-Report-Only"
	for _, c := range []struct {
		path, header          string
		named, plain, refused int
	}{
		{"/bare", enforced, 0, 0, 0},
		{"/bare", reported, 0, 1, 0},
		{"/named", enforced, 0, 0, 1},
	} {
		named.Store(0)
		plain.Store(0)
		f := fetch.New()
		p, err := LoadWithOptions(t.Context(), srv.URL+c.path+"?h="+c.header, Options{Fetcher: f, Icons: NewIcons(nil), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(400 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			p.Tick()
		}
		refused := 0
		for _, e := range p.Console {
			if strings.Contains(e.Text, "violates the following Content Security Policy") {
				refused++
			}
		}
		if int(named.Load()) != c.named || int(plain.Load()) != c.plain || refused != c.refused {
			t.Errorf("%s with %s: named %d, favicon.ico %d, refused %d; want %d, %d, %d", c.path, c.header, named.Load(), plain.Load(), refused, c.named, c.plain, c.refused)
		}
		p.Close()
		f.Close()
	}
}
