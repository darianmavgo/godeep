package wm

import (
	"image"
	"testing"
	"time"

	"godeep/kernel/input"
)

// The window with a page's video stays in front of the one that is clicked, is
// moved by its picture, but not by its buttons, and keeps the video's shape.
func TestOver(t *testing.T) {
	for scale := 1; scale <= 2; scale++ {
		m := macScene(t, scale)
		page := put(m, "Gomium", image.Rect(200*scale, 200*scale, 1700*scale, 1050*scale), true)
		w := put(m, "Picture in picture", image.Rect(0, 0, 344*scale, 194*scale), true)
		for _, x := range []*Window{page, w} {
			x.events, x.closeReq = make(chan input.Event, 16), make(chan struct{}, 1)
		}
		w.over = onTop{on: true, shape: image.Pt(1920, 1080), least: image.Pt(284*scale, 160*scale)}
		w.own.on, w.sticky = true, true
		work := m.workRect(m.ws)
		w.at = w.corner(work)
		away := work.Max.Sub(w.frame().Max)
		if away.X != away.Y || away.X < 15*scale || away.X > 30*scale {
			t.Errorf("%v from the corner", away)
		}
		press := func(p image.Point) {
			m.ptr = p
			m.handle(input.Event{Kind: input.Button, Down: true, Time: time.Unix(int64(p.X), 0)})
		}
		let := func() { m.handle(input.Event{Kind: input.Button}) }
		if m.topOn(m.ws) != page {
			t.Error("it is what gets the focus next")
		}
		press(page.content().Min.Add(image.Pt(100*scale, 300*scale)))
		let()
		if m.focus != page || m.wins[len(m.wins)-1] != w || m.under(rectCenter(w.content())) != w {
			t.Error("a click on another window hides it")
		}
		shot(t, m, map[int]string{1: "over", 2: "over-2x"}[scale])
		button := image.Rect(150, 70, 198, 118)
		w.over.uses = []image.Rectangle{{Min: button.Min.Mul(scale), Max: button.Max.Mul(scale)}}
		for len(w.events) > 0 {
			<-w.events
		}
		press(w.content().Min.Add(image.Pt(170*scale, 90*scale)))
		if len(w.events) == 0 || m.drag != nil {
			t.Error("a press on a button doesn't reach it")
		}
		let()
		at := w.at
		press(w.content().Min.Add(image.Pt(30*scale, 90*scale)))
		m.movePointer(m.ptr.Sub(image.Pt(300, 200)))
		let()
		if w.at != at.Sub(image.Pt(300, 200)) {
			t.Errorf("dragged from %v to %v", at, w.at)
		}
		f := w.frame()
		press(image.Pt(f.Max.X-1, f.Min.Y+100*scale))
		m.movePointer(m.ptr.Add(image.Pt(160*scale, 0)))
		if c := w.content(); c.Dx() != 504*scale || c.Dy()-c.Dx()*9/16 < 0 || c.Dy()-c.Dx()*9/16 > 1 {
			t.Errorf("resized to %v", c.Size())
		}
		m.movePointer(m.ptr.Sub(image.Pt(600*scale, 0)))
		if c := w.content().Size(); c != image.Pt(284*scale, 160*scale) {
			t.Errorf("the smallest is %v", c)
		}
		let()
	}
}
