package css

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The colors of CSS Color 4 and 5: lab(), lch(), oklab(), oklch(), hwb(),
// color(), color-mix() and those made from another color with "from".

// tint is a color in linear sRGB, which may lie outside of what sRGB can show,
// and how much it covers.
type tint struct {
	c [3]float64
	a float64
}

// space is a way to write colors as three numbers.
type space struct {
	names string // of the numbers, as "from" has them
	to    func([3]float64) [3]float64
	from  func([3]float64) [3]float64
	full  [3]float64 // what 100% is
	hue   int        // which of them is an angle, -1 if none is
	flat  *space     // the one that this one goes around in, if it does
}

type matrix [3][3]float64

func (m *matrix) mul(v [3]float64) (out [3]float64) {
	for i, r := range m {
		out[i] = r[0]*v[0] + r[1]*v[1] + r[2]*v[2]
	}
	return out
}

func (m *matrix) inverse() (out matrix) {
	at := func(r, c int) float64 { return m[(r+3)%3][(c+3)%3] }
	det := 0.0
	for r := range 3 {
		for c := range 3 {
			out[c][r] = at(r+1, c+1)*at(r+2, c+2) - at(r+1, c+2)*at(r+2, c+1)
		}
		det += at(0, r) * out[r][0]
	}
	for r := range out {
		for c := range out[r] {
			out[r][c] /= det
		}
	}
	return out
}

// To CIE XYZ, whose white is D65 except where the name says D50.
var (
	srgbXYZ     = matrix{{506752. / 1228815, 87881. / 245763, 12673. / 70218}, {87098. / 409605, 175762. / 245763, 12673. / 175545}, {7918. / 409605, 87881. / 737289, 1001167. / 1053270}}
	p3XYZ       = matrix{{608311. / 1250200, 189793. / 714400, 198249. / 1000160}, {35783. / 156275, 247089. / 357200, 198249. / 2500400}, {0, 32229. / 714400, 5220557. / 5000800}}
	a98XYZ      = matrix{{573536. / 994567, 263643. / 1420810, 187206. / 994567}, {591459. / 1989134, 6239551. / 9945670, 374412. / 4972835}, {53769. / 1989134, 351524. / 4972835, 4929758. / 4972835}}
	rec2020XYZ  = matrix{{63426534. / 99577255, 20160776. / 139408157, 47086771. / 278816314}, {26158966. / 99577255, 472592308. / 697040785, 8267143. / 139408157}, {0, 19567812. / 697040785, 295819943. / 278816314}}
	prophotoD50 = matrix{{0.79776664490064230, 0.13518129740053308, 0.03134773412839220}, {0.28807482881940130, 0.71183523424187300, 0.00008993693872564}, {0, 0, 0.82510460251046020}}
	d65D50      = matrix{{1.0479297925449969, 0.022946870601609652, -0.05019226628920524}, {0.02962780877005599, 0.9904344267538799, -0.017073799063418826}, {-0.009243040646204504, 0.015055191490298152, 0.7518742814281371}}
	oklabLMS    = matrix{{1, 0.3963377774, 0.2158037573}, {1, -0.1055613458, -0.0638541728}, {1, -0.0894841775, -1.2914855480}}
	lmsSRGB     = matrix{{4.0767416621, -3.3077115913, 0.2309699292}, {-1.2684380046, 2.6097574011, -0.3413193965}, {-0.0041960863, -0.7034186147, 1.7076147010}}

	xyzSRGB  = srgbXYZ.inverse()
	d50D65   = d65D50.inverse()
	lmsOklab = oklabLMS.inverse()
	srgbLMS  = lmsSRGB.inverse()
)

func each(v [3]float64, f func(float64) float64) [3]float64 {
	return [3]float64{f(v[0]), f(v[1]), f(v[2])}
}

// both does f to the size of x and keeps its sign.
func both(f func(float64) float64) func(float64) float64 {
	return func(x float64) float64 { return math.Copysign(f(math.Abs(x)), x) }
}

var (
	srgbBent = both(func(x float64) float64 {
		if x <= 0.0031308 {
			return 12.92 * x
		}
		return 1.055*math.Pow(x, 1/2.4) - 0.055
	})
	srgbLinear = both(func(x float64) float64 {
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	})
)

func power(p float64) func(float64) float64 {
	return both(func(x float64) float64 { return math.Pow(x, p) })
}

func same(x float64) float64 { return x }

