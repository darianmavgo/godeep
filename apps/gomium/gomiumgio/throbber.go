package gomiumgio

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// The spinner of a tab that loads, with the angles and times of Chromium's
// ui/gfx/paint_throbber.cc. Angles are in degrees, clockwise from 3 o'clock.

// waitingArc is the arc before the site answers: it turns counter-clockwise.
func waitingArc(elapsed time.Duration) (start, sweep float64) {
	const turn = 1320 * time.Millisecond
	finish := 90 + 360*float64(elapsed)/float64(turn)
	begin := max(finish-180, 90)
	return -finish, finish - begin
}

// spinningArc is the arc while the page arrives: it turns clockwise and
// grows and shrinks.
func spinningArc(elapsed time.Duration) (start, sweep float64) {
	const (
		turn    = 1568 * time.Millisecond
		arcTime = 666 * time.Millisecond
		maxArc  = 270.0
	)
	start = 270 + 360*float64(elapsed)/float64(turn)
	grown := maxArc * fastOutSlowIn(float64(elapsed%arcTime)/float64(arcTime))
	if (elapsed/arcTime)%2 == 0 {
		sweep = grown
		if sweep < 5 {
			start -= 5 - sweep
			sweep = 5
		}
	} else {
		sweep = grown - maxArc
		if sweep > -5 {
			start += -5 - sweep
			sweep = -5
		}
	}
	return start + float64((elapsed/(2*arcTime))%4)*maxArc, sweep
}

// fastOutSlowIn is cubic-bezier(0.4, 0, 0.2, 1).
func fastOutSlowIn(x float64) float64 {
	bez := func(t, a, b float64) float64 { return 3*(1-t)*(1-t)*t*a + 3*(1-t)*t*t*b + t*t*t }
	lo, hi := 0.0, 1.0
	for range 30 {
		if t := (lo + hi) / 2; bez(t, 0.4, 0.2) < x {
			lo = t
		} else {
			hi = t
		}
	}
	return bez((lo+hi)/2, 0, 1)
}

// throbber draws a loading tab's spinner in a box of side px at at.
func (w *Window) throbber(gtx layout.Context, t *Tab, at image.Point, px int) {
	arc, col := waitingArc, w.pal.dim
	if t.answered.Load() || t.web.previewImg != nil {
		arc, col = spinningArc, w.pal.accent
	}
	start, sweep := arc(max(0, gtx.Now.Sub(t.started)))
	defer op.Offset(at).Push(gtx.Ops).Pop()
	strokeArc(gtx.Ops, float32(px), max(1, float32(gtx.Dp(2))), start, sweep, col)
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(33 * time.Millisecond)})
}

func strokeArc(ops *op.Ops, side, width float32, start, sweep float64, col color.NRGBA) {
	r := float64(side-width) / 2
	point := func(deg float64) f32.Point {
		s, c := math.Sincos(deg * math.Pi / 180)
		return f32.Pt(side/2+float32(r*c), side/2+float32(r*s))
	}
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(point(start))
	steps := max(2, int(math.Abs(sweep)/8))
	for i := 1; i <= steps; i++ {
		p.LineTo(point(start + sweep*float64(i)/float64(steps)))
	}
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}
