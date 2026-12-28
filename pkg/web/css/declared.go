package css

import (
	_ "embed"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/dom"
)

// Many properties change nothing that Gomium draws, and of others a Style
// holds only what drawing needs. Scripts can read all of them, which they do
// rarely, so the declaration that counts is looked for when one asks.

//go:embed computed_props.txt
var computedPropsText string

// computedProp is a property that getComputedStyle lists.
type computedProp struct {
	initial   string
	inherited bool
}

var (
	computedNames []string
	computedProps = map[string]computedProp{}
)

func init() {
	for line := range strings.Lines(computedPropsText) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) != 3 {
			continue
		}
		computedNames = append(computedNames, f[0])
		computedProps[f[0]] = computedProp{f[2], f[1] == "i"}
	}
	computedProps["page"] = computedProp{"auto", false} // answered, but not listed
}

// ComputedNames are the properties that getComputedStyle lists, in order.
func ComputedNames() []string { return computedNames }

// ValueText checks a value of a property and writes it as Chromium does.
// Package js sets it once, before any page is open.
var ValueText func(prop, val string) (string, bool)

// written are the properties that are answered as they were declared,
// although a Style knows something of them.
var written = map[string]bool{
	"align-items": true, "justify-items": true, "align-self": true, "justify-self": true, "isolation": true, "aspect-ratio": true, "font-family": true,
	"animation-timing-function": true, "animation-iteration-count": true, "animation-direction": true,
	"animation-fill-mode": true, "animation-play-state": true, "transition-timing-function": true, "-webkit-line-clamp": true,
	"transition-property": true, "transition-duration": true, "transition-delay": true, "animation-name": true, "animation-duration": true, "animation-delay": true,
	"justify-content": true, "align-content": true, "text-decoration-thickness": true, "text-decoration-style": true,
}

// vague are the values of properties for which a Style says the same as for
// others ("*" for all of them): the declaration counts if one of the words is
// in it.
// ofFont are the properties whose percentages a Style has in pixels.
var ofFont = map[string]bool{"letter-spacing": true, "word-spacing": true}

var vague = map[string]struct{ said, words string }{
	"white-space":           {"pre-wrap", "break-spaces"},
	"float":                 {"left right", "inline-start inline-end"},
	"min-width":             {"auto", "min-content max-content fit-content stretch"},
	"min-height":            {"auto", "min-content max-content fit-content stretch"},
	"max-width":             {"none", "min-content max-content fit-content stretch"},
	"max-height":            {"none", "min-content max-content fit-content stretch"},
	"word-break":            {"normal", "auto-phrase"},
	"flex-basis":            {"max-content", "content"},
	"background-repeat":     {"*", "round space ,"},
	"mask-repeat":           {"*", "round space ,"},
	"background-clip":       {"*", "border-area text"},
	"mask-clip":             {"*", "no-clip"},
	"font-style":            {"italic normal", "oblique"},
	"list-style-type":       {"disc", "symbols("},
	"filter":                {"none", "url("},
	"backdrop-filter":       {"none", "url("},
	"text-overflow":         {"clip", "\" '"},
	"background-attachment": {"scroll", "local"},
	"clear":                 {"left right", "inline-start inline-end"},
	"container-type":        {"normal", "scroll-state anchored"},
	"font-variant-caps":     {"normal", "all-petite-caps petite-caps titling-caps unicase"},
	"text-decoration-line":  {"*", "blink grammar-error spelling-error"},
	"display":               {"inline block list-item", "ruby list-item"},
	"text-transform":        {"none", "math-auto"},
	"flex-wrap":             {"wrap", "balance"},
}

func hasWord(words, w string) bool { return w != "" && slices.Contains(strings.Fields(words), w) }

// restSides are shorthands of properties that no Style has, with their longhands.
var restSides = map[string][]string{
	"scroll-margin":         {"scroll-margin-top", "scroll-margin-right", "scroll-margin-bottom", "scroll-margin-left"},
	"scroll-padding":        {"scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left"},
	"scroll-margin-block":   {"scroll-margin-top", "scroll-margin-bottom"},
	"scroll-margin-inline":  {"scroll-margin-left", "scroll-margin-right"},
	"scroll-padding-block":  {"scroll-padding-top", "scroll-padding-bottom"},
	"scroll-padding-inline": {"scroll-padding-left", "scroll-padding-right"},
	"overscroll-behavior":   {"overscroll-behavior-x", "overscroll-behavior-y"},
}

// restLines are shorthands of a width, a style and a color in any order.
var restLines = map[string][3]string{
	"column-rule":         {"column-rule-width", "column-rule-style", "column-rule-color"},
	"row-rule":            {"row-rule-width", "row-rule-style", "row-rule-color"},
	"-webkit-text-stroke": {"-webkit-text-stroke-width", "", "-webkit-text-stroke-color"},
	"text-emphasis":       {"", "text-emphasis-style", "text-emphasis-color"},
}

// restNames are older names of such properties.
var restNames = map[string]string{
	"page-break-after": "break-after", "page-break-before": "break-before", "page-break-inside": "break-inside",
	"-webkit-column-break-inside": "break-inside", "-webkit-column-break-after": "break-after", "-webkit-column-break-before": "break-before",
	"color-adjust": "print-color-adjust", "-epub-writing-mode": "writing-mode",
}

