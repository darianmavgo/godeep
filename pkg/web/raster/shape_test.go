package skia

import (
	"math"
	"testing"
)

// TestCornerShapes measures how much of a corner 30 wide and high each shape
// takes away, and how thick a border around it is halfway.
func TestCornerShapes(t *testing.T) {
	inf := math.Inf(1)
	left := func(k float64) float64 { // outside a superellipse, in a square around a quarter of it
		n := math.Exp2(k)
		return 1 - math.Gamma(1+1/n)*math.Gamma(1+1/n)/math.Gamma(1+2/n)
	}
	for _, c := range []struct{ k, cut float64 }{
		{0, 1 - math.Pi/4}, {1, left(2)}, {-1, 0.5}, {-2, math.Pi / 4}, {inf, 0}, {-inf, 1}, {-0.5, left(0.5)}, {-1.5, 1 - left(0.5)},
	} {
		r := Round(30)
		r.Shape = &Shape{K: [4]float64{c.k, c.k, c.k, c.k}}
		for corner := range 4 {
			gone := 0.0
			for y := 0.5; y < 30; y++ {
				for x := 0.5; x < 30; x++ {
					px, py := x, y
					if corner == 1 || corner == 2 {
						px = 100 - x
					}
					if corner >= 2 {
						py = 80 - y
					}
					gone += 1 - roundedRectCoverage(px, py, 0, 0, 100, 80, r)
				}
			}
			if gone /= 900; math.Abs(gone-c.cut) > 0.006 {
				t.Errorf("shape %v at corner %d takes %.4f of it, want %.4f", c.k, corner, gone, c.cut)
			}
		}
		in := r.Inner([4]float64{6, 6, 6, 6})
		edge := func(r *Radii, off float64) float64 { // along the diagonal
			from, to := 0.0, 60.0
			for range 40 {
				if m := (from + to) / 2; r.distance(m-off, m-off, 0, 0, 200-2*off, 200-2*off) > 0 {
					from = m
				} else {
					to = m
				}
			}
			return from * math.Sqrt2
		}
		want := 6.0
		if math.IsInf(c.k, 0) {
			want *= math.Sqrt2 // the corner of a square
		}
		if thick := edge(&in, 6) - edge(&r, 0); c.k != 0 && math.Abs(thick-want) > 0.6 {
			t.Errorf("shape %v has a border %.2f thick, want %.2f", c.k, thick, want)
		}
	}
}
