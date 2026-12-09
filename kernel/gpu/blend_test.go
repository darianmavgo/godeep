package gpu

import (
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// TestDiv255x2 checks the halved divide against (v+127)/255 for every value
// a blend can produce, in both halves at once.
func TestDiv255x2(t *testing.T) {
	for v := uint32(0); v <= 255*255; v++ {
		w := 255*255 - v
		got := div255x2(v | w<<16)
		if lo, hi := got&0xffff, got>>16; lo != (v+127)/255 || hi != (w+127)/255 {
			t.Fatalf("v %d: %d %d, want %d %d", v, lo, hi, (v+127)/255, (w+127)/255)
		}
	}
}

// TestBlendMatchesFormula compares Blend with the per-byte formula.
func TestBlendMatchesFormula(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	s := newPixels(37, 23)
	for range 200 {
		for i := range s.pix {
			s.pix[i] = byte(rng.Uint32())
		}
		want := append([]byte(nil), s.pix...)
		c := color.NRGBA{uint8(rng.Uint32()), uint8(rng.Uint32()), uint8(rng.Uint32()), uint8(1 + rng.IntN(254))}
		x0, y0 := rng.IntN(40)-3, rng.IntN(26)-3
		r := image.Rect(x0, y0, x0+rng.IntN(30), y0+rng.IntN(20))
		a := uint32(c.A)
		for y := range s.b.Dy() {
			for x := range s.b.Dx() {
				if !(image.Point{x, y}.In(r)) {
					continue
				}
				d := want[4*(y*s.b.Dx()+x):]
				for j, cv := range []uint8{c.B, c.G, c.R} {
					d[j] = byte((uint32(cv)*a + uint32(d[j])*(255-a) + 127) / 255)
				}
				d[3] = 0xff
			}
		}
		Blend(s, r, c)
		if string(s.pix) != string(want) {
			t.Fatalf("Blend %v with %v differs from the formula", r, c)
		}
	}
}
