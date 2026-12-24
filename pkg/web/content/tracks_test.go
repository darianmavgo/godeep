package content

import (
	"bytes"
	"embed"
	"image"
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

// Subtitles that show are drawn over the video, where Chrome has them: from
// the bottom up, above the controls, and where their settings say. The picture
// keeps its shape in a wider video.
func TestSubtitlesShow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/vp8.webm" {
			http.ServeContent(w, r, "vp8.webm", time.Time{}, bytes.NewReader(vp8WebM))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><body style="margin:0"><video id=v width=640 height=360 muted src=vp8.webm></video><script>
			let ready = ""; const t = v.addTextTrack("captions"); t.mode = "showing";
			for (const [text, o] of [["Bear is <b>coming</b> and <i>soon</i> <u>under</u>", {}], ["Second cue\nof two lines", {}], ["left at the top", { line: 1, align: "start" }]]) t.addCue(Object.assign(new VTTCue(0, 9, text), o));
			v.onloadedmetadata = () => { v.currentTime = 1; }; v.onseeked = () => setTimeout(() => { ready = "ready"; }, 50);
		</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true, ViewportWidth: 700, ViewportHeight: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(js string) string {
		s, err := p.EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	im := image.NewNRGBA(image.Rect(0, 0, 700, 400))
	show := func() {
		for range 20 {
			p.Tick()
			time.Sleep(5 * time.Millisecond)
		}
		p.RenderViewport(im, 1, nil)
	}
	// dark is from where to where the row y has what a subtitle has behind it.
	dark := func(y int) (from, to int) {
		for x := range 640 {
			if c := im.NRGBAAt(x, y); max(c.R, c.G, c.B) <= 60 {
				if to == 0 {
					from = x
				}
				to = x + 1
			}
		}
		return from, to
	}
	for end := time.Now().Add(10 * time.Second); eval("ready") == "" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	show()
	if a, b := im.NRGBAAt(40, 200), im.NRGBAAt(600, 200); a.R != 255 || a.G != 255 || b.R != 255 || b.G != 255 {
		t.Errorf("beside the picture it's %v and %v, want the page's white", a, b)
	}
	from, to := dark(342)
	if mid := (from + to) / 2; to-from < 200 || to-from > 320 || mid < 317 || mid > 323 {
		t.Errorf("the last line is from %d to %d", from, to)
	}
	if a, b := dark(302); b-a < 60 || b-a > 130 || b-a >= to-from {
		t.Errorf("the second subtitle is from %d to %d", a, b)
	}
	if c := im.NRGBAAt(2, 22); max(c.R, c.G, c.B) > 60 {
		t.Errorf("at the top left it's %v", c)
	}
	eval(`t.mode = "hidden"; ""`)
	show()
	if a, b := dark(342); b != 0 {
		t.Errorf("hidden and still there, from %d to %d", a, b)
	}
}
