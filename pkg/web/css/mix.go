package css

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
)

// animatable is a property that can take time to change.
type animatable struct {
	name string
	// moved reports whether it goes through values between those of a and b:
	// a length does not from or to auto.
	moved func(a, b *Style) bool
	// mix gives out what is between a and b, k of the way.
	mix func(out, a, b *Style, k float64)
	// plus gives out the value of by on top of that of under, for keyframes that
	// add to what is there. nil: those replace it like others.
	plus func(out, under, by *Style)
	// other reports whether the values differ, for transitions between those with
	// no way between them. nil: moved says so.
	other func(a, b *Style) bool
}

var animatables = func() []animatable {
	var out []animatable
	add := func(name string, moved func(a, b *Style) bool, mix func(out, a, b *Style, k float64)) {
		out = append(out, animatable{name: name, moved: moved, mix: mix})
	}
	other := func(f func(a, b *Style) bool) { out[len(out)-1].other = f }
	plus := func(f func(out, under, by *Style)) { out[len(out)-1].plus = f }
	length := func(name string, of func(*Style) *Length) {
		below := strings.HasPrefix(name, "margin-") || name == "top" || name == "right" || name == "bottom" || name == "left" || name == "text-indent"
		add(name, func(a, b *Style) bool {
			x, y := a.fixed(*of(a)), b.fixed(*of(b))
			return x != y && x.sized() && y.sized() && (x.Unit == UnitNumber) == (y.Unit == UnitNumber)
		}, func(out, a, b *Style, k float64) {
			l := mixLength(a.fixed(*of(a)), b.fixed(*of(b)), k)
			if l.Value < 0 && l.Unit != UnitCalc && of(a).Value >= 0 && of(b).Value >= 0 && !below {
				l.Value = 0
			}
			*of(out) = l
		})
		plus(func(out, under, by *Style) { *of(out) = addLength(*of(under), *of(by)) })
		other(func(a, b *Style) bool { return *of(a) != *of(b) })
	}
	number := func(name string, least float64, of func(*Style) *float64) {
		add(name, func(a, b *Style) bool { return *of(a) != *of(b) },
			func(out, a, b *Style, k float64) { *of(out) = max(least, mixed(*of(a), *of(b), k)) })
		plus(func(out, under, by *Style) { *of(out) = *of(under) + *of(by) })
	}
	line := func(name string, of func(*Style) *float64) { // has whole pixels, as layout gives it
		number(name, math.Inf(-1), of)
		p := &out[len(out)-1]
		mix := p.mix
		p.mix = func(out, a, b *Style, k float64) {
			mix(out, a, b, k)
			*of(out) = lineWidth(out.on, *of(out))
			if name != "outline-offset" {
				*of(out) = max(0, *of(out))
			}
		}
	}
	none := math.Inf(-1)
	add("opacity", func(a, b *Style) bool { return a.Opacity != b.Opacity },
		func(out, a, b *Style, k float64) { out.Opacity = min(1, max(0, mixed(a.Opacity, b.Opacity, k))) })
	plus(func(out, under, by *Style) { out.Opacity = under.Opacity + by.Opacity })
	add("transform", func(a, b *Style) bool { return a.onlyTransform() != b.onlyTransform() },
		func(out, a, b *Style, k float64) { out.setTransform(mixTransform(a.unmoved(), b.unmoved(), k)) })
	plus(func(out, under, by *Style) { out.setTransform(oneAfter(under.onlyTransform(), by.onlyTransform())) })
	for i, name := range moveNames {
		add(name, func(a, b *Style) bool { return a.ownMove(i) != b.ownMove(i) },
			func(out, a, b *Style, k float64) { out.setMove(i, out.mixMove(i, a.ownMove(i), b.ownMove(i), k)) })
		plus(func(out, under, by *Style) { out.setMove(i, out.addMove(i, under.ownMove(i), by.ownMove(i))) })
	}
	add("transform-origin", func(a, b *Style) bool { return a.TransformOrigin != b.TransformOrigin }, func(out, a, b *Style, k float64) {
		if v, ok := mixText(originText(a.TransformOrigin), originText(b.TransformOrigin), k, out.FontSize, false, false); ok {
			out.TransformOrigin = v
		} else if out.TransformOrigin = a.TransformOrigin; k >= 0.5 {
			out.TransformOrigin = b.TransformOrigin
		}
	})
	add("visibility", func(a, b *Style) bool {
		return a.Visibility != b.Visibility && (a.Visibility == "visible" || b.Visibility == "visible")
	}, func(out, a, b *Style, k float64) {
		switch { // seen all the way, if it is at one end
		case k <= 0:
			out.Visibility = a.Visibility
		case k >= 1:
			out.Visibility = b.Visibility
		case a.Visibility == "visible" || b.Visibility == "visible":
			out.Visibility = "visible"
		case k < 0.5:
			out.Visibility = a.Visibility
		default:
			out.Visibility = b.Visibility
		}
	})
	add("pointer-events", func(a, b *Style) bool { return a.PointerEvents != b.PointerEvents }, func(out, a, b *Style, k float64) {
		out.PointerEvents = a.PointerEvents
		if k >= 0.5 {
			out.PointerEvents = b.PointerEvents
		}
	})
	hue := func(name string, id propID, of func(*Style) color.NRGBA, to func(*Style, color.NRGBA)) {
		add(name, func(a, b *Style) bool { return a.shadeOf(id, of(a)) != b.shadeOf(id, of(b)) }, func(out, a, b *Style, k float64) {
			c := mixShades(a.shadeOf(id, of(a)), b.shadeOf(id, of(b)), k)
			out.changeShade(id, c)
			to(out, c.color())
		})
		plus(func(out, under, by *Style) {
			a, b := under.shadeOf(id, of(under)), by.shadeOf(id, of(by))
			b = addShades(a, b)
			out.changeShade(id, b)
			to(out, b.color())
		})
	}
	hue("color", propColor, func(s *Style) color.NRGBA { return s.Color }, func(s *Style, c color.NRGBA) { s.Color = c })
	hue("background-color", propBackgroundColor, func(s *Style) color.NRGBA { return s.Background }, func(s *Style, c color.NRGBA) { s.Background, s.HasBG = c, c.A > 0 })
	add("box-shadow", func(a, b *Style) bool { return shadowsMove(a.BoxShadows, b.BoxShadows) },
		func(out, a, b *Style, k float64) { out.BoxShadows = mixShadows(a.BoxShadows, b.BoxShadows, k) })
	plus(func(out, under, by *Style) { out.BoxShadows = slices.Concat(under.BoxShadows, by.BoxShadows) })
	add("text-shadow", func(a, b *Style) bool { return !slices.Equal(a.TextShadows, b.TextShadows) },
		func(out, a, b *Style, k float64) { out.TextShadows = mixShadows(a.TextShadows, b.TextShadows, k) })
	plus(func(out, under, by *Style) { out.TextShadows = slices.Concat(under.TextShadows, by.TextShadows) })
	add("filter", func(a, b *Style) bool { return filtersMove(a.Filters, b.Filters) },
		func(out, a, b *Style, k float64) { out.Filters = mixFilters(a.Filters, b.Filters, k) })
	add("backdrop-filter", func(a, b *Style) bool { return filtersMove(a.Backdrop, b.Backdrop) },
		func(out, a, b *Style, k float64) { out.Backdrop = mixFilters(a.Backdrop, b.Backdrop, k) })
	length("top", func(s *Style) *Length { return &s.Top })
	length("right", func(s *Style) *Length { return &s.Right })
	length("bottom", func(s *Style) *Length { return &s.Bottom })
	length("left", func(s *Style) *Length { return &s.Left })
	length("width", func(s *Style) *Length { return &s.Width })
	length("height", func(s *Style) *Length { return &s.Height })
	length("min-width", func(s *Style) *Length { return &s.MinWidth })
	length("min-height", func(s *Style) *Length { return &s.MinHeight })
	length("max-width", func(s *Style) *Length { return &s.MaxWidth })
	length("max-height", func(s *Style) *Length { return &s.MaxHeight })
	length("flex-basis", func(s *Style) *Length { return &s.FlexBasis })
	length("line-height", func(s *Style) *Length { return &s.LineHeight })
	for i, name := range [2]string{"background-position-x", "background-position-y"} {
		of := func(s *Style, k int) *Length {
			if len(s.BG) == 0 {
				return &Length{}
			}
			if l := &s.BG[k%len(s.BG)]; i == 0 {
				return &l.X
			} else {
				return &l.Y
			}
		}
		add(name, func(a, b *Style) bool {
			for k := range max(len(a.BG), len(b.BG)) {
				if *of(a, k) != *of(b, k) {
					return true
				}
			}
			return false
		}, func(out, a, b *Style, k float64) {
			out.BG = slices.Clone(out.BG)
			for l := range out.BG {
				x, y := a.fixed(*of(a, l)), b.fixed(*of(b, l))
				if none := (Length{Unit: UnitPercent}); x.Unit == UnitPercent && y == (Length{Unit: UnitPx}) { // left and top are both
					y = none
				} else if y.Unit == UnitPercent && x == (Length{Unit: UnitPx}) {
					x = none
				}
				*of(out, l) = mixLength(x, y, k)
			}
		})
	}
	for i, side := range sideNames {
		length("margin-"+side, func(s *Style) *Length { return &s.Margin[i] })
		length("padding-"+side, func(s *Style) *Length { return &s.Padding[i] })
		line("border-"+side+"-width", func(s *Style) *float64 { return &s.BorderWidth[i] })
		hue("border-"+side+"-color", borderColorProps[i], func(s *Style) color.NRGBA { return s.BorderColors[i] }, func(s *Style, c color.NRGBA) {
			if s.BorderColors[i] = c; i == 0 {
				s.BorderColor = c
			}
		})
	}
	for i, corner := range []string{"top-left", "top-right", "bottom-right", "bottom-left"} {
		add("border-"+corner+"-radius", func(a, b *Style) bool { return a.corners()[i] != b.corners()[i] }, func(out, a, b *Style, k float64) {
			c := out.corners()
			c[i] = mixLength(a.corners()[i], b.corners()[i], k)
			out.setCorners(c)
		})
	}
	addSVG(add, plus)
	for i, name := range cornerNames {
		add(name, func(a, b *Style) bool { return a.CornerShape[i] != b.CornerShape[i] }, func(out, a, b *Style, k float64) {
			switch k {
			case 0:
				out.CornerShape[i] = a.CornerShape[i]
			case 1:
				out.CornerShape[i] = b.CornerShape[i]
			default:
				out.CornerShape[i] = cornerFrom(mixed(cornerBulge(a.CornerShape[i]+1), cornerBulge(b.CornerShape[i]+1), k)) - 1
			}
		})
	}
	number("font-size", 0, func(s *Style) *float64 { return &s.FontSize })
	add("font-weight", func(a, b *Style) bool { return a.FontWeight != b.FontWeight }, func(out, a, b *Style, k float64) {
		out.FontWeight = int(math.Round(mixed(float64(a.FontWeight), float64(b.FontWeight), k)))
	})
	add("font-variation-settings", func(a, b *Style) bool { return a.FontAxes.Settings != b.FontAxes.Settings }, func(out, a, b *Style, k float64) {
		out.FontAxes.Settings = mixAxes(a.FontAxes.Settings, b.FontAxes.Settings, k)
	})
	number("font-stretch", -100, func(s *Style) *float64 { return &s.FontAxes.Wide })
	number("letter-spacing", none, func(s *Style) *float64 { return &s.LetterSpacing })
	length("text-indent", func(s *Style) *Length { return &s.TextIndent })
	number("word-spacing", none, func(s *Style) *float64 { return &s.WordSpacing })
	number("flex-grow", 0, func(s *Style) *float64 { return &s.FlexGrow })
	number("flex-shrink", 0, func(s *Style) *float64 { return &s.FlexShrink })
	gap := func(name string, of func(*Style) *Gap, said func(*Style) *bool) {
		add(name, func(a, b *Style) bool { return *of(a) != *of(b) && *said(a) && *said(b) }, func(out, a, b *Style, k float64) {
			x, y := *of(a), *of(b)
			*of(out), *said(out) = Gap{max(0, mixed(x.Px, y.Px, k)), mixed(x.Part, y.Part, k)}, *said(b)
		})
	}
	gap("row-gap", func(s *Style) *Gap { return &s.RowGap }, func(s *Style) *bool { return &s.HasRowGap })
	gap("column-gap", func(s *Style) *Gap { return &s.ColGap }, func(s *Style) *bool { return &s.HasColGap })
	line("outline-width", func(s *Style) *float64 { return &s.Outline.Width })
	line("outline-offset", func(s *Style) *float64 { return &s.Outline.Offset })
	outlineColor := func(s *Style) color.NRGBA {
		if s.Outline.Color.A == 0 && !s.Outline.Clear {
			return s.Color
		}
		return s.Outline.Color
	}
	hue("outline-color", propOutlineColor, outlineColor, func(s *Style, c color.NRGBA) { s.Outline.Color, s.Outline.Clear = c, c.A == 0 })
	tracks := func(name string, of func(*Style) *string) {
		add(name, func(a, b *Style) bool {
			if *of(a) == *of(b) {
				return false
			}
			_, ok := mixTracks(*of(a), *of(b), 0.5, a.FontSize)
			return ok
		}, func(out, a, b *Style, k float64) {
			if v, ok := mixTracks(*of(a), *of(b), k, out.FontSize); ok {
				*of(out) = v
			} else if *of(out) = *of(a); k >= 0.5 {
				*of(out) = *of(b)
			}
		})
		other(func(a, b *Style) bool { return *of(a) != *of(b) })
	}
	tracks("grid-template-columns", func(s *Style) *string { return &s.GridTemplateCols })
	tracks("grid-template-rows", func(s *Style) *string { return &s.GridTemplateRows })
	for _, name := range [...]string{"stroke-linecap", "stroke-linejoin", "stroke-miterlimit", "fill-rule"} {
		add(name, func(a, b *Style) bool { return false }, func(out, a, b *Style, k float64) {
			from := a
			if k >= 0.5 {
				from = b
			}
			out.setSVG(propByName[name], from.SVG.Get(name))
		})
	}
	return out
}()

