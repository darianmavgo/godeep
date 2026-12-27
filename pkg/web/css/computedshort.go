package css

import "strings"

// sidesShort are shorthands of the four sides, and pairShort those of two
// values, which are said once if they are equal.
var (
	sidesShort = map[string][4]string{
		"inset":          {"top", "right", "bottom", "left"},
		"scroll-margin":  {"scroll-margin-top", "scroll-margin-right", "scroll-margin-bottom", "scroll-margin-left"},
		"scroll-padding": {"scroll-padding-top", "scroll-padding-right", "scroll-padding-bottom", "scroll-padding-left"},
	}
	pairShort = map[string][2]string{
		"place-items": {"align-items", "justify-items"}, "place-content": {"align-content", "justify-content"}, "place-self": {"align-self", "justify-self"},
		"overscroll-behavior": {"overscroll-behavior-x", "overscroll-behavior-y"},
		"interest-delay":      {"interest-delay-start", "interest-delay-end"},
		"border-block-color":  {"border-block-start-color", "border-block-end-color"}, "border-inline-color": {"border-inline-start-color", "border-inline-end-color"},
		"border-block-width": {"border-block-start-width", "border-block-end-width"}, "border-inline-width": {"border-inline-start-width", "border-inline-end-width"},
		"border-block-style": {"border-block-start-style", "border-block-end-style"}, "border-inline-style": {"border-inline-start-style", "border-inline-end-style"},
		"inset-block": {"inset-block-start", "inset-block-end"}, "inset-inline": {"inset-inline-start", "inset-inline-end"},
		"scroll-margin-block": {"scroll-margin-block-start", "scroll-margin-block-end"}, "scroll-margin-inline": {"scroll-margin-inline-start", "scroll-margin-inline-end"},
		"scroll-padding-block": {"scroll-padding-block-start", "scroll-padding-block-end"}, "scroll-padding-inline": {"scroll-padding-inline-start", "scroll-padding-inline-end"},
	}
	// lineShort are a width, a style and a color; of these the style none
	// isn't said in the second kind.
	lineShort = map[string]bool{
		"border-top": true, "border-right": true, "border-bottom": true, "border-left": true, "outline": true, "column-rule": false, "row-rule": false,
		"border-block-start": true, "border-block-end": true, "border-inline-start": true, "border-inline-end": true,
	}
)

