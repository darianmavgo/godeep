package js

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/css"
)

// Chromium keeps no shorthands: a script that sets one sets its parts, and one
// that asks for it, or for the text of the style, gets it put together again.
// This file takes them apart (cssomTakeApart) and puts them together
// (cssomTogether), with what StylePropertySerializer leaves out and refuses.

// cssomParts are the properties that a shorthand sets, in Chromium's order.
var cssomParts = func() map[string][]string {
	m := map[string][]string{}
	for _, line := range strings.Split(cssomPartList, "\n") {
		if name, parts, ok := strings.Cut(line, ": "); ok {
			m[name] = strings.Fields(parts)
		}
	}
	for _, at := range []string{"top", "right", "bottom", "left", "block-start", "block-end", "inline-start", "inline-end"} {
		b := "border-" + at
		m[b] = []string{b + "-width", b + "-style", b + "-color"}
	}
	for _, what := range []string{"width", "style", "color"} {
		m["border-"+what] = []string{"border-top-" + what, "border-right-" + what, "border-bottom-" + what, "border-left-" + what}
		for _, axis := range []string{"block", "inline"} {
			m["border-"+axis+"-"+what] = []string{"border-" + axis + "-start-" + what, "border-" + axis + "-end-" + what}
		}
	}
	for _, box := range []string{"margin", "padding", "scroll-margin", "scroll-padding"} {
		m[box] = []string{box + "-top", box + "-right", box + "-bottom", box + "-left"}
	}
	for _, box := range []string{"margin", "padding", "scroll-margin", "scroll-padding", "inset"} {
		for _, axis := range []string{"-block", "-inline"} {
			m[box+axis] = []string{box + axis + "-start", box + axis + "-end"}
		}
	}
	return m
}()

const cssomPartList = `text-box: text-box-trim text-box-edge
white-space: white-space-collapse text-wrap-mode
text-wrap: text-wrap-mode text-wrap-style
animation: animation-duration animation-timing-function animation-delay animation-iteration-count animation-direction animation-fill-mode animation-play-state animation-name animation-timeline animation-range-start animation-range-end
animation-range: animation-range-start animation-range-end
background: background-image background-position-x background-position-y background-size background-repeat background-attachment background-origin background-clip background-color
background-position: background-position-x background-position-y
border: border-top-color border-top-style border-top-width border-right-color border-right-style border-right-width border-bottom-color border-bottom-style border-bottom-width border-left-color border-left-style border-left-width border-image-source border-image-slice border-image-width border-image-outset border-image-repeat
border-block: border-block-start-color border-block-start-style border-block-start-width border-block-end-color border-block-end-style border-block-end-width
border-inline: border-inline-start-color border-inline-start-style border-inline-start-width border-inline-end-color border-inline-end-style border-inline-end-width
border-image: border-image-source border-image-slice border-image-width border-image-outset border-image-repeat
border-radius: border-top-left-radius border-top-right-radius border-bottom-right-radius border-bottom-left-radius
border-spacing: -webkit-border-horizontal-spacing -webkit-border-vertical-spacing
container: container-name container-type
flex: flex-grow flex-shrink flex-basis
flex-flow: flex-direction flex-wrap
font: font-style font-variant-ligatures font-variant-caps font-variant-numeric font-variant-east-asian font-variant-alternates font-variant-position font-variant-emoji font-weight font-stretch font-size line-height font-family font-optical-sizing font-size-adjust font-kerning font-feature-settings font-variation-settings font-language-override
font-variant: font-variant-ligatures font-variant-caps font-variant-alternates font-variant-numeric font-variant-east-asian font-variant-position font-variant-emoji
font-synthesis: font-synthesis-weight font-synthesis-style font-synthesis-small-caps
grid: grid-template-rows grid-template-columns grid-template-areas grid-auto-flow grid-auto-rows grid-auto-columns
place-content: align-content justify-content
place-items: align-items justify-items
place-self: align-self justify-self
gap: row-gap column-gap
grid-area: grid-row-start grid-column-start grid-row-end grid-column-end
grid-column: grid-column-start grid-column-end
grid-row: grid-row-start grid-row-end
grid-template: grid-template-rows grid-template-columns grid-template-areas
inset: top right bottom left
list-style: list-style-position list-style-image list-style-type
offset: offset-position offset-path offset-distance offset-rotate offset-anchor
outline: outline-width outline-style outline-color
overflow: overflow-x overflow-y
overscroll-behavior: overscroll-behavior-x overscroll-behavior-y
page-break-after: break-after
page-break-before: break-before
page-break-inside: break-inside
-webkit-column-break-after: break-after
-webkit-column-break-before: break-before
-webkit-column-break-inside: break-inside
position-try: position-try-order position-try-fallbacks
text-decoration: text-decoration-line text-decoration-thickness text-decoration-style text-decoration-color
transition: transition-property transition-duration transition-timing-function transition-delay transition-behavior
column-rule: column-rule-width column-rule-style column-rule-color
columns: column-width column-count column-height column-wrap
mask: mask-image -webkit-mask-position-x -webkit-mask-position-y mask-size mask-repeat mask-origin mask-clip mask-composite mask-mode
mask-position: -webkit-mask-position-x -webkit-mask-position-y
text-emphasis: text-emphasis-style text-emphasis-color
-webkit-text-stroke: -webkit-text-stroke-width -webkit-text-stroke-color`

// cssomShortOf are the shorthands that a property is a part of, those with
// most parts first, as the text of a style tries them.
var cssomShortOf = func() map[string][]string {
	m := map[string][]string{}
	for short, parts := range cssomParts {
		if len(parts) > 1 {
			for _, p := range parts {
				m[p] = append(m[p], short)
			}
		}
	}
	for _, l := range m {
		slices.SortFunc(l, func(a, b string) int {
			if d := len(cssomParts[b]) - len(cssomParts[a]); d != 0 {
				return d
			}
			return strings.Compare(a, b)
		})
	}
	return m
}()

// cssomPart is a property and its value. If the value comes from variables in a
// shorthand, it is empty and whole is what of is.
type cssomPart struct{ name, value, of, whole string }

// cssomApart keeps what values were taken apart, as scripts set the same ones
// over and over.
var cssomApart struct {
	sync.Mutex
	m map[[2]string][]cssomPart
}

// cssomTakeApart gives the parts of a shorthand with a value that Chromium
// takes, for reading only. It is nil if name is none, or if its parts can't be told.
func cssomTakeApart(name, v string) []cssomPart {
	names := cssomParts[name]
	if names == nil {
		return nil
	}
	key := [2]string{name, v}
	cssomApart.Lock()
	parts, ok := cssomApart.m[key]
	cssomApart.Unlock()
	if ok {
		return parts
	}
	parts = cssomPartsOf(name, v, names)
	cssomApart.Lock()
	if cssomApart.m == nil || len(cssomApart.m) > 1000 {
		cssomApart.m = map[[2]string][]cssomPart{}
	}
	cssomApart.m[key] = parts
	cssomApart.Unlock()
	return parts
}

