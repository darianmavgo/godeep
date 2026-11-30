package engine

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

// Specified (declared) values. Each longhand's parsed value is one of:
//   kw        a keyword (lower-cased), including inherit/initial
//   dim       a number with a unit ("" for plain numbers, "%" for percentages)
//   colorV    a color
//   urlV      a url()
//   anything property specific (fontFamilies, []contentItem, counterList,
//   quotePairs, posPair, clipRect, decorations)

type kw string

type dim struct {
	V    float64
	Unit string
}

type colorV color.NRGBA

type urlV string

type fontFamilies []string

type contentItem struct {
	kind string // "string", "url", "counter", "counters", "attr", "open-quote", "close-quote", "no-open-quote", "no-close-quote"
	str  string // string text, url, counter name, attribute name
	sep  string // counters() separator
	sty  string // counter style
}

type counterItem struct {
	name string
	val  int
}

type counterList []counterItem

type quotePairs [][2]string

type posPair [2]any // background-position: each a dim or kw

type clipRect [4]any // dim or kw("auto")

type decorations []string

type pair [2]dim // border-spacing

// decl is one parsed longhand declaration.
type decl struct {
	prop      string
	val       any
	important bool
}

type propInfo struct {
	inherited bool
	initial   any
}

var props = map[string]propInfo{
	"display": {false, kw("inline")}, "position": {false, kw("static")}, "float": {false, kw("none")},
	"clear": {false, kw("none")}, "top": {false, kw("auto")}, "right": {false, kw("auto")},
	"bottom": {false, kw("auto")}, "left": {false, kw("auto")}, "z-index": {false, kw("auto")},
	"width": {false, kw("auto")}, "height": {false, kw("auto")},
	"min-width": {false, dim{0, "px"}}, "min-height": {false, dim{0, "px"}},
	"max-width": {false, kw("none")}, "max-height": {false, kw("none")},
	"margin-top": {false, dim{0, "px"}}, "margin-right": {false, dim{0, "px"}},
	"margin-bottom": {false, dim{0, "px"}}, "margin-left": {false, dim{0, "px"}},
	"padding-top": {false, dim{0, "px"}}, "padding-right": {false, dim{0, "px"}},
	"padding-bottom": {false, dim{0, "px"}}, "padding-left": {false, dim{0, "px"}},
	"border-top-width": {false, kw("medium")}, "border-right-width": {false, kw("medium")},
	"border-bottom-width": {false, kw("medium")}, "border-left-width": {false, kw("medium")},
	"border-top-style": {false, kw("none")}, "border-right-style": {false, kw("none")},
	"border-bottom-style": {false, kw("none")}, "border-left-style": {false, kw("none")},
	"border-top-color": {false, kw("currentcolor")}, "border-right-color": {false, kw("currentcolor")},
	"border-bottom-color": {false, kw("currentcolor")}, "border-left-color": {false, kw("currentcolor")},
	"outline-width": {false, kw("medium")}, "outline-style": {false, kw("none")}, "outline-color": {false, kw("currentcolor")},
	"outline-offset": {false, dim{0, "px"}},
	"color":            {true, colorV{0, 0, 0, 255}},
	"background-color": {false, colorV{}}, "background-image": {false, kw("none")},
	"background-repeat": {false, kw("repeat")}, "background-attachment": {false, kw("scroll")},
	"background-position": {false, posPair{dim{0, "%"}, dim{0, "%"}}},
	"font-family":         {true, fontFamilies{"serif"}}, "font-size": {true, kw("medium")},
	"font-style": {true, kw("normal")}, "font-variant": {true, kw("normal")}, "font-weight": {true, kw("normal")},
	"line-height": {true, kw("normal")}, "vertical-align": {false, kw("baseline")},
	"text-align": {true, kw("start")}, "text-indent": {true, dim{0, "px"}},
	"text-decoration": {false, kw("none")}, "text-transform": {true, kw("none")},
	"letter-spacing": {true, kw("normal")}, "word-spacing": {true, kw("normal")},
	"white-space": {true, kw("normal")}, "visibility": {true, kw("visible")},
	"overflow": {false, kw("visible")}, "clip": {false, kw("auto")},
	"list-style-type": {true, kw("disc")}, "list-style-position": {true, kw("outside")},
	"list-style-image": {true, kw("none")},
	"content":          {false, kw("normal")}, "counter-reset": {false, kw("none")},
	"counter-increment": {false, kw("none")}, "quotes": {true, kw("auto")},
	"direction": {true, kw("ltr")}, "unicode-bidi": {false, kw("normal")},
	"table-layout": {false, kw("auto")}, "border-collapse": {true, kw("separate")},
	"border-spacing": {true, pair{{0, "px"}, {0, "px"}}}, "caption-side": {true, kw("top")},
	"empty-cells": {true, kw("show")}, "opacity": {false, dim{1, ""}},
	"box-sizing": {false, kw("content-box")},
}

