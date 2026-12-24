package content

import (
	"bytes"
	"embed"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

//go:embed testdata/tracks
var trackFiles embed.FS

// Subtitles of a <track>: what the page writes of the cues, their fragments
// and the events while it plays, pauses and seeks is what it wrote in Chrome.
func TestTextTracks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		if name == "vp8.webm" {
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(vp8WebM))
			return
		}
		if name == "/" {
			name = "page.html"
			w.Header().Set("Content-Type", "text/html")
		}
		b, err := trackFiles.ReadFile("testdata/tracks/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	want, err := trackFiles.ReadFile("testdata/tracks/chrome.txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "done"); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, err = p.EvalV8(t.Context(), `log.join("\n")`); err != nil {
			t.Fatal(err)
		}
	}
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n")
	for i := range max(len(g), len(w)) {
		if i >= len(g) || i >= len(w) || strings.TrimSpace(g[i]) != strings.TrimSpace(w[i]) {
			t.Fatalf("line %d differs from Chrome's; got\n%s", i+1, got)
		}
	}
}
