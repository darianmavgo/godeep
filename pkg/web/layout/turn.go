package layout

import (
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Turn is what a transform does to a box after it has moved it: the point
// (x, y) from the origin goes to (A*x + C*y, B*x + D*y).
type Turn struct {
	A, B, C, D float64
	OX, OY     float64 // the origin, from the corner of the box
}

// turn takes the transform of st, the style of b. What of it moves the box is
// returned, and the rest is left in b.
func (b *Box) turn(st *css.Style) (dx, dy float64) {
	m, ok := st.TransformMatrix(b.W, b.H)
	if !ok {
		return 0, 0
	}
	if !m.Straight() {
		x, y := st.Origin(b.W, b.H)
		b.Turn = &Turn{m.A, m.B, m.C, m.D, x, y}
	}
	return m.E, m.F
}

// At is where the point x, y of the layout of b is shown.
func (t *Turn) At(b *Box, x, y float64) (float64, float64) {
	ox, oy := b.X+t.OX, b.Y+t.OY
	x, y = x-ox, y-oy
	return ox + t.A*x + t.C*y, oy + t.B*x + t.D*y
}

// back is the point of the layout that is shown at x, y. ok is false if b
// takes no room at all.
func (t *Turn) back(b *Box, x, y float64) (float64, float64, bool) {
	in, ok := t.Back()
	if !ok {
		return 0, 0, false
	}
	x, y = in.At(b, x, y)
	return x, y, true
}

// Back is the turn that undoes t.
func (t *Turn) Back() (Turn, bool) {
	det := t.A*t.D - t.B*t.C
	if math.Abs(det) < 1e-9 {
		return Turn{}, false
	}
	return Turn{t.D / det, -t.B / det, -t.C / det, t.A / det, t.OX, t.OY}, true
}

// Around is the rectangle that holds what the given one becomes.
func (t *Turn) Around(b *Box, x, y, w, h float64) (float64, float64, float64, float64) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4][2]float64{{x, y}, {x + w, y}, {x, y + h}, {x + w, y + h}} {
		px, py := t.At(b, p[0], p[1])
		x0, y0, x1, y1 = min(x0, px), min(y0, py), max(x1, px), max(y1, py)
	}
	return x0, y0, x1 - x0, y1 - y0
}

// turning is a turned box, in the one that holds it.
type turning struct {
	box *Box
	in  *turning
}

// Turned is where a rectangle in the layout of target is shown.
func (ix *Index) Turned(target *dom.Node, x, y, w, h float64) (float64, float64, float64, float64) {
	if len(ix.turned) == 0 {
		return x, y, w, h
	}
	for n := target; n != nil; n = n.Parent {
		if ix.boxes[n] == nil {
			continue
		}
		for t := ix.turned[n]; t != nil; t = t.in {
			x, y, w, h = t.box.Turn.Around(t.box, x, y, w, h)
		}
		break
	}
	return x, y, w, h
}

// Retransform gives b, which was laid out with the transform of old, that of st
// instead. Restack says that Stack must be called then.
func (b *Box) Retransform(old, st *css.Style) (restack bool) {
	was := b.Turn != nil
	b.Turn = nil
	x0, y0 := b.turn(old)
	b.Turn = nil
	x1, y1 := b.turn(st)
	shiftBox(b, x1-x0, y1-y0)
	b.moved[0], b.moved[1] = b.moved[0]+x1-x0, b.moved[1]+y1-y0
	return was != (b.Turn != nil)
}
