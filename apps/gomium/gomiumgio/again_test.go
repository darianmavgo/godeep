package gomiumgio

import (
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Back shows the answer that is kept, however old; reload and the same address
// typed again ask the site, with max-age=0, as Chromium does.
func TestLoadedAgain(t *testing.T) {
	s := newWebSite(t)
	var mu sync.Mutex
	var controls []string
	s.at("app.test/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		controls = append(controls, r.Header.Get("Cache-Control"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, wide+`<title>first</title><a id=go href="/next">go</a>`)
	})
	s.page("app.test/next", wide+`<title>next</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	w := b.win.tab()
	b.title("first")
	check := func(what string, n int, last string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(controls) != n || controls[n-1] != last {
			t.Errorf("%s: the site was asked with %q, want %d times and %q last", what, controls, n, last)
		}
	}
	check("opened", 1, "")
	b.click("go")
	b.title("next")
	w.goBack(-1)
	b.title("first")
	check("Back", 1, "")
	settled := func(what string, n int) {
		t.Helper()
		if !b.wait(5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(controls) >= n && !w.loading }) {
			t.Fatalf("%s: not loaded", what)
		}
		check(what, n, "max-age=0")
	}
	w.reload()
	settled("reload", 2)
	w.navigate("https://app.test/", true)
	settled("typed again", 3)
}
