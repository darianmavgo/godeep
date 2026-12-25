package webaudio

import (
	"math"
	"testing"
)

// A tone stays the tone it was, half a kernel later, whatever the pieces that
// the resampler is asked for.
func TestResampler(t *testing.T) {
	for _, c := range [][2]float64{{44100, 48000}, {96000, 48000}, {22050, 48000}, {48000, 44100}, {768000, 48000}, {3000, 48000}} {
		one, two := NewResampler(c[0], c[1]), NewResampler(c[0], c[1])
		tone := func(at float64) float64 { return math.Sin(2 * math.Pi * 440 * at / c[0]) }
		source := func() func([]float32) {
			n := 0
			return func(to []float32) {
				for i := range to {
					to[i] = float32(tone(float64(n)))
					n++
				}
			}
		}
		a, b := make([]float32, 4000), make([]float32, 4000)
		one.Fill(a, source())
		read := source()
		for i := 0; i < len(b); i += 160 {
			two.Fill(b[i:][:160], read)
		}
		near := .01
		if c[0] > 4*c[1] { // the kernel is short for so much
			near = .05
		}
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%v: %d: %v in pieces, %v at once", c, i, b[i], a[i])
			}
			at := float64(i)*c[0]/c[1] - resampleKernel/2
			if at > resampleKernel && math.Abs(float64(a[i])-tone(at)) > near {
				t.Fatalf("%v: %d: %v, not %v", c, i, a[i], tone(at))
			}
		}
	}
}
