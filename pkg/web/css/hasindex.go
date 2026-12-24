package css

import "godeep/pkg/web/dom"

// hasIndex finds the elements that the arguments of :has() may be about, so
// that a rule such as body:has([role=dialog]) doesn't look through the
// document after every change.
type hasIndex struct {
	class, id, tag, attr map[string]*hasSet
}

// hasSet are the elements with one name.
type hasSet struct {
	nodes map[*dom.Node]struct{}
	// above are the elements that have one of nodes below them. It is made
	// for one pass over the document (gen), once enough elements have asked.
	above map[*dom.Node]struct{}
	gen   uint32
	asked int
}

// maxAsked is how many elements look through a set before above is made.
const maxAsked = 4

// below reports whether one of the set may be below n.
func (h *hasSet) below(n *dom.Node, gen uint32) bool {
	if h.gen != gen {
		h.gen, h.asked, h.above = gen, 0, nil
	}
	if h.above == nil {
		if h.asked++; h.asked <= maxAsked {
			return true
		}
		h.above = map[*dom.Node]struct{}{}
		for c := range h.nodes {
			for p := c.Parent; p != nil; p = p.Parent {
				if _, ok := h.above[p]; ok {
					break
				}
				h.above[p] = struct{}{}
			}
		}
	}
	_, ok := h.above[n]
	return ok
}

func (h *hasSet) add(n *dom.Node)    { h.nodes[n], h.gen = struct{}{}, 0 }
func (h *hasSet) remove(n *dom.Node) { delete(h.nodes, n); h.gen = 0 }

// anchors are the compounds with :has() by a name that the element itself
// needs, so that each element tries only those that may match it.
type anchors struct {
	class, id map[string][]int
	any       []int
}

func newAnchors(list []hasCompound) *anchors {
	a := &anchors{class: map[string][]int{}, id: map[string][]int{}}
	for i := range list {
		switch c := &list[i].stripped; {
		case c.ID != "":
			a.id[c.ID] = append(a.id[c.ID], i)
		case len(c.Classes) > 0:
			a.class[c.Classes[0]] = append(a.class[c.Classes[0]], i)
		default:
			a.any = append(a.any, i)
		}
	}
	return a
}

// each calls fn once with each compound that may match n.
func (a *anchors) each(n *dom.Node, fn func(i int)) {
	for _, i := range a.any {
		fn(i)
	}
	if len(a.id) > 0 {
		for _, i := range a.id[n.Get("id")] {
			fn(i)
		}
	}
	if len(a.class) > 0 {
		eachClass(n.Get("class"), func(c string) {
			for _, i := range a.class[c] {
				fn(i)
			}
		})
	}
}

// maxCandidates is how many elements are tried one by one. With more of them,
// looking below the anchor finds one sooner.
const maxCandidates = 64

// subject is the compound of sel that is about the element :has() looks for.
func subject(sel *Selector) *Compound { return &sel.Parts[len(sel.Parts)-1] }

// set returns the elements with the rarest-looking name c asks for, and nil if
// it asks for none or for one that isn't in the index.
func (x *hasIndex) set(c *Compound) *hasSet {
	switch {
	case c.ID != "":
		return x.id[c.ID]
	case len(c.Classes) > 0:
		return x.class[c.Classes[0]]
	case len(c.Attrs) > 0:
		return x.attr[c.Attrs[0].Name]
	case c.Tag != "" && c.Tag != "*":
		return x.tag[c.Tag]
	}
	return nil
}

// newHasIndex indexes what is below root for the :has() in list.
func newHasIndex(list []hasCompound, root *dom.Node) *hasIndex {
	x := &hasIndex{}
	want := func(m *map[string]*hasSet, name string) {
		if *m == nil {
			*m = map[string]*hasSet{}
		}
		if (*m)[name] == nil {
			(*m)[name] = &hasSet{nodes: map[*dom.Node]struct{}{}}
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
		s.add(n)
	}
	if len(x.id) > 0 {
		if s := x.id[n.Get("id")]; s != nil {
			s.add(n)
		}
	}
	if len(x.class) > 0 {
		eachClass(n.Get("class"), func(c string) {
			if s := x.class[c]; s != nil {
				s.add(n)
			}
		})
	}
	for name, s := range x.attr {
		if n.HasAttr(name) {
			s.add(n)
		}
	}
}

func (x *hasIndex) remove(n *dom.Node) {
	for _, m := range []map[string]*hasSet{x.class, x.id, x.attr} {
		for _, s := range m {
			if _, ok := s.nodes[n]; ok {
				s.remove(n)
			}
		}
	}
	if s := x.tag[n.Tag]; s != nil {
		s.remove(n)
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
		set := s.has.set(subject(sel))
		if set != nil && len(set.nodes) == 0 {
			continue
		}
		comb := sel.Combs[0]
		if comb == '>' && len(sel.Parts) == 2 {
			set = nil // only the children are looked at
		}
		if set != nil && comb != '+' && comb != '~' {
			if !set.below(n, s.gen) {
				continue
			}
			if len(set.nodes) <= maxCandidates {
				for c := range set.nodes {
					if c != n && n.Contains(c) && MatchScope(*sel, c, n) {
						return true
					}
				}
				continue
			}
		}
		if matchHas(args[i:i+1], n) {
			return true
		}
	}
	return false
}
