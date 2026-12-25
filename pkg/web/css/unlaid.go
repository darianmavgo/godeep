package css

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Unlaid is the computed value of a property of n for computedStyleMap(): what
// Computed says, but for the properties where that is what the layout uses.
func (s *Styler) Unlaid(n *dom.Node, st *Style, prop string) string {
	switch prop {
	case "line-height":
		if st.LineHeight.Unit == UnitNumber {
			return cssNumber(st.LineHeight.Value)
		}
	case "transform":
		text := st.unmoved().Transform
		if text == "" || text == "none" {
			return "none"
		}
		return st.inPixels(text)
	}
	v := s.Computed(n, "", st, prop, nil)
	switch prop {
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width", // also of a border with no style
		"letter-spacing", "word-spacing", "column-width":
		if info, ok := computedProps[prop]; ok {
			w := s.wrote(n, "", st, prop, info)
			switch w {
			case "thin":
				w = "1px"
			case "medium":
				w = "3px"
			case "thick":
				w = "5px"
			}
			if w != "" && (v == "0px" || prop[0] != 'b') {
				v = w
			}
			if prop == "letter-spacing" && v == "0px" {
				v = "normal"
			} else if prop == "word-spacing" && v == "normal" {
				v = "0px"
			}
		}
	}
	if strings.ContainsAny(v, `"'#`) || strings.HasPrefix(prop, "--") {
		return v
	}
	v = st.inPixels(v)
	if strings.HasSuffix(v, ")") {
		if t := CalcTree(v); len(t) == 3 && t[0] == "unit" {
			if one, ok := t[1].(float64); ok {
				unit, _ := t[2].(string)
				v = cssNumber(one) + unit
			}
		}
	}
	return within(prop, v)
}

var dimension = regexp.MustCompile(`(^|[ (,+*/-])([+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)([a-z]+)`)

// inPixels is text with each length in pixels and each angle in degrees.
func (st *Style) inPixels(text string) string {
	return dimension.ReplaceAllStringFunc(text, func(s string) string {
		m := dimension.FindStringSubmatch(s)
		if m[3] == "px" || m[3] == "deg" {
			return s
		}
		if r, ok := parseAngle(m[2] + m[3]); ok {
			return m[1] + strconv.FormatFloat(r*180/math.Pi, 'f', -1, 64) + "deg"
		}
		l, ok := parseLen(m[2] + m[3])
		if !ok {
			return s
		}
		v, ok := st.px(l, -1)
		if !ok {
			return s
		}
		return m[1] + cssPx(v)
	})
}

// within is v, a value of prop, inside of what the property allows: calc() can
// have written something else.
func within(prop, v string) string {
	least, most := math.Inf(-1), math.Inf(1)
	switch prop {
	case "opacity", "fill-opacity", "stroke-opacity", "flood-opacity", "stop-opacity", "shape-image-threshold":
		least, most = 0, 1
	case "width", "height", "min-width", "min-height", "max-width", "max-height", "padding-top", "padding-right", "padding-bottom", "padding-left",
		"scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left", "flex-basis", "flex-grow", "flex-shrink", "column-gap", "row-gap", "column-width", "column-height",
		"r", "rx", "ry", "stroke-width", "stroke-miterlimit", "shape-margin", "perspective", "tab-size", "background-size", "grid-auto-columns", "grid-auto-rows", "font-size-adjust":
		least = 0
	default:
		return v
	}
	end := len(v)
	for end > 0 && (v[end-1] == '%' || 'a' <= v[end-1] && v[end-1] <= 'z') {
		end--
	}
	f, err := strconv.ParseFloat(v[:end], 64)
	if err == nil && most == 1 && v[end:] == "%" { // these are numbers in the end
		return cssNumber(min(max(f/100, least), most))
	}
	if err != nil || f >= least && f <= most {
		return v
	}
	return cssNumber(min(max(f, least), most)) + v[end:]
}
