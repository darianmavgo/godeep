package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// What is asked for again, and how, by what the answer said: as Chromium does.
func TestKeptByChromiumsRules(t *testing.T) {
	var got http.Header
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		got = r.Header.Clone()
		h := w.Header()
		h.Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/etag":
			h.Set("Etag", `"v"`)
		case "/modified":
			h.Set("Last-Modified", time.Now().Add(-10*time.Hour).UTC().Format(http.TimeFormat))
		case "/page":
			h.Set("Content-Type", "text/html")
			h.Set("Cache-Control", "max-age=600")
			h.Set("Etag", `"v"`)
		case "/old":
			h.Set("Content-Type", "text/html")
		case "/vary":
			h.Set("Cache-Control", "max-age=600")
			h.Set("Vary", "RSC, Accept-Encoding")
			h.Set("Etag", `"v"`)
			h.Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		case "/cookie":
			h.Set("Cache-Control", "max-age=600")
			h.Set("Vary", "Cookie")
		case "/star":
			h.Set("Cache-Control", "max-age=600")
			h.Set("Vary", "*")
		case "/nostore":
			h.Set("Cache-Control", "no-store")
			h.Set("Etag", `"v"`)
		}
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(r.URL.Path + r.Header.Get("Rsc")))
	}))
	defer srv.Close()
	f := New()
	f.SetCookieJar(cookies.NewCookieJar())
	page := func() context.Context { return onPage("https://a.test/") } // another one each time
	ask := func(ctx context.Context, path, cache, rsc string) string {
		t.Helper()
		was := n
		r := Request{URL: srv.URL + path, Mode: "cors", Dest: "empty", InitiatorOrigin: srv.URL, Cache: cache, Header: http.Header{}}
		if rsc != "" {
			r.Header.Set("RSC", rsc)
		}
		res, err := f.Do(ctx, r)
		if err != nil || res.StatusCode != 200 || string(res.Body) != path+rsc {
			t.Fatalf("%s: %v %+v", path, err, res)
		}
		switch {
		case n == was:
			return "kept"
		case got.Get("If-None-Match") != "" && got.Get("If-Modified-Since") != "":
			return "asked by both"
		case got.Get("If-None-Match") != "":
			return "asked by etag"
		case got.Get("If-Modified-Since") != "":
			return "asked by date"
		}
		return "loaded"
	}
	for _, c := range []struct{ path, cache, rsc, want string }{
		{"/etag", "", "", "loaded"}, {"/etag", "", "", "asked by etag"}, {"/etag", "force-cache", "", "kept"}, {"/etag", "reload", "", "loaded"},
		{"/modified", "", "", "loaded"}, {"/modified", "", "", "kept"}, // an hour
		{"/page", "", "", "loaded"}, {"/page", "", "", "kept"}, {"/page", "no-cache", "", "asked by etag"},
		{"/old", "", "", "loaded"}, {"/old", "", "", "loaded"}, {"/old", "force-cache", "", "kept"},
		{"/vary", "", "", "loaded"}, {"/vary", "", "", "kept"},
		{"/star", "", "", "loaded"}, {"/star", "", "", "loaded"}, {"/star", "force-cache", "", "loaded"},
		{"/nostore", "", "", "loaded"}, {"/nostore", "force-cache", "", "loaded"},
		{"/cookie", "", "", "loaded"}, {"/cookie", "", "", "kept"},
	} {
		if got := ask(page(), c.path, c.cache, c.rsc); got != c.want {
			t.Errorf("%s %q: %s, want %s", c.path, c.cache, got, c.want)
		}
	}
	u, _ := url.Parse(srv.URL)
	f.Cookies.SetCookies(u, []*http.Cookie{{Name: "who", Value: "b"}})
	if got := ask(page(), "/cookie", "", ""); got != "loaded" {
		t.Errorf("with another cookie: %s", got)
	}
	// Another value of the header is asked for by the ETag alone, and what
	// comes then takes the place.
	f.PurgeCache()
	ask(page(), "/vary", "", "")
	was := n
	res, err := f.Do(page(), Request{URL: srv.URL + "/vary", Mode: "cors", Dest: "empty", InitiatorOrigin: srv.URL, Header: http.Header{"Rsc": {"1"}}})
	if err != nil || n != was+1 || got.Get("If-None-Match") == "" || got.Get("If-Modified-Since") != "" || res.StatusCode != 200 {
		t.Errorf("another value: %v %+v %v", err, res, got)
	}
	// A page: asked for as itself, again, and gone back to.
	for _, c := range []struct{ cache, control, how string }{{"", "", "kept"}, {"no-cache", "max-age=0", "asked"}, {"force-cache", "", "kept"}} {
		if c.cache == "" {
			if _, err := f.Get(t.Context(), srv.URL+"/page"); err != nil {
				t.Fatal(err)
			}
		}
		was := n
		res, err := f.Do(t.Context(), Request{URL: srv.URL + "/page", Cache: c.cache})
		if err != nil || (n == was) != (c.how == "kept") || c.how == "asked" && (got.Get("Cache-Control") != c.control || got.Get("If-None-Match") == "") || string(res.Body) != "/page" {
			t.Errorf("a page, %q: %v, %d requests, %v", c.cache, err, n-was, got)
		}
	}
}