// keepRest puts a declaration that no Style has a place for into out.
func keepRest(prop, val string, imp bool, order int, out *[]Decl) {
	if _, ok := propByName[prop]; ok && restSides[prop] == nil && prop != "text-box" {
		return // it is among the others, as most are
	}
	add := func(name, v string) {
		*out = append(*out, Decl{Prop: name, Value: v, Important: imp, Order: order})
	}
	if prop == "all" {
		if parseWide(val) != notWide {
			add(prop, val)
		}
		return
	}
	if parts := partsOfRest(prop, val); parts != nil {
		for name, v := range parts {
			add(name, v)
		}
		return
	}
	if names, ok := restLines[prop]; ok {
		part := lineParts(val)
		if wide := parseWide(val); wide != notWide || strings.Contains(val, "var(") {
			part = [3]string{val, val, val}
		}
		for i, name := range names {
			if name != "" {
				add(name, part[i])
			}
		}
		return
	}
	if prop == "font-synthesis" {
		for _, name := range [...]string{"weight", "style", "small-caps"} {
			v := "none"
			if parseWide(val) != notWide || strings.Contains(val, "var(") {
				v = val
			} else if hasWord(strings.ToLower(val), name) {
				v = "auto"
			}
			add(prop+"-"+name, v)
		}
		return
	}
	if prop == "text-box" {
		trim, edge := "trim-both", ""
		for _, w := range strings.Fields(strings.ToLower(val)) {
			switch w {
			case "none", "trim-start", "trim-end", "trim-both":
				trim = w
			case "normal":
				trim, edge = "none", ""
			default:
				edge = said(edge, w)
			}
		}
		if edge = or(edge, "auto"); parseWide(val) != notWide || strings.Contains(val, "var(") {
			trim, edge = val, val
		}
		add("text-box-trim", trim)
		add("text-box-edge", edge)
		return
	}
	if prop == "offset" {
		part := map[string]string{"offset-path": "none", "offset-distance": "0px", "offset-rotate": "auto", "offset-position": "normal", "offset-anchor": "auto"}
		if parseWide(val) != notWide || strings.Contains(val, "var(") {
			for name := range part {
				part[name] = val
			}
		} else {
			offsetParts(val, part)
		}
		for name, v := range part {
			add(name, v)
		}
		return
	}
	whole := parseWide(val) != notWide || strings.Contains(val, "var(")
	switch prop {
	case "list-style":
		v := "none"
		for _, w := range tokenize(val) {
			if strings.HasSuffix(w, ")") && !strings.HasPrefix(strings.ToLower(w), "symbols(") {
				v = w
			}
		}
		if whole {
			v = val
		}
		add("list-style-image", v)
		return
	case "position-try":
		first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(val)), " ")
		if !strings.HasPrefix(first, "most-") {
			first = "normal"
		}
		if whole {
			first = val
		}
		add("position-try-order", first)
		return
	case "columns":
		_, height, _ := strings.Cut(val, "/")
		if height = or(strings.TrimSpace(height), "auto"); whole {
			height = val
		}
		add("column-height", height)
		return
	case "font-variant":
		part := map[string]string{"alternates": "", "east-asian": "", "position": "", "emoji": ""}
		for _, w := range tokenize(val) {
			switch low := strings.ToLower(w); {
			case whole:
			case low == "sub" || low == "super":
				part["position"] = low
			case low == "text" || low == "emoji" || low == "unicode":
				part["emoji"] = low
			case strings.HasSuffix(low, ")") || low == "historical-forms":
				part["alternates"] = said(part["alternates"], w)
			case strings.HasPrefix(low, "jis") || low == "simplified" || low == "traditional" || low == "full-width" || low == "proportional-width" || low == "ruby":
				part["east-asian"] = said(part["east-asian"], low)
			}
		}
		for name, v := range part {
			if v = or(v, "normal"); whole {
				v = val
			}
			add("font-variant-"+name, v)
		}
		return
	}
	if names := restSides[prop]; names != nil {
		v := tokenize(val)
		if len(v) == 0 || len(v) > len(names) {
			return
		}
		for i, name := range names {
			switch {
			case i < len(v):
				add(name, v[i])
			case i == 3 && len(v) > 1:
				add(name, v[1])
			default:
				add(name, v[0])
			}
		}
		return
	}
	if name := restNames[prop]; name != "" {
		if prop = name; strings.HasPrefix(name, "break-") && strings.EqualFold(val, "always") {
			val = "page"
		}
	}
	if one, two, ok := physical(prop, false); ok && two == "" {
		prop = one
	}
	if _, ok := computedProps[prop]; !ok {
		prop = strings.TrimPrefix(prop, "-webkit-")
	}
	if _, ok := computedProps[prop]; !ok {
		return
	}
	if _, ok := propByName[prop]; ok {
		return // it is among the others
	}
	add(prop, val)
}

// lineParts are the width, the style and the color in a value of restLines.
func lineParts(val string) [3]string {
	part := [3]string{"initial", "initial", "initial"}
	for _, w := range tokenize(val) {
		at := 1
		if _, _, ok := ParseColor(w); ok || strings.EqualFold(w, "currentcolor") {
			at = 2
		} else if _, ok := parseLen(w); ok || strings.EqualFold(w, "thin") || strings.EqualFold(w, "medium") || strings.EqualFold(w, "thick") {
			at = 0
		}
		if part[at] == "initial" {
			part[at] = w
		} else {
			part[at] += " " + w
		}
	}
	return part
}

// ofLine is the part of val that is prop's, if val is of a shorthand.
func ofLine(prop, val string) string {
	for short, names := range restLines {
		for i, name := range names {
			if name == prop && strings.HasPrefix(prop, short) {
				return lineParts(val)[i]
			}
		}
	}
	return val
}

// parseRule is parseDecls for a rule: rest is what no Style has a place for.
func parseRule(s string, order *int) (decls, rest []Decl) {
	decls = parseDeclsRest(s, order, &rest, false)
	return decls, rest
}

func parseRuleOf(s string, order *int, own bool) (decls, rest []Decl) {
	decls = parseDeclsRest(s, order, &rest, own)
	return decls, rest
}

// declared is where a property is declared.
type declared struct {
	r *Rule
	d *Decl
}

