package content

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// A click on the picture pauses or plays, two fill the screen and leave it
// again, and the controls get out of the way of a video that plays.
func TestPlayerFullScreen(t *testing.T) {
	film, err := os.ReadFile("testdata/live.webm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "live.webm"), film, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTMLWithOptions(t.Context(), "file:///"+filepath.ToSlash(dir)+"/page.html", `<!doctype html><body style="margin:0">
		<video id=v src="live.webm" muted loop controls width=400 height=300 style="display:block"></video>
		<script>const v = document.getElementById("v"); v.muted = true</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true, Fullscreen: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	n := p.Doc.ByID("v")
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			p.Tick()
			p.LayoutBox(800, nil)
			if time.Now().After(end) {
				t.Fatalf("%s: %+v, %v", what, n.Media, p.Console)
			}
		}
	}
	is := func(js string) func() bool {
		return func() bool {
			got, err := p.EvalV8(t.Context(), "String("+js+")")
			if err != nil {
				t.Fatal(err)
			}
			return got == "true"
		}
	}
	at := func(kind string) (x, y float64) {
		b := layout.FindBox(p.LayoutBox(800, nil), n)
		for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
			if m.Kind == kind {
				return b.X + m.X + m.W/2, b.Y + m.Y + m.H/2
			}
		}
		t.Fatalf("no %s", kind)
		return
	}
	until("loads", is("v.readyState > 1 && v.videoWidth > 0"))
	p.Click(200, 50, nil)
	if !is("v.paused")() {
		t.Error("it plays before a second click can come")
	}
	until("plays", func() bool { return n.Media.Playing })
	p.Click(200, 50, nil)
	if !is("v.paused")() {
		t.Error("a click doesn't pause it")
	}
	p.Click(200, 50, nil)
	until("goes full", func() bool { return p.Fullscreen() && n.State&dom.Full != 0 })
	until("plays on", is("!v.paused"))
	x, y := at("fullscreen")
	p.Click(x, y, nil)
	until("the button leaves", func() bool { return !p.Fullscreen() && is("document.fullscreenElement === null")() })
	x, y = at("fullscreen")
	if is("v.setAttribute('controlslist', 'nofullscreen')")(); p.Fullscreen() {
		t.Error("full again")
	}
	p.Click(x, y, nil)
	if p.Fullscreen() {
		t.Error("the button works though the page doesn't want it")
	}

	pl := p.mediaEls.players[p.JSDOM.ID(n)]
	past := func() { pl.showUntil = time.Now().Add(-time.Second) }
	away := func() bool { p.Tick(); return n.Media.Away }
	if past(); away() {
		t.Error("the controls went from under the mouse")
	}
	p.MouseMove(200, 50)
	if away() {
		t.Error("the controls went at once")
	}
	past()
	until("the controls go", away)
	if _, cursor := p.HoverInfo(200, 50); cursor != "none" {
		t.Errorf("the mouse shows: %q", cursor)
	}
	if p.MouseMove(200, 50); !away() {
		t.Error("the controls came though the mouse didn't move")
	}
	if p.MouseMove(201, 50); away() {
		t.Error("the controls stay away")
	}
	p.MouseMove(600, 50)
	until("the controls go with the mouse", away)
	is("v.pause()")()
	until("the controls come with a pause", func() bool { return !away() })
}