// Mix gives st what the property prop is between from and to, k of the way.
// k can be less than 0 or more than 1.
func (st *Style) Mix(prop string, from, to *Style, k float64) {
	for i := range animatables {
		if p := &animatables[i]; p.name == prop {
			if p.moved(from, to) {
				p.mix(st, from, to, k)
			} else {
				if k < 0.5 { // they are the same, or have no way between them
					to = from
				}
				p.mix(st, to, to, 1)
			}
			return
		}
	}
}

// Plus gives st the value that by adds to that of under for the property prop. It
// reports false if values of prop don't add up.
func (st *Style) Plus(prop string, under, by *Style) bool {
	for i := range animatables {
		if p := &animatables[i]; p.name == prop && p.plus != nil {
			p.plus(st, under, by)
			return true
		}
	}
	return false
}

// oneAfter is the transforms a and b, one after the other.
func oneAfter(a, b string) string {
	if a == "" || a == "none" {
		return b
	}
	if b == "" || b == "none" {
		return a
	}
	return a + " " + b
}

// Same reports whether the property prop doesn't change from a to b, or does
// so at once, which discrete says is a change too.
func Same(prop string, a, b *Style, discrete bool) bool {
	for i := range animatables {
		if p := &animatables[i]; p.name == prop {
			return !p.moved(a, b) && !(discrete && p.other != nil && p.other(a, b))
		}
	}
	return true
}