// declIndex files the declarations that otherwise nothing looks for.
func (rs *RuleSet) declIndex() map[string][]declared {
	if rs.declared != nil {
		return rs.declared
	}
	m := map[string][]declared{}
	for i := range len(rs.ua) + len(rs.rules) {
		var r *Rule
		if i < len(rs.ua) {
			r = &rs.ua[i]
		} else {
			r = &rs.rules[i-len(rs.ua)]
		}
		if r.prop != "" || r.frames != nil || r.count != nil || r.try != "" {
			continue
		}
		for j := range r.Rest {
			m[r.Rest[j].Prop] = append(m[r.Rest[j].Prop], declared{r, &r.Rest[j]})
		}
		for j := range r.Decls {
			d := &r.Decls[j]
			if id, ok := propByName[d.Prop]; ok && (written[d.Prop] || ofFont[d.Prop] || vague[d.Prop].said != "" || unanswered()[id] || id == propDecorationColor) {
				m[d.Prop] = append(m[d.Prop], declared{r, d})
			}
		}
	}
	rs.declared = m
	return m
}

// unanswered are the properties that Style.Computed knows nothing of.
var unanswered = sync.OnceValue(func() map[propID]bool {
	m := map[propID]bool{}
	st := Initial()
	for name, id := range propByName {
		if _, ok := computedProps[name]; ok && st.Computed(name, nil) == "" {
			m[id] = true
		}
	}
	return m
})

// of is the styler with the rules of the tree that n is in.
func (s *Styler) of(n *dom.Node) *Styler {
	host := n.Root().ShadowHost
	if host == nil {
		return s
	}
	in := s.of(host)
	if in == nil {
		return nil
	}
	if rec := in.rec(host); rec != nil {
		return rec.shadow
	}
	return nil
}

// declaredValue is the value of the declaration of prop that counts for n, or
// for its pseudo-element part.
func (s *Styler) declaredValue(n *dom.Node, part, prop string) (val, whole string, found bool) {
	var best winner
	try := func(d *Decl, origin Origin, spec [3]int, order int, place, near uint16) {
		rank := origin.rank(d.Important)
		if d.Important && spec[0] != 0xffff {
			place = unlayered - place
		}
		key := cascadeKey(rank<<12|int(place), spec)
		if found && !best.beatenBy(key, near, order) {
			return
		}
		if !strings.Contains(d.Value, "var(") {
			d = &Decl{Prop: d.Prop, Value: plainMath(prop, d.Value), Important: d.Important}
		}
		if ValueText != nil && d.Prop != "all" && !strings.Contains(d.Value, "var(") {
			if _, ok := ValueText(prop, d.Value); !ok {
				return
			}
		}
		best, whole, found = winner{key: key, near: near, order: order, val: d.Value}, "", true
		if d.parsed != nil {
			whole = d.parsed.whole
		}
	}
	if of := s.of(n); of != nil {
		index := of.rs.declIndex()
		at, all := index[prop], index["all"]
		if len(all) > 0 {
			at = slices.Concat(at, all)
		}
		for _, at := range at {
			r := at.r
			if r.Sel.PseudoElem != part && !(r.Sel.PseudoElem == litAny && strings.HasPrefix(part, litAny)) || len(r.Sel.Parts) == 0 || r.Media != "" && !s.on.Matches(r.Media) || len(r.In) > 0 && !matchContained(&crule{r: r, in: r.In}, n) || r.starts && !s.starting(n, part) {
				continue
			}
			near, ok := r.matchesIn(nil, of.places, n, nil)
			if !ok {
				continue
			}
			place := r.place
			if r.Layer == "" {
				place = unlayered
			}
			try(at.d, r.Origin, r.Spec, r.base+at.d.Order, place, near)
		}
	}
	if part == "" {
		hints(n, func(name, val string) {
			if name == prop {
				try(&Decl{Value: val}, OriginAuthor, [3]int{}, -1, 0, 0)
			}
		})
		if v := svgLength(n, prop); v != "" {
			try(&Decl{Value: v}, OriginAuthor, [3]int{}, -1, 0, 0)
		}
		if inline := s.on.inline(n); inline != "" {
			order := 0
			decls, rest := parseRule(inline, &order)
			for _, list := range [2][]Decl{decls, rest} {
				for i := range list {
					if list[i].Prop == prop || list[i].Prop == "all" && prop != "direction" && prop != "unicode-bidi" {
						try(&list[i], OriginAuthor, [3]int{0xffff, 0, 0}, list[i].Order, unlayered, 0)
					}
				}
			}
		}
	}
	return best.val, whole, found
}

// svgProps are attributes of svg elements that are properties too.
var svgProps = map[string]bool{
	"x": true, "y": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true, "text-anchor": true, "dominant-baseline": true,
	"alignment-baseline": true, "baseline-shift": true, "clip-path": true, "clip-rule": true, "color-interpolation": true,
	"color-interpolation-filters": true, "color-rendering": true, "cursor": true, "flood-color": true, "flood-opacity": true,
	"image-rendering": true, "lighting-color": true, "marker-end": true, "marker-mid": true, "marker-start": true, "mask-type": true,
	"paint-order": true, "shape-rendering": true, "stop-color": true, "stop-opacity": true, "text-rendering": true, "vector-effect": true,
}

// svgLength is the value of prop that an attribute of an svg element gives.
func svgLength(n *dom.Node, prop string) string {
	if prop == "d" && n.NS != "" && n.Tag == "path" {
		if v := strings.TrimSpace(n.Get("d")); v != "" && !strings.Contains(v, `"`) {
			if t, ok := pathText("\"" + v + "\""); ok {
				return absolutePath(t)
			}
		}
		return ""
	}
	if n.NS == "" || !svgProps[prop] {
		return ""
	}
	v := strings.TrimSpace(n.Get(prop))
	switch prop {
	case "x", "y", "cx", "cy", "r", "rx", "ry":
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			v += "px"
		}
	}
	return v
}

