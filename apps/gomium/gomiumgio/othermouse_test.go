package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/pointer"
)

// The page hears of the right and the middle button, the middle one opens a
// link in a tab of its own, and neither does what a click does.
func TestOtherButtons(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "other.html", `<!doctype html><body style="margin:0"><a id=a href="next.html" style="display:block;height:100px">a</a><button id=b style="display:block;height:100px;width:200px">b</button>
		<script>const L = []; for (const t of ["mousedown", "mouseup", "click", "auxclick", "contextmenu"]) addEventListener(t, (e) => L.push(t + e.button));</script>`))
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
	}
	run(4)
	for _, c := range []struct {
		button pointer.Buttons
		y      float32
		heard  string
		tabs   int
	}{
		{pointer.ButtonSecondary, 50, "mousedown2 mouseup2 auxclick2 contextmenu2", 1},
		{pointer.ButtonTertiary, 150, "mousedown1 mouseup1 auxclick1", 1},
		{pointer.ButtonPrimary, 150, "mousedown0 mouseup0 click0", 1},
		{pointer.ButtonTertiary, 50, "mousedown1 mouseup1 auxclick1", 2},
	} {
		r.pointer(pointer.Move, 20, c.y, 0)
		r.pointer(pointer.Press, 20, c.y, c.button)
		run(2)
		r.pointer(pointer.Release, 20, c.y, 0)
		run(3)
		got, _ := w.WebPage().EvalV8(t.Context(), `L.splice(0).join(" ")`)
		if n := len(w.win.tabs); got != c.heard || n != c.tabs {
			t.Errorf("button %d at %v: heard %q, not %q; %d tabs, not %d", c.button, c.y, got, c.heard, n, c.tabs)
		}
	}
}
