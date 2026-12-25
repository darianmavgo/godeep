package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// Properties that are not among the animatables can be animated too: custom
// ones, and the many of which a Style holds only what drawing needs. Their
// values are mixed as text, and the style is computed again with the result.

// restless are properties that keyframes can't set.
var restless = map[string]bool{
	"all": true, "direction": true, "unicode-bidi": true, "writing-mode": true, "text-orientation": true, "will-change": true,
	"container-type": true, "container-name": true, "contain": true,
}

// notBelowZero are such properties without negative values.
var notBelowZero = map[string]bool{
	"r": true, "rx": true, "ry": true, "shape-margin": true, "perspective": true, "column-width": true, "column-rule-width": true, "row-rule-width": true,
	"scroll-padding-top": true, "scroll-padding-right": true, "scroll-padding-bottom": true, "scroll-padding-left": true, "tab-size": true,
}

// restDecls are the declarations of a keyframe for properties that are not
// among the animatables.
func restDecls(decls, rest []Decl) []Decl {
	var out []Decl
	for _, d := range slices.Concat(decls, rest) {
		if !restless[d.Prop] && !slices.ContainsFunc(animatables, func(a animatable) bool { return covers(d.Prop, a.name) }) {
			out = append(out, d)
		}
	}
	return out
}

// RestValue is the value of prop, one of the Rest of keyframes, at the part k of
// the way from one keyframe to the next. adds has whether each of the two adds
// to what is there. It is "" where that stays as it is.
func (st Step) RestValue(prop string, from, to Frame, adds [2]bool, k float64) string {
	reg, custom := Property{}, strings.HasPrefix(prop, "--")
	if custom {
		reg = st.New.Vars.registered(prop)
	}
	text := func(f Frame, adds bool) (v string, own bool) {
		declared := ""
		for i := range f.Rest {
			if f.Rest[i].Prop == prop {
				declared, own = f.Rest[i].Value, true
			}
		}
		if own && reg.typed() {
			if v = st.typedValue(prop, reg, declared, f.Style); adds {
				v = st.addTyped(reg, st.now(prop), v)
			}
		} else if own {
			if v = f.computed(st, prop); v == "" {
				v = st.said(prop, declared)
			}
			if adds && (prop == "clip-path" || prop == "shape-outside") {
				v = st.addShapes(prop, st.now(prop), v)
			} else if adds {
				v = addValue(prop, st.now(prop), v, st.New.FontSize)
			}
		}
		return v, own
	}
	a, ownA := text(from, adds[0])
	b, ownB := text(to, adds[1])
	if smooth := custom && reg.Syntax != "" && reg.Syntax != "*" || !custom && !byWord(prop); smooth && k != 0 && k != 1 {
		if !ownA {
			a = st.now(prop)
		}
		if !ownB {
			b = st.now(prop)
		}
		if v, ok := st.mixRest(prop, a, b, k, custom && reg.Syntax == "<integer>"); ok {
			return v
		}
	}
	if prop == "display" || prop == "content-visibility" { // seen all the way, if it is at one end
		gone := func(v string, own bool) bool {
			if !own {
				v = st.now(prop)
			}
			return v == "none" || v == "hidden"
		}
		if ga, gb := gone(a, ownA), gone(b, ownB); ga != gb && k > 0 && k < 1 {
			if ga {
				k = 1
			} else {
				k = 0
			}
		}
	}
	v, own := a, ownA
	if k >= 0.5 {
		v, own = b, ownB
	}
	if !own {
		return ""
	}
	if v == "" {
		return " "
	}
	if strings.HasPrefix(prop, "align-") {
		return strings.Replace(v, "flow-", "flex-", 1) // as it is declared
	}
	return v
}

// byWord reports whether values of prop have numbers that don't move.
func byWord(prop string) bool {
	return strings.HasSuffix(prop, "-image") || strings.HasPrefix(prop, "counter-") || strings.HasPrefix(prop, "grid-") || strings.HasSuffix(prop, "-name") ||
		prop == "border-image-source" || prop == "content" || prop == "font-family" || prop == "quotes" || prop == "cursor" || prop == "font-feature-settings"
}

// now is what prop is without the animation.
func (st Step) now(prop string) string {
	if v, ok := st.Below[prop]; ok {
		return strings.TrimSpace(v)
	}
	if strings.HasPrefix(prop, "--") {
		return st.New.Vars.Get(prop)
	}
	return st.s.Computed(st.Node, strings.TrimPrefix(st.Pseudo, "::"), st.New, prop, nil)
}

