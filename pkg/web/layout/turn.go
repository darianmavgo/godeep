package layout

import (
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Turn is what a transform does to a box after it has moved it: the point
// (x, y) from the origin goes to (A*x + C*y + E, B*x + D*y + F), both of them
// through G*x + H*y + 1, which is not 1 if it leans away from the eye.
type Turn struct {
	A, B, C, D float64
	OX, OY     float64 // the origin, from the corner of the box
	E, F, G, H float64
	Away       bool // its back is seen, which has nothing on it
}

// Leans reports whether what is far away is smaller.
func (t *Turn) Leans() bool { return t.G != 0 || t.H != 0 }

// Through is what the place of the point x, y from the origin is divided by.
func (t *Turn) Through(x, y float64) float64 { return t.G*x + t.H*y + 1 }

// turn takes the transform of st, the style of b. What of it moves the box is
// returned, and the rest is left in b.
func (b *Box) turn(st *css.Style) (dx, dy float64) {
	if st.Space != nil || strings.Contains(st.Transform, "3d(") || strings.Contains(st.Transform, "perspective") {
		if m, ok := st.Transform4(b.W, b.H); ok && !m.Flat() {
			x, y := st.Origin(b.W, b.H)
			if b.Turn = facing(m, x, y); b.Turn == nil {
				b.Turn = &Turn{OX: x, OY: y, Away: true}
				return 0, 0
			}
			b.Turn.Away = st.Space != nil && st.Space.BackHidden && m.Away()
			dx, dy = b.Turn.E, b.Turn.F
			b.Turn.stay()
			return dx, dy
		}
	}
	m, ok := st.TransformMatrix(b.W, b.H)
	if !ok {
		return 0, 0
	}
	if !m.Straight() {
		x, y := st.Origin(b.W, b.H)
		b.Turn = &Turn{A: m.A, B: m.B, C: m.C, D: m.D, OX: x, OY: y}
	}
	return m.E, m.F
}

// facing is what m, about the origin ox, oy, does to a page as it is seen from
// the front. It is nil if the origin is behind the eye.
func facing(m css.Matrix4, ox, oy float64) *Turn {
	k := m[15]
	if k <= 1e-6 {
		return nil
	}
	return &Turn{A: m[0] / k, C: m[1] / k, E: m[3] / k, B: m[4] / k, D: m[5] / k, F: m[7] / k, G: m[12] / k, H: m[13] / k, OX: ox, OY: oy}
}

// stay has t leave the origin where it is.
func (t *Turn) stay() {
	t.A, t.C = t.A-t.E*t.G, t.C-t.E*t.H
	t.B, t.D = t.B-t.F*t.G, t.D-t.F*t.H
	t.E, t.F = 0, 0
}

// after is what n and then t do, both of which have the same origin.
func (t *Turn) after(n *Turn) *Turn {
	k := t.G*n.E + t.H*n.F + 1
	if k <= 1e-6 {
		return nil
	}
	return &Turn{
		A: (t.A*n.A + t.C*n.B + t.E*n.G) / k, C: (t.A*n.C + t.C*n.D + t.E*n.H) / k, E: (t.A*n.E + t.C*n.F + t.E) / k,
		B: (t.B*n.A + t.D*n.B + t.F*n.G) / k, D: (t.B*n.C + t.D*n.D + t.F*n.H) / k, F: (t.B*n.E + t.D*n.F + t.F) / k,
		G: (t.G*n.A + t.H*n.B + n.G) / k, H: (t.G*n.C + t.H*n.D + n.H) / k,
		OX: t.OX, OY: t.OY,
	}
}

// At is where the point x, y of the layout of b is shown.
func (t *Turn) At(b *Box, x, y float64) (float64, float64) {
	ox, oy := b.X+t.OX, b.Y+t.OY
	x, y = x-ox, y-oy
	k := max(1e-3, t.Through(x, y)) // what is behind the eye is far out
	return ox + (t.A*x+t.C*y+t.E)/k, oy + (t.B*x+t.D*y+t.F)/k
}

// back is the point of the layout that is shown at x, y. ok is false if b
// takes no room at all.
func (t *Turn) back(b *Box, x, y float64) (float64, float64, bool) {
	in, ok := t.Back()
	if !ok || t.Away || in.Through(x-b.X-t.OX, y-b.Y-t.OY) <= 0 {
		return 0, 0, false
	}
	x, y = in.At(b, x, y)
	return x, y, true
}

// Back is the turn that undoes t.
func (t *Turn) Back() (Turn, bool) {
	flat := t.A*t.D - t.B*t.C // of the last corner of the inverse, which is made 1
	det := t.A*(t.D-t.F*t.H) - t.C*(t.B-t.F*t.G) + t.E*(t.B*t.H-t.D*t.G)
	if math.Abs(flat) < 1e-9 || math.Abs(det) < 1e-9 {
		return Turn{}, false
	}
	return Turn{
		A: (t.D - t.F*t.H) / flat, C: (t.E*t.H - t.C) / flat, E: (t.C*t.F - t.E*t.D) / flat,
		B: (t.F*t.G - t.B) / flat, D: (t.A - t.E*t.G) / flat, F: (t.E*t.B - t.A*t.F) / flat,
		G: (t.B*t.H - t.D*t.G) / flat, H: (t.C*t.G - t.A*t.H) / flat,
		OX: t.OX, OY: t.OY,
	}, true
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

// At is where a point in the layout of target is shown.
func (ix *Index) At(target *dom.Node, x, y float64) (float64, float64) {
	if len(ix.turned) == 0 {
		return x, y
	}
	for n := target; n != nil; n = n.Parent {
		if ix.boxes[n] == nil {
			continue
		}
		for t := ix.turned[n]; t != nil; t = t.in {
			x, y = t.box.Turn.At(t.box, x, y)
		}
		break
	}
	return x, y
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
	if b.spaced || st.Space != nil && (st.Space.Deep || st.Space.Eye > 0) {
		defer func() { restack = true }()
	}
	was := b.Turn != nil
	b.Turn = nil
	x0, y0 := b.turn(old)
	b.Turn = nil
	x1, y1 := b.turn(st)
	shiftBox(b, x1-x0, y1-y0)
	b.moved[0], b.moved[1] = b.moved[0]+x1-x0, b.moved[1]+y1-y0
	return was != (b.Turn != nil)
}

// MovedBy is how far the transform of st, the style of b, has moved it from its place.
func (b *Box) MovedBy(st *css.Style) (dx, dy float64) {
	if !transformed(st) {
		return 0, 0
	}
	c := Box{W: b.W, H: b.H}
	return c.turn(st)
}
