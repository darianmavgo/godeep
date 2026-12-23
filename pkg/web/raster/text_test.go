package skia

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// fillMask gives the same colours as image/draw.
func TestFillMask(t *testing.T) {
	mask := image.NewAlpha(image.Rect(0, 0, 32, 8))
	for i := range mask.Pix {
		mask.Pix[i] = uint8(i)
	}
	for _, bg := range []color.NRGBA{{255, 255, 255, 255}, {1, 130, 77, 255}, {40, 50, 60, 100}, {}} {
		for _, col := range []color.NRGBA{{0, 0, 0, 255}, {200, 90, 3, 255}, {255, 255, 255, 254}, {10, 200, 100, 128}, {9, 8, 7, 1}} {
			for _, to := range []image.Point{{3, 2}, {-5, -3}, {20, 6}} {
				got := image.NewNRGBA(image.Rect(0, 0, 40, 12))
				Fill(got, got.Rect, bg)
				want := image.NewNRGBA(got.Rect)
				copy(want.Pix, got.Pix)
				fillMask(got, to, mask, col)
				inked := image.NewAlpha(mask.Rect)
				for i, v := range mask.Pix {
					inked.Pix[i] = inkCurve(col)[v]
				}
				draw.DrawMask(want, mask.Rect.Add(to), image.NewUniform(col), image.Point{}, inked, image.Point{}, draw.Over)
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Errorf("%v on %v at %v differs", col, bg, to)
				}
			}
		}
	}
}
