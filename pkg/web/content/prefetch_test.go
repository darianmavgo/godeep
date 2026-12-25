package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLinkPrefetch has links that prefetch ask as Chromium 162 does, count an answer
// of any status as loaded, and heed the page's policy.
func TestLinkPrefetch(t *testing.T) {
	asked := make(chan *http.Request, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'")
			_, _ = w.Write([]byte(`<!doctype html><link rel=prefetch href=/a.js><link rel=prefetch as=script href=/b.js crossorigin>
<link rel=prefetch href=https://other.test/c.js><script>var got = "";
const l = document.createElement("link"); l.rel = "prefetch"; l.href = "/gone.js";
l.onload = () => got += "load"; l.onerror = () => got += "error"; document.head.append(l);</script>`))
		case "/a.js", "/b.js", "/gone.js":
			asked <- r
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	seen := map[string]http.Header{}
	for len(seen) < 3 {
		select {
		case r := <-asked:
			seen[r.URL.Path] = r.Header
		case <-time.After(10 * time.Second):
			t.Fatalf("asked only for %d of 3", len(seen))
		}
	}
	for path, want := range map[string][2]string{"/a.js": {"no-cors", "text/html,"}, "/b.js": {"cors", "application/signed-exchange;v=b3;q=0.7,*/*;q=0.8"}, "/gone.js": {"no-cors", "text/html,"}} {
		h := seen[path]
		if h.Get("Sec-Purpose") != "prefetch" || h.Get("Sec-Fetch-Dest") != "empty" || h.Get("Sec-Fetch-Mode") != want[0] || !strings.HasPrefix(h.Get("Accept"), want[1]) {
			t.Errorf("%s: %v", path, h)
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		v, err := p.EvalV8(t.Context(), "got")
		if err != nil {
			t.Fatal(err)
		}
		if v == "load" {
			break
		}
		if v != "" || time.Now().After(end) {
			t.Fatalf("the link of a missing file: %q, want load", v)
		}
	}
}