// positionWords is a position without words, as in 0% 50% for left.
func positionWords(v string) string {
	at := topFields(v)
	if len(at) == 1 {
		at = append(at, "center")
	}
	if len(at) != 2 {
		return v
	}
	if at[0] == "top" || at[0] == "bottom" || at[1] == "left" || at[1] == "right" {
		at[0], at[1] = at[1], at[0]
	}
	for i, w := range at {
		switch w {
		case "left", "top":
			at[i] = "0%"
		case "center":
			at[i] = "50%"
		case "right", "bottom":
			at[i] = "100%"
		}
	}
	return at[0] + " " + at[1]
}

// Computed is the value getComputedStyle gives for a property of n, or of its
// pseudo-element part ("before" and so on), whose style is st. It is "" for a
// property that Chromium doesn't know.
func (s *Styler) Computed(n *dom.Node, part string, st *Style, prop string, used *Used) string {
	prop = strings.ToLower(prop)
	if strings.HasPrefix(prop, "--") {
		return st.Computed(prop, used)
	}
	if _, ok := computedProps[prop]; !ok {
		if name := restNames[prop]; name != "" {
			prop = name
		} else if name := aliases[prop]; name != "" {
			prop = name
		} else if prop != "css-float" && ValueText != nil {
			if _, ok := ValueText(prop, "inherit"); !ok {
				return ""
			}
		}
	}
	if v, ok := st.forcedText(prop); ok {
		return v
	}
	if one, two, ok := physical(prop, st.RTL); ok {
		v := s.Computed(n, part, st, one, used)
		if two != "" {
			if w := s.Computed(n, part, st, two, used); w != v {
				v += " " + w
			}
		}
		return v
	}
	if !written[prop] || strings.HasPrefix(prop, "animation-") && strings.Contains(st.Motion.computed(prop), "auto") {
		if v := st.Computed(prop, used); v != "" {
			if prop == "text-decoration-color" && !st.Decoration.HasColor {
				return s.wrote(n, part, st, prop, computedProps[prop])
			}
			if of := vague[prop]; of.said == "*" || hasWord(of.said, v) {
				w := s.wrote(n, part, st, prop, computedProps[prop])
				for word := range strings.FieldsSeq(of.words) {
					if strings.Contains(w, word) {
						return w
					}
				}
			}
			if ofFont[prop] {
				if w := s.wrote(n, part, st, prop, computedProps[prop]); strings.Contains(w, "%") {
					return w
				}
			}
			if prop == "content" && strings.Contains(v, "attr(") {
				return contentValue(st.ContentParts, n.Get)
			}
			if one := computedProps[prop].initial; strings.HasPrefix(prop, "animation-") && strings.Trim(strings.ReplaceAll(v, one, ""), ", ") == "" {
				return one
			}
			return v
		}
	}
	switch prop {
	case "-webkit-writing-mode", "-webkit-text-orientation":
		name := strings.TrimPrefix(prop, "-webkit-")
		if v := s.wrote(n, part, st, name, computedProps[name]); v != computedProps[name].initial {
			return v
		}
	case "-webkit-ruby-position":
		if v := s.wrote(n, part, st, "ruby-position", computedProps["ruby-position"]); v == "under" {
			return "after"
		}
	}
	info, ok := computedProps[prop]
	if !ok {
		return ""
	}
	if prop == "-webkit-locale" {
		for at := n; at != nil; at = at.Up() {
			if l := at.Get("lang"); at.HasAttr("lang") {
				if l == "" {
					break
				}
				return strconv.Quote(l)
			}
		}
		return "auto"
	}
	if prop == "-webkit-text-decorations-in-effect" {
		for at := n; at != nil; at = at.Up() {
			own := s.Styles[at]
			if own != nil && own.Decoration.Lines != 0 {
				return decorationText(own.Decoration.Lines)
			}
			if own != nil && own.undecorated(at) {
				break
			}
		}
	}
	v := s.wrote(n, part, st, prop, info)
	if prop == "aspect-ratio" && v == info.initial && part == "" {
		if _, _, said := s.declaredValue(n, part, prop); !said {
			if h := ratioHint(n); h != "" {
				return h
			}
		}
	}
	if prop == "transition-behavior" && v == info.initial {
		if _, _, said := s.declaredValue(n, part, prop); said { // the shorthand says it for each
			v += strings.Repeat(", "+v, strings.Count(s.Computed(n, part, st, "transition-property", nil), ","))
		}
	}
	if prop == "perspective-origin" && used != nil {
		x, y := positionIn(v, used.W, used.H)
		return cssPx(x) + " " + cssPx(y)
	}
	return v
}

// wrote is the computed value of a property from its declarations.
func (s *Styler) wrote(n *dom.Node, part string, st *Style, prop string, info computedProp) string {
	own := st
	if name, ok := litPart(part); ok {
		part = name
	}
	lit := isLit(part) || part == "selection"
	if lit && !litApplies(prop) { // it is that of the element
		if !info.inherited {
			return st.initialOf(info)
		}
		lit, part = false, ""
	}
	next := func(at *dom.Node) (*dom.Node, string) {
		if lit { // it inherits from the highlight of the element around it
			return above(at, ""), part
		}
		return above(at, part), ""
	}
	for at := n; at != nil; {
		var v, whole string
		var found bool
		if at == n && seldom[prop] && own.seldom != nil {
			v, found = own.declares(prop) // which holds for a style that is no more, too
		}
		if !found {
			v, whole, found = s.declaredValue(at, part, prop)
		}
		shown := own
		if at != n {
			shown = s.Styles[at]
		}
		if moved, ok := shown.animatedValue(prop); ok {
			v, whole, found = moved, "", true
		}
		if at != n || part != "" {
			if own := s.Styles[at]; own != nil && (part == "" || lit) {
				st = own
			}
		}
		wide := notWide
		if found {
			asked := strings.Contains(v, "var(")
			if v = resolveVars(v, st.Vars, 0); strings.TrimSpace(v) == "" {
				wide = wideUnset
			} else {
				if asked {
					v = ofLine(prop, v)
					if d := partOf(whole, v, propByName[prop]); whole != "" && parseWide(v) == notWide {
						if v = "unset"; d != nil {
							v = d.Value
						}
					}
				}
				if wide = parseWide(v); wide == notWide {
					v = s.lengths(v, st, at)
				}
			}
		}
		switch {
		case found && wide == notWide:
			if in, ok := strings.CutPrefix(strings.TrimSpace(v), "path("); ok && prop == "d" {
				if t, ok := pathText(strings.TrimSuffix(in, ")")); ok {
					return absolutePath(t)
				}
			}
			if v, ok := st.valueOf(prop, v); ok {
				return v
			}
		case found && wide == wideInitial:
			return st.initialOf(info)
		case found && wide == wideInherit:
			at, part = next(at)
			continue
		}
		if !info.inherited && !lit {
			return st.initialOf(info)
		}
		at, part = next(at)
	}
	return own.initialOf(info)
}

