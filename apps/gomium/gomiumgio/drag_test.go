package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

// The mouse drags a slider, and what a page has its own scripts drag.
func TestMouseDrags(t *testing.T) {
	waitLikeTheWindow(t)
	page := writeHTML(t, "drag.html", `<!doctype html><title>x</title><body style="margin:0">
		<input id=s type=range value=0 style="display:block;margin:0;width:116px;height:20px">
		<div id=d style="position:absolute;left:0;top:100px;width:40px;height:40px;background:#f00"></div>
		<script>let on=false;d.onmousedown=()=>on=true;onmouseup=()=>on=false;onmousemove=(e)=>{if(on&&e.buttons===1)d.style.left=(e.clientX-20)+"px"}</script>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			r.frame(20*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
	}
	run(3)
	mouse := func(kind pointer.Kind, x, y float32) {
		b := pointer.ButtonPrimary
		if kind == pointer.Release {
			b = 0
		}
		if kind == pointer.Drag { // that is what a move is while the button is down
			kind = pointer.Move
		}
		r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(x, y)})
		run(3)
	}
	value := func(id string) string {
		n := w.WebPage().Doc.ByID(id)
		if id == "s" {
			return n.Get("value")
		}
		return n.Get("style")
	}
	mouse(pointer.Press, 8, 10)
	mouse(pointer.Drag, 48, 10)
	if v := value("s"); v != "40" {
		t.Errorf("the slider follows the mouse to %q, want 40", v)
	}
	mouse(pointer.Drag, 68, 200)
	mouse(pointer.Release, 68, 200)
	if v := value("s"); v != "60" {
		t.Errorf("the slider is let go at %q, want 60", v)
	}
	mouse(pointer.Press, 20, 120)
	mouse(pointer.Drag, 120, 120)
	mouse(pointer.Release, 220, 120)
	if x, _, _, _, ok := w.WebPage().Rect(w.WebPage().Doc.ByID("d")); !ok || x != 200 {
		t.Errorf("the box is at %v (%s), want 200", x, value("d"))
	}
}
