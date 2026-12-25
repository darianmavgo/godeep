package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A page without a body yet isn't shown, but its scripts go on.
func TestScriptsGoOnBeforeThePageIsShown(t *testing.T) {
	var went, before atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
			}
			w.Header().Set("Content-Type", "text/javascript")
		case "/quick":
		case "/went":
			went.Store(true)
		default:
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><title>x</title><script>fetch('/quick').then(()=>setTimeout(()=>fetch('/went'),1))</script><script src=/slow.js></script><p>x")
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{WallClock: true, Settle: 100 * time.Millisecond, OnLive: func(*Page) func(func()) bool {
		before.Store(went.Load())
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !before.Load() {
		t.Error("its scripts have waited until the page was shown")
	}
}