// lengths is v, a value of at whose style is st, with the lengths that depend
// on fonts in pixels, and a sum added up.
func (s *Styler) lengths(v string, st *Style, at *dom.Node) string {
	if strings.IndexFunc(v, func(r rune) bool { return r >= '0' && r <= '9' }) < 0 || strings.ContainsAny(v, "\"'") {
		return v
	}
	root := at.Parent != nil && at.Parent.Type == dom.TypeDocument
	if s.rootFont > 0 && s.rootFont != RootFontSize {
		v = remToPx(v, s.rootFont)
	}
	if s.units != nil {
		v = s.units.toPx(v, st, st, root)
	}
	for at := 0; ; {
		i := strings.Index(v[at:], "calc(")
		if i < 0 {
			return v
		}
		at += i
		end := closeParen(v, at+4)
		if end >= len(v) || at > 0 && nameByte(v[at-1]) {
			return v
		}
		one := strings.ReplaceAll(zoomText(v[at:end+1], RootFontSize, func(unit string) bool { return unit == "rem" }), "rem", "px")
		one = strings.ReplaceAll(zoomText(one, st.FontSize, func(unit string) bool { return unit == "em" }), "em", "px")
		if sum, ok := sumOf(Length{Unit: UnitCalc, Expr: one}); ok {
			one = sum.text()
			v = v[:at] + one + v[end+1:]
			end = at + len(one) - 1
		}
		at = end + 1
	}
}

// above is the element that the one at, or its pseudo-element, inherits from.
func above(at *dom.Node, part string) *dom.Node {
	if part != "" {
		return at
	}
	if at = at.Up(); at == nil || at.Type == dom.TypeDocument {
		return nil
	}
	return at
}

func (st *Style) initialOf(p computedProp) string {
	if p.initial == "currentcolor" {
		return st.ink()
	}
	return p.initial
}

// namesKept are properties whose words are names, which keep their case.
var namesKept = map[string]bool{
	"anchor-name": true, "anchor-scope": true, "position-anchor": true, "view-transition-name": true, "view-transition-class": true,
	"counter-reset": true, "counter-increment": true, "counter-set": true, "font-family": true, "font-palette": true, "quotes": true,
	"position-try-fallbacks": true, "transition-property": true, "animation-name": true, "grid-template-columns": true, "grid-template-rows": true, "timeline-trigger-name": true, "trigger-scope": true, "d": true, "offset-path": true, "will-change": true,
}

