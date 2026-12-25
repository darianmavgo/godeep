package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// seldom are more of them. What they were is only in the rules, which a Style
// that has some of them keeps for that.
var seldom = map[string]bool{}

func init() {
	for name := range strings.FieldsSeq("column-height column-rule-width row-rule-width column-rule-color row-rule-color clip text-decoration-inset object-view-box " +
		"stroke-dasharray stroke-miterlimit flood-color lighting-color stop-color shape-image-threshold font-size-adjust " +
		"offset-path offset-rotate offset-anchor offset-position contain-intrinsic-width contain-intrinsic-height " +
		"border-image-slice border-image-width border-image-outset text-size-adjust d cx cy r rx ry x y baseline-shift orphans widows scrollbar-color") {
		seldom[name] = true
	}
}

func (r *Rule) hasSeldom() bool {
	is := func(d Decl) bool { return seldom[d.Prop] }
	return slices.ContainsFunc(r.Rest, is) || slices.ContainsFunc(r.Decls, is)
}

// declares is the value that the rules of st which it keeps give prop.
func (st *Style) declares(prop string) (string, bool) {
	var best winner
	found := false
	for _, r := range st.seldom {
		for _, list := range [2][]Decl{r.Decls, r.Rest} {
			for i := range list {
				d := &list[i]
				if d.Prop != prop {
					continue
				}
				if ValueText != nil && !strings.Contains(d.Value, "var(") {
					if _, ok := ValueText(prop, plainMath(prop, d.Value)); !ok {
						continue
					}
				}
				rank := [...]int{OriginUA: 1, OriginInner: 2, OriginAuthor: 3, OriginOuter: 4}[r.Origin]
				place := r.place
				if d.Important {
					rank = [...]int{OriginUA: 5, OriginOuter: 6, OriginAuthor: 7, OriginInner: 8}[r.Origin]
					if r.Spec[0] != 0xffff {
						place = unlayered - place
					}
				}
				if key, order := cascadeKey(rank<<12|int(place), r.Spec), r.base+d.Order; !found || best.beatenBy(key, r.near, order) {
					best, found = winner{key: key, near: r.near, order: order, val: plainMath(prop, d.Value)}, true
				}
			}
		}
	}
	return best.val, found
}

// resting are the properties that a change from old may move, but for the
// animatables and the custom ones.
func (st Step) resting(old *Style) []string {
	m := st.New.Motion
	if st.New.seldom == nil && old.seldom == nil && m.discrete == nil {
		return movingRest
	}
	out := slices.Clone(movingRest)
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, style := range [2]*Style{old, st.New} {
		for _, r := range style.seldom {
			for _, list := range [2][]Decl{r.Decls, r.Rest} {
				for i := range list {
					if seldom[list[i].Prop] {
						add(list[i].Prop)
					}
				}
			}
		}
	}
	if slices.Contains(m.discrete, true) {
		for _, name := range discreteProps() {
			if t, ok := m.Transition(name); ok && t.Discrete {
				add(name)
			}
		}
	}
	return out
}

// discreteProps are properties without a way between their values that a Style
// knows.
var discreteProps = sync.OnceValue(func() (out []string) {
	st := Initial()
	for _, name := range computedNames {
		if _, _, logical := physical(name, false); logical || restless[name] || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "transition-") || strings.HasPrefix(name, "animation-") ||
			slices.ContainsFunc(animatables, func(a animatable) bool { return covers(name, a.name) }) {
			continue
		}
		if st.Computed(name, nil) != "" {
			out = append(out, name)
		}
	}
	return out
})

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
	for _, prop := range st.resting(old) {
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
	switch prop {
	case "d", "offset-path":
		return mixPath(a, b, k)
	case "stroke-dasharray":
		a, b = sameDashes(a, b)
	case "text-decoration-inset":
		if a != b {
			a, b = st.New.bothInsets(a), st.New.bothInsets(b)
			v, ok := mixText(a, b, k, st.New.FontSize, false, false)
			if one, two, pair := strings.Cut(v, " "); ok && pair && one == two {
				v = one
			}
			return v, ok
		}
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

// bothInsets is a text-decoration-inset with what auto stands for, which is half
// as wide as the line is thick (Blink's ResolveAutoInset), and both of its sides.
func (st *Style) bothInsets(v string) string {
	if v == "auto" {
		v = cssNumber(min(max(1, st.FontSize/20), 2)) + "px"
	}
	if len(topFields(v)) == 1 {
		v += " " + v
	}
	return v
}

// mixPath is a path() between two of the same commands.
func mixPath(a, b string, k float64) (string, bool) {
	in := func(s string) (string, bool) {
		s, ok := strings.CutPrefix(s, "path(")
		return strings.Trim(strings.TrimSuffix(s, ")"), "\"'"), ok
	}
	x, ok := in(a)
	y, fine := in(b)
	if !ok || !fine || strings.ContainsAny(x+y, "\"',()") && strings.ContainsAny(x+y, "\"'()") {
		return "", false
	}
	apart := func(s string) []string { // the commands and the numbers
		var out []string
		for i := 0; i < len(s); {
			if n := numberLen(s[i:]); n > 0 {
				out = append(out, s[i:i+n])
				i += n
				continue
			}
			if c := s[i]; c != ' ' && c != ',' && c != '\n' && c != '\t' && c != '\r' {
				out = append(out, s[i:i+1])
			}
			i++
		}
		return out
	}
	from, to := apart(x), apart(y)
	if len(from) != len(to) || len(from) == 0 {
		return "", false
	}
	for i, one := range from {
		u, err := strconv.ParseFloat(one, 64)
		v, wrong := strconv.ParseFloat(to[i], 64)
		if (err == nil) != (wrong == nil) || err != nil && one != to[i] {
			return "", false
		}
		if err == nil {
			from[i] = cssNumber(mixed(u, v, k))
		}
	}
	return "path(\"" + strings.Join(from, " ") + "\")", true
}

// sameDashes are two lists of dashes, repeated until they are as long.
func sameDashes(a, b string) (string, string) {
	x, y := splitTopCommas(a), splitTopCommas(b)
	if a == "none" || b == "none" || len(x) == len(y) || len(x)*len(y) > 1000 {
		return a, b
	}
	n := len(x)
	for n%len(y) != 0 {
		n += len(x)
	}
	return strings.Join(slices.Repeat(x, n/len(x)), ","), strings.Join(slices.Repeat(y, n/len(y)), ",")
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
