package skia

import "math"

// Ink is the room that the letters of s take, with its baseline from x on. ok is false if
// there is nothing to see.
func (f *Face) Ink(s string, x, baseline float64) (x0, y0, x1, y1 float64, ok bool) {
	if f == nil || f.Face == nil || s == "" {
		return
	}
	plain, bold := f.outlines(s, x, baseline)
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, l := range [2][]subpath{plain, bold} {
		for _, p := range l {
			for _, q := range p.pts {
				x0, y0, x1, y1 = min(x0, q[0]), min(y0, q[1]), max(x1, q[0]), max(y1, q[1])
			}
		}
	}
	return x0, y0, x1, y1, x0 < x1 && y0 < y1
}