// keyword-only properties and their allowed values.
var kwProps = map[string][]string{
	"display": {"inline", "block", "list-item", "inline-block", "table", "inline-table", "table-row-group",
		"table-header-group", "table-footer-group", "table-row", "table-column-group", "table-column",
		"table-cell", "table-caption", "none", "flow-root", "run-in", "contents", "flex", "inline-flex", "grid", "inline-grid"},
	"position":              {"static", "relative", "absolute", "fixed", "sticky"},
	"float":                 {"left", "right", "none"},
	"clear":                 {"none", "left", "right", "both"},
	"font-style":            {"normal", "italic", "oblique"},
	"font-variant":          {"normal", "small-caps"},
	"text-transform":        {"capitalize", "uppercase", "lowercase", "none"},
	"white-space":           {"normal", "pre", "nowrap", "pre-wrap", "pre-line"},
	"visibility":            {"visible", "hidden", "collapse"},
	"overflow":              {"visible", "hidden", "scroll", "auto", "clip"},
	"list-style-position":   {"inside", "outside"},
	"direction":             {"ltr", "rtl"},
	"unicode-bidi":          {"normal", "embed", "bidi-override", "isolate", "isolate-override", "plaintext"},
	"table-layout":          {"auto", "fixed"},
	"border-collapse":       {"collapse", "separate"},
	"caption-side":          {"top", "bottom"},
	"empty-cells":           {"show", "hide"},
	"background-repeat":     {"repeat", "repeat-x", "repeat-y", "no-repeat"},
	"background-attachment": {"scroll", "fixed"},
	"box-sizing":            {"content-box", "border-box"},
	"text-align":            {"left", "right", "center", "justify", "start", "end", "-webkit-center", "-moz-center"},
}

var borderStyles = []string{"none", "hidden", "dotted", "dashed", "solid", "double", "groove", "ridge", "inset", "outset"}

var listStyleTypes = []string{"disc", "circle", "square", "decimal", "decimal-leading-zero", "lower-roman",
	"upper-roman", "lower-greek", "lower-latin", "upper-latin", "armenian", "georgian", "lower-alpha", "upper-alpha", "none"}

