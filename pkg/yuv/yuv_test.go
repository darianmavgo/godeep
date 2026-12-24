package yuv

import (
	"image"
	"testing"
)

// picture has a colour in each quarter: red, green, blue, white (BT.709,
// limited range).
func picture(w, h, depth int) *Image {
	size := 1
	if depth > 8 {
		size = 2
	}
	im := &Image{Width: w, Height: h, Depth: depth, Stride: w * size, Matrix: 1}
	im.Y, im.CbCr = make([]byte, im.Stride*h), make([]byte, im.Stride*(h+1)/2)
	colors := [4][3]byte{{63, 102, 240}, {173, 42, 26}, {32, 240, 118}, {235, 128, 128}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := colors[x*2/w+y*2/h*2]
			im.Y[y*im.Stride+x*size+size-1] = c[0]
			if y%2 == 0 && x%2 == 0 {
				im.CbCr[y/2*im.Stride+x*size+size-1] = c[1]
				im.CbCr[y/2*im.Stride+(x+1)*size+size-1] = c[2]
			}
		}
	}
	return im
}

func TestDraw(t *testing.T) {
	red, green, blue, white := [3]int{255, 0, 0}, [3]int{0, 255, 0}, [3]int{0, 0, 255}, [3]int{255, 255, 255}
	for _, c := range []struct {
		rotation int
		want     [4][3]int // top left, top right, bottom left, bottom right
	}{
		{0, [4][3]int{red, green, blue, white}},
		{90, [4][3]int{blue, red, white, green}},
		{180, [4][3]int{white, blue, green, red}},
		{270, [4][3]int{green, white, red, blue}},
	} {
		for _, depth := range []int{8, 10} {
			im := picture(64, 32, depth)
			for _, size := range []image.Point{im.Size(c.rotation), {200, 130}, {31, 17}} {
				const pad = 3
				w, h := size.X+2*pad, size.Y+2*pad
				dst := make([]byte, 4*w*h)
				r := image.Rect(pad, pad, pad+size.X, pad+size.Y)
				var tab Table
				tab.For(im)
				for y := 0; y < size.Y; y += 5 { // in strips
					tab.Draw(dst, 4*w, r, im, c.rotation, y, min(y+5, size.Y))
				}
				other := make([]byte, len(dst))
				tab.RGBA = true
				tab.Draw(other, 4*w, r, im, c.rotation, 0, size.Y)
				for i := 0; i < len(dst); i += 4 {
					if [4]byte(other[i:i+4]) != [4]byte{dst[i+2], dst[i+1], dst[i], dst[i+3]} {
						t.Fatalf("pixel %d: RGBA %v, BGRA %v", i/4, other[i:i+4], dst[i:i+4])
					}
				}
				for i, want := range c.want {
					x, y := pad+size.X/4+i%2*size.X/2, pad+size.Y/4+i/2*size.Y/2
					p := dst[4*(y*w+x):]
					for k, v := range want {
						if d := int(p[2-k]) - v; d < -3 || d > 3 {
							t.Errorf("turned %d, %d bits, to %v: quarter %d is %v instead of %v", c.rotation, depth, size, i, p[:4], want)
							break
						}
					}
				}
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						if in := image.Pt(x, y).In(r); in != (dst[4*(y*w+x)+3] == 255) {
							t.Fatalf("pixel %d,%d of %v", x, y, r)
						}
					}
				}
			}
		}
	}
}

func TestFit(t *testing.T) {
	if r := Fit(image.Pt(1920, 1080), image.Rect(10, 10, 110, 110)); r != image.Rect(10, 32, 110, 88) {
		t.Error(r)
	}
	if r := Fit(image.Pt(720, 1280), image.Rect(0, 0, 400, 200)); r != image.Rect(144, 0, 256, 200) {
		t.Error(r)
	}
}

func BenchmarkDraw(b *testing.B) {
	im := picture(1920, 1080, 8)
	dst := make([]byte, 4*1920*1080)
	var tab Table
	tab.For(im)
	for b.Loop() {
		tab.Draw(dst, 4*1920, image.Rect(0, 0, 1920, 1080), im, 0, 0, 1080)
	}
}

func TestFree(t *testing.T) {
	for i, c := range [][2]int{{8, 32}, {1080, 1920}, {7, 16}, {1080, 1920}} {
		im := NewImage(c[0], c[1])
		if len(im.Y) != c[0]*c[1] || len(im.CbCr) != c[1]*((c[0]+1)/2) || im.Width != 0 || im.At != 0 {
			t.Fatalf("%d: %d and %d bytes, width %d, at %v", i, len(im.Y), len(im.CbCr), im.Width, im.At)
		}
		im.Width, im.At = c[1], 5
		im.Free()
		im.Free() // twice does not lend it to two
		if a, b := NewImage(c[0], c[1]), NewImage(c[0], c[1]); &a.Y[0] == &b.Y[0] {
			t.Fatal("two pictures share memory")
		}
	}
	own := picture(4, 4, 8)
	own.Free()
	if im := NewImage(4, 4); &im.Y[0] == &own.Y[0] {
		t.Error("took a picture that is not of NewImage")
	}
}
