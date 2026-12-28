package gomiumgio

import (
	"image"
	"math"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// innerScroll is the scrolling of the boxes in a page: a menu, a list or code
// in a box of its own.
type innerScroll struct {
	part  image.Rectangle // what must be painted again, in CSS px of the page
	going bool            // the wheel's way isn't done
	last  time.Time

	bar   content.ScrollBar // of the box under the mouse
	shown bool
	drag  *dom.Node // its bar is being dragged
	grab  float64   // from the top of the thumb to the pointer
	keys  *dom.Node // what was clicked last: keys scroll what it is in
}

// innerWheel gives the box under the mouse what a wheel or a trackpad sent. It
// reports false if there is none that can scroll that way.
func (w *Tab) innerWheel(gtx layout.Context, docX, docY, dx, dy float64) bool {
	ws := &w.web
	if ws.page == nil || ws.scrollAnimating {
		return false
	}
	smooth := math.Abs(dx) >= 24 || math.Abs(dy) >= 24
	part, took := ws.page.Wheel(docX, docY, dx, dy, smooth, gtx.Now)
	if !took {
		return false
	}
	w.innerMoved(gtx, part)
	ws.inner.bar, ws.inner.shown = ws.page.ScrollBarAt(docX, docY)
	ws.inner.going, ws.inner.last = true, gtx.Now
	return true
}

func (w *Tab) innerMoved(gtx layout.Context, part image.Rectangle) {
	ws := &w.web
	if !part.Empty() {
		ws.inner.part = ws.inner.part.Union(part)
		ws.mouse.since = gtx.Now // what is under it has changed
	}
	gtx.Execute(op.InvalidateCmd{})
}

// keyScroll scrolls the box that was clicked in, or the window, by dy. An
// infinite dy goes to the end.
func (w *Tab) keyScroll(gtx layout.Context, dy float64) {
	ws := &w.web
	if ws.page != nil {
		for i, start := range [...]*dom.Node{ws.focused, ws.inner.keys} {
			if start == nil || (i == 1 && start == ws.focused) {
				continue
			}
			if part, took := ws.page.ScrollFrom(start, dy, math.IsInf(dy, 0)); took {
				w.innerMoved(gtx, part)
				ws.inner.going, ws.inner.last = true, gtx.Now
				return
			}
		}
	}
	switch {
	case dy < -1e9:
		w.smoothScrollWebTo(0)
	case dy > 1e9:
		w.smoothScrollWebTo(ws.scrollMx)
	default:
		w.smoothScrollWebBy(dy)
	}
}

// stepInner moves on what the wheel has set going.
func (w *Tab) stepInner(gtx layout.Context) {
	ws := &w.web
	in := &ws.inner
	if !in.going || ws.page == nil {
		return
	}
	dt := gtx.Now.Sub(in.last)
	if dt < 4*time.Millisecond {
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	in.last = gtx.Now
	part, going := ws.page.StepWheel(1 - math.Exp(-min(dt, 50*time.Millisecond).Seconds()*18))
	in.going = going
	if going || !part.Empty() {
		w.innerMoved(gtx, part)
	}
}

// innerBarEvent handles e if it is for the scroll bar of a box in the page.
func (w *Tab) innerBarEvent(gtx layout.Context, e pointer.Event, scale float64) bool {
	ws := &w.web
	in := &ws.inner
	x, y := float64(e.Position.X)/scale, float64(e.Position.Y)/scale
	switch e.Kind {
	case pointer.Press:
		if ws.page == nil || ws.page.MenuOpen() || e.Buttons != 0 && !e.Buttons.Contain(pointer.ButtonPrimary) {
			return false
		}
		bar, ok := ws.page.ScrollBarAt(x+ws.scrollX, y+ws.scrollY)
		if !ok || x < bar.X-innerBarHit || x > bar.X || y < bar.Top || y > bar.Top+bar.H {
			return false
		}
		in.bar, in.shown, in.drag = bar, true, bar.Of
		if in.grab = y - bar.Thumb; in.grab < 0 || in.grab > bar.ThumbH {
			in.grab = bar.ThumbH / 2
			w.innerMoved(gtx, ws.page.DragScrollBar(bar.Of, y-in.grab))
		}
	case pointer.Drag:
		if in.drag == nil {
			return false
		}
		if ws.page != nil {
			w.innerMoved(gtx, ws.page.DragScrollBar(in.drag, y-in.grab))
		}
	case pointer.Release, pointer.Cancel:
		if in.drag == nil {
			return false
		}
		in.drag = nil
	default:
		return false
	}
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// innerBarHit is how wide the strip is that takes presses for the bar.
const innerBarHit = 12

// overInner reports whether a point of the window, in CSS px, is in the box
// that the mouse was last seen to scroll.
func (ws *webState) overInner(x, y float64) bool {
	b := &ws.inner.bar
	return ws.inner.shown && x >= b.X0 && x < b.X && y >= b.Y0 && y < b.Y1
}

// paintInnerBar draws the thumb of the box under the mouse.
func (w *Tab) paintInnerBar(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	in := &ws.inner
	if !in.shown {
		return
	}
	if ws.page != nil {
		if in.bar, in.shown = ws.page.ScrollBarOf(in.bar.Of); !in.shown {
			return
		}
	}
	barW, alpha := max(4, gtx.Dp(sbBarDp)), uint8(0x80)
	if in.drag != nil {
		barW, alpha = max(6, gtx.Dp(sbBarHoverDp)), 0xff
	}
	at := image.Pt(int(in.bar.X*scale)-barW-2, int(in.bar.Thumb*scale)+2)
	h := int(in.bar.ThumbH*scale) - 4
	if at.Y >= size.Y || at.Y+h <= 0 || h <= barW {
		return
	}
	st := op.Offset(at).Push(gtx.Ops)
	rrect(gtx, image.Pt(barW, h), barW/2, withAlpha(w.pal.dim, alpha))
	st.Pop()
}
