package fetch

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/mode"
)

// TestRowsOfTheNetwork changes the rows of browser_settings that
// tools/modecheck TestEveryRow can't see the effect of.
func TestRowsOfTheNetwork(t *testing.T) {
	t.Run("request.search_capabilities", func(t *testing.T) {
		f := New()
		f.SetMode(mode.Chromium().With("request.search_capabilities", "7.7"))
		u, _ := url.Parse("https://www.google.com/")
		h := http.Header{}
		f.tellSearchVersion(t.Context(), h, u, true)
		if got := h.Get("Chrome-Search-Capabilities-Version"); got != "7.7" {
			t.Errorf("%q", got)
		}
	})
	t.Run("connection.per_host", func(t *testing.T) {
		var now, most atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			n := now.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(20 * time.Millisecond)
			now.Add(-1)
		}))
		defer srv.Close()
		for value, want := range map[string]int32{"2": 2, "5": 5} {
			most.Store(0)
			f := New()
			f.SetMode(mode.Chromium().With("connection.per_host", value))
			var wg sync.WaitGroup
			for i := range 15 {
				wg.Go(func() { _, _ = f.Get(t.Context(), srv.URL+"/"+value+string(rune('a'+i))) })
			}
			wg.Wait()
			f.Close()
			if most.Load() != want {
				t.Errorf("%s: %d at once", value, most.Load())
			}
		}
	})
	t.Run("connection.idle_seconds", func(t *testing.T) {
		closed := make(chan bool, 4)
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
			if s == http.StateClosed {
				closed <- true
			}
		}
		srv.Start()
		defer srv.Close()
		f := New()
		defer f.Close()
		f.SetMode(mode.Chromium().With("connection.idle_seconds", "1"))
		if _, err := f.Get(t.Context(), srv.URL); err != nil {
			t.Fatal(err)
		}
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("the connection is still there after 5 s")
		}
	})
	t.Run("dns.cache_seconds", func(t *testing.T) {
		f := New()
		defer f.Close()
		f.SetMode(mode.Chromium().With("dns.cache_seconds", "7"))
		f.client()
		if _, err := f.dns.lookup(t.Context(), "localhost"); err != nil {
			t.Fatal(err)
		}
		if left := time.Until(f.dns.entries["localhost"].expires); left > 7*time.Second || left < 5*time.Second {
			t.Errorf("an answer is kept for %v", left)
		}
	})
	t.Run("http3.broken_seconds", func(t *testing.T) {
		now := time.Now()
		f := New()
		defer f.Close()
		f.Now = func() time.Time { return now }
		f.SetMode(mode.Chromium().With("http3.broken_seconds", "9"))
		u, _ := url.Parse("https://a.test/")
		f.markH3Failed(u)
		if got := f.altSvcStore().records["a.test"].failUntil.Sub(now); got != 9*time.Second {
			t.Errorf("not tried again for %v", got)
		}
	})
}
