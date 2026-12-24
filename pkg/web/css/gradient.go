package css

import (
	"image/color"
	"math"
	"strings"
)

// GradientKind is how the colors of a gradient go: along a line, out from a
// point, or around one.
type GradientKind uint8

const (
	LinearGradient GradientKind = iota
	RadialGradient
	ConicGradient
)

// Gradient is a picture made of colors that go over into each other. What
// depends on the size of its box is left as written.
type Gradient struct {
	Kind   GradientKind
	Repeat bool
	// AngleDeg is where a linear gradient goes, 0 up and 90 to the right, or
	// where a conic one begins.
	AngleDeg float64
	Corner   [2]int8 // the corner a linear one goes to instead: -1 or 1 across and down
	// Of a radial one: a circle or an ellipse that reaches to Extent, or has
	// the radii RX and RY.
	Circle bool
	Extent string // closest-side, closest-corner, farthest-side, or farthest-corner
	RX, RY Length
	Center BGPlace // its X and Y are where the center is
	Stops  []GradientStop
	oklab  bool
	side   string // what AngleDeg was given as, as in "to right"
}

// GradientStop is a color of a gradient and where it is, in degrees for a
// conic gradient. Where it isn't said, Pos is auto. A stop with Hint has no
// color: it is where the two around it are mixed in equal parts.
type GradientStop struct {
	Color   color.NRGBA
	Current bool // the color of the element's text
	Hint    bool
	Pos     Length
}

// ColorAt is a color at a part of the way along a gradient.
type ColorAt struct {
	At    float64
	Color color.NRGBA
}

// gradientIn finds the first gradient function in s, with what is in it.
func gradientIn(s string) (name, args string) {
	low := strings.ToLower(s)
	at := strings.Index(low, "gradient(")
	if at < 0 {
		return "", ""
	}
	from := at
	for from > 0 && (low[from-1] == '-' || low[from-1] >= 'a' && low[from-1] <= 'z') {
		from--
	}
	start := at + len("gradient(")
	depth := 1
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return low[from:at], s[start:i]
			}
		}
	}
	return "", ""
}

// parseGradient reads the gradient in a value, or returns nil if there is none
// or it isn't valid.
func parseGradient(s string, dark bool) *Gradient {
	name, in := gradientIn(s)
	if name == "" {
		return nil
	}
	old := strings.HasPrefix(name, "-webkit-") || strings.HasPrefix(name, "-moz-") || strings.HasPrefix(name, "-o-")
	name = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(name, "-webkit-"), "-moz-"), "-o-")
	g := &Gradient{Extent: "farthest-corner", AngleDeg: 180}
	half := Length{Unit: UnitPercent, Value: 50}
	g.Center.X, g.Center.Y = half, half
	name, g.Repeat = strings.CutPrefix(name, "repeating-")
	switch name {
	case "linear-":
	case "radial-":
		g.Kind = RadialGradient
	case "conic-":
		g.Kind, g.AngleDeg = ConicGradient, 0
	default:
		return nil
	}
	args := splitTopCommas(in)
	if len(args) > 0 && g.shape(strings.ToLower(args[0]), old) {
		args = args[1:]
	}
	colors := 0
	for _, arg := range args {
		st := GradientStop{Pos: Length{Unit: UnitAuto}}
		var at []Length
		found := false
		for _, tok := range tokenize(arg) {
			if g.Kind == ConicGradient {
				if !strings.HasSuffix(tok, "%") {
					if v, ok := parseAngle(tok); ok {
						at = append(at, Length{Unit: UnitNumber, Value: v * 180 / math.Pi})
						continue
					}
				} else if v, ok := parsePctFrac(tok); ok {
					at = append(at, Length{Unit: UnitNumber, Value: v * 360})
					continue
				}
			} else if l, ok := parseLen(tok); ok && l.sized() {
				at = append(at, l)
				continue
			}
			c, current, ok := ParseColorForScheme(tok, dark)
			if !ok || found {
				return nil
			}
			st.Color, st.Current, found = c, current, true
		}
		switch {
		case !found && len(at) != 1 || len(at) > 2:
			return nil
		case !found:
			if colors == 0 {
				return nil
			}
			g.Stops = append(g.Stops, GradientStop{Hint: true, Pos: at[0]})
			continue
		}
		colors++
		if len(at) > 0 {
			st.Pos = at[0]
		}
		g.Stops = append(g.Stops, st)
		if len(at) == 2 {
			colors++
			st.Pos = at[1]
			g.Stops = append(g.Stops, st)
		}
	}
	if colors == 0 || g.Stops[len(g.Stops)-1].Hint {
		return nil
	}
	return g
}