func cssomPartsOf(name, v string, names []string) []cssomPart {
	low := strings.ToLower(strings.TrimSpace(v))
	out := make([]cssomPart, 0, len(names))
	if cssomWide[low] {
		for _, n := range names {
			out = append(out, cssomPart{name: n, value: low})
		}
		return out
	}
	if cssomLate(low) || name == "font" && strings.Contains(" caption icon menu message-box small-caption status-bar ", " "+low+" ") {
		for _, n := range names {
			out = append(out, cssomPart{name: n, of: name, whole: v})
		}
		return out
	}
	set := cssomSplitter(name, v)
	if set == nil {
		return nil
	}
	order := names
	if o := cssomOrder[name]; o != nil {
		order = o
	}
	low = " " + low
	switch { // the parser has more than one way
	case name == "font-variant" && (low == " normal" || low == " none"):
		order = []string{"font-variant-ligatures", "font-variant-caps", "font-variant-numeric", "font-variant-east-asian", "font-variant-alternates", "font-variant-position", "font-variant-emoji"}
	case name == "grid" && strings.Contains(low, "auto-flow"):
		order = []string{"grid-template-columns", "grid-template-rows", "grid-template-areas", "grid-auto-flow", "grid-auto-columns", "grid-auto-rows"}
	}
	for _, n := range order {
		p, ok := set[n]
		if !ok {
			return nil
		}
		if p != "initial" {
			if p, ok = cssomValue(n, p); !ok {
				return nil
			}
		}
		out = append(out, cssomPart{name: n, value: p})
	}
	return out
}

// cssomLate reports whether a value is known only when it is computed.
func cssomLate(low string) bool {
	return strings.Contains(low, "var(") || strings.Contains(low, "env(") || strings.Contains(low, "attr(")
}

// cssomOrder is how the parser sets the parts where that is another order.
var cssomOrder = func() map[string][]string {
	m := map[string][]string{
		"font":         strings.Fields("font-style font-variant-caps font-variant-ligatures font-variant-numeric font-variant-east-asian font-variant-alternates font-size-adjust font-language-override font-kerning font-optical-sizing font-feature-settings font-variation-settings font-variant-position font-variant-emoji font-weight font-stretch font-size line-height font-family"),
		"font-variant": strings.Fields("font-variant-ligatures font-variant-numeric font-variant-east-asian font-variant-caps font-variant-alternates font-variant-position font-variant-emoji"),
		"grid":         strings.Fields("grid-template-rows grid-template-columns grid-template-areas grid-auto-flow grid-auto-columns grid-auto-rows"),
		"transition":   strings.Fields("transition-behavior transition-duration transition-timing-function transition-delay transition-property"),
	}
	for _, b := range []string{"border", "border-block", "border-inline"} {
		for _, what := range []string{"-width", "-style", "-color"} {
			sides := []string{"-start", "-end"}
			if b == "border" {
				sides = []string{"-top", "-right", "-bottom", "-left"}
			}
			for _, side := range sides {
				m[b] = append(m[b], b+side+what)
			}
		}
	}
	m["border"] = append(m["border"], cssomParts["border-image"]...)
	return m
}()

// each gives names the values in their order.
func cssomEach(names []string, values ...string) map[string]string {
	if len(names) != len(values) {
		return nil
	}
	m := make(map[string]string, len(names))
	for i, n := range names {
		m[n] = values[i]
	}
	return m
}

// cssomSplitter finds what each part of a shorthand is, not yet written as
// Chromium writes it.
func cssomSplitter(name, v string) map[string]string {
	names := cssomParts[name]
	words := cssomWords(cssomGeneric(v))
	switch name {
	case "margin", "padding", "inset", "scroll-margin", "scroll-padding", "border-width", "border-style", "border-color":
		if s := cssomFour(words); s != nil {
			return cssomEach(names, s...)
		}
	case "border-top", "border-right", "border-bottom", "border-left", "column-rule":
		return cssomAnyOrder(words, names, "medium", "none", "currentcolor")
	case "border-block-start", "border-block-end", "border-inline-start", "border-inline-end", "outline", "list-style", "text-decoration", "text-emphasis", "-webkit-text-stroke":
		if name == "text-decoration" && strings.EqualFold(v, "none") {
			return cssomEach(names, "none", "initial", "initial", "initial")
		}
		if name == "list-style" {
			return cssomList(words, names)
		}
		return cssomAnyOrder(words, names, slices.Repeat([]string{"initial"}, len(names))...)
	case "border", "border-block", "border-inline":
		one := cssomAnyOrder(words, cssomParts["border-top"], "medium", "none", "currentcolor")
		if one == nil {
			return nil
		}
		m := cssomEach(cssomParts["border-image"], "none", "100%", "1", "0", "stretch")
		for _, n := range names {
			if !strings.HasPrefix(n, "border-image") {
				m[n] = one["border-top"+n[strings.LastIndexByte(n, '-'):]]
			}
		}
		return m
	case "place-content", "place-items", "place-self":
		return cssomPlaces(name, words)
	case "contain-intrinsic-size":
		return nil
	case "flex-flow":
		return cssomAnyOrder(words, names, "row", "nowrap")
	case "text-wrap":
		return cssomAnyOrder(words, names, "initial", "initial")
	case "white-space":
		if p, ok := cssomSpaces[strings.ToLower(strings.Join(words, " "))]; ok {
			return cssomEach(names, p[0], p[1])
		}
		return cssomAnyOrder(words, names, "initial", "initial")
	case "text-box":
		switch low := strings.ToLower(v); {
		case low == "normal":
			return cssomEach(names, "none", "auto")
		case len(words) > 0 && strings.HasPrefix(strings.ToLower(words[0]), "trim-"), len(words) > 0 && strings.EqualFold(words[0], "none"):
			edge := "auto"
			if len(words) > 1 {
				edge = strings.Join(words[1:], " ")
			}
			return cssomEach(names, words[0], edge)
		default:
			return cssomEach(names, "trim-both", v)
		}
	case "flex":
		return cssomFlex(words, names)
	case "columns":
		size, height, _ := strings.Cut(strings.Join(words, " "), "/")
		var width, count []string
		for _, w := range cssomWords(size) {
			if _, ok := cssomValue("column-count", w); ok && !strings.EqualFold(w, "auto") {
				count = append(count, w)
			} else if !strings.EqualFold(w, "auto") {
				width = append(width, w)
			}
		}
		if len(width) > 1 || len(count) > 1 {
			return nil
		}
		return cssomEach(names, cssomOr(strings.Join(width, ""), "auto"), cssomOr(strings.Join(count, ""), "auto"), cssomOr(strings.TrimSpace(height), "auto"), "auto")
	case "container":
		of, kind, _ := strings.Cut(strings.Join(words, " "), "/")
		return cssomEach(names, strings.TrimSpace(of), cssomOr(strings.TrimSpace(kind), "normal"))
	case "position-try":
		order := "normal"
		if len(words) > 1 {
			if low := strings.ToLower(words[0]); low == "normal" || strings.HasPrefix(low, "most-") {
				order, words = low, words[1:]
			}
		}
		return cssomEach(names, order, strings.Join(words, " "))
	case "page-break-after", "page-break-before", "page-break-inside", "-webkit-column-break-after", "-webkit-column-break-before", "-webkit-column-break-inside":
		low := strings.ToLower(v)
		if low == "always" {
			low = "page"
			if name[0] == '-' {
				low = "column"
			}
		}
		return cssomEach(names, low)
	case "grid-area", "grid-row", "grid-column":
		lines := cssomSplit(strings.Join(words, " "), '/')
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
		}
		for len(lines) < len(names) {
			from := lines[0]
			if len(lines) >= 2 {
				from = lines[len(lines)-2]
			}
			if !cssomLineName(from) {
				from = "auto"
			}
			lines = append(lines, from)
		}
		return cssomEach(names, lines...)
	case "grid-template", "grid":
		return cssomGrid(name, strings.Join(words, " "))
	case "border-radius":
		x, y, both := strings.Cut(strings.Join(words, " "), "/")
		a := cssomFour(cssomWords(x))
		b := a
		if both {
			b = cssomFour(cssomWords(y))
		}
		if a == nil || b == nil {
			return nil
		}
		var corners []string
		for i := range a {
			corners = append(corners, a[i]+" "+b[i])
		}
		return cssomEach(names, corners...)
	case "border-image":
		return cssomBorderImage(words, names)
	case "font":
		return cssomFont(words, names)
	case "font-variant":
		m := cssomEach(names, "normal", "normal", "normal", "normal", "normal", "normal", "normal")
		if low := strings.ToLower(v); low == "normal" || low == "none" {
			m["font-variant-ligatures"] = low
			return m
		}
		return cssomFill(words, names, m)
	case "font-synthesis":
		m := cssomEach(names, "none", "none", "none")
		for _, w := range words {
			if low := strings.ToLower(w); low != "none" {
				m["font-synthesis-"+low] = "auto"
			}
		}
		return m
	case "offset":
		return cssomOffset(words, names)
	case "animation-range":
		var starts, ends []string
		for _, one := range cssomSplit(strings.Join(words, " "), ',') {
			w := cssomWords(one)
			cut := len(w)
			for i := 1; i < len(w); i++ {
				if _, ok := cssomValue("animation-range-start", strings.Join(w[:i+1], " ")); !ok {
					cut = i
					break
				}
			}
			start, end := strings.Join(w[:cut], " "), strings.Join(w[cut:], " ")
			if end == "" {
				if end = "normal"; cssomWordlike(w[0]) {
					end = w[0]
				}
			}
			starts, ends = append(starts, start), append(ends, end)
		}
		return cssomEach(names, strings.Join(starts, ", "), strings.Join(ends, ", "))
	case "transition", "animation":
		return cssomMotion(name, strings.Join(words, " "))
	case "background-position", "mask-position":
		var xs, ys []string
		for _, one := range cssomSplit(strings.Join(words, " "), ',') {
			x, y, ok := cssomPlace(cssomWords(one))
			if !ok {
				return nil
			}
			xs, ys = append(xs, x), append(ys, y)
		}
		return cssomEach(names, strings.Join(xs, ", "), strings.Join(ys, ", "))
	case "background", "mask":
		return cssomLayers(name, strings.Join(words, " "))
	default: // two of a kind
		if len(words) == 1 {
			words = append(words, words[0])
		}
		return cssomEach(names, words...)
	}
	return nil
}

