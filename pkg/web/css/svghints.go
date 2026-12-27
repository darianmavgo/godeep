package css

import (
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// svgHinted are the attributes of svg elements that are declarations of the
// property with their name, as Chromium has them.
var svgHinted = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`alignment-baseline baseline-shift buffered-rendering clip clip-path clip-rule color
		color-interpolation color-interpolation-filters color-rendering cursor direction display dominant-baseline fill
		fill-opacity fill-rule filter flood-color flood-opacity font-family font-size font-stretch font-style font-variant
		font-weight image-rendering letter-spacing lighting-color marker-end marker-mid marker-start mask mask-type opacity
		overflow paint-order pointer-events shape-rendering stop-color stop-opacity stroke stroke-dasharray stroke-dashoffset
		stroke-linecap stroke-linejoin stroke-miterlimit stroke-opacity stroke-width text-anchor text-decoration text-overflow
		text-rendering transform-origin unicode-bidi vector-effect visibility word-spacing writing-mode`) {
		svgHinted[name] = true
	}
}

// svgSized are the elements that each attribute with a length is a declaration of.
var svgSized = map[string]string{
	"x": " svg rect image foreignObject use ", "y": " svg rect image foreignObject use ",
	"width": " svg rect image foreignObject ", "height": " svg rect image foreignObject ",
	"cx": " circle ellipse ", "cy": " circle ellipse ", "r": " circle ", "rx": " rect ellipse ", "ry": " rect ellipse ",
}

// svgHint is the declaration that an attribute of an svg element stands for.
func svgHint(n *dom.Node, name string) (prop, val string, ok bool) {
	v := strings.TrimSpace(n.Get(name))
	if tags := svgSized[name]; tags != "" {
		inner := n.Tag == "svg" && n.Parent != nil && n.Parent.NS != ""
		if !strings.Contains(tags, " "+n.Tag+" ") || inner && (name == "width" || name == "height") || !svgNumeric(v) {
			return "", "", false
		}
		return name, v, true
	}
	switch name {
	case "d":
		if n.Tag != "path" || strings.Contains(v, `"`) {
			return "", "", false
		}
		if text, ok := pathText(`"` + v + `"`); ok {
			return name, strings.ReplaceAll(text, "z", "Z"), true
		}
		return name, "none", true
	case "transform", "gradientTransform", "patternTransform":
		v, ok = svgTransform(v)
		return "transform", v, ok
	}
	if !svgHinted[name] || v == "" {
		return "", "", false
	}
	if c, current, ok := ParseColor(v); ok && !current && strings.HasPrefix(v, "#") {
		return name, cssColor(c), true
	}
	switch {
	case strings.EqualFold(v, "currentcolor"):
		return name, "currentcolor", true
	case name == "font-family" && !strings.ContainsAny(v, "\"',") && strings.Contains(v, " "):
		return name, strconv.Quote(v), true
	case name == "stroke-dasharray":
		return name, strings.Join(strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' }), ", "), true
	}
	if ValueText != nil {
		if text, ok := ValueText(name, v); ok {
			return name, text, true
		}
	}
	switch name {
	case "font-size", "letter-spacing", "word-spacing", "stroke-width", "stroke-dashoffset", "baseline-shift": // no unit is needed
		return name, v, svgNumeric(v)
	}
	return "", "", false
}

// svgNumeric reports whether v is a length, which needs no unit.
func svgNumeric(v string) bool {
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return true
	}
	l, ok := parseLen(v)
	return ok && l.Unit != UnitAuto || v == "auto"
}

// svgTransform is the attribute transform as a declaration.
func svgTransform(v string) (string, bool) {
	var out []string
	for v = strings.Trim(v, " \t\n,"); v != ""; v = strings.TrimLeft(v, " \t\n,") {
		open, end := strings.IndexByte(v, '('), strings.IndexByte(v, ')')
		if open < 0 || end < open {
			return "", false
		}
		name := strings.TrimSpace(v[:open])
		var at []string
		for in := strings.Trim(v[open+1:end], " \t\n,"); in != ""; in = strings.TrimLeft(in, " \t\n,") {
			size := numberLen(in)
			f, err := strconv.ParseFloat(in[:size], 64)
			if size == 0 || err != nil {
				return "", false
			}
			at, in = append(at, cssNumber(f)), in[size:]
		}
		v = v[end+1:]
		switch n := len(at); {
		case name == "matrix" && n == 6, name == "scale" && n == 2, name == "translate" && n == 2:
		case name == "scale" && n == 1:
			at = append(at, at[0])
		case name == "translate" && n == 1:
			at = append(at, "0")
		case (name == "skewX" || name == "skewY") && n == 1, name == "rotate" && n == 1:
			at[0] += "deg"
		case name == "rotate" && n == 3:
			if at[0] += "deg"; at[1] == "0" && at[2] == "0" {
				at = at[:1]
			}
		default:
			return "", false
		}
		out = append(out, name+"("+strings.Join(at, ", ")+")")
	}
	if out == nil {
		return "none", true
	}
	return strings.Join(out, " "), true
}
