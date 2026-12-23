package skia

import (
	"image/color"
	"math"
	"sync"
)

// Letters with smooth edges look thinner in white on black than in black on
// white, though the same part of each pixel is covered. Chrome evens this out
// by how light the color of the text is, and so does this: these are its
// curve (Skia, SkMaskGamma) and the values that fit what it paints on Windows.
const (
	inkContrast = 0.9
	inkGamma    = 1.8
)

var inkCurves [8]struct {
	once sync.Once
	to   [256]uint8
}

// inkCurve is how strongly each part of a pixel is painted in col.
func inkCurve(col color.NRGBA) *[256]uint8 {
	lin := func(v float64) float64 { return math.Pow(v, inkGamma) }
	light := math.Pow(0.2126*lin(float64(col.R)/255)+0.7152*lin(float64(col.G)/255)+0.0722*lin(float64(col.B)/255), 1/inkGamma)
	step := min(7, int(light*255+0.5)>>5)
	c := &inkCurves[step]
	c.once.Do(func() {
		src := float64(step<<5|step<<2|step>>1) / 255
		behind := 1 - src // what it is most likely painted on
		contrast := inkContrast * lin(behind)
		for i := range c.to {
			a := float64(i) / 255
			a += (1 - a) * contrast * a
			if math.Abs(behind-src) >= 1.0/256 {
				a = (math.Pow(lin(src)*a+lin(behind)*(1-a), 1/inkGamma) - behind) / (src - behind)
			}
			c.to[i] = uint8(min(1, max(0, a))*255 + 0.5)
		}
	})
	return &c.to
}
