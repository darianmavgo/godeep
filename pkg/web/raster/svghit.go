package skia

import (
	"math"

	"godeep/pkg/web/css"
)

// SVGShape is the outline of a shape in a drawing, for finding out what is
// under a point. Its points are in the units of the shape.
type SVGShape struct {
	subs  []subpath
	box   [4]float64
	exact float64
	pen   string // what strokes was made with
	lines [][][2]float64
	reach [4]float64 // the bounds of lines
}

// NewSVGShape is the outline of the shape tag, whose attributes have small
// letters and no percentages, for a drawing with k pixels in a unit. It is nil
// if there is nothing to see of it.
func NewSVGShape(tag string, attrs map[string]string, k float64) *SVGShape {
	subs := svgOutline(tag, attrs, k)
	if len(subs) == 0 {
		return nil
	}
	return &SVGShape{subs: subs, box: bounds(subs), exact: k}
}

// Exact reports whether s was made for k pixels in a unit.
func (s *SVGShape) Exact(k float64) bool { return s.exact == k }

// Bounds is the x, y, width and height of s, without its line.
func (s *SVGShape) Bounds() [4]float64 { return s.box }

// Fills reports whether the point is in s.
func (s *SVGShape) Fills(x, y float64, evenOdd bool) bool {
	b := s.box
	if x < b[0] || y < b[1] || x > b[0]+b[2] || y > b[1]+b[3] {
		return false
	}
	return within(polygons(s.subs), x, y, evenOdd)
}

// Strokes reports whether the point is on the line of s, which is drawn as st
// says. If keep is given, the line has its width after that has been done, and
// so are x and y.
func (s *SVGShape) Strokes(x, y float64, st *css.SVGStyle, keep *css.Matrix) bool {
	attrs, pen := map[string]string{}, ""
	st.Each(func(k, v string) {
		attrs[k] = v
		pen += k + v + ";"
	})
	width := 1.0
	if w := attrs["stroke-width"]; w != "" {
		width = parseSVGLen(w)
	}
	if width <= 0 {
		return false
	}
	if keep != nil {
		pen += keep.String()
	}
	if s.pen != pen {
		subs := s.subs
		if keep != nil {
			subs = nil
			for _, sub := range s.subs {
				pts := make([][2]float64, len(sub.pts))
				for i, p := range sub.pts {
					pts[i] = [2]float64{keep.A*p[0] + keep.C*p[1] + keep.E, keep.B*p[0] + keep.D*p[1] + keep.F}
				}
				subs = append(subs, subpath{pts, sub.closed})
			}
		}
		s.pen, s.lines = pen, svgLook{cap: "butt", join: "miter", miter: 4}.with(attrs).pen(width).outline(subs, s.exact)
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, l := range s.lines {
			for _, p := range l {
				x0, y0, x1, y1 = min(x0, p[0]), min(y0, p[1]), max(x1, p[0]), max(y1, p[1])
			}
		}
		s.reach = [4]float64{x0, y0, x1, y1}
	}
	if x < s.reach[0] || y < s.reach[1] || x > s.reach[2] || y > s.reach[3] {
		return false
	}
	return within(s.lines, x, y, false)
}

// within reports whether the point is in what polys enclose.
func within(polys [][][2]float64, x, y float64, evenOdd bool) bool {
	n := 0
	for _, p := range polys {
		a := p[len(p)-1]
		for _, b := range p {
			if (b[0]-a[0])*(y-a[1]) == (b[1]-a[1])*(x-a[0]) && min(a[0], b[0]) <= x && x <= max(a[0], b[0]) && min(a[1], b[1]) <= y && y <= max(a[1], b[1]) {
				return true // on the edge
			}
			if a[1] <= y != (b[1] <= y) && x < a[0]+(y-a[1])/(b[1]-a[1])*(b[0]-a[0]) {
				if b[1] > a[1] {
					n++
				} else {
					n--
				}
			}
			a = b
		}
	}
	if evenOdd {
		return n%2 != 0
	}
	return n != 0
}

// SVGTransform is what the attribute transform says.
func SVGTransform(s string) css.Matrix {
	m := parseSVGTransform(s)
	return css.Matrix{A: m[0], B: m[1], C: m[2], D: m[3], E: m[4], F: m[5]}
}

// SVGView is what viewBox and preserveAspectRatio do in room for w by h. ok is
// false if nothing can be seen.
func SVGView(viewBox, how string, w, h float64) (m css.Matrix, ok bool) {
	vb := parseSVGNums(viewBox)
	if len(vb) != 4 || vb[2] < 0 || vb[3] < 0 {
		return css.Matrix{A: 1, D: 1}, w > 0 && h > 0
	}
	if vb[2] == 0 || vb[3] == 0 || w <= 0 || h <= 0 {
		return m, false
	}
	sx, sy, x, y := fitView(how, w, h, vb[2], vb[3])
	return css.Matrix{A: sx, D: sy, E: x - vb[0]*sx, F: y - vb[1]*sy}, true
}
