package wm

import (
	"image/color"
	"strings"
	"testing"

	"godeep/kernel/style"
)

// Every built-in sheet parses and makes a theme, at both scales.
func TestBuiltinStyles(t *testing.T) {
	names := StyleNames()
	for _, want := range []string{"godeep", "godeep-light", "godeep-night", "omarchy-tokyo-night"} {
		if !strings.Contains(" "+strings.Join(names, " ")+" ", " "+want+" ") {
			t.Errorf("no built-in style %s (have %v)", want, names)
		}
	}
	for _, n := range names {
		s, err := Style(n)
		if err != nil {
			t.Fatal(err)
		}
		if s.Meta["name"] != n {
			t.Errorf("%s.gss says @name %q", n, s.Meta["name"])
		}
		for _, scale := range []int{1, 2} {
			if _, _, err := FromSheet(s, scale); err != nil {
				t.Errorf("%s at %dx: %v", n, scale, err)
			}
		}
	}
	if _, err := Style("nope"); err == nil {
		t.Error("Style(nope) succeeded")
	}
}

func TestGodeepDefault(t *testing.T) {
	s, err := Style("godeep")
	if err != nil {
		t.Fatal(err)
	}
	th, notes, err := FromSheet(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	gopher := color.RGBA{0x00, 0xbc, 0xd7, 0xff}
	charcoal := color.RGBA{0x2b, 0x2d, 0x31, 0xff}
	if th.BarFG != gopher || th.TextFocus != gopher || th.BorderFocus != gopher {
		t.Errorf("text/focus %v %v %v, want the gopher's %v", th.BarFG, th.TextFocus, th.BorderFocus, gopher)
	}
	if th.Background != charcoal || th.ContentBG != charcoal {
		t.Errorf("background %v %v, want charcoal %v", th.Background, th.ContentBG, charcoal)
	}
	if th.Wallpaper != WallpaperIsometric {
		t.Errorf("wallpaper %q, want %s", th.Wallpaper, WallpaperIsometric)
	}
	if th.TopBarH != 56 || th.BorderW != 4 || th.GapsIn != 12 || !th.Tiling || !th.ShowBar || th.CloseButton {
		t.Errorf("sizes at 2x: bar %d border %d gaps %d tiling %v bar %v close %v", th.TopBarH, th.BorderW, th.GapsIn, th.Tiling, th.ShowBar, th.CloseButton)
	}
	if len(notes) != 0 {
		t.Errorf("notes %v", notes)
	}
}

func TestFromSheetOmarchy(t *testing.T) {
	s, err := style.Parse(`
desktop { background: #1a1b26; background-image: "x.webp"; }
window { border-color: #595959aa; corner-radius: 8px; shadow: none; gaps-out: 10px; }
window:focus { border-color: #7aa2f7; }
bar { position: bottom; }`)
	if err != nil {
		t.Fatal(err)
	}
	th, notes, err := FromSheet(s, 1)
	if err != nil {
		t.Fatal(err)
	}
	// #595959 at 0xaa over #1a1b26
	if th.BorderIdle != (color.RGBA{0x44, 0x44, 0x48, 0xff}) {
		t.Errorf("idle border %v", th.BorderIdle)
	}
	if th.BorderFocus != th.BorderFocus2 {
		t.Errorf("one focus color should fill both gradient ends: %v %v", th.BorderFocus, th.BorderFocus2)
	}
	if th.ShadowOff != 0 || th.GapsOut != 10 {
		t.Errorf("shadow %d gaps-out %d", th.ShadowOff, th.GapsOut)
	}
	if th.CornerRadius != 8 {
		t.Errorf("corner radius %d, want 8", th.CornerRadius)
	}
	if len(notes) != 2 {
		t.Errorf("notes %q, want the image and the bar position", notes)
	}
}
