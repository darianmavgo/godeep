package css

import (
	"image/color"
	"math"
)

// Lighter is c with by added to its lightness in HSL, which goes from 0 to 1.
func Lighter(c color.NRGBA, by float64) color.NRGBA {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	high, low := max(r, g, b), min(r, g, b)
	l, d := (high+low)/2, high-low
	h, s := 0.0, 0.0
	if d > 0 {
		s = d / (1 - math.Abs(2*l-1))
		switch high {
		case r:
			h = math.Mod((g-b)/d+6, 6)
		case g:
			h = (b-r)/d + 2
		default:
			h = (r-g)/d + 4
		}
	}
	out := hslRGB(h*60, s, min(1, max(0, l+by)))
	at := func(v float64) uint8 { return uint8(math.Round(min(1, max(0, v)) * 255)) }
	return color.NRGBA{at(out[0]), at(out[1]), at(out[2]), c.A}
}
