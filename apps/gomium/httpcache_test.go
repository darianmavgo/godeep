package gomium

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// What one run fetches, the next has: whole, or to be asked for with its version.
func TestKeepOnDisk(t *testing.T) {
	var hits, same atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/css")
		switch r.URL.Path {
		case "/fresh":
			w.Header().Set("Cache-Control", "max-age=600")
		case "/etag":
			w.Header().Set("Etag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				same.Add(1)
				w.Header().Set("Cache-Control", "max-age=600")
				w.WriteHeader(http.StatusNotModified)
				return
			}
		case "/none":
		case "/nostore":
			w.Header().Set("Cache-Control", "no-store, max-age=600")
		case "/cookie":
			w.Header().Set("Cache-Control", "max-age=600")
			w.Header().Set("Set-Cookie", "a=b")
		case "/vary":
			w.Header().Set("Cache-Control", "max-age=600")
			w.Header().Set("Vary", "Accept-Encoding, User-Agent")
		case "/page":
			w.Header().Set("Cache-Control", "max-age=600")
			w.Header().Set("Content-Type", "text/html")
		}
		fmt.Fprint(w, "body of "+r.URL.Path)
	}))
	defer srv.Close()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	run := func(site, agent string, paths ...string) (asked int32) {
		t.Helper()
		f := fetch.New()
		if agent != "" {
			f.SetUserAgent(agent)
		}
		stop := KeepOnDisk(f, st, func(_ string, fn func(context.Context)) { go fn(t.Context()) })
		before := hits.Load()
		page, _ := url.Parse(site)
		ctx := fetch.WithClient(fetch.WithTopLevel(t.Context(), page, false), &url.URL{Scheme: "http", Host: "localhost"}) // as the server
		for _, p := range paths {
			r, err := f.Do(ctx, fetch.Request{URL: srv.URL + p, Mode: "no-cors", Dest: "style", InitiatorOrigin: site})
			if err != nil || string(r.Body) != "body of "+p {
				t.Fatalf("%s: %v %+v", p, err, r)
			}
		}
		<-stop()
		return hits.Load() - before
	}
	const site = "https://a.test"
	if n := run(site, "", "/fresh", "/etag", "/none", "/nostore", "/cookie", "/vary", "/page"); n != 7 {
		t.Errorf("the first run asked %d times", n)
	}
	for _, c := range []struct {
		site, agent, path string
		asked, same       int32
	}{
		{site, "", "/fresh", 0, 0},
		{site, "", "/etag", 1, 1},
		{site, "", "/etag", 0, 0}, // which the 304 has made fresh
		{site, "", "/none", 1, 0},
		{site, "", "/nostore", 1, 0},
		{site, "", "/cookie", 0, 0},
		{site, "", "/page", 0, 0},
		{site, "", "/vary", 0, 0},
		{site, "Other/1", "/vary", 1, 0},
		{"https://b.test", "", "/fresh", 1, 0},
	} {
		was := same.Load()
		if n := run(c.site, c.agent, c.path); n != c.asked || same.Load()-was != c.same {
			t.Errorf("%s for %s %s: asked %d times, %d of them still the same; want %d and %d", c.path, c.site, c.agent, n, same.Load()-was, c.asked, c.same)
		}
	}
	withPassword := strings.Replace(srv.URL, "://", "://me:secret@", 1)
	f := fetch.New()
	stop := KeepOnDisk(f, st, func(_ string, fn func(context.Context)) { go fn(t.Context()) })
	if _, err := f.Get(t.Context(), withPassword+"/fresh"); err != nil {
		t.Fatal(err)
	}
	<-stop()
	total, err := st.Hash().Total(t.Context())
	if err != nil || total.Entries != 6 { // fresh for two sites, etag, cookie, vary, page
		t.Errorf("%+v %v", total, err)
	}
}

// Redirects are kept from one run to the next too, and what is forgotten in one
// is gone in the next.
func TestMovesAndForgettingOnDisk(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
			return
		}
		w.Header().Set("Content-Type", "text/css")
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprint(w, "new")
	}))
	defer srv.Close()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	run := func(path string, forget bool) int32 {
		t.Helper()
		f := fetch.New()
		stop := KeepOnDisk(f, st, func(_ string, fn func(context.Context)) { go fn(t.Context()) })
		before := hits.Load()
		page, _ := url.Parse("https://a.test")
		ctx := fetch.WithClient(fetch.WithTopLevel(t.Context(), page, false), &url.URL{Scheme: "http", Host: "localhost"})
		r, err := f.Do(ctx, fetch.Request{URL: srv.URL + path, Mode: "no-cors", Dest: "style", InitiatorOrigin: "https://a.test"})
		if err != nil || string(r.Body) != "new" || r.URL != srv.URL+"/new" {
			t.Fatalf("%s: %v %+v", path, err, r)
		}
		if forget {
			f.ForgetKept(srv.URL)
		}
		<-stop()
		return hits.Load() - before
	}
	if n := run("/new", false); n != 1 {
		t.Errorf("the first run asked %d times", n)
	}
	if n := run("/old", false); n < 1 {
		t.Errorf("the second run asked %d times", n)
	}
	if n := run("/new", false); n != 0 {
		t.Errorf("the third run asked %d times", n)
	}
	old := run("/old", true)
	if n := run("/old", false); n != 2 {
		t.Errorf("after forgetting it asked %d times, before %d", n, old)
	}
	if old > 1 { // only what comes after the redirect may be asked for
		t.Errorf("a kept redirect asked %d times", old)
	}
}

// By the arithmetic of Chromium's PreferredCacheSize, for what Windows (200 MB)
// and a Mac (800 MB) want.
func TestPreferredCache(t *testing.T) {
	for _, c := range []struct{ available, want, size int64 }{
		{50, 200, 40}, {300, 200, 80}, {1000, 200, 100}, {5000, 200, 200},
		{50, 800, 40}, {300, 800, 80}, {1000, 800, 200}, {3000, 800, 600}, {5000, 800, 800},
	} {
		if got := preferredCache(c.available<<20, c.want<<20) >> 20; got != c.size {
			t.Errorf("%d MB of %d: %d, want %d", c.want, c.available, got, c.size)
		}
	}
}