func oneOf(s string, list []string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// nonWS returns the component values without whitespace tokens.
func nonWS(vals []cv) []cv {
	out := make([]cv, 0, len(vals))
	for _, v := range vals {
		if v.Kind == tWhitespace && !v.Block {
			continue
		}
		out = append(out, v)
	}
	return out
}

func kwOf(v cv) (string, bool) {
	if v.Kind == tIdent && !v.Block {
		return strings.ToLower(v.Value), true
	}
	return "", false
}

var absUnits = map[string]bool{"px": true, "em": true, "ex": true, "in": true, "cm": true, "mm": true, "pt": true,
	"pc": true, "q": true, "rem": true, "ch": true, "vw": true, "vh": true, "vmin": true, "vmax": true}

// parseLen parses a length (or percentage when pct) from one value.
func parseLen(v cv, pct, neg bool) (dim, bool) {
	if v.Block {
		return dim{}, false
	}
	switch v.Kind {
	case tDimension:
		if !absUnits[v.Unit] || (!neg && v.Num < 0) {
			return dim{}, false
		}
		return dim{v.Num, v.Unit}, true
	case tPercentage:
		if !pct || (!neg && v.Num < 0) {
			return dim{}, false
		}
		return dim{v.Num, "%"}, true
	case tNumber:
		if v.Num == 0 {
			return dim{0, "px"}, true
		}
	case tFunction:
		if v.isFunc("calc") {
			return parseCalc(v.Children, pct)
		}
	}
	return dim{}, false
}

// parseCalc handles the simple calc() forms tests use: a single length or
// sums/differences of same-unit lengths.
func parseCalc(args []cv, pct bool) (dim, bool) {
	vals := nonWS(args)
	var out dim
	sign := 1.0
	expectTerm := true
	for _, v := range vals {
		if expectTerm {
			d, ok := parseLen(v, pct, true)
			if !ok {
				if v.Block && v.Kind == tLParen {
					d, ok = parseCalc(v.Children, pct)
				}
				if !ok {
					return dim{}, false
				}
			}
			if out.Unit == "" {
				out.Unit = d.Unit
			} else if d.Unit != out.Unit && d.V != 0 {
				return dim{}, false
			}
			out.V += sign * d.V
			expectTerm = false
			continue
		}
		switch {
		case v.isDelim("+"):
			sign = 1
		case v.isDelim("-"):
			sign = -1
		default:
			return dim{}, false
		}
		expectTerm = true
	}
	if expectTerm || out.Unit == "" {
		return dim{}, false
	}
	return out, true
}

// parseLenOrKw parses a length, percentage or one of the keywords.
func parseLenOrKw(vals []cv, pct, neg bool, kws ...string) (any, bool) {
	vals = nonWS(vals)
	if len(vals) != 1 {
		return nil, false
	}
	if k, ok := kwOf(vals[0]); ok {
		if oneOf(k, kws) {
			return kw(k), true
		}
		return nil, false
	}
	d, ok := parseLen(vals[0], pct, neg)
	if !ok {
		return nil, false
	}
	return d, true
}

// --- colors ---

func parseColor(v cv) (any, bool) {
	if v.Block {
		return nil, false
	}
	switch v.Kind {
	case tIdent:
		k := strings.ToLower(v.Value)
		if k == "currentcolor" {
			return kw("currentcolor"), true
		}
		if k == "transparent" {
			return colorV{}, true
		}
		if c, ok := namedColors[k]; ok {
			return colorV{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}, true
		}
		if c, ok := systemColors[k]; ok {
			return colorV{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}, true
		}
	case tHash:
		return parseHexColor(v.Value)
	case tFunction:
		return parseColorFunc(strings.ToLower(v.Value), v.Children)
	}
	return nil, false
}

func parseHexColor(h string) (any, bool) {
	for _, c := range h {
		if !isHex(c) {
			return nil, false
		}
	}
	x := func(s string) uint8 {
		n, _ := strconv.ParseUint(s, 16, 8)
		return uint8(n)
	}
	switch len(h) {
	case 3, 4:
		c := colorV{x(h[0:1]) * 17, x(h[1:2]) * 17, x(h[2:3]) * 17, 255}
		if len(h) == 4 {
			c.A = x(h[3:4]) * 17
		}
		return c, true
	case 6, 8:
		c := colorV{x(h[0:2]), x(h[2:4]), x(h[4:6]), 255}
		if len(h) == 8 {
			c.A = x(h[6:8])
		}
		return c, true
	}
	return nil, false
}

func clamp255(f float64) uint8 {
	f = math.Round(f)
	if f < 0 {
		return 0
	}
	if f > 255 {
		return 255
	}
	return uint8(f)
}

func parseColorFunc(name string, args []cv) (any, bool) {
	// Accept both comma and space separated syntaxes.
	var parts []cv
	slashAlpha := false
	for _, a := range args {
		if a.Kind == tWhitespace && !a.Block || a.Kind == tComma && !a.Block {
			continue
		}
		if a.isDelim("/") {
			slashAlpha = true
			continue
		}
		parts = append(parts, a)
	}
	_ = slashAlpha
	if len(parts) != 3 && len(parts) != 4 {
		return nil, false
	}
	alpha := 1.0
	if len(parts) == 4 {
		switch parts[3].Kind {
		case tNumber:
			alpha = parts[3].Num
		case tPercentage:
			alpha = parts[3].Num / 100
		default:
			return nil, false
		}
		alpha = math.Max(0, math.Min(1, alpha))
	}
	switch name {
	case "rgb", "rgba":
		var c [3]uint8
		k := parts[0].Kind
		if k != tNumber && k != tPercentage {
			return nil, false
		}
		for i := 0; i < 3; i++ {
			if parts[i].Kind != k {
				return nil, false
			}
			if k == tNumber {
				c[i] = clamp255(parts[i].Num)
			} else {
				c[i] = clamp255(parts[i].Num * 255 / 100)
			}
		}
		return colorV{c[0], c[1], c[2], clamp255(alpha * 255)}, true
	case "hsl", "hsla":
		var h float64
		switch parts[0].Kind {
		case tNumber:
			h = parts[0].Num
		case tDimension:
			if parts[0].Unit != "deg" {
				return nil, false
			}
			h = parts[0].Num
		default:
			return nil, false
		}
		if parts[1].Kind != tPercentage || parts[2].Kind != tPercentage {
			return nil, false
		}
		s := math.Max(0, math.Min(100, parts[1].Num)) / 100
		l := math.Max(0, math.Min(100, parts[2].Num)) / 100
		h = math.Mod(math.Mod(h, 360)+360, 360) / 360
		var m2 float64
		if l <= 0.5 {
			m2 = l * (s + 1)
		} else {
			m2 = l + s - l*s
		}
		m1 := l*2 - m2
		hue := func(h float64) float64 {
			if h < 0 {
				h++
			}
			if h > 1 {
				h--
			}
			switch {
			case h*6 < 1:
				return m1 + (m2-m1)*h*6
			case h*2 < 1:
				return m2
			case h*3 < 2:
				return m1 + (m2-m1)*(2.0/3-h)*6
			}
			return m1
		}
		return colorV{clamp255(hue(h+1.0/3) * 255), clamp255(hue(h) * 255), clamp255(hue(h-1.0/3) * 255), clamp255(alpha * 255)}, true
	}
	return nil, false
}

// --- declaration expansion ---

func single(vals []cv) (cv, bool) {
	vals = nonWS(vals)
	if len(vals) != 1 {
		return cv{}, false
	}
	return vals[0], true
}

// expandDecl validates a declaration and expands shorthands into longhand
// decls. It returns nil if the declaration is invalid.
func expandDecl(d declaration) []decl {
	name := d.Name
	vals := d.Value
	imp := d.Important
	if len(nonWS(vals)) == 0 {
		return nil
	}
	mk := func(pairs ...any) []decl {
		out := make([]decl, 0, len(pairs)/2)
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, decl{pairs[i].(string), pairs[i+1], imp})
		}
		return out
	}
	// CSS-wide keywords.
	if v, ok := single(vals); ok {
		if k, ok := kwOf(v); ok && (k == "inherit" || k == "initial" || k == "unset") {
			if _, ok := props[name]; ok {
				return mk(name, kw(k))
			}
			if lh, ok := shorthandLonghands[name]; ok {
				out := make([]decl, 0, len(lh))
				for _, l := range lh {
					out = append(out, decl{l, kw(k), imp})
				}
				return out
			}
			return nil
		}
	}
	if allowed, ok := kwProps[name]; ok {
		v, ok := single(vals)
		if !ok {
			return nil
		}
		k, ok := kwOf(v)
		if !ok || !oneOf(k, allowed) {
			return nil
		}
		return mk(name, kw(k))
	}
	switch name {
	case "top", "right", "bottom", "left":
		if v, ok := parseLenOrKw(vals, true, true, "auto"); ok {
			return mk(name, v)
		}
	case "width", "height":
		if v, ok := parseLenOrKw(vals, true, false, "auto"); ok {
			return mk(name, v)
		}
	case "min-width", "min-height":
		if v, ok := parseLenOrKw(vals, true, false, "auto"); ok {
			if v == kw("auto") {
				v = dim{0, "px"}
			}
			return mk(name, v)
		}
	case "max-width", "max-height":
		if v, ok := parseLenOrKw(vals, true, false, "none"); ok {
			return mk(name, v)
		}
	case "margin-top", "margin-right", "margin-bottom", "margin-left":
		if v, ok := parseLenOrKw(vals, true, true, "auto"); ok {
			return mk(name, v)
		}
	case "padding-top", "padding-right", "padding-bottom", "padding-left":
		if v, ok := parseLenOrKw(vals, true, false); ok {
			return mk(name, v)
		}
	case "margin", "padding":
		parts := nonWS(vals)
		if len(parts) < 1 || len(parts) > 4 {
			return nil
		}
		var ds []any
		for _, p := range parts {
			var v any
			var ok bool
			if name == "margin" {
				v, ok = parseLenOrKw([]cv{p}, true, true, "auto")
			} else {
				v, ok = parseLenOrKw([]cv{p}, true, false)
			}
			if !ok {
				return nil
			}
			ds = append(ds, v)
		}
		t, r, b, l := boxSides(ds)
		return mk(name+"-top", t, name+"-right", r, name+"-bottom", b, name+"-left", l)
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width", "outline-width":
		if v, ok := parseBorderWidth(vals); ok {
			return mk(name, v)
		}
	case "border-top-style", "border-right-style", "border-bottom-style", "border-left-style":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && oneOf(k, borderStyles) {
				return mk(name, kw(k))
			}
		}
	case "outline-style":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && (oneOf(k, borderStyles) && k != "hidden" || k == "auto") {
				if k == "auto" {
					k = "solid"
				}
				return mk(name, kw(k))
			}
		}
	case "outline-offset":
		if v, ok := parseLenOrKw(vals, false, true); ok {
			return mk(name, v)
		}
	case "border-top-color", "border-right-color", "border-bottom-color", "border-left-color", "color", "background-color":
		if v, ok := single(vals); ok {
			if c, ok := parseColor(v); ok {
				return mk(name, c)
			}
		}
	case "outline-color":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && k == "invert" {
				return mk(name, kw("currentcolor"))
			}
			if c, ok := parseColor(v); ok {
				return mk(name, c)
			}
		}
	case "border-width", "border-style", "border-color":
		parts := nonWS(vals)
		if len(parts) < 1 || len(parts) > 4 {
			return nil
		}
		var ds []any
		suffix := strings.TrimPrefix(name, "border-")
		for _, p := range parts {
			var v any
			var ok bool
			switch suffix {
			case "width":
				v, ok = parseBorderWidth([]cv{p})
			case "style":
				var k string
				k, ok = kwOf(p)
				ok = ok && oneOf(k, borderStyles)
				v = kw(k)
			case "color":
				v, ok = parseColor(p)
			}
			if !ok {
				return nil
			}
			ds = append(ds, v)
		}
		t, r, b, l := boxSides(ds)
		return mk("border-top-"+suffix, t, "border-right-"+suffix, r, "border-bottom-"+suffix, b, "border-left-"+suffix, l)
	case "border", "border-top", "border-right", "border-bottom", "border-left", "outline":
		w, s, c, ok := parseBorderShorthand(vals, name == "outline")
		if !ok {
			return nil
		}
		if name == "outline" {
			return mk("outline-width", w, "outline-style", s, "outline-color", c)
		}
		sides := []string{"top", "right", "bottom", "left"}
		if name != "border" {
			sides = []string{strings.TrimPrefix(name, "border-")}
		}
		var out []decl
		for _, sd := range sides {
			out = append(out, mk("border-"+sd+"-width", w, "border-"+sd+"-style", s, "border-"+sd+"-color", c)...)
		}
		return out
	case "z-index":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && k == "auto" {
				return mk(name, kw("auto"))
			}
			if v.Kind == tNumber && v.IsInt {
				return mk(name, dim{v.Num, ""})
			}
		}
	case "opacity":
		if v, ok := single(vals); ok && (v.Kind == tNumber || v.Kind == tPercentage) {
			n := v.Num
			if v.Kind == tPercentage {
				n /= 100
			}
			return mk(name, dim{math.Max(0, math.Min(1, n)), ""})
		}
	case "background-image", "list-style-image":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && k == "none" {
				return mk(name, kw("none"))
			}
			if u, ok := parseURL(v); ok {
				return mk(name, u)
			}
		}
	case "background-position":
		if p, ok := parseBgPosition(nonWS(vals)); ok {
			return mk(name, p)
		}
	case "background":
		return expandBackground(vals, imp)
	case "font-size":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok {
				if _, ok := fontSizeKw[k]; ok || k == "larger" || k == "smaller" {
					return mk(name, kw(k))
				}
				return nil
			}
			if d, ok := parseLen(v, true, false); ok {
				return mk(name, d)
			}
		}
	case "font-weight":
		if v, ok := parseFontWeight(vals); ok {
			return mk(name, v)
		}
	case "font-family":
		if f, ok := parseFontFamily(vals); ok {
			return mk(name, f)
		}
	case "font":
		return expandFont(vals, imp)
	case "line-height":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && k == "normal" {
				return mk(name, kw("normal"))
			}
			if v.Kind == tNumber && !v.Block && v.Num >= 0 {
				return mk(name, dim{v.Num, ""})
			}
			if d, ok := parseLen(v, true, false); ok {
				return mk(name, d)
			}
		}
	case "vertical-align":
		if v, ok := parseLenOrKw(vals, true, true, "baseline", "sub", "super", "top", "text-top", "middle", "bottom", "text-bottom"); ok {
			return mk(name, v)
		}
	case "text-indent":
		if v, ok := parseLenOrKw(vals, true, true); ok {
			return mk(name, v)
		}
	case "letter-spacing", "word-spacing":
		if v, ok := parseLenOrKw(vals, name == "word-spacing", true, "normal"); ok {
			return mk(name, v)
		}
	case "text-decoration", "text-decoration-line":
		parts := nonWS(vals)
		if len(parts) == 1 {
			if k, ok := kwOf(parts[0]); ok && k == "none" {
				return mk("text-decoration", kw("none"))
			}
		}
		var decs decorations
		for _, p := range parts {
			k, ok := kwOf(p)
			if !ok || !oneOf(k, []string{"underline", "overline", "line-through", "blink"}) || oneOf(k, decs) {
				return nil
			}
			decs = append(decs, k)
		}
		return mk("text-decoration", decs)
	case "list-style-type":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && oneOf(k, listStyleTypes) {
				return mk(name, kw(k))
			}
		}
	case "list-style":
		return expandListStyle(vals, imp)
	case "content":
		if c, ok := parseContent(vals); ok {
			return mk(name, c)
		}
	case "counter-reset", "counter-increment":
		if c, ok := parseCounters(vals, name == "counter-increment"); ok {
			return mk(name, c)
		}
	case "quotes":
		parts := nonWS(vals)
		if len(parts) == 1 {
			if k, ok := kwOf(parts[0]); ok && (k == "none" || k == "auto") {
				return mk(name, kw(k))
			}
		}
		if len(parts) == 0 || len(parts)%2 != 0 {
			return nil
		}
		var q quotePairs
		for i := 0; i < len(parts); i += 2 {
			if parts[i].Kind != tString || parts[i+1].Kind != tString {
				return nil
			}
			q = append(q, [2]string{parts[i].Value, parts[i+1].Value})
		}
		return mk(name, q)
	case "clip":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && k == "auto" {
				return mk(name, kw("auto"))
			}
			if v.isFunc("rect") {
				var r clipRect
				parts := nonWS(v.Children)
				var items []cv
				commas := 0
				for _, p := range parts {
					if p.Kind == tComma {
						commas++
						continue
					}
					items = append(items, p)
				}
				if len(items) != 4 || (commas != 0 && commas != 3) {
					return nil
				}
				for i, p := range items {
					if k, ok := kwOf(p); ok && k == "auto" {
						r[i] = kw("auto")
						continue
					}
					d, ok := parseLen(p, false, true)
					if !ok {
						return nil
					}
					r[i] = d
				}
				return mk(name, r)
			}
		}
	case "border-spacing":
		parts := nonWS(vals)
		if len(parts) < 1 || len(parts) > 2 {
			return nil
		}
		var p pair
		for i, x := range parts {
			d, ok := parseLen(x, false, false)
			if !ok {
				return nil
			}
			p[i] = d
		}
		if len(parts) == 1 {
			p[1] = p[0]
		}
		return mk(name, p)
	case "overflow-x", "overflow-y":
		if v, ok := single(vals); ok {
			if k, ok := kwOf(v); ok && oneOf(k, kwProps["overflow"]) {
				return mk("overflow", kw(k))
			}
		}
	}
	return nil
}

