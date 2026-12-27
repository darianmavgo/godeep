package skia

import (
	"bytes"
	"image"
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

// Lift, Copy, Sheet.Blur (small and large sigma exercising reduce/blurLines/enlarge),
// and Sheet.Draw (zoom == 1 and zoom > 1) must be deterministic and match on sheets
// larger than severalCores.
func TestEffectParallelStrips(t *testing.T) {
	const w, h = 1024, 512 // 2 MB > severalCores (1 MB)
	r := image.Rect(0, 0, w, h)
	makePair := func() (*image.NRGBA, *image.NRGBA) {
		black := image.NewNRGBA(r)
		white := image.NewNRGBA(r)
		for y := range h {
			for x := range w {
				off := 4 * (y*w + x)
				cr := uint8((x * 255) / w)
				cg := uint8((y * 255) / h)
				cb := uint8((x ^ y) & 0xff)
				a := uint8(64 + ((x+y)*191)/(w+h))
				// Premultiplied over black vs white.
				black.Pix[off] = uint8(int(cr) * int(a) / 255)
				black.Pix[off+1] = uint8(int(cg) * int(a) / 255)
				black.Pix[off+2] = uint8(int(cb) * int(a) / 255)
				black.Pix[off+3] = 255
				white.Pix[off] = uint8(int(cr)*int(a)/255 + 255 - int(a))
				white.Pix[off+1] = uint8(int(cg)*int(a)/255 + 255 - int(a))
				white.Pix[off+2] = uint8(int(cb)*int(a)/255 + 255 - int(a))
				white.Pix[off+3] = 255
			}
		}
		return black, white
	}

	b1, w1 := makePair()
	s1 := Lift(b1, w1)
	b2, w2 := makePair()
	s2 := Lift(b2, w2)
	if !bytes.Equal(s1.Pix, s2.Pix) {
		t.Fatal("Lift is not deterministic across parallel strips")
	}
	if s1.Pix[3] == 0 {
		t.Fatal("Lift produced zero alpha")
	}

	c1 := Copy(b1, r)
	if !bytes.Equal(c1.Pix, b1.Pix) {
		t.Fatal("Copy pixels differ from source")
	}

	// Small sigma exercises blurLines directly.
	smallA := &Sheet{Rect: r, Pix: bytes.Clone(s1.Pix)}
	smallB := &Sheet{Rect: r, Pix: bytes.Clone(s1.Pix)}
	smallA.Blur(2.0, true)
	smallB.Blur(2.0, true)
	if !bytes.Equal(smallA.Pix, smallB.Pix) {
		t.Fatal("Blur(2.0) is not deterministic")
	}

	// Large sigma exercises reduce -> blurLines -> enlarge.
	bigA := &Sheet{Rect: r, Pix: bytes.Clone(s1.Pix)}
	bigB := &Sheet{Rect: r, Pix: bytes.Clone(s1.Pix)}
	bigA.Blur(12.0, true)
	bigB.Blur(12.0, true)
	if !bytes.Equal(bigA.Pix, bigB.Pix) {
		t.Fatal("Blur(12.0) is not deterministic")
	}

	// Draw with zoom == 1 and zoom > 1.
	dst1 := image.NewNRGBA(r)
	dst2 := image.NewNRGBA(r)
	bigA.Draw(dst1, 1, 0.8)
	bigB.Draw(dst2, 1, 0.8)
	if !bytes.Equal(dst1.Pix, dst2.Pix) {
		t.Fatal("Draw(zoom=1) is not deterministic")
	}
	bigDst1 := image.NewNRGBA(image.Rect(0, 0, w*2, h*2))
	bigDst2 := image.NewNRGBA(image.Rect(0, 0, w*2, h*2))
	bigA.Draw(bigDst1, 2, 0.7)
	bigB.Draw(bigDst2, 2, 0.7)
	if !bytes.Equal(bigDst1.Pix, bigDst2.Pix) {
		t.Fatal("Draw(zoom=2) is not deterministic")
	}
}