func cssomOr(v, or string) string {
	if v == "" {
		return or
	}
	return v
}

// cssomFour is top, right, bottom and left of one to four values.
func cssomFour(w []string) []string {
	switch len(w) {
	case 1:
		return []string{w[0], w[0], w[0], w[0]}
	case 2:
		return []string{w[0], w[1], w[0], w[1]}
	case 3:
		return []string{w[0], w[1], w[2], w[1]}
	case 4:
		return w
	}
	return nil
}

// cssomAnyOrder is for shorthands whose parts come in any order: each word goes
// to the first that takes it. Those left out get usual.
func cssomAnyOrder(words, names []string, usual ...string) map[string]string {
	return cssomFill(words, names, cssomEach(names, usual...))
}

func cssomFill(words, names []string, m map[string]string) map[string]string {
	had := map[string]string{}
next:
	for _, w := range words {
		for _, n := range names {
			with := w
			if had[n] != "" {
				with = had[n] + " " + w
			}
			if _, ok := cssomValue(n, with); ok {
				had[n] = with
				continue next
			}
		}
		return nil
	}
	for n, v := range had {
		m[n] = v
	}
	return m
}

func cssomList(words, names []string) map[string]string {
	var rest []string
	none := 0
	for _, w := range words {
		if strings.EqualFold(w, "none") {
			none++
		} else {
			rest = append(rest, w)
		}
	}
	m := cssomEach(names, "initial", "initial", "initial")
	for _, w := range rest {
		switch low := strings.ToLower(w); {
		case m["list-style-position"] == "initial" && (low == "inside" || low == "outside"):
			m["list-style-position"] = w
		case cssomTakes("list-style-type", w):
			m["list-style-type"] = w
		default:
			m["list-style-image"] = w
		}
	}
	for _, n := range []string{"list-style-type", "list-style-image"} { // none is for the first not given
		if none > 0 && m[n] == "initial" {
			m[n] = "none"
			none--
		}
	}
	return m
}

func cssomTakes(name, v string) bool {
	_, ok := cssomValue(name, v)
	return ok
}

// cssomPlaces takes place-content, place-items and place-self apart: values
// may be of two words.
func cssomPlaces(name string, words []string) map[string]string {
	var got []string
	for i := 0; i < len(words); i++ {
		w := strings.ToLower(words[i])
		if w == "legacy" && i == len(words)-1 && i > 0 && len(got) > 1 {
			got[len(got)-1] = "legacy " + got[len(got)-1]
			continue
		}
		if (w == "first" || w == "last" || w == "safe" || w == "unsafe" || w == "legacy") && i+1 < len(words) {
			i++
			w += " " + strings.ToLower(words[i])
		}
		got = append(got, w)
	}
	if len(got) == 1 {
		second := got[0]
		if name == "place-content" && strings.HasSuffix(second, "baseline") {
			second = "start"
		}
		got = append(got, second)
	}
	return cssomEach(cssomParts[name], got...)
}

// cssomSpaces are the values of white-space that have a name: what becomes of
// spaces, and whether lines wrap.
var cssomSpaces = map[string][2]string{
	"normal": {"collapse", "wrap"}, "nowrap": {"collapse", "nowrap"}, "pre": {"preserve", "nowrap"}, "pre-wrap": {"preserve", "wrap"},
	"pre-line": {"preserve-breaks", "wrap"}, "break-spaces": {"break-spaces", "wrap"},
}

func cssomFlex(words, names []string) map[string]string {
	if len(words) == 1 {
		switch strings.ToLower(words[0]) {
		case "none":
			return cssomEach(names, "0", "0", "auto")
		case "auto":
			return cssomEach(names, "1", "1", "auto")
		}
	}
	grow, shrink, basis := "", "", ""
	for i, w := range words {
		switch {
		case grow == "" && cssomTakes("flex-grow", w):
			grow = w
		case grow != "" && shrink == "" && (i == 1 || i == 2 && basis != "") && cssomTakes("flex-shrink", w):
			shrink = w
		case basis == "":
			basis = w
		default:
			return nil
		}
	}
	if grow != "" {
		return cssomEach(names, grow, cssomOr(shrink, "1"), cssomOr(basis, "0%"))
	}
	return cssomEach(names, "1", "1", cssomOr(basis, "0%"))
}

// cssomLineName reports whether a line of a grid is given by its name alone.
func cssomLineName(s string) bool {
	return cssomWordlike(s) && !strings.EqualFold(s, "auto") && !strings.EqualFold(s, "span")
}

// cssomWordlike reports whether s is one identifier.
func cssomWordlike(s string) bool {
	return s != "" && !strings.ContainsAny(s, " (\"") && cssomNumLen(s, 0) == 0 && s[0] != '[' && s[0] != '#'
}