// said is v, a value of prop in a keyframe, without variables and keywords that
// stand for other values.
func (st Step) said(prop, v string) string {
	if strings.Contains(v, "var(") {
		v, _ = substVars(v, 0, func(name string, depth int) string {
			if v, ok := st.Moved[name]; ok && name != prop {
				return v
			}
			return resolveVars(spaced(st.New.Vars.Get(name)), st.New.Vars, depth)
		})
	}
	custom := strings.HasPrefix(prop, "--")
	info := computedProps[prop]
	wide := parseWide(v)
	if wide == wideUnset {
		if wide = wideInitial; info.inherited || custom && st.New.Vars.registered(prop).inherits() {
			wide = wideInherit
		}
	}
	switch wide {
	case wideInitial:
		if custom {
			return st.New.Vars.registered(prop).Initial
		}
		if info.initial != "" {
			return st.New.initialOf(info)
		}
	case wideInherit:
		if custom && st.parent != nil {
			return st.parent.Vars.Get(prop)
		}
		at := st.Node
		if st.Pseudo == "" {
			at = at.Up()
		}
		if own := st.s.Styles[at]; at != nil && own != nil {
			return st.s.Computed(at, "", own, prop, nil)
		}
	}
	return v
}

// inherits reports whether a custom property registered like this inherits,
// which those that aren't registered do.
func (p Property) inherits() bool { return p.Inherits || p.Syntax == "" }

// With is New with the declarations that css has, which beat all but important
// ones.
func (st Step) With(css string) *Style {
	if css == "" {
		return st.New
	}
	had := &st.rec.with
	for i := range *had {
		if w := &(*had)[i]; w.pseudo == st.Pseudo && w.base == st.New && w.sheets == st.s.sheets && w.css == css {
			return w.style
		}
	}
	order := 0
	decls, rest := parseRule(css, &order)
	style := st.s.frameStyle(st, decls)
	style.animated = append(decls, rest...)
	*had = slices.DeleteFunc(*had, func(w withStyle) bool { return w.pseudo == st.Pseudo })
	*had = append(*had, withStyle{st.Pseudo, css, st.New, st.s.sheets, style})
	return style
}

// withStyle is what Step.With gave last.
type withStyle struct {
	pseudo, css string
	base        *Style
	sheets      uint32
	style       *Style
}

// animatedValue is the value that an animation gives prop.
func (st *Style) animatedValue(prop string) (v string, ok bool) {
	if st == nil {
		return "", false
	}
	for i := range st.animated {
		if st.animated[i].Prop == prop {
			v, ok = st.animated[i].Value, true
		}
	}
	return v, ok
}

// textPart is a number with its unit in a value, or what is between two.
type textPart struct {
	text   string // the unit of a number; "calc" if it is sum
	raw    string // text as it is written, of what is no number
	number bool
	v      float64
	sum    lengthSum
}

// asSum is p as a length, with em for the font's size.
func (p textPart) asSum(em float64) (lengthSum, bool) {
	switch {
	case p.text == "calc":
		return p.sum, true
	case p.text == "%":
		return lengthSum{percent: p.v, percents: true}, true
	case p.text == "":
		return lengthSum{}, p.v == 0
	case !isLengthUnit(p.text):
		return lengthSum{}, false
	}
	l, _ := parseLen(numberText(p.v) + p.text)
	px, ok := Resolve(l, em, em)
	return lengthSum{px: px}, ok
}

func textParts(s string) []textPart {
	var out []textPart
	from := 0
	between := func(to int) {
		if t := strings.Join(strings.Fields(s[from:to]), " "); t != "" {
			out = append(out, textPart{text: strings.ToLower(t), raw: t})
		}
	}
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			i = max(i+1, skipString(s, i))
			continue
		case c == '#' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80 || c == '-' && i+1 < len(s) && !(s[i+1] >= '0' && s[i+1] <= '9' || s[i+1] == '.'):
			begun := i
			for i++; i < len(s) && (nameByte(s[i]) || s[i] >= 0x80); i++ {
			}
			if strings.EqualFold(s[begun:i], "calc") && i < len(s) && s[i] == '(' {
				if end := min(len(s), closeParen(s, i)+1); end > i {
					if sum, ok := sumOf(Length{Unit: UnitCalc, Expr: s[begun:end]}); ok {
						between(begun)
						out = append(out, textPart{text: "calc", number: true, sum: sum})
						i, from = end, end
					}
				}
			}
			continue
		}
		n := numberLen(s[i:])
		if n == 0 {
			i++
			continue
		}
		between(i)
		v, _ := strconv.ParseFloat(s[i:i+n], 64)
		end := i + n
		for end < len(s) && (s[end] == '%' || s[end] >= 'a' && s[end] <= 'z' || s[end] >= 'A' && s[end] <= 'Z') {
			end++
		}
		out = append(out, textPart{text: strings.ToLower(s[i+n : end]), number: true, v: v})
		i, from = end, end
	}
	between(len(s))
	return out
}

