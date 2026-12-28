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
	asks                     hostContext  // with context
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

// add files c if it is for elements of another tree.
func (f *foreign) add(c *crule) bool {
	sel := &c.r.Sel
	at := slices.Index([]string{"", "before", "after"}, sel.PseudoElem)
	last := len(sel.Parts) - 1
	if last < 0 {
		return false
	}
	for i := range sel.Parts {
		anyPseudo(sel.Parts[i], func(p *Pseudo) bool {
			if p.Name == "host-context" {
				f.context = true
				f.asks.add(p.Args)
			}
			return false
		})
	}
	var idx *[3]ruleIndex
	origin := OriginInner
	switch {
	case last > 0 && sel.Combs[last-1] == combSlotted:
		idx, origin = &f.slotted, OriginSlotted
	case last > 0 && sel.Combs[last-1] == combPart && asksHost(&sel.Parts[last-1]):
		idx, origin = &f.own, OriginAuthor
	case last > 0 && sel.Combs[last-1] == combPart:
		idx, origin = &f.part, OriginOuter
	case asksHost(&sel.Parts[last]):
		idx = &f.host
	default:
		return false
	}
	if at < 0 {
		return true // nothing that is drawn
	}
	r := *c.r
	if r.Origin == OriginAuthor {
		r.Origin = origin
	}
	c.r, c.nanc = &r, 0 // the ancestors are those of another tree
	idx[at].add(c)
	c.simple = false
	return true
}

// lastOfEach is l without the blocks that come again later: all that they say is said there
// too, and counts for more. Only the order of layers comes from the first. The tools' grids
// have the sheets of each of their rows.
func lastOfEach(l []*Block) []*Block {
	type key struct {
		text   string
		origin Origin
		at     *dom.Node
	}
	seen := make(map[key]bool, len(l))
	keep := make([]bool, len(l))
	left := 0
	for i := len(l) - 1; i >= 0; i-- {
		k := key{l[i].Text, l[i].origin, nil}
		if o := l[i].owner; o != nil && o.Parent != nil && o.Parent.ShadowHost == nil && l[i].Implicit() {
			k.at = o.Parent
		}
		if keep[i] = !seen[k] || strings.Contains(k.text, "@layer"); keep[i] {
			left++
		}
		seen[k] = true
	}
	if left == len(l) {
		return l
	}
	out := make([]*Block, 0, left)
	for i, b := range l {
		if keep[i] {
			out = append(out, b)
		}
	}
	return out
}

// inner returns the Styler of the shadow tree of n, and whether it is new.
func (s *Styler) inner(n *dom.Node, rec *record) (sub *Styler, fresh bool) {
	blocks := s.shadowSheets(n.ShadowRoot)
	same := rec.shadow != nil && rec.shadowRoot == n.ShadowRoot
	if same && slices.Equal(rec.shadowSheets, blocks) {
		return rec.shadow, false
	}
	if same && onlyLeft(rec, blocks, n.ShadowRoot) {
		return rec.shadow, false
	}
	all := blocks
	blocks = lastOfEach(blocks)
	css, at := alike(blocks)
	if same && rec.shadowCSS == css && slices.Equal(rec.shadowAt, at) {
		rec.shadowSheets, rec.shadowIn = all, scopesOf(all, s.pool())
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
		rs = newRuleSet(ua, s.joined(blocks, order))
		rs.at = at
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
	sub.rootFont, sub.remCache = s.rootFont, map[*declParsed]*remDecl{}
	sub.units, sub.on = s.units, s.on
	sub.places = placesOf(at, rs.at)
	sub.evalMedia()
	if rs.starts {
		s.top().startsIn = true
	}
	s.inShadow |= rs.feat.stateUsed
	if s.context = s.context || rs.foreign.context; rs.foreign.context {
		s.top().asks.merge(&rs.foreign.asks)
	}
	rec.shadow, rec.shadowRoot, rec.shadowSheets, rec.shadowCSS, rec.shadowAt = sub, n.ShadowRoot, all, css, at
	rec.shadowIn = scopesOf(all, s.pool())
	return sub, true
}

// scopesOf is what each of l is for, if all its rules are for what is in one element: they
// are in a @scope without a root.
func scopesOf(l []*Block, p parsedSheets) []*dom.Node {
	var in []*dom.Node
	for i, b := range l {
		if o := b.owner; o == nil || o.Parent == nil || o.Parent.ShadowHost != nil || !b.Implicit() || slices.ContainsFunc(b.all(p), func(r Rule) bool {
			return len(r.scopes) == 0 || !r.scopes[0].implicit || r.Layer != "" || r.prop != "" || r.try != "" || r.count != nil || r.frames != nil
		}) {
			continue
		}
		if in == nil {
			in = make([]*dom.Node, len(l))
		}
		in[i] = b.owner.Parent
	}
	return in
}

// onlyLeft reports whether now has all the sheets of the tree under root but some that are
// for elements that are no longer in it. So nothing there changes, and the rules may stay: a
// grid of the tools has a sheet in each of its rows, which go one by one.
func onlyLeft(rec *record, now []*Block, root *dom.Node) bool {
	if rec.shadowIn == nil || len(now) >= len(rec.shadowSheets) {
		return false
	}
	for i, b := range rec.shadowSheets {
		if len(now) > 0 && now[0] == b {
			now = now[1:]
			continue
		}
		if at := rec.shadowIn[i]; at == nil || at.Root() == root {
			return false
		}
	}
	return len(now) == 0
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
