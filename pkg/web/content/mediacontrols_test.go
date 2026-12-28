package content

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/layout"
)

// Clicks on the controls that the browser draws play a real file.
func TestAudioControls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Write(beepAudio)
	}))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", `<!doctype html><audio id=a controls src="/beep.mp4"></audio>`,
		Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	n := p.Doc.ByID("a")
	click := func(kind string, along float64) {
		t.Helper()
		b := layout.FindBox(p.LayoutBox(800, nil), n)
		if b == nil {
			t.Fatal("the player has no box")
		}
		for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
			if m.Kind == kind {
				p.Click(b.X+m.X+along*m.W, b.Y+m.Y+m.H/2, nil)
				return
			}
		}
		t.Fatalf("no %s", kind)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		for !ok() {
			p.Tick()
			if ctx.Err() != nil {
				t.Fatalf("%s: %+v, %v", what, n.Media, p.Console)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	click("mute", 0.5)
	if n.Media == nil || !n.Media.Muted || n.Media.Playing {
		t.Fatalf("mute before playing: %+v", n.Media)
	}
	click("play", 0.5)
	until("plays", func() bool { return n.Media.Playing && n.Media.Length > 1 && n.Media.At > 0 })
	if !n.Media.Muted {
		t.Error("playing took mute off")
	}
	click("mute", 0.5)
	if n.Media.Muted {
		t.Error("still muted")
	}
	click("play", 0.5)
	until("pauses", func() bool { return !n.Media.Playing })
	click("timeline", 0.5)
	until("seeks", func() bool { return math.Abs(n.Media.At-n.Media.Length/2) < 0.05 })
	// The time line has the focus, and takes all arrows.
	for _, k := range []struct{ key, want string }{
		{"Home", "0,1"}, {"ArrowUp", "0.01,1"}, {"ArrowDown", "0,1"}, {"", ""}, {"ArrowRight", "0.01,1"}, {"ArrowLeft", "0,1"}, {"ArrowDown", "0,0.95"}, {"ArrowUp", "0,1"}, {"ArrowUp", "0,1"}, {"End", "1,1"},
	} {
		if k.key == "" { // from here on the element itself
			p.focusPlayer(playerPart{})
			continue
		}
		if res := p.KeyDown(n, KeyInputEvent{Key: k.key}); res.Default {
			t.Errorf("%s scrolls the page", k.key)
		}
		if got, err := p.EvalV8(t.Context(), "Math.round(a.currentTime / a.duration * 1000) / 1000 + ',' + a.volume"); err != nil || got != k.want {
			t.Errorf("%s: %s, want %s (%v)", k.key, got, k.want, err)
		}
	}
	click("timeline", 0.5)
	until("seeks again", func() bool { return math.Abs(n.Media.At-n.Media.Length/2) < 0.05 })
	at := n.Media.At
	click("menu", 0.5)
	p.Tick()
	if n.Media.Playing || n.Media.At != at {
		t.Errorf("the menu button did %+v", n.Media)
	}
	p.CloseMenu()

	// The slider for the volume opens beside the mute button. What is held
	// follows the mouse wherever that goes, and the page hears of no click.
	place := func(kind string) (x, y, w float64, ok bool) {
		b := layout.FindBox(p.LayoutBox(800, nil), n)
		for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
			if m.Kind == kind {
				return b.X + m.X, b.Y + m.Y + m.H/2, m.W, true
			}
		}
		return 0, 0, 0, false
	}
	if _, _, _, ok := place("volume"); ok {
		t.Error("the slider is open")
	}
	x, y, w, _ := place("mute")
	p.MouseMove(x+w/2, y)
	x, y, w, ok := place("volume")
	if !ok {
		t.Fatalf("no slider: %+v", n.Media)
	}
	says := func(js, want string) {
		t.Helper()
		if got, err := p.EvalV8(t.Context(), js); err != nil || got != want {
			t.Errorf("%s: %s, want %s (%v)", js, got, want, err)
		}
	}
	says("globalThis.clicks = 0; addEventListener('click', () => clicks++); a.muted = true; clicks", "0")
	p.MouseMove(x+w/2, y)
	p.Wheel(x+w/2, y, 0, 40, false, time.Now())
	says("a.volume.toFixed(2) + ',' + a.muted", "0.00,false")
	p.Wheel(x+w/2, y, 0, -40, false, time.Now())
	says("a.volume.toFixed(2)", "0.10")
	p.Press(x+w/2, y, nil)
	says("a.volume + ',' + a.muted", "0.5,false")
	p.MouseMove(x-300, y+200)
	says("a.volume", "0")
	p.MouseMove(x+300, y-200)
	p.Release(x+300, y-200, nil)
	says("a.volume + ',' + a.paused + ',' + clicks", "1,true,0")
	if _, _, _, ok := place("volume"); !ok {
		t.Error("the slider closes while it has the focus")
	}
	p.focusPlayer(playerPart{})
	if _, _, _, ok := place("volume"); ok {
		t.Error("the slider stays open")
	}
	click("play", 0.5)
	until("plays again", func() bool { return n.Media.Playing })
	x, y, w, _ = place("timeline")
	p.Press(x+w/2, y, nil)
	says("a.paused", "true")
	p.MouseMove(x-10, y+100)
	says("a.currentTime", "0")
	p.Release(x-10, y+100, nil)
	says("a.paused + ',' + clicks", "false,0")

	// The page hears of keys while the element has the focus, and of none while
	// a button does. Enter and the space bar work either way.
	says("globalThis.keys = 0; addEventListener('keydown', () => keys++, true); keys", "0")
	key := func(k KeyInputEvent, want string) {
		t.Helper()
		p.KeyDown(n, k)
		p.KeyUp(n, k)
		says("a.paused + ',' + a.muted + ',' + keys + ',' + clicks", want)
	}
	enter, space := KeyInputEvent{Key: "Enter"}, KeyInputEvent{Key: " ", Text: " "}
	p.focusPlayer(playerPart{})
	key(enter, "true,false,1,0")
	key(space, "false,false,2,0")
	key(space, "true,false,3,0")
	click("mute", 0.5)
	key(enter, "true,false,3,0")
	key(space, "true,true,3,0")
	key(KeyInputEvent{Key: "ArrowUp"}, "true,true,3,0")
	p.focusPlayer(playerPart{})
	p.KeyDown(n, KeyInputEvent{Key: "ArrowUp"})
	says("a.volume + ',' + a.muted", "0.05,false") // from none, as the slider shows it
}
