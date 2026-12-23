package layout

import (
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// View is the part of the page that is in the window.
type View struct {
	Top, H float64

	base    *Place // the inside of the turned box that is looked in
	baseOff float64
	baseOut bool // the point isn't in it
}

// Shift is how far below its place in the layout b is shown in v, if what
// holds it is off below its own: fixed boxes go with the window, and sticky
// ones as far as the bottom of what holds them, parentBottom.
func (b *Box) Shift(off, parentBottom float64, v View) float64 {
	if b.Pinned {
		off = v.Top
	}
	if !b.sticks() {
		return off
	}
	top, ok := css.Resolve(b.Style.Top, b.Style.FontSize, v.H)
	if !ok {
		return off
	}
	at := b.Y + off
	by := v.Top + top - at
	if !math.IsInf(parentBottom, 1) {
		by = min(by, max(0, parentBottom-b.H-at))
	}
	return off + max(0, by)
}

func (b *Box) sticks() bool {
	return !b.held && b.Style != nil && b.Style.Position == "sticky" && b.Style.Top.Unit != css.UnitAuto
}

// bottomFor is the parentBottom of what is in b.
func (b *Box) bottomFor(off, parentBottom float64) float64 {
	if b.H > 0 && !(b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body")) {
		return b.Y + off + b.H
	}
	return parentBottom
}

// mover is a box that moves in the page as it is scrolled.
type mover struct {
	box    *Box
	in     *mover
	bottom float64 // the parentBottom from the layout
}

func (m *mover) shift(v View) float64 {
	if m == nil {
		return 0
	}
	off := m.in.shift(v)
	return m.box.Shift(off, m.bottom+off, v)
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
