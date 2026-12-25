package css

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// How the rules of a shadow tree and of the tree around it reach each other
// (CSS Scoping): a tree's own rules style its host (:host) and what the host
// has in the tree's slots (::slotted), and the rules around it style the parts
// it shows (::part). In a Selector, ::slotted and ::part are a compound of
// their own, behind one of these combinators.
const (
	combSlotted = '/' // from what is in a slot to the slot
	combPart    = '|' // from a part to the host
)

// foreign are the rules of a tree for elements of another, and own those that
// go through the host to a part of the tree itself (":host::part(x)").
type foreign struct {
	host, slotted, part, own [3]ruleIndex // for the element, its ::before and ::after
	context                  bool         // some rule asks what is around the host
}

func (f *foreign) none(idx *[3]ruleIndex) bool {
	return idx[0].count+idx[1].count+idx[2].count == 0
}

func (f *foreign) count() (n int) {
	for _, l := range [4]*[3]ruleIndex{&f.host, &f.slotted, &f.part, &f.own} {
		for i := range l {
			n += l[i].count
		}
	}
	return n
}

func isHost(p *Pseudo) bool { return p.Name == "host" || p.Name == "host-context" }

// asksHost reports whether c can match the host of the tree its rule is in.
func asksHost(c *Compound) bool {
	for i := range c.Pseudos {
		p := &c.Pseudos[i]
		if isHost(p) {
			return true
		}
		if p.Name == "is" || p.Name == "where" {
			for j := range p.Args {
				if parts := p.Args[j].Parts; asksHost(&parts[len(parts)-1]) {
					return true
				}
			}
		}
	}
	return false
}

// asksScope reports whether c can match the root of a @scope that is the host.
func asksScope(c *Compound) bool {
	return slices.ContainsFunc(c.Pseudos, func(p Pseudo) bool {
		return p.Name == "scope" || (p.Name == "is" || p.Name == "where") && slices.ContainsFunc(p.Args, func(s Selector) bool {
			return asksScope(&s.Parts[len(s.Parts)-1])
		})
	})
}

// add files c if it is for elements of another tree.
func (f *foreign) add(c *crule) bool {
	sel := &c.r.Sel
	at := slices.Index([]string{"", "before", "after"}, sel.PseudoElem)
	last := len(sel.Parts) - 1
	if last < 0 {
		return false
	}
	for i := range sel.Parts {
		f.context = f.context || anyPseudo(sel.Parts[i], func(p *Pseudo) bool { return p.Name == "host-context" })
	}
	var idx *[3]ruleIndex
	both := false
	origin := OriginInner
	switch {
	case last > 0 && sel.Combs[last-1] == combSlotted:
		idx = &f.slotted
	case last > 0 && sel.Combs[last-1] == combPart && asksHost(&sel.Parts[last-1]):
		idx, origin = &f.own, OriginAuthor
	case last > 0 && sel.Combs[last-1] == combPart:
		idx, origin = &f.part, OriginOuter
	case asksHost(&sel.Parts[last]):
		idx = &f.host
	case asksScope(&sel.Parts[last]) && slices.ContainsFunc(c.r.scopes, func(sc *scoping) bool { return sc.here }):
		idx, both = &f.host, true // the host or an element of the tree is the root
	default:
		return false
	}
	if at < 0 {
		return !both // nothing that is drawn
	}
	if both {
		of := *c
		c = &of
	}
	r := *c.r
	if r.Origin == OriginAuthor {
		r.Origin = origin
	}
	c.r, c.nanc = &r, 0 // the ancestors are those of another tree
	idx[at].add(c)
	c.simple = false
	return !both
}

// inner returns the Styler of the shadow tree of n, and whether it is new.
func (s *Styler) inner(n *dom.Node, rec *record) (sub *Styler, fresh bool) {
	css := s.shadowCSS(n.ShadowRoot)
	if rec.shadow != nil && rec.shadowRoot == n.ShadowRoot && rec.shadowCSS == css {
		return rec.shadow, false
	}
	if rec.shadow != nil {
		for k := range rec.shadow.Styles {
			delete(s.Styles, k)
		}
	}
	if s.ruleSets == nil {
		s.ruleSets = map[string]*RuleSet{}
	}
	rs := s.ruleSets[css]
	if rs == nil {
		ua, order := uaRules()
		own := Parse(css, OriginAuthor, &order)
		eachHere(own, func(sc *scoping) {
			if sc.sheet != 0 && s.Owner != nil {
				sc.owner = s.Owner(sc.sheet)
			}
		})
		if n.Quirks() {
			foldNames(own)
		}
		rs = NewRuleSet(append(ua[:len(ua):len(ua)], own...))
		if len(s.ruleSets) > 256 {
			clear(s.ruleSets)
		}
		s.ruleSets[css] = rs
	}
	if s.rs.darkModeSet {
		rs.SetDarkMode(s.on.Dark)
	}
	sub = NewStyler(rs)
	sub.ruleSets, sub.Shadow, sub.outer, sub.host = s.ruleSets, s.Shadow, s, n
	sub.Owner = s.Owner
	sub.rootFont, sub.remCache = s.rootFont, map[*declParsed]*remDecl{}
	sub.units, sub.on = s.units, s.on
	sub.evalMedia()
	s.inShadow |= rs.feat.stateUsed
	s.context = s.context || rs.foreign.context
	rec.shadow, rec.shadowRoot, rec.shadowCSS = sub, n.ShadowRoot, css
	return sub, true
}

