package css

import "godeep/pkg/web/dom"

// starting reports whether the rules of @starting-style count for n, or for a
// pseudo-element of it.
func (s *Styler) starting(n *dom.Node, part string) bool {
	return s.top().startAt == n || n.StartsIn(part)
}

// mayStart reports whether a sheet has @starting-style.
func (s *Styler) mayStart() bool {
	top := s.top()
	return top.rs.starts || top.startsIn
}

// startBit stands for an element (""), or for a pseudo-element of it, in a set.
func startBit(part string) uint8 {
	for i, p := range Pseudos {
		if p[2:] == part {
			return 2 << i
		}
	}
	if part == "" {
		return 1
	}
	return 0
}

// appearing is what of an element, now that it goes from old to st, is seen that was
// not. unseen is that it had no style, or was in something with display: none.
func appearing(old, st *Style, unseen bool) (set uint8) {
	add := func(bit uint8, old, now *Style) {
		if now != nil && now.Display != "none" && (unseen || old == nil || old.Display == "none") {
			set |= bit
		}
	}
	add(1, old, st)
	unseen = set&1 != 0
	for _, p := range Pseudos {
		add(startBit(p[2:]), old.Part(p), st.Part(p))
	}
	return set
}

// StartsFor reports whether n, or a pseudo-element of it such as "before", has
// appeared with rules of @starting-style, which stays so.
func (s *Styler) StartsFor(n *dom.Node, part string) bool {
	if in := s.of(n); in != nil {
		if rec := in.rec(n); rec != nil {
			return rec.starts&startBit(part) != 0
		}
	}
	return false
}

// start gives an element that appears, or whose pseudo-elements do, a style to
// change from: what it has with the rules of @starting-style. hit are the parts that
// have any.
func (s *Styler) start(st *Step, unseen bool, hit uint8) {
	if st.Old != nil && st.Old.Display == "none" && st.Shown != nil && st.Shown.Display != "none" { // it is on its way out
		c := *st.Old
		c.Display = st.Shown.Display
		st.Old = &c
	}
	if hit == 0 || st.Hidden {
		return
	}
	set := hit & appearing(st.Shown, st.New, unseen)
	if set == 0 {
		return
	}
	top, as := s.top(), *st.rec // what it depends on is noted
	top.startAt = st.Node
	parent := st.parent
	if up := st.Node.Parent; up != nil { // it inherits what is around it once that has moved
		if rec := s.rec(up); rec != nil && rec.style == parent && rec.base != nil {
			parent = rec.base
		}
	}
	from := s.compute(st.Node, &as, parent, false)
	top.startAt = nil
	style := func(st *Style) *Style {
		c := *st
		c.starting = true
		return &c
	}
	if set&1 != 0 {
		st.Old = style(from)
		st.Shown = st.Old
	}
	for _, p := range Pseudos {
		if part := from.Part(p); part != nil && set&startBit(p[2:]) != 0 {
			st.starts = append(st.starts, startingPart{p, style(part)})
		}
	}
}

// startingPart is what a pseudo-element that appears changes from.
type startingPart struct {
	pseudo string
	style  *Style
}
