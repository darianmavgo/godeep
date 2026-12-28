package css

import (
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/dom"
)

// Role is what a color is for, which decides how automatic dark mode changes it.
type Role uint8

const (
	RoleInk    Role = iota // text and the lines along it
	RoleBack               // backgrounds, shadows and the lines that a border isn't
	RoleBorder             // a border, which stays weaker than text
	RoleChosen             // behind what is selected, which stays to be seen
)

const (
	leastRead = 4.5 // the contrast that text needs
	leastSeen = 3.0 // the contrast that a thing needs
)

// darkBase is what automatic dark mode has behind a page.
var darkBase = color.NRGBA{18, 18, 18, 255}

// darkened reports whether automatic dark mode makes an element with this color-scheme
// dark, and whether its colors are to be changed for that.
func darkened(scheme string, prefersDark bool) (dark, changed bool) {
	hasLight, hasDark, only := false, false, false
	for _, w := range strings.Fields(scheme) {
		switch w {
		case "light":
			hasLight = true
		case "dark":
			hasDark = true
		case "only":
			only = true
		}
	}
	dark = hasDark && (prefersDark || !hasLight) || !only
	return dark, !only && (!hasDark || !prefersDark)
}

// Painted is st as automatic dark mode has it painted: a copy, or st itself where that
// changes nothing. What scripts and the developer tools see is st.
func (st *Style) Painted() *Style {
	if st == nil {
		return nil
	}
	out := *st
	other := false
	for _, part := range []**Style{&out.Before, &out.Behind, &out.After, &out.Marker, &out.Placeholder, &out.Selected, &out.Unbarred} {
		if p := (*part).Painted(); p != *part {
			*part, other = p, true
		}
	}
	if len(st.Lit) > 0 {
		out.Lit = make(map[string]*Style, len(st.Lit))
		for name, l := range st.Lit {
			out.Lit[name] = l.Painted()
			other = other || out.Lit[name] != l
		}
	}
	if !st.Darkened {
		if other {
			return &out
		}
		return st
	}
	back := st.Background
	out.Color = Darken(st.Color, RoleInk, back)
	out.Background = Darken(back, RoleBack, back)
	out.BorderColor = Darken(st.BorderColor, RoleBorder, back)
	for i, c := range st.BorderColors {
		out.BorderColors[i] = Darken(c, RoleBorder, back)
	}
	out.Outline.Color = Darken(st.Outline.Color, RoleBack, back)
	out.Caret = Darken(st.Caret, RoleInk, back)
	out.ColumnRule.Color = Darken(st.ColumnRule.Color, RoleBack, back)
	out.Decoration.Color = Darken(st.Decoration.Color, RoleInk, back)
	out.BoxShadows = darkShadows(st.BoxShadows)
	out.TextShadows = darkShadows(st.TextShadows)
	out.TextFill = Darken(st.TextFill, RoleInk, back)
	out.TextStroke.Color = Darken(st.TextStroke.Color, RoleInk, back)
	out.Emphasis.Color = Darken(st.Emphasis.Color, RoleInk, back)
	return &out
}

// PaintedStyles are styles as automatic dark mode has them painted. known has those that
// were made before from the same ones, and is brought up to date.
func PaintedStyles(styles map[*dom.Node]*Style, known map[*Style]*Style) map[*dom.Node]*Style {
	out := make(map[*dom.Node]*Style, len(styles))
	seen := make(map[*Style]bool, len(styles))
	for n, st := range styles {
		p, ok := known[st]
		if !ok {
			p = st.Painted()
			known[st] = p
		}
		out[n], seen[st] = p, true
	}
	for st := range known {
		if !seen[st] {
			delete(known, st)
		}
	}
	return out
}

func darkShadows(of []BoxShadow) []BoxShadow {
	if of == nil {
		return nil
	}
	out := append([]BoxShadow(nil), of...)
	for i := range out {
		out[i].Color = Darken(out[i].Color, RoleBack, color.NRGBA{})
	}
	return out
}

// Darken is what automatic dark mode makes of c, on an element whose own background is
// back: dark text and light backgrounds get the opposite lightness, and the rest stays.
func Darken(c color.NRGBA, as Role, back color.NRGBA) color.NRGBA {
	switch as {
	case RoleInk, RoleBorder:
		if brightness(c) < 150 {
			c = inverted(c)
		}
	default:
		if brightness(c) > 205 {
			c = inverted(c)
		}
	}
	if as != RoleBorder && as != RoleChosen {
		return c
	}
	if back = Darken(back, RoleBack, back); back == (color.NRGBA{}) {
		back = darkBase
	}
	if as == RoleChosen {
		return lifted(c, back)
	}
	for (c.R != 0 || c.G != 0 || c.B != 0) && contrast(c, back) >= leastRead {
		c = darker(c)
	}
	return c
}

