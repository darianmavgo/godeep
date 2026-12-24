package css

import (
	"slices"
	"strings"
)

// Animations that follow scrolling in place of the time (CSS Scroll-driven
// Animations). Package content knows how far things are scrolled.

// Timeline is what an animation follows.
type Timeline struct {
	Kind   TimelineKind
	Name   string // of LineNamed, with its dashes
	Across bool   // the inline axis
	Of     string // of LineScroll: "nearest", "root" or "self"
	Inset  [2]Length
}

type TimelineKind uint8

const (
	LineTime   TimelineKind = iota // auto
	LineStill                      // it stands still, and shows nothing
	LineScroll                     // scroll(): how far a box is scrolled
	LineView                       // view(): the way of an element through one
	LineNamed
)

// RangeEnd is where an animation begins or ends on such a line.
type RangeEnd struct {
	Phase string // "cover", "contain", "entry" and so on, "" for the whole line
	At    Length // UnitAuto for the end that it is of the phase
}

// Line is one that an element gives a name to.
type Line struct {
	Name string
	View bool // the element's way through what scrolls it, or its own scrolling
	Timeline
}

// Lines are those of an element.
type Lines struct {
	Own   []Line
	Scope []string // names that what is around those in it may use, "all" for all
}

var rangePhases = []string{"cover", "contain", "entry", "exit", "entry-crossing", "exit-crossing"}

func lowerFields(s string) []string { return tokenize(strings.ToLower(strings.TrimSpace(s))) }

// parseTimeline reads an item of animation-timeline.
func parseTimeline(s string) (t Timeline, ok bool) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	switch {
	case low == "auto":
		return t, true
	case low == "none":
		return Timeline{Kind: LineStill}, true
	case strings.HasPrefix(s, "--") && len(tokenize(s)) == 1:
		return Timeline{Kind: LineNamed, Name: s}, true
	case !strings.HasSuffix(low, ")"):
		return t, false
	}
	in, scroll := strings.CutPrefix(low[:len(low)-1], "scroll(")
	if scroll {
		t = Timeline{Kind: LineScroll, Of: "nearest"}
	} else if in, ok = strings.CutPrefix(low[:len(low)-1], "view("); ok {
		t = Timeline{Kind: LineView}
	} else {
		return t, false
	}
	var insets []string
	axis, of := false, false
	for _, f := range lowerFields(in) {
		switch across, isAxis := axisOf(f); {
		case isAxis && !axis:
			t.Across, axis = across, true
		case scroll && !of && (f == "nearest" || f == "root" || f == "self"):
			t.Of, of = f, true
		case !scroll:
			insets = append(insets, f)
		default:
			return t, false
		}
	}
	t.Inset, ok = parseInsets(insets)
	return t, ok
}

func axisOf(s string) (across, ok bool) {
	switch s {
	case "inline", "x":
		return true, true
	case "block", "y":
		return false, true
	}
	return false, false
}

func parseInsets(f []string) (out [2]Length, ok bool) {
	if len(f) > 2 {
		return out, false
	}
	for i := range out {
		if len(f) == 0 {
			break
		}
		s := f[min(i, len(f)-1)]
		if out[i], ok = parseLen(s); !ok || !(out[i].sized() || s == "auto") {
			return out, false
		}
		if s == "auto" {
			out[i] = Length{}
		}
	}
	return out, true
}

// parseRangeEnd reads an item of animation-range-start or -end.
func parseRangeEnd(s string) (r RangeEnd, ok bool) {
	r.At.Unit = UnitAuto
	f := lowerFields(s)
	if len(f) == 1 && f[0] == "normal" {
		return r, true
	}
	if len(f) > 0 && slices.Contains(rangePhases, f[0]) {
		if r.Phase, f = f[0], f[1:]; len(f) == 0 {
			return r, true
		}
	}
	if len(f) != 1 {
		return r, false
	}
	at, ok := parseLen(f[0])
	if !ok || !at.sized() {
		return r, false
	}
	r.At = at
	return r, true
}

// ParseRangeEnd reads an end of a range as scripts give it.
func ParseRangeEnd(s string) (RangeEnd, bool) { return parseRangeEnd(s) }

// ParseInset reads view-timeline-inset for one timeline.
func ParseInset(s string) ([2]Length, bool) { return parseInsets(lowerFields(s)) }

