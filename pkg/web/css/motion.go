package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Motion is what an element says of its transitions and animations. Package
// content runs them.
type Motion struct {
	props             []string // transition-property, nil for all
	durations, delays []time.Duration
	eases             []Ease
	Animations        []Animation
}

// Animation is one of the element's CSS animations.
type Animation struct {
	Name            string
	Duration, Delay time.Duration
	Count           float64 // +Inf if it goes on for ever
	Ease            Ease    // between two keyframes
	Reverse         bool    // the first time goes backwards
	Alternate       bool    // every other time goes the other way
	Before, After   bool    // it shows before it begins, and after its end
	Paused          bool
}

// Whole is how long a takes with all its times, math.MaxInt64 if it has no end.
func (a *Animation) Whole() time.Duration {
	if a.Duration <= 0 || a.Count <= 0 {
		return 0
	}
	if d := float64(a.Duration) * a.Count; d < float64(1000*time.Hour) {
		return time.Duration(d)
	}
	return math.MaxInt64
}

// Transition is a property that goes from one value to another over time.
type Transition struct {
	Prop            string
	Duration, Delay time.Duration
	Ease            Ease
}

var motionLonghands = map[string][]string{
	"transition": {"transition-property", "transition-duration", "transition-delay", "transition-timing-function"},
	"animation":  {"animation-name", "animation-duration", "animation-delay", "animation-iteration-count", "animation-play-state", "animation-timing-function", "animation-direction", "animation-fill-mode"},
}

// expandMotion takes the shorthands transition and animation apart.
func expandMotion(prop, val string, imp bool, order *int, out *[]Decl) {
	names := motionLonghands[prop]
	lists := make([][]string, len(names))
	for _, part := range splitTopCommas(val) {
		one := []string{"all", "0s", "0s", "ease"}
		if prop == "animation" {
			one = []string{"none", "0s", "0s", "1", "running", "ease", "normal", "none"}
		}
		times := 0
		for _, tok := range tokenize(part) {
			low := strings.ToLower(tok)
			if _, ok := parseTime(low); ok {
				if times < 2 {
					one[1+times] = low
				}
				times++
				continue
			}
			_, eases := parseEase(low)
			switch {
			case eases && prop == "transition":
				one[3] = low
			case eases:
				one[5] = low
			case prop == "transition" && (low == "normal" || low == "allow-discrete"):
			case prop == "transition":
				one[0] = tok
			case slices.Contains([]string{"normal", "reverse", "alternate", "alternate-reverse"}, low):
				one[6] = low
			case slices.Contains([]string{"forwards", "backwards", "both"}, low):
				one[7] = low
			case low == "infinite":
				one[3] = low
			case low == "running" || low == "paused":
				one[4] = low
			default:
				if _, err := strconv.ParseFloat(low, 64); err == nil {
					one[3] = low
				} else {
					one[0] = tok
				}
			}
		}
		for i, v := range one {
			lists[i] = append(lists[i], v)
		}
	}
	for i, name := range names {
		emit(name, strings.Join(lists[i], ", "), imp, order, out)
	}
}

func parseTime(s string) (time.Duration, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	unit := float64(time.Second)
	num, ok := strings.CutSuffix(s, "ms")
	if ok {
		unit = float64(time.Millisecond)
	} else if num, ok = strings.CutSuffix(s, "s"); !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || math.Abs(f*unit) > float64(24*time.Hour) {
		return 0, false
	}
	return time.Duration(f * unit), true
}

func parseTimes(s string) []time.Duration {
	var out []time.Duration
	for _, part := range strings.Split(s, ",") {
		d, _ := parseTime(part)
		out = append(out, d)
	}
	return out
}

func parseEases(s string) []Ease {
	var out []Ease
	for _, part := range splitTopCommas(s) {
		e, _ := parseEase(part)
		out = append(out, e)
	}
	return out
}

func longest(list []time.Duration) time.Duration {
	if len(list) == 0 {
		return 0
	}
	return slices.Max(list)
}

