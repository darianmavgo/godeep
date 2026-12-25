package skia

import (
	"math"

	"godeep/pkg/web/css"
)

// Filter does to s what f says, but for an url. scale pixels are a unit of f, and
// with edge a blur goes on with what is at the edges.
func (s *Sheet) Filter(f css.Filter, scale float64, edge bool) {
	v := f.V
	switch f.Op {
	case "blur":
		s.Blur(v*scale, edge)
	case "drop-shadow":
		sh := f.Shadow
		s.Shadow(int(math.Round(sh.OffsetX*scale)), int(math.Round(sh.OffsetY*scale)), sh.Blur*scale, sh.Color)
	case "opacity":
		s.Fade(v)
	case "brightness":
		s.Recolor([12]float64{v, 0, 0, 0, 0, v, 0, 0, 0, 0, v, 0})
	case "contrast":
		c := (1 - v) / 2
		s.Recolor([12]float64{v, 0, 0, c, 0, v, 0, c, 0, 0, v, c})
	case "invert":
		k := 1 - 2*v
		s.Recolor([12]float64{k, 0, 0, v, 0, k, 0, v, 0, 0, k, v})
	case "grayscale":
		s.Recolor(saturation(1 - v))
	case "saturate":
		s.Recolor(saturation(v))
	case "sepia":
		k := 1 - v
		s.Recolor([12]float64{0.393 + 0.607*k, 0.769 - 0.769*k, 0.189 - 0.189*k, 0,
			0.349 - 0.349*k, 0.686 + 0.314*k, 0.168 - 0.168*k, 0,
			0.272 - 0.272*k, 0.534 - 0.534*k, 0.131 + 0.869*k, 0})
	case "hue-rotate":
		sin, cos := math.Sincos(v * math.Pi / 180)
		s.Recolor([12]float64{0.213 + cos*0.787 - sin*0.213, 0.715 - cos*0.715 - sin*0.715, 0.072 - cos*0.072 + sin*0.928, 0,
			0.213 - cos*0.213 + sin*0.143, 0.715 + cos*0.285 + sin*0.140, 0.072 - cos*0.072 - sin*0.283, 0,
			0.213 - cos*0.213 - sin*0.787, 0.715 - cos*0.715 + sin*0.715, 0.072 + cos*0.928 + sin*0.072, 0})
	}
}

func saturation(v float64) [12]float64 {
	return [12]float64{0.213 + 0.787*v, 0.715 - 0.715*v, 0.072 - 0.072*v, 0,
		0.213 - 0.213*v, 0.715 + 0.285*v, 0.072 - 0.072*v, 0,
		0.213 - 0.213*v, 0.715 - 0.715*v, 0.072 + 0.928*v, 0}
}
