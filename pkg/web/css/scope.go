package css

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// Style rules for a part of a document (@scope, CSS Cascade 6).

// scoping is a @scope rule around others: they are for what is in an element
// that roots matches, unless it is in one that limits matches in there.
type scoping struct{ roots, limits []Selector }

// inScope stands for & and before selectors without it, right in a @scope.
const inScope = ":where(:scope)"

func scopeParents() *parents {
	p := &parents{scoped: true}
	sel, _ := parseSelector(inScope)
	p.add(inScope, sel, sel.Spec())
	return p
}

// parseScope reads a @scope rule in p, which is nil if no other rule is
// around it. One without a root, which is for where the sheet is, has no
// effect yet.
func parseScope(prelude, body string, p *parents, origin Origin, order *int) []Rule {
	in, to, ok := strings.Cut(strings.TrimSpace(prelude), "(")
	if strings.TrimSpace(in) != "" || !ok {
		return nil
	}
	list := func(s string, p *parents) ([]Selector, bool) {
		of := topParents(s)
		if p != nil {
			of = p.in(s)
		}
		for i := range of.sels {
			if of.sels[i].PseudoElem != "" {
				return nil, false
			}
		}
		return of.sels, len(of.sels) >= len(splitTop(s, ','))
	}
	end := closing(to)
	if end < 0 {
		return nil
	}
	sc := &scoping{}
	if sc.roots, ok = list(to[:end], p); !ok {
		return nil
	}
	if to = strings.TrimSpace(to[end+1:]); to != "" {
		if len(to) < 2 || !strings.EqualFold(to[:2], "to") {
			return nil
		}
		if to = strings.TrimSpace(to[2:]); !strings.HasPrefix(to, "(") || closing(to[1:]) != len(to)-2 {
			return nil
		}
		if sc.limits, ok = list(to[1:len(to)-1], scopeParents()); !ok {
			return nil
		}
	}
	var rules []Rule
	parseNested(body, scopeParents(), origin, order, &rules)
	for i := range rules {
		r := &rules[i]
		if len(r.Sel.Parts) == 0 {
			continue
		}
		if r.scopes == nil {
			r.traced = r.Sel
			r.traced.Parts = slices.Clone(r.Sel.Parts)
		}
		r.scopes = append([]*scoping{sc}, r.scopes...)
		if r.early == nil && len(r.Sel.Parts) > 0 {
			r.early = early(&r.Sel.Parts[len(r.Sel.Parts)-1])
		}
		sc.trace(&r.traced)
	}
	return rules
}

// closing is where the bracket that is open before s ends.
func closing(s string) int {
	open := 1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				return i
			}
		}
	}
	return -1
}

// trace makes of sel what tells which changes concern it: with the roots in
// place of :scope, and with all that the scope depends on.
func (sc *scoping) trace(sel *Selector) {
	var swap func(sel Selector) Selector
	swap = func(sel Selector) Selector {
		sel.Parts = slices.Clone(sel.Parts)
		for i := range sel.Parts {
			c := &sel.Parts[i]
			c.Pseudos = slices.Clone(c.Pseudos)
			for j := range c.Pseudos {
				p := &c.Pseudos[j]
				if p.Name == "scope" {
					*p = Pseudo{Name: "is", Args: sc.roots}
				} else if p.Name != "has" && len(p.Args) > 0 {
					p.Args = slices.Clone(p.Args)
					for k := range p.Args {
						p.Args[k] = swap(p.Args[k])
					}
				}
			}
		}
		return sel
	}
	*sel = swap(*sel)
	about := Pseudo{Name: "-in-scope"}
	for _, s := range slices.Concat(sc.roots, sc.limits) {
		about.Args = append(about.Args, s, Selector{
			Parts: append(slices.Clone(s.Parts), Compound{Tag: "*"}),
			Combs: append(slices.Clone(s.Combs), ' '),
		})
	}
	last := &sel.Parts[len(sel.Parts)-1]
	last.Pseudos = append(last.Pseudos, about)
}

