package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Subresources (style sheets, scripts, images, frames, CSS url()s) carry the
// Referer Chromium sends under strict-origin-when-cross-origin, and the
// Network log records it for godev webref netdiff.
func TestSubresourceReferer(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	record := func(prefix string, r *http.Request) {
		mu.Lock()
		seen[prefix+r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
	}
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("cdn", r)
		switch r.URL.Path {
		case "/lib.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`window.libLoaded = true;`))
		case "/cdn.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`p { color: red; }`))
		}
	}))
	defer cdn.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("", r)
		switch r.URL.Path {
		case "/site.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`body { margin: 0; }`))
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`window.appLoaded = true;`))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><head>
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="` + cdn.URL + `/cdn.css">
<script src="/app.js"></script>
<script src="` + cdn.URL + `/lib.js"></script>
</head><body><p>hi</p></body></html>`))
		}
	}))
	defer srv.Close()

	p, err := LoadWithOptions(context.Background(), srv.URL+"/page?q=1#frag", Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	full := srv.URL + "/page?q=1"
	want := map[string]string{
		"/page":       "", // the navigation itself has no referrer
		"/site.css":   full,
		"/app.js":     full,
		"cdn/cdn.css": srv.URL + "/",
		"cdn/lib.js":  srv.URL + "/",
	}
	mu.Lock()
	for k, w := range want {
		if got, ok := seen[k]; !ok || got != w {
			t.Errorf("%s: Referer = %q (requested %v), want %q", k, got, ok, w)
		}
	}
	mu.Unlock()

	logged := map[string]string{}
	for _, e := range p.Network {
		logged[e.URL] = e.Referer
	}
	if got := logged[srv.URL+"/app.js"]; got != full {
		t.Errorf("Network log Referer for app.js = %q, want %q", got, full)
	}
	if got := logged[cdn.URL+"/lib.js"]; got != srv.URL+"/" {
		t.Errorf("Network log Referer for lib.js = %q, want %q", got, srv.URL+"/")
	}
}