// cssomGrid takes grid and grid-template apart.
func cssomGrid(name, v string) map[string]string {
	names := cssomParts[name]
	sides := cssomSplit(v, '/')
	if len(sides) > 2 {
		return nil
	}
	for i := range sides {
		sides[i] = strings.TrimSpace(sides[i])
	}
	flow, autoRows, autoCols := "row", "auto", "auto"
	out := func(rows, cols, areas string) map[string]string {
		if name == "grid" {
			return cssomEach(names, rows, cols, areas, flow, autoRows, autoCols)
		}
		return cssomEach(names, rows, cols, areas)
	}
	if len(sides) == 1 && strings.EqualFold(v, "none") {
		return out("none", "none", "none")
	}
	if name == "grid" && len(sides) == 2 {
		for i, s := range sides {
			var sizes []string
			auto, dense := false, ""
			for _, w := range cssomWords(s) {
				switch strings.ToLower(w) {
				case "auto-flow":
					auto = true
				case "dense":
					dense = " dense"
				default:
					sizes = append(sizes, w)
				}
			}
			if !auto {
				continue
			}
			size := cssomOr(strings.Join(sizes, " "), "auto")
			if i == 0 {
				flow, autoRows = "row"+dense, size
				return out("none", sides[1], "none")
			}
			flow, autoCols = "column"+dense, size
			return out(sides[0], "none", "none")
		}
	}
	cols := "none"
	if len(sides) == 2 {
		cols = sides[1]
	}
	if !strings.Contains(sides[0], "\"") {
		return out(sides[0], cols, "none")
	}
	// lines of names, each with the names of its edges and its size
	var rows, areas []string
	edge, sized := "", true
	flush := func() {
		if edge = strings.TrimSpace(edge); edge != "" {
			rows = append(rows, "["+edge+"]")
		}
		edge = ""
	}
	for _, w := range cssomWords(sides[0]) {
		switch w[0] {
		case '[':
			if !sized {
				rows, sized = append(rows, "auto"), true
			}
			edge += " " + strings.TrimSpace(strings.Trim(w, "[]"))
		case '"':
			if !sized {
				rows = append(rows, "auto")
			}
			flush()
			areas, sized = append(areas, w), false
		default:
			rows, sized = append(rows, w), true
		}
	}
	if !sized {
		rows = append(rows, "auto")
	}
	flush()
	return out(strings.Join(rows, " "), cols, strings.Join(areas, " "))
}

func cssomBorderImage(words, names []string) map[string]string {
	m := cssomEach(names, "none", "100%", "1", "0", "stretch")
	var source, repeat []string
	var size [3][]string
	at, over := 0, false
	for _, w := range words {
		low := strings.ToLower(w)
		_, number := cssomNumberOrPercent(low)
		switch {
		case low == "/":
			if over || at == 2 {
				return nil
			}
			at++
		case low == "stretch" || low == "repeat" || low == "round" || low == "space":
			repeat, over = append(repeat, low), len(size[0]) > 0
		case number || low == "fill" || at > 0 && !over && (low == "auto" || cssomNumLen(low, 0) > 0):
			if over {
				return nil
			}
			size[at] = append(size[at], low)
		default:
			source, over = append(source, w), len(size[0]) > 0
		}
	}
	for i, n := range []string{"border-image-slice", "border-image-width", "border-image-outset"} {
		if len(size[i]) > 0 {
			m[n] = strings.Join(size[i], " ")
		}
	}
	if len(source) > 0 {
		m["border-image-source"] = strings.Join(source, " ")
	}
	if len(repeat) > 0 {
		m["border-image-repeat"] = strings.Join(repeat, " ")
	}
	return m
}

func cssomFont(words, names []string) map[string]string {
	m := map[string]string{}
	for _, n := range names {
		m[n] = "normal"
	}
	m["font-size-adjust"], m["font-kerning"], m["font-optical-sizing"] = "none", "auto", "auto"
	i := 0
	for ; i < len(words); i++ {
		w := words[i]
		switch low := strings.ToLower(w); {
		case low == "normal":
		case low == "italic" || low == "oblique":
			m["font-style"] = low
			if i+1 < len(words) && low == "oblique" && cssomTakes("font-style", low+" "+words[i+1]) {
				i++
				m["font-style"] += " " + words[i]
			}
		case low == "small-caps":
			m["font-variant-caps"] = low
		case cssomTakes("font-weight", w):
			m["font-weight"] = w
		case cssomWordlike(w) && cssomTakes("font-stretch", w):
			m["font-stretch"] = w
		default:
			size, line, both := cssomCut(w, '/')
			m["font-size"] = size
			if i++; !both && i < len(words) && words[i][0] == '/' {
				line, both = words[i][1:], true
				i++
			}
			if both && line == "" && i < len(words) {
				line = words[i]
				i++
			}
			if both {
				m["line-height"] = line
			}
			m["font-family"] = strings.Join(words[i:], " ")
			return m
		}
	}
	return nil
}

// cssomCut is strings.Cut outside of brackets.
func cssomCut(s string, sep byte) (before, after string, ok bool) {
	if p := cssomSplit(s, sep); len(p) > 1 {
		return p[0], s[len(p[0])+1:], true
	}
	return s, "", false
}

func cssomOffset(words, names []string) map[string]string {
	v, anchor, _ := cssomCut(strings.Join(words, " "), '/')
	m := cssomEach(names, "normal", "none", "0", "auto", cssomOr(strings.TrimSpace(anchor), "auto"))
	words = cssomWords(v)
	path := slices.IndexFunc(words, func(w string) bool {
		return strings.EqualFold(w, "none") || strings.Contains(w, "(") && !cssomTakes("offset-distance", w) || cssomTakes("coord-box", w)
	})
	if path < 0 {
		path = len(words)
	}
	if path > 0 {
		m["offset-position"] = strings.Join(words[:path], " ")
	}
	var where, turn []string
	for _, w := range words[path:] {
		low := strings.ToLower(w)
		_, angle := cssomDimension(low, cssomAngleUnits)
		switch {
		case low == "auto" || low == "reverse" || angle:
			turn = append(turn, w)
		case cssomTakes("offset-distance", w):
			m["offset-distance"] = w
		default:
			where = append(where, w)
		}
	}
	if len(where) > 0 {
		m["offset-path"] = strings.Join(where, " ")
	}
	if len(turn) > 0 {
		m["offset-rotate"] = strings.Join(turn, " ")
	}
	return m
}

// cssomMotion takes the lists of transition and animation apart.
func cssomMotion(name, v string) map[string]string {
	names, usual := strings.Fields("transition-duration transition-timing-function transition-delay transition-behavior transition-property"), []string{"0s", "ease", "0s", "normal", "all"}
	if name == "animation" {
		names, usual = cssomParts[name][:8], []string{"auto", "ease", "0s", "1", "normal", "none", "running", "none"}
	}
	lists := map[string][]string{}
	for _, one := range cssomSplit(v, ',') {
		had := map[string]string{}
	next:
		for _, w := range cssomWords(one) {
			for _, n := range names {
				if had[n] == "" && cssomTakes(n, w) {
					had[n] = w
					continue next
				}
			}
			return nil
		}
		for i, n := range names {
			lists[n] = append(lists[n], cssomOr(had[n], usual[i]))
		}
	}
	m := map[string]string{"animation-timeline": "auto", "animation-range-start": "normal", "animation-range-end": "normal"}
	for n, l := range lists {
		m[n] = strings.Join(l, ", ")
	}
	return m
}

