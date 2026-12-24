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
