package skia

import (
	"image"
	"math"
)

// blends are the separable modes of mix-blend-mode: what b, behind, and s give.
var blends = map[string]func(b, s float32) float32{
	"multiply": func(b, s float32) float32 { return b * s },
	"screen":   screen,
	"overlay":  func(b, s float32) float32 { return hardLight(s, b) },
	"darken":   func(b, s float32) float32 { return min(b, s) },
	"lighten":  func(b, s float32) float32 { return max(b, s) },
	"color-dodge": func(b, s float32) float32 {
		switch {
		case b == 0:
			return 0
		case s >= 1:
			return 1
		}
		return min(1, b/(1-s))
	},
	"color-burn": func(b, s float32) float32 {
		switch {
		case b >= 1:
			return 1
		case s <= 0:
			return 0
		}
		return 1 - min(1, (1-b)/s)
	},
	"hard-light": hardLight,
	"soft-light": func(b, s float32) float32 {
		if s <= 0.5 {
			return b - (1-2*s)*b*(1-b)
		}
		d := float32(math.Sqrt(float64(b)))
		if b <= 0.25 {
			d = ((16*b-12)*b + 4) * b
		}
		return b + (2*s-1)*(d-b)
	},
	"difference": func(b, s float32) float32 { return max(b-s, s-b) },
	"exclusion":  func(b, s float32) float32 { return b + s - 2*b*s },
}

func screen(b, s float32) float32 { return b + s - b*s }

func hardLight(b, s float32) float32 {
	if s <= 0.5 {
		return b * 2 * s
	}
	return screen(b, 2*s-1)
}

type rgb [3]float32

func lum(c rgb) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }
func sat(c rgb) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func (c rgb) withLum(l float32) rgb {
	d := l - lum(c)
	for i := range c {
		c[i] += d
	}
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	for i := range c {
		if lo < 0 {
			c[i] = l + (c[i]-l)*l/(l-lo)
		}
		if hi > 1 {
			c[i] = l + (c[i]-l)*(1-l)/(hi-l)
		}
	}
	return c
}

func (c rgb) withSat(s float32) rgb {
	lo, had := min(c[0], c[1], c[2]), sat(c)
	if had <= 0 {
		return rgb{}
	}
	for i := range c {
		c[i] = (c[i] - lo) * s / had
	}
	return c
}

// whole are the modes that look at a color as a whole.
var whole = map[string]func(b, s rgb) rgb{
	"hue":        func(b, s rgb) rgb { return s.withSat(sat(b)).withLum(lum(b)) },
	"saturation": func(b, s rgb) rgb { return b.withSat(sat(s)).withLum(lum(b)) },
	"color":      func(b, s rgb) rgb { return s.withLum(lum(b)) },
	"luminosity": func(b, s rgb) rgb { return b.withLum(lum(s)) },
}

// Blend gives s the colors that it has to be drawn with on behind, for a
// mix-blend-mode. Where behind is seen through, less of them is mixed.
func (s *Sheet) Blend(behind *Sheet, mode string) {
	one, all := blends[mode], whole[mode]
	add := mode == "plus-lighter"
	if one == nil && all == nil && !add {
		return
	}
	r := s.Rect.Intersect(behind.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		top := s.Pix[4*((y-s.Rect.Min.Y)*s.Rect.Dx()+r.Min.X-s.Rect.Min.X):][:4*r.Dx()]
		under := behind.Pix[4*((y-behind.Rect.Min.Y)*behind.Rect.Dx()+r.Min.X-behind.Rect.Min.X):][:4*r.Dx()]
		for i := 0; i < len(top); i += 4 {
			as, ab := top[i+3], under[i+3]
			if as == 0 || ab == 0 {
				continue
			}
			if add {
				// Both add up, and Draw adds what it leaves of behind again.
				a := float32(as) / 255
				if ab < 255 {
					a = 1 - (255-min(255, float32(as)+float32(ab)))/(255-float32(ab))
				}
				for k := range 3 {
					sum := min(255, float32(top[i+k])+float32(under[i+k]))
					top[i+k] = uint8(max(0, sum-(1-a)*float32(under[i+k])) + 0.5)
				}
				top[i+3] = uint8(a*255 + 0.5)
				continue
			}
			fs, fb := 1/float32(as), 1/float32(ab)
			var cs, cb, out rgb
			for k := range 3 {
				cs[k], cb[k] = float32(top[i+k])*fs, float32(under[i+k])*fb
			}
			if one != nil {
				for k := range 3 {
					out[k] = one(cb[k], cs[k])
				}
			} else {
				out = all(cb, cs)
			}
			part := float32(ab) / 255
			for k := range 3 {
				v := cs[k] + (out[k]-cs[k])*part
				top[i+k] = uint8(min(1, max(0, v))*float32(as) + 0.5)
			}
		}
	}
}

// Filled is the part of s that has something on it.
func (s *Sheet) Filled() (r image.Rectangle) {
	w := s.Rect.Dx()
	for y := range s.Rect.Dy() {
		row := s.Pix[4*y*w:][:4*w]
		x0, x1 := 0, w
		for x0 < w && row[4*x0+3] == 0 {
			x0++
		}
		for x1 > x0 && row[4*x1-1] == 0 {
			x1--
		}
		if x0 < x1 {
			r = r.Union(image.Rect(x0, y, x1, y+1))
		}
	}
	return r.Add(s.Rect.Min)
}

// Put sets what is in s, which is opaque, on dst.
func (s *Sheet) Put(dst *image.NRGBA) {
	r := s.Rect.Intersect(dst.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()], s.Pix[4*((y-s.Rect.Min.Y)*s.Rect.Dx()+r.Min.X-s.Rect.Min.X):])
	}
}

// Image is s as a picture with the same pixels.
func (s *Sheet) Image() *image.NRGBA {
	return &image.NRGBA{Pix: s.Pix, Stride: 4 * s.Rect.Dx(), Rect: s.Rect}
}
