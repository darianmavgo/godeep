package content

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Requests to the host where people sign in to Google, those that its pages
// make to others, and the scripts there have Gomium's own name. Elsewhere it
// is the one that was chosen.
func TestOwnNameWhereItIsWanted(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.Host+r.URL.Path] = r.UserAgent()
		if r.Header.Get("Sec-Ch-Ua") != "" {
			seen[r.Host+r.URL.Path] += " +hints"
		}
		mu.Unlock()
		tell := `<script>fetch("/said?" + [navigator.userAgent.includes("Gomium"), typeof chrome, navigator.userAgentData === undefined, navigator.vendor])</script>`
		switch r.Host + r.URL.Path {
		case "accounts.google.com/":
			_, _ = w.Write([]byte(`<!doctype html><script src="http://static.test/own.js"></script><img src="http://static.test/own.png"><iframe src="http://frame.test/own"></iframe><iframe srcdoc="<p>x"></iframe>` + tell))
		case "frame.test/own", "site.test/":
			_, _ = w.Write([]byte(`<!doctype html><script src="http://static.test` + r.URL.Path + `in.js"></script>` + tell))
		case "site.test/sent":
			http.Redirect(w, r, "http://accounts.google.com/", http.StatusFound)
		case "accounts.google.com/said", "frame.test/said", "site.test/said":
			mu.Lock()
			seen[r.Host+" said"] = r.URL.RawQuery
			mu.Unlock()
		}
	}))
	defer srv.Close()
	f := fetch.New()
	f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	f.Client = nil
	for _, at := range []string{"http://site.test/", "http://site.test/sent"} {
		p, err := LoadWithOptions(t.Context(), at, Options{Fetcher: f, Settle: 300 * time.Millisecond, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		for range 60 {
			p.Tick()
			p.LayoutBox(800, nil)
			time.Sleep(10 * time.Millisecond)
		}
		p.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	chosen := fetch.ResolveUserAgent("chrome")
	for at, want := range map[string]string{
		"site.test/":               chosen,
		"site.test/sent":           chosen,
		"static.test/in.js":        chosen,
		"site.test said":           "false,object,false,Google%20Inc.",
		"accounts.google.com/":     fetch.GomiumUserAgent,
		"accounts.google.com said": "true,undefined,true,",
		"static.test/own.js":       fetch.GomiumUserAgent,
		"static.test/ownin.js":     fetch.GomiumUserAgent,
		"static.test/own.png":      fetch.GomiumUserAgent,
		"frame.test/own":           fetch.GomiumUserAgent,
		"frame.test said":          "true,undefined,true,",
	} {
		got, ok := seen[at]
		if !ok || got != want {
			t.Errorf("%s: %q, want %q", at, got, want)
		}
	}
}
