package skia

import (
	"math"
	"sync"
)

// blurredBox is a box with round corners after a Gaussian blur.
type blurredBox struct {
	x0, y0, x1, y1 float64
	radii          Radii
	unit           float64 // 1/sigma
	all            float64 // how much of the row is between straight sides
	parts          []blurredPart
}

// blurredPart is a slice of the box where the corners are, which counts for w
// in the row.
type blurredPart struct{ w, x0, x1 float64 }

const (
	normalReach = 4.0 // sigmas
	normalSteps = 256 // in one of them
)

// normals are the values of the normal distribution function.
var normals = sync.OnceValue(func() *[2*normalReach*normalSteps + 2]float64 {
	t := &[2*normalReach*normalSteps + 2]float64{}
	for i := range t {
		t[i] = 0.5 * math.Erfc((normalReach-float64(i)/normalSteps)/math.Sqrt2)
	}
	return t
})

func normal(t *[2*normalReach*normalSteps + 2]float64, v float64) float64 {
	switch {
	case v <= -normalReach:
		return 0
	case v >= normalReach:
		return 1
	}
	at := (v + normalReach) * normalSteps
	i := int(at)
	return t[i] + (t[i+1]-t[i])*(at-float64(i))
}

func newBlurredBox(x0, y0, x1, y1 float64, radii Radii, sigma float64) *blurredBox {
	return &blurredBox{x0: x0, y0: y0, x1: x1, y1: y1, radii: radii, unit: 1 / sigma}
}

// row gets b ready for the pixels whose middle is at py.
func (b *blurredBox) row(py float64) {
	t := normals()
	weight := func(from, to float64) float64 { return normal(t, (to-py)*b.unit) - normal(t, (from-py)*b.unit) }
	b.parts = b.parts[:0]
	corner := func(l, r int, down bool) float64 {
		left, right, leftDown, rightDown := b.radii.reach(l), b.radii.reach(r), b.radii.reach(l+4), b.radii.reach(r+4)
		high := max(leftDown, rightDown)
		if high <= 0 {
			return 0
		}
		n := min(12, max(3, int(math.Ceil(4*high*b.unit))))
		step := high / float64(n)
		for i := range n {
			d := (float64(i) + 0.5) * step // from the edge of the box
			from, to := b.y0+float64(i)*step, b.y0+float64(i+1)*step
			if down {
				from, to = b.y1-float64(i+1)*step, b.y1-float64(i)*step
			}
			w := weight(from, to)
			if w < 1e-4 {
				continue
			}
			in := func(i int, across, r float64) float64 {
				if d >= r {
					return 0
				}
				if b.radii.shaped(i) {
					return b.radii.cut(i, d)
				}
				return (r - math.Sqrt(r*r-(r-d)*(r-d))) * across / r
			}
			b.parts = append(b.parts, blurredPart{w, b.x0 + in(l, left, leftDown), b.x1 - in(r, right, rightDown)})
		}
		return high
	}
	top := corner(0, 1, false)
	bottom := corner(3, 2, true)
	b.all = max(0, weight(b.y0+top, b.y1-bottom))
}

// at is how much of the box there is at px of the row.
func (b *blurredBox) at(px float64) float64 {
	t := normals()
	v := b.all * (normal(t, (px-b.x0)*b.unit) - normal(t, (px-b.x1)*b.unit))
	for _, p := range b.parts {
		if p.x1 > p.x0 {
			v += p.w * (normal(t, (px-p.x0)*b.unit) - normal(t, (px-p.x1)*b.unit))
		}
	}
	return v
}
