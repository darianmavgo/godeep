package css

import "strings"

// cornerPairs are the corners that a side has, and cornerOne the corner that a name by
// the direction of the text means, which is taken to be left to right.
var (
	cornerPairs = map[string][2]string{
		"top": {"top-left", "top-right"}, "right": {"top-right", "bottom-right"}, "bottom": {"bottom-left", "bottom-right"}, "left": {"top-left", "bottom-left"},
		"block-start": {"top-left", "top-right"}, "inline-end": {"top-right", "bottom-right"}, "block-end": {"bottom-left", "bottom-right"}, "inline-start": {"top-left", "bottom-left"},
	}
	cornerOne = map[string]string{
		"top-left": "top-left", "top-right": "top-right", "bottom-left": "bottom-left", "bottom-right": "bottom-right",
		"start-start": "top-left", "start-end": "top-right", "end-start": "bottom-left", "end-end": "bottom-right",
	}
)

const roundCorner = "superellipse(1)"

// shortCorner is what the shorthands of the corners are when they are computed: their
// shapes, their radii, or both, without what is as at the start.
func shortCorner(prop string, get func(string) string) (string, bool) {
	if prop == "corner-shape" {
		return fourSides([4]string{get("corner-top-left-shape"), get("corner-top-right-shape"), get("corner-bottom-right-shape"), get("corner-bottom-left-shape")}), true
	}
	where, shapes := strings.CutSuffix(strings.TrimPrefix(prop, "corner-"), "-shape")
	shapeOf := func(at string) string { return get("corner-" + at + "-shape") }
	var shape, radius string
	switch pair, ok := cornerPairs[where]; {
	case prop == "corner":
		shape = fourSides([4]string{shapeOf("top-left"), shapeOf("top-right"), shapeOf("bottom-right"), shapeOf("bottom-left")})
		radius = get("border-radius")
	case ok:
		shape = onceEqual(shapeOf(pair[0]), shapeOf(pair[1]))
		a, b := topFields(get("border-"+pair[0]+"-radius")), topFields(get("border-"+pair[1]+"-radius"))
		if len(a) == 0 || len(b) == 0 {
			return "", true
		}
		radius = onceEqual(a[0], b[0])
		if down := onceEqual(a[len(a)-1], b[len(b)-1]); down != radius {
			radius += " / " + down
		}
	case cornerOne[where] != "" && !shapes:
		shape, radius = shapeOf(cornerOne[where]), get("border-"+cornerOne[where]+"-radius")
	default:
		return "", false
	}
	switch {
	case shapes:
		return shape, true
	case shape == roundCorner:
		return radius, true
	case radius == "0px":
		return shape, true
	}
	return shape + " " + radius, true
}

// shortRule is what the shorthands of the lines in gaps are when they are computed. Those
// for both directions are "" if the two differ.
func shortRule(prop string, get func(string) string) (string, bool) {
	switch prop {
	case "rule", "rule-width", "rule-style", "rule-color", "rule-break", "rule-visibility-items",
		"rule-inset", "rule-inset-cap", "rule-inset-junction", "rule-inset-start", "rule-inset-end":
		if one := get("column-" + prop); one == get("row-"+prop) {
			return one, true
		}
		return "", true
	}
	way, what, ok := strings.Cut(prop, "-rule-inset")
	if !ok || way != "column" && way != "row" {
		return "", false
	}
	inset := prop[:len(prop)-len(what)]
	switch what {
	case "":
		a, b, c, d := get(inset+"-cap-start"), get(inset+"-cap-end"), get(inset+"-junction-start"), get(inset+"-junction-end")
		if a == b && b == c && c == d {
			return a, true
		}
		return a + " " + b + " / " + c + " " + d, true
	case "-cap", "-junction":
		return onceEqual(get(prop+"-start"), get(prop+"-end")), true
	case "-start", "-end":
		if one := get(inset + "-cap" + what); one == get(inset+"-junction"+what) {
			return one, true
		}
		return "", true
	}
	return "", false
}

// shortTrigger is what the shorthands of timeline triggers are when they are computed.
func shortTrigger(prop string, get func(string) string) (string, bool) {
	list := func(name string) []string { return splitTopCommas(get("timeline-trigger-" + name)) }
	ranges := func(what string) []string {
		from, to := list(what+"-start"), list(what+"-end")
		if len(from) != len(to) {
			return nil
		}
		for i := range from {
			from[i] = shortRange(from[i], to[i])
		}
		return from
	}
	switch prop {
	case "timeline-trigger-activation-range":
		return strings.Join(ranges("activation-range"), ", "), true
	case "timeline-trigger-active-range":
		return strings.Join(ranges("active-range"), ", "), true
	case "timeline-trigger":
		names, sources, on, stay := list("name"), list("source"), ranges("activation-range"), ranges("active-range")
		if len(sources) != len(names) || len(on) != len(names) || len(stay) != len(names) {
			return "", true
		}
		for i, name := range names {
			names[i] = said(notUsual(name, "none"), notUsual(sources[i], "auto"), notUsual(on[i], "normal"))
			if stay[i] != "auto" {
				names[i] += " / " + stay[i]
			}
			names[i] = or(strings.TrimPrefix(names[i], " / "), "none")
		}
		return strings.Join(names, ", "), true
	}
	return "", false
}