// addShades is b on top of a.
func addShades(a, b shade) shade {
	if !a.old() || !b.old() {
		a, b = a.in(oklabSpace), b.in(oklabSpace)
	}
	for i := range a.v {
		b.v[i] = a.v[i]*a.a + b.v[i]*b.a
	}
	if b.a = min(1, a.a+b.a); b.a > 0 {
		b.v = each(b.v, func(v float64) float64 { return v / b.a })
	}
	return b
}

func mixed(a, b, k float64) float64 { return a + (b-a)*k }

// sized reports whether l is more than a word that layout gives a meaning.
func (l Length) sized() bool { return l.Unit != UnitAuto && !l.ByContent() }

var unitNames = map[Unit]string{UnitPx: "px", UnitPercent: "%", UnitEm: "em", UnitRem: "rem", UnitVw: "vw", UnitVh: "vh", UnitVmin: "vmin", UnitVmax: "vmax", UnitCh: "ch"}

// expr is l as a part of calc().
func (l Length) expr() string {
	if l.Unit == UnitCalc {
		return l.Expr
	}
	return strconv.FormatFloat(l.Value, 'f', -1, 64) + unitNames[l.Unit]
}

// addLength is a + b, or b if one of them is a word.
func addLength(a, b Length) Length {
	switch {
	case !a.sized() || !b.sized() || (a.Unit == UnitNumber) != (b.Unit == UnitNumber):
		return b
	case a.Unit != UnitCalc && a.Unit == b.Unit:
		return Length{Unit: a.Unit, Value: a.Value + b.Value}
	case a.Unit != UnitCalc && a.Value == 0:
		return b
	case b.Unit != UnitCalc && b.Value == 0:
		return a
	}
	return Length{Unit: UnitCalc, Expr: "calc(" + a.expr() + " + " + b.expr() + ")"}
}

