package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"godeep/pkg/web/fetch"
)

// A module is asked for with the page's origin, even where it is the page's own,
// and one that is imported comes from the module that imports it, under the
// policy that one came with.
func TestModuleHeaders(t *testing.T) {
	files := map[string]string{
		"/page": `<!doctype html><meta name=referrer content=origin><script src="/classic.js"></script><script src="/with.js" crossorigin></script>
			<script type=module src="/a/root.js" referrerpolicy="unsafe-url"></script>
			<script type=module>import "/inline.js"; await import("/dynamic.js");</script>`,
		"/a/root.js":  `import "./dep.js"; import "/quiet.js"`,
		"/a/dep.js":   `import "./deep.js"`,
		"/quiet.js":   `import "/fromquiet.js"`,
		"/dynamic.js": `await import("/later.js")`,
	}
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		here := "http://" + r.Host
		got[r.URL.Path] = strings.ReplaceAll(r.Header.Get("Origin")+" "+r.Header.Get("Referer"), here, "~")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/javascript")
		if r.URL.Path == "/page" {
			w.Header().Set("Content-Type", "text/html")
		} else if r.URL.Path == "/quiet.js" {
			w.Header().Set("Referrer-Policy", "no-referrer")
		}
		_, _ = w.Write([]byte(files[r.URL.Path]))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/page?q", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	mu.Lock()
	defer mu.Unlock()
	for path, want := range map[string]string{
		"/classic.js": " ~/", "/with.js": "~ ~/", "/a/root.js": "~ ~/page?q", "/a/dep.js": "~ ~/a/root.js", "/a/deep.js": "~ ~/a/dep.js",
		"/quiet.js": "~ ~/a/root.js", "/fromquiet.js": "~ ", "/inline.js": "~ ~/", "/dynamic.js": "~ ~/", "/later.js": "~ ~/",
	} {
		if have, asked := got[path]; !asked || have != want {
			t.Errorf("%s has %q (asked: %v), want %q", path, have, asked, want)
		}
	}
}