// shape reads what comes before the colors, if s is that. With old it is in
// the words from before the standard.
func (g *Gradient) shape(s string, old bool) bool {
	f := tokenize(s)
	for i := range f {
		if f[i] != "in" {
			continue
		}
		n := i + 1
		if n < len(f) {
			g.oklab = f[n] == "oklab" || f[n] == "oklch"
			n++
		}
		if n+1 < len(f) && f[n+1] == "hue" {
			n += 2
		}
		f = append(f[:i:i], f[min(n, len(f)):]...)
		if len(f) == 0 {
			return true
		}
		break
	}
	if len(f) == 0 {
		return false
	}
	if g.Kind == LinearGradient {
		if a, ok := parseAngle(f[0]); ok && len(f) == 1 {
			if g.AngleDeg = a * 180 / math.Pi; old {
				g.AngleDeg = 90 - g.AngleDeg
			}
			return true
		}
		to := f[0] == "to"
		if to {
			f = f[1:]
		} else if !old {
			return false
		}
		for _, w := range f {
			switch w {
			case "left":
				g.Corner[0] = -1
			case "right":
				g.Corner[0] = 1
			case "top":
				g.Corner[1] = -1
			case "bottom":
				g.Corner[1] = 1
			default:
				return false
			}
		}
		if !to {
			g.Corner[0], g.Corner[1] = -g.Corner[0], -g.Corner[1]
		} else if len(f) == 1 {
			g.side = "to " + f[0]
		}
		switch g.Corner {
		case [2]int8{0, -1}:
			g.AngleDeg = 0
		case [2]int8{1, 0}:
			g.AngleDeg = 90
		case [2]int8{0, 1}:
			g.AngleDeg = 180
		case [2]int8{-1, 0}:
			g.AngleDeg = 270
		default:
			return true
		}
		g.Corner = [2]int8{}
		return true
	}
	place := []string(nil)
	for i, w := range f {
		if w == "at" {
			f, place = f[:i], f[i+1:]
			break
		}
	}
	if len(place) > 0 {
		at := strings.Join(place, " ")
		g.Center.setX(at)
		g.Center.setY(at)
	}
	if g.Kind == ConicGradient {
		if len(f) == 2 && f[0] == "from" {
			a, ok := parseAngle(f[1])
			g.AngleDeg = a * 180 / math.Pi
			return ok
		}
		return len(f) == 0 && len(place) > 0
	}
	var radii []Length
	for _, w := range f {
		switch w {
		case "circle":
			g.Circle = true
		case "ellipse":
		case "closest-side", "closest-corner", "farthest-side", "farthest-corner":
			g.Extent = w
		case "contain":
			g.Extent = "closest-side"
		case "cover":
		default:
			l, ok := parseLen(w)
			if !ok || !l.sized() {
				return false
			}
			radii = append(radii, l)
		}
	}
	switch len(radii) {
	case 1:
		g.Circle, g.Extent, g.RX, g.RY = true, "", radii[0], radii[0]
	case 2:
		g.Extent, g.RX, g.RY = "", radii[0], radii[1]
	}
	return len(f) > 0 || len(place) > 0
}

// Direction is the angle of a linear gradient in a box of w by h.
func (g *Gradient) Direction(w, h float64) float64 {
	if g.Corner == [2]int8{} {
		return g.AngleDeg
	}
	// The line through the middle at a right angle to it goes to the two
	// other corners.
	return math.Atan2(float64(g.Corner[0])*h, -float64(g.Corner[1])*w) * 180 / math.Pi
}

