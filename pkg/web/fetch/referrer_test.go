package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

// Chromium's default referrer policy, strict-origin-when-cross-origin.
func TestReferrerHeaderPolicy(t *testing.T) {
	cases := []struct{ referrer, target, want string }{
		// Same origin: the full URL without fragment or credentials.
		{"https://news.ycombinator.com/item?id=1#c2", "https://news.ycombinator.com/news.css?v=1", "https://news.ycombinator.com/item?id=1"},
		{"https://user:pw@a.example/p/q?x=1", "https://a.example/img.png", "https://a.example/p/q?x=1"},
		{"https://a.example", "https://a.example/s.js", "https://a.example/"},
		{"http://a.example/x", "http://a.example/y", "http://a.example/x"},
		// Cross origin, same or better security: the origin only.
		{"https://en.wikipedia.org/wiki/Go?a=b", "https://upload.wikimedia.org/x.png", "https://en.wikipedia.org/"},
		{"https://github.com/golang/go", "https://github.githubassets.com/a.css", "https://github.com/"},
		{"http://a.example/x", "https://cdn.example/y", "http://a.example/"},
		{"https://a.example:8443/x", "https://a.example/y", "https://a.example:8443/"},
		{"https://a.example/x", "http://a.example/y", ""}, // a different scheme is cross-origin, and a downgrade
		// Downgrade: nothing.
		{"https://a.example/x", "http://cdn.example/y", ""},
		// Non-HTTP referrers send nothing.
		{"file:///tmp/page.html", "https://cdn.example/y", ""},
		{"about:blank", "https://cdn.example/y", ""},
		{"", "https://cdn.example/y", ""},
	}
	for _, tc := range cases {
		target, err := url.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := ReferrerHeader(tc.referrer, target); got != tc.want {
			t.Errorf("ReferrerHeader(%q, %q) = %q, want %q", tc.referrer, tc.target, got, tc.want)
		}
	}
}

// GetFrom sends the policy's Referer, keeps an explicit one, and a redirect
// to another origin is re-checked on that hop.
func TestGetFromSendsReferer(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen["other"+r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, other.URL+"/landed", http.StatusFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	f := New()
	page := srv.URL + "/article?id=7#top"
	if _, err := f.GetFrom(ctx, srv.URL+"/style.css", page); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GetFrom(ctx, other.URL+"/img.png", page); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GetFrom(ctx, srv.URL+"/redirect", page); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do(ctx, Request{URL: srv.URL + "/explicit", Referrer: page, Header: http.Header{"Referer": {srv.URL + "/mine"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Get(ctx, srv.URL+"/nav"); err != nil {
		t.Fatal(err)
	}

	srvOrigin := srv.URL + "/"
	want := map[string]string{
		"/style.css":    srv.URL + "/article?id=7",
		"other/img.png": srvOrigin,
		"/redirect":     srv.URL + "/article?id=7",
		"other/landed":  srvOrigin,
		"/explicit":     srv.URL + "/mine",
		"/nav":          "",
	}
	mu.Lock()
	defer mu.Unlock()
	for k, w := range want {
		if got, ok := seen[k]; !ok || got != w {
			t.Errorf("%s: Referer = %q (seen %v), want %q", k, got, ok, w)
		}
	}
}

func TestDefaultAcceptLanguageEnglish(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Accept-Language")
	}))
	defer srv.Close()

	f := New()
	if _, err := f.Get(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if got != "en-US,en;q=0.9" {
		t.Fatalf("Accept-Language = %q, want %q", got, "en-US,en;q=0.9")
	}
}

func TestRedirectPreservesOriginalReferer(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Referer")
		mu.Unlock()
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/mid", http.StatusFound)
		case "/mid":
			http.Redirect(w, r, "/end", http.StatusFound)
		}
	}))
	defer srv.Close()

	f := New()
	// Navigation with no initial Referer must not synthesize one across redirects.
	if _, err := f.Get(context.Background(), srv.URL+"/start"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	for _, p := range []string{"/start", "/mid", "/end"} {
		if got := seen[p]; got != "" {
			t.Errorf("no-referer %s: Referer = %q, want empty", p, got)
		}
	}
	seen = map[string]string{}
	mu.Unlock()

	// Navigation with an initial Referer preserves that original Referer across redirects.
	orig := srv.URL + "/origin-page"
	if _, err := f.GetFrom(context.Background(), srv.URL+"/start", orig); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []string{"/start", "/mid", "/end"} {
		if got := seen[p]; got != orig {
			t.Errorf("with-referer %s: Referer = %q, want %q", p, got, orig)
		}
	}
}
