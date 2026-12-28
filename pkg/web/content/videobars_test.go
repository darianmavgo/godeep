package content

import (
	"context"
	"image"
	"testing"

	"github.com/darianmavgo/puremedia/yuv"
)

// A video of other proportions than its element has black bars, whatever was
// in the buffer before, and the video is all of the rest.
func TestVideoBars(t *testing.T) {
	im := &yuv.Image{Width: 64, Height: 36, Depth: 8, Stride: 64, Y: make([]byte, 64*36), CbCr: make([]byte, 64*18)}
	for i := range im.Y {
		im.Y[i] = 235
	}
	for i := range im.CbCr {
		im.CbCr[i] = 128
	}
	for _, size := range []image.Point{{300, 100}, {100, 300}, {160, 90}, {161, 91}, {170, 90}, {7, 200}} {
		dst := image.NewNRGBA(image.Rectangle{Max: size})
		for i := range dst.Pix {
			dst.Pix[i] = 77
		}
		var table yuv.Table
		drawVideo(dst, im, &table, func(n int, draw func(int)) {
			for i := range n {
				draw(i)
			}
		})
		r := yuv.Fit(image.Pt(64, 36), dst.Rect)
		if d := size.Sub(r.Size()); d.X <= 2 && d.Y <= 2 {
			r = dst.Rect
		}
		for y := range size.Y {
			for x := range size.X {
				want := byte(0)
				if image.Pt(x, y).In(r) {
					want = 255
				}
				if c := dst.NRGBAAt(x, y); c.R != want || c.G != want || c.B != want || c.A != 255 {
					t.Fatalf("%v: %v at %d,%d, want %d", size, c, x, y, want)
				}
			}
		}
	}
}

func BenchmarkDrawVideo(b *testing.B) {
	im := &yuv.Image{Width: 1920, Height: 1080, Depth: 8, Stride: 1920, Y: make([]byte, 1920*1080), CbCr: make([]byte, 1920*540)}
	for i := range im.Y {
		im.Y[i] = byte(16 + i%200)
	}
	for i := range im.CbCr {
		im.CbCr[i] = byte(100 + i%50)
	}
	d := startDrawers(func(f func(context.Context)) { go f(b.Context()) })
	defer d.stop()
	var table yuv.Table
	for _, size := range []image.Point{{1896, 1066}, {3456, 1986}} {
		dst := image.NewNRGBA(image.Rectangle{Max: size})
		b.Run(size.String(), func(b *testing.B) {
			for b.Loop() {
				drawVideo(dst, im, &table, d.strips)
			}
		})
	}
}
