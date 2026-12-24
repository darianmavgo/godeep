package layout

import (
	"math"

	"godeep/pkg/web/css"
)

// floatShape is the shape of a float that lines go along (shape-outside), with
// its places in the float's margin box. The points are the corners of it, or
// all of its outline, close to each other, if margin is around it.
type floatShape struct {
	points      [][2]float64
	margin      float64
	top, bottom float64
}

// newFloatShape is the shape of b, laid out in a block that is w wide, nil if
// it has none.
func newFloatShape(b *Box, w float64) *floatShape {
	if b.Style == nil || b.Style.ShapeOutside == "" {
		return nil
	}
	box, clip, ok := b.Style.FloatShape()
	if !ok {
		return nil
	}
	in := [4]float64{} // from the border box
	for i := range in {
		switch box {
		case "margin-box":
			in[i] = -b.Margin[i]
		case "padding-box":
			in[i] = b.BorderW[i]
		case "content-box":
			in[i] = b.BorderW[i] + b.Pad[i]
		}
	}
	x, y := b.Margin[3]+in[3], b.Margin[0]+in[0]
	bw, bh := max(0, b.W-in[1]-in[3]), max(0, b.H-in[0]-in[2])
	s := &floatShape{}
	s.margin, _ = css.Resolve(b.Style.ShapeMargin, b.Style.FontSize, w)
	s.margin = max(0, s.margin)
	x0, y0, x1, y1, radii, points := 0.0, 0.0, bw, bh, [8]float64{}, [][2]float64(nil)
	if clip != nil {
		x0, y0, x1, y1, radii, points = clip.Within(bw, bh, b.Style.FontSize)
	} else {
		radii = b.Style.Corners(b.W, b.H)
		for i := range 4 { // each corner is between two sides
			side, end := [4]int{3, 1, 1, 3}[i], [4]int{0, 0, 2, 2}[i]
			radii[i], radii[i+4] = boxCorner(radii[i], in[side]), boxCorner(radii[i+4], in[end])
		}
	}
	if points == nil {
		points = roundRect(x0, y0, x1, y1, radii)
	}
	s.top, s.bottom = math.Inf(1), math.Inf(-1)
	for i := range points {
		points[i][0] += x
		points[i][1] += y
		s.top, s.bottom = min(s.top, points[i][1]), max(s.bottom, points[i][1])
	}
	if s.margin > 0 {
		points = along(points)
	}
	s.points = points
	return s
}

// boxCorner is a corner of the border box for the box that is in inside it, or
// around it if in is less than 0. A sharp corner stays that way.
func boxCorner(r, in float64) float64 {
	if r == 0 {
		return 0
	}
	if in < 0 && r < -in {
		k := r/-in - 1
		return r - in*(1+k*k*k)
	}
	return max(0, r-in)
}

// roundRect is the outline of a rectangle with round corners.
func roundRect(x0, y0, x1, y1 float64, r [8]float64) (out [][2]float64) {
	x1, y1 = max(x0, x1), max(y0, y1)
	k := 1.0
	for _, s := range [4][3]float64{{x1 - x0, r[0], r[1]}, {x1 - x0, r[2], r[3]}, {y1 - y0, r[4], r[7]}, {y1 - y0, r[5], r[6]}} {
		if s[1]+s[2] > s[0] {
			k = min(k, s[0]/(s[1]+s[2]))
		}
	}
	const steps = 64
	for i, c := range [4][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
		rx, ry := r[i]*k, r[i+4]*k
		if rx <= 0 || ry <= 0 {
			out = append(out, c)
			continue
		}
		cx, cy := c[0]+rx, c[1]+ry
		if i == 1 || i == 2 {
			cx = c[0] - rx
		}
		if i >= 2 {
			cy = c[1] - ry
		}
		for j := range steps + 1 {
			sin, cos := math.Sincos(math.Pi * (1 + float64(i)/2 + float64(j)/steps/2))
			out = append(out, [2]float64{cx + rx*cos, cy + ry*sin})
		}
	}
	return out
}

// along has a point at least at every half pixel of the outline.
func along(points [][2]float64) (out [][2]float64) {
	for i, p := range points {
		q := points[(i+1)%len(points)]
		n := math.Ceil(2 * math.Hypot(q[0]-p[0], q[1]-p[1]))
		for j := range int(min(n, 1e5)) {
			k := float64(j) / n
			out = append(out, [2]float64{p[0] + (q[0]-p[0])*k, p[1] + (q[1]-p[1])*k})
		}
	}
	return out
}

// between is what the shape takes of the lines from y0 to y1.
func (s *floatShape) between(y0, y1 float64) (left, right float64, ok bool) {
	left, right = math.Inf(1), math.Inf(-1)
	if len(s.points) == 0 || y1 < s.top-s.margin || y0 >= s.bottom+s.margin {
		return 0, 0, false
	}
	if s.margin > 0 {
		for _, p := range s.points {
			far := max(y0-p[1], p[1]-y1, 0)
			if far > s.margin {
				continue
			}
			by := math.Sqrt(s.margin*s.margin - far*far)
			left, right = min(left, p[0]-by), max(right, p[0]+by)
		}
		return left, right, left <= right
	}
	for i, p := range s.points {
		q := s.points[(i+1)%len(s.points)]
		if p[1] > q[1] {
			p, q = q, p
		}
		if p[1] == q[1] || q[1] < y0 || p[1] > y1 {
			continue
		}
		for _, y := range [2]float64{max(p[1], y0), min(q[1], y1)} {
			x := p[0] + (q[0]-p[0])*(y-p[1])/(q[1]-p[1])
			left, right = min(left, x), max(right, x)
		}
	}
	return left, right, left <= right
}