// splitRange takes an item of animation-range apart.
func splitRange(s string) (from, to string, ok bool) {
	f := lowerFields(s)
	one := func() string {
		if len(f) == 0 {
			return ""
		}
		n := 1
		if len(f) > 1 && slices.Contains(rangePhases, f[0]) {
			if _, ok := parseRangeEnd(f[1]); ok && f[1] != "normal" && !slices.Contains(rangePhases, f[1]) {
				n = 2
			}
		}
		out := strings.Join(f[:n], " ")
		f = f[n:]
		return out
	}
	from, to = one(), one()
	a, ok := parseRangeEnd(from)
	if !ok || len(f) > 0 {
		return "", "", false
	}
	if to == "" {
		if to = "normal"; a.Phase != "" {
			to = a.Phase
		}
	}
	_, ok = parseRangeEnd(to)
	return from, to, ok
}

// TimelineValue checks a value of a property of such animations, without var().
func TimelineValue(prop, val string) (string, bool) {
	val = strings.TrimSpace(val)
	for _, part := range splitTopCommas(val) {
		var ok bool
		f := tokenize(part)
		name := len(f) > 0 && (strings.HasPrefix(f[0], "--") || strings.EqualFold(f[0], "none"))
		switch prop {
		case "animation-timeline":
			_, ok = parseTimeline(part)
		case "animation-range-start", "animation-range-end":
			_, ok = parseRangeEnd(part)
		case "animation-range":
			_, _, ok = splitRange(part)
		case "scroll-timeline", "view-timeline":
			_, _, ok = splitLine(part, prop == "view-timeline")
		case "scroll-timeline-name", "view-timeline-name":
			ok = name && len(f) == 1
		case "timeline-scope":
			ok = len(f) == 1 && (name || strings.EqualFold(f[0], "all"))
		case "scroll-timeline-axis", "view-timeline-axis":
			if len(f) == 1 {
				_, ok = axisOf(strings.ToLower(f[0]))
			}
		case "view-timeline-inset":
			if len(f) > 0 {
				_, ok = parseInsets(lowerFields(part))
			}
		}
		if !ok {
			return "", false
		}
	}
	return val, true
}

// splitLine takes an item of scroll-timeline or view-timeline apart.
func splitLine(s string, view bool) (name string, rest [2]string, ok bool) {
	rest = [2]string{"block", "auto"}
	f := tokenize(s)
	if len(f) == 0 || !strings.HasPrefix(f[0], "--") && !strings.EqualFold(f[0], "none") {
		return "", rest, false
	}
	var insets []string
	axis := false
	for _, w := range f[1:] {
		w = strings.ToLower(w)
		if _, ok := axisOf(w); ok && !axis {
			rest[0], axis = w, true
		} else if view {
			insets = append(insets, w)
		} else {
			return "", rest, false
		}
	}
	if len(insets) > 0 {
		rest[1] = strings.Join(insets, " ")
	}
	_, ok = parseInsets(insets)
	return f[0], rest, ok
}

var timelineLonghands = map[string][]string{
	"animation-range": {"animation-range-start", "animation-range-end"},
	"scroll-timeline": {"scroll-timeline-name", "scroll-timeline-axis"},
	"view-timeline":   {"view-timeline-name", "view-timeline-axis", "view-timeline-inset"},
}

// expandTimeline emits a declaration of one of the properties above.
func expandTimeline(prop, val string, imp bool, order *int, out *[]Decl) {
	parts := timelineLonghands[prop]
	if parseWide(val) != notWide || strings.Contains(val, "var(") {
		if parts != nil {
			emitWhole(prop, parts, val, imp, order, out)
			return
		}
		emit(prop, val, imp, order, out)
		return
	}

	if _, ok := TimelineValue(prop, val); !ok {
		return
	}
	if parts == nil {
		emit(prop, val, imp, order, out)
		return
	}
	lists := make([][]string, len(parts))
	for _, part := range splitTopCommas(val) {
		var vals []string
		if prop == "animation-range" {
			from, to, _ := splitRange(part)
			vals = []string{from, to}
		} else {
			name, rest, _ := splitLine(part, prop == "view-timeline")
			vals = append([]string{name}, rest[:]...)
		}
		for i := range parts {
			lists[i] = append(lists[i], vals[i])
		}
	}
	for i, name := range parts {
		emit(name, strings.Join(lists[i], ", "), imp, order, out)
	}
}

