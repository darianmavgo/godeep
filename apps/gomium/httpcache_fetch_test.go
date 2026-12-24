package gomium

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A real HTTP server on the host's loopback, and godeep.db on a RAM volume.
func cacheServer(t *testing.T) (*httptest.Server, *atomic.Int64, *atomic.Int64) {
	var hits, notModified atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/fresh", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprint(w, "fresh body")
	})
	mux.HandleFunc("/etag", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") == `"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fmt.Fprint(w, "etag body")
	})
	mux.HandleFunc("/vary", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=600")
		w.Header().Set("Vary", "User-Agent")
		fmt.Fprint(w, "for "+r.UserAgent())
	})
	mux.HandleFunc("/nostore", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, "secret")
	})
	mux.HandleFunc("/strict", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=0, must-revalidate")
		w.Header().Set("ETag", `"s"`)
		fmt.Fprint(w, "strict")
	})
	mux.HandleFunc("/blob/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=600")
		n := 300
		if strings.HasSuffix(r.URL.Path, "big") {
			n = 1200
		}
		fmt.Fprint(w, strings.Repeat("x", n))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s, &hits, &notModified
}

func TestCachedFetch(t *testing.T) {
	ctx := context.Background()
	srv, hits, notModified := cacheServer(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	fetch := CachedFetch(st, srv.Client(), "Gomium/test", 1<<20)
	get := func(path string) string {
		t.Helper()
		b, err := fetch(ctx, srv.URL+path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return string(b)
	}
	count := func(path string, want int64, do func()) {
		t.Helper()
		before := hits.Load()
		do()
		if got := hits.Load() - before; got != want {
			t.Errorf("%s: %d requests, want %d", path, got, want)
		}
	}

	count("/fresh", 1, func() { get("/fresh"); get("/fresh"); get("/fresh#section") })
	count("/etag", 2, func() {
		if get("/etag") != "etag body" || get("/etag") != "etag body" {
			t.Error("etag body")
		}
	})
	if notModified.Load() != 1 {
		t.Errorf("%d 304s, want 1", notModified.Load())
	}
	count("/nostore", 2, func() { get("/nostore"); get("/nostore") })

	other := CachedFetch(st, srv.Client(), "Other/1", 1<<20)
	count("/vary", 2, func() {
		get("/vary")
		get("/vary")
		if b, _ := other(ctx, srv.URL+"/vary"); string(b) != "for Other/1" {
			t.Errorf("Vary: got %q", b)
		}
	})

	// Offline, a stale copy is an error, not the page.
	get("/strict")
	srv.Close()
	if _, err := fetch(ctx, srv.URL+"/strict"); err == nil {
		t.Error("must-revalidate entry served offline")
	}
	if b, err := fetch(ctx, srv.URL+"/etag"); err == nil {
		t.Errorf("stale entry served offline: %q", b)
	}
}

func TestCachedFetchEvicts(t *testing.T) {
	ctx := context.Background()
	srv, hits, _ := cacheServer(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	const max = 8000 // about 20 entries of 300 bytes and their keys
	if err := settings.ForPackage[CacheConfig](st, ConfigPackage).Put(ctx, "cache", CacheConfig{MaxBytes: max}); err != nil {
		t.Fatal(err)
	}
	fetch := CachedFetch(st, srv.Client(), "Gomium/test", 1<<20)
	for i := range 60 {
		if _, err := fetch(ctx, fmt.Sprintf("%s/blob/%d", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
		tot, _ := st.Hash().Total(ctx)
		if tot.Bytes > max {
			t.Fatalf("after %d: %d bytes cached, over %d", i, tot.Bytes, max)
		}
	}
	// The newest are there, the oldest gone.
	before := hits.Load()
	fetch(ctx, srv.URL+"/blob/59")
	fetch(ctx, srv.URL+"/blob/0")
	if got := hits.Load() - before; got != 1 {
		t.Errorf("%d requests for the newest and the oldest, want 1 (the oldest)", got)
	}
	// Over an eighth of the cache: fetched, never kept.
	fetch(ctx, srv.URL+"/blob/big")
	before = hits.Load()
	fetch(ctx, srv.URL+"/blob/big")
	if hits.Load()-before != 1 {
		t.Error("an entry over max/8 was kept")
	}
}

func TestCacheKey(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:p@ex.com/a?b=1#frag": "https://ex.com/a?b=1",
		"https://ex.com/":               "https://ex.com/",
	} {
		if got := cacheKey(in); got != want {
			t.Errorf("cacheKey(%q) = %q, want %q", in, got, want)
		}
	}
}
