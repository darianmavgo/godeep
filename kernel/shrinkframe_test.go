package kernel

import (
	"image"
	"image/jpeg"
	"io"
	"math"
	"testing"
)

// oldShrink is what the recorder did before: the mean of 2 by 2 pixels,
// whatever it left out.
func oldShrink(pix []byte, stride int, size image.Point, wide int) *image.RGBA {
	w, h := wide, size.Y*wide/size.X
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		a := pix[y*size.Y/h*stride:]
		b := pix[min(size.Y-1, y*size.Y/h+1)*stride:]
		for x := range w {
			i, j := x*size.X/w*4, min(size.X-1, x*size.X/w+1)*4
			for c := range 3 {
				img.Pix[y*img.Stride+x*4+2-c] = uint8((int(a[i+c]) + int(a[j+c]) + int(b[i+c]) + int(b[j+c])) >> 2)
			}
			img.Pix[y*img.Stride+x*4+3] = 0xff
		}
	}
	return img
}

// stems is a white screen with black strokes that are four pixels wide.
func stems(size image.Point, stride int) (pix []byte, at []int) {
	pix = make([]byte, stride*size.Y)
	for i := range pix {
		pix[i] = 255
	}
	for x := 20; x+30 < size.X; x += 37 {
		at = append(at, x)
		for y := range size.Y {
			clear(pix[y*stride+x*4 : y*stride+x*4+16])
		}
	}
	return pix, at
}

func TestShrinkFrame(t *testing.T) {
	size := image.Pt(3456, 60)
	stride := size.X*4 + 64
	pix, at := stems(size, stride)
	ink := func(img *image.RGBA, x int) (sum float64) {
		for i := x*1280/size.X - 3; i < x*1280/size.X+6; i++ {
			sum += float64(255-img.RGBAAt(i, 5).R) / 255
		}
		return sum
	}
	img, old := shrinkFrame(pix, stride, size, 1280), oldShrink(pix, stride, size, 1280)
	worst, before := 0.0, 0.0
	for _, x := range at {
		const want = 4 * 1280 / 3456.0
		worst, before = max(worst, math.Abs(ink(img, x)-want)), max(before, math.Abs(ink(old, x)-want))
	}
	t.Logf("strokes are off by up to %.2f pixels, and with 2 by 2 pixels by %.2f", worst, before)
	if worst > 0.36 || worst >= before {
		t.Errorf("a stroke is off by %.2f pixels", worst)
	}

	// The colors are in their places, and no value wraps.
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+1], pix[i+2] = 10, 200, 255
	}
	for _, wide := range []int{1280, 4000, 100, 3455} {
		img := shrinkFrame(pix, stride, size, wide)
		for i := 0; i < len(img.Pix); i += 4 {
			if p := [4]byte(img.Pix[i:]); p != [4]byte{255, 200, 10, 255} {
				t.Fatalf("%d wide: %v at %d", wide, p, i/4)
			}
		}
	}
}

func BenchmarkShrinkFrame(b *testing.B) {
	size := image.Pt(3456, 2234)
	pix, _ := stems(size, size.X*4)
	b.Run("all", func(b *testing.B) {
		for b.Loop() {
			shrinkFrame(pix, size.X*4, size, 1280)
		}
	})
	b.Run("2x2", func(b *testing.B) {
		for b.Loop() {
			oldShrink(pix, size.X*4, size, 1280)
		}
	})
}

// BenchmarkFrame is all that a photo costs once the screen is copied.
func BenchmarkFrame(b *testing.B) {
	size := image.Pt(3456, 2234)
	pix, _ := stems(size, size.X*4)
	for name, shrink := range map[string]func([]byte, int, image.Point, int) *image.RGBA{"all": shrinkFrame, "2x2": oldShrink} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if err := jpeg.Encode(io.Discard, shrink(pix, size.X*4, size, 1280), &jpeg.Options{Quality: 82}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
