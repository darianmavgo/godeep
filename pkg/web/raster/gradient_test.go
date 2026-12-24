package skia

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func BenchmarkFillGradient(b *testing.B) {
	dst := image.NewNRGBA(image.Rect(0, 0, 1280, 800))
	stops := []Stop{{0, color.NRGBA{255, 0, 0, 255}}, {0.5, color.NRGBA{0, 255, 0, 255}}, {1, color.NRGBA{0, 0, 255, 128}}}
	for name, g := range map[string]Gradient{
		"down":     LinearGradient(0, 0, 1280, 800, 180, stops),
		"slanting": LinearGradient(0, 0, 1280, 800, 135, stops),
		"radial":   {X0: 640, Y0: 400, Radial: true, RX: 900, RY: 500, Stops: stops},
		"conic":    {X0: 640, Y0: 400, Round: true, Stops: stops},
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				FillGradient(dst, 0, 0, 1280, 800, Radii{}, g, 1)
			}
		})
	}
}

// What is see-through gives the colors that Chrome has on tailwindcss.com.
func TestOverRoundsAsSkia(t *testing.T) {
	for _, c := range []struct{ ink, under, want color.NRGBA }{
		{color.NRGBA{3, 7, 18, 13}, color.NRGBA{255, 255, 255, 255}, color.NRGBA{242, 242, 243, 255}},
		{color.NRGBA{3, 7, 18, 13}, color.NRGBA{242, 242, 243, 255}, color.NRGBA{229, 229, 231, 255}},
		{color.NRGBA{255, 255, 255, 26}, color.NRGBA{3, 7, 18, 255}, color.NRGBA{28, 32, 42, 255}},
	} {
		dst := image.NewNRGBA(image.Rect(0, 0, 3, 3))
		Fill(dst, dst.Rect, c.under)
		FillRect(dst, 0, 0, 3, 3, c.ink)
		if got := dst.NRGBAAt(1, 1); got != c.want {
			t.Errorf("%v over %v is %v, want %v", c.ink, c.under, got, c.want)
		}
	}
	for a := range 256 {
		if over(255, a, 255) != 255 || over(0, a, 0) != 0 {
			t.Errorf("%d of white on white or of black on black shows", a)
		}
	}
}

// The first row of Skia's pattern, and what it does to a color between two.
func TestGradientsAreDithered(t *testing.T) {
	for x, want := range []float64{0, 48, 12, 60, 3, 51, 15, 63} {
		if got := (ditherTones[0][x]*128 + 63) / 2; got != want {
			t.Errorf("tone %d is %v, want %v", x, got, want)
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	half := []Stop{{0, color.NRGBA{100, 100, 100, 255}}, {1, color.NRGBA{101, 101, 101, 255}}}
	FillGradient(dst, 0, -1000, 8, 2008, Radii{}, LinearGradient(0, -1000, 8, 2008, 180, half), 1)
	n := 0
	for y := range 8 {
		for x := range 8 {
			n += int(dst.NRGBAAt(x, y).R) - 100
		}
	}
	if n < 28 || n > 36 {
		t.Errorf("%d of 64 pixels are lighter in the middle, want half of them", n)
	}
	// A hard edge at the end of a period belongs to the color before it.
	dark, light := color.NRGBA{A: 255}, color.NRGBA{255, 255, 255, 255}
	tile := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	g := LinearGradient(0, 0, 10, 10, 315, []Stop{{0, dark}, {1 / math.Hypot(10, 10), dark}, {1 / math.Hypot(10, 10), light}, {0.5, light}})
	g.Repeat = true
	FillGradient(tile, 0, 0, 10, 10, Radii{}, g, 1)
	for y := range 10 {
		n := 0
		for x := range 10 {
			if tile.NRGBAAt(x, y).R < 128 {
				n++
			}
		}
		if n != 1 {
			t.Errorf("row %d of the stripes has %d dark pixels, want 1", y, n)
		}
	}
}
