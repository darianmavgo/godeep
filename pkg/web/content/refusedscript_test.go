package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Scripts of a type that isn't JavaScript's leave Chromium's words in the console, with a
// link to the script.
func TestRefusedScriptsAreNoted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		switch r.URL.Path {
		case "/":
			h.Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<script src=/gone.js></script><script src=/strict.js></script><script src=/picture.js></script><script src=/lax.js></script>
<script type=module src=/module.js></script><body>-`)
		case "/gone.js":
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusNotFound)
		case "/strict.js":
			h.Set("Content-Type", "text/plain")
			h.Set("X-Content-Type-Options", "nosniff")
		case "/picture.js":
			h.Set("Content-Type", "image/png")
		default:
			h.Set("Content-Type", "text/plain")
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := []string{
		"network /gone.js Failed to load resource: the server responded with a status of 404 (Not Found)",
		"security /gone.js Refused to execute script from '/gone.js' because its MIME type ('text/plain') is not executable, and strict MIME type checking is enabled.",
		"security /strict.js Refused to execute script from '/strict.js' because its MIME type ('text/plain') is not executable, and strict MIME type checking is enabled.",
		"security /picture.js Refused to execute script from '/picture.js' because its MIME type ('image/png') is not executable.",
		`javascript /module.js Failed to load module script: Expected a JavaScript-or-Wasm module script but the server responded with a MIME type of "text/plain". Strict MIME type checking is enforced for module scripts per HTML spec.`,
	}
	var got []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		p.Tick()
		got = got[:0]
		p.devtoolsMu.Lock()
		for _, e := range p.notes {
			got = append(got, strings.ReplaceAll(e.Source+" "+e.URL+" "+e.Text, srv.URL, ""))
		}
		p.devtoolsMu.Unlock()
		if len(got) >= len(want) {
			break
		}
	}
	slices.Sort(got) // the module comes when it comes
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