// valueOf is the computed value for one that was declared.
func (st *Style) valueOf(prop, val string) (string, bool) {
	if ValueText != nil {
		v, ok := ValueText(prop, plainMath(prop, val))
		if !ok {
			return "", false
		}
		val = v
	}
	if prop == "offset-rotate" && (val == "auto" || val == "reverse") {
		return val + " 0deg", true
	}
	if prop == "aspect-ratio" {
		if w, h, ok := strings.Cut(val, "/"); ok {
			return strings.TrimSpace(w) + " / " + strings.TrimSpace(h), true
		}
		if last := val[strings.LastIndexByte(val, ' ')+1:]; !strings.Contains(val, "/") && numberLen(last) == len(last) && last != "" {
			return val + " / 1", true
		}
	}
	if strings.HasSuffix(prop, "color") && prop != "scrollbar-color" {
		if strings.EqualFold(val, "currentcolor") {
			return st.ink(), true
		}
		if c, ok := st.colorOf(val); ok {
			return c, true
		}
		return strings.ToLower(val), true
	}
	if prop == "counter-reset" || prop == "counter-increment" || prop == "counter-set" {
		return counterText(val, prop == "counter-increment"), true
	}
	if prop == "text-emphasis-style" {
		val = strings.TrimSpace(strings.Replace(strings.ToLower(val), "filled", "", 1))
		if val == "" {
			val = "circle"
			if s := st.Computed("writing-mode", nil); s == "" || s == "horizontal-tb" {
				val = "dot"
			}
		}
		return val, true
	}
	val = st.wordsOf(val, namesKept[prop])
	switch prop {
	case "cursor":
		val = strings.TrimPrefix(val, "-webkit-")
	case "column-rule-width", "row-rule-width":
		if px := map[string]string{"thin": "1px", "medium": "3px", "thick": "5px"}[val]; px != "" {
			val = px
		}
	case "animation-duration":
		times := splitTopCommas(val)
		for i, t := range times {
			if times[i] = strings.TrimSpace(t); strings.EqualFold(times[i], "auto") {
				times[i] = "0s"
			}
		}
		val = strings.Join(times, ", ")
	case "stroke-width", "stroke-dashoffset", "x", "y", "cx", "cy", "r", "rx", "ry":
		val = unitless(val)
	case "fill-opacity", "stroke-opacity", "stop-opacity", "flood-opacity":
		if f, ok := numberOrPercent(val); ok {
			val = cssNumber(max(0, min(1, f)))
		}
	case "scale":
		each := strings.Fields(val)
		for i, w := range each {
			if f, ok := numberOrPercent(w); ok {
				each[i] = cssNumber(f)
			}
		}
		if len(each) == 3 && each[2] == "1" {
			each = each[:2]
		}
		if len(each) == 2 && each[0] == each[1] {
			each = each[:1]
		}
		val = strings.Join(each, " ")
	case "display": // in one word where there is one, and inline before flow-root
		f := strings.Fields(val)
		if len(f) > 1 && slices.Contains(f, "list-item") {
			val = "list-item"
			for _, w := range [2]string{"flow-root", "inline"} {
				if slices.Contains(f, w) {
					val = w + " " + val
				}
			}
		}
	case "background-repeat", "mask-repeat":
		layers := splitTopCommas(val)
		for i, layer := range layers {
			layers[i] = strings.TrimSpace(layer)
			if a, b, _ := strings.Cut(layers[i], " "); a == b {
				layers[i] = a
			}
		}
		val = strings.Join(layers, ", ")
	case "quotes":
		if len(tokenize(val)) == 1 {
			val = strings.ToLower(val)
		}
	case "offset-anchor":
		if val != "auto" {
			val = positionWords(val)
		}
	case "paint-order":
		val = paintOrder(val)
	case "resize":
		if val == "auto" {
			val = "both"
		}
	case "-webkit-box-orient":
		if val == "block-axis" {
			val = "vertical"
		} else if val == "inline-axis" {
			val = "horizontal"
		}
	case "text-orientation":
		if val == "sideways-right" {
			val = "sideways"
		}
	case "stroke-dasharray":
		val = strings.Join(strings.FieldsFunc(val, func(r rune) bool { return r == ' ' || r == ',' }), ", ")
		each := strings.Split(val, ", ")
		for i, w := range each {
			each[i] = unitless(w)
		}
		val = strings.Join(each, ", ")
	case "align-items", "justify-items", "align-self", "justify-self", "align-content", "justify-content":
		val = strings.Replace(val, "flex-", "flow-", 1)
		if val == "first baseline" {
			val = "baseline"
		} else if rest, ok := strings.CutSuffix(val, " legacy"); ok {
			val = "legacy " + rest
		} else if val == "legacy" {
			val = "normal"
		}
	case "color-scheme":
		if rest, ok := strings.CutPrefix(val, "only "); ok {
			val = rest + " only"
		}
	case "scroll-snap-align":
		if a, b, _ := strings.Cut(val, " "); a == b {
			val = a
		}
	case "scrollbar-gutter":
		if val == "both-edges stable" {
			val = "stable both-edges"
		}
	case "clip":
		if in, ok := strings.CutPrefix(val, "rect("); ok {
			val = "rect(" + withUnits(strings.Join(strings.FieldsFunc(strings.TrimSuffix(in, ")"), func(r rune) bool { return r == ' ' || r == ',' }), ", ")) + ")"
		}
	case "rotate":
		val = RotateText(val, true)
	case "translate":
		val = withUnits(val)
		for strings.HasSuffix(val, " 0px") {
			val = strings.TrimSuffix(val, " 0px")
		}
	case "transition-property":
		names := splitTopCommas(val)
		for i, name := range names {
			if name = strings.TrimSpace(name); !strings.HasPrefix(name, "--") {
				name = Unaliased(strings.ToLower(name))
			}
			names[i] = name
		}
		val = strings.Join(names, ", ")
	case "text-decoration-inset":
		if at := topFields(withUnits(val)); len(at) == 2 && at[0] == at[1] {
			val = at[0]
		}
	case "scroll-snap-type":
		if t, ok := ParseSnapType(val); ok {
			val = t.String()
		}
	case "scrollbar-color":
		val = strings.ReplaceAll(val, "transparent", "rgba(0, 0, 0, 0)")
	case "text-size-adjust":
		if val == "none" {
			val = "100%"
		}
	case "animation-timing-function", "transition-timing-function":
		val = strings.ReplaceAll(strings.ReplaceAll(val, "step-end", "steps(1)"), "step-start", "steps(1, start)")
		list := splitTopCommas(val)
		for i, one := range list {
			if one = strings.TrimSpace(one); strings.HasPrefix(one, "steps(") {
				one = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(one, ")"), ", end"), ", jump-end")
				one = strings.Replace(one, ", jump-start", ", start", 1) + ")"
			}
			list[i] = one
		}
		val = strings.Join(list, ", ")
	case "font-family":
		val = familyText(val)
	case "word-break", "min-width", "min-height", "max-width", "max-height":
		if val = strings.TrimPrefix(val, "-webkit-"); val == "fill-available" {
			val = "stretch"
		}
	}
	if strings.HasPrefix(prop, "mask-") && prop != "mask-type" { // as many as there are pictures
		if layers := splitTopCommas(val); len(layers) > max(1, len(st.Masks)) {
			val = strings.Join(layers[:max(1, len(st.Masks))], ", ")
		}
	}
	if prop == "clip-path" || prop == "shape-outside" {
		return ShapeText(prop, val, true), true
	}
	if zeroLengths[prop] || strings.HasPrefix(prop, "scroll-margin") || strings.HasPrefix(prop, "scroll-padding") {
		if val = withUnits(val); strings.HasPrefix(val, "-") && strings.HasPrefix(prop, "scroll-padding") { // calc() can be less than what is allowed
			val = "0px"
		}
	}
	return val, true
}

// paintOrder leaves out what comes last by itself.
func paintOrder(val string) string {
	usual := [3]string{"fill", "stroke", "markers"}
	f := strings.Fields(val)
	for len(f) > 1 {
		rest := usual[:0:0]
		for _, w := range usual {
			if !slices.Contains(f[:len(f)-1], w) {
				rest = append(rest, w)
			}
		}
		if len(rest) == 0 || rest[0] != f[len(f)-1] {
			break
		}
		f = f[:len(f)-1]
	}
	return strings.Join(f, " ")
}