// cssomPlace is where the one to four words of a position are on each axis.
func cssomPlace(w []string) (x, y string, ok bool) {
	is := func(s string, words ...string) bool { return slices.Contains(words, strings.ToLower(s)) }
	switch len(w) {
	case 1:
		if is(w[0], "top", "bottom") {
			return "center", w[0], true
		}
		return w[0], "center", true
	case 2:
		if is(w[0], "top", "bottom") || is(w[1], "left", "right") {
			return w[1], w[0], true
		}
		return w[0], w[1], true
	case 3, 4:
		for i := 0; i < len(w); {
			one := w[i]
			vertical := is(one, "top", "bottom")
			mid := is(one, "center")
			if mid && x == "" && i+1 < len(w) && is(w[i+1], "left", "right") {
				vertical = true // the other axis is said after it
			}
			if i++; i < len(w) && !mid && !is(w[i], "top", "bottom", "left", "right", "center") {
				one += " " + w[i]
				i++
			}
			switch {
			case vertical && y == "" || mid && x != "" && y == "":
				y = one
			case x == "":
				x = one
			default:
				return "", "", false
			}
		}
		if y == "" || x == "" {
			return "", "", false
		}
		if is(x, "center") && is(strings.Fields(y)[0], "left", "right") {
			x, y = y, x
		}
		return x, y, true
	}
	return "", "", false
}

// cssomLayers takes the lists of background and mask apart.
func cssomLayers(name, v string) map[string]string {
	mask := name == "mask"
	pos := "background-position"
	usual := map[string]string{"image": "none", "size": "auto", "repeat": "repeat", "attachment": "scroll", "origin": "padding-box", "clip": "border-box"}
	if mask {
		pos = "-webkit-mask-position"
		usual = map[string]string{"image": "none", "size": "auto", "repeat": "repeat", "origin": "border-box", "clip": "border-box", "composite": "add", "mode": "match-source"}
	}
	lists := map[string][]string{}
	ink := "transparent"
	layers := cssomSplit(v, ',')
	for i, one := range layers {
		had := map[string]string{}
		var place, size []string
		sizes := false
		put := func(what, w string) bool {
			if had[what] != "" {
				return false
			}
			had[what] = w
			return true
		}
		words := cssomWords(strings.ReplaceAll(one, "/", " / "))
		if strings.Contains(one, "(") || strings.Contains(one, "\"") {
			words = cssomWords(one)
		}
		for j := 0; j < len(words); j++ {
			w := words[j]
			low := strings.ToLower(w)
			ok := true
			switch {
			case low == "/":
				sizes = len(place) > 0
				ok = sizes && size == nil
			case sizes && len(size) < 2 && (cssomTakes("background-size", low) && !cssomWide[low]):
				size = append(size, w)
			case low == "none" || strings.HasPrefix(low, "url(") || strings.Contains(low, "gradient(") || strings.Contains(low, "image(") || strings.Contains(low, "image-set(") || strings.HasPrefix(low, "cross-fade("):
				ok = put("image", w)
			case low == "repeat" || low == "no-repeat" || low == "space" || low == "round" || low == "repeat-x" || low == "repeat-y":
				if j+1 < len(words) && cssomTakes("background-repeat", low+" "+words[j+1]) {
					j++
					low += " " + strings.ToLower(words[j])
				}
				ok = put("repeat", low)
			case !mask && (low == "scroll" || low == "fixed" || low == "local"):
				ok = put("attachment", low)
			case strings.HasSuffix(low, "-box") || low == "no-clip" || low == "text" || low == "border" || low == "padding" || low == "content" || low == "border-area":
				switch {
				case had["origin"] == "" && low != "no-clip" && low != "text" && low != "border-area":
					had["origin"] = low
				case low == "text" && had["clip"] == "border-area", low == "border-area" && had["clip"] == "text":
					had["clip"] = "border-area text"
				default:
					ok = put("clip", low)
				}
			case mask && (low == "add" || low == "subtract" || low == "intersect" || low == "exclude"):
				ok = put("composite", low)
			case mask && (low == "alpha" || low == "luminance" || low == "match-source"):
				ok = put("mode", low)
			case !sizes && cssomTakes("background-position-x", low) || cssomTakes("background-position-y", low):
				place = append(place, w)
			default:
				if ok = !mask && i == len(layers)-1 && ink == "transparent" && cssomTakes("background-color", w); ok {
					ink = w
				}
			}
			if !ok {
				return nil
			}
		}
		if had["origin"] != "" && had["clip"] == "" {
			had["clip"] = had["origin"]
		}
		if had["origin"] == "" && strings.HasPrefix(had["clip"], "border-area") {
			had["origin"] = "border-box"
		}
		x, y := "0%", "0%"
		if len(place) > 0 {
			var ok bool
			if x, y, ok = cssomPlace(place); !ok {
				return nil
			}
		}
		had["size"] = strings.Join(size, " ")
		if mask && len(layers) == 1 && had["image"] == "" {
			had["image"] = "initial"
		}
		for what, or := range usual {
			n := name + "-" + what
			lists[n] = append(lists[n], cssomOr(had[what], or))
		}
		lists[pos+"-x"], lists[pos+"-y"] = append(lists[pos+"-x"], x), append(lists[pos+"-y"], y)
	}
	m := map[string]string{}
	for n, l := range lists {
		m[n] = strings.Join(l, ", ")
	}
	if !mask {
		m["background-color"] = ink
	}
	return m
}

// cssomTogether is the shorthand name of its parts, which get gives in
// Chromium's order, or "" if they can't be said in one.
func cssomTogether(name string, parts []cssomPart, late []bool) string {
	names := cssomParts[name]
	if len(parts) != len(names) || len(parts) == 0 {
		return ""
	}
	for _, i := range late {
		if i != late[0] { // some are important
			return ""
		}
	}
	first := parts[0]
	if cssomWide[first.value] || first.of != "" {
		same := true
		for _, p := range parts[1:] {
			same = same && p.value == first.value && p.of == first.of && p.whole == first.whole
		}
		if same {
			if first.of != "" {
				if first.of != name {
					return ""
				}
				return first.whole
			}
			return first.value
		}
	}
	m := make(map[string]string, len(parts))
	for i, p := range parts {
		if p.of != "" || cssomWide[p.value] && (p.value != "initial" || !cssomSaysInitial(name)) || cssomLate(strings.ToLower(p.value)) {
			return ""
		}
		m[names[i]] = p.value
	}
	return cssomWhole(name, names, m)
}

// cssomSaysInitial reports whether a shorthand can leave out parts that are initial.
func cssomSaysInitial(name string) bool {
	switch name {
	case "border", "border-top", "border-right", "border-bottom", "border-left", "border-block-start", "border-block-end", "border-inline-start", "border-inline-end",
		"border-block", "border-inline", "outline", "column-rule", "columns", "grid-column", "grid-row", "grid-area", "list-style", "text-decoration", "text-emphasis",
		"text-wrap", "mask", "-webkit-text-stroke", "white-space":
		return true
	}
	return false
}

// cssomSaid joins values without those that go without saying.
func cssomSaid(names []string, m map[string]string, usual ...string) string {
	var out []string
	for i, n := range names {
		if v := m[n]; v != "initial" && (i >= len(usual) || v != usual[i]) {
			out = append(out, v)
		}
	}
	return strings.Join(out, " ")
}

