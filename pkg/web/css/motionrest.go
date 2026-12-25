package css

import (
	"math"
	"strconv"
	"strings"
)

// movingRest are the properties with a transition that are not among the
// animatables. What each was is in the Style, as text that can be mixed.
var movingRest = []string{
	"z-index", "order", "background-size", "vertical-align", "clip-path", "object-position", "border-spacing", "mask-position", "mask-size",
	"aspect-ratio", "text-underline-offset", "text-decoration-color", "text-decoration-thickness", "perspective",
	"perspective-origin", "tab-size", "offset-distance", "zoom", "shape-outside", "shape-margin", "column-width",
	"column-count", "column-rule-width", "column-rule-color", "caret-color", "accent-color", "-webkit-text-fill-color", "-webkit-text-stroke-color",
	"-webkit-text-stroke-width", "text-emphasis-color", "scroll-margin-top", "scroll-padding-top", "display", "content-visibility",
	"counter-reset", "counter-increment", "counter-set",
}

// RestTransition is a transition of a property whose values are mixed as text.
type RestTransition struct {
	Transition
	From, To string
}

// RestTransitions are such of what changed from st.Old to st.New.
func (st Step) RestTransitions() (out []RestTransition) {
	m, old := st.New.Motion, st.Old
	if m == nil || m.durations == nil && m.delays == nil || old == nil || old.Display == "none" || st.New.Display == "none" && !st.New.staysFor() {
		return nil
	}
	part := strings.TrimPrefix(st.Pseudo, "::")
	for _, prop := range movingRest {
		t, ok := m.Transition(prop)
		if !ok {
			continue
		}
		of := func(style *Style) string {
			switch prop {
			case "clip-path": // Computed asks the rules, which are the new ones
				if style.Clip == nil || style.Clip.written == "" {
					return "none"
				}
				return st.said(prop, style.Clip.written)
			case "shape-outside":
				if style.ShapeOutside == "" {
					return "none"
				}
				return ShapeText(prop, st.said(prop, style.ShapeOutside), true)
			case "counter-reset", "counter-increment", "counter-set":
				return style.Counters.text(prop)
			case "aspect-ratio":
				return strconv.FormatFloat(style.AspectRatio, 'f', -1, 64)
			}
			return st.s.Computed(st.Node, part, style, prop, nil)
		}
		to := of(st.New)
		if to == of(old) {
			continue
		}
		from := to
		if st.Shown != nil {
			from = of(st.Shown)
		}
		if from == to {
			continue
		}
		if _, ok := st.mixRest(prop, from, to, 0.5, false); !ok && !t.Discrete {
			continue
		}
		out = append(out, RestTransition{t, from, to})
	}
	return append(out, st.customTransitions()...)
}

// staysFor reports whether an element that display: none hides stays until
// its transitions are over.
func (st *Style) staysFor() bool {
	t, ok := st.Motion.Transition("display")
	return ok && t.Discrete
}

// MixRest is the value of prop at the part k of the way of a transition.
func (st Step) MixRest(prop, from, to string, k float64) string {
	if v, ok := st.mixRest(prop, from, to, k, false); ok {
		return v
	}
	if ga, gb := from == "none" || from == "hidden", to == "none" || to == "hidden"; ga != gb && (prop == "display" || prop == "content-visibility") {
		if ga == (k > 0) { // seen all the way
			return to
		}
		if gb && k < 1 {
			return from
		}
	}
	if k < 0.5 {
		return from
	}
	return to
}

// mixRest is what prop, not one of the animatables, is between two values that
// have a way between them.
func (st Step) mixRest(prop, a, b string, k float64, whole bool) (string, bool) {
	if strings.HasPrefix(prop, "--") {
		if p := st.New.Vars.registered(prop); p.typed() {
			return st.mixTyped(p, a, b, k)
		}
		return "", false
	}
	if prop == "display" || byWord(prop) {
		return "", false
	}
	if shape := prop == "clip-path" || prop == "shape-outside"; shape && strings.Contains(a+b, "-side") {
		return "", false // how far the sides are isn't a length
	}
	if prop == "aspect-ratio" {
		x, ok := ratio(a)
		y, fine := ratio(b)
		if !ok || !fine {
			return "", false
		}
		return cssNumber(math.Exp(mixed(math.Log(x), math.Log(y), k))) + " / 1", true
	}
	v, ok := mixText(st.New.on.toPx(allSides(prop, a)), st.New.on.toPx(allSides(prop, b)), k, st.New.FontSize, whole || wholeProps[prop], notBelowZero[prop])
	if ok && (prop == "clip-path" || prop == "shape-outside") {
		v = ShapeText(prop, v, true)
	}
	return v, ok
}

// ratio is the number that an aspect-ratio of nothing else stands for.
func ratio(s string) (float64, bool) {
	w, h, two := strings.Cut(s, "/")
	x, err := strconv.ParseFloat(strings.TrimSpace(w), 64)
	y := 1.0
	if err == nil && two {
		y, err = strconv.ParseFloat(strings.TrimSpace(h), 64)
	}
	return x / y, err == nil && x > 0 && y > 0
}

// computed is the value of prop, one of the Rest, with the declarations of f.
func (f Frame) computed(st Step, prop string) string {
	if f.Style == nil || f.said == nil || strings.HasPrefix(prop, "--") {
		return ""
	}
	v, ok := f.said[prop]
	if !ok {
		v = st.s.Computed(st.Node, strings.TrimPrefix(st.Pseudo, "::"), f.Style, prop, nil)
		f.said[prop] = v
	}
	return v
}

// text is one of the properties of c, which may be nil.
func (c *Counters) text(prop string) string {
	var ops []CounterOp
	switch {
	case c == nil:
	case prop == "counter-reset":
		ops = c.Reset
	case prop == "counter-increment":
		ops = c.Add
	case prop == "counter-set":
		ops = c.Set
	}
	if len(ops) == 0 {
		return "none"
	}
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = op.Name + " " + strconv.Itoa(op.Value)
	}
	return strings.Join(out, " ")
}
