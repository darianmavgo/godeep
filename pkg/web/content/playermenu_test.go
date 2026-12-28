package content

import (
	"image"
	"image/png"
	"os"
	"strconv"
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

// The menu of the player's own controls: speeds, captions, with the mouse and
// with keys.
func TestPlayerMenu(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", `<!doctype html><body style="margin:0"><video id=v controls preload=none src="/none.mp4" width=400 height=300 style="display:block"></video>
		<script>
		globalThis.out = [];
		const v = document.getElementById("v");
		for (const l of ["English", ""]) v.addTextTrack("subtitles", l, l ? "en" : "");
		v.addEventListener("ratechange", () => out.push(v.playbackRate));
		document.addEventListener("click", (e) => out.push("click " + e.target.id));
		</script>`, Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	n := p.Doc.ByID("v")
	button := func() (x, y float64) {
		b := layout.FindBox(p.LayoutBox(800, nil), n)
		for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
			if m.Kind == "menu" {
				return b.X + m.X + m.W/2, b.Y + m.Y + m.H/2
			}
		}
		t.Fatal("no button")
		return
	}
	says := func() (list []string) {
		if p.player != nil {
			for _, it := range p.player.items {
				list = append(list, it.TextContent())
			}
		}
		return list
	}
	expect := func(what string, want ...string) {
		t.Helper()
		got := says()
		if len(got) != len(want) {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %q, want %q", what, got, want)
			}
		}
	}
	take := func(i int) {
		t.Helper()
		p.LayoutBox(800, nil)
		x, y, w, h, ok := p.player.page.Rect(p.player.items[i])
		if !ok {
			t.Fatal("no item")
		}
		if x < 0 || y < 0 || x+w > 400 || y+h > 300 {
			t.Errorf("item %d at %v,%v %vx%v", i, x, y, w, h)
		}
		p.Click(x+w/2, y+h/2, nil)
	}
	open := func() { x, y := button(); p.Click(x, y, nil) }
	ask := func(js, want string) {
		t.Helper()
		if got, err := p.EvalV8(t.Context(), js); err != nil || got != want {
			t.Errorf("%s: %s, want %s (%v)", js, got, want, err)
		}
	}
	open()
	expect("menu", "Captions", "Playback speed")
	x, y := button() // the menu lies over all of it but its edge
	p.Click(x+22, y, nil)
	expect("closed by its button")
	open()
	take(1)
	speeds := []string{"Options", "0.25", "0.5", "0.75", "Normal", "1.25", "1.5", "1.75", "2"}
	expect("speeds", speeds...)
	if p.LayoutBox(800, nil); p.player.hot != 4 {
		t.Errorf("marked: %d", p.player.hot)
	}
	take(5)
	expect("after a speed")
	ask("v.playbackRate + ' ' + v.defaultPlaybackRate", "1.25 1.25")
	open()
	take(1)
	if p.LayoutBox(800, nil); p.player.hot != 5 {
		t.Errorf("marked: %d", p.player.hot)
	}
	p.player.mark(0)
	if p.ScrollMenu(-5, -5, 10) || p.player != nil {
		t.Error("scrolling the page leaves the menu open")
	}
	open()
	key := func(k string) { p.KeyDown(n, KeyInputEvent{Key: k}) }
	key("Enter")
	expect("captions", "Options", "Off", "English", "Track 2")
	key("ArrowDown")
	key("Enter")
	ask("[...v.textTracks].map((t) => t.mode).join()", "showing,hidden")
	open()
	expect("with captions", "CaptionsEnglish", "Playback speed")
	key("Enter")
	key("ArrowUp")
	key("ArrowUp")
	key("ArrowUp")
	key("Enter")
	expect("back", "CaptionsEnglish", "Playback speed")
	if out := os.Getenv("PLAYERMENU_PNG"); out != "" {
		for i, js := range []string{"1", "document.documentElement.style.colorScheme = 'dark'; 1"} {
			ask(js, "1")
			dst := image.NewNRGBA(image.Rect(0, 0, 800, 640))
			p.RenderViewport(dst, 2, nil)
			f, err := os.Create(out + strconv.Itoa(i) + ".png")
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, dst)
			f.Close()
			key("ArrowDown")
			key("Enter")
		}
		p.LayoutBox(800, nil)
	}
	key("Escape")
	expect("Escape")
	open()
	p.Click(700, 500, nil)
	expect("a click beside it")
	ask("v.setAttribute('controlslist', 'noplaybackrate'); 1", "1")
	open()
	expect("without speeds", "CaptionsEnglish")
	ask("v.remove(); 1", "1")
	p.LayoutBox(800, nil)
	expect("without a player")
}
