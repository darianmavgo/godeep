package skia

import (
	"image"
	"image/color"
	"testing"
)

func drawn(b Border, w, h float64, r Radii) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	b.Draw(img, 0, 0, w, h, r)
	return img
}

func TestBorderStyles(t *testing.T) {
	grey := color.NRGBA{0x88, 0x88, 0x88, 255}
	dark, light, white := color.NRGBA{0x34, 0x34, 0x34, 255}, color.NRGBA{0xdd, 0xdd, 0xdd, 255}, color.NRGBA{255, 255, 255, 255}
	four := func(s string) [4]string { return [4]string{s, s, s, s} }
	for _, c := range []struct {
		style string
		wide  float64
		want  []color.NRGBA // down from the middle of the top
	}{
		{"solid", 2, []color.NRGBA{grey, grey, white}},
		{"double", 4, []color.NRGBA{grey, white, white, grey, white}},
		{"double", 5, []color.NRGBA{grey, grey, white, grey, grey, white}},
		{"double", 2, []color.NRGBA{grey, grey, white}},
		{"inset", 2, []color.NRGBA{dark, dark, white}},
		{"outset", 2, []color.NRGBA{light, light, white}},
		{"groove", 3, []color.NRGBA{dark, dark, light, white}},
		{"ridge", 3, []color.NRGBA{light, light, dark, white}},
		{"none", 3, []color.NRGBA{white}},
	} {
		w := c.wide
		img := drawn(Border{Width: [4]float64{w, w, w, w}, Color: [4]color.NRGBA{grey, grey, grey, grey}, Style: four(c.style)}, 40, 40, Radii{})
		for y, want := range c.want {
			got := img.NRGBAAt(20, y)
			if d := int(got.R) - int(want.R); d < -1 || d > 1 {
				t.Errorf("%s %v at %d: %v, want %v", c.style, w, y, got, want)
			}
		}
	}
}

func TestBorderTriangle(t *testing.T) {
	red := color.NRGBA{255, 0, 0, 255}
	img := drawn(Border{Width: [4]float64{20, 20, 20, 20}, Color: [4]color.NRGBA{red}}, 40, 40, Radii{})
	for _, p := range []struct {
		x, y int
		in   bool
	}{{20, 1, true}, {5, 2, true}, {2, 10, false}, {38, 10, false}, {20, 30, false}} {
		if got := img.NRGBAAt(p.x, p.y) == red; got != p.in {
			t.Errorf("%d,%d: %v", p.x, p.y, img.NRGBAAt(p.x, p.y))
		}
	}
}

// A dashed side begins and ends with a whole dash, on every length.
func TestDashesFillTheirLine(t *testing.T) {
	for _, style := range []string{"dashed", "dotted"} {
		for length := 40.0; length < 300; length++ {
			for thick := 1.0; thick < 8; thick++ {
				d := newDashes(length, thick, style, false)
				if d.whole {
					continue
				}
				if n := (length - d.on) / d.period; n-float64(int(n+0.5)) > 1e-6 || float64(int(n+0.5))-n > 1e-6 {
					t.Fatalf("%s %v thick, %v long: %v dashes after the first", style, thick, length, n)
				}
			}
		}
	}
	img := drawn(Border{Width: [4]float64{2, 2, 2, 2}, Color: [4]color.NRGBA{{A: 255}, {A: 255}, {A: 255}, {A: 255}}, Style: [4]string{"dashed", "dashed", "dashed", "dashed"}}, 60, 40, Round(10))
	black := 0
	for x := range 60 {
		if img.NRGBAAt(x, 0).R < 100 {
			black++
		}
	}
	if black < 18 || black > 32 {
		t.Errorf("%d dark pixels of 40 at the top", black)
	}
}
