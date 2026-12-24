package yuv

import (
	"image"
	"math/rand/v2"
	"testing"
)

// Upright pictures of 8 bits are drawn in a faster way than those of 10; both
// come out the same but for the rounding.
func TestDrawDepths(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for _, size := range []image.Point{{64, 36}, {63, 35}, {1, 1}, {2, 3}} {
		stride := (size.X + 1) &^ 1
		im := &Image{Width: size.X, Height: size.Y, Depth: 8, Stride: stride, Y: make([]byte, stride*size.Y), CbCr: make([]byte, stride*((size.Y+1)/2))}
		for i := range im.Y {
			im.Y[i] = byte(rnd.Uint32())
		}
		for i := range im.CbCr {
			im.CbCr[i] = byte(rnd.Uint32())
		}
		deep := &Image{Width: size.X, Height: size.Y, Depth: 10, Stride: 2 * stride, Y: wide(im.Y), CbCr: wide(im.CbCr)}
		for _, to := range []image.Rectangle{image.Rect(0, 0, 150, 90), image.Rect(3, 5, 40, 20), image.Rect(0, 0, 64, 36), image.Rect(1, 1, 2, 2)} {
			for _, rgba := range []bool{false, true} {
				for _, full := range []bool{false, true} {
					im.Full, deep.Full = full, full
					table := Table{RGBA: rgba}
					table.For(im)
					var got [2][]byte
					for i, p := range []*Image{im, deep} {
						got[i] = make([]byte, 4*160*100)
						for y := 0; y < to.Dy(); y += 7 {
							table.Draw(got[i], 4*160, to, p, 0, y, min(y+7, to.Dy()))
						}
					}
					for i, a := range got[0] {
						if b := got[1][i]; int(a)-int(b) > 1 || int(b)-int(a) > 1 {
							t.Fatalf("%v to %v: byte %d is %d, and %d of 10 bits", size, to, i, a, b)
						}
					}
				}
			}
		}
	}
}

// wide is samples of 8 bits in 16, where the decoder has its 10 on top.
func wide(b []byte) []byte {
	out := make([]byte, 2*len(b))
	for i, v := range b {
		out[2*i+1] = v
	}
	return out
}

func BenchmarkDrawLarger(b *testing.B) {
	im := &Image{Width: 1920, Height: 1080, Depth: 8, Stride: 1920, Y: make([]byte, 1920*1080), CbCr: make([]byte, 1920*540)}
	for i := range im.Y {
		im.Y[i] = byte(16 + i%220)
	}
	for i := range im.CbCr {
		im.CbCr[i] = byte(60 + i%130)
	}
	var t Table
	t.For(im)
	dst := make([]byte, 4*3456*1944)
	for b.Loop() {
		for y := 0; y < 1944; y += 32 {
			t.Draw(dst, 4*3456, image.Rect(0, 0, 3456, 1944), im, 0, y, min(y+32, 1944))
		}
	}
}