var shorthandLonghands = map[string][]string{
	"margin":         {"margin-top", "margin-right", "margin-bottom", "margin-left"},
	"padding":        {"padding-top", "padding-right", "padding-bottom", "padding-left"},
	"border-width":   {"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"},
	"border-style":   {"border-top-style", "border-right-style", "border-bottom-style", "border-left-style"},
	"border-color":   {"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"},
	"border-top":     {"border-top-width", "border-top-style", "border-top-color"},
	"border-right":   {"border-right-width", "border-right-style", "border-right-color"},
	"border-bottom":  {"border-bottom-width", "border-bottom-style", "border-bottom-color"},
	"border-left":    {"border-left-width", "border-left-style", "border-left-color"},
	"outline":        {"outline-width", "outline-style", "outline-color"},
	"background":     {"background-color", "background-image", "background-repeat", "background-attachment", "background-position"},
	"font":           {"font-style", "font-variant", "font-weight", "font-size", "line-height", "font-family"},
	"list-style":     {"list-style-type", "list-style-position", "list-style-image"},
	"overflow-x":     {"overflow"},
	"overflow-y":     {"overflow"},
	"border": {"border-top-width", "border-top-style", "border-top-color", "border-right-width", "border-right-style",
		"border-right-color", "border-bottom-width", "border-bottom-style", "border-bottom-color",
		"border-left-width", "border-left-style", "border-left-color"},
}

