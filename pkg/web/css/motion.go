package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Motion is when an element's transitions and animations begin and end. GoFar
// shows how they end at once, but tells the page's scripts when they would
// have (content's motions): many go on only then.
type Motion struct {
	props             []string // transition-property, nil for all
	durations, delays []time.Duration
	Animations        []Animation
}

// Animation is one of the element's CSS animations.
type Animation struct {
	Name            string
	Duration, Delay time.Duration
	Count           float64 // +Inf if it goes on for ever, or stands still
}

// Transition is a property that goes from one value to another over time.
type Transition struct {
	Prop            string
	Duration, Delay time.Duration
}

var motionLonghands = map[string][]string{
	"transition": {"transition-property", "transition-duration", "transition-delay"},
	"animation":  {"animation-name", "animation-duration", "animation-delay", "animation-iteration-count", "animation-play-state"},
}

// expandMotion takes the shorthands transition and animation apart.
func expandMotion(prop, val string, imp bool, order *int, out *[]Decl) {
	names := motionLonghands[prop]
	lists := make([][]string, len(names))
	for _, part := range splitTopCommas(val) {
		one := []string{"all", "0s", "0s"}
		if prop == "animation" {
			one = []string{"none", "0s", "0s", "1", "running"}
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
			fn, _, call := strings.Cut(low, "(")
			switch {
			case call && (fn == "cubic-bezier" || fn == "steps" || fn == "linear"):
			case slices.Contains([]string{"ease", "ease-in", "ease-out", "ease-in-out", "linear", "step-start", "step-end"}, low):
			case prop == "transition" && (low == "normal" || low == "allow-discrete"):
			case prop == "transition":
				one[0] = tok
			case slices.Contains([]string{"normal", "reverse", "alternate", "alternate-reverse", "forwards", "backwards", "both"}, low):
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
	} else if has(propTransitionProperty) {
		m.props = []string{}
		for _, name := range strings.Split(strVal(propTransitionProperty), ",") {
			name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "-webkit-")
			m.props = append(m.props, name)
		}
	}
	if has(propAnimationName) {
		list := func(id propID) []string {
			if !has(id) {
				return nil
			}
			return strings.Split(strVal(id), ",")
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
			if len(states) > 0 && strings.EqualFold(strings.TrimSpace(states[i%len(states)]), "paused") {
				a.Count = math.Inf(1)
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
	return len(prop) > len(name) && prop[len(name)] == '-' && strings.HasPrefix(prop, name) && name != "transform"
}

// animatable are the properties that can take time to change. moved reports
// whether one does from a to b: a length does not from or to auto.
var animatable = func() []struct {
	name  string
	moved func(a, b *Style) bool
} {
	type entry = struct {
		name  string
		moved func(a, b *Style) bool
	}
	var out []entry
	add := func(name string, moved func(a, b *Style) bool) { out = append(out, entry{name, moved}) }
	length := func(name string, get func(*Style) Length) {
		add(name, func(a, b *Style) bool {
			x, y := get(a), get(b)
			return x != y && x.Unit != UnitAuto && y.Unit != UnitAuto
		})
	}
	number := func(name string, get func(*Style) float64) {
		add(name, func(a, b *Style) bool { return get(a) != get(b) })
	}
	number("opacity", func(s *Style) float64 { return s.Opacity })
	add("transform", func(a, b *Style) bool { return a.Transform != b.Transform })
	add("transform-origin", func(a, b *Style) bool { return a.TransformOrigin != b.TransformOrigin })
	add("visibility", func(a, b *Style) bool { return a.Visibility != b.Visibility })
	add("color", func(a, b *Style) bool { return a.Color != b.Color })
	add("background-color", func(a, b *Style) bool { return a.Background != b.Background })
	add("box-shadow", func(a, b *Style) bool { return !slices.Equal(a.BoxShadows, b.BoxShadows) })
	add("text-shadow", func(a, b *Style) bool { return !slices.Equal(a.TextShadows, b.TextShadows) })
	add("filter", func(a, b *Style) bool { return !slices.Equal(a.Filters, b.Filters) })
	add("backdrop-filter", func(a, b *Style) bool { return !slices.Equal(a.Backdrop, b.Backdrop) })
	length("top", func(s *Style) Length { return s.Top })
	length("right", func(s *Style) Length { return s.Right })
	length("bottom", func(s *Style) Length { return s.Bottom })
	length("left", func(s *Style) Length { return s.Left })
	length("width", func(s *Style) Length { return s.Width })
	length("height", func(s *Style) Length { return s.Height })
	length("min-width", func(s *Style) Length { return s.MinWidth })
	length("min-height", func(s *Style) Length { return s.MinHeight })
	length("max-width", func(s *Style) Length { return s.MaxWidth })
	length("max-height", func(s *Style) Length { return s.MaxHeight })
	length("flex-basis", func(s *Style) Length { return s.FlexBasis })
	length("line-height", func(s *Style) Length { return s.LineHeight })
	length("background-position-x", func(s *Style) Length { return s.BG.X })
	length("background-position-y", func(s *Style) Length { return s.BG.Y })
	for i, side := range sideNames {
		length("margin-"+side, func(s *Style) Length { return s.Margin[i] })
		length("padding-"+side, func(s *Style) Length { return s.Padding[i] })
		number("border-"+side+"-width", func(s *Style) float64 { return s.BorderWidth[i] })
		add("border-"+side+"-color", func(a, b *Style) bool { return a.BorderColors[i] != b.BorderColors[i] })
	}
	for i, corner := range []string{"top-left", "top-right", "bottom-right", "bottom-left"} {
		length("border-"+corner+"-radius", func(s *Style) Length { return s.corners()[i] })
	}
	number("font-size", func(s *Style) float64 { return s.FontSize })
	number("font-weight", func(s *Style) float64 { return float64(s.FontWeight) })
	number("letter-spacing", func(s *Style) float64 { return s.LetterSpacing })
	number("word-spacing", func(s *Style) float64 { return s.WordSpacing })
	number("flex-grow", func(s *Style) float64 { return s.FlexGrow })
	number("flex-shrink", func(s *Style) float64 { return s.FlexShrink })
	number("row-gap", func(s *Style) float64 { return max(s.RowGap, s.Gap) })
	number("column-gap", func(s *Style) float64 { return max(s.ColGap, s.Gap) })
	number("outline-width", func(s *Style) float64 { return s.Outline.Width })
	number("outline-offset", func(s *Style) float64 { return s.Outline.Offset })
	add("outline-color", func(a, b *Style) bool { return a.Outline.Color != b.Outline.Color })
	add("grid-template-columns", func(a, b *Style) bool { return a.GridTemplateCols != b.GridTemplateCols })
	add("grid-template-rows", func(a, b *Style) bool { return a.GridTemplateRows != b.GridTemplateRows })
	for _, name := range svgAttrs {
		add(name, func(a, b *Style) bool { return a.SVG.Get(name) != b.SVG.Get(name) })
	}
	return out
}()

// Transitions are the properties of an element that take time to go from what
// they are in old to what they are in st.
func (st *Style) Transitions(old *Style) []Transition {
	if m := st.Motion; m == nil || m.durations == nil && m.delays == nil || old == nil || old.Display == "none" || st.Display == "none" {
		return nil
	}
	var out []Transition
	for i := range animatable {
		if p := &animatable[i]; p.moved(old, st) {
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
