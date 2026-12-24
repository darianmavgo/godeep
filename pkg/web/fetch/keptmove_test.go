package fetch

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// counting serves answer and counts what each path is asked for.
func counting(t *testing.T, answer http.HandlerFunc) (*httptest.Server, func(path string) int) {
	var mu sync.Mutex
	n := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n[r.URL.Path]++
		mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return n[path]
	}
}

// A redirect for good is asked for once, another as long as it says.
func TestRedirectsAreKept(t *testing.T) {
	var plain atomic.Bool
	srv, n := counting(t, func(w http.ResponseWriter, r *http.Request) {
		to := func(status int) { w.Header().Set("Location", "/end"); w.WriteHeader(status) }
		w.Header().Set("Cache-Control", r.URL.Query().Get("cc"))
		switch {
		case r.URL.Path == "/end" || plain.Load():
			fmt.Fprint(w, "end")
		case r.URL.Path == "/301", r.URL.Path == "/301-no", r.URL.Path == "/301-old":
			to(301)
		case r.URL.Path == "/308":
			to(308)
		default:
			to(302)
		}
	})
	f := New()
	get := func(path, cache string) {
		t.Helper()
		r, err := f.Do(onPage("https://a.test/"), Request{URL: srv.URL + path, Dest: "script", Mode: "no-cors", Cache: cache, InitiatorOrigin: "https://a.test"})
		if err != nil || r.URL != srv.URL+"/end" && !plain.Load() || string(r.Body) != "end" {
			t.Fatalf("%s: %v %+v", path, err, r)
		}
	}
	for _, c := range []struct {
		path, name string
		want       int
	}{{"/301", "/301", 1}, {"/308", "/308", 1}, {"/302", "/302", 2}, {"/302-for?cc=max-age=60", "/302-for", 1}, {"/301-no?cc=no-store", "/301-no", 2}, {"/301-old?cc=max-age=0", "/301-old", 2}} {
		get(c.path, "")
		get(c.path, "")
		if n(c.name) != c.want {
			t.Errorf("%s was asked for %d times, want %d", c.path, n(c.name), c.want)
		}
	}
	get("/301", "reload")
	if n("/301") != 2 {
		t.Error("loading again took the kept redirect")
	}
	plain.Store(true)
	get("/301", "reload")
	get("/301", "no-cache")
	if n("/301") != 4 {
		t.Errorf("asked %d times", n("/301"))
	}
	if r, _ := f.Do(onPage("https://a.test/"), Request{URL: srv.URL + "/301", Dest: "script", Mode: "no-cors", InitiatorOrigin: "https://a.test"}); r == nil || r.URL != srv.URL+"/301" {
		t.Errorf("the redirect outlived the answer without one: %+v", r)
	}
}

// Within stale-while-revalidate the old answer comes at once, and the newer one
// after it.
func TestOldWhileRefreshing(t *testing.T) {
	var version atomic.Int32
	hold, over := make(chan struct{}, 9), make(chan struct{})
	var skip atomic.Int64
	clock := func() time.Time { return time.Now().Add(time.Duration(skip.Load())) }
	srv, n := counting(t, func(w http.ResponseWriter, r *http.Request) {
		if version.Load() > 0 {
			select {
			case <-hold:
			case <-over:
			}
		}
		w.Header().Set("Date", clock().UTC().Format(http.TimeFormat))
		w.Header().Set("Cache-Control", "max-age=10, stale-while-revalidate=100")
		fmt.Fprint(w, version.Load())
	})
	t.Cleanup(func() { close(over) })
	f := New()
	f.Now = clock
	get := func(dest string) string {
		t.Helper()
		r, err := f.Do(onPage("https://a.test/"), Request{URL: srv.URL + "/a", Dest: dest, Mode: "no-cors", InitiatorOrigin: "https://a.test"})
		if err != nil {
			t.Fatal(err)
		}
		return string(r.Body)
	}
	get("script")
	version.Store(1)
	skip.Store(int64(20 * time.Second))
	for range 3 {
		if got := get("script"); got != "0" { // without waiting for the server
			t.Fatalf("got %s", got)
		}
	}
	hold <- struct{}{}
	for end := time.Now().Add(5 * time.Second); get("script") != "1"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the newer one never came")
		}
	}
	if n("/a") != 2 {
		t.Errorf("asked %d times, want 2", n("/a"))
	}
	version.Store(2)
	skip.Add(int64(200 * time.Second))
	hold <- struct{}{}
	if got := get("script"); got != "2" {
		t.Errorf("past its time it is still used: %s", got)
	}
	version.Store(3)
	skip.Add(int64(20 * time.Second))
	hold <- struct{}{}
	if got := get("iframe"); got != "3" {
		t.Errorf("a frame got the old one: %s", got)
	}
}

// What is asked for with an Authorization is kept like all else, and an error
// if it says for how long.
func TestAuthorizationAndErrorsAreKept(t *testing.T) {
	srv, n := counting(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		switch r.URL.Path {
		case "/vary":
			w.Header().Set("Vary", "Authorization")
		case "/404":
			w.WriteHeader(404)
		case "/404-now":
			w.Header().Del("Cache-Control")
			w.WriteHeader(404)
		}
	})
	f := New()
	for _, c := range []struct {
		path string
		want int
	}{{"/a", 1}, {"/vary", 2}, {"/404", 1}, {"/404-now", 2}} {
		for range 2 {
			r, err := f.Do(context.Background(), Request{URL: srv.URL + c.path, Header: http.Header{"Authorization": {"Bearer x"}}})
			if (err != nil) != (r != nil && r.StatusCode == 404) {
				t.Errorf("%s: %v %+v", c.path, err, r)
			}
		}
		if n(c.path) != c.want {
			t.Errorf("%s was asked for %d times, want %d", c.path, n(c.path), c.want)
		}
	}
}