// computeLines are the lines of the declarations, nil if there are none.
func computeLines(has func(propID) bool, strVal func(propID) string) *Lines {
	if !has(propScrollLineName) && !has(propViewLineName) && !has(propTimelineScope) {
		return nil
	}
	var l Lines
	own := func(name, axis propID, view bool) {
		if !has(name) {
			return
		}
		var axes, insets []string
		if has(axis) {
			axes = splitTopCommas(strVal(axis))
		}
		if view && has(propViewLineInset) {
			insets = splitTopCommas(strVal(propViewLineInset))
		}
		for i, n := range splitTopCommas(strVal(name)) {
			if n = strings.TrimSpace(n); !strings.HasPrefix(n, "--") {
				continue
			}
			line := Line{Name: n, View: view, Timeline: Timeline{Kind: LineScroll, Of: "self"}}
			if view {
				line.Kind, line.Of = LineView, ""
			}
			if len(axes) > 0 {
				line.Across, _ = axisOf(strings.ToLower(strings.TrimSpace(axes[i%len(axes)])))
			}
			if len(insets) > 0 {
				line.Inset, _ = parseInsets(lowerFields(insets[i%len(insets)]))
			}
			l.Own = append(l.Own, line)
		}
	}
	own(propScrollLineName, propScrollLineAxis, false)
	own(propViewLineName, propViewLineAxis, true)
	if has(propTimelineScope) {
		for _, n := range splitTopCommas(strVal(propTimelineScope)) {
			if n = strings.TrimSpace(n); strings.EqualFold(n, "all") {
				l.Scope = append(l.Scope, "all")
			} else if strings.HasPrefix(n, "--") {
				l.Scope = append(l.Scope, n)
			}
		}
	}
	if l.Own == nil && l.Scope == nil {
		return nil
	}
	return &l
}

func (t Timeline) computed() string {
	switch t.Kind {
	case LineStill:
		return "none"
	case LineNamed:
		return t.Name
	case LineScroll:
		var in []string
		if t.Of != "nearest" {
			in = append(in, t.Of)
		}
		if t.Across {
			in = append(in, "inline")
		}
		return "scroll(" + strings.Join(in, " ") + ")"
	case LineView:
		var in []string
		if t.Across {
			in = append(in, "inline")
		}
		if t.Inset != [2]Length{} {
			in = append(in, t.Inset[0].text())
			if t.Inset[1] != t.Inset[0] {
				in = append(in, t.Inset[1].text())
			}
		}
		return "view(" + strings.Join(in, " ") + ")"
	}
	return "auto"
}

func (r RangeEnd) computed() string {
	switch {
	case r.At.Unit != UnitAuto && r.Phase != "":
		return r.Phase + " " + r.At.text()
	case r.At.Unit != UnitAuto:
		return r.At.text()
	case r.Phase != "":
		return r.Phase
	}
	return "normal"
}

// computed is a property of l as getComputedStyle has it.
func (l *Lines) computed(prop string) string {
	view, first := strings.HasPrefix(prop, "view-"), "none"
	if strings.HasSuffix(prop, "-axis") {
		first = "block"
	} else if strings.HasSuffix(prop, "-inset") {
		first = "auto"
	}
	if l == nil {
		return first
	}
	if prop == "timeline-scope" {
		if len(l.Scope) == 0 {
			return first
		}
		return strings.Join(l.Scope, ", ")
	}
	var out []string
	for _, line := range l.Own {
		if line.View != view {
			continue
		}
		axis := "block"
		if line.Across {
			axis = "inline"
		}
		switch {
		case strings.HasSuffix(prop, "-axis"):
			out = append(out, axis)
		case strings.HasSuffix(prop, "-inset"):
			if line.Inset == [2]Length{} {
				out = append(out, "auto")
			} else {
				out = append(out, line.Inset[0].text()+" "+line.Inset[1].text())
			}
		case strings.HasSuffix(prop, "-name") || !line.Across:
			out = append(out, line.Name)
		default:
			out = append(out, line.Name+" "+axis)
		}
	}
	if out == nil {
		return first
	}
	return strings.Join(out, ", ")
}
