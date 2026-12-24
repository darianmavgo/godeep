package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestFreshUntil(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(http.TimeFormat) }
	for _, c := range []struct {
		name  string
		h     map[string]string
		fresh time.Duration // 0: never
	}{
		{"max-age", map[string]string{"Cache-Control": "public, max-age=600"}, 10 * time.Minute},
		{"max-age less Age", map[string]string{"Cache-Control": "max-age=600", "Age": "100"}, 500 * time.Second},
		{"max-age before Expires", map[string]string{"Cache-Control": "max-age=60", "Expires": at(time.Hour), "Date": at(0)}, time.Minute},
		{"quotes, case", map[string]string{"Cache-Control": `Max-Age="30"`}, 30 * time.Second},
		{"max-age=0", map[string]string{"Cache-Control": "max-age=0", "Expires": at(time.Hour)}, 0},
		{"no-cache", map[string]string{"Cache-Control": "no-cache, max-age=60"}, 0},
		{"Expires", map[string]string{"Expires": at(2 * time.Hour), "Date": at(0)}, 2 * time.Hour},
		{"Expires by the server's clock", map[string]string{"Expires": at(time.Hour), "Date": at(-time.Hour)}, time.Hour},
		{"bad Expires", map[string]string{"Expires": "0", "Last-Modified": at(-time.Hour)}, 0},
		{"a tenth", map[string]string{"Last-Modified": at(-10 * time.Hour), "Date": at(0)}, time.Hour},
		{"Pragma", map[string]string{"Pragma": "no-cache", "Expires": at(time.Hour), "Date": at(0)}, 0},
		{"Pragma beside max-age", map[string]string{"Pragma": "no-cache", "Cache-Control": "max-age=60"}, 0},
		{"immutable beside Pragma", map[string]string{"Pragma": "no-cache", "Cache-Control": "max-age=60, immutable"}, time.Minute},
		{"must-revalidate", map[string]string{"Cache-Control": "must-revalidate", "Last-Modified": at(-10 * time.Hour), "Date": at(0)}, 0},
		{"an old Date", map[string]string{"Cache-Control": "max-age=600", "Date": at(-time.Minute), "Age": "5"}, 9 * time.Minute},
		{"nothing", nil, 0},
	} {
		h := http.Header{}
		for k, v := range c.h {
			h.Set(k, v)
		}
		got := freshUntil(200, h, now)
		if c.fresh == 0 && got.After(now) || c.fresh != 0 && got.Sub(now) != c.fresh {
			t.Errorf("%s: until %v, want %v from %v", c.name, got, c.fresh, now)
		}
	}
}

func onPage(raw string) context.Context {
	u, _ := url.Parse(raw)
	local := &url.URL{Scheme: "http", Host: "localhost"} // where the server is
	return WithClient(WithTopLevel(context.Background(), u, false), local)
}

// An answer that isn't fresh is asked for again by the next page, with what it
// said of its version, and not by the page that has it.
func TestOldAnswersAreAskedFor(t *testing.T) {
	var whole, same atomic.Int32
	var moved atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if moved.Load() && r.URL.Path != "/new.js" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			http.Redirect(w, r, "/new.js", http.StatusFound)
			return
		}
		w.Header().Set("Etag", `"v1"`)
		w.Header().Set("X-Now", time.Now().String())
		if r.Header.Get("If-None-Match") == `"v1"` {
			same.Add(1)
			w.WriteHeader(http.StatusNotModified) // as many servers, without the CORS header
			return
		}
		whole.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/javascript")
		w.Write([]byte("one"))
	}))
	defer srv.Close()
	f := New()
	ask := func(ctx context.Context, dest, cache string) *Response {
		t.Helper()
		r, err := f.Do(ctx, Request{URL: srv.URL + "/a.js", Mode: "cors", Credentials: "same-origin", Dest: dest, Cache: cache, InitiatorOrigin: "https://a.test"})
		if err != nil || string(r.Body) != "one" || r.StatusCode != 200 || r.Type != "cors" || r.Header.Get("Content-Type") != "text/javascript" {
			t.Fatalf("%v %+v", err, r)
		}
		return r
	}
	check := func(what string, w, s int32) {
		t.Helper()
		if whole.Load() != w || same.Load() != s {
			t.Errorf("%s: %d whole answers and %d times still the same, want %d and %d", what, whole.Load(), same.Load(), w, s)
		}
	}
	one, two := onPage("https://a.test/"), onPage("https://a.test/")
	ask(one, "script", "")
	check("first", 1, 0)
	ask(one, "script", "")
	check("a page's second time", 1, 0)
	ask(one, "empty", "")
	check("a script's fetch", 1, 1)
	ask(two, "script", "")
	check("another page", 1, 2)
	ask(two, "empty", "force-cache")
	check("force-cache", 1, 2)
	ask(two, "empty", "reload")
	check("reload", 2, 2)
	ask(two, "empty", "no-store")
	check("no-store", 3, 2)
	ask(onPage("https://b.test/"), "script", "")
	check("a page of another site", 4, 2)
	moved.Store(true)
	ask(onPage("https://a.test/"), "script", "")
	check("an address that leads elsewhere now", 5, 3)
	if _, err := f.Do(two, Request{URL: srv.URL + "/none.js", Mode: "same-origin", Dest: "empty", Cache: "only-if-cached", InitiatorOrigin: srv.URL}); err == nil {
		t.Error("only-if-cached went to the network")
	}
}