// shortRange is a range from its start and its end, without an end that goes without
// saying: that of the same name.
func shortRange(from, to string) string {
	name := ""
	if w := strings.Fields(from); len(w) > 0 && rangeName(w[0]) {
		name = w[0]
	}
	if to == "auto" || from != "auto" && (to == or(name, "normal") || to == said(name, "100%")) {
		return from
	}
	return from + " " + to
}

// partsOfRest are the longhands of a shorthand that no Style has a place for: of the lines
// in gaps, of timeline triggers, of the delays of interest and of the markers on a drawing's lines. It is nil if prop is
// none of these or if val isn't one of its values.
func partsOfRest(prop, val string) map[string]string {
	m := map[string]string{}
	whole := parseWide(val) != notWide || strings.Contains(val, "var(")
	switch prop {
	case "marker":
		return map[string]string{"marker-start": val, "marker-mid": val, "marker-end": val}
	case "rule-break", "rule-visibility-items":
		return map[string]string{"column-" + prop: val, "row-" + prop: val}
	case "interest-delay":
		v := topFields(val)
		if whole {
			v = []string{val}
		}
		if len(v) == 0 || len(v) > 2 {
			return nil
		}
		return map[string]string{prop + "-start": v[0], prop + "-end": v[len(v)-1]}
	case "timeline-trigger", "timeline-trigger-activation-range", "timeline-trigger-active-range":
		return triggerParts(prop, val, whole)
	}
	ways := []string{"column-", "row-"}
	for _, way := range ways {
		if strings.HasPrefix(prop, way) {
			ways = []string{way}
		}
	}
	what, ok := strings.CutPrefix(strings.TrimPrefix(prop, ways[0]), "rule-inset")
	if !ok {
		return nil
	}
	cap, junction, two := strings.Cut(val, "/")
	a, b := topFields(cap), topFields(junction)
	if !two {
		b = a
	}
	if len(a) == 0 || len(a) > 2 || len(b) == 0 || len(b) > 2 {
		return nil
	}
	if whole {
		a, b = []string{val}, []string{val}
	}
	for _, way := range ways {
		in := way + "rule-inset"
		switch what {
		case "":
			m[in+"-cap-start"], m[in+"-cap-end"], m[in+"-junction-start"], m[in+"-junction-end"] = a[0], a[len(a)-1], b[0], b[len(b)-1]
		case "-cap", "-junction":
			m[in+what+"-start"], m[in+what+"-end"] = a[0], a[len(a)-1]
		case "-start", "-end":
			m[in+"-cap"+what], m[in+"-junction"+what] = val, val
		default:
			return nil // a longhand
		}
	}
	return m
}

func triggerParts(prop, val string, whole bool) map[string]string {
	const t = "timeline-trigger"
	ends := func(of string) []string { return []string{of + "-start", of + "-end"} }
	names := append(append([]string{t + "-name", t + "-source"}, ends(t+"-activation-range")...), ends(t+"-active-range")...)
	if prop != t {
		names = ends(prop)
	}
	lists := make([][]string, len(names))
	for _, one := range splitTopCommas(val) {
		var v []string
		if prop == t {
			first, stay, _ := strings.Cut(one, "/")
			w := topFields(first)
			if len(w) == 0 {
				return nil
			}
			name, source := w[0], "auto"
			if w = w[1:]; len(w) > 0 && (w[0] == "none" || w[0] == "auto" || strings.HasPrefix(w[0], "--") || strings.HasPrefix(w[0], "scroll(") || strings.HasPrefix(w[0], "view(")) {
				source, w = w[0], w[1:]
			}
			on := rangeEnds(w, "normal")
			off := rangeEnds(topFields(stay), "auto")
			v = []string{name, source, on[0], on[1], off[0], off[1]}
		} else {
			usual := "normal"
			if prop == t+"-active-range" {
				usual = "auto"
			}
			r := rangeEnds(topFields(one), usual)
			v = r[:]
		}
		for i := range v {
			lists[i] = append(lists[i], v[i])
		}
	}
	m := map[string]string{}
	for i, name := range names {
		if m[name] = strings.Join(lists[i], ", "); whole {
			m[name] = val
		}
	}
	return m
}

// rangeEnds are the start and the end that the words of a range say; an end that isn't
// said is that of the start's name, or as usual.
func rangeEnds(w []string, usual string) [2]string {
	next := func() string {
		if len(w) == 0 {
			return ""
		}
		one := w[0]
		if w = w[1:]; rangeName(one) && len(w) > 0 && numberLen(w[0]) > 0 {
			one, w = one+" "+w[0], w[1:]
		}
		return one
	}
	from := or(next(), usual)
	to := next()
	if to == "" {
		if to = usual; rangeName(strings.Fields(from)[0]) {
			to = strings.Fields(from)[0]
		}
	}
	return [2]string{from, to}
}

func rangeName(w string) bool {
	return w != "auto" && w != "normal" && numberLen(w) == 0 && !strings.Contains(w, "(")
}
