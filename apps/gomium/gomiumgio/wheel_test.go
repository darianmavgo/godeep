package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

// Scripts hear of the wheel and can keep the page from scrolling, but only at
// the first of the turns that follow one another.
func TestWheelAndScripts(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "wheel.html", `<!doctype html><body style="margin:0"><div id=a style="height:100px">a</div><div id=b style="height:1000px">b</div><div id=c style="height:1000px">c</div><div style="height:4000px"></div>
		<script>
			const L = [];
			a.onwheel = (e) => { L.push("a" + e.deltaY + e.cancelable); e.preventDefault(); };
			b.onwheel = (e) => { L.push("b" + e.deltaY + e.cancelable); };
			c.addEventListener("wheel", (e) => L.push("c" + e.deltaY + e.cancelable), { passive: true });
		</script>`))
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
	}
	run(4)
	for _, c := range []struct {
		from  float64
		y     float32
		turns int
		by    float64
		heard string
	}{
		{0, 50, 2, 0, "a100true a100true"},
		{0, 150, 1, 100, "b100true"},
		{0, 150, 3, 300, "b100true b100false b100false"},
		{1200, 250, 2, 200, "c100false c100false"},
		{2200, 450, 1, 100, ""},
	} {
		w.smoothScrollWebTo(c.from)
		r.now = r.now.Add(time.Second)
		run(60)
		for range c.turns {
			r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(20, c.y), Scroll: f32.Pt(0, 100)})
			run(2)
		}
		run(80)
		got, _ := w.WebPage().EvalV8(t.Context(), `L.splice(0).join(" ")`)
		if by := w.web.scrollY - c.from; got != c.heard || by < c.by-1 || by > c.by+1 {
			t.Errorf("%d turns at %v: scrolled by %v, not %v, heard %q, not %q", c.turns, c.y, by, c.by, got, c.heard)
		}
	}
}