// unitless is a length that may be written as a number.
func unitless(val string) string {
	if val != "" && numberLen(val) == len(val) {
		return val + "px"
	}
	return val
}

func numberOrPercent(val string) (float64, bool) {
	v, hundredths := strings.CutSuffix(val, "%")
	f, err := strconv.ParseFloat(v, 64)
	if hundredths {
		f /= 100
	}
	return f, err == nil
}

// zeroLengths are properties whose numbers are all lengths, so that 0 is 0px.
var zeroLengths = map[string]bool{"grid-template-columns": true, "grid-template-rows": true, "grid-auto-columns": true, "grid-auto-rows": true, "shape-margin": true, "offset-position": true, "offset-anchor": true, "border-spacing": true, "text-decoration-inset": true}

// withUnits writes each word 0 as 0px.
func withUnits(val string) string {
	var out strings.Builder
	for i := 0; i < len(val); i++ {
		out.WriteByte(val[i])
		if val[i] == '0' && (i == 0 || strings.IndexByte(" ,(", val[i-1]) >= 0) && (i+1 == len(val) || strings.IndexByte(" ,)", val[i+1]) >= 0) {
			out.WriteString("px")
		}
	}
	return out.String()
}

var stretches = map[string]string{
	"ultra-condensed": "50%", "extra-condensed": "62.5%", "condensed": "75%", "semi-condensed": "87.5%", "normal": "100%",
	"semi-expanded": "112.5%", "expanded": "125%", "extra-expanded": "150%", "ultra-expanded": "200%",
}

// counterText writes the counters with their numbers.
func counterText(val string, up bool) string {
	var out []string
	number := true
	other := "0"
	if up {
		other = "1"
	}
	for _, w := range tokenize(val) {
		if _, err := strconv.Atoi(w); err == nil {
			number = true
		} else if !number {
			out = append(out, other)
			number = false
		} else {
			number = false
		}
		out = append(out, w)
	}
	if !number && !strings.EqualFold(val, "none") {
		out = append(out, other)
	}
	return strings.Join(out, " ")
}

// wordsOf writes the lengths in val in pixels and its colors as rgb, and the
// other words in small letters unless they are names.
func (st *Style) wordsOf(val string, names bool) string {
	var out strings.Builder
	for i := 0; i < len(val); {
		switch c := val[i]; {
		case c == '"' || c == '\'':
			end := skipString(val, i)
			out.WriteString(val[i:end])
			i = end
		case strings.IndexByte(" ,()/", c) >= 0:
			out.WriteByte(c)
			i++
		default:
			end := i
			for end < len(val) && strings.IndexByte(" ,()/\"'", val[end]) < 0 {
				end++
			}
			w := val[i:end]
			if end < len(val) && val[end] == '(' {
				fn := strings.ToLower(w)
				close := matching(val, end)
				if fn == "url" || fn == "path" {
					out.WriteString(fn + val[end:close])
					end = close
				} else if l, ok := parseLen(val[i:close]); ok && l.Unit == UnitCalc && !l.OfRoom() {
					px, _ := st.px(l, 0)
					out.WriteString(cssPx(px))
					end = close
				} else if isMathFunc(fn + "(") {
					if fn == "calc" {
						out.WriteString("calc(" + percentFirst(st.wordsOf(val[end+1:close-1], false)) + ")")
						i = close
						continue
					}
					out.WriteString(fn + val[end:close])
					end = close
				} else if c, ok := st.colorOf(val[i:close]); ok {
					out.WriteString(c)
					end = close
				} else {
					out.WriteString(fn)
				}
				i = end
				continue
			}
			out.WriteString(st.word(w, names))
			i = end
		}
	}
	return out.String()
}

func (st *Style) word(w string, names bool) string {
	if c := w[0]; c >= '0' && c <= '9' || c == '-' || c == '+' || c == '.' {
		if f, err := strconv.ParseFloat(w, 64); err == nil {
			return cssNumber(f)
		}
		if low := strings.ToLower(w); strings.HasSuffix(low, "ms") {
			if f, err := strconv.ParseFloat(low[:len(low)-2], 64); err == nil {
				return cssNumber(f/1000) + "s"
			}
		}
		if l, ok := parseLen(w); ok && l.Unit != UnitPercent && l.Unit != UnitAuto && l.Unit != UnitNumber {
			if px, ok := st.px(l, 0); ok {
				if z := st.Zoomed(); l.Unit == UnitEm { // of a font that is zoomed
					px /= z
				}
				return cssPx(px)
			}
		}
		return w
	}
	if names {
		return w
	}
	low := strings.ToLower(w)
	if low == "currentcolor" {
		return st.ink()
	}
	if low != "transparent" && low != "none" {
		if c, _, ok := ParseColor(low); ok {
			return cssColor(c)
		}
	}
	return low
}