func cssomWhole(name string, names []string, m map[string]string) string {
	get := func(n string) string { return m[n] }
	switch name {
	case "margin", "padding", "inset", "scroll-margin", "scroll-padding", "border-width", "border-style", "border-color":
		return strings.Join(cssomCollapseBox([]string{m[names[0]], m[names[1]], m[names[2]], m[names[3]]}), " ")
	case "border-top", "border-right", "border-bottom", "border-left":
		return cssomSaid(names, m, "medium", "none", "currentcolor")
	case "column-rule":
		return cssomOr(cssomSaid(names, m, "medium", "none", "currentcolor"), "medium")
	case "border", "border-block", "border-inline":
		if name == "border" && cssomSaid(cssomParts["border-image"], m, "none", "100%", "1", "0", "stretch") != "" {
			return ""
		}
		one := map[string]string{}
		for _, n := range names {
			if strings.HasPrefix(n, "border-image") {
				continue
			}
			what := n[strings.LastIndexByte(n, '-'):]
			if v, ok := one[what]; ok && v != m[n] {
				return ""
			}
			one[what] = m[n]
		}
		return cssomSaid([]string{"-width", "-style", "-color"}, one, "medium", "none", "currentcolor")
	case "border-block-start", "border-block-end", "border-inline-start", "border-inline-end", "outline", "list-style", "text-emphasis", "-webkit-text-stroke", "flex":
		return cssomSaid(names, m)
	case "text-decoration":
		return cssomOr(cssomSaid(names, m, "none", "auto", "solid", "currentcolor"), "none")
	case "flex-flow":
		return cssomOr(cssomSaid(names, m, "row", "nowrap"), "row")
	case "text-wrap":
		return cssomOr(cssomSaid(names, m, "wrap", "auto"), "wrap")
	case "white-space":
		how, wrap := m[names[0]], m[names[1]]
		if how == "initial" {
			how = "collapse"
		}
		if wrap == "initial" {
			wrap = "wrap"
		}
		for word, p := range cssomSpaces {
			if p == [2]string{how, wrap} {
				return word
			}
		}
		return cssomSaid(names, map[string]string{names[0]: how, names[1]: wrap}, "collapse", "wrap")
	case "columns":
		size := cssomOr(cssomSaid(names[:2], m, "auto", "auto"), "auto")
		if h := m["column-height"]; h != "auto" && h != "initial" {
			size += " / " + h
		}
		return size
	case "position-try":
		return cssomSaid(names, m, "normal")
	case "border-image":
		if cssomSaid(names[1:], m, "100%", "1", "0", "stretch") == "" {
			return m[names[0]]
		}
		return m[names[0]] + " " + m[names[1]] + " / " + m[names[2]] + " / " + m[names[3]] + " " + m[names[4]]
	case "page-break-after", "page-break-before", "page-break-inside":
		switch v := m[names[0]]; v {
		case "page":
			return "always"
		case "auto", "left", "right", "avoid":
			return v
		}
		return ""
	case "-webkit-column-break-after", "-webkit-column-break-before", "-webkit-column-break-inside":
		return ""
	case "border-radius":
		var x, y []string
		for _, n := range names {
			a, b, two := cssomCut(m[n], ' ')
			if !two {
				b = a
			}
			x, y = append(x, a), append(y, b)
		}
		out := strings.Join(cssomCollapseBox(slices.Clone(x)), " ")
		if !slices.Equal(x, y) {
			out += " / " + strings.Join(cssomCollapseBox(y), " ")
		}
		return out
	case "font":
		for _, n := range names {
			usual := "normal"
			switch n {
			case "font-style", "font-variant-caps", "font-weight", "font-stretch", "font-size", "line-height", "font-family":
				continue
			case "font-size-adjust":
				usual = "none"
			case "font-kerning", "font-optical-sizing":
				usual = "auto"
			}
			if m[n] != usual {
				return ""
			}
		}
		if caps := m["font-variant-caps"]; caps != "normal" && caps != "small-caps" {
			return ""
		}
		wide := cssomStretch[m["font-stretch"]]
		if wide == "" {
			return ""
		}
		m["font-stretch"] = wide
		out := cssomSaid([]string{"font-style", "font-variant-caps", "font-weight", "font-stretch"}, m, "normal", "normal", "normal", "normal")
		if out != "" {
			out += " "
		}
		out += m["font-size"]
		if line := m["line-height"]; line != "normal" {
			out += " / " + line
		}
		return out + " " + m["font-family"]
	case "font-variant":
		out := cssomSaid(names, m, "normal", "normal", "normal", "normal", "normal", "normal", "normal")
		if m[names[0]] == "none" && out != "none" {
			return ""
		}
		return cssomOr(out, "normal")
	case "font-synthesis":
		var out []string
		for _, n := range names {
			if m[n] == "auto" {
				out = append(out, strings.TrimPrefix(n, "font-synthesis-"))
			}
		}
		return cssomOr(strings.Join(out, " "), "none")
	case "offset":
		zero := func(s string) bool { n := cssomNumLen(s, 0); return n > 0 && strings.Trim(s[:n], "+-0.") == "" }
		far, turn := m["offset-distance"], m["offset-rotate"]
		useFar := !zero(far)
		useTurn := useFar && zero(turn) || turn != "auto" && !zero(turn) && !(strings.HasPrefix(turn, "auto ") && zero(turn[5:]))
		usePath := useTurn || useFar || m["offset-path"] != "none"
		var out []string
		if !usePath || m["offset-position"] != "normal" {
			out = append(out, m["offset-position"])
		}
		if usePath {
			out = append(out, m["offset-path"])
		}
		if useFar {
			out = append(out, far)
		}
		if useTurn {
			out = append(out, turn)
		}
		if a := m["offset-anchor"]; a != "auto" {
			out = append(out, "/", a)
		}
		return strings.Join(out, " ")
	case "animation-range":
		starts, ends := cssomSplit(m[names[0]], ','), cssomSplit(m[names[1]], ',')
		if len(starts) != len(ends) {
			return ""
		}
		for i := range starts {
			start, end := strings.TrimSpace(starts[i]), strings.TrimSpace(ends[i])
			word := "normal"
			if w := strings.Fields(start); cssomWordlike(w[0]) {
				word = w[0]
			}
			if starts[i] = start; end != word && end != word+" 100%" && !(word == "normal" && end == "100%") {
				starts[i] += " " + end
			}
		}
		return strings.Join(starts, ", ")
	case "grid":
		return cssomWholeGrid(m)
	case "grid-template":
		return cssomGridTemplate(m)
	case "background-position", "mask-position":
		return cssomLayered(names, m, func(_, _ int, at func(string) string) string { return cssomPlaceText(at(names[0]), at(names[1])) })
	case "transition":
		return cssomLayered(names, m, func(_, _ int, at func(string) string) string {
			return cssomOr(cssomSaid(names, cssomOf(names, at), "all", "0s", "ease", "0s", "normal"), "all")
		})
	case "animation":
		if m["animation-timeline"] != "auto" || m["animation-range-start"] != "normal" || m["animation-range-end"] != "normal" {
			return ""
		}
		return cssomLayered(names[:8], m, func(_, _ int, at func(string) string) string { return cssomSaid(names[:8], cssomOf(names[:8], at)) })
	case "background", "mask":
		return cssomLayered(names, m, func(i, n int, at func(string) string) string { return cssomLayer(name, i == n-1, at, m) })
	case "place-content", "place-items", "place-self", "gap", "overflow", "overscroll-behavior", "border-spacing":
	default:
		if len(names) != 2 || strings.HasPrefix(name, "grid") || name == "text-box" || name == "container" {
			break
		}
		if m[names[0]] == m[names[1]] {
			return m[names[0]]
		}
		return m[names[0]] + " " + m[names[1]]
	}
	if len(names) == 2 && (strings.HasPrefix(name, "place-") || name == "gap" || strings.HasPrefix(name, "over") || name == "border-spacing") {
		if m[names[0]] == m[names[1]] {
			return m[names[0]]
		}
		return m[names[0]] + " " + m[names[1]]
	}
	v, _ := css.ComputedShorthand(name, get)
	return v
}

