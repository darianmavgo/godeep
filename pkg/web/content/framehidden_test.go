package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestAllows(t *testing.T) {
	const f = "media-playback-while-not-visible"
	for allow, want := range map[string]bool{
		"":                             true,
		"autoplay 'none'":              true,
		f + " 'none'":                  false,
		"autoplay *; " + f + " 'none'": false,
		"MEDIA-playback-while-not-visible 'NONE'": false,
		f:                     true,
		f + " *":              true,
		f + " 'src'":          true,
		f + " 'self'":         false,
		f + " https://b.test": true,
		f + " https://c.test": false,
	} {
		if got := allows(allow, f, "https://a.test", "https://b.test", true); got != want {
			t.Errorf("%q: %v", allow, got)
		}
	}
	if !allows(f+" 'self'", f, "https://a.test", "https://a.test", true) {
		t.Error("'self' of its own origin")
	}
}

// In a frame that can't be seen nothing plays, if the page says so. What was
// playing stops.
func TestHiddenFrameMedia(t *testing.T) {
	const inner = `<audio id=a loop src="/a.mp4"></audio><script>
		const a = document.getElementById("a");
		a.onplay = a.onpause = (e) => parent.log.push(e.type);
	</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/a.mp4":
			http.ServeContent(w, r, "a.mp4", time.Time{}, strings.NewReader(string(beepAudio)))
		case r.URL.Path == "/in":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(inner))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<iframe id=f src="/in" allow="media-playback-while-not-visible 'none'"></iframe><script>
				var log = [], f = document.getElementById("f");
				const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
				const play = () => f.contentWindow.a.play().then(() => log.push("plays"), (e) => log.push(e.name));
				onload = async () => {
					await play();
					f.style.visibility = "hidden"; await sleep(100);
					await play();
					f.style.visibility = ""; await sleep(100);
					await play();
					f.style.height = 0; f.style.border = 0; await sleep(100);
					await play();
					document.title = log.join();
				};
			</script>`))
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: fetch.New(), WallClock: true, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "play,plays,pause,NotAllowedError,play,plays,pause,NotAllowedError"
	got := ""
	for end := time.Now().Add(10 * time.Second); got == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		p.LayoutBox(800, nil)
		if n := p.Doc.First("title"); n != nil {
			got = n.TextContent()
		}
	}
	if got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
