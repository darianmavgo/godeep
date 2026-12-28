package layout

import (
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// View is the part of the page that is in the window.
type View struct {
	Top, H float64
	Left   float64 // only what is painted behind the page asks for it: see PinAcross
	Still  bool    // sticky boxes are where the layout has them
	Scale  float64 // the pixels of a unit, if what is contained is to start at a whole one
	All    bool    // HitTest finds what lets the mouse through too

	// Generated has HitTest give the node of a pseudo-element, whose Tag is as "::before",
	// and not the element that has it.
	Generated bool

	// Part finds what of the drawing n, which is w by h, is at a point of it, nil
	// if there is nothing. HitTest asks it.
	Part func(n *dom.Node, x, y, w, h float64) *dom.Node

	base    *Place // the inside of the turned box that is looked in
	baseOff float64
	baseOut bool // the point isn't in it
}

// Span is how far up and down in the page a sticky box can go: what holds it.
type Span struct{ Top, Bottom float64 }

// Endless is the span of what nothing but the page holds.
var Endless = Span{math.Inf(-1), math.Inf(1)}

// Off is s moved down by off.
func (s Span) Off(off float64) Span { return Span{s.Top + off, s.Bottom + off} }

// Shift is how far below its place in the layout b is shown in v, if what
// holds it is off below its own: fixed boxes go with the window, and sticky
// ones as far as in goes, which is where what holds them is shown.
func (b *Box) Shift(off float64, in Span, v View) float64 {
	if b.Pinned {
		off = v.Top
	}
	if v.Still || !b.sticks() {
		return b.whole(off, v)
	}
	at, by := b.Y+off, 0.0
	if d, ok := css.Resolve(b.Style.Bottom, b.Style.FontSize, v.H); ok {
		by = max(min(0, v.Top+v.H-d-b.H-at), min(0, in.Top-at))
	}
	if d, ok := css.Resolve(b.Style.Top, b.Style.FontSize, v.H); ok {
		by = max(by, min(v.Top+d-at, max(0, in.Bottom-b.H-at)))
	}
	return b.whole(off+by, v)
}

// whole moves off so that b starts at a whole pixel, as Chrome has it with
// what is painted apart from the page around it.
func (b *Box) whole(off float64, v View) float64 {
	if v.Scale > 0 && b.Style != nil && b.Style.Contain != 0 && !b.Anon && b.Style.Contains(css.ContainPaint) {
		at := math.Floor((b.Y+off)*64+1e-6) / 64
		return math.Floor(at*v.Scale+0.5)/v.Scale - b.Y
	}
	return off
}

func (b *Box) sticks() bool {
	return !b.held && b.Style != nil && b.Style.Position == "sticky" && (b.Style.Top.Unit != css.UnitAuto || b.Style.Bottom.Unit != css.UnitAuto)
}

// Holds is the span of what is in b, which is shown off below its place and
// is itself in in.
func (b *Box) Holds(off float64, in Span) Span {
	if b.H > 0 && !(b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body")) {
		return Span{b.Y + off, b.Y + off + b.H}
	}
	return in
}

// mover is a box that moves in the page as it is scrolled.
type mover struct {
	box  *Box
	in   *mover
	span Span // in the layout
}

func (m *mover) shift(v View) float64 {
	if m == nil {
		return 0
	}
	off := m.in.shift(v)
	return m.box.Shift(off, m.span.Off(off), v)
}

// ShownAt is how far below its place in the layout target is shown in v.
func (ix *Index) ShownAt(target *dom.Node, v View) float64 {
	for n := target; n != nil && len(ix.movers) > 0; n = n.Parent {
		if m := ix.movers[n]; m != nil {
			return m.shift(v)
		}
		if ix.boxes[n] != nil {
			return 0
		}
	}
	return 0
}