func cssomOf(names []string, at func(string) string) map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[n] = at(n)
	}
	return m
}

var cssomStretch = map[string]string{
	"normal": "normal", "100%": "normal", "50%": "ultra-condensed", "62.5%": "extra-condensed", "75%": "condensed", "87.5%": "semi-condensed", "112.5%": "semi-expanded",
	"125%": "expanded", "150%": "extra-expanded", "200%": "ultra-expanded", "ultra-condensed": "ultra-condensed", "extra-condensed": "extra-condensed", "condensed": "condensed",
	"semi-condensed": "semi-condensed", "semi-expanded": "semi-expanded", "expanded": "expanded", "extra-expanded": "extra-expanded", "ultra-expanded": "ultra-expanded",
}

// cssomLayered puts lists together, as many as the longest has. What a shorter
// one has no part for isn't said.
func cssomLayered(names []string, m map[string]string, say func(i, n int, at func(string) string) string) string {
	lists := map[string][]string{}
	n := 1
	for _, name := range names {
		if name != "background-color" {
			lists[name] = cssomSplit(m[name], ',')
			n = max(n, len(lists[name]))
		}
	}
	var out []string
	for i := range n {
		if s := say(i, n, func(name string) string {
			if i < len(lists[name]) {
				return strings.TrimSpace(lists[name][i])
			}
			return "initial"
		}); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, ", ")
}

// cssomPlaceText is a position of its two axes.
func cssomPlaceText(x, y string) string {
	pair := func(s string) bool { return len(cssomWords(s)) == 2 }
	if pair(x) != pair(y) { // the other's edge must be said too
		if !pair(x) && !cssomWordlike(x) {
			x = "left " + x
		}
		if !pair(y) && !cssomWordlike(y) {
			y = "top " + y
		}
	}
	return x + " " + y
}

func cssomLayer(name string, last bool, at func(string) string, m map[string]string) string {
	var out []string
	add := func(v, usual string) {
		if v != usual && v != "initial" {
			out = append(out, v)
		}
	}
	add(at(name+"-image"), "none")
	pos := "background-position"
	if name == "mask" {
		pos = "-webkit-mask-position"
	}
	x, y := at(pos+"-x"), at(pos+"-y")
	placed := x != "initial" && (x != "0%" || y != "0%")
	if placed {
		out = append(out, cssomPlaceText(x, y))
	}
	if size := at(name + "-size"); size != "auto" && size != "initial" {
		if !placed {
			out = append(out, "0% 0%")
		}
		out = append(out, "/", size)
	}
	add(at(name+"-repeat"), "repeat")
	origin, clip := at(name+"-origin"), at(name+"-clip")
	if name == "mask" {
		switch {
		case origin == clip:
			add(origin, "border-box")
		case origin == "border-box" && clip == "no-clip":
			add(clip, "")
		default:
			add(origin+" "+clip, "")
		}
		add(at("mask-composite"), "add")
		add(at("mask-mode"), "match-source")
		return cssomOr(strings.Join(out, " "), "none")
	}
	add(at("background-attachment"), "scroll")
	switch {
	case origin == "padding-box" && clip == "border-box" || origin == "initial":
	case origin == clip || origin == "border-box" && strings.HasPrefix(clip, "border-area"):
		add(clip, "")
	default:
		add(origin+" "+clip, "")
	}
	if last {
		add(m["background-color"], "transparent")
	}
	return cssomOr(strings.Join(out, " "), "none")
}

func cssomGridTemplate(m map[string]string) string {
	rows, cols, areas := m["grid-template-rows"], m["grid-template-columns"], m["grid-template-areas"]
	if areas == "none" {
		if rows == "none" && cols == "none" {
			return "none"
		}
		return rows + " / " + cols
	}
	lines := cssomWords(areas)
	var out []string
	next := 0
	for _, w := range cssomWords(rows) {
		if w[0] == '[' {
			out = append(out, w)
			continue
		}
		if next == len(lines) || strings.HasPrefix(w, "repeat(") {
			return ""
		}
		out = append(out, lines[next])
		if next++; w != "auto" {
			out = append(out, w)
		}
	}
	if next != len(lines) {
		return ""
	}
	if cols != "none" {
		out = append(out, "/", cols)
	}
	return strings.Join(out, " ")
}

func cssomWholeGrid(m map[string]string) string {
	rows, cols, flow := m["grid-template-rows"], m["grid-template-columns"], m["grid-auto-flow"]
	autoRows, autoCols := m["grid-auto-rows"], m["grid-auto-columns"]
	plain := flow == "row" && autoRows == "auto" && autoCols == "auto"
	if plain {
		return cssomGridTemplate(m)
	}
	if m["grid-template-areas"] != "none" || rows != "none" && autoRows != "auto" || cols != "none" && autoCols != "auto" || autoRows != "auto" && autoCols != "auto" ||
		rows != "none" && cols != "none" {
		return ""
	}
	auto := "auto-flow"
	if strings.Contains(flow, "dense") {
		auto += " dense"
	}
	if strings.Contains(flow, "column") {
		if autoCols != "auto" {
			auto += " " + autoCols
		}
		return rows + " / " + auto
	}
	if autoRows != "auto" {
		auto += " " + autoRows
	}
	return auto + " / " + cols
}

// cssomText is the text of a style, with shorthands where they say it all. With
// keep, values that wait for variables stay with their shorthand, also where
// Chromium only says that they are there: that is for the attribute.
func cssomText(decls []cssomDecl, keep bool) string {
	at := make(map[string]int, len(decls))
	for i, d := range decls {
		at[d.name] = i
	}
	var b strings.Builder
	say := func(name, value, prio string) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(name + ": " + value)
		if prio != "" {
			b.WriteString(" !important")
		}
		b.WriteByte(';')
	}
	done, tried := map[string]bool{}, map[string]bool{}
	var late []cssomDecl
next:
	for _, d := range decls {
		if done[d.name] {
			continue
		}
	shorts:
		for _, short := range cssomShortOf[d.name] {
			if tried[short] {
				continue
			}
			tried[short] = true
			names := cssomParts[short]
			parts, prios := make([]cssomPart, len(names)), make([]bool, len(names))
			for i, n := range names {
				j, ok := at[n]
				if !ok || done[n] {
					continue shorts
				}
				parts[i], prios[i] = cssomPart{n, decls[j].value, decls[j].of, decls[j].whole}, decls[j].prio != ""
			}
			if v := cssomTogether(short, parts, prios); v != "" {
				say(short, v, d.prio)
				for _, n := range names {
					done[n] = true
				}
				continue next
			}
		}
		if d.of != "" && keep {
			if s := (cssomDecl{d.of, d.whole, d.prio, "", "", ""}); !slices.Contains(late, s) {
				late = append(late, s)
			}
			continue
		}
		say(d.name, d.value, d.prio)
	}
	if len(late) == 0 {
		return b.String()
	}
	// what was set of them since has to come after them
	slices.SortStableFunc(late, func(a, b cssomDecl) int { return len(cssomParts[b.name]) - len(cssomParts[a.name]) })
	rest := b.String()
	b.Reset()
	for _, d := range late {
		say(d.name, d.value, d.prio)
	}
	if rest != "" {
		b.WriteString(" " + rest)
	}
	return b.String()
}

