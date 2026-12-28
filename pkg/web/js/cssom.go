package js

// CSSOM support for the prelude's CSSStyleDeclaration (element.style) and
// CSS.supports: which properties exist, which values a property accepts and
// how Chromium serializes them. Feature detection (Modernizr, polyfills)
// probes exactly this: 'boxShadow' in el.style, el.style.opacity after
// cssText = 'opacity:.55', CSS.supports('display', 'grid').
//
// The property list is Chromium's own (cssom_props.txt). Values are checked
// strictly for the properties sites probe and that Gomium renders (display,
// position, colors, lengths, transforms, ...); any other known property takes
// any well-formed value, so a page's inline styles are never dropped because
// this file doesn't know a property's grammar.

import (
	_ "embed"
	"image/color"
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
)

//go:embed cssom_props.txt
var cssomPropsText string

var (
	// cssomCamel is the camelCase IDL names in Chromium's enumeration order.
	cssomCamel []string
	// cssomProps maps every dashed property name to its canonical property
	// (itself, or the property an alias such as -webkit-opacity stands for).
	cssomProps = map[string]string{}
)

func init() {
	for _, line := range strings.Split(cssomPropsText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		name, canon, _ := strings.Cut(line, " ")
		if canon == "" {
			canon = name
		}
		cssomProps[name] = canon
		cssomCamel = append(cssomCamel, cssomDashToCamel(name))
	}
}

// cssomDashToCamel is the CSSOM "dashed attribute to camel-cased attribute"
// mapping: -webkit-box-shadow -> webkitBoxShadow, background-color ->
// backgroundColor.
func cssomDashToCamel(d string) string {
	d = strings.TrimPrefix(d, "-")
	var b strings.Builder
	up := false
	for i := 0; i < len(d); i++ {
		c := d[i]
		if c == '-' {
			up = true
			continue
		}
		if up && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		up = false
		b.WriteByte(c)
	}
	return b.String()
}

func init() { css.Supports, css.ValueText, css.TakesType = cssomSupports, cssomValue, takesType }

func (r *Runtime) initCSSOMHost() {
	_ = r.Register("__cssom", cssomCall)
}

// cssomCall is the prelude's bridge:
//
//	__cssom("props")              camelCase names, Chromium's order
//	__cssom("canon", name)        canonical dashed property, or "" if unknown
//	__cssom("value", name, v)     the serialized value, or null if invalid. With true after
//	                              it, and after what "parse" has, as in quirks mode
//	__cssom("kept", name, v)      "value" with calculations as they were written
//	__cssom("parse", cssText)     [[name, value, "important"|"", of, whole], ...], shorthands taken apart. What "kept"
//	                              gives comes after it, if that is another value
//	__cssom("shorthands")         name, "part part", name, ...
//	__cssom("parts", name, v)     name, value, of, whole of each part, or nothing
//	__cssom("whole", name, ...)   the shorthand of its parts, five arguments for each as "parse" gives them
//	__cssom("text", ...)          cssText of such, and with "attribute" what the attribute is to say
//	__cssom("face")               the descriptors of @font-face. With a name and a value after it "value" for those,
//	                              or null
//	__cssom("faceParse", text)    "parse" for them, which are all that such a rule keeps of its text
//	__cssom("typed", name)        what CSS Typed OM takes for a property (typed.go)
//	__cssom("calcTree", text)     a calculation as lists (css.CalcTree)
//	__cssom("calcFrom", lists)    [its text, its lists], or null (css.CalcFromTree)
//	__cssom("num", v, unit)       a number as CSS text
//	__cssom("supports", p[, v])   CSS.supports
func cssomCall(a []any) (any, error) {
	op := ""
	if len(a) > 0 {
		op = toStr(a[0])
	}
	arg := func(i int) string {
		if i < len(a) {
			return toStr(a[i])
		}
		return ""
	}
	switch op {
	case "props":
		out := make([]any, len(cssomCamel))
		for i, n := range cssomCamel {
			out[i] = n
		}
		return out, nil
	case "computed":
		names := css.ComputedNames()
		out := make([]any, len(names))
		for i, n := range names {
			out[i] = n
		}
		return out, nil
	case "canon":
		return cssomCanon(arg(1)), nil
	case "value":
		text := arg(2)
		if arg(3) == "true" {
			text = css.QuirkyValue(arg(1), text)
		}
		v, ok := cssomValue(arg(1), text)
		if !ok {
			return nil, nil
		}
		return v, nil
	case "kept":
		text := arg(2)
		if arg(3) == "true" {
			text = css.QuirkyValue(arg(1), text)
		}
		v, ok := cssomKept(arg(1), text)
		if !ok {
			return nil, nil
		}
		return v, nil
	case "parse":
		text := arg(1)
		if arg(2) == "true" {
			text = css.Quirky(text, true)
		}
		ds := cssomParse(text)
		out := make([]any, len(ds))
		for i, d := range ds {
			one := []any{d.name, d.value, d.prio, d.of, d.whole}
			if d.kept != "" {
				one = append(one, d.kept)
			}
			out[i] = one
		}
		return out, nil
	case "face":
		if len(a) < 3 {
			out := make([]any, len(css.FaceDescriptors))
			for i, n := range css.FaceDescriptors {
				out[i] = n
			}
			return out, nil
		}
		if v, ok := css.FaceValue(arg(1), arg(2)); ok {
			return v, nil
		}
		return nil, nil
	case "faceParse":
		var ds []cssomDecl
		for _, part := range cssomSplit(arg(1), ';') {
			name, v, _ := strings.Cut(part, ":")
			name = strings.ToLower(strings.TrimSpace(name))
			if v, ok := css.FaceValue(name, v); ok {
				ds = cssomPut(ds, cssomDecl{name: name, value: v})
			}
		}
		out := make([]any, len(ds))
		for i, d := range ds {
			out[i] = []any{d.name, d.value, "", "", ""}
		}
		return out, nil
	case "typed":
		return typedProps()[arg(1)], nil
	case "calcTree":
		if t := css.CalcTree(arg(1)); t != nil {
			return t, nil
		}
		return nil, nil
	case "calcFrom":
		if len(a) > 1 {
			if t, ok := a[1].([]any); ok {
				if text, tree := css.CalcFromTree(t); text != "" {
					return []any{text, tree}, nil
				}
			}
		}
		return nil, nil
	case "num":
		if len(a) > 2 {
			return css.NumText(toFloat(a[1]), arg(2)), nil
		}
		return nil, nil
	case "parts":
		var out []any
		for _, p := range cssomTakeApart(arg(1), arg(2)) {
			out = append(out, p.name, p.value, p.of, p.whole)
		}
		return out, nil
	case "shorthands":
		var out []any
		for name, parts := range cssomParts {
			out = append(out, name, strings.Join(parts, " "))
		}
		return out, nil
	case "whole", "text", "attribute":
		var decls []cssomDecl
		i := 1
		if op == "whole" {
			i = 2
		}
		for ; i+4 < len(a); i += 5 {
			decls = append(decls, cssomDecl{arg(i), arg(i + 1), arg(i + 2), arg(i + 3), arg(i + 4), ""})
		}
		if op != "whole" {
			return cssomText(decls, op == "attribute"), nil
		}
		parts, prios := make([]cssomPart, len(decls)), make([]bool, len(decls))
		for i, d := range decls {
			parts[i], prios[i] = cssomPart{d.name, d.value, d.of, d.whole}, d.prio != ""
		}
		return cssomTogether(arg(1), parts, prios), nil
	case "supports":
		if len(a) >= 3 {
			return cssomSupportsDecl(arg(1), arg(2)), nil
		}
		return cssomSupports(arg(1)), nil
	}
	return nil, nil
}