func boxSides(ds []any) (t, r, b, l any) {
	switch len(ds) {
	case 1:
		return ds[0], ds[0], ds[0], ds[0]
	case 2:
		return ds[0], ds[1], ds[0], ds[1]
	case 3:
		return ds[0], ds[1], ds[2], ds[1]
	}
	return ds[0], ds[1], ds[2], ds[3]
}

func parseBorderWidth(vals []cv) (any, bool) {
	return parseLenOrKw(vals, false, false, "thin", "medium", "thick")
}

func parseBorderShorthand(vals []cv, outline bool) (w, s, c any, ok bool) {
	w, s, c = kw("medium"), kw("none"), kw("currentcolor")
	var gotW, gotS, gotC bool
	for _, p := range nonWS(vals) {
		if v, ok := parseBorderWidth([]cv{p}); ok && !gotW {
			w, gotW = v, true
			continue
		}
		if k, ok := kwOf(p); ok && !gotS && (oneOf(k, borderStyles) && !(outline && k == "hidden") || outline && k == "auto") {
			if k == "auto" {
				k = "solid"
			}
			s, gotS = kw(k), true
			continue
		}
		if outline {
			if k, ok := kwOf(p); ok && k == "invert" && !gotC {
				c, gotC = kw("currentcolor"), true
				continue
			}
		}
		if v, ok := parseColor(p); ok && !gotC {
			c, gotC = v, true
			continue
		}
		return nil, nil, nil, false
	}
	return w, s, c, gotW || gotS || gotC
}

