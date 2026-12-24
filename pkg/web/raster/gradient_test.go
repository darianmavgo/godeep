package skia

import (
	"image"
	"image/color"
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
