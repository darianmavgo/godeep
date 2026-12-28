package gomiumgio

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// With Shift held the mouse pinches the page of an emulated device: what is under it as it
// goes down stays there, and then a finger or the wheel moves what is shown.
func TestToolsPinch(t *testing.T) {
	const doc = `data:text/html,<title>x</title><meta name=viewport content="width=device-width"><body style="margin:0"><div style="height:3000px;background:linear-gradient(red,blue)"><div style="position:absolute;left:190px;top:290px;width:20px;height:20px;background:lime"></div></div>` +
		`<div style="position:fixed;left:0;top:0;width:60px;height:40px;background:white">bar</div>` +
		`<script>function now(){const v=visualViewport;return [v.scale,v.offsetLeft,v.offsetTop,scrollX,scrollY,innerWidth].map(n=>n.toFixed(2)).join(" ")}</script>`
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), doc)
	tab := r.win.tab()
	settled := func() {
		for range 60 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(3 * time.Millisecond)
		}
	}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled()
	x, y := r.toolsButton("Toggle device toolbar")
	r.click(x, y+float32(tab.tools.tab.viewY))
	r.toolsSay("Dimensions")
	settled()
	k, wide := tab.web.cacheScale, r.eval(`innerWidth.toFixed(2)`)
	t.Logf("shown %v at %d,%d, scale %v, %s wide", tab.viewSize, tab.viewX, tab.viewY, k, wide)
	is := func(want string) {
		t.Helper()
		if got := r.eval(`now()`); got != want {
			t.Errorf("the page says %s, want %s", got, want)
		}
	}
	is("1.00 0.00 0.00 0.00 0.00 " + wide)
	at := func(kind pointer.Kind, x, y float32, b pointer.Buttons, mods key.Modifiers) {
		r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(float32(tab.viewX)+x, float32(tab.viewY)+y), Modifiers: mods})
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(3 * time.Millisecond)
	}
	drag := func(mods key.Modifiers, x, from, to float32) {
		at(pointer.Move, x, from, 0, mods)
		at(pointer.Press, x, from, pointer.ButtonPrimary, mods)
		for y := from; y != to; {
			y += max(-10, min(10, to-y))
			at(pointer.Move, x, y, pointer.ButtonPrimary, mods)
		}
		if mods != 0 {
			shot(t, r.win, "pinching", image.Pt(1264, 892))
		}
		at(pointer.Release, x, to, 0, mods)
		settled()
	}
	lime := func(cx, cy float64) bool {
		x, y := int(cx*k), int(cy*k)
		img := shot(t, r.win, "pinched", image.Pt(1264, 892))
		c := img.RGBAAt(tab.viewX+x, tab.viewY+y)
		return c.G > 200 && c.R < 80 && c.B < 80
	}
	if !lime(200, 300) {
		t.Error("the mark isn't there before")
	}
	px, py := float32(200*k), float32(300*k)
	drag(key.ModShift, px, py, py-150)
	s := math.Exp(0.3)
	is(fmt.Sprintf("%.2f %.2f %.2f 0.00 0.00 %s", s, 200-200/s, 300-300/s, wide))
	if !lime(200, 300) || !lime(200+12, 300) || lime(200+16, 300) {
		t.Error("the mark isn't as large as it should be, or not where it was")
	}
	if was, k := k, tab.web.cacheScale; math.Abs(k-was*s) > 0.01 {
		t.Errorf("the window paints it at %v", k)
	}
	r.press("C", key.ModCtrl|key.ModShift) // the mark's own highlight
	settled()
	at(pointer.Move, px, py, 0, 0)
	settled()
	img := shot(t, r.win, "pinched-inspect", image.Pt(1264, 892))
	if in, out := img.RGBAAt(tab.viewX+int((200+12)*k), tab.viewY+int(300*k)), img.RGBAAt(tab.viewX+int((200+16)*k), tab.viewY+int(300*k)); in.B < 80 || out.B > 80 {
		t.Errorf("the highlight isn't on the mark: %v in it, %v beside it", in, out)
	}
	r.press("C", key.ModCtrl|key.ModShift)
	settled()
	was := tab.web.scrollY
	r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(float32(tab.viewX)+px, float32(tab.viewY)+py), Scroll: f32.Pt(0, 100)})
	settled()
	if math.Abs(tab.web.scrollY-was-100/(k*s)) > 1.5 {
		t.Errorf("the wheel moves it from %v to %v", was, tab.web.scrollY)
	}
	drag(key.ModShift, px, py-150, py+100)
	is("1.00 0.00 0.00 0.00 0.00 " + wide)
}
