package skia

import (
	"image"
	"image/color"
	"testing"
)

func TestDrawImageStyledAlphaOver(t *testing.T) {
	bg := color.NRGBA{15, 23, 42, 255}
	fg := color.NRGBA{56, 189, 248, 255}

	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	// Top-left transparent, bottom-right opaque cyan.
	for y := 4; y < 8; y++ {
		for x := 4; x < 8; x++ {
			src.SetNRGBA(x, y, fg)
		}
	}

	cases := []struct {
		name   string
		dstR   image.Rectangle
		radius float64
	}{
		{"1:1", image.Rect(0, 0, 8, 8), 0},
		{"scaled", image.Rect(0, 0, 16, 16), 0},
		{"rounded", image.Rect(0, 0, 16, 16), 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dst := image.NewNRGBA(tc.dstR)
			Fill(dst, tc.dstR, bg)
			DrawImageStyled(dst, tc.dstR, src, Round(tc.radius), false)

			// Transparent corner of src must preserve dark background (not overwrite with clear/white).
			gotBG := dst.NRGBAAt(1, 1)
			if gotBG != bg {
				t.Fatalf("transparent pixel = %v, want background %v", gotBG, bg)
			}
			// Opaque interior of src must show foreground color.
			mx, my := tc.dstR.Dx()*3/4, tc.dstR.Dy()*3/4
			gotFG := dst.NRGBAAt(mx, my)
			if gotFG != fg {
				t.Fatalf("opaque pixel at (%d,%d) = %v, want %v", mx, my, gotFG, fg)
			}
		})
	}
}