// cssomCanon returns the canonical property for a dashed name (ASCII
// case-insensitive; custom properties are kept as written), or "".
func cssomCanon(name string) string {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "--") {
		if len(name) > 2 {
			return name
		}
		return ""
	}
	name = strings.ToLower(name)
	if of := cssomEpub[name]; of != "" {
		return of
	}
	return cssomProps[name]
}

// cssomEpub are names that Chromium takes and doesn't list.
var cssomEpub = map[string]string{
	"-epub-caption-side": "caption-side", "-epub-text-combine": "-webkit-text-combine", "-epub-text-emphasis": "text-emphasis",
	"-epub-text-emphasis-color": "text-emphasis-color", "-epub-text-emphasis-style": "text-emphasis-style", "-epub-text-orientation": "-webkit-text-orientation",
	"-epub-text-transform": "text-transform", "-epub-word-break": "word-break", "-epub-writing-mode": "-webkit-writing-mode",
}

// cssomDecl is a property of a style. If its value waits for the variables in a
// shorthand, whole is what of was given.
// cssomDecl is a declaration. kept is its value as cssomKept has it, if that is
// another.
type cssomDecl struct{ name, value, prio, of, whole, kept string }

// cssomParse parses a declaration block (a style attribute or cssText) as
// Chromium does: invalid declarations are dropped, aliases resolve to their
// property, and a repeated property keeps its last valid value (an
// !important one beats a later normal one) at the last position.
func cssomParse(text string) []cssomDecl {
	var out []cssomDecl
	for _, part := range cssomSplit(text, ';') {
		i := strings.IndexByte(part, ':')
		if i < 0 {
			continue
		}
		name := cssomCanon(part[:i])
		if name == "" {
			continue
		}
		val := strings.TrimSpace(part[i+1:])
		prio := ""
		if v, ok := cssomCutImportant(val); ok {
			val, prio = v, "important"
		}
		kept, ok := cssomKept(name, val)
		if !ok {
			continue
		}
		v := cssomShown(name, kept)
		parts := cssomTakeApart(name, v)
		if parts == nil {
			if parts = []cssomPart{{name: name, value: v}}; kept != v {
				out = cssomPut(out, cssomDecl{name, v, prio, "", "", kept})
				continue
			}
		}
		for _, p := range parts {
			out = cssomPut(out, cssomDecl{p.name, p.value, prio, p.of, p.whole, ""})
		}
	}
	return out
}

// cssomPut puts d at the end, in the place of what was said of the property
// before, if that isn't more important.
func cssomPut(out []cssomDecl, d cssomDecl) []cssomDecl {
	for j := range out {
		if out[j].name == d.name {
			if out[j].prio == "important" && d.prio == "" {
				return out
			}
			out = append(out[:j], out[j+1:]...)
			break
		}
	}
	return append(out, d)
}

// cssomCutImportant strips a trailing "!important" (any case and spacing).
func cssomCutImportant(v string) (string, bool) {
	i := strings.LastIndexByte(v, '!')
	if i < 0 || !strings.EqualFold(strings.TrimSpace(v[i+1:]), "important") {
		return v, false
	}
	return strings.TrimSpace(v[:i]), true
}

