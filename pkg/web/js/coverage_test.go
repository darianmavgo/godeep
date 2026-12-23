package js

import (
	"image"
	"math"
	"math/rand"
	"sort"
	"testing"
)

// slowCoverage is coverage in its plainest form: each line looks at all edges.
func slowCoverage(W, H int, polys [][]pt, evenOdd bool) []float32 {
	cov := make([]float32, W*H)
	for y := 0; y < H; y++ {
		for sub := 0; sub < subY; sub++ {
			sy := float64(y) + (float64(sub)+0.5)/subY
			var xs []xing
			for _, p := range polys {
				if len(p) < 3 {
					continue
				}
				for k := range p {
					a, b, dir := p[k], p[(k+1)%len(p)], 1
					if a.y > b.y {
						a, b, dir = b, a, -1
					}
					if sy >= a.y && sy < b.y {
						xs = append(xs, xing{a.x + (sy-a.y)*(b.x-a.x)/(b.y-a.y), dir})
					}
				}
			}
			sort.Slice(xs, func(i, j int) bool { return xs[i].x < xs[j].x })
			wind := 0
			for k := 0; k+1 < len(xs); k++ {
				if wind += xs[k].dir; wind == 0 || evenOdd && wind%2 == 0 {
					continue
				}
				for x := 0; x < W; x++ {
					if a := min(xs[k+1].x, float64(x+1)) - max(xs[k].x, float64(x)); a > 0 {
						cov[y*W+x] += float32(a / subY)
					}
				}
			}
		}
	}
	return cov
}

func TestCoverage(t *testing.T) {
	const W, H = 40, 30
	c := &canvas2d{img: image.NewRGBA(image.Rect(0, 0, W, H))}
	r := rand.New(rand.NewSource(1))
	for n := 0; n < 3000; n++ {
		var polys [][]pt
		for i := 0; i <= r.Intn(3); i++ {
			p := make([]pt, 2+r.Intn(12))
			for k := range p {
				p[k] = pt{r.Float64()*60 - 10, r.Float64()*50 - 10}
				if n%3 == 0 { // on pixel borders
					p[k] = pt{math.Round(p[k].x), math.Round(p[k].y)}
				}
			}
			polys = append(polys, p)
		}
		evenOdd := n%2 == 0
		want, got := slowCoverage(W, H, polys, evenOdd), make([]float32, W*H)
		if m := c.coverage(polys, evenOdd); m != nil {
			for y := 0; y < m.h; y++ {
				copy(got[(m.y0+y)*W+m.x0:], m.cov[y*m.w:(y+1)*m.w])
			}
		}
		for i := range want {
			if math.Abs(float64(want[i]-got[i])) > 1e-5 {
				t.Fatalf("shape %d, pixel %d,%d: %v, want %v", n, i%W, i/W, got[i], want[i])
			}
		}
	}
}