func mixLength(a, b Length, k float64) Length {
	switch {
	case k == 1 || a == b:
		return b
	case k == 0:
		return a
	case !a.sized() || !b.sized() || (a.Unit == UnitNumber) != (b.Unit == UnitNumber):
		if k < 0.5 {
			return a
		}
		return b
	case a.Unit != UnitCalc && a.Unit == b.Unit:
		return Length{Unit: a.Unit, Value: mixed(a.Value, b.Value, k)}
	}
	if x, ok := sumOf(a); ok {
		if y, ok := sumOf(b); ok {
			return x.mix(y, k).length()
		}
	}
	part := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	return Length{Unit: UnitCalc, Expr: "calc(" + a.expr() + " * " + part(1-k) + " + " + b.expr() + " * " + part(k) + ")"}
}

func mixColor(a, b color.NRGBA, k float64) color.NRGBA {
	alpha := min(255, max(0, mixed(float64(a.A), float64(b.A), k)))
	if alpha < 0.5 {
		return color.NRGBA{}
	}
	one := func(x, y uint8) uint8 {
		v := mixed(float64(x)*float64(a.A), float64(y)*float64(b.A), k) / alpha
		return uint8(min(255, max(0, v)) + 0.5)
	}
	return color.NRGBA{one(a.R, b.R), one(a.G, b.G), one(a.B, b.B), uint8(alpha + 0.5)}
}