// around calls fn with the Stylers of other trees that may have rules for n,
// their rules, and what a selector of theirs is matched in.
func (s *Styler) around(n *dom.Node, rec *record, fn func(of *Styler, idx *[3]ruleIndex, scope *dom.Node)) {
	use := func(of *Styler, idx *[3]ruleIndex, scope *dom.Node) {
		if !of.rs.foreign.none(idx) {
			fn(of, idx, scope)
		}
	}
	if n.ShadowRoot != nil && rec.shadow != nil {
		use(rec.shadow, &rec.shadow.rs.foreign.host, n.ShadowRoot)
	}
	for in, at := s, n; at != nil && at.Parent != nil && at.Parent.ShadowRoot != nil; at = at.AssignedSlot() {
		r := in.rec(at.Parent)
		if r == nil || r.shadow == nil {
			break
		}
		use(r.shadow, &r.shadow.rs.foreign.slotted, r.shadowRoot)
		in = r.shadow
	}
	if s.outer != nil && n.Get("part") != "" {
		use(s, &s.rs.foreign.own, n.Root())
		use(s.outer, &s.outer.rs.foreign.part, nil)
	}
}

// foreignNames is names for the rules of other trees.
func (s *Styler) foreignNames(n *dom.Node, rec *record) (h uint64) {
	add := func(of *Styler) {
		self, below, next := of.names(n)
		h = h*31 + self + below*3 + next*7 + 1
	}
	s.around(n, rec, func(of *Styler, _ *[3]ruleIndex, _ *dom.Node) {
		if n.ShadowRoot == nil || of != rec.shadow {
			add(of)
		}
	})
	if n.ShadowRoot != nil && rec.shadow != nil {
		add(rec.shadow) // it may only have rules like ":host([open]) p"
	}
	return h
}

// slots are the slots in the shadow tree under root by name.
func slots(root *dom.Node) map[string]*dom.Node {
	var m map[string]*dom.Node
	root.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "slot" {
			if name := n.Get("name"); m[name] == nil {
				if m == nil {
					m = map[string]*dom.Node{}
				}
				m[name] = n
			}
		}
	})
	return m
}

// slotted visits the children of host n, which inherit from the slot they
// are in. moved is set when something in the shadow tree changed.
func (s *Styler) slotted(n *dom.Node, st *Style, all, inherited, moved bool) {
	in := slots(n.ShadowRoot)
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			c.StyleMarks = 0
			continue
		}
		parent := st
		slot := in[c.Get("slot")]
		if slot != nil && s.Styles[slot] != nil {
			parent = s.Styles[slot]
		}
		again := inherited
		if moved && slot != nil && slot.Parent != nil && slot.Parent.ShadowRoot != nil {
			again = true // the slot is in another tree's slot, whose rules may have changed
		}
		if rec := s.rec(c); rec != nil && rec.from != parent {
			again = again || rec.from == nil || !rec.from.inheritEqual(parent)
		}
		s.element(c, parent, all || moved && s.asksAgain(slot, n), again)
		if rec := s.rec(c); rec != nil {
			rec.from = parent
		}
	}
}

// matchPart reports whether n shows itself as each of the names in p.
func matchPart(p *Pseudo, n *dom.Node) bool {
	have := strings.Fields(n.Get("part"))
	for _, name := range p.Args[0].Parts[0].Classes {
		if !slices.Contains(have, name) {
			return false
		}
	}
	return true
}

func matchAround(args []Selector, n *dom.Node) bool {
	for ; n != nil; n = n.Up() {
		if n.Type == dom.TypeElement && MatchAnyScope(args, n, nil) {
			return true
		}
	}
	return false
}

// reach appends the rules of other trees that match n to s.hits, or with at 1
// or 2 those of its ::before or ::after, and reports whether there are any.
func (s *Styler) reach(n *dom.Node, rec *record, at int) (found bool) {
	s.around(n, rec, func(of *Styler, idx *[3]ruleIndex, scope *dom.Node) {
		if idx[at].count == 0 {
			return
		}
		was := of.hits
		of.hits = nil
		of.match(&idx[at], n, scope)
		hits := of.hits
		of.hits = was // of may be s
		s.hits = append(s.hits, hits...)
		found = found || len(hits) > 0
	})
	return found
}