// rgbSpace is one with red, green and blue, whose numbers are bent by a curve.
func rgbSpace(m *matrix, d50 bool, linear, bent func(float64) float64) *space {
	back := m.inverse()
	return &space{names: "r g b", full: [3]float64{1, 1, 1}, hue: -1,
		to: func(v [3]float64) [3]float64 {
			v = m.mul(each(v, linear))
			if d50 {
				v = d50D65.mul(v)
			}
			return xyzSRGB.mul(v)
		},
		from: func(v [3]float64) [3]float64 {
			v = srgbXYZ.mul(v)
			if d50 {
				v = d65D50.mul(v)
			}
			return each(back.mul(v), bent)
		}}
}

// round is s with its second and third number as an angle and how far out.
func round(s *space, names string, full [3]float64) *space {
	return &space{names: names, full: full, hue: 2, flat: s,
		to: func(v [3]float64) [3]float64 {
			sin, cos := math.Sincos(v[2] * math.Pi / 180)
			return s.to([3]float64{v[0], v[1] * cos, v[1] * sin})
		},
		from: func(v [3]float64) [3]float64 {
			v = s.from(v)
			return [3]float64{v[0], math.Hypot(v[1], v[2]), turn(math.Atan2(v[2], v[1]) * 180 / math.Pi)}
		}}
}

func turn(deg float64) float64 {
	if deg = math.Mod(deg, 360); deg < 0 {
		deg += 360
	}
	return deg
}

var labSpace = &space{names: "l a b", full: [3]float64{100, 125, 125}, hue: -1,
	to: func(v [3]float64) [3]float64 {
		const e, k = 216. / 24389, 24389. / 27
		y := (v[0] + 16) / 116
		x, z := v[1]/500+y, y-v[2]/200
		cube := func(f float64) float64 {
			if c := f * f * f; c > e {
				return c
			}
			return (116*f - 16) / k
		}
		return xyzSRGB.mul(d50D65.mul([3]float64{cube(x) * whiteX, cube(y), cube(z) * whiteZ}))
	},
	from: func(v [3]float64) [3]float64 {
		const e, k = 216. / 24389, 24389. / 27
		v = d65D50.mul(srgbXYZ.mul(v))
		root := func(c float64) float64 {
			if c > e {
				return math.Cbrt(c)
			}
			return (k*c + 16) / 116
		}
		x, y, z := root(v[0]/whiteX), root(v[1]), root(v[2]/whiteZ)
		return [3]float64{116*y - 16, 500 * (x - y), 200 * (y - z)}
	}}

const whiteX, whiteZ = 0.3457 / 0.3585, (1 - 0.3457 - 0.3585) / 0.3585 // D50

var oklabSpace = &space{names: "l a b", full: [3]float64{1, 0.4, 0.4}, hue: -1,
	to: func(v [3]float64) [3]float64 {
		return lmsSRGB.mul(each(oklabLMS.mul(v), func(x float64) float64 { return x * x * x }))
	},
	from: func(v [3]float64) [3]float64 { return lmsOklab.mul(each(srgbLMS.mul(v), math.Cbrt)) }}

// sector is the hue of a color in sRGB, and its least and greatest number.
func sector(v [3]float64) (hue, lo, hi float64) {
	lo, hi = min(v[0], v[1], v[2]), max(v[0], v[1], v[2])
	d := hi - lo
	switch {
	case d < 1e-9:
		return 0, lo, hi
	case hi == v[0]:
		hue = (v[1] - v[2]) / d
	case hi == v[1]:
		hue = (v[2]-v[0])/d + 2
	default:
		hue = (v[0]-v[1])/d + 4
	}
	return turn(hue * 60), lo, hi
}

func hslRGB(h, s, l float64) (out [3]float64) {
	for i, n := range [3]float64{0, 8, 4} {
		k := math.Mod(n+turn(h)/30, 12)
		out[i] = l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1))
	}
	return out
}

var hslSpace = &space{names: "h s l", full: [3]float64{360, 100, 100}, hue: 0,
	to: func(v [3]float64) [3]float64 {
		return each(hslRGB(v[0], v[1]/100, v[2]/100), srgbLinear)
	},
	from: func(v [3]float64) [3]float64 {
		h, lo, hi := sector(each(v, srgbBent))
		l, s := (lo+hi)/2, 0.0
		if hi-lo > 1e-9 && l != 0 && l != 1 {
			if s = (hi - l) / min(l, 1-l); s < 0 { // far out of sRGB
				h, s = turn(h+180), -s
			}
		}
		return [3]float64{h, s * 100, l * 100}
	}}

