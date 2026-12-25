package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestZoomBubble(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	b, w := &win.zoomed, win.tab()
	check := func(what string, open bool, percent int) {
		t.Helper()
		if w.ZoomPercent() != percent || (b.tab != nil) != open {
			t.Errorf("%s: open %v at %d%%, want %v at %d%%", what, b.tab != nil, w.ZoomPercent(), open, percent)
		}
	}
	click := func(name string) {
		t.Helper()
		at := b.at[name]
		p := at.Min.Add(at.Max).Div(2)
		r.click(float32(p.X), float32(p.Y)+float32(stripH))
		r.run()
	}
	lens := func() { // beside the star
		o := w.omni.rect
		r.click(float32(o.Max.X-56), float32(o.Min.Y+o.Dy()/2)+float32(stripH))
		r.run()
	}
	late := func(d time.Duration) {
		b.end = b.end.Add(-d)
		r.run()
	}

	r.press("0", key.ModShortcut)
	r.run()
	check("nothing changed", false, 100)
	r.press("-", key.ModShortcut)
	r.run()
	check("Ctrl+-", true, 90)
	late(zoomShown - 500*time.Millisecond)
	check("before its time", true, 90)
	late(zoomShown)
	check("after its time", false, 90)

	lens()
	check("the lens", true, 90)
	r.run()
	if !b.end.IsZero() {
		t.Error("opened by the lens, it goes by itself")
	}
	click("in")
	check("+", true, 100)
	click("reset")
	check("Reset at 100%", true, 100)
	click("in")
	click("in")
	check("+ twice", true, 125)
	shot(t, win, "zoom", image.Pt(900, 300))
	r.run()
	click("out")
	check("-", true, 110)
	click("reset")
	check("Reset", true, 100)
	lens()
	check("the lens closes it", false, 100)

	r.press("+", key.ModShortcut)
	r.run()
	check("Ctrl++", true, 110)
	r.click(300, 300)
	r.run()
	check("a press beside it", false, 110)

	if onMac {
		return
	}
	turn := func(y float32) {
		r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(300, 300), Scroll: f32.Pt(0, y), Modifiers: key.ModCtrl})
		r.run()
	}
	one := float32(notch(layout.Context{Metric: unit.Metric{PxPerDp: 1}}))
	turn(-one)
	check("a notch up", true, 125)
	turn(one / 4)
	check("a quarter", true, 125)
	turn(one / 4)
	check("half a notch", true, 110)
	turn(2 * one)
	check("two notches", true, 90)
	if w.web.scrollY != 0 {
		t.Error("the page was scrolled too")
	}
}
