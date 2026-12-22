package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestLoadWithOptionsFollowsLocationReplaceWithCookie(t *testing.T) {
	var seenCookie string
	var seenReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/search":
			if r.URL.Query().Get("sei") == "" {
				w.Write([]byte(`<!doctype html><html><head><title>Guard</title></head><body>` +
					`<noscript><meta http-equiv="refresh" content="0;url=/nojs"></noscript>` +
					`<script>document.cookie = "SG_SS=token123; path=/"; location.replace("/search?q=golang&sei=ok");</script>` +
					`</body></html>`))
				return
			}
			seenCookie = r.Header.Get("Cookie")
			seenReferer = r.Header.Get("Referer")
			w.Write([]byte(`<!doctype html><html><head><title>golang - Results</title></head><body><main>Search results</main></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	page, err := LoadWithOptions(ctx, srv.URL+"/search?q=golang", Options{
		Fetcher: fetch.New(),
		Settle:  200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer page.Close()

	if !strings.HasSuffix(page.URL, "/search?q=golang&sei=ok") {
		t.Fatalf("final URL = %q, want suffix /search?q=golang&sei=ok", page.URL)
	}
	if page.Title != "golang - Results" {
		t.Fatalf("Title = %q, want %q", page.Title, "golang - Results")
	}
	if !strings.Contains(seenCookie, "SG_SS=token123") {
		t.Fatalf("hop 2 Cookie = %q, want SG_SS=token123", seenCookie)
	}
	if seenReferer == "" {
		t.Fatalf("hop 2 Referer was empty")
	}
	if len(page.Network) < 2 {
		t.Fatalf("Network len = %d, want >= 2 (both hops recorded)", len(page.Network))
	}
}

func TestLoadWithOptionsFollowsMetaRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/start":
			w.Write([]byte(`<!doctype html><html><head><meta http-equiv="refresh" content="0;url=/dest"></head><body>Redirecting</body></html>`))
		case "/dest":
			w.Write([]byte(`<!doctype html><html><head><title>Arrived</title></head><body>Done</body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	page, err := LoadWithOptions(ctx, srv.URL+"/start", Options{Fetcher: fetch.New()})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer page.Close()

	if !strings.HasSuffix(page.URL, "/dest") {
		t.Fatalf("final URL = %q, want /dest", page.URL)
	}
	if page.Title != "Arrived" {
		t.Fatalf("Title = %q, want Arrived", page.Title)
	}
}