func numberText(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// mixText mixes two values that differ only in their numbers, or two colors. em
// is the font size.
func mixText(a, b string, k, em float64, whole, noLess bool) (string, bool) {
	if a = strings.TrimSpace(a); a == strings.TrimSpace(b) {
		return a, true
	}
	if ca, cur, ok := ParseColor(a); ok && !cur {
		if cb, cur, ok := ParseColor(b); ok && !cur {
			if x, y := readColor(a), readColor(b); x != nil && y != nil {
				return mixShades(x.used(false, shade{}), y.used(false, shade{}), k).text(), true
			}
			return cssColor(mixColor(ca, cb, k)), true
		}
	}
	x, y := textParts(a), textParts(b)
	if len(x) != len(y) || len(x) == 0 {
		return "", false
	}
	var out []string
	for i, p := range x {
		q := y[i]
		if p.number != q.number || !p.number && p.text != q.text {
			return "", false
		}
		if !p.number {
			out = append(out, p.raw)
			continue
		}
		if p.text != q.text || p.text == "calc" {
			if a, ok := p.asSum(em); ok {
				if b, ok := q.asSum(em); ok {
					sum := a.mix(b, k)
					if noLess && !sum.percents {
						sum.px = max(0, sum.px)
					}
					out = append(out, sum.text())
					continue
				}
			}
		}
		v := mixed(p.v, q.v, k)
		switch {
		case p.text == q.text:
			if whole {
				v = math.Floor(v + 0.5)
			}
			if noLess {
				v = max(0, v)
			}
			out = append(out, numberText(v)+p.text)
		default:
			u, ok := parseAngle(numberText(p.v) + p.text)
			w, ok2 := parseAngle(numberText(q.v) + q.text)
			if !ok || !ok2 || p.text == "" || q.text == "" {
				return "", false
			}
			out = append(out, numberText(mixed(u, w, k)*180/math.Pi)+"deg")
		}
	}
	return tightText.Replace(strings.Join(out, " ")), true
}

var tightText = strings.NewReplacer("( ", "(", " )", ")", " ,", ",")

func isLengthUnit(u string) bool {
	if u == "%" {
		return true
	}
	if u == "" {
		return false
	}
	l, ok := parseLen("1" + u)
	return ok && l.sized() && l.Unit != UnitNumber
}

// addValue is addText for prop.
func addValue(prop, a, b string, em float64) string {
	switch {
	case prop == "aspect-ratio":
		x, ok := ratio(a)
		y, fine := ratio(b)
		if ok && fine {
			return cssNumber(x*y) + " / 1"
		}
		return b
	case prop == "stroke-dasharray" || prop == "d" || prop == "offset-path" || strings.HasPrefix(prop, "scroll-margin"): // which only ever replace
		return b
	}
	return addText(a, b, em)
}

// addText is what b adds to a, or b if they don't add up.
func addText(a, b string, em float64) string {
	if x, y := readColor(a), readColor(b); x != nil && y != nil {
		return addShades(x.used(false, shade{}), y.used(false, shade{})).text()
	}
	x, y := textParts(a), textParts(b)
	if len(x) != len(y) {
		return b
	}
	var out []string
	for i, p := range x {
		q := y[i]
		switch {
		case p.number != q.number || !p.number && p.text != q.text:
			return b
		case !p.number:
			out = append(out, p.raw)
		case p.text == "calc" || q.text == "calc":
			u, ok := p.asSum(em)
			v, fine := q.asSum(em)
			if !ok || !fine {
				return b
			}
			out = append(out, lengthSum{px: u.px + v.px, percent: u.percent + v.percent, percents: u.percents || v.percents}.text())
		case p.text == q.text || p.v == 0:
			out = append(out, numberText(p.v+q.v)+q.text)
		case q.v == 0:
			out = append(out, numberText(p.v)+p.text)
		case isLengthUnit(p.text) && isLengthUnit(q.text):
			out = append(out, "calc("+numberText(p.v)+p.text+" + "+numberText(q.v)+q.text+")")
		default:
			return b
		}
	}
	return tightText.Replace(strings.Join(out, " "))
}