// early is c without what depends on the root of a scope. To look for the roots
// of an element takes far longer than to see that a rule isn't for it.
func early(c *Compound) *Compound {
	e := *c
	e.Pseudos = nil
	for _, p := range c.Pseudos {
		if !anyPseudo(Compound{Pseudos: []Pseudo{p}}, func(p *Pseudo) bool {
			return p.Name == "scope" || p.Name == "has" || p.Name == "-in-scope" || isHost(p)
		}) {
			e.Pseudos = append(e.Pseudos, p)
		}
	}
	return &e
}

// eachRoot gives try the elements from n up that are roots of the innermost of
// scopes and have n in their scope, with the way to them, until it takes one.
func eachRoot(scopes []*scoping, n *dom.Node, try func(root *dom.Node, far int) bool) bool {
	if len(scopes) == 0 {
		return try(nil, 0)
	}
	sc := scopes[len(scopes)-1]
	far := 0
	for r := n; r != nil && r.Type == dom.TypeElement; r = r.Parent {
		if eachRoot(scopes[:len(scopes)-1], r, func(out *dom.Node, _ int) bool {
			if !MatchAnyScope(sc.roots, r, out) {
				return false
			}
			for m := n; len(sc.limits) > 0; m = m.Parent {
				if MatchAnyScope(sc.limits, m, r) {
					return false
				}
				if m == r {
					break
				}
			}
			return try(r, far)
		}) {
			return true
		}
		far++
	}
	return false
}

// Matches reports whether the rule is for n, media queries aside.
func (r *Rule) Matches(n *dom.Node) bool {
	_, ok := r.matches(n, nil)
	return ok
}

// matches is Matches in scope. near says how close the root of its @scope is:
// of rules that are as specific the one with the closest wins.
func (r *Rule) matches(n, scope *dom.Node) (near uint16, ok bool) {
	return r.matchesIn(nil, n, scope)
}

// scopeRoots are the roots that one element has in each @scope, found when the
// first rule asks for them: a scope has many rules.
type scopeRoots map[*scoping][]scopeRoot

type scopeRoot struct {
	at  *dom.Node
	far int
}

// matchesIn is matches with what is known of the roots of n, or nil.
func (r *Rule) matchesIn(known scopeRoots, n, scope *dom.Node) (near uint16, ok bool) {
	last := len(r.Sel.Parts) - 1
	if last < 0 {
		return 0, false
	}
	if r.scopes == nil {
		return 0, matchFrom(&r.Sel, last, n, scope)
	}
	if r.early != nil && !matchCompound(r.early, n, nil) {
		return 0, false
	}
	try := func(root *dom.Node, far int) bool {
		near = uint16(max(maxNear-far, 1))
		return matchFrom(&r.Sel, last, n, root)
	}
	if known == nil {
		ok = eachRoot(r.scopes, n, try)
		return near, ok
	}
	in := r.scopes[len(r.scopes)-1] // which is in the same others for each rule
	roots, ok := known[in]
	if !ok {
		eachRoot(r.scopes, n, func(root *dom.Node, far int) bool {
			roots = append(roots, scopeRoot{root, far})
			return false
		})
		known[in] = roots
	}
	for _, root := range roots {
		if try(root.at, root.far) {
			return near, true
		}
	}
	return 0, false
}

const maxNear = 1000

// at is c for elements that are so near to the root of its scope.
func (c *crule) at(near uint16) *crule {
	if near == 0 {
		return c
	}
	v := c.nearer[near]
	if v == nil {
		r, as := *c.r, *c
		r.near = near
		as.r = &r
		as.seq ^= uint32(near) << 22
		if v = &as; c.nearer == nil {
			c.nearer = map[uint16]*crule{}
		}
		c.nearer[near] = v
	}
	v.r.place = c.r.place // it may move when the media changes
	return v
}