// cssomLengths are properties of lengths whose values have no more to them than
// that a zero is one, too.
const cssomLengths = ` border-top-width border-right-width border-bottom-width border-left-width border-block-start-width border-block-end-width border-inline-start-width border-inline-end-width
 border-width border-block-width border-inline-width border-block border-inline border-top border-right border-bottom border-left border-block-start border-block-end border-inline-start border-inline-end border
 outline outline-width outline-offset column-rule column-rule-width column-width text-decoration text-decoration-thickness text-underline-offset flex-basis border-spacing
 -webkit-border-horizontal-spacing -webkit-border-vertical-spacing background-position background-position-x background-position-y background-size mask-position mask-size
 -webkit-mask-position-x -webkit-mask-position-y object-position transform-origin perspective-origin offset-distance offset-position offset-anchor
 letter-spacing word-spacing text-indent font-size vertical-align shape-margin -webkit-text-stroke-width
 scroll-margin scroll-margin-block scroll-margin-inline scroll-margin-top scroll-margin-right scroll-margin-bottom scroll-margin-left scroll-margin-block-start scroll-margin-block-end scroll-margin-inline-start scroll-margin-inline-end
 scroll-padding scroll-padding-block scroll-padding-inline scroll-padding-top scroll-padding-right scroll-padding-bottom scroll-padding-left scroll-padding-block-start scroll-padding-block-end scroll-padding-inline-start scroll-padding-inline-end
 grid-template-rows grid-template-columns grid-auto-rows grid-auto-columns
 border-top-left-radius border-top-right-radius border-bottom-right-radius border-bottom-left-radius border-start-start-radius border-start-end-radius border-end-start-radius border-end-end-radius border-radius `

var cssomIsLength = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(cssomLengths) {
		m[n] = true
	}
	return m
}()

// cssomZeros writes the zeros of a value of lengths as such.
func cssomZeros(v string) string {
	if !strings.Contains(v, "0") && !strings.Contains(v, "calc(") {
		return v
	}
	words := cssomWords(v)
	for i, w := range words {
		words[i] = cssomSum(w)
		w, comma := strings.CutSuffix(w, ",")
		if n := cssomNumLen(w, 0); n > 0 && n == len(w) && strings.Trim(w, "+-0.") == "" {
			if words[i] = "0px"; comma {
				words[i] += ","
			}
		}
	}
	return strings.Join(words, " ")
}

// cssomRadius is the radius of a corner: a second one that is the same isn't said.
func cssomRadius(v string) (string, bool) {
	w := cssomWords(cssomZeros(cssomGeneric(v)))
	if len(w) == 2 && w[0] == w[1] {
		w = w[:1]
	}
	return strings.Join(w, " "), len(w) == 1 || len(w) == 2
}

// cssomInOrder writes words in the order that all has them, whatever theirs was.
func cssomInOrder(all ...string) cssomChecker {
	return func(v string) (string, bool) {
		words := strings.Fields(strings.ToLower(v))
		var out []string
		for _, a := range all {
			if slices.Contains(words, a) {
				out = append(out, a)
			}
		}
		return strings.Join(out, " "), len(out) == len(words) && len(out) > 0
	}
}

// cssomLine is a line of a grid: span, the number, the name.
func cssomLine(v string) (string, bool) {
	if strings.EqualFold(v, "auto") {
		return "auto", true
	}
	var span, number, name string
	for _, w := range cssomWords(v) {
		switch {
		case strings.EqualFold(w, "span"):
			span = "span"
		case cssomTakes("order", w):
			number, _ = cssomValue("order", w)
		default:
			name = w
		}
	}
	if span != "" && number == "1" && name != "" {
		number = ""
	}
	return strings.Join(strings.Fields(span+" "+number+" "+name), " "), true
}

// cssomPosition writes a position with both axes, the horizontal one first.
func cssomPosition(v string) (string, bool) {
	if low := strings.ToLower(v); low == "auto" || low == "normal" {
		return low, true
	}
	x, y, ok := cssomPlace(cssomWords(cssomZeros(cssomGeneric(v))))
	return cssomPlaceText(x, y), ok
}

// cssomSlice is border-image-slice: the numbers, as few as will do, then fill.
func cssomSlice(v string) (string, bool) {
	words := strings.Fields(strings.ToLower(cssomGeneric(v)))
	n := len(words)
	words = slices.DeleteFunc(words, func(w string) bool { return w == "fill" })
	filled := len(words) < n
	words = cssomCollapseBox(words)
	if filled {
		words = append(words, "fill")
	}
	return strings.Join(words, " "), true
}

// cssomRange is animation-range-start or -end, where a name's usual place
// goes without saying.
func cssomRange(name string, usual string) cssomChecker {
	return func(v string) (string, bool) {
		v, ok := css.TimelineValue(name, v)
		if !ok {
			return "", false
		}
		all := cssomSplit(v, ',')
		for i, one := range all {
			w := cssomWords(one)
			if len(w) == 2 {
				if p := strings.TrimSuffix(w[1], ")"); w[1] == usual || p != w[1] && strings.HasPrefix(p, "calc(") && strings.TrimPrefix(cssomSum(w[1]), "calc(") == usual+")" {
					w = w[:1]
				}
			}
			all[i] = strings.Join(w, " ")
		}
		return strings.Join(all, ", "), true
	}
}

// cssomSum writes a calc() that is no more than a sum as Chromium does: what
// has one unit in one, percentages first and then by the names of the units.
func cssomSum(v string) string {
	low := strings.ToLower(v)
	if !strings.HasPrefix(low, "calc(") || strings.IndexByte(low, ')') != len(low)-1 || strings.Count(low, "(") != 1 {
		return v
	}
	f := strings.Fields(low[5 : len(low)-1])
	sums := map[string]float64{}
	var units []string
	sign := 1.0
	for i, w := range f {
		if i%2 == 1 {
			switch w {
			case "+":
				sign = 1
			case "-":
				sign = -1
			default:
				return v
			}
			continue
		}
		n := cssomNumLen(w, 0)
		if n == 0 {
			return v
		}
		x, err := strconv.ParseFloat(w[:n], 64)
		unit := w[n:]
		if err != nil || unit != "%" && !cssomLengthUnits[unit] {
			return v
		}
		if _, ok := sums[unit]; !ok {
			units = append(units, unit)
		}
		sums[unit] += sign * x
	}
	if len(f)%2 == 0 {
		return v
	}
	slices.Sort(units) // % is before the letters
	var b strings.Builder
	b.WriteString("calc(")
	for i, u := range units {
		x := sums[u]
		if i > 0 {
			if x < 0 {
				b.WriteString(" - ")
				x = -x
			} else {
				b.WriteString(" + ")
			}
		}
		b.WriteString(cssomFormatNumber(x) + u)
	}
	return b.String() + ")"
}

// cssomTracks writes the sizes of a grid's rows or columns: without empty lists
// of names, and with the units of zeros.
func cssomTracks(v string) (string, bool) {
	var out []string
	for _, w := range cssomWords(cssomZeros(cssomGeneric(v))) {
		if w[0] == '[' && strings.Trim(w, "[] ") == "" {
			continue
		}
		if at := strings.IndexByte(w, '('); at > 0 && (strings.HasPrefix(w, "minmax(") || strings.HasPrefix(w, "fit-content(")) {
			args := cssomSplit(w[at+1:len(w)-1], ',')
			for i, a := range args {
				args[i] = cssomZeros(strings.TrimSpace(a))
			}
			w = w[:at+1] + strings.Join(args, ", ") + ")"
		}
		out = append(out, w)
	}
	return strings.Join(out, " "), len(out) > 0
}
