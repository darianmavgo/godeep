package css

import "godeep/pkg/web/dom"

// hasIndex finds the elements that the arguments of :has() may be about, so
// that a rule such as body:has([role=dialog]) doesn't look through the
// document after every change.
type hasIndex struct {
	class, id, tag, attr map[string]map[*dom.Node]struct{}
}

// maxCandidates is how many elements are tried one by one. With more of them,
// looking below the anchor finds one sooner.
const maxCandidates = 64

// subject is the compound of sel that is about the element :has() looks for.
func subject(sel *Selector) *Compound { return &sel.Parts[len(sel.Parts)-1] }

// set returns the elements with the rarest-looking name c asks for, and false
// if it asks for none.
func (x *hasIndex) set(c *Compound) (map[*dom.Node]struct{}, bool) {
	switch {
	case c.ID != "":
		return x.id[c.ID], true
	case len(c.Classes) > 0:
		return x.class[c.Classes[0]], true
	case len(c.Attrs) > 0:
		return x.attr[c.Attrs[0].Name], true
	case c.Tag != "" && c.Tag != "*":
		return x.tag[c.Tag], true
	}
	return nil, false
}

// newHasIndex indexes what is below root for the :has() in list.
func newHasIndex(list []hasCompound, root *dom.Node) *hasIndex {
	x := &hasIndex{}
	want := func(m *map[string]map[*dom.Node]struct{}, name string) {
		if *m == nil {
			*m = map[string]map[*dom.Node]struct{}{}
		}
		if (*m)[name] == nil {
			(*m)[name] = map[*dom.Node]struct{}{}
		}
	}
	for i := range list {
		eachHas(list[i].full, func(p *Pseudo) {
			for j := range p.Args {
				if len(p.Args[j].Parts) == 0 {
					continue
				}
				switch c := subject(&p.Args[j]); {
				case c.ID != "":
					want(&x.id, c.ID)
				case len(c.Classes) > 0:
					want(&x.class, c.Classes[0])
				case len(c.Attrs) > 0:
					want(&x.attr, c.Attrs[0].Name)
				case c.Tag != "" && c.Tag != "*":
					want(&x.tag, c.Tag)
				}
			}
		})
	}
	x.addTree(root)
	return x
}

func (x *hasIndex) addTree(n *dom.Node) {
	if n.Type == dom.TypeElement {
		x.add(n)
	}
	for _, c := range n.Children {
		if c.Type == dom.TypeElement {
			x.addTree(c)
		}
	}
}

func (x *hasIndex) add(n *dom.Node) {
	if s := x.tag[n.Tag]; s != nil {
		s[n] = struct{}{}
	}
	if len(x.id) > 0 {
		if s := x.id[n.Get("id")]; s != nil {
			s[n] = struct{}{}
		}
	}
	if len(x.class) > 0 {
		eachClass(n.Get("class"), func(c string) {
			if s := x.class[c]; s != nil {
				s[n] = struct{}{}
			}
		})
	}
	for name, s := range x.attr {
		if n.HasAttr(name) {
			s[n] = struct{}{}
		}
	}
}

func (x *hasIndex) remove(n *dom.Node) {
	for _, m := range []map[string]map[*dom.Node]struct{}{x.class, x.id, x.attr} {
		for _, s := range m {
			delete(s, n)
		}
	}
	if s := x.tag[n.Tag]; s != nil {
		delete(s, n)
	}
}

// matchHasCompound is matchCompound(&h.full, n, nil).
func (s *Styler) matchHasCompound(h *hasCompound, n *dom.Node) bool {
	if !matchCompound(&h.stripped, n, nil) {
		return false
	}
	for i := range h.full.Pseudos {
		p := &h.full.Pseudos[i]
		switch {
		case p.Name == "has":
			if !s.hasAny(p.Args, n) {
				return false
			}
		case p.Name == "not" && len(p.Args) == 1 && onlyHas(&p.Args[0]):
			if s.hasAny(p.Args[0].Parts[0].Pseudos[0].Args, n) {
				return false
			}
		case anyPseudo(Compound{Pseudos: h.full.Pseudos[i : i+1]}, isHas):
			if !matchPseudo(p, n, nil) {
				return false
			}
		}
	}
	return true
}

// onlyHas reports whether sel is a single :has().
func onlyHas(sel *Selector) bool {
	if len(sel.Parts) != 1 || sel.PseudoElem != "" {
		return false
	}
	c := &sel.Parts[0]
	return (c.Tag == "" || c.Tag == "*") && c.ID == "" && len(c.Classes) == 0 && len(c.Attrs) == 0 &&
		len(c.Pseudos) == 1 && c.Pseudos[0].Name == "has"
}

// hasAny is matchHas(args, n).
func (s *Styler) hasAny(args []Selector, n *dom.Node) bool {
	if s.has == nil {
		s.has = newHasIndex(s.rs.feat.has, s.root)
	}
	for i := range args {
		sel := &args[i]
		if len(sel.Combs) == 0 {
			continue
		}
		set, ok := s.has.set(subject(sel))
		if ok && len(set) == 0 {
			continue
		}
		if comb := sel.Combs[0]; ok && len(set) <= maxCandidates && comb != '+' && comb != '~' {
			for c := range set {
				if c != n && n.Contains(c) && MatchScope(*sel, c, n) {
					return true
				}
			}
			continue
		}
		if matchHas(args[i:i+1], n) {
			return true
		}
	}
	return false
}