func parseURL(v cv) (urlV, bool) {
	if v.Block {
		return "", false
	}
	if v.Kind == tURL {
		return urlV(v.Value), true
	}
	if v.isFunc("url") {
		a := nonWS(v.Children)
		if len(a) == 1 && a[0].Kind == tString {
			return urlV(a[0].Value), true
		}
	}
	return "", false
}

func isPosKw(k string) bool { return oneOf(k, []string{"left", "right", "top", "bottom", "center"}) }

func parseBgPosition(parts []cv) (posPair, bool) {
	if len(parts) < 1 || len(parts) > 2 {
		return posPair{}, false
	}
	var items []any
	for _, p := range parts {
		if k, ok := kwOf(p); ok {
			if !isPosKw(k) {
				return posPair{}, false
			}
			items = append(items, kw(k))
			continue
		}
		d, ok := parseLen(p, true, true)
		if !ok {
			return posPair{}, false
		}
		items = append(items, d)
	}
	kwPct := map[kw]dim{"left": {0, "%"}, "top": {0, "%"}, "center": {50, "%"}, "right": {100, "%"}, "bottom": {100, "%"}}
	if len(items) == 1 {
		x := items[0]
		if k, ok := x.(kw); ok {
			if k == "top" || k == "bottom" {
				return posPair{kwPct["center"], kwPct[k]}, true
			}
			return posPair{kwPct[k], kwPct["center"]}, true
		}
		return posPair{x, kwPct["center"]}, true
	}
	a, b := items[0], items[1]
	ak, aIsKw := a.(kw)
	bk, bIsKw := b.(kw)
	if aIsKw && bIsKw {
		// Two keywords in either order.
		if ak == "top" || ak == "bottom" || bk == "left" || bk == "right" {
			ak, bk = bk, ak
		}
		if ak == "top" || ak == "bottom" || bk == "left" || bk == "right" {
			return posPair{}, false
		}
		return posPair{kwPct[ak], kwPct[bk]}, true
	}
	var x, y any
	if aIsKw {
		if ak == "top" || ak == "bottom" {
			return posPair{}, false
		}
		x = kwPct[ak]
	} else {
		x = a
	}
	if bIsKw {
		if bk == "left" || bk == "right" {
			return posPair{}, false
		}
		y = kwPct[bk]
	} else {
		y = b
	}
	return posPair{x, y}, true
}