func mixShadow(a, b BoxShadow, k float64) BoxShadow {
	out := BoxShadow{OffsetX: mixed(a.OffsetX, b.OffsetX, k), OffsetY: mixed(a.OffsetY, b.OffsetY, k), Blur: max(0, mixed(a.Blur, b.Blur, k)),
		Spread: mixed(a.Spread, b.Spread, k), Inset: b.Inset, HasCol: b.HasCol, Color: b.Color}
	if a.HasCol == b.HasCol {
		out.Color = mixColor(a.Color, b.Color, k)
	}
	return out
}

// mixShadows goes from one list to another. What only one has comes from
// nothing, or goes there.
func mixShadows(a, b []BoxShadow, k float64) []BoxShadow {
	var out []BoxShadow
	for i := range max(len(a), len(b)) {
		var x, y BoxShadow
		switch {
		case i >= len(a):
			y = b[i]
			x = BoxShadow{Inset: y.Inset, HasCol: true}
			y.HasCol = true
		case i >= len(b):
			x = a[i]
			y = BoxShadow{Inset: x.Inset, HasCol: true}
			x.HasCol = true
		case a[i].Inset != b[i].Inset:
			if k < 0.5 {
				return a
			}
			return b
		default:
			x, y = a[i], b[i]
		}
		out = append(out, mixShadow(x, y, k))
	}
	return out
}

// shadowsMove reports whether there is a way from one list to the other.
func shadowsMove(a, b []BoxShadow) bool {
	for i := range min(len(a), len(b)) {
		if a[i].Inset != b[i].Inset {
			return false
		}
	}
	return !slices.Equal(a, b)
}

// filtersMove does so for filters.
func filtersMove(a, b []Filter) bool {
	for i := range min(len(a), len(b)) {
		if a[i].Op != b[i].Op || a[i].URL != b[i].URL {
			return false
		}
	}
	return !slices.Equal(a, b)
}

// mixTracks mixes lists of a grid's tracks that have the same tracks in other
// sizes.
func mixTracks(a, b string, k, em float64) (string, bool) {
	for _, repeats := range [2]string{a, b} {
		if strings.Contains(repeats, "repeat(") && !slices.Equal(repeatCounts(a), repeatCounts(b)) {
			return "", false
		}
	}
	return mixText(a, b, k, em, false, true)
}

// repeatCounts are how often the repeat() of tracks do so.
func repeatCounts(tracks string) (out []string) {
	for _, s := range strings.Split(tracks, "repeat(")[1:] {
		n, _, _ := strings.Cut(s, ",")
		out = append(out, strings.TrimSpace(n))
	}
	return out
}