// computeMotion is the Motion of the declarations, nil if nothing takes time.
func computeMotion(has func(propID) bool, strVal func(propID) string) *Motion {
	if !has(propTransitionDuration) && !has(propTransitionDelay) && !has(propAnimationName) {
		return nil
	}
	var m Motion
	if has(propTransitionDuration) {
		m.durations = parseTimes(strVal(propTransitionDuration))
	}
	if has(propTransitionDelay) {
		m.delays = parseTimes(strVal(propTransitionDelay))
	}
	if longest(m.durations) <= 0 && longest(m.delays) <= 0 {
		m.durations, m.delays = nil, nil
	} else {
		if has(propTransitionEase) {
			m.eases = parseEases(strVal(propTransitionEase))
		}
		if has(propTransitionProperty) {
			m.props = []string{}
			for _, name := range strings.Split(strVal(propTransitionProperty), ",") {
				name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "-webkit-")
				m.props = append(m.props, name)
			}
		}
	}
	if has(propAnimationName) {
		list := func(id propID) []string {
			if !has(id) {
				return nil
			}
			return strings.Split(strVal(id), ",")
		}
		eases, ways, fills := parseEases(strings.Join(list(propAnimationEase), ",")), list(propAnimationDirection), list(propAnimationFill)
		word := func(l []string, i int) string {
			if len(l) == 0 {
				return ""
			}
			return strings.ToLower(strings.TrimSpace(l[i%len(l)]))
		}
		durations, delays := parseTimes(strings.Join(list(propAnimationDuration), ",")), parseTimes(strings.Join(list(propAnimationDelay), ","))
		counts, states := list(propAnimationCount), list(propAnimationState)
		for i, name := range list(propAnimationName) {
			if name = strings.Trim(strings.TrimSpace(name), `"'`); name == "" || strings.EqualFold(name, "none") {
				continue
			}
			a := Animation{Name: name, Duration: max(0, durations[i%len(durations)]), Delay: delays[i%len(delays)], Count: 1}
			if len(counts) > 0 {
				c := strings.ToLower(strings.TrimSpace(counts[i%len(counts)]))
				if f, err := strconv.ParseFloat(c, 64); err == nil && f >= 0 {
					a.Count = f
				} else if c == "infinite" {
					a.Count = math.Inf(1)
				}
			}
			a.Paused = word(states, i) == "paused"
			a.Reverse, a.Alternate = strings.HasSuffix(word(ways, i), "reverse"), strings.HasPrefix(word(ways, i), "alternate")
			fill := word(fills, i)
			a.Before, a.After = fill == "backwards" || fill == "both", fill == "forwards" || fill == "both"
			if len(eases) > 0 {
				a.Ease = eases[i%len(eases)]
			}
			m.Animations = append(m.Animations, a)
		}
	}
	if m.durations == nil && m.delays == nil && m.Animations == nil {
		return nil
	}
	return &m
}

// Transition is how long prop takes to change, by the last item of
// transition-property that names it. It reports false if it changes at once.
func (m *Motion) Transition(prop string) (Transition, bool) {
	if m == nil || m.durations == nil && m.delays == nil {
		return Transition{}, false
	}
	at := 0
	if m.props != nil {
		for at = len(m.props) - 1; at >= 0 && !covers(m.props[at], prop); at-- {
		}
		if at < 0 {
			return Transition{}, false
		}
	}
	t := Transition{Prop: prop}
	if len(m.durations) > 0 {
		t.Duration = max(0, m.durations[at%len(m.durations)])
	}
	if len(m.delays) > 0 {
		t.Delay = m.delays[at%len(m.delays)]
	}
	if len(m.eases) > 0 {
		t.Ease = m.eases[at%len(m.eases)]
	}
	return t, t.Duration+t.Delay > 0
}

// covers reports whether name, in transition-property, stands for the
// longhand prop.
func covers(name, prop string) bool {
	switch name {
	case prop, "all":
		return true
	case "border-color", "border-width":
		return strings.HasPrefix(prop, "border-") && strings.HasSuffix(prop, name[len("border"):])
	case "border-radius":
		return strings.HasSuffix(prop, "-radius")
	case "inset":
		return prop == "top" || prop == "right" || prop == "bottom" || prop == "left"
	case "gap":
		return prop == "row-gap" || prop == "column-gap"
	case "translate", "rotate", "scale": // Style has them in one with transform
		return prop == "transform"
	}
	return len(prop) > len(name) && prop[len(name)] == '-' && strings.HasPrefix(prop, name) && name != "transform" && name != "fill" && name != "stroke"
}

// Transitions are the properties of an element that take time to go from what
// they are in old to what they are in st.
func (st *Style) Transitions(old *Style) []Transition {
	if m := st.Motion; m == nil || m.durations == nil && m.delays == nil || old == nil || old.Display == "none" || st.Display == "none" {
		return nil
	}
	var out []Transition
	for i := range animatables {
		if p := &animatables[i]; p.moved(old, st) {
			if t, ok := st.Motion.Transition(p.name); ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// Covers reports whether transition-property names prop, or all.
func (m *Motion) Covers(prop string) bool {
	if m == nil || m.durations == nil && m.delays == nil {
		return false
	}
	return m.props == nil || slices.ContainsFunc(m.props, func(name string) bool { return covers(name, prop) })
}

// computed is the value of a property of transitions or animations as
// getComputedStyle has it. Without a time to take, it is the initial one.
func (m *Motion) computed(prop string) string {
	var out []string
	times := func(list []time.Duration) {
		for _, d := range list {
			out = append(out, cssNumber(d.Seconds())+"s")
		}
	}
	if m != nil {
		switch prop {
		case "transition-property":
			if out = m.props; m.props != nil && len(out) == 0 {
				return "none"
			}
		case "transition-duration":
			times(m.durations)
		case "transition-delay":
			times(m.delays)
		}
		for _, a := range m.Animations {
			switch prop {
			case "animation-name":
				out = append(out, a.Name)
			case "animation-duration":
				times([]time.Duration{a.Duration})
			case "animation-delay":
				times([]time.Duration{a.Delay})
			}
		}
	}
	switch {
	case len(out) > 0:
		return strings.Join(out, ", ")
	case prop == "transition-property":
		return "all"
	case prop == "animation-name":
		return "none"
	}
	return "0s"
}