// Radii are those of a radial gradient in a box of w by h, with its center at
// x and y.
func (g *Gradient) Radii(x, y, w, h, font float64) (rx, ry float64) {
	if g.Extent == "" {
		rx, _ = Resolve(g.RX, font, w)
		ry, _ = Resolve(g.RY, font, h)
		return max(rx, 0), max(ry, 0)
	}
	l, r, t, b := math.Abs(x), math.Abs(w-x), math.Abs(y), math.Abs(h-y)
	pick := math.Max
	if strings.HasPrefix(g.Extent, "closest") {
		pick = math.Min
	}
	rx, ry = pick(l, r), pick(t, b)
	corner := strings.HasSuffix(g.Extent, "corner")
	switch {
	case g.Circle && corner:
		rx = math.Hypot(rx, ry)
		ry = rx
	case g.Circle:
		rx = pick(rx, ry)
		ry = rx
	case corner:
		rx, ry = rx*math.Sqrt2, ry*math.Sqrt2
	}
	return rx, ry
}

// Colors are the stops of g where it is long in all, with the text's color for
// currentcolor.
func (g *Gradient) Colors(long, font float64, current color.NRGBA) []ColorAt {
	n := len(g.Stops)
	at := make([]float64, n)
	set := make([]bool, n)
	most := math.Inf(-1)
	for i, s := range g.Stops {
		switch {
		case s.Pos.Unit == UnitAuto:
			if i != 0 && i != n-1 {
				continue
			}
			if i > 0 {
				at[i] = 1
			}
		case g.Kind == ConicGradient:
			at[i] = s.Pos.Value / 360
		case s.Pos.Unit == UnitPercent:
			at[i] = s.Pos.Value / 100
		case long > 0:
			v, _ := Resolve(s.Pos, font, long)
			at[i] = v / long
		}
		set[i] = true
		most = max(most, at[i])
		at[i] = most
	}
	for i := 1; i < n; i++ {
		if set[i] {
			continue
		}
		j := i
		for !set[j] {
			j++
		}
		from, step := at[i-1], (at[j]-at[i-1])/float64(j-i+1)
		for k := i; k < j; k++ {
			at[k], set[k] = from+step*float64(k-i+1), true
		}
	}
	col := func(i int) color.NRGBA {
		if g.Stops[i].Current {
			return current
		}
		return g.Stops[i].Color
	}
	mix := mixColor
	if g.oklab {
		mix = mixOklab
	}
	var out []ColorAt
	for i := range n {
		if !g.Stops[i].Hint {
			c := col(i)
			if last := len(out) - 1; g.oklab && last >= 0 && at[i] > out[last].At && c != out[last].Color && !g.Stops[i-1].Hint {
				a := out[last]
				for k := 1; k < 16; k++ {
					f := float64(k) / 16
					out = append(out, ColorAt{a.At + (at[i]-a.At)*f, mix(a.Color, c, f)})
				}
			}
			out = append(out, ColorAt{at[i], c})
			continue
		}
		// CSS Images 4, 3.4.2: the way there goes by a power.
		a, b := at[i-1], at[i+1]
		if b <= a || i+1 >= n || g.Stops[i+1].Hint {
			continue
		}
		from, to := col(i-1), col(i+1)
		switch h := (at[i] - a) / (b - a); {
		case h <= 0:
			out = append(out, ColorAt{a, to})
		case h >= 1:
			out = append(out, ColorAt{b, from})
		default:
			for k := 1; k < 16; k++ {
				f := float64(k) / 16
				out = append(out, ColorAt{a + (b-a)*f, mix(from, to, math.Pow(f, math.Log(0.5)/math.Log(h)))})
			}
		}
	}
	return out
}

