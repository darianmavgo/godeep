package gomiumgio

import (
	"image"
	"math"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
)

// across is what scrolling the window sideways needs beside webState.scrollX.
type across struct {
	most   float64 // how far it goes
	hand   bool    // and the person may do it
	target float64
	going  bool
	last   time.Time

	grab        float64 // from the left end of the thumb to the pointer
	drag, hover bool
}

// limits finds how far the window can be scrolled, after a layout.
func (ws *webState) limits(viewCSSH float64) {
	ws.scrollMx = math.Max(0, ws.docH-viewCSSH)
	if ws.page != nil {
		ws.across.most, ws.across.hand = ws.page.Across()
	}
	ws.scrollX = max(0, min(ws.scrollX, ws.across.most))
	if ws.page != nil && !ws.across.hand && ws.across.most == 0 {
		ws.across.going = false
	}
}

// scrollAcross scrolls the window by dx to the right: at once, or in the steps of a wheel.
func (w *Tab) scrollAcross(dx float64, smooth bool) {
	ws := &w.web
	a := &ws.across
	if !ws.has() || dx == 0 || !a.hand {
		return
	}
	from := ws.scrollX
	if a.going && smooth {
		from = a.target
	}
	a.target = max(0, min(from+dx, a.most))
	if !smooth {
		a.going = false
		w.toAcross(a.target)
		return
	}
	if !a.going && a.target != ws.scrollX {
		a.going, a.last = true, time.Time{}
		w.toAcross(ws.scrollX + (a.target-ws.scrollX)*0.35)
	}
}

// acrossWheel is scrollWheel to the side.
func (w *Tab) acrossWheel(dx float64) { w.scrollAcross(dx, math.Abs(dx) >= 24) }

func (w *Tab) toAcross(x float64) {
	ws := &w.web
	if x == ws.scrollX {
		return
	}
	if ws.page != nil {
		ws.page.StopGlide(nil)
	}
	ws.scrollX = x
	ws.pageScrolled()
}

// stepAcross moves on what the wheel has set going, and reports whether there is more.
func (w *Tab) stepAcross(now time.Time) bool {
	ws := &w.web
	a := &ws.across
	if !a.going || !ws.has() {
		return false
	}
	dt := 16 * time.Millisecond
	if d := now.Sub(a.last); !a.last.IsZero() && d >= 8*time.Millisecond && d <= 50*time.Millisecond {
		dt = d
	}
	a.last, a.target = now, min(a.target, a.most)
	if left := a.target - ws.scrollX; math.Abs(left) < 0.5 {
		a.going = false
		w.toAcross(a.target)
	} else {
		w.toAcross(ws.scrollX + left*(1-math.Exp(-dt.Seconds()*18)))
	}
	return a.going
}

// acrossBar is where the bar at the bottom of the window is: its strip, and in px from the
// left its track and its thumb.
func (w *Tab) acrossBar(gtx layout.Context, size image.Point, scale float64) (hit image.Rectangle, track, long, thumb, thumbW int, ok bool) {
	ws := &w.web
	if ws.across.most <= 0 || !ws.across.hand || size.X <= 0 || size.Y <= 0 || scale <= 0 {
		return
	}
	track = max(2, gtx.Dp(sbMarginDp))
	long = size.X - 2*track
	if ws.scrollMx > 0 { // the other bar has the corner
		long -= gtx.Dp(sbHitDp)
	}
	view := float64(size.X) / scale
	thumb, thumbW = scrollThumb(track, long, gtx.Dp(sbMinThumbDp), view, view+ws.across.most, ws.scrollX, ws.across.most)
	hit = image.Rect(0, size.Y-max(8, gtx.Dp(sbHitDp)), track+max(1, long), size.Y)
	return hit, track, max(1, long), thumb, thumbW, true
}

// acrossEvent is scrollbarEvent for the bar at the bottom.
func (w *Tab) acrossEvent(gtx layout.Context, e pointer.Event, size image.Point, scale float64) bool {
	a := &w.web.across
	hit, track, long, thumb, thumbW, ok := w.acrossBar(gtx, size, scale)
	in := ok && image.Pt(int(e.Position.X), int(e.Position.Y)).In(hit)
	x := float64(e.Position.X)
	to := func() float64 { return scrollForThumb(x-a.grab, track, long, thumbW, a.most) }
	switch e.Kind {
	case pointer.Press:
		if !in || e.Buttons != 0 && !e.Buttons.Contain(pointer.ButtonPrimary) {
			return false
		}
		if a.grab = x - float64(thumb); a.grab < 0 || a.grab >= float64(thumbW) {
			a.grab = float64(thumbW) / 2
			w.scrollAcross(to()-w.web.scrollX, true)
		}
		a.drag, a.hover = true, true
		w.clearWebHover()
	case pointer.Drag:
		if !a.drag {
			return false
		}
		if ok {
			w.scrollAcross(to()-w.web.scrollX, false)
		}
	case pointer.Release, pointer.Cancel:
		if !a.drag {
			return false
		}
		a.drag, a.hover = false, in
	case pointer.Move:
		if in != a.hover {
			a.hover = in
			gtx.Execute(op.InvalidateCmd{})
		}
		if in {
			w.clearWebHover()
		}
		return in
	case pointer.Leave:
		if a.hover && !a.drag {
			a.hover = false
			gtx.Execute(op.InvalidateCmd{})
		}
		return false
	default:
		return false
	}
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// paintAcross draws that bar as paintScrollbar draws the other one.
func (w *Tab) paintAcross(gtx layout.Context, size image.Point, scale float64) {
	a := &w.web.across
	_, track, long, thumb, thumbW, ok := w.acrossBar(gtx, size, scale)
	if !ok {
		return
	}
	high, alpha := max(4, gtx.Dp(sbBarDp)), uint8(0x80)
	bar := func(x, wide int, alpha uint8) {
		st := op.Offset(image.Pt(x, size.Y-high-max(2, gtx.Dp(sbMarginDp)))).Push(gtx.Ops)
		rrect(gtx, image.Pt(wide, high), high/2, withAlpha(w.pal.dim, alpha))
		st.Pop()
	}
	if a.hover || a.drag {
		high, alpha = max(6, gtx.Dp(sbBarHoverDp)), 0xd0
		if a.drag {
			alpha = 0xff
		}
		bar(track, long, 0x22)
	}
	bar(thumb, thumbW, alpha)
}
