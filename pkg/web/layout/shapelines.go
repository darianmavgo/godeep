package layout

import "math"

// FloatShape is the shape of a float that lines go along, as the developer
// tools draw it. Its places are from the top left corner of the border box.
type FloatShape struct {
	Shape, Around []PathStep // Around is what the margin of the shape adds, if it has any
	Bounds        [4]float64 // left, top, right and bottom, with the margin
	Top           float64    // how far the box that the shape is in is below the border box
}

// PathStep is one step of an outline: M, L, Q or Z, and its points.
type PathStep struct {
	Do string
	At [][2]float64
}

// lines are the outlines of a shape with the bounds x0 to y1 and the corners r
// in a box that is at x, y. It's a rectangle, or round if it is an ellipse, or
// a polygon with these corners.
func lines(x, y, x0, y0, x1, y1 float64, r [8]float64, ellipse bool, corners [][2]float64, margin float64) *FloatShape {
	s := &FloatShape{Top: y}
	x0, y0, x1, y1 = x0+x, y0+y, max(x0, x1)+x, max(y0, y1)+y
	s.Bounds = [4]float64{x0 - margin, y0 - margin, x1 + margin, y1 + margin}
	for i, v := range s.Bounds { // Chromium counts in 64ths of a pixel
		if s.Bounds[i] = math.Floor(v*64+1e-3) / 64; i > 1 {
			s.Bounds[i] = math.Ceil(v*64-1e-3) / 64
		}
	}
	switch {
	case ellipse:
		cut := func(v float64) float64 { return math.Trunc(v*64+math.Copysign(1e-3, v)) / 64 }
		left, top := cut(x0-margin-x)+x, cut(y0-margin-y)+y
		s.Bounds = [4]float64{left, top, left + cut(x1-x0+2*margin), top + cut(y1-y0+2*margin)}
		oval := func(m float64) []PathStep {
			cx, cy, rx, ry := (x0+x1)/2, (y0+y1)/2, (x1-x0)/2+m, (y1-y0)/2+m
			l := []PathStep{{"M", [][2]float64{{cx + rx, cy}}}}
			l = bend(l, [2]float64{cx + rx, cy + ry}, [2]float64{cx, cy + ry})
			l = bend(l, [2]float64{cx - rx, cy + ry}, [2]float64{cx - rx, cy})
			l = bend(l, [2]float64{cx - rx, cy - ry}, [2]float64{cx, cy - ry})
			l = bend(l, [2]float64{cx + rx, cy - ry}, [2]float64{cx + rx, cy})
			return append(l, PathStep{Do: "Z"})
		}
		if s.Shape = oval(0); margin > 0 {
			s.Around = oval(margin)
		}
	case corners != nil:
		for i, p := range corners {
			do := "L"
			if i == 0 {
				do = "M"
			}
			s.Shape = append(s.Shape, PathStep{do, [][2]float64{{p[0] + x, p[1] + y}}})
		}
		s.Shape = append(s.Shape, PathStep{Do: "Z"})
	default:
		if s.Shape = rounded(x0, y0, x1, y1, r); margin > 0 {
			for i := range r {
				r[i] += margin
			}
			s.Around = rounded(x0-margin, y0-margin, x1+margin, y1+margin, r)
		}
	}
	return s
}

// bend goes a quarter around, by the corner c to the point p.
func bend(l []PathStep, c, p [2]float64) []PathStep {
	from := l[len(l)-1].At
	a := from[len(from)-1]
	const k = math.Sqrt2 / 2
	by := func(q [2]float64) [2]float64 { return [2]float64{(q[0] + k*c[0]) / (1 + k), (q[1] + k*c[1]) / (1 + k)} }
	b, d := by(a), by(p)
	return append(l, PathStep{"Q", [][2]float64{b, {(b[0] + d[0]) / 2, (b[1] + d[1]) / 2}}}, PathStep{"Q", [][2]float64{d, p}})
}

func rounded(x0, y0, x1, y1 float64, r [8]float64) []PathStep {
	line := func(do string, x, y float64) PathStep { return PathStep{do, [][2]float64{{x, y}}} }
	if r == ([8]float64{}) {
		return []PathStep{line("M", x0, y0), line("L", x1, y0), line("L", x1, y1), line("L", x0, y1), {Do: "Z"}}
	}
	k := fitCorners(x1-x0, y1-y0, r)
	for i := range r {
		r[i] *= k
	}
	if w, h := (x1-x0)/2, (y1-y0)/2; r == ([8]float64{w, w, w, w, h, h, h, h}) { // an ellipse, which goes from the top
		l := []PathStep{line("M", x0+w, y0)}
		l = bend(l, [2]float64{x1, y0}, [2]float64{x1, y0 + h})
		l = bend(l, [2]float64{x1, y1}, [2]float64{x0 + w, y1})
		l = bend(l, [2]float64{x0, y1}, [2]float64{x0, y0 + h})
		l = bend(l, [2]float64{x0, y0}, [2]float64{x0 + w, y0})
		return append(l, PathStep{Do: "Z"})
	}
	l := []PathStep{line("M", x0+r[0], y0), line("L", x1-r[1], y0)}
	l = bend(l, [2]float64{x1, y0}, [2]float64{x1, y0 + r[5]})
	l = bend(append(l, line("L", x1, y1-r[6])), [2]float64{x1, y1}, [2]float64{x1 - r[2], y1})
	l = bend(append(l, line("L", x0+r[3], y1)), [2]float64{x0, y1}, [2]float64{x0, y1 - r[7]})
	l = bend(append(l, line("L", x0, y0+r[4])), [2]float64{x0, y0}, [2]float64{x0 + r[0], y0})
	return append(l, PathStep{Do: "Z"})
}

// FloatShape is the shape of b that lines go along, nil if it has none.
func (b *Box) FloatShape() *FloatShape { return b.shape }

// Slid is how far the transform of b moves it.
func (b *Box) Slid() (x, y float64) {
	if b.Style == nil || !transformed(b.Style) {
		return 0, 0
	}
	cp := *b
	return cp.turn(b.Style)
}