func mixFilters(a, b []Filter, k float64) []Filter {
	var out []Filter
	for i := range max(len(a), len(b)) {
		nothing := func(f Filter) Filter {
			n := Filter{Op: f.Op}
			switch f.Op {
			case "brightness", "contrast", "opacity", "saturate":
				n.V = 1
			case "drop-shadow":
				n.Shadow.HasCol = f.Shadow.HasCol
			}
			return n
		}
		var x, y Filter
		switch {
		case i >= len(a):
			x, y = nothing(b[i]), b[i]
		case i >= len(b):
			x, y = a[i], nothing(a[i])
		case a[i].Op != b[i].Op || a[i].URL != b[i].URL:
			if k < 0.5 {
				return a
			}
			return b
		default:
			x, y = a[i], b[i]
		}
		f := Filter{Op: y.Op, URL: y.URL, V: mixed(x.V, y.V, k), Shadow: mixShadow(x.Shadow, y.Shadow, k)}
		if f.Op != "hue-rotate" {
			f.V = max(0, f.V)
		}
		out = append(out, f)
	}
	return out
}

// step is one function of a transform, with those that do the same in other
// words written in one way.
type step struct {
	name string
	args []string
}

func steps(s string) []step {
	var out []step
	for {
		var f step
		if f.name, f.args, s = nextFunc(s); f.name == "" {
			return out
		}
		arg := func(i int, otherwise string) string {
			if i < len(f.args) {
				return f.args[i]
			}
			return otherwise
		}
		switch f.name {
		case "translate", "translate3d":
			move := []string{arg(0, "0"), arg(1, "0")}
			if z := arg(2, "0"); z != "0" && z != "0px" {
				move = append(move, z)
			}
			f = step{"translate", move}
		case "translatex":
			f = step{"translate", []string{arg(0, "0"), "0"}}
		case "translatey":
			f = step{"translate", []string{"0", arg(0, "0")}}
		case "translatez":
			f = step{"translate", []string{"0", "0", arg(0, "0")}}
		case "scale", "scale3d":
			f = step{"scale", []string{arg(0, "1"), arg(1, arg(0, "1"))}}
		case "scalex":
			f = step{"scale", []string{arg(0, "1"), "1"}}
		case "scaley":
			f = step{"scale", []string{"1", arg(0, "1")}}
		case "scalez":
			f = step{"scale", []string{"1", "1"}}
		case "rotatez":
			f.name = "rotate"
		case "skew":
			f.args = []string{arg(0, "0"), arg(1, "0")}
		case "skewx":
			f = step{"skew", []string{arg(0, "0"), "0"}}
		case "skewy":
			f = step{"skew", []string{"0", arg(0, "0")}}
		}
		out = append(out, f)
	}
}

// idle is the function that does nothing, for what f goes from or to.
func (f step) idle() (step, bool) {
	switch f.name {
	case "translate", "skew":
		return step{f.name, []string{"0", "0", "0"}[:len(f.args)]}, true
	case "scale":
		return step{f.name, []string{"1", "1"}}, true
	case "rotate", "rotatex", "rotatey":
		return step{f.name, []string{"0deg"}}, true
	}
	return step{}, false
}