func expandBackground(vals []cv, imp bool) []decl {
	var color any = colorV{}
	var image any = kw("none")
	var repeat any = kw("repeat")
	var attach any = kw("scroll")
	var pos any = posPair{dim{0, "%"}, dim{0, "%"}}
	var gotC, gotI, gotR, gotA, gotP bool
	parts := nonWS(vals)
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if k, ok := kwOf(p); ok {
			switch {
			case oneOf(k, kwProps["background-repeat"]) && !gotR:
				repeat, gotR = kw(k), true
				continue
			case oneOf(k, kwProps["background-attachment"]) && !gotA:
				attach, gotA = kw(k), true
				continue
			case k == "none" && !gotI:
				image, gotI = kw("none"), true
				continue
			}
		}
		if u, ok := parseURL(p); ok && !gotI {
			image, gotI = u, true
			continue
		}
		// Position: one or two consecutive position values.
		if isPosValue(p) && !gotP {
			j := i + 1
			if j < len(parts) && isPosValue(parts[j]) {
				if pp, ok := parseBgPosition(parts[i : j+1]); ok {
					pos, gotP = pp, true
					i = j
					continue
				}
			}
			if pp, ok := parseBgPosition(parts[i : i+1]); ok {
				pos, gotP = pp, true
				continue
			}
			return nil
		}
		if c, ok := parseColor(p); ok && !gotC {
			color, gotC = c, true
			continue
		}
		return nil
	}
	return []decl{
		{"background-color", color, imp}, {"background-image", image, imp}, {"background-repeat", repeat, imp},
		{"background-attachment", attach, imp}, {"background-position", pos, imp},
	}
}

func isPosValue(p cv) bool {
	if k, ok := kwOf(p); ok {
		return isPosKw(k)
	}
	_, ok := parseLen(p, true, true)
	return ok
}

var fontSizeKw = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48,
}

func parseFontWeight(vals []cv) (any, bool) {
	v, ok := single(vals)
	if !ok {
		return nil, false
	}
	if k, ok := kwOf(v); ok {
		if oneOf(k, []string{"normal", "bold", "bolder", "lighter"}) {
			return kw(k), true
		}
		return nil, false
	}
	if v.Kind == tNumber && v.Num >= 1 && v.Num <= 1000 {
		return dim{v.Num, ""}, true
	}
	return nil, false
}

func parseFontFamily(vals []cv) (fontFamilies, bool) {
	var out fontFamilies
	var cur []string
	isString := false
	flush := func() bool {
		if len(cur) == 0 {
			return false
		}
		out = append(out, strings.Join(cur, " "))
		cur = nil
		isString = false
		return true
	}
	for _, v := range vals {
		switch {
		case v.Kind == tWhitespace && !v.Block:
		case v.Kind == tComma && !v.Block:
			if !flush() {
				return nil, false
			}
		case v.Kind == tIdent && !v.Block:
			if isString {
				return nil, false
			}
			k := strings.ToLower(v.Value)
			if len(cur) == 0 && (k == "inherit" || k == "initial" || k == "default") {
				return nil, false
			}
			cur = append(cur, v.Value)
		case v.Kind == tString && !v.Block:
			if len(cur) != 0 {
				return nil, false
			}
			cur = append(cur, v.Value)
			isString = true
			out = append(out, "\x00"+v.Value) // quoted names never match generics
			cur = nil
			isString = true
		default:
			return nil, false
		}
		if v.Kind == tComma {
			isString = false
		}
	}
	if len(cur) > 0 {
		flush()
	} else if len(vals) > 0 {
		last := nonWS(vals)
		if len(last) > 0 && last[len(last)-1].Kind == tComma {
			return nil, false
		}
	}
	return out, len(out) > 0
}

func expandFont(vals []cv, imp bool) []decl {
	parts := nonWS(vals)
	if len(parts) == 1 {
		if k, ok := kwOf(parts[0]); ok && oneOf(k, []string{"caption", "icon", "menu", "message-box", "small-caption", "status-bar"}) {
			return []decl{
				{"font-style", kw("normal"), imp}, {"font-variant", kw("normal"), imp}, {"font-weight", kw("normal"), imp},
				{"font-size", dim{13, "px"}, imp}, {"line-height", kw("normal"), imp}, {"font-family", fontFamilies{"sans-serif"}, imp},
			}
		}
	}
	var style, variant, weight any = kw("normal"), kw("normal"), kw("normal")
	var size any
	var lh any = kw("normal")
	i := 0
	nNormal := 0
	var gotS, gotV, gotW bool
	for ; i < len(parts) && i < 4; i++ {
		p := parts[i]
		if k, ok := kwOf(p); ok {
			switch {
			case k == "normal":
				nNormal++
				continue
			case oneOf(k, []string{"italic", "oblique"}) && !gotS:
				style, gotS = kw(k), true
				continue
			case k == "small-caps" && !gotV:
				variant, gotV = kw(k), true
				continue
			case oneOf(k, []string{"bold", "bolder", "lighter"}) && !gotW:
				weight, gotW = kw(k), true
				continue
			}
		}
		if p.Kind == tNumber && !gotW && p.Num >= 1 && p.Num <= 1000 && p.IsInt {
			weight, gotW = dim{p.Num, ""}, true
			continue
		}
		break
	}
	if i >= len(parts) {
		return nil
	}
	// font-size
	p := parts[i]
	if k, ok := kwOf(p); ok {
		if _, ok := fontSizeKw[k]; ok || k == "larger" || k == "smaller" {
			size = kw(k)
		}
	} else if d, ok := parseLen(p, true, false); ok {
		size = d
	}
	if size == nil {
		return nil
	}
	i++
	// Find the remaining raw values after the size in the original list to
	// keep whitespace for family names.
	rest := afterN(vals, i)
	restNW := nonWS(rest)
	if len(restNW) > 0 && restNW[0].isDelim("/") {
		if len(restNW) < 2 {
			return nil
		}
		x := restNW[1]
		switch {
		case x.Kind == tIdent && strings.EqualFold(x.Value, "normal"):
			lh = kw("normal")
		case x.Kind == tNumber && x.Num >= 0:
			lh = dim{x.Num, ""}
		default:
			d, ok := parseLen(x, true, false)
			if !ok {
				return nil
			}
			lh = d
		}
		rest = afterN(vals, i+2)
	}
	fam, ok := parseFontFamily(rest)
	if !ok {
		return nil
	}
	return []decl{
		{"font-style", style, imp}, {"font-variant", variant, imp}, {"font-weight", weight, imp},
		{"font-size", size, imp}, {"line-height", lh, imp}, {"font-family", fam, imp},
	}
}