func brightness(c color.NRGBA) int {
	return (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000
}

// darker is c with a third of full brightness less.
func darker(c color.NRGBA) color.NRGBA {
	if c.R == 255 && c.G == 255 && c.B == 255 {
		return color.NRGBA{171, 171, 171, 255}
	}
	v := float64(max(c.R, c.G, c.B)) / 255
	k := 0.0
	if v > 0 {
		k = max(0, (v-0.33)/v)
	}
	by := func(u uint8) uint8 { return uint8(math.Round(float64(u) * k)) }
	return color.NRGBA{by(c.R), by(c.G), by(c.B), c.A}
}

// contrast is that of two colors by WCAG, without regard to how solid they are.
func contrast(a, b color.NRGBA) float64 {
	light := func(c color.NRGBA) float64 {
		return 0.2126*fromSRGB(float64(c.R)/255) + 0.7152*fromSRGB(float64(c.G)/255) + 0.0722*fromSRGB(float64(c.B)/255) + 0.05
	}
	x, y := light(a), light(b)
	return max(x, y) / min(x, y)
}

func fromSRGB(v float64) float64 {
	if v < 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func toSRGB(v float64) float64 {
	if v < 0.0031308 {
		return min(max(12.92*v, 0), 1)
	}
	return min(max(1.055*math.Pow(v, 1/2.4)-0.055, 0), 1)
}

// The whites of the CIE for 5000 K, which Lab goes by here.
var white50 = [3]float64{0.964212, 1, 0.825188}

// srgbToXYZ50 and its inverse are for linear sRGB. They are those that come of Chromium's
// numbers, whose Bradford matrix has a wrong sign: blue comes out a little weaker.
var (
	srgbToXYZ50 = [9]float64{0.4348794, 0.3820189, 0.1473136, 0.2221231, 0.7159545, 0.0619224, 0.0070117, 0.0783933, 0.7397832}
	xyz50ToSRGB = [9]float64{3.1342311, -1.6188615, -0.4886177, -0.9787889, 1.9152107, 0.0345973, 0.0740138, -0.1876072, 1.3527123}
)

func times(m *[9]float64, v [3]float64) [3]float64 {
	return [3]float64{m[0]*v[0] + m[1]*v[1] + m[2]*v[2], m[3]*v[0] + m[4]*v[1] + m[5]*v[2], m[6]*v[0] + m[7]*v[1] + m[8]*v[2]}
}

func toLab(c color.NRGBA) [3]float64 {
	v := times(&srgbToXYZ50, [3]float64{fromSRGB(float64(c.R) / 255), fromSRGB(float64(c.G) / 255), fromSRGB(float64(c.B) / 255)})
	for i := range v {
		if v[i] /= white50[i]; v[i] > 216.0/24389 {
			v[i] = math.Cbrt(v[i])
		} else {
			v[i] = v[i]*841/108 + 4.0/29
		}
	}
	return [3]float64{min(max(116*v[1]-16, 0), 100), 500 * (v[0] - v[1]), 200 * (v[1] - v[2])}
}

// fromLab is the color with the opacity a, not yet rounded.
func fromLab(lab [3]float64) [3]float64 {
	y := (lab[0] + 16) / 116
	v := [3]float64{y + lab[1]*0.002, y, y - lab[2]*0.005}
	for i := range v {
		if v[i] > 6.0/29 {
			v[i] = v[i] * v[i] * v[i]
		} else {
			v[i] = 108.0 / 841 * (v[i] - 4.0/29)
		}
		v[i] *= white50[i]
	}
	v = times(&xyz50ToSRGB, v)
	for i := range v {
		v[i] = toSRGB(v[i])
	}
	return v
}

func solid(v [3]float64, a uint8) color.NRGBA {
	by := func(u float64) uint8 { return uint8(math.Round(u * 255)) }
	return color.NRGBA{by(v[0]), by(v[1]), by(v[2]), a}
}

// inverted is c as light as it was dark, though never quite black.
func inverted(c color.NRGBA) color.NRGBA {
	lab := toLab(c)
	lab[0] = min(110-lab[0], 100)
	out := solid(fromLab(lab), c.A)
	if out.R == out.G && out.G == out.B && out.R < 32 && out.R > 18 {
		out.R, out.G, out.B = 18, 18, 18
	}
	return out
}

// lifted is c, lighter if it can't be told from back.
func lifted(c, back color.NRGBA) color.NRGBA {
	if contrast(c, back) >= leastSeen {
		return c
	}
	best, lab := c, toLab(c)
	hue, _, _ := hsv(c)
	for low, high := int(lab[0]), 101; low < high; {
		mid := (low + high) / 2
		lab[0] = float64(mid)
		_, s, v := hsv(solid(fromLab(lab), c.A))
		if l := ofHSV(hue, s, v, c.A); contrast(l, back) > leastSeen {
			high, best = mid, l
		} else {
			low = high + 1 // Chromium looks no further
		}
	}
	return best
}

func hsv(c color.NRGBA) (h, s, v float64) {
	r, g, b := float64(c.R), float64(c.G), float64(c.B)
	top, d := max(r, g, b), max(r, g, b)-min(r, g, b)
	if d == 0 {
		return 0, 0, top / 255
	}
	switch top {
	case r:
		h = (g - b) / d
	case g:
		h = 2 + (b-r)/d
	default:
		h = 4 + (r-g)/d
	}
	if h *= 60; h < 0 {
		h += 360
	}
	return h, d / top, top / 255
}

func ofHSV(h, s, v float64, a uint8) color.NRGBA {
	at := func(n float64) float64 {
		k := math.Mod(n+h/60, 6)
		return v - v*s*max(0, min(k, 4-k, 1))
	}
	return solid([3]float64{at(5), at(3), at(1)}, a)
}
