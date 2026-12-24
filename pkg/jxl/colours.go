package jxl

import "math"

type matrix [3][3]float64

func (a matrix) mul(b matrix) (c matrix) {
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				c[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return
}

func (a matrix) of(v [3]float64) (o [3]float64) {
	for i := range 3 {
		o[i] = a[i][0]*v[0] + a[i][1]*v[1] + a[i][2]*v[2]
	}
	return
}

func (a matrix) inverse() (o matrix) {
	for i := range 3 {
		for j := range 3 {
			k, l, m, n := (j+1)%3, (j+2)%3, (i+1)%3, (i+2)%3
			o[i][j] = a[k][m]*a[l][n] - a[k][n]*a[l][m]
		}
	}
	det := a[0][0]*o[0][0] + a[0][1]*o[1][0] + a[0][2]*o[2][0]
	check(math.Abs(det) > 1e-10, "the primary colours can't be used")
	for i := range 3 {
		for j := range 3 {
			o[i][j] /= det
		}
	}
	return
}

func white(xy [2]float64) [3]float64 {
	check(xy[0] >= 0 && xy[0] <= 1 && xy[1] > 0 && xy[1] <= 1, "the white point can't be used")
	return [3]float64{xy[0] / xy[1], 1, (1 - xy[0] - xy[1]) / xy[1]}
}

// toXYZ is from light in the colours of c to XYZ.
func (c *colour) toXYZ() matrix {
	var p matrix
	for i := range 3 {
		x, y := c.xy[1+i][0], c.xy[1+i][1]
		p[0][i], p[1][i], p[2][i] = x, y, 1-x-y
	}
	by := p.inverse().of(white(c.xy[0]))
	for i := range 3 {
		for j := range 3 {
			p[i][j] *= by[j]
		}
	}
	return p
}

// toD50 is toXYZ for eyes that see D50 as white.
func (c *colour) toD50() matrix {
	cone := matrix{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	from, to := cone.of(white(c.xy[0])), cone.of([3]float64{0.96422, 1, 0.82521})
	var by matrix
	for i := range 3 {
		check(math.Abs(from[i]) > 1e-10, "the white point can't be used")
		by[i][i] = to[i] / from[i]
	}
	return cone.inverse().mul(by).mul(cone).mul(c.toXYZ())
}

func srgb() *colour {
	c := &colour{white: whiteD65, prim: primSRGB, tf: tfSRGB}
	c.points()
	return c
}

var luminance = [3]float64{0.2126, 0.7152, 0.0722}

// output is the space that colours stored as XYB are given out in.
func (f *fileHeader) output() *colour {
	if f.colour.icc {
		return srgb()
	}
	return &f.colour
}

// fromXYB takes planes from XYB to the colours that the file names.
func (f *fileHeader) fromXYB(p []*plane) {
	out := f.output()
	var m matrix
	for i, v := range f.matrix {
		m[i/3][i%3] = float64(v)
	}
	lum := luminance
	switch {
	case out.space == spaceGray:
		m = matrix{luminance, luminance, luminance}.mul(m)
	case out.prim != primSRGB || out.white != whiteD65:
		lum = out.toXYZ()[1]
		m = out.toD50().inverse().mul(srgb().toD50()).mul(m)
	}
	by := 255 / f.intensity
	var root, bias [3]float32
	for i, v := range f.biases {
		root[i], bias[i] = float32(math.Cbrt(float64(v))), v*by
	}
	var n [9]float32
	for i := range n {
		n[i] = float32(m[i/3][i%3])
	}
	enc := out.encoder(float64(f.intensity), lum)
	x, y, b := p[0].pix, p[1].pix, p[2].pix
	y, b = y[:len(x)], b[:len(x)]
	for i := range x {
		l, m, s := y[i]+x[i]-root[0], y[i]-x[i]-root[1], b[i]-root[2]
		l, m, s = l*l*l*by+bias[0], m*m*m*by+bias[1], s*s*s*by+bias[2]
		x[i] = n[0]*l + n[1]*m + n[2]*s
		y[i] = n[3]*l + n[4]*m + n[5]*s
		b[i] = n[6]*l + n[7]*m + n[8]*s
	}
	enc(x, y, b)
}

const (
	pqM1 = 2610.0 / 16384
	pqM2 = 2523.0 / 4096 * 128
	pqC1 = 3424.0 / 4096
	pqC2 = 2413.0 / 4096 * 32
	pqC3 = 2392.0 / 4096 * 32

	hlgA = 0.17883277
	hlgB = 1 - 4*hlgA
	hlgC = 0.5599107295
)

func hlgGamma(nits float64) float64 { return 1.2 * math.Pow(1.111, math.Log2(nits/1000)) }

// each makes a function for planes from one for numbers that aren't negative;
// negative ones mirror them.
func each(f func(float64) float64) func(p ...[]float32) {
	return func(p ...[]float32) {
		for _, p := range p {
			for i, v := range p {
				p[i] = float32(math.Copysign(f(math.Abs(float64(v))), float64(v)))
			}
		}
	}
}

// sRGBCurve is a table of the sRGB curve, by the root of light.
var sRGBCurve = func() (t [4098]float32) {
	for i := range t {
		v := float64(i) / 4096
		t[i] = float32(encodeSRGB(v * v))
	}
	return
}()

func encodeSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func decodeSRGB(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func fastSRGB(p ...[]float32) {
	for _, p := range p {
		for i, v := range p {
			a := absf(v)
			switch {
			case a <= 0.0031308:
				p[i] = v * 12.92
				continue
			case a < 1:
				r := float32(math.Sqrt(float64(a))) * 4096
				n := int(r)
				a = sRGBCurve[n] + (sRGBCurve[n+1]-sRGBCurve[n])*(r-float32(n))
			default:
				a = float32(encodeSRGB(float64(a)))
			}
			if v < 0 {
				a = -a
			}
			p[i] = a
		}
	}
}

// encoder is from light, where 1 is the brightest that a picture has, to the
// numbers that c has for it.
func (c *colour) encoder(nits float64, lum [3]float64) func(p ...[]float32) {
	if g := c.power(); g != 0 {
		if g == 1 {
			return func(...[]float32) {}
		}
		return each(func(v float64) float64 { return math.Pow(v, g) })
	}
	switch c.tf {
	case tf709:
		return each(func(v float64) float64 {
			if v < 0.018 {
				return v * 4.5
			}
			return 1.099*math.Pow(v, 0.45) - 0.099
		})
	case tfPQ:
		return each(func(v float64) float64 {
			v = math.Pow(v*nits/10000, pqM1)
			return math.Pow((pqC1+pqC2*v)/(1+pqC3*v), pqM2)
		})
	case tfHLG:
		return func(p ...[]float32) {
			g := hlgGamma(nits)
			hlgScale(p, lum, (1-g)/g)
			each(func(v float64) float64 {
				if v <= 1.0/12 {
					return math.Sqrt(3 * v)
				}
				return hlgA*math.Log(12*v-hlgB) + hlgC
			})(p...)
		}
	}
	return fastSRGB
}

func hlgScale(p [][]float32, lum [3]float64, g float64) {
	if math.Abs(g) < 0.1 {
		return
	}
	for i := range p[0] {
		y := float64(p[0][i])*lum[0] + float64(p[1][i])*lum[1] + float64(p[2][i])*lum[2]
		by := float32(math.Pow(max(y, 1e-9), g))
		p[0][i], p[1][i], p[2][i] = p[0][i]*by, p[1][i]*by, p[2][i]*by
	}
}

// power is the exponent of a curve that has no other parts, or 0.
func (c *colour) power() float64 {
	switch {
	case c.gamma != 0:
		return c.gamma
	case c.tf == tfLinear:
		return 1
	case c.tf == tfDCI:
		return 1 / 2.6
	}
	return 0
}

// paper is how bright white is, in nits, where pictures can be much brighter.
const paper = 203

// show takes three planes from the colours of c to sRGB.
func (c *colour) show(nits float32, p [][]float32) {
	usual := c.space == spaceGray || c.prim == primSRGB && c.white == whiteD65
	if c.icc || usual && c.gamma == 0 && c.tf == tfSRGB {
		return
	}
	if g := c.power(); g != 0 {
		if g != 1 {
			each(func(v float64) float64 { return math.Pow(v, 1/g) })(p...)
		}
	} else {
		switch c.tf {
		case tf709:
			each(func(v float64) float64 {
				if v < 0.081 {
					return v / 4.5
				}
				return math.Pow((v+0.099)/1.099, 1/0.45)
			})(p...)
		case tfPQ:
			each(func(v float64) float64 {
				v = math.Pow(v, 1/pqM2)
				return math.Pow(max(v-pqC1, 0)/(pqC2-pqC3*v), 1/pqM1) * 10000 / paper
			})(p...)
		case tfHLG:
			each(func(v float64) float64 {
				if v <= 0.5 {
					return v * v / 3
				}
				return (math.Exp((v-hlgC)/hlgA) + hlgB) / 12
			})(p...)
			lum := luminance
			if !usual {
				lum = c.toXYZ()[1]
			}
			hlgScale(p, lum, hlgGamma(1000)-1)
			for _, p := range p {
				for i := range p {
					p[i] *= 1000.0 / paper
				}
			}
		default:
			each(decodeSRGB)(p...)
		}
	}
	if c.gamma == 0 && (c.tf == tfPQ || c.tf == tfHLG) {
		c.dim(nits, p)
	}
	if !usual {
		m := srgb().toD50().inverse().mul(c.toD50())
		for i := range p[0] {
			v := m.of([3]float64{float64(p[0][i]), float64(p[1][i]), float64(p[2][i])})
			p[0][i], p[1][i], p[2][i] = float32(v[0]), float32(v[1]), float32(v[2])
		}
	}
	fastSRGB(p...)
}

// dim brings light that is brighter than white, which is 1, to what a usual
// screen has. It does so as SMPTE ST 2094-50 says for pictures that don't say
// it themselves: white gets darker, and what is above it takes the room.
func (c *colour) dim(nits float32, p [][]float32) {
	peak := float64(nits)
	if nits == 255 || c.tf == tfPQ && nits == 10000 { // these say nothing about the picture
		peak = 1000
	}
	if peak <= paper {
		return
	}
	peak /= paper
	white := 1 - 0.5*min(math.Log(peak)/math.Log(1000.0/paper), 1)
	const bend = 0.65
	mx, my := (1-bend)+bend/white, (1-bend)*white+bend
	ax, ay, bx, by := 1-2*mx+peak, white-2*my+1, 2*mx-2, 2*my-2*white
	wide := colour{white: whiteD65, prim: prim2100}
	wide.points()
	same := c.white == whiteD65 && c.prim == prim2100 || c.space == spaceGray
	var m matrix
	if !same {
		m = wide.toD50().inverse().mul(c.toD50())
	}
	for i := range p[0] {
		v := [3]float64{float64(p[0][i]), float64(p[1][i]), float64(p[2][i])}
		if !same {
			v = m.of(v)
		}
		x, gain := max(v[0], v[1], v[2]), white
		switch {
		case x >= peak:
			gain = 1 / x
		case x > 1:
			t := 0.0
			if math.Abs(ax) < 1e-9 {
				t = (x - 1) / bx
			} else {
				t = (math.Sqrt(bx*bx+4*ax*(x-1)) - bx) / (2 * ax)
			}
			gain = (white + t*(by+t*ay)) / x
		}
		for c := range p {
			p[c][i] *= float32(gain)
		}
	}
}
