package gpu

import (
	"fmt"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

func newPixels(w, h int) *Offscreen { return NewOffscreen(w, h) }

func maxDiff(a, b *Offscreen) int {
	m := 0
	for i := range a.pix {
		m = max(m, int(a.pix[i])-int(b.pix[i]), int(b.pix[i])-int(a.pix[i]))
	}
	return m
}

// tolerance: the corners are smaller masks, which x/image/vector
// accumulates in fixed point (big ones in float), so an edge pixel may
// round a little differently. 20,000 random shapes differed by at most 3.
const tolerance = 3

// pathRoundRect is FillRoundRect as it was: the whole outline through the
// rasterizer.
func pathRoundRect(s Surface, r image.Rectangle, rad float32, c color.NRGBA) {
	var p Path
	p.RoundRect(r, rad)
	FillPath(s, &p, c)
}

func TestFillRoundRectMatchesPath(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 600 {
		w, h := 20+rng.IntN(80), 20+rng.IntN(80)
		x0, y0 := rng.IntN(w)-10, rng.IntN(h)-10
		r := image.Rect(x0, y0, x0+1+rng.IntN(w), y0+1+rng.IntN(h))
		rad := rng.Float32() * 40
		c := color.NRGBA{uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(1 + rng.IntN(255))}
		a, b := newPixels(w, h), newPixels(w, h)
		for j := range a.pix {
			a.pix[j] = byte(j * 7)
			if j%4 == 3 {
				a.pix[j] = 0xff // surfaces are opaque
			}
		}
		copy(b.pix, a.pix)
		FillRoundRect(a, r, rad, c)
		pathRoundRect(b, r, rad, c)
		// The corners are smaller masks, which x/image/vector accumulates in
		// fixed point (big ones in float), so an edge pixel's coverage may
		// round a little differently: at most 3 of 255, invisible.
		if d := maxDiff(a, b); d > tolerance {
			t.Fatalf("case %d: %v rad %v on %dx%d: %s", i, r, rad, w, h, firstDiff(a, b))
		}
	}
}

func firstDiff(a, b *Offscreen) string {
	for i := range a.pix {
		if d := int(a.pix[i]) - int(b.pix[i]); d > tolerance || d < -tolerance {
			n := i / 4
			return fmt.Sprintf("pixel (%d,%d) byte %d: %d, path %d", n%a.b.Dx(), n/a.b.Dx(), i%4, a.pix[i], b.pix[i])
		}
	}
	return "equal"
}

func BenchmarkFillRoundRect(b *testing.B) {
	s := newPixels(3456, 2234)
	r := image.Rect(100, 100, 1700, 1100)
	for b.Loop() {
		FillRoundRect(s, r, 20, color.NRGBA{0x40, 0x60, 0x90, 0x80})
	}
}
