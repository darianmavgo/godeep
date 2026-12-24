package wm

import (
	"image"
	"testing"
	"time"

	"godeep/kernel/input"
)

// A window whose contents have a title bar gets none from the desktop: its
// buttons are over the contents, the free part moves it, and the rest of the
// bar is the window's.
func TestOwnBar(t *testing.T) {
	for scale := 1; scale <= 2; scale++ {
		for _, left := range []bool{true, false} {
			m := macScene(t, scale)
			m.th.ButtonsLeft = left
			w := put(m, "Gomium", image.Rect(200*scale, 200*scale, 1100*scale, 800*scale), true)
			w.events = make(chan input.Event, 8)
			w.closeReq = make(chan struct{}, 1)
			w.own = ownBar{on: true, free: image.Rect(400*scale, 0, 800*scale, 40*scale)}
			shot(t, m, map[bool]string{true: "ownbar-left", false: "ownbar-right"}[left]+map[int]string{1: "", 2: "-2x"}[scale])

			if f, c := w.frame(), w.content(); f != c.Inset(-m.th.BorderW) {
				t.Fatalf("frame %v around contents %v: something is above them", f, c)
			}
			if cb := w.closeBox(); cb.Empty() || !cb.In(w.titleBar()) || !cb.In(w.content()) {
				t.Fatalf("close at %v, bar %v", cb, w.titleBar())
			}
			press := func(p image.Point) (sent int) {
				m.ptr = p
				m.handle(input.Event{Kind: input.Button, Down: true, Time: time.Unix(int64(p.X), 0)})
				sent = len(w.events)
				for len(w.events) > 0 {
					<-w.events
				}
				return sent
			}
			let := func() {
				m.handle(input.Event{Kind: input.Button})
				for len(w.events) > 0 {
					<-w.events
				}
			}

			if press(w.content().Min.Add(image.Pt(200*scale, 20*scale))) == 0 || m.drag != nil {
				t.Error("a press on a tab moves the window or doesn't reach it")
			}
			let()
			at := w.at
			if press(w.content().Min.Add(image.Pt(600*scale, 20*scale))) != 0 || m.drag != w {
				t.Error("a press on the free part doesn't move the window")
			}
			m.movePointer(m.ptr.Add(image.Pt(30, 20)))
			let()
			if w.at != at.Add(image.Pt(30, 20)) {
				t.Errorf("dragged from %v to %v", at, w.at)
			}
			if press(rectCenter(w.closeBox())) != 0 || len(w.closeReq) != 1 {
				t.Error("a press on close doesn't close, or reaches the contents")
			}
			let()

			// The full screen has neither buttons nor a part that moves it.
			w.fullscreen = 2
			if w.moves(w.content().Min.Add(image.Pt(600*scale, 20*scale))) || w.leftButtonAt(rectCenter(w.leftButton(1))) >= 0 {
				t.Error("the full screen is moved or has buttons")
			}
			w.fullscreen = 0
			// Styles without title bars know nothing of it.
			m.th.TitleH = 0
			if w.moves(w.content().Min.Add(image.Pt(600*scale, 20*scale))) {
				t.Error("moved by its bar in a style without them")
			}
		}
	}
}
