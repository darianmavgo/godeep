package wm

import (
	"image"
	"testing"
	"time"

	"godeep/kernel/input"
)

// A double click on a title bar fills the space under the menu bar, and
// another brings the old frame back. Slow clicks, clicks apart and drags
// don't, and dragging a filled window takes it out at its old size.
func TestTitleBarDoubleClick(t *testing.T) {
	for _, tap := range []bool{false, true} {
		m := macScene(t, 2)
		w := put(m, "term1", image.Rect(400, 400, 1400, 1100), true)
		was, now := w.frame(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		click := func(after time.Duration) {
			now = now.Add(after)
			if tap {
				m.handle(input.Event{Kind: input.Touch, Down: true, X: 9, Y: 9, Time: now})
				m.handle(input.Event{Kind: input.Touch, X: 9, Y: 9, Time: now.Add(50 * time.Millisecond)})
				return
			}
			m.handle(input.Event{Kind: input.Button, Down: true, Time: now})
			m.handle(input.Event{Kind: input.Button, Time: now})
		}
		middle := func() image.Point { return rectCenter(w.titleBar()) }

		m.ptr = middle()
		click(0)
		click(time.Second)
		m.movePointer(m.ptr.Add(image.Pt(60, 0)))
		click(100 * time.Millisecond)
		if w.fullscreen != 0 || w.frame() != was {
			t.Fatalf("tap %v: slow clicks and clicks apart changed %v to %v", tap, was, w.frame())
		}
		click(200 * time.Millisecond)
		if want := m.workRect(w.ws).Inset(m.th.GapsOut); w.frame() != want {
			t.Fatalf("tap %v: a double click gave %v, want %v", tap, w.frame(), want)
		}
		click(100 * time.Millisecond) // the third of a triple click
		if w.fullscreen != 1 {
			t.Fatalf("tap %v: a third click undid it", tap)
		}
		m.ptr = middle()
		click(time.Second)
		click(200 * time.Millisecond)
		if w.fullscreen != 0 || w.frame() != was {
			t.Fatalf("tap %v: the second double click gave %v, want %v", tap, w.frame(), was)
		}

		// Fill it again and drag it out.
		m.ptr = middle()
		click(time.Second)
		click(200 * time.Millisecond)
		m.ptr = middle()
		m.handle(input.Event{Kind: input.Button, Down: true, Time: now.Add(time.Second)})
		m.movePointer(m.ptr.Add(image.Pt(2, 0)))
		if w.fullscreen != 1 {
			t.Fatal("a small move took it out")
		}
		m.movePointer(m.ptr.Add(image.Pt(30, 200)))
		if f := w.frame(); w.fullscreen != 0 || f.Size() != was.Size() || !m.ptr.In(w.titleBar()) {
			t.Fatalf("dragged out: %v, pointer %v, title bar %v", f, m.ptr, w.titleBar())
		}
		at := w.frame().Min
		m.movePointer(m.ptr.Add(image.Pt(10, 10)))
		if d := w.frame().Min.Sub(at); d != image.Pt(10, 10) {
			t.Fatalf("the drag moved it by %v", d)
		}
		m.handle(input.Event{Kind: input.Button})
	}
}