// cssomSplit splits s on sep outside strings, brackets and parentheses.
func cssomSplit(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth > 0 {
				depth--
			}
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// cssomWellFormed reports whether v is one balanced component value list:
// closed strings and brackets, and no top-level ; ! { or }.
func cssomWellFormed(v string) bool {
	var stack []byte
	var quote byte
	for i := 0; i < len(v); i++ {
		c := v[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			} else if c == '\n' {
				return false
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(':
			stack = append(stack, ')')
		case '[':
			stack = append(stack, ']')
		case ')', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return false
			}
			stack = stack[:len(stack)-1]
		case '{', '}':
			return false
		case ';', '!':
			if len(stack) == 0 {
				return false
			}
		}
	}
	return quote == 0 && len(stack) == 0
}

var cssomWide = map[string]bool{"inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true}

// cssomValue validates v for the dashed property name and returns it
// serialized the way Chromium's CSSStyleDeclaration returns it.
func cssomValue(name, v string) (string, bool) {
	kept, ok := cssomKept(name, v)
	return cssomShown(name, kept), ok
}

// cssomShown is the text of a declared value with its calculations simplified.
func cssomShown(name, kept string) string {
	if strings.IndexByte(kept, '(') < 0 || strings.HasPrefix(name, "--") {
		return kept
	}
	if low := strings.ToLower(kept); strings.Contains(low, "var(") || strings.Contains(low, "env(") || strings.Contains(low, "attr(") {
		return kept
	}
	return css.CalcText(kept)
}

// cssomKept is cssomValue with the calculations as they were written, which CSS
// Typed OM gives to scripts.
func cssomKept(name, v string) (string, bool) {
	canon := cssomCanon(name)
	if canon == "" {
		return "", false
	}
	v = strings.TrimSpace(v)
	if strings.HasPrefix(canon, "--") {
		if !css.WellFormed(v) {
			return "", false
		}
		return v, true
	}
	if v == "" || !cssomWellFormed(v) {
		return "", false
	}
	low := strings.ToLower(v)
	if cssomWide[low] {
		return low, true
	}
	if strings.Contains(low, "var(") || strings.Contains(low, "env(") || strings.Contains(low, "attr(") {
		// Pending-substitution values are checked at computed-value time.
		return cssomGeneric(v), true
	}
	ok, known := valueGrammars().takes(canon, v)
	if known && !ok {
		return "", false
	}
	switch canon {
	case "font-variation-settings", "font-optical-sizing", "font-stretch", "font-feature-settings", "font-variant-numeric", "font-variant-ligatures":
		return css.FontValue(canon, v)
	case "animation-range-start":
		return cssomRange(canon, "0%")(v)
	case "animation-range-end":
		return cssomRange(canon, "100%")(v)
	case "animation-timeline", "animation-range", "timeline-scope",
		"scroll-timeline", "scroll-timeline-name", "scroll-timeline-axis",
		"view-timeline", "view-timeline-name", "view-timeline-axis", "view-timeline-inset":
		return css.TimelineValue(canon, v)
	case "rotate":
		return css.RotateText(strings.ToLower(cssomGeneric(v)), false), true
	case "clip-path", "shape-outside":
		return css.ShapeText(canon, cssomGeneric(v), false), true
	}
	if check, ok := cssomCheckers[canon]; ok {
		if text, ok := check(v); ok || !known {
			return text, ok
		}
	}
	if cssomIsLength[canon] {
		return cssomZeros(cssomGeneric(v)), true
	}
	return cssomGeneric(v), true
}

// cssomWords splits a value into top-level space-separated components.
func cssomWords(v string) []string {
	var out []string
	for _, w := range cssomSplit(strings.Join(strings.Fields(v), " "), ' ') {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

type cssomChecker func(v string) (string, bool)

var cssomCheckers = map[string]cssomChecker{}

func cssomKeywords(words ...string) cssomChecker {
	set := map[string]bool{}
	for _, w := range words {
		set[w] = true
	}
	return func(v string) (string, bool) {
		low := strings.ToLower(v)
		if set[low] {
			return low, true
		}
		return "", false
	}
}

// cssomLowered writes the words in lower case, and leaves other values to the grammars.
func cssomLowered(words string) cssomChecker {
	one := cssomKeywords(strings.Fields(words)...)
	return func(v string) (string, bool) {
		if low, ok := one(v); ok {
			return low, true
		}
		return cssomGeneric(v), true
	}
}

func cssomReg(c cssomChecker, names ...string) {
	for _, n := range names {
		cssomCheckers[n] = c
	}
}

func init() {
	cssomReg(cssomDisplay, "display")
	cssomReg(cssomKeywords("static", "relative", "absolute", "fixed", "sticky", "-webkit-sticky"), "position")
	cssomReg(cssomKeywords("visible", "hidden", "collapse"), "visibility")
	cssomReg(cssomKeywords("auto", "none", "visiblepainted", "visiblefill", "visiblestroke", "visible", "painted", "fill", "stroke", "all", "bounding-box"), "pointer-events")
	cssomReg(cssomKeywords("content-box", "border-box"), "box-sizing")
	cssomReg(cssomLowered("auto optimizespeed optimizelegibility geometricprecision"), "text-rendering")
	cssomReg(cssomLowered("auto normal none"), "font-kerning")
	cssomReg(cssomLowered("auto default none context-menu help pointer progress wait cell crosshair text vertical-text alias copy move no-drop not-allowed grab grabbing "+
		"e-resize n-resize ne-resize nw-resize s-resize se-resize sw-resize w-resize ew-resize ns-resize nesw-resize nwse-resize col-resize row-resize all-scroll zoom-in zoom-out"), "cursor")
	cssomReg(cssomLowered("none disc circle square decimal decimal-leading-zero lower-roman upper-roman lower-greek lower-latin upper-latin lower-alpha upper-alpha"), "list-style-type")
	overflow := cssomKeywords("visible", "hidden", "clip", "scroll", "auto", "overlay")
	cssomReg(overflow, "overflow-x", "overflow-y", "overflow-block", "overflow-inline")
	cssomReg(cssomRepeat(overflow, 1, 2, true), "overflow")
	cssomReg(cssomKeywords("left", "right", "none", "inline-start", "inline-end"), "float")
	cssomReg(cssomKeywords("left", "right", "none", "both", "inline-start", "inline-end"), "clear")
	cssomReg(cssomKeywords("left", "right", "center", "justify", "start", "end", "match-parent", "-webkit-left", "-webkit-right", "-webkit-center", "-webkit-match-parent", "-internal-center"), "text-align")
	cssomReg(cssomKeywords("row", "row-reverse", "column", "column-reverse"), "flex-direction")
	cssomReg(cssomKeywords("nowrap", "wrap", "wrap-reverse"), "flex-wrap")
	cssomReg(cssomKeywords("flat", "preserve-3d"), "transform-style")
	cssomReg(cssomKeywords("visible", "hidden"), "backface-visibility")
	cssomReg(cssomKeywords("auto", "text", "none", "contain", "all"), "user-select")
	cssomReg(cssomKeywords("collapse", "separate"), "border-collapse")
	cssomReg(cssomKeywords("auto", "fixed"), "table-layout")
	cssomReg(cssomKeywords("ltr", "rtl"), "direction")
	cssomReg(cssomKeywords("fill", "contain", "cover", "none", "scale-down"), "object-fit")
	cssomReg(cssomKeywords("normal", "inline-size", "size"), "container-type")
	cssomReg(css.ContainText, "contain")
	cssomReg(func(v string) (string, bool) { return strings.ToLower(v), css.IsArea(v) }, "position-area")
	cssomReg(cssomKeywords("visible", "auto", "hidden"), "content-visibility")
	cssomReg(cssomKeywords("auto", "balance", "pretty", "stable"), "text-wrap-style")
	cssomReg(cssomKeywords("auto", "isolate"), "isolation")
	cssomReg(cssomKeywords("none", "both", "horizontal", "vertical", "block", "inline"), "resize")
	for name, words := range cssomWordLists {
		if cssomCheckers[name] == nil {
			cssomReg(cssomKeywords(strings.Fields(words)...), name)
		}
	}
	cssomReg(cssomRepeat(cssomKeywords("auto", "none", "pan-x", "pan-left", "pan-right", "pan-y", "pan-up", "pan-down", "pinch-zoom", "manipulation"), 1, 3, false), "touch-action")
	cssomReg(cssomRepeat(cssomKeywords("none", "start", "center", "end"), 1, 2, true), "scroll-snap-align")
	cssomReg(func(v string) (string, bool) {
		t, ok := css.ParseSnapType(v)
		return t.String(), ok
	}, "scroll-snap-type")
	cssomReg(cssomFontStyle, "font-style")
	cssomReg(cssomFontWeight, "font-weight")
	cssomReg(cssomInteger(true, false), "z-index")
	cssomReg(cssomInteger(false, false), "order")
	cssomReg(cssomInteger(true, true), "column-count")
	cssomReg(cssomNumberOrPercent, "opacity", "fill-opacity", "stroke-opacity", "flood-opacity", "stop-opacity", "shape-image-threshold")
	cssomReg(cssomNonNegNumber, "flex-grow", "flex-shrink")
	cssomReg(cssomColor, "color", "background-color", "outline-color", "text-decoration-color", "caret-color", "accent-color",
		"column-rule-color", "text-emphasis-color", "flood-color", "lighting-color", "stop-color",
		"border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
		"border-block-start-color", "border-block-end-color", "border-inline-start-color", "border-inline-end-color",
		"-webkit-text-fill-color", "-webkit-text-stroke-color", "-webkit-tap-highlight-color")
	cssomReg(cssomRepeat(cssomColor, 1, 4, false), "border-color")

	sizing := []string{"min-content", "max-content", "fit-content", "stretch", "-webkit-fill-available", "-webkit-min-content", "-webkit-max-content", "-webkit-fit-content", "-internal-fit-content"}
	cssomReg(cssomLength(false, append([]string{"auto"}, sizing...)...), "width", "height", "min-width", "min-height", "block-size", "inline-size", "min-block-size", "min-inline-size")
	cssomReg(cssomLength(false, append([]string{"none"}, sizing...)...), "max-width", "max-height", "max-block-size", "max-inline-size")
	inset := cssomLength(true, "auto")
	cssomReg(inset, "top", "right", "bottom", "left", "inset-block-start", "inset-block-end", "inset-inline-start", "inset-inline-end")
	cssomReg(cssomRepeat(inset, 1, 4, true), "inset")
	cssomReg(cssomRepeat(inset, 1, 2, true), "inset-block", "inset-inline")
	margin := cssomLength(true, "auto")
	cssomReg(margin, "margin-top", "margin-right", "margin-bottom", "margin-left", "margin-block-start", "margin-block-end", "margin-inline-start", "margin-inline-end")
	cssomReg(cssomRepeat(margin, 1, 4, true), "margin")
	cssomReg(cssomRepeat(margin, 1, 2, true), "margin-block", "margin-inline")
	padding := cssomLength(false)
	cssomReg(padding, "padding-top", "padding-right", "padding-bottom", "padding-left", "padding-block-start", "padding-block-end", "padding-inline-start", "padding-inline-end")
	cssomReg(cssomRepeat(padding, 1, 4, true), "padding")
	cssomReg(cssomRepeat(padding, 1, 2, true), "padding-block", "padding-inline")
	gap := cssomLength(false, "normal")
	cssomReg(gap, "row-gap", "column-gap")
	cssomReg(cssomRepeat(gap, 1, 2, true), "gap")
	cssomReg(cssomLength(false, "none"), "perspective")
	cssomReg(cssomTransform, "transform")
	cssomReg(cssomRadius, "border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius",
		"border-start-start-radius", "border-start-end-radius", "border-end-start-radius", "border-end-end-radius")
	cssomReg(cssomInOrder("underline", "overline", "line-through", "blink"), "text-decoration-line")
	cssomReg(cssomPosition, "object-position", "offset-position", "offset-anchor")
	cssomReg(cssomSlice, "border-image-slice")
	cssomReg(cssomTracks, "grid-template-rows", "grid-template-columns", "grid-auto-rows", "grid-auto-columns")
	cssomReg(func(v string) (string, bool) {
		w := strings.Fields(strings.ToLower(v))
		if len(w) == 2 && w[0] == w[1] {
			w = w[:1]
		}
		return strings.Join(w, " "), len(w) > 0
	}, "border-image-repeat")
	align := func(v string) (string, bool) {
		return strings.TrimPrefix(strings.Join(strings.Fields(strings.ToLower(v)), " "), "first "), true
	}
	cssomReg(align, "align-content", "align-items", "align-self", "justify-content", "justify-items", "justify-self")
	cssomReg(cssomLine, "grid-row-start", "grid-row-end", "grid-column-start", "grid-column-end")
}

// cssomRepeat accepts min..max space-separated components that each pass c.
// Box shorthands collapse to Chromium's shortest form when collapse is set.
func cssomRepeat(c cssomChecker, min, max int, collapse bool) cssomChecker {
	return func(v string) (string, bool) {
		ws := cssomWords(v)
		if len(ws) < min || len(ws) > max {
			return "", false
		}
		for i, w := range ws {
			n, ok := c(w)
			if !ok {
				return "", false
			}
			ws[i] = n
		}
		if collapse {
			ws = cssomCollapseBox(ws)
		}
		return strings.Join(ws, " "), true
	}
}

// cssomCollapseBox shortens top right bottom left as Chromium serializes a
// box shorthand: "1px 2px 1px 2px" -> "1px 2px".
func cssomCollapseBox(ws []string) []string {
	if len(ws) == 4 && ws[1] == ws[3] {
		ws = ws[:3]
	}
	if len(ws) == 3 && ws[0] == ws[2] {
		ws = ws[:2]
	}
	if len(ws) == 2 && ws[0] == ws[1] {
		ws = ws[:1]
	}
	return ws
}

func cssomDisplay(v string) (string, bool) {
	ws := strings.Fields(strings.ToLower(v))
	if len(ws) == 1 {
		switch ws[0] {
		case "none", "block", "inline", "inline-block", "flex", "inline-flex", "grid", "inline-grid",
			"table", "inline-table", "table-row", "table-cell", "table-column", "table-column-group",
			"table-header-group", "table-footer-group", "table-row-group", "table-caption",
			"list-item", "contents", "flow-root", "ruby", "ruby-text", "math",
			"-webkit-box", "-webkit-inline-box", "-webkit-flex", "-webkit-inline-flex":
			return ws[0], true
		case "flow":
			return "block", true
		}
		return "", false
	}
	if len(ws) > 3 {
		return "", false
	}
	outer, inner, item := "", "", false
	for _, w := range ws {
		switch w {
		case "block", "inline":
			if outer != "" {
				return "", false
			}
			outer = w
		case "flow", "flow-root", "table", "flex", "grid", "ruby", "math":
			if inner != "" {
				return "", false
			}
			inner = w
		case "list-item":
			if item {
				return "", false
			}
			item = true
		default:
			return "", false
		}
	}
	if item {
		// list-item takes only flow or flow-root inside.
		if inner != "" && inner != "flow" && inner != "flow-root" {
			return "", false
		}
		return strings.Join(ws, " "), true
	}
	if outer == "" {
		outer = "block"
	}
	if inner == "" {
		inner = "flow"
	}
	legacy := map[string]string{
		"block flow": "block", "inline flow": "inline", "inline flow-root": "inline-block",
		"block flow-root": "flow-root", "block flex": "flex", "inline flex": "inline-flex",
		"block grid": "grid", "inline grid": "inline-grid", "block table": "table",
		"inline table": "inline-table", "inline ruby": "ruby", "inline math": "math",
	}
	if l, ok := legacy[outer+" "+inner]; ok {
		return l, true
	}
	return outer + " " + inner, true
}

func cssomFontStyle(v string) (string, bool) {
	ws := strings.Fields(strings.ToLower(v))
	switch {
	case len(ws) == 1 && (ws[0] == "normal" || ws[0] == "italic" || ws[0] == "oblique"):
		return ws[0], true
	case len(ws) == 2 && ws[0] == "oblique":
		if a, ok := cssomDimension(ws[1], cssomAngleUnits); ok {
			return "oblique " + a, true
		}
	}
	return "", false
}

func cssomFontWeight(v string) (string, bool) {
	low := strings.ToLower(v)
	switch low {
	case "normal", "bold", "bolder", "lighter":
		return low, true
	}
	if f, ok := cssomNumber(low); ok && f >= 1 && f <= 1000 {
		return cssomFormatNumber(f), true
	}
	if cssomIsMath(low) {
		return cssomGeneric(v), true
	}
	return "", false
}

func cssomInteger(auto, positive bool) cssomChecker {
	return func(v string) (string, bool) {
		low := strings.ToLower(v)
		if auto && low == "auto" {
			return low, true
		}
		if cssomIsMath(low) {
			return cssomGeneric(v), true
		}
		f, ok := cssomNumber(low)
		if !ok || f != math.Trunc(f) || strings.ContainsAny(low, ".eE") || (positive && f < 1) {
			return "", false
		}
		return strconv.Itoa(int(max(math.MinInt32, min(f, math.MaxInt32)))), true
	}
}

func cssomNumberOrPercent(v string) (string, bool) {
	low := strings.ToLower(v)
	if cssomIsMath(low) {
		return cssomGeneric(v), true
	}
	if strings.HasSuffix(low, "%") {
		if f, ok := cssomNumber(low[:len(low)-1]); ok {
			return cssomFormatNumber(f) + "%", true
		}
		return "", false
	}
	if f, ok := cssomNumber(low); ok {
		return cssomFormatNumber(f), true
	}
	return "", false
}

func cssomNonNegNumber(v string) (string, bool) {
	low := strings.ToLower(v)
	if cssomIsMath(low) {
		return cssomGeneric(v), true
	}
	if f, ok := cssomNumber(low); ok && f >= 0 {
		return cssomFormatNumber(f), true
	}
	return "", false
}

func cssomColor(v string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(v))
	if low == "-webkit-link" || low == "-webkit-activelink" || low == "-webkit-focus-ring-color" || low == "-webkit-text" {
		return low, true
	}
	if strings.HasPrefix(low, "#") && !cssomHexOK(low[1:]) {
		return "", false
	}
	return css.ColorText(v, func(sum string) string { return cssomSum(cssomGeneric(sum)) })
}

func cssomHexOK(h string) bool {
	switch len(h) {
	case 3, 4, 6, 8:
	default:
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// cssomSerializeColor writes an sRGB color as Chromium does: rgb(r, g, b),
// or rgba(r, g, b, a) with the shortest alpha that maps back to the same
// 8-bit value.
func cssomSerializeColor(c color.NRGBA) string {
	rgb := strconv.Itoa(int(c.R)) + ", " + strconv.Itoa(int(c.G)) + ", " + strconv.Itoa(int(c.B))
	if c.A == 255 {
		return "rgb(" + rgb + ")"
	}
	return "rgba(" + rgb + ", " + cssomAlpha(c.A) + ")"
}

func cssomAlpha(a uint8) string {
	f := float64(a) / 255
	two := math.Round(f*100) / 100
	if uint8(math.Round(two*255)) == a {
		return cssomFormatNumber(two)
	}
	return cssomFormatNumber(math.Round(f*1000) / 1000)
}

var (
	cssomLengthUnits = map[string]bool{
		"px": true, "em": true, "rem": true, "ex": true, "rex": true, "ch": true, "rch": true, "ic": true, "ric": true,
		"cap": true, "rcap": true, "lh": true, "rlh": true, "vw": true, "vh": true, "vi": true, "vb": true, "vmin": true, "vmax": true,
		"svw": true, "svh": true, "svi": true, "svb": true, "svmin": true, "svmax": true,
		"lvw": true, "lvh": true, "lvi": true, "lvb": true, "lvmin": true, "lvmax": true,
		"dvw": true, "dvh": true, "dvi": true, "dvb": true, "dvmin": true, "dvmax": true,
		"cqw": true, "cqh": true, "cqi": true, "cqb": true, "cqmin": true, "cqmax": true,
		"cm": true, "mm": true, "q": true, "in": true, "pt": true, "pc": true,
	}
	cssomAngleUnits = map[string]bool{"deg": true, "grad": true, "rad": true, "turn": true}
)

// cssomLength accepts a <length-percentage> (negative only if neg), 0, math
// functions and the given keywords. A unitless 0 serializes as 0px.
func cssomLength(neg bool, keywords ...string) cssomChecker {
	set := map[string]bool{}
	for _, k := range keywords {
		set[k] = true
	}
	return func(v string) (string, bool) {
		low := strings.ToLower(strings.TrimSpace(v))
		if set[low] {
			return low, true
		}
		if cssomIsMath(low) || strings.HasPrefix(low, "anchor(") || strings.HasPrefix(low, "anchor-size(") ||
			(set["min-content"] && strings.HasPrefix(low, "fit-content(")) {
			return cssomGeneric(v), true
		}
		if f, ok := cssomNumber(low); ok {
			if f == 0 {
				return "0px", true
			}
			return "", false
		}
		units := cssomLengthUnits
		if strings.HasSuffix(low, "%") {
			units = map[string]bool{"%": true}
		}
		d, ok := cssomDimension(low, units)
		if !ok || (!neg && strings.HasPrefix(d, "-")) {
			return "", false
		}
		return d, true
	}
}

var cssomMathFuncs = []string{"calc(", "min(", "max(", "clamp(", "round(", "mod(", "rem(", "abs(", "sign(", "-webkit-calc(", "sin(", "cos(", "tan(", "asin(", "acos(", "atan(", "atan2(", "pow(", "sqrt(", "hypot(", "log(", "exp("}

func cssomIsMath(low string) bool {
	for _, f := range cssomMathFuncs {
		if strings.HasPrefix(low, f) && strings.HasSuffix(low, ")") {
			return true
		}
	}
	return false
}

// cssomNumber parses a CSS <number> token (no unit).
func cssomNumber(s string) (float64, bool) {
	n := cssomNumLen(s, 0)
	if n == 0 || n != len(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// cssomDimension parses number+unit with unit in units ("%" for percents)
// and returns it normalized.
func cssomDimension(s string, units map[string]bool) (string, bool) {
	n := cssomNumLen(s, 0)
	if n == 0 {
		return "", false
	}
	unit := strings.ToLower(s[n:])
	if !units[unit] {
		return "", false
	}
	f, err := strconv.ParseFloat(s[:n], 64)
	if err != nil {
		return "", false
	}
	return cssomFormatNumber(f) + unit, true
}

// cssomNumLen returns the length of the CSS number token at s[i:], or 0.
func cssomNumLen(s string, i int) int {
	j := i
	if j < len(s) && (s[j] == '+' || s[j] == '-') {
		j++
	}
	digits := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
		digits++
	}
	if j+1 < len(s) && s[j] == '.' && s[j+1] >= '0' && s[j+1] <= '9' {
		j++
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
		k := j + 1
		if k < len(s) && (s[k] == '+' || s[k] == '-') {
			k++
		}
		if k < len(s) && s[k] >= '0' && s[k] <= '9' {
			for k < len(s) && s[k] >= '0' && s[k] <= '9' {
				k++
			}
			j = k
		}
	}
	return j - i
}

// cssomFormatNumber prints a number as Chromium serializes it: at most six
// significant digits, no exponent, no trailing zeros.
func cssomFormatNumber(f float64) string {
	if f == 0 {
		return "0"
	}
	g, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 6, 64), 64)
	return strconv.FormatFloat(g, 'f', -1, 64)
}

var cssomTransformFuncs = map[string]bool{
	"matrix": true, "matrix3d": true, "translate": true, "translatex": true, "translatey": true, "translatez": true,
	"translate3d": true, "scale": true, "scalex": true, "scaley": true, "scalez": true, "scale3d": true,
	"rotate": true, "rotatex": true, "rotatey": true, "rotatez": true, "rotate3d": true,
	"skew": true, "skewx": true, "skewy": true, "perspective": true,
}

func cssomTransform(v string) (string, bool) {
	if strings.EqualFold(strings.TrimSpace(v), "none") {
		return "none", true
	}
	s := strings.TrimSpace(v)
	for s != "" {
		open := strings.IndexByte(s, '(')
		if open <= 0 || !cssomTransformFuncs[strings.ToLower(s[:open])] {
			return "", false
		}
		depth, end := 0, -1
		for i := open; i < len(s); i++ {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end < 0 || strings.TrimSpace(s[open+1:end]) == "" {
			return "", false
		}
		s = strings.TrimSpace(s[end+1:])
	}
	return cssomGeneric(v), true
}

// cssomGeneric normalizes a value the way Chromium's serializer does for
// the parts that don't need the property's grammar: whitespace collapses,
// commas get one following space, numbers lose redundant digits, units are
// lowercased, strings use double quotes and url() arguments are quoted.
func cssomGeneric(v string) string {
	var b strings.Builder
	s := strings.TrimSpace(v)
	space := false
	last := func() byte {
		str := b.String()
		if str == "" {
			return 0
		}
		return str[len(str)-1]
	}
	emit := func(str string) {
		if space {
			if l := last(); l != 0 && l != '(' && l != ' ' {
				b.WriteByte(' ')
			}
			space = false
		}
		b.WriteString(str)
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			space = true
			i++
		case c == ',':
			space = false
			b.WriteString(", ")
			i++
			for i < len(s) && strings.IndexByte(" \t\n\r\f", s[i]) >= 0 {
				i++
			}
		case c == ')':
			space = false
			str := b.String()
			if strings.HasSuffix(str, " ") {
				b.Reset()
				b.WriteString(strings.TrimRight(str, " "))
			}
			b.WriteByte(')')
			i++
		case c == '"' || c == '\'':
			j := i + 1
			var body strings.Builder
			for j < len(s) && s[j] != c {
				if s[j] == '\\' && j+1 < len(s) {
					body.WriteString(s[j : j+2])
					j += 2
					continue
				}
				if s[j] == '"' && c == '\'' {
					body.WriteString(`\"`)
				} else {
					body.WriteByte(s[j])
				}
				j++
			}
			emit(`"` + body.String() + `"`)
			i = j + 1
		case cssomIdentStart(s, i):
			j := i + 1
			for j < len(s) && cssomIdentChar(s[j]) {
				j++
			}
			word := s[i:j]
			if j < len(s) && s[j] == '(' && strings.EqualFold(word, "url") {
				end := strings.IndexByte(s[j:], ')')
				if end < 0 {
					emit(s[i:])
					i = len(s)
					continue
				}
				arg := strings.TrimSpace(s[j+1 : j+end])
				if arg != "" && arg[0] != '"' && arg[0] != '\'' {
					emit(`url("` + strings.ReplaceAll(arg, `"`, `\"`) + `")`)
					i = j + end + 1
					continue
				}
				emit("url(")
				i = j + 1
				continue
			}
			emit(word)
			i = j
		default:
			if n := cssomNumLen(s, i); n > 0 && (i == 0 || !cssomIdentChar(s[i-1]) || s[i] == '+' || s[i] == '-') {
				f, err := strconv.ParseFloat(s[i:i+n], 64)
				j := i + n
				k := j
				for k < len(s) && (cssomIdentChar(s[k]) && s[k] != '-' || s[k] == '%') {
					k++
				}
				if err == nil {
					emit(cssomFormatNumber(f) + strings.ToLower(s[j:k]))
				} else {
					emit(s[i:k])
				}
				i = k
				continue
			}
			emit(string(c))
			i++
		}
	}
	return strings.TrimSpace(b.String())
}

func cssomIdentChar(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// cssomIdentStart reports whether an identifier (or a #hash) starts at s[i].
func cssomIdentStart(s string, i int) bool {
	c := s[i]
	if c == '#' {
		return true
	}
	if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 {
		return true
	}
	if c == '-' && i+1 < len(s) {
		n := s[i+1]
		return n == '-' || n == '_' || n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z'
	}
	return false
}

// cssomSupportsDecl is CSS.supports(property, value): the property must be
// a dashed name Chromium knows and the value must parse for it.
func cssomSupportsDecl(prop, value string) bool {
	if strings.TrimSpace(prop) != prop || prop == "" {
		return false
	}
	if strings.HasPrefix(prop, "--") {
		return len(prop) > 2 && css.WellFormed(value)
	}
	_, ok := cssomValue(prop, value)
	return ok
}

// cssomSupports is CSS.supports(conditionText), the @supports grammar. Text
// that doesn't parse as a condition is retried wrapped in parentheses, so
// "display: grid" works as in Chromium.
func cssomSupports(cond string) bool {
	if v, ok := cssomCondition(strings.TrimSpace(cond)); ok {
		return v
	}
	if v, ok := cssomCondition("(" + strings.TrimSpace(cond) + ")"); ok {
		return v
	}
	return false
}

// cssomCondition evaluates a <supports-condition>; ok is false if the text
// doesn't parse.
func cssomCondition(s string) (result, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return false, false
	}
	if len(s) > 4 && strings.EqualFold(s[:3], "not") && (s[3] == ' ' || s[3] == '(' || s[3] == '\t') {
		rest := strings.TrimSpace(s[3:])
		v, end, ok := cssomInParens(rest)
		if !ok || strings.TrimSpace(rest[end:]) != "" {
			return false, false
		}
		return !v, true
	}
	v, end, ok := cssomInParens(s)
	if !ok {
		return false, false
	}
	rest := strings.TrimSpace(s[end:])
	op := ""
	for rest != "" {
		i := strings.IndexAny(rest, " \t(")
		if i <= 0 {
			return false, false
		}
		word := strings.ToLower(rest[:i])
		if (word != "and" && word != "or") || (op != "" && op != word) {
			return false, false
		}
		op = word
		next := strings.TrimSpace(rest[i:])
		w, e, ok := cssomInParens(next)
		if !ok {
			return false, false
		}
		if op == "and" {
			v = v && w
		} else {
			v = v || w
		}
		rest = strings.TrimSpace(next[e:])
	}
	return v, true
}

// cssomInParens evaluates one <supports-in-parens> at the start of s and
// returns where it ends.
func cssomInParens(s string) (result bool, end int, ok bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return false, 0, false
	}
	fn := strings.ToLower(s[:open])
	close := cssomMatch(s, open)
	if close < 0 {
		return false, 0, false
	}
	inner := strings.TrimSpace(s[open+1 : close])
	switch fn {
	case "":
		if v, ok := cssomCondition(inner); ok {
			return v, close + 1, true
		}
		if i := strings.IndexByte(inner, ':'); i > 0 {
			prop := strings.TrimSpace(inner[:i])
			val := strings.TrimSpace(inner[i+1:])
			if v, imp := cssomCutImportant(val); imp {
				val = v
			}
			if strings.HasPrefix(prop, "--") {
				val, _ = cssomCutImportant(val)
				return len(prop) > 2 && css.WellFormed(val), close + 1, true
			}
			return cssomCanon(prop) != "" && cssomSupportsDecl(strings.ToLower(prop), val), close + 1, true
		}
		// <general-enclosed>: parses, evaluates to false.
		return false, close + 1, true
	case "selector":
		return cssomSupportsSelector(inner), close + 1, true
	case "font-tech":
		switch strings.ToLower(inner) {
		case "features-opentype", "features-aat", "features-graphite", "color-colrv0", "color-colrv1",
			"color-svg", "color-sbix", "color-cbdt", "variations", "palettes", "incremental":
			return true, close + 1, true
		}
		return false, close + 1, true
	case "font-format":
		switch strings.ToLower(inner) {
		case "collection", "embedded-opentype", "opentype", "svg", "truetype", "woff", "woff2":
			return true, close + 1, true
		}
		return false, close + 1, true
	}
	if fn != "" && cssomIdentStart(fn, 0) && cssomIdent(fn) {
		return false, close + 1, true // general-enclosed function
	}
	return false, 0, false
}

// cssomMatch returns the index of the parenthesis closing s[open], or -1.
func cssomMatch(s string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

var cssomPseudoElements = map[string]bool{
	"before": true, "after": true, "marker": true, "placeholder": true, "selection": true, "first-line": true,
	"first-letter": true, "backdrop": true, "file-selector-button": true, "cue": true, "part": true,
	"slotted": true, "highlight": true, "target-text": true, "spelling-error": true, "grammar-error": true,
	"view-transition": true, "scroll-marker": true, "scroll-marker-group": true, "details-content": true,
}

// cssomSupportsSelector is @supports selector(): the selector must be one
// Gomium's selector engine (or the pseudo-element list) understands.
func cssomSupportsSelector(sel string) bool {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return false
	}
	if i := strings.Index(sel, "::"); i >= 0 {
		pe := strings.ToLower(sel[i+2:])
		if strings.HasPrefix(pe, "-webkit-scrollbar") {
			_, err := css.ParseSelectors(sel)
			return err == nil
		}
		if p := strings.IndexByte(pe, '('); p >= 0 {
			pe = pe[:p]
		}
		if !cssomPseudoElements[pe] && !strings.HasPrefix(pe, "-webkit-") {
			return false
		}
		sel = strings.TrimSpace(sel[:i])
		if sel == "" || strings.HasSuffix(sel, " ") || strings.HasSuffix(sel, ">") {
			sel += "*"
		}
	}
	_, err := css.ParseSelectors(sel)
	return err == nil
}

func cssomIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		if !cssomIdentChar(s[i]) {
			return false
		}
	}
	return true
}

// KnownProperty reports whether Chromium has a CSS property of that name, or it is one of
// the author's own.
func KnownProperty(name string) bool {
	return strings.TrimSpace(name) == name && cssomCanon(name) != ""
}
