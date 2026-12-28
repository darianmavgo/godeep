package content

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/layout"
)

// What the menu for a right click has to know of videos, sounds and iframes,
// and what it does with them.
func TestContextMenuOf(t *testing.T) {
	files := http.FileServer(http.Dir("testdata"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/frame.html" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><body style="margin:0"><a href="/in">in the frame</a><script>parent.loads = (parent.loads || 0) + 1</script>`))
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", `<!doctype html><body style="margin:0"><style>video, audio, iframe { display: block; width: 300px; height: 100px; border: 0 }</style>
		<video id=v src="vp8.webm"></video><audio id=a controls loop src="beep.wav"></audio><video id=s src="beep.wav" controls></video><video id=n></video><video id=x src="none.webm"></video>
		<iframe id=f src="frame.html" onload="frameLoaded = true"></iframe>`, Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 700, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.Tick()
		p.LayoutBox(800, nil)
		ready, _ := p.EvalV8(t.Context(), `v.readyState > 1 && a.readyState > 1 && s.readyState > 1 && !!x.error && !!globalThis.frameLoaded`)
		if ready == "true" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the files don't come")
		}
	}
	at := func(y float64) *ContextMenu {
		t.Helper()
		p.PressOther(20, y, RightButton, nil)
		m := p.ReleaseOther(20, y, RightButton, nil).Menu
		if m == nil {
			t.Fatalf("no menu at %v", y)
		}
		return m
	}
	for _, c := range []struct {
		y                                                 float64
		media, src                                        string
		loops, canLoop, controls, canControl, save, shown bool
	}{
		{50, "video", "/vp8.webm", false, true, false, true, true, true},
		{150, "audio", "/beep.wav", true, true, true, false, true, false},
		{250, "audio", "/beep.wav", false, true, true, false, true, false},
		{350, "", "", false, false, false, false, false, false},
		{450, "video", "/none.webm", false, false, false, false, false, false},
	} {
		m := at(c.y)
		if m.Media != c.media || strings.TrimPrefix(m.Src, srv.URL) != c.src || m.Loops != c.loops || m.CanLoop != c.canLoop ||
			m.Controls != c.controls || m.CanControl != c.canControl || m.CanSave != c.save || m.Shown != c.shown {
			t.Errorf("at %v: %q %s, loops %v %v, controls %v %v, file %v, picture %v", c.y, m.Media, m.Src, m.Loops, m.CanLoop, m.Controls, m.CanControl, m.CanSave, m.Shown)
		}
	}

	m := at(50)
	if img, name := m.Picture(); img == nil || img.Bounds().Size() == (image.Point{}) || !strings.HasPrefix(name, "videoframe_") {
		t.Errorf("the picture of the video: %v, %q", img != nil, name)
	}
	m.Loop()
	m.ShowControls()
	said, _ := p.EvalV8(t.Context(), `v.loop + " " + v.controls`)
	if v := p.Doc.ByID("v"); said != "true false" || !layout.HasControls(v) {
		t.Errorf("the video: loop and the attribute controls are %v, controls are shown: %v", said, layout.HasControls(v))
	}
	if m = at(50); !m.Loops || !m.Controls {
		t.Errorf("the next menu: %v %v", m.Loops, m.Controls)
	}
	m.ShowControls()
	if layout.HasControls(p.Doc.ByID("v")) {
		t.Error("the controls stay")
	}

	m = at(505)
	if m.Frame != srv.URL+"/frame.html" || m.Link != srv.URL+"/in" || m.From.Referrer != srv.URL+"/frame.html" {
		t.Errorf("in the frame: %q, link %q, from %q", m.Frame, m.Link, m.From.Referrer)
	}
	m.ReloadFrame()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if n, _ := p.EvalV8(t.Context(), `loads === 2`); n == "true" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the frame isn't loaded again")
		}
	}
}
