package css

import (
	"image/color"
	"maps"
	"slices"
	"strings"
)

// Registered custom properties move by their type: each value in a list by
// itself, if both lists have as many (Chromium's CSSCustomListInterpolationType).

// mixTyped is what p is between the computed values a and b. It reports false
// if they have no way between them.
func (st Step) mixTyped(p Property, a, b string, k float64) (string, bool) {
	part, x, y, ok := p.pair(a, b)
	if !ok {
		return "", false
	}
	out := make([]string, len(x))
	if part.Type == "transform-list" {
		v, ok := st.mixFuncs(strings.Join(x, " "), strings.Join(y, " "), k)
		return v, ok
	}
	for i := range x {
		if out[i], ok = st.mixOne(part, x[i], y[i], k); !ok {
			return "", false
		}
	}
	return part.text(out), true
}

// pair matches two values of p. ok is false if they aren't of one type, or
// lists of different lengths.
func (p Property) pair(a, b string) (part SyntaxPart, x, y []string, ok bool) {
	syn, _ := ParseSyntax(p.Syntax)
	part, x, ok = syn.Match(a)
	other, y, fine := syn.Match(b)
	if ok && fine && part.Type == "transform-list" && (strings.EqualFold(x[0], "none") || strings.EqualFold(y[0], "none")) {
		return part, x, y, false
	}
	return part, x, y, ok && fine && part == other && (len(x) == len(y) || part.Type == "transform-list")
}

func (st Step) mixOne(part SyntaxPart, a, b string, k float64) (string, bool) {
	switch part.Type {
	case "", "custom-ident", "string", "url", "image":
		return "", false
	case "color":
		x, y := readColor(a), readColor(b)
		if x == nil || y == nil {
			return "", false
		}
		dark, ink := st.New.UsedDarkScheme, st.New.inkShade()
		return mixShades(x.used(dark, ink), y.used(dark, ink), k).text(), true
	case "transform-function":
		return st.mixFuncs(a, b, k)
	}
	v, ok := mixText(a, b, k, st.New.FontSize, part.Type == "integer", false)
	return v, ok
}

// mixFuncs mixes functions of transforms.
func (st Step) mixFuncs(a, b string, k float64) (string, bool) {
	x, y := funcsOf(a), funcsOf(b)
	var out []string
	for i := range max(len(x), len(y)) {
		p, q := "", ""
		switch {
		case i >= len(x):
			p, q = idleFunc(y[i]), y[i]
		case i >= len(y):
			p, q = x[i], idleFunc(x[i])
		default:
			p, q = x[i], y[i]
		}
		v, ok := mixText(p, q, k, st.New.FontSize, false, false)
		if !ok || strings.HasPrefix(strings.ToLower(p), "matrix") {
			out = nil
			break
		}
		out = append(out, v)
	}
	if out != nil {
		return strings.Join(out, " "), true
	}
	from, to := *st.New, *st.New
	from.setTransform(a)
	to.setTransform(b)
	v := mixTransform(&from, &to, k)
	return v, v != ""
}

// funcsOf splits a list of functions, each as it is written.
func funcsOf(s string) (out []string) {
	for s = strings.TrimSpace(s); s != ""; {
		name, _, rest := nextFunc(s)
		if name == "" {
			return nil
		}
		out = append(out, strings.TrimSpace(s[:len(s)-len(rest)]))
		s = strings.TrimSpace(rest)
	}
	return out
}

// idleFunc is the function f with numbers that do nothing.
func idleFunc(f string) string {
	none := 0.0
	if low := strings.ToLower(f); strings.HasPrefix(low, "scale") || strings.HasPrefix(low, "matrix") {
		none = 1
	}
	var b strings.Builder
	for _, p := range textParts(f) {
		switch {
		case !p.number:
			b.WriteString(p.raw)
		case p.text == "calc":
			b.WriteString("0px")
		default:
			b.WriteString(numberText(none) + p.text)
		}
	}
	return tightText.Replace(b.String())
}