// ComputedShorthand is what getComputedStyle says of a shorthand, as Chromium
// puts it together from the longhands, which get answers. It is "" if the
// longhands can't be said in one.
func ComputedShorthand(prop string, get func(string) string) (string, bool) {
	if names, ok := pairShort[prop]; ok {
		return onceEqual(get(names[0]), get(names[1])), true
	}
	if names, ok := sidesShort[prop]; ok {
		var v [4]string
		for i, name := range names {
			v[i] = get(name)
		}
		return fourSides(v), true
	}
	if none, ok := lineShort[prop]; ok {
		style := get(prop + "-style")
		if style == "none" && !none {
			style = ""
		}
		return said(get(prop+"-width"), style, get(prop+"-color")), true
	}
	but := func(name, usual string) string { // the value, if it isn't the usual one
		if v := get(name); v != usual {
			return v
		}
		return ""
	}
	if strings.HasPrefix(prop, "corner") {
		return shortCorner(prop, get)
	}
	if strings.Contains(prop, "rule") {
		return shortRule(prop, get)
	}
	if strings.HasPrefix(prop, "timeline-trigger") {
		return shortTrigger(prop, get)
	}
	switch prop {
	case "flex":
		return said(get("flex-grow"), get("flex-shrink"), get("flex-basis")), true
	case "flex-flow":
		return said(get("flex-direction"), get("flex-wrap")), true
	case "grid-row", "grid-column":
		return gridPlace(get(prop+"-start"), get(prop+"-end")), true
	case "grid-area":
		return gridPlace(get("grid-row-start"), get("grid-column-start"), get("grid-row-end"), get("grid-column-end")), true
	case "grid":
		return strings.Join([]string{get("grid-template-rows"), get("grid-template-columns"), get("grid-template-areas"), get("grid-auto-flow"), get("grid-auto-rows"), get("grid-auto-columns")}, " / "), true
	case "grid-template":
		rows, cols, areas := get("grid-template-rows"), get("grid-template-columns"), get("grid-template-areas")
		if areas == "none" {
			if rows == "none" && cols == "none" {
				return "none", true
			}
			return rows + " / " + cols, true
		}
		lines, sizes := tokenize(areas), tokenize(rows)
		if len(sizes) != len(lines) {
			return "", true
		}
		var out []string
		for i := range lines {
			out = append(out, lines[i])
			if sizes[i] != "auto" {
				out = append(out, sizes[i])
			}
		}
		if cols != "none" {
			out = append(out, "/", cols)
		}
		return strings.Join(out, " "), true
	case "font":
		return shortFont(get), true
	case "border":
		one := get("border-top")
		for _, side := range [...]string{"right", "bottom", "left"} {
			if get("border-"+side) != one {
				return "", true
			}
		}
		return one, true
	case "text-decoration":
		color := get("text-decoration-color")
		if color == get("color") {
			color = ""
		}
		return or(said(notUsual(get("text-decoration-line"), "none"), notUsual(get("text-decoration-thickness"), "auto"), notUsual(get("text-decoration-style"), "solid"), color), "none"), true
	case "border-radius":
		var across, down [4]string
		for i, corner := range [...]string{"top-left", "top-right", "bottom-right", "bottom-left"} {
			v := topFields(get("border-" + corner + "-radius"))
			if len(v) == 0 {
				return "", true
			}
			across[i], down[i] = v[0], v[len(v)-1]
		}
		if x, y := fourSides(across), fourSides(down); x != y {
			return x + " / " + y, true
		}
		return fourSides(across), true
	case "border-block", "border-inline":
		if one := get(prop + "-start"); get(prop+"-end") == one {
			return one, true
		}
		return "", true
	case "border-image":
		if get("border-image-source") == "none" {
			return "none", true
		}
		return get("border-image-source") + " " + get("border-image-slice") + " / " + get("border-image-width") + " / " + get("border-image-outset") + " " + get("border-image-repeat"), true
	case "marker":
		if one := get("marker-start"); one == get("marker-mid") && one == get("marker-end") {
			return one, true
		}
		return "", true
	case "position-try":
		return said(but("position-try-order", "normal"), or(get("position-try-fallbacks"), "none")), true
	case "columns":
		if v := said(but("column-width", "auto"), but("column-count", "auto")); v != "" {
			return v, true
		}
		return "auto", true
	case "list-style":
		return said(get("list-style-position"), get("list-style-image"), get("list-style-type")), true
	case "container":
		if kind := but("container-type", "normal"); kind != "" {
			return get("container-name") + " / " + kind, true
		}
		return get("container-name"), true
	case "text-emphasis":
		return said(get("text-emphasis-style"), get("text-emphasis-color")), true
	case "-webkit-text-stroke":
		return said(get("-webkit-text-stroke-width"), get("-webkit-text-stroke-color")), true
	case "text-box":
		trim, edge := get("text-box-trim"), get("text-box-edge")
		if trim == "none" && edge == "auto" {
			return "normal", true
		}
		if trim == "trim-both" && edge != "auto" {
			return edge, true
		}
		return said(trim, notUsual(edge, "auto")), true
	case "font-synthesis":
		var out []string
		for _, w := range [...]string{"weight", "style", "small-caps"} {
			if get("font-synthesis-"+w) != "none" {
				out = append(out, w)
			}
		}
		if len(out) == 0 {
			return "none", true
		}
		return strings.Join(out, " "), true
	case "offset":
		v := said(but("offset-position", "normal"), get("offset-path"), get("offset-distance"), get("offset-rotate"))
		if at := but("offset-anchor", "auto"); at != "" {
			v += " / " + at
		}
		return v, true
	case "background":
		return eachLayer(get, "background-image", func(i, n int, at func(string) string) string {
			ink := ""
			if i == n-1 {
				ink = get("background-color")
			}
			return said(ink, at("background-image"), at("background-repeat"), at("background-attachment"), at("background-position"), "/", at("background-size"), at("background-origin"), at("background-clip"))
		}), true
	case "mask":
		return eachLayer(get, "mask-image", func(_, _ int, at func(string) string) string {
			place, size := at("mask-position"), at("mask-size")
			if size != "auto" {
				place += " / " + size
			} else if place == "0% 0%" {
				place = ""
			}
			area := at("mask-origin")
			if clip := at("mask-clip"); clip != area {
				area += " " + clip
			} else if area == "border-box" {
				area = ""
			}
			return or(said(or(notUsual(at("mask-image"), "none"), ""), place, notUsual(at("mask-repeat"), "repeat"), area, notUsual(at("mask-composite"), "add"), notUsual(at("mask-mode"), "match-source")), "none")
		}), true
	case "transition":
		return eachLayer(get, "transition-property", func(_, _ int, at func(string) string) string {
			late := notUsual(at("transition-delay"), "0s")
			long := at("transition-duration")
			if late == "" {
				long = notUsual(long, "0s")
			}
			return or(said(notUsual(at("transition-property"), "all"), long, notUsual(at("transition-timing-function"), "ease"), late, notUsual(at("transition-behavior"), "normal")), "all")
		}), true
	case "animation":
		return eachLayer(get, "animation-name", func(_, _ int, at func(string) string) string {
			late := notUsual(at("animation-delay"), "0s")
			long := at("animation-duration")
			if late == "" {
				long = notUsual(long, "0s")
			}
			return or(said(notUsual(long, "auto"), notUsual(at("animation-timing-function"), "ease"), late, notUsual(at("animation-iteration-count"), "1"),
				notUsual(at("animation-direction"), "normal"), notUsual(at("animation-fill-mode"), "none"), notUsual(at("animation-play-state"), "running"), notUsual(at("animation-name"), "none")), "none")
		}), true
	}
	return "", false
}

