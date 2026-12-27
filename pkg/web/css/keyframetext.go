package css

import (
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/dom"
)

// StepOf is n, or a pseudo-element of it, as it is now, for what the animations
// of it are asked for between two updates.
func (s *Styler) StepOf(n *dom.Node, pseudo string) (st Step, ok bool) {
	rec, _ := n.StyleRec.(*record)
	if rec == nil || rec.base == nil || rec.base.Part(pseudo) == nil {
		return Step{}, false
	}
	st = Step{Node: n, Pseudo: pseudo, Old: rec.base.Part(pseudo), Shown: rec.style.Part(pseudo), New: rec.base.Part(pseudo), s: rec.s, rec: rec}
	if pseudo != "" {
		st.parent = rec.style
	} else if up := n.Above(); up != nil {
		if above, _ := up.StyleRec.(*record); above != nil {
			st.parent = above.style
		}
	}
	return st, true
}

// FrameValues is a keyframe as scripts read it.
type FrameValues struct {
	At         float64
	Ease, Adds string
	Props      []string // in order
	Vals       map[string]string
}

func (f *FrameValues) set(prop, val string) {
	if _, ok := f.Vals[prop]; !ok {
		f.Props = append(f.Props, prop)
	}
	f.Vals[prop] = val
}

// AnimationFrames are the keyframes of the animation name with computed values,
// those of the element itself where the first or the last has none. ease is the
// element's animation-timing-function. As Blink's CreateKeyframeEffectModel and
// CssKeyframeEffectModel::GetComputedKeyframes do it.
// With raw nothing is filled in.
func (st Step) AnimationFrames(name string, ease Ease, raw bool) []FrameValues {
	var all []FrameValues // from the last on
	set := map[string]bool{}
	first, last := map[string]bool{}, map[string]bool{}
	frames := st.Frames(name)
	for i := len(frames) - 1; i >= 0; i-- {
		f := &frames[i]
		if i < len(frames)-1 && frames[i+1].At != f.At {
			set = map[string]bool{}
		}
		text, adds := ease.String(), f.Adds
		if f.Eased {
			text = f.Ease.String()
		}
		if adds == "" {
			adds = "auto"
		}
		at := slices.IndexFunc(all, func(o FrameValues) bool { return o.At == f.At && o.Ease == text && o.Adds == adds })
		if at < 0 {
			at = len(all)
			all = append(all, FrameValues{At: f.At, Ease: text, Adds: adds, Vals: map[string]string{}})
		}
		say := func(prop, val string) {
			if set[prop] || val == "" {
				return
			}
			set[prop] = true
			all[at].set(prop, val)
			switch f.At {
			case 0:
				first[prop] = true
			case 1:
				last[prop] = true
			}
		}
		for _, prop := range f.Props {
			say(prop, st.s.Computed(st.Node, strings.TrimLeft(st.Pseudo, ":"), f.Style, prop, nil))
		}
		for _, d := range f.Rest {
			if !strings.HasPrefix(d.Prop, "--") {
				v := f.computed(st, d.Prop)
				if v == "" {
					v = st.said(d.Prop, d.Value)
				}
				say(d.Prop, v)
			}
		}
	}
	slices.Reverse(all)
	var props []string
	for _, f := range all {
		for _, prop := range f.Props {
			if !slices.Contains(props, prop) {
				props = append(props, prop)
			}
		}
	}
	if raw || len(all) == 0 {
		return all
	}
	fill := func(at float64, has map[string]bool) {
		if len(has) >= len(props) {
			return
		}
		text := ease.String()
		i := slices.IndexFunc(all, func(f FrameValues) bool {
			return f.At > at || f.At == at && f.Ease == text && (f.Adds == "auto" || f.Adds == "replace")
		})
		if i < 0 || all[i].At > at {
			if i < 0 {
				i = len(all)
			}
			all = slices.Insert(all, i, FrameValues{At: at, Ease: text, Adds: "replace", Vals: map[string]string{}})
		}
		for _, prop := range props {
			if !has[prop] {
				all[i].set(prop, st.Now(prop))
			}
		}
	}
	fill(0, first)
	fill(1, last)
	return all
}

// Props are the properties that k sets.
func (k *Keyframes) Props() (out []string) {
	for i := range animatables {
		if k.sets(animatables[i].name) {
			out = append(out, animatables[i].name)
		}
	}
	for _, f := range k.frames {
		for _, d := range f.rest {
			out = append(out, d.Prop)
		}
	}
	return out
}

// HasKeyframes reports whether a style sheet that counts for the element has
// @keyframes name.
func (st Step) HasKeyframes(name string) bool { return st.keyframes(name) != nil }

// Now is the computed value of prop without its animations.
func (st Step) Now(prop string) string {
	return st.s.Computed(st.Node, strings.TrimLeft(st.Pseudo, ":"), st.New, prop, nil)
}

// Say is the computed value of prop in a style of the element.
func (st Step) Say(of *Style, prop string) string {
	return st.s.Computed(st.Node, strings.TrimLeft(st.Pseudo, ":"), of, prop, nil)
}

// End is how long a takes with what comes before and after it.
func (a *Animation) End() time.Duration {
	whole := a.Whole()
	if whole == forever {
		return whole
	}
	return max(0, a.Delay+whole+a.EndDelay)
}
