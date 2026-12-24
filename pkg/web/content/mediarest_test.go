package content

import (
	"bytes"
	_ "embed"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// whiteVideo is 4 s of a white picture, AV1.
//
//go:embed testdata/white.mp4
var whiteVideo []byte

// Before play the length and the first picture are there, and the player
// then rests.
func TestMediaBeforePlay(t *testing.T) {
	var none atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/white.mp4", "/late.mp4", "/posted.mp4":
			http.ServeContent(w, r, "a.mp4", time.Time{}, bytes.NewReader(whiteVideo))
		case "/beep.mp3":
			http.ServeContent(w, r, "a.mp3", time.Time{}, bytes.NewReader(beepMP3))
		case "/parts.mp3": // too long to be read whole before it plays
			http.ServeContent(w, r, "a.mp3", time.Time{}, bytes.NewReader(bytes.Repeat(beepFrames(), 1+restingFile/len(beepFrames()))))
		case "/long.mp3": // and no Range
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write(bytes.Repeat(beepMP3[skipID3(beepMP3):], 1+restingFile/(len(beepMP3)-200)))
		case "/none.mp4":
			none.Add(1)
			http.ServeContent(w, r, "a.mp4", time.Time{}, bytes.NewReader(whiteVideo))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL, `<!doctype html>
		<video id=v controls src=white.mp4></video>
		<video id=second controls><source src=gone.mp4><source src=white.mp4></video>
		<video id=none controls preload=none src=none.mp4></video>
		<audio id=a controls src=beep.mp3></audio><audio id=parts controls src=parts.mp3></audio><audio id=long controls src=long.mp3></audio><div id=d></div>
		<script>const $ = (id) => document.getElementById(id), len = (id) => $(id).duration;
		globalThis.log = []; for (const e of ["loadedmetadata", "loadeddata", "error", "playing"]) $("v").addEventListener(e, () => log.push(e))</script>`,
		Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(js string) string {
		t.Helper()
		s, err := p.EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	until := func(js string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); eval("String("+js+")") != "true"; time.Sleep(2 * time.Millisecond) {
			p.Tick()
			p.LayoutBox(800, nil)
			if time.Now().After(end) {
				t.Fatalf("%s: %v", js, p.Console)
			}
		}
	}
	white := func(id string) bool {
		im, ok := p.picture(p.Doc.ByID(id)).(*mediaPicture)
		return ok && im.frame.Pix[0] > 200
	}
	until(`len("v") > 3.9 && len("second") > 3.9 && len("a") > 3.9 && len("parts") > 900`)
	until(`$("v").videoWidth === 160 && $("v").paused && log.includes("loadeddata")`)
	for end := time.Now().Add(10 * time.Second); (!white("v") || !white("second") || p.HasMedia()) && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
	}
	if !white("v") || !white("second") {
		t.Error("no first picture")
	}
	if p.HasMedia() {
		t.Error("the players don't rest")
	}
	if m := p.Doc.ByID("a").Media; m == nil || m.Playing || m.Length < 3.9 {
		t.Errorf("the controls of the sound: %+v", m)
	}
	if none.Load() != 0 || eval(`String(len("long"))+$("long").error`) != "NaNnull" {
		t.Errorf("preload=none was asked for %d times; the long file: %s", none.Load(), eval(`String(len("long"))+$("long").error`))
	}

	// It plays on from there.
	eval(`$("v").play(); ""`)
	until(`$("v").currentTime > 0.2 && log.join() === "loadedmetadata,loadeddata,playing"`)
	eval(`$("parts").currentTime = 800; $("parts").play(); ""`)
	until(`$("parts").currentTime > 800.2 && !$("parts").seeking`)
	eval(`$("v").pause(); $("parts").pause(); $("long").muted = true; $("long").play(); ""`)
	until(`$("long").currentTime > 0.1 && len("long") > 100`)

	// Elements that come later, with a poster that stays.
	eval(`$("d").innerHTML = '<video id=late controls src=late.mp4></video><video id=posted poster="data:image/gif;base64,R0lGODlhAQABAIAAAP8AAAAAACwAAAAAAQABAAACAkQBADs=" src=posted.mp4></video>'; ""`)
	until(`len("late") > 3.9 && len("posted") > 3.9 && $("posted").readyState > 1`)
	for range 100 {
		p.Tick()
		time.Sleep(time.Millisecond)
	}
	if !white("late") || white("posted") {
		t.Errorf("late: %v, instead of the poster: %v", white("late"), white("posted"))
	}
	eval(`$("posted").play(); ""`)
	until(`$("posted").currentTime > 0.1`)
	if !white("posted") {
		t.Error("the poster stays while it plays")
	}
	for _, c := range p.Console {
		if !strings.Contains(c.Text, "gone.mp4") {
			t.Log(c.Text)
		}
	}
}
