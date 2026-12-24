package skia

import (
	"image"
	"image/color"
	"testing"
)

func TestRadiiFit(t *testing.T) {
	for _, c := range []struct {
		in   Radii
		w, h float64
		want Radii
	}{
		{Corners(40, 0, 0, 40), 500, 40, Corners(20, 0, 0, 20)},
		{Corners(0, 40, 40, 0), 64, 40, Corners(0, 20, 20, 0)},
		{Round(5), 100, 40, Round(5)},
		{Round(999), 100, 40, Round(20)},
		{Corners(10, 30, 10, 30), 20, 200, Corners(5, 15, 5, 15)},
		{Round(5), 0, 40, Radii{}},
	} {
		if got := c.in.Fit(c.w, c.h); got != c.want {
			t.Errorf("%v in %v x %v: %v, want %v", c.in, c.w, c.h, got, c.want)
		}
	}
}

// A search box: round on the left, no border on the right, where its button is.
func TestStrokeBorderOpenSide(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 40))
	ink := color.NRGBA{A: 255}
	StrokeBorder(img, 0, 0, 100, 40, Corners(40, 0, 0, 40), [4]float64{1, 0, 1, 1}, [4]color.NRGBA{ink, {}, ink, ink})
	for _, p := range []struct {
		x, y int
		want bool
	}{
		{0, 0, false}, {0, 39, false}, {2, 2, false}, // the round corners
		{0, 20, true}, {50, 0, true}, {50, 39, true}, {99, 0, true}, {99, 39, true}, // sides, up to the open end
		{99, 20, false}, {50, 20, false}, {98, 5, false},
	} {
		if got := img.NRGBAAt(p.x, p.y).A > 128; got != p.want {
			t.Errorf("ink at %d,%d: %v", p.x, p.y, got)
		}
	}
}

func TestFillRoundedRectCorners(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 60, 40))
	FillRoundedRect(img, 0, 0, 60, 40, Corners(0, 20, 0, 0), color.NRGBA{R: 255, A: 255})
	for _, p := range []struct {
		x, y int
		want bool
	}{{0, 0, true}, {59, 0, false}, {59, 39, true}, {0, 39, true}, {30, 20, true}} {
		if got := img.NRGBAAt(p.x, p.y).A > 128; got != p.want {
			t.Errorf("filled at %d,%d: %v", p.x, p.y, got)
		}
	}
}

// A see-through pill of an odd height is painted once everywhere, also in the
// row its upper and lower half share.
func TestFillRoundedRectOddHeight(t *testing.T) {
	for _, h := range []float64{50, 51} {
		img := image.NewNRGBA(image.Rect(0, 0, 80, 60))
		FillRect(img, 0, 0, 80, 60, color.NRGBA{A: 255})
		FillRoundedRect(img, 0, 0, 80, h, Round(h/2), color.NRGBA{R: 255, G: 255, B: 255, A: 60})
		want := img.NRGBAAt(40, 10)
		for y := range int(h) {
			if got := img.NRGBAAt(40, y); got != want {
				t.Errorf("%v high: row %d is %v, want %v", h, y, got, want)
			}
		}
	}
}