// matching is the end of what the bracket at i opens.
func matching(s string, i int) int {
	depth := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			i = skipString(s, i) - 1
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// positionIn is where a position is in a box of that size.
func positionIn(v string, w, h float64) (x, y float64) {
	st := Style{TransformOrigin: v}
	return st.Origin(w, h)
}

// physical is the property, or the two of them, that a logical one stands for
// in horizontal text.
func physical(prop string, rtl bool) (one, two string, ok bool) {
	if !strings.Contains(prop, "inline") && !strings.Contains(prop, "block") && !strings.Contains(prop, "start") && !strings.Contains(prop, "end") {
		return "", "", false // as most, and all are asked for at once
	}
	start, end := "left", "right"
	if rtl {
		start, end = end, start
	}
	switch prop {
	case "inline-size", "min-inline-size", "max-inline-size", "contain-intrinsic-inline-size":
		return strings.Replace(prop, "inline-size", "width", 1), "", true
	case "block-size", "min-block-size", "max-block-size", "contain-intrinsic-block-size":
		return strings.Replace(prop, "block-size", "height", 1), "", true
	case "overflow-inline", "overscroll-behavior-inline":
		return strings.Replace(prop, "inline", "x", 1), "", true
	case "overflow-block", "overscroll-behavior-block":
		return strings.Replace(prop, "block", "y", 1), "", true
	case "inset-inline-start":
		return start, "", true
	case "inset-inline-end":
		return end, "", true
	case "inset-block-start":
		return "top", "", true
	case "inset-block-end":
		return "bottom", "", true
	case "margin-block", "margin-inline", "padding-block", "padding-inline", "inset-block", "inset-inline":
		return prop + "-start", prop + "-end", true
	}
	for i, corner := range [4]string{"start-start", "start-end", "end-start", "end-end"} {
		if strings.HasPrefix(prop, "border-"+corner) || strings.HasPrefix(prop, "corner-"+corner) {
			side := start
			if i%2 == 1 {
				side = end
			}
			return strings.Replace(prop, corner, [2]string{"top", "bottom"}[i/2]+"-"+side, 1), "", true
		}
	}
	for _, base := range [5]string{"margin", "padding", "border", "scroll-margin", "scroll-padding"} {
		rest, found := strings.CutPrefix(prop, base+"-")
		if !found {
			continue
		}
		for _, side := range [4][2]string{{"block-start", "top"}, {"block-end", "bottom"}, {"inline-start", start}, {"inline-end", end}} {
			if after, found := strings.CutPrefix(rest, side[0]); found && after != "" == (base == "border") {
				return base + "-" + side[1] + after, "", true
			}
		}
	}
	return "", "", false
}

// layerTexts writes one part of each layer, or initial if there are none.
func layerTexts(layers []BGLayer, initial string, text func(l *BGLayer) string) string {
	if len(layers) == 0 {
		return initial
	}
	out := make([]string, len(layers))
	for i := range layers {
		out[i] = text(&layers[i])
	}
	return strings.Join(out, ", ")
}

func (b *BGPlace) positionText(st *Style, across bool) string {
	l, far, side := b.Y, b.Bottom, "bottom "
	if across {
		l, far, side = b.X, b.Right, "right "
	}
	if l.Unit == UnitAuto {
		if far {
			return "100%"
		}
		return "0%"
	}
	if l = st.inPx(l); !far {
		return l.text()
	}
	if l.Unit == UnitPercent {
		return cssNumber(100-l.Value) + "%"
	}
	if l.Unit == UnitPx {
		return "calc(100% - " + l.text() + ")"
	}
	return side + l.text()
}

func (b *BGPlace) sizeText(st *Style) string {
	w, h := st.inPx(b.W), st.inPx(b.H)
	switch {
	case b.Fit != "":
		return b.Fit
	case b.W.Unit == UnitAuto && b.H.Unit == UnitAuto:
		return "auto"
	case b.H.Unit == UnitAuto:
		return w.text() + " auto"
	case b.W.Unit == UnitAuto:
		return "auto " + h.text()
	}
	return w.text() + " " + h.text()
}

func (b *BGPlace) repeatText() string {
	switch {
	case b.OnceX && b.Once:
		return "no-repeat"
	case b.OnceX:
		return "repeat-y"
	case b.Once:
		return "repeat-x"
	}
	return "repeat"
}

func boxShadowText(shs []BoxShadow, current string) string {
	out := make([]string, len(shs))
	for i, s := range shs {
		c := current
		if s.HasCol {
			c = cssColor(s.Color)
		}
		out[i] = fmt.Sprintf("%s %s %s %s %s", c, cssPx(s.OffsetX), cssPx(s.OffsetY), cssPx(s.Blur), cssPx(s.Spread))
		if s.Inset {
			out[i] += " inset"
		}
	}
	return or(strings.Join(out, ", "), "none")
}

// snap is v in layout's units, of which 64 make a pixel.
func snap(v float64) float64 { return math.Floor(v*64+1e-6) / 64 }

// laidOut is snap for a sum of the layout, which may be a hair off.
func laidOut(v float64) float64 { return math.Floor(v*64+0.05) / 64 }

// PhysicalName is the property that a logical one stands for, if it is one.
func PhysicalName(prop string, rtl bool) string {
	if one, two, ok := physical(prop, rtl); ok && two == "" {
		return one
	}
	return prop
}

// offsetParts takes the shorthand offset apart: a position, then a path with a
// distance and a turn, and after a slash the anchor.
func offsetParts(val string, part map[string]string) {
	before, anchor, _ := strings.Cut(strings.ReplaceAll(val, "\n", " "), " /")
	if a := strings.TrimSpace(anchor); a != "" {
		part["offset-anchor"] = a
	}
	at, turn, path := "", "", ""
	for _, w := range tokenize(before) {
		low := strings.ToLower(w)
		_, angle := parseAngle(low)
		_, long := parseLen(low)
		switch {
		case path == "" && (low == "none" || strings.HasSuffix(low, "-box") || strings.HasSuffix(low, ")") && !isMathFunc(low)):
			path = w
		case path == "":
			at = said(at, low)
		case low == "auto" || low == "reverse" || angle && low != "0":
			turn = said(turn, low)
		case long || isMathFunc(low):
			part["offset-distance"] = low
		default:
			path += " " + w
		}
	}
	if at != "" {
		part["offset-position"] = at
	}
	if path != "" {
		part["offset-path"] = path
	}
	if turn != "" {
		part["offset-rotate"] = turn
	}
}

// undecorated reports whether the lines through and below the text around n don't go on in it
// (StopPropagateTextDecorations in Chromium's style_adjuster.cc).
func (st *Style) undecorated(n *dom.Node) bool {
	return strings.HasPrefix(st.Display, "inline-") || st.Float != "" && st.Float != "none" || st.Position == "absolute" || st.Position == "fixed" ||
		n.Tag == "canvas" || n.Tag == "svg" && (n.Parent == nil || n.Parent.NS == "")
}