// deep reports whether m does more than one in the plane.
func (m Matrix4) deep() bool {
	for r := range 4 {
		for c := range 4 {
			if (r == 2 || c == 2) && r != c && m[4*r+c] != 0 {
				return true
			}
		}
	}
	return m[10] != 1 || m[12] != 0 || m[13] != 0 || m[15] != 1
}

// addTyped is what the computed value b of p is on top of a: b alone if they
// don't add up.
func (st Step) addTyped(p Property, a, b string) string {
	part, x, y, ok := p.pair(a, b)
	if !ok {
		return b
	}
	if part.Type == "transform-list" {
		return a + " " + b
	}
	out := make([]string, len(x))
	for i := range x {
		switch part.Type {
		case "", "custom-ident", "string", "url", "image":
			return b
		case "color":
			c, _, ok := ParseColor(st.New.sayColor(x[i]))
			d, _, fine := ParseColor(st.New.sayColor(y[i]))
			if !ok || !fine {
				return b
			}
			sum := func(p, q uint8) uint8 { return uint8(min(255, int(p)+int(q))) }
			out[i] = cssColor(color.NRGBA{R: sum(c.R, d.R), G: sum(c.G, d.G), B: sum(c.B, d.B), A: sum(c.A, d.A)})
		default:
			if out[i], ok = sumTyped(x[i], y[i], st.New.FontSize); !ok {
				return b
			}
			if low := strings.ToLower(y[i]); part.Type == "transform-function" && strings.HasPrefix(low, "scale") { // from 1 on
				less := idleFunc(y[i])
				for _, was := range [...]string{"(", ", "} {
					less = strings.ReplaceAll(less, was+"1", was+"-1")
				}
				out[i], _ = sumTyped(out[i], less, st.New.FontSize)
			}
		}
	}
	return part.text(out)
}

// sumTyped adds the numbers of two values that differ only in them.
func sumTyped(a, b string, em float64) (string, bool) {
	x, y := textParts(a), textParts(b)
	if len(x) != len(y) {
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
		if p.text == q.text && p.text != "calc" {
			out = append(out, numberText(p.v+q.v)+p.text)
			continue
		}
		s, ok := p.asSum(em)
		t, fine := q.asSum(em)
		if !ok || !fine {
			return "", false
		}
		out = append(out, lengthSum{s.px + t.px, s.percent + t.percent, s.percents || t.percents}.text())
	}
	return tightText.Replace(strings.Join(out, " ")), true
}

// typedValue is the computed value that declaring v for the registered
// property prop would give, on the element that moves.
// at is that element at the keyframe.
func (st Step) typedValue(prop string, p Property, v string, at *Style) string {
	if at == nil {
		at = st.New
	}
	v = strings.TrimSpace(st.said(prop, v))
	if !p.fits(v) {
		if p.Inherits && st.parent != nil {
			return st.parent.Vars.Get(prop)
		}
		return p.Initial
	}
	return p.compute(v, at, func(v string) string {
		v = st.New.on.toPx(v)
		if hasRemUnit(v) {
			v = remToPx(v, st.s.rootFont)
		}
		return v
	})
}

// customTransitions are those of custom properties.
func (st Step) customTransitions() (out []RestTransition) {
	now, was := st.New.Vars, st.Old.Vars
	m := st.New.Motion
	if now == was || now == nil && was == nil {
		return nil
	}
	names := map[string]bool{}
	if now != nil {
		for name, p := range now.props {
			names[name] = p.typed() || slices.Contains(m.discrete, true)
		}
	}
	if slices.Contains(m.discrete, true) {
		for _, v := range [...]*Vars{now, was} {
			for _, name := range v.Names() {
				names[name] = true
			}
		}
	}
	for _, prop := range slices.Sorted(maps.Keys(names)) {
		if !names[prop] {
			continue
		}
		to := now.Get(prop)
		if to == was.Get(prop) {
			continue
		}
		t, ok := m.Transition(prop)
		if !ok {
			continue
		}
		from := was.Get(prop)
		if st.Shown != nil {
			from = st.Shown.Vars.Get(prop)
		}
		if from == to {
			continue
		}
		if _, ok := st.mixRest(prop, from, to, 0.5, false); !ok && !t.Discrete {
			continue
		}
		out = append(out, RestTransition{t, from, to})
	}
	return out
}