func (f step) mix(to step, k float64) (string, bool) {
	if f.name != to.name || len(f.args) != len(to.args) {
		return "", false
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var args []string
	for i := range f.args {
		switch f.name {
		case "translate":
			a, ok := parseLen(f.args[i])
			b, fine := parseLen(to.args[i])
			if !ok || !fine {
				return "", false
			}
			if l := mixLength(a, b, k); l.Unit == UnitCalc {
				args = append(args, l.Expr)
			} else {
				args = append(args, l.expr())
			}
		case "scale":
			a, err := strconv.ParseFloat(strings.TrimSpace(f.args[i]), 64)
			b, wrong := strconv.ParseFloat(strings.TrimSpace(to.args[i]), 64)
			if err != nil || wrong != nil {
				return "", false
			}
			args = append(args, num(mixed(a, b, k)))
		case "rotate", "rotatex", "rotatey", "skew":
			a, ok := parseAngle(f.args[i])
			b, fine := parseAngle(to.args[i])
			if !ok || !fine {
				return "", false
			}
			args = append(args, num(mixed(a, b, k))+"rad")
		default:
			return "", false
		}
	}
	if len(args) == 3 {
		return f.name + "3d(" + strings.Join(args, ", ") + ")", true
	}
	return f.name + "(" + strings.Join(args, ", ") + ")", true
}

// inDepth makes the moves of two lists of functions alike where one of them
// goes in depth.
func inDepth(a, b []step) {
	for i := range max(len(a), len(b)) {
		deep := func(l []step) bool { return i < len(l) && l[i].name == "translate" && len(l[i].args) == 3 }
		for _, l := range [2][]step{a, b} {
			if (deep(a) || deep(b)) && i < len(l) && l[i].name == "translate" && len(l[i].args) == 2 {
				l[i].args = append(l[i].args, "0")
			}
		}
	}
}

// mixTransform is the transform between those of a and b. It never is none,
// so that the box stays a layer all the way.
func mixTransform(a, b *Style, k float64) string {
	const still = "translate(0px, 0px)"
	from, to := steps(a.Transform), steps(b.Transform)
	inDepth(from, to)
	var out []string
	for i := range max(len(from), len(to)) {
		var x, y step
		ok := true
		switch {
		case i >= len(from):
			y = to[i]
			x, ok = y.idle()
		case i >= len(to):
			x = from[i]
			y, ok = x.idle()
		default:
			x, y = from[i], to[i]
		}
		s := ""
		if ok {
			s, ok = x.mix(y, k)
		}
		if !ok {
			return mixMatrix(a, b, k)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return still
	}
	return strings.Join(out, " ")
}

// mixMatrix is for transforms that have nothing in common (CSS Transforms 1,
// 13). What goes by the size of the box is taken to be 0, as it isn't known.
func mixMatrix(a, b *Style, k float64) string {
	take := func(st *Style) (move, scale [2]float64, angle float64, m [4]float64, ok bool) {
		t, _ := st.TransformMatrix(0, 0)
		x := [2]float64{t.A, t.B}
		y := [2]float64{t.C, t.D}
		if t.A*t.D-t.B*t.C == 0 {
			return
		}
		scale = [2]float64{math.Hypot(x[0], x[1]), math.Hypot(y[0], y[1])}
		if t.A*t.D-t.B*t.C < 0 { // mirrored, along the axis that says so
			if t.A < t.D {
				scale[0] = -scale[0]
			} else {
				scale[1] = -scale[1]
			}
		}
		x, y = [2]float64{x[0] / scale[0], x[1] / scale[0]}, [2]float64{y[0] / scale[1], y[1] / scale[1]}
		angle = math.Atan2(x[1], x[0])
		sin, cos := math.Sincos(-angle)
		m = [4]float64{x[0]*cos - x[1]*sin, x[0]*sin + x[1]*cos, y[0]*cos - y[1]*sin, y[0]*sin + y[1]*cos}
		return [2]float64{t.E, t.F}, scale, angle, m, true
	}
	if m, _ := a.Transform4(0, 0); true {
		if n, _ := b.Transform4(0, 0); m.deep() || n.deep() {
			if v, ok := mixMatrix4(m, n, k); ok {
				return v.String()
			}
		}
	}
	m0, s0, r0, t0, ok := take(a)
	m1, s1, r1, t1, fine := take(b)
	if !ok || !fine {
		if k < 0.5 && a.Transform != "" {
			return a.Transform
		}
		return b.Transform
	}
	if s0[0] < 0 && s1[1] < 0 || s0[1] < 0 && s1[0] < 0 {
		s0[0], s0[1] = -s0[0], -s0[1]
		if r0 += math.Pi; r0 > math.Pi {
			r0 -= 2 * math.Pi
		}
	}
	if r1-r0 > math.Pi {
		r1 -= 2 * math.Pi
	} else if r0-r1 > math.Pi {
		r0 -= 2 * math.Pi
	}
	var t [4]float64
	for i := range t {
		t[i] = mixed(t0[i], t1[i], k)
	}
	sin, cos := math.Sincos(mixed(r0, r1, k))
	sx, sy := mixed(s0[0], s1[0], k), mixed(s0[1], s1[1], k)
	out := Matrix{E: mixed(m0[0], m1[0], k), F: mixed(m0[1], m1[1], k)}
	out.A, out.B = (cos*t[0]-sin*t[1])*sx, (sin*t[0]+cos*t[1])*sx
	out.C, out.D = (cos*t[2]-sin*t[3])*sy, (sin*t[2]+cos*t[3])*sy
	return out.String()
}