var hwbSpace = &space{names: "h w b", full: [3]float64{360, 100, 100}, hue: 0,
	to: func(v [3]float64) [3]float64 {
		w, b := v[1]/100, v[2]/100
		if w+b >= 1 {
			g := srgbLinear(w / (w + b))
			return [3]float64{g, g, g}
		}
		return each(hslRGB(v[0], 1, 0.5), func(x float64) float64 { return srgbLinear(x*(1-w-b) + w) })
	},
	from: func(v [3]float64) [3]float64 {
		h, lo, hi := sector(each(v, srgbBent))
		return [3]float64{h, lo * 100, (1 - hi) * 100}
	}}

// rgb() has numbers up to 255.
var rgb255 = &space{names: "r g b", full: [3]float64{255, 255, 255}, hue: -1,
	to:   func(v [3]float64) [3]float64 { return each(v, func(x float64) float64 { return srgbLinear(x / 255) }) },
	from: func(v [3]float64) [3]float64 { return each(v, func(x float64) float64 { return srgbBent(x) * 255 }) }}

func xyzSpace(d50 bool) *space {
	s := rgbSpace(&matrix{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}, d50, same, same)
	s.names = "x y z"
	return s
}

// colorFuncs are the functions of the spaces, and mixSpaces what color-mix()
// and color() know besides them.
var (
	lchSpace   = round(labSpace, "l c h", [3]float64{100, 150, 360})
	oklchSpace = round(oklabSpace, "l c h", [3]float64{1, 0.4, 360})

	colorFuncs = map[string]*space{"rgb": rgb255, "rgba": rgb255, "hsl": hslSpace, "hsla": hslSpace, "hwb": hwbSpace,
		"lab": labSpace, "lch": lchSpace, "oklab": oklabSpace, "oklch": oklchSpace}
	rgbSpaces = map[string]*space{
		"srgb": rgbSpace(&srgbXYZ, false, srgbLinear, srgbBent), "srgb-linear": rgbSpace(&srgbXYZ, false, same, same),
		"display-p3": rgbSpace(&p3XYZ, false, srgbLinear, srgbBent), "display-p3-linear": rgbSpace(&p3XYZ, false, same, same), "a98-rgb": rgbSpace(&a98XYZ, false, power(563./256), power(256./563)),
		"prophoto-rgb": rgbSpace(&prophotoD50, true, both(func(x float64) float64 {
			if x <= 16./512 {
				return x / 16
			}
			return math.Pow(x, 1.8)
		}), both(func(x float64) float64 {
			if x < 1./512 {
				return x * 16
			}
			return math.Pow(x, 1/1.8)
		})),
		"rec2020": rgbSpace(&rec2020XYZ, false, power(2.4), power(1/2.4)),
		"xyz-d65": xyzSpace(false), "xyz-d50": xyzSpace(true),
	}
)

func init() { rgbSpaces["xyz"] = rgbSpaces["xyz-d65"] }

func (t tint) color() color.NRGBA {
	const half = 1e-6 // what is half way goes up, though the way here has made it a little less
	v := rgb255.from(t.c)
	return color.NRGBA{R: clampByte(v[0] + half), G: clampByte(v[1] + half), B: clampByte(v[2] + half), A: clampByte(t.a*255 + half)}
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '%' || c == '-'
}

// replaceWords puts the numbers of known where their names are.
func replaceWords(w string, known map[string]float64) string {
	var b strings.Builder
	for i := 0; i < len(w); {
		j := i
		for j < len(w) && wordByte(w[j]) {
			j++
		}
		if v, ok := known[w[i:j]]; ok {
			b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
		} else {
			b.WriteString(w[i:j])
		}
		if j < len(w) {
			b.WriteByte(w[j])
			j++
		}
		i = j
	}
	return b.String()
}

// mixSpace is the space that f, what follows "in", names, which way around the
// hues go, and how many words say so. That is 0 if there is no such space.
func mixSpace(f []string) (sp *space, way string, n int) {
	if len(f) == 0 {
		return nil, "", 0
	}
	if sp = colorFuncs[f[0]]; sp == nil || f[0] == "rgb" || f[0] == "rgba" || f[0] == "hsla" {
		sp = rgbSpaces[f[0]]
	}
	if sp == nil {
		return nil, "", 0
	}
	if len(f) > 2 && f[2] == "hue" && sp.hue >= 0 && slices.Contains([]string{"shorter", "longer", "increasing", "decreasing"}, f[1]) {
		return sp, f[1], 3
	}
	return sp, "", 1
}