// afterN returns vals after skipping n non-whitespace values.
func afterN(vals []cv, n int) []cv {
	for i, v := range vals {
		if v.Kind == tWhitespace && !v.Block {
			continue
		}
		if n == 0 {
			return vals[i:]
		}
		n--
	}
	return nil
}

func expandListStyle(vals []cv, imp bool) []decl {
	var typ any = kw("disc")
	var pos any = kw("outside")
	var img any = kw("none")
	var gotT, gotP, gotI bool
	nones := 0
	for _, p := range nonWS(vals) {
		if k, ok := kwOf(p); ok {
			if k == "none" {
				nones++
				continue
			}
			if oneOf(k, listStyleTypes) && !gotT {
				typ, gotT = kw(k), true
				continue
			}
			if oneOf(k, kwProps["list-style-position"]) && !gotP {
				pos, gotP = kw(k), true
				continue
			}
			return nil
		}
		if u, ok := parseURL(p); ok && !gotI {
			img, gotI = u, true
			continue
		}
		return nil
	}
	switch {
	case nones == 1 && !gotT:
		typ = kw("none")
	case nones == 1 && !gotI:
		img = kw("none")
	case nones == 2 && !gotT && !gotI:
		typ, img = kw("none"), kw("none")
	case nones > 0:
		return nil
	}
	return []decl{{"list-style-type", typ, imp}, {"list-style-position", pos, imp}, {"list-style-image", img, imp}}
}

func parseContent(vals []cv) (any, bool) {
	parts := nonWS(vals)
	if len(parts) == 1 {
		if k, ok := kwOf(parts[0]); ok && (k == "normal" || k == "none") {
			return kw(k), true
		}
	}
	var out []contentItem
	for _, p := range parts {
		switch {
		case p.Kind == tString && !p.Block:
			out = append(out, contentItem{kind: "string", str: p.Value})
		case p.Kind == tURL && !p.Block:
			out = append(out, contentItem{kind: "url", str: p.Value})
		case p.Kind == tIdent && !p.Block:
			k := strings.ToLower(p.Value)
			if !oneOf(k, []string{"open-quote", "close-quote", "no-open-quote", "no-close-quote"}) {
				return nil, false
			}
			out = append(out, contentItem{kind: k})
		case p.isFunc("counter") || p.isFunc("counters"):
			args := nonWS(p.Children)
			var items []cv
			for _, a := range args {
				if a.Kind != tComma {
					items = append(items, a)
				}
			}
			it := contentItem{kind: strings.ToLower(p.Value), sty: "decimal"}
			if len(items) < 1 || items[0].Kind != tIdent {
				return nil, false
			}
			it.str = items[0].Value
			rest := items[1:]
			if it.kind == "counters" {
				if len(rest) < 1 || rest[0].Kind != tString {
					return nil, false
				}
				it.sep = rest[0].Value
				rest = rest[1:]
			}
			if len(rest) == 1 {
				k, ok := kwOf(rest[0])
				if !ok || !oneOf(k, listStyleTypes) {
					return nil, false
				}
				it.sty = k
			} else if len(rest) > 1 {
				return nil, false
			}
			out = append(out, it)
		case p.isFunc("attr"):
			args := nonWS(p.Children)
			if len(args) != 1 || args[0].Kind != tIdent {
				return nil, false
			}
			out = append(out, contentItem{kind: "attr", str: args[0].Value})
		case p.isFunc("url"):
			u, ok := parseURL(p)
			if !ok {
				return nil, false
			}
			out = append(out, contentItem{kind: "url", str: string(u)})
		default:
			return nil, false
		}
	}
	return out, len(out) > 0
}

func parseCounters(vals []cv, inc bool) (any, bool) {
	parts := nonWS(vals)
	if len(parts) == 1 {
		if k, ok := kwOf(parts[0]); ok && k == "none" {
			return kw("none"), true
		}
	}
	var out counterList
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if p.Kind != tIdent || p.Block {
			return nil, false
		}
		k := strings.ToLower(p.Value)
		if k == "none" || k == "inherit" || k == "initial" {
			return nil, false
		}
		it := counterItem{name: p.Value}
		if inc {
			it.val = 1
		}
		if i+1 < len(parts) && parts[i+1].Kind == tNumber && parts[i+1].IsInt {
			it.val = int(parts[i+1].Num)
			i++
		}
		out = append(out, it)
	}
	return out, len(out) > 0
}
