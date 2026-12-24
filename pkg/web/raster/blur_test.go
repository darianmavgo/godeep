package skia

import (
	"math"
	"testing"
)

// The slices of a blurred box must add up to what the blur is by definition.
func TestBlurredBox(t *testing.T) {
	const sigma = 6.0
	for _, radii := range []Radii{{}, Round(10), Round(20), Corners(15, 0, 15, 0)} {
		b := newBlurredBox(0, 0, 60, 40, radii, sigma)
		for _, at := range [][2]float64{{30, 20}, {0, 0}, {60, 20}, {3, 38}, {-5, 10}, {70, 50}} {
			var want float64
			const step = 0.5
			for y := -20.0; y < 60; y += step {
				for x := -20.0; x < 80; x += step {
					px, py := x+step/2, y+step/2
					dx, dy := px-at[0], py-at[1]
					want += roundedRectCoverage(px, py, 0, 0, 60, 40, radii) * math.Exp(-(dx*dx+dy*dy)/(2*sigma*sigma)) * step * step / (2 * math.Pi * sigma * sigma)
				}
			}
			b.row(at[1])
			if got := b.at(at[0]); math.Abs(got-want) > 0.01 {
				t.Errorf("radii %v at %v: %.3f, want %.3f", radii, at, got, want)
			}
		}
	}
}
