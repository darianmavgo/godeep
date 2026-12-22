package dcp

import (
	"image"
	"image/color"
	"testing"
)

// The pointer's surface must stay whole on the screen wherever the hot spot
// is, with the image where it belongs.
func TestPointerPlace(t *testing.T) {
	screen := image.Pt(3456, 2234)
	p := &pointer{hot: image.Pt(5, 7)}
	for _, at := range []image.Point{{}, {X: 3455}, {Y: 2233}, {X: 3455, Y: 2233}, {X: 5, Y: 7}, {X: 1728, Y: 1117}, {X: 3400, Y: 2175}, {X: -50, Y: 5000}} {
		p.at = at
		dst, off := p.place(screen)
		if !dst.In(image.Rectangle{Max: screen}) || dst.Dx() != pointerSide || dst.Dy() != pointerSide {
			t.Errorf("%v: surface %v isn't whole on the screen", at, dst)
		}
		if got := dst.Min.Add(off).Add(p.hot); got != at {
			t.Errorf("%v: the hot spot is at %v", at, got)
		}
	}
}

func TestPointerPixels(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	img.SetNRGBA(1, 1, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	b := pointerPixels(img, image.Pt(0, 1))
	if got := [4]byte(b[pointerStride:]); got != [4]byte{25, 50, 100, 128} {
		t.Errorf("premultiplied B, G, R, A: %v", got)
	}
	if got := [4]byte(b[2*pointerStride+4:]); got != [4]byte{3, 2, 1, 255} {
		t.Errorf("opaque: %v", got)
	}
	for _, off := range []image.Point{{X: -1, Y: -1}, {X: 63, Y: 63}} { // clipped
		n := 0
		for i := 3; i < pointerStride*pointerSide; i += 4 {
			if pointerPixels(img, off)[i] != 0 {
				n++
			}
		}
		if n != 1 {
			t.Errorf("offset %v: %d pixels, want 1", off, n)
		}
	}
}

func TestShrink(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 22, 32))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for _, w := range []int{3456, 1670, 100, 1} {
		out := shrink(img, w, 3456)
		if want := image.Pt(max(1, 22*w/3456), max(1, 32*w/3456)); out.Rect.Size() != want {
			t.Errorf("%d: %v, want %v", w, out.Rect.Size(), want)
		}
		for _, v := range out.Pix {
			if v != 0xff {
				t.Fatalf("%d: a pixel from outside the image", w)
			}
		}
	}
}
