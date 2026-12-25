package css

import (
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Style queries (CSS Conditional 5): @container style(--x: 1) asks for the
// custom properties of the nearest element around, and any element will do.

// styleGroup reads what is in style().
func styleGroup(in string, depth int) *mediaCond {
	inner := &mediaReader{s: in, depth: depth, style: true, within: true}
	if c := inner.condition(true); c != nil && inner.s == "" {
		return c
	}
	return styleFeature(in)
}

// styleFeature reads --x, --x: value, or values and custom properties
// compared with <, > and =. It is nil for what Chromium doesn't know.
func styleFeature(in string) *mediaCond {
	in = trimCSS(in)
	name, after := syntaxWord(in)
	if rest := trimCSS(after); strings.HasPrefix(name, "--") && len(name) > 2 {
		if rest == "" {
			return &mediaCond{op: 's', name: name}
		}
		if rest[0] == ':' {
			v := trimCSS(rest[1:])
			if at := strings.LastIndexByte(v, '!'); at >= 0 && strings.EqualFold(trimCSS(v[at+1:]), "important") {
				v = trimCSS(v[:at])
			}
			if !wellFormed(v) {
				return nil
			}
			return &mediaCond{op: 's', name: name, high: mediaBound{":", v}}
		}
	}
	var vals, ops []string
	depth, from := 0, 0
	for i := 0; i < len(in); i++ {
		switch c := in[i]; c {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(in, i) - 1
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '!', ';':
			return nil
		case '<', '>', '=':
			if depth > 0 {
				continue
			}
			vals = append(vals, trimCSS(in[from:i]))
			op := string(c)
			if c != '=' && i+1 < len(in) && in[i+1] == '=' {
				op += "="
				i++
			}
			ops, from = append(ops, op), i+1
		}
	}
	vals = append(vals, trimCSS(in[min(from, len(in)):]))
	for _, v := range vals {
		if v == "" || !wellFormed(v) {
			return nil
		}
	}
	switch {
	case len(ops) == 1:
		return &mediaCond{op: 'r', name: vals[0], high: mediaBound{ops[0], vals[1]}}
	case len(ops) == 2 && ops[0][0] == ops[1][0] && ops[0] != "=":
		return &mediaCond{op: 'r', name: vals[1], low: mediaBound{ops[0], vals[0]}, high: mediaBound{ops[1], vals[2]}}
	}
	return nil
}

// styleText is c as scripts read it, without parentheses around it.
func (c *mediaCond) styleText() string {
	if c.op == 's' {
		if c.high.op == "" {
			return escapeName(c.name)
		}
		return escapeName(c.name) + ": " + c.high.val
	}
	side := func(v string) string {
		if name := propertyIn(v); name != "" {
			return escapeName(name)
		}
		return v
	}
	out := side(c.name) + " " + c.high.op + " " + side(c.high.val)
	if c.low.op != "" {
		out = side(c.low.val) + " " + c.low.op + " " + out
	}
	return out
}

// propertyIn is the custom property that v is the name of, or "".
func propertyIn(v string) string {
	if name, rest := syntaxWord(v); rest == "" && len(name) > 2 && strings.HasPrefix(name, "--") {
		return name
	}
	return ""
}

// styled is the element that is asked for its style.
type styled struct {
	n     *dom.Node
	st    *Style
	from  *Style // what it inherits from
	root  float64
	units *fontUnits
}

// about is n, with the style that its record has for what is in it.
func (rec *record) about(n *dom.Node) *styled {
	a := &styled{n: n, st: rec.now(), root: RootFontSize}
	if n == nil {
	} else if up := n.Above(); up != nil {
		if r, _ := up.StyleRec.(*record); r != nil {
			a.from = r.style
		}
	}
	if rec.s != nil {
		a.root, a.units = rec.s.rootFont, rec.s.units
	}
	return a
}

// has answers for a feature of style().
func (a *styled) has(c *mediaCond) truth {
	if a == nil || a.st == nil {
		return no
	}
	if c.op == 'r' {
		is, unit, ok := a.number(c.name)
		if !ok {
			return no
		}
		holds := func(x float64, xu, op string, y float64, yu string) bool {
			if xu != yu && !(x == 0 && xu == "" && yu == "px" || y == 0 && yu == "" && xu == "px") {
				return false
			}
			switch op {
			case "<":
				return x < y
			case "<=":
				return x <= y
			case ">":
				return x > y
			case ">=":
				return x >= y
			}
			return x == y
		}
		if c.low.op != "" {
			if v, u, ok := a.number(c.low.val); !ok || !holds(v, u, c.low.op, is, unit) {
				return no
			}
		}
		v, u, ok := a.number(c.high.val)
		return truthOf(ok && holds(is, unit, c.high.op, v, u))
	}
	is, p := a.st.Vars.Get(c.name), a.st.Vars.registered(c.name)
	same := func(v, w string) truth {
		return truthOf((v == "") == (w == "") && strings.TrimSpace(v) == strings.TrimSpace(w)) // " " is empty, "" no value
	}
	if c.high.op == "" {
		return truthOf(same(is, p.Initial) == no)
	}
	v := c.high.val
	if parseWide(v) == wideRevert {
		return no
	}
	if v == "" {
		v = " "
	}
	v, ok := a.value(c.name, p, v)
	if !ok {
		return no
	}
	return same(v, is)
}

// value is what name would be if the element declared v for it. ok is false if
// that isn't of its type.
func (a *styled) value(name string, p Property, v string) (_ string, ok bool) {
	if strings.Contains(v, "var(") {
		if v, ok = substVars(v, 0, func(of string, depth int) string {
			return resolveVars(spaced(a.st.Vars.Get(of)), a.st.Vars, depth)
		}); !ok {
			v = "\x00" // no value at all
		}
	}
	v = withEnv(v)
	wide := parseWide(v)
	if wide == notWide && (v == "\x00" || p.typed() && !p.fits(v)) {
		return "", !p.typed()
	}
	if wide == wideUnset {
		if wide = wideInitial; p.inherits() {
			wide = wideInherit
		}
	}
	switch wide {
	case wideInitial:
		return p.Initial, true
	case wideInherit:
		if a.from == nil {
			return p.Initial, true
		}
		return a.from.Vars.Get(name), true
	}
	if p.typed() {
		return p.compute(v, a.st, a.lengths), true
	}
	return v, true
}

func (a *styled) lengths(v string) string {
	isRoot := a.n != nil && a.n.Parent != nil && a.n.Parent.Type == dom.TypeDocument
	if a.n != nil {
		v = a.st.on.roomToPx(v, a.n.Above())
	}
	v = a.st.on.toPx(v)
	if hasFontUnit(v) {
		v = a.units.toPx(v, a.st, a.st, isRoot)
	}
	if isRoot {
		v = remToPx(v, a.st.FontSize)
	} else if hasRemUnit(v) {
		v = remToPx(v, a.root)
	}
	return v
}

var oneLength = Property{Syntax: "<length>"}

// comparable are the values that can be more or less than others.
var comparable = Property{Syntax: "<number> | <percentage> | <length> | <angle> | <time> | <resolution>"}

// number is v as a number and its unit. A name stands for its property.
func (a *styled) number(v string) (f float64, unit string, ok bool) {
	if name := propertyIn(v); name != "" {
		v = strings.TrimSpace(a.st.Vars.Get(name))
	} else {
		v, _ = a.value("", Property{}, v)
		v = strings.TrimSpace(v)
	}
	if v == "" || !comparable.fits(v) {
		return 0, "", false
	}
	v = comparable.compute(v, a.st, a.lengths)
	n := numberLen(v)
	if n == 0 {
		return 0, "", false
	}
	f, err := strconv.ParseFloat(v[:n], 64)
	return math.Round(f*1e6) / 1e6, strings.ToLower(v[n:]), err == nil
}
