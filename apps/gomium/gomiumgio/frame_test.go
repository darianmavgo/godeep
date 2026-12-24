package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
)

// The strip is the window's title bar: its free part moves the window, its
// tabs and buttons don't, and the window's own buttons are at its right end.
func TestStripIsTitleBar(t *testing.T) {
	page := writeHTML(t, "one.html", `<!doctype html><title>One</title><p>one</p>`)
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		w := open(t, page).win
		maximized, active, did := false, true, ""
		var free image.Rectangle
		w.opt.Close = func() { did += "close " }
		w.opt.Frame = &Frame{
			Buttons:   true,
			Maximized: func() bool { return maximized },
			Active:    func() bool { return active },
			Minimize:  func() { did += "minimize " },
			Maximize:  func() { did += "maximize "; maximized = !maximized },
			Free:      func(r image.Rectangle) { free = r },
		}
		r := newRig(image.Pt(int(1200*scale), int(800*scale)))
		r.scale = scale
		run := func() { r.frame(16*time.Millisecond, w.Frame); r.frame(16*time.Millisecond, w.Frame) }
		run()
		at := func(what string, x, y float32, want system.Action) {
			t.Helper()
			if got, _ := r.router.ActionAt(f32.Pt(x*scale, y*scale)); got != want {
				t.Errorf("scale %v, %s at %v,%v: %v, want %v", scale, what, x, y, got, want)
			}
		}
		// Where they are in a Chromium 162 window of this width.
		at("minimize", 1085, 20, system.ActionMinimize)
		at("maximize", 1131, 20, system.ActionMaximize)
		at("close", 1177, 20, system.ActionClose)
		at("close", 1199, 39, system.ActionClose)
		at("left of minimize", 1060, 20, system.ActionMove)
		at("the free part", 700, 20, system.ActionMove)
		at("a tab", 100, 20, 0)
		at("the tab search", 20, 20, 0)
		at("+", 40+232+6+14, 20, 0)
		at("the toolbar", 700, 60, 0)
		at("the page", 700, 400, 0)
		at("above the buttons, where the window is resized", 1177, 0, system.ActionMove)
		if want := image.Rect(int(306*scale), 0, int(1063*scale), int(40*scale)); !free.In(want.Inset(-2)) || !want.In(free.Inset(-2)) {
			t.Errorf("scale %v: free %v, want %v", scale, free, want)
		}
		if t.Failed() {
			return
		}

		click := func(x, y float32) { r.click(x*scale, y*scale); run() }
		click(1085, 20)
		click(1131, 20)
		at("restore, at the edge of the screen", 1131, 0, system.ActionUnmaximize)
		at("a tab, at the edge of the screen", 100, 0, 0)
		click(1131, 0)
		click(1177, 20)
		if did != "minimize maximize maximize close " {
			t.Errorf("the buttons did %q", did)
		}
		// Pressed there and let go elsewhere is no click.
		r.pointer(pointer.Move, 1177*scale, 20*scale, 0)
		r.pointer(pointer.Press, 1177*scale, 20*scale, pointer.ButtonPrimary)
		r.pointer(pointer.Move, 700*scale, 20*scale, pointer.ButtonPrimary)
		r.pointer(pointer.Release, 700*scale, 20*scale, 0)
		run()
		if did != "minimize maximize maximize close " {
			t.Errorf("let go elsewhere: %q", did)
		}
		// Hovered until the mouse is gone from the window.
		r.pointer(pointer.Move, 1177*scale, 20*scale, 0)
		run()
		if !w.frameBtns[frameClose].Hovered() {
			t.Error("close isn't hovered under the mouse")
		}
		r.pointer(pointer.Move, -1, -1, 0)
		run()
		if w.frameBtns[frameClose].Hovered() {
			t.Error("close is still hovered with the mouse gone")
		}
		active = false
		run()
		settle(t, w)
	}
}

// However many tabs there are, some of the strip is left to move the window
// by, and + is clear of the buttons.
func TestStripKeepsGrabHandle(t *testing.T) {
	page := writeHTML(t, "one.html", `<!doctype html><title>One</title><p>one</p>`)
	w := open(t, page).win
	var free image.Rectangle
	w.opt.Frame = &Frame{Buttons: true, Free: func(r image.Rectangle) { free = r }}
	for range 20 {
		w.openTab(page, true)
	}
	settle(t, w)
	r := newRig(image.Pt(800, 600))
	r.frame(16*time.Millisecond, w.Frame)
	r.frame(16*time.Millisecond, w.Frame)
	if free.Dx() < 42 || free.Max.X != 800-137 || w.plusRect.Max.X > free.Min.X {
		t.Errorf("free %v with + at %v", free, w.plusRect)
	}
	settle(t, w)
}