func mixOklab(a, b color.NRGBA, k float64) color.NRGBA {
	alpha := mixed(float64(a.A), float64(b.A), k)
	if alpha < 0.5 {
		return color.NRGBA{}
	}
	x, y := toOklab(a), toOklab(b)
	var m [3]float64
	for i := range m {
		m[i] = mixed(x[i]*float64(a.A), y[i]*float64(b.A), k) / alpha
	}
	c := fromOklab(m)
	c.A = uint8(alpha + 0.5)
	return c
}

func toOklab(c color.NRGBA) [3]float64 {
	line := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	r, g, b := line(c.R), line(c.G), line(c.B)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return [3]float64{0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s}
}

func fromOklab(c [3]float64) color.NRGBA {
	cube := func(v float64) float64 { return v * v * v }
	l := cube(c[0] + 0.3963377774*c[1] + 0.2158037573*c[2])
	m := cube(c[0] - 0.1055613458*c[1] - 0.0638541728*c[2])
	s := cube(c[0] - 0.0894841775*c[1] - 1.2914855480*c[2])
	back := func(f float64) uint8 {
		if f <= 0.0031308 {
			f *= 12.92
		} else {
			f = 1.055*math.Pow(f, 1/2.4) - 0.055
		}
		return uint8(min(1, max(0, f))*255 + 0.5)
	}
	return color.NRGBA{back(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		back(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		back(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s), 255}
}

// picturesText is the computed value of a background-image.
func picturesText(layers []BGLayer, st *Style) string {
	if len(layers) == 0 {
		return "none"
	}
	out := make([]string, len(layers))
	for i, l := range layers {
		switch {
		case l.Grad != nil:
			out[i] = l.Grad.text(st.Color)
		case l.URL != "":
			out[i] = `url("` + l.URL + `")`
		default:
			out[i] = "none"
		}
	}
	return strings.Join(out, ", ")
}

func (g *Gradient) text(current color.NRGBA) string {
	var head []string
	place := func() {
		if x, y := g.Center.X.text(), g.Center.Y.text(); x != "50%" || y != "50%" {
			head = append(head, "at", x, y)
		}
	}
	name := "linear-gradient("
	switch g.Kind {
	case LinearGradient:
		switch {
		case g.Corner != [2]int8{}:
			head = append(head, "to", [3]string{"left", "", "right"}[g.Corner[0]+1], [3]string{"top", "", "bottom"}[g.Corner[1]+1])
		case g.side != "" && g.AngleDeg != 180:
			head = append(head, g.side)
		case g.AngleDeg != 180:
			head = append(head, cssNumber(g.AngleDeg)+"deg")
		}
	case RadialGradient:
		name = "radial-gradient("
		if g.Extent == "" {
			head = append(head, g.RX.text())
			if !g.Circle {
				head = append(head, g.RY.text())
			}
		} else {
			if g.Circle {
				head = append(head, "circle")
			}
			if g.Extent != "farthest-corner" {
				head = append(head, g.Extent)
			}
		}
		place()
	case ConicGradient:
		name = "conic-gradient("
		if g.AngleDeg != 0 {
			head = append(head, "from", cssNumber(g.AngleDeg)+"deg")
		}
		place()
	}
	if g.oklab {
		head = append(head, "in oklab")
	}
	var parts []string
	if len(head) > 0 {
		parts = append(parts, strings.Join(head, " "))
	}
	for _, s := range g.Stops {
		var f []string
		if !s.Hint {
			c := s.Color
			if s.Current {
				c = current
			}
			f = append(f, cssColor(c))
		}
		if s.Pos.Unit != UnitAuto {
			if g.Kind == ConicGradient {
				f = append(f, cssNumber(s.Pos.Value)+"deg")
			} else {
				f = append(f, s.Pos.text())
			}
		}
		parts = append(parts, strings.Join(f, " "))
	}
	if g.Repeat {
		name = "repeating-" + name
	}
	return name + strings.Join(parts, ", ") + ")"
}

func (l Length) text() string {
	if l.Unit == UnitCalc {
		return l.Expr
	}
	return cssNumber(l.Value) + unitNames[l.Unit]
}
