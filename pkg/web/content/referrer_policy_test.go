package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A page's fetch()/XHR Referer is the document URL (not its <base href>),
// reduced by the page's <meta name="referrer"> or Referrer-Policy header.
func TestJSFetchRefererFollowsDocumentAndPolicy(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			mu.Lock()
			got[r.URL.Query().Get("from")] = r.Header.Get("Referer")
			mu.Unlock()
			_, _ = io.WriteString(w, "ok")
		case "/app/page":
			w.Header().Set("Content-Type", "text/html")
			meta := ""
			switch r.URL.Query().Get("p") {
			case "meta":
				meta = `<meta name="referrer" content="origin">`
			case "header":
				w.Header().Set("Referrer-Policy", "no-referrer")
			}
			_, _ = io.WriteString(w, `<!doctype html><html><head><base href="/app/">`+meta+`</head><body>
				<script>fetch("/api?from=`+r.URL.Query().Get("p")+`");</script></body></html>`)
		}
	}))
	defer srv.Close()

	for _, p := range []string{"none", "meta", "header"} {
		page, err := LoadWithOptions(context.Background(), srv.URL+"/app/page?p="+p, Options{Fetcher: fetch.New(), WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			page.Tick()
			mu.Lock()
			_, ok := got[p]
			mu.Unlock()
			if ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		_ = page.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	want := map[string]string{
		"none":   srv.URL + "/app/page?p=none",
		"meta":   srv.URL + "/",
		"header": "",
	}
	for p, w := range want {
		r, ok := got[p]
		if !ok {
			t.Errorf("%s: fetch never arrived", p)
			continue
		}
		if r != w {
			t.Errorf("%s: Referer %q, want %q", p, r, w)
		}
	}
}