func onceEqual(a, b string) string {
	if a == b {
		return a
	}
	return a + " " + b
}

func notUsual(v, usual string) string {
	if v == usual {
		return ""
	}
	return v
}

// said joins the words that there are.
func said(words ...string) string {
	n := 0
	for _, w := range words {
		if w != "" {
			words[n] = w
			n++
		}
	}
	return strings.Join(words[:n], " ")
}

// gridPlace is grid-row, grid-column or grid-area without what goes without
// saying: an end is auto, or the name that the start has.
func gridPlace(lines ...string) string {
	implied := func(i int) string {
		of := lines[0]
		if i >= 2 {
			of = lines[i-2]
		}
		if gridName(of) {
			return of
		}
		return "auto"
	}
	n := len(lines)
	for n > 1 && lines[n-1] == implied(n-1) {
		n--
	}
	return strings.Join(lines[:n], " / ")
}

// gridName reports whether a line of a grid is given by nothing but a name.
func gridName(s string) bool {
	return s != "auto" && !strings.Contains(s, " ") && numberLen(s) == 0
}

func shortFont(get func(string) string) string {
	caps := get("font-variant")
	if caps != "normal" && caps != "small-caps" {
		return ""
	}
	wide := get("font-stretch")
	if wide == "100%" {
		wide = ""
	} else {
		word := ""
		for name, part := range stretches {
			if part == wide {
				word = name
			}
		}
		if wide = word; wide == "" {
			return ""
		}
	}
	size := get("font-size")
	if line := get("line-height"); line != "normal" {
		size += " / " + line
	}
	return said(notUsual(get("font-style"), "normal"), notUsual(caps, "normal"), notUsual(get("font-weight"), "400"), wide, size, get("font-family"))
}

// eachLayer puts together the lists of longhands: say is told which of how
// many as the property first has, and at has each longhand's part.
func eachLayer(get func(string) string, first string, say func(i, n int, at func(string) string) string) string {
	lists := map[string][]string{}
	n := len(splitTopCommas(get(first)))
	out := make([]string, n)
	for i := range out {
		out[i] = say(i, n, func(name string) string {
			list, ok := lists[name]
			if !ok {
				list = splitTopCommas(get(name))
				lists[name] = list
			}
			return list[i%len(list)]
		})
	}
	return strings.Join(out, ", ")
}
