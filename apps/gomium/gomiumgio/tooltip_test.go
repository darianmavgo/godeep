package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A tooltip comes when the mouse has rested on a button or on what a page gives
// a title, and goes with a click, with the mouse, or after a while.
func TestTooltips(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "file:///"+writeHTML(t, "tip.html", `<!doctype html><body style="margin:0"><p title="of the page" style="margin:0;height:50px">text</p>`))
	win := r.win
	tip := &win.tips
	to := func(x, y float32) { r.pointer(pointer.Move, x, y, 0); r.run() }
	wait := func(d time.Duration) {
		for ; d > 0; d -= 100 * time.Millisecond {
			r.frame(100*time.Millisecond, win.Frame)
		}
	}
	y := float32(stripH) + 23
	to(95, y)
	if tip.shown {
		t.Error("it comes at once")
	}
	wait(600 * time.Millisecond)
	if want := image.Pt(95+tipRight, int(y)+tipBelow); !tip.shown || tip.says != "Reload this page" || tip.area.Min != want {
		t.Errorf("shown %v, %q at %v, want it at %v", tip.shown, tip.says, tip.area, want)
	}
	to(97, y)
	if !tip.shown || tip.area.Min.X != 95+tipRight {
		t.Errorf("it goes, or follows the mouse: %v", tip.area)
	}
	wait(11 * time.Second)
	if tip.shown {
		t.Error("it stays")
	}
	to(1264-23, y) // at the right edge
	wait(600 * time.Millisecond)
	if !tip.shown || tip.area.Max.X != 1264 {
		t.Errorf("beyond the edge: %v, %v", tip.shown, tip.area)
	}
	to(300, float32(win.tab().viewY)+20)
	if tip.shown {
		t.Error("the button's tooltip stays for the page")
	}
	wait(600 * time.Millisecond)
	if !tip.shown || tip.says != "of the page" {
		t.Errorf("the page's: %v, %q", tip.shown, tip.says)
	}
	r.click(300, float32(win.tab().viewY)+20)
	wait(time.Second)
	if tip.shown {
		t.Error("a click leaves it")
	}
	to(300, float32(win.tab().viewY)+200)
	wait(time.Second)
	if tip.says != "" {
		t.Errorf("beside it: %q", tip.says)
	}
}
