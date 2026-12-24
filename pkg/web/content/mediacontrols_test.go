package content

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/layout"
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
	for _, k := range []struct{ key, want string }{
		{"Home", "0,1"}, {"ArrowRight", "0.01,1"}, {"ArrowLeft", "0,1"}, {"ArrowDown", "0,0.95"}, {"ArrowUp", "0,1"}, {"ArrowUp", "0,1"}, {"End", "1,1"},
	} {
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
}
