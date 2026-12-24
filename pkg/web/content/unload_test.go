package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Listeners for unload are turned away, as in Chromium 162, unless the page's
// header asks for them.
func TestUnloadListeners(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/asks" {
			w.Header().Set("Permissions-Policy", "camera=(), unload=(self)")
		}
		_, _ = w.Write([]byte(`<!doctype html><script>addEventListener("unload", () => 0); onunload = () => 0; onunload = null; addEventListener("pagehide", () => 0); onunload = () => 0;</script>`))
	}))
	defer srv.Close()
	for path, want := range map[string]struct {
		said int
		kind string
	}{"/": {3, "object"}, "/asks": {0, "function"}} {
		p, err := LoadWithOptions(t.Context(), srv.URL+path, Options{ViewportWidth: 400, ViewportHeight: 300})
		if err != nil {
			t.Fatal(err)
		}
		said := 0
		for _, c := range p.Console {
			if strings.HasPrefix(c.Text, "Permissions policy violation: unload is not allowed in this document.") && c.Level == "error" {
				said++
			}
		}
		if said != want.said {
			t.Errorf("%s: told %d times, want %d: %v", path, said, want.said, p.Console)
		}
		evals(t, p, [][2]string{{`typeof onunload`, want.kind}})
		_ = p.Close()
	}
}
