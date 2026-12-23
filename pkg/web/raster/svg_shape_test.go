package skia

import (
	"image"
	"image/color"
	"testing"
)

// In a box of another shape, an svg is placed as its preserveAspectRatio says.
func TestSVGInABoxOfAnotherShape(t *testing.T) {
	for _, c := range []struct {
		par                string
		box, want          image.Point
		x0, y0, wide, high int
	}{
		{"", image.Pt(12, 24), image.Pt(12, 24), 0, 6, 12, 12},
		{"xMinYMin meet", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 24, 24},
		{"xMaxYMid", image.Pt(48, 24), image.Pt(48, 24), 24, 0, 24, 24},
		{"none", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 48, 24},
		{"xMidYMid slice", image.Pt(48, 24), image.Pt(48, 24), 0, 0, 48, 24},
	} {
		s, err := NewSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" preserveAspectRatio="`+c.par+`"><circle cx="12" cy="12" r="12"/></svg>`), color.NRGBA{A: 255}, 24, 24)
		if err != nil {
			t.Fatal(err)
		}
		img := s.at(c.box)
		if img.Bounds().Size() != c.want {
			t.Errorf("%q: drawn at %v, want %v", c.par, img.Bounds().Size(), c.want)
			continue
		}
		var got image.Rectangle
		for y := range c.want.Y {
			for x := range c.want.X {
				if _, _, _, a := img.At(x, y).RGBA(); a > 0x4000 {
					got = got.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if want := image.Rect(c.x0, c.y0, c.x0+c.wide, c.y0+c.high); got != want {
			t.Errorf("%q: the circle covers %v, want %v", c.par, got, want)
		}
	}
}
