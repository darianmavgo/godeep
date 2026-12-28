package css

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// Style rules for a part of a document (@scope, CSS Cascade 6).

// scoping is a @scope rule around others: they are for what is in an element
// that roots matches, unless it is in one that limits matches in there.
type scoping struct {
	roots, limits []Selector
	// implicit: it has no roots of its own. Its root is the parent of the element that the
	// sheet belongs to, or with whole the host of the shadow tree that the rule is in.
	implicit, whole bool
	root            *dom.Node
}

// inScope stands for & and before selectors without it, right in a @scope.
const inScope = ":where(:scope)"

func scopeParents() *parents {
	p := &parents{scoped: true}
	sel, _ := parseSelector(inScope)
	p.add(inScope, sel, sel.Spec())
	return p
}

// newScoping reads what is before the block of a @scope rule in p, which is nil if no
// other rule is around it.
func newScoping(prelude string, p *parents) (*scoping, bool) {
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
	to, ok := strings.TrimSpace(prelude), false
	sc := &scoping{implicit: !strings.HasPrefix(to, "(")}
	if !sc.implicit {
		end := closing(to[1:])
		if end < 0 {
			return nil, false
		}
		if sc.roots, ok = list(to[1:end+1], p); !ok {
			return nil, false
		}
		to = strings.TrimSpace(to[end+2:])
	}
	if to == "" {
		return sc, true
	}
	if len(to) < 2 || !strings.EqualFold(to[:2], "to") {
		return nil, false
	}
	if to = strings.TrimSpace(to[2:]); !strings.HasPrefix(to, "(") || closing(to[1:]) != len(to)-2 {
		return nil, false
	}
	sc.limits, ok = list(to[1:len(to)-1], scopeParents())
	return sc, ok
}

// parseScope reads a @scope rule in p.
func parseScope(prelude, body string, p *parents, origin Origin, order *int) []Rule {
	sc, ok := newScoping(prelude, p)
	if !ok {
		return nil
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
				if p.Name == "scope" && !sc.implicit {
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
	if len(about.Args) == 0 {
		return
	}
	last := &sel.Parts[len(sel.Parts)-1]
	last.Pseudos = append(last.Pseudos, about)
}

// ownedBy gives the @scope rules without a root theirs: the parent of the element that the
// sheet belongs to. In a shadow tree it is the host if the parent is the shadow root, or
// the sheet is adopted (owner is nil). It reports whether there are any.
func ownedBy(rules []Rule, owner *dom.Node) (any bool) {
	var root *dom.Node
	if owner != nil {
		root = owner.Parent
	}
	whole := owner == nil || root != nil && root.ShadowHost != nil
	seen := map[*scoping]bool{}
	for i := range rules {
		r := &rules[i]
		for k, sc := range r.scopes {
			last := k == len(r.scopes)-1
			if sc.implicit {
				any = true
				if sc.root = nil; !whole {
					sc.root = root
				}
				if sc.whole = whole; whole && last {
					r.Sel, r.traced = scopeIsHost(r.Sel), scopeIsHost(r.traced)
				}
			}
			if seen[sc] || !whole {
				continue
			}
			seen[sc] = true
			if sc.implicit {
				scopesAreHost(sc.limits)
			} else if k > 0 && r.scopes[k-1].implicit {
				scopesAreHost(sc.roots)
			}
		}
	}
	return any
}

func scopesAreHost(l []Selector) {
	for i := range l {
		l[i] = scopeIsHost(l[i])
	}
}

// scopeIsHost is sel with :host for :scope.
func scopeIsHost(sel Selector) Selector {
	sel.Parts = slices.Clone(sel.Parts)
	for i := range sel.Parts {
		c := &sel.Parts[i]
		c.Pseudos = slices.Clone(c.Pseudos)
		for j := range c.Pseudos {
			p := &c.Pseudos[j]
			if p.Name == "scope" {
				p.Name = "host"
				continue
			}
			p.Args = slices.Clone(p.Args)
			scopesAreHost(p.Args)
		}
	}
	return sel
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
// scopes and have n in their scope, with the way to them, until it takes one. scope is what
// a rule in no @scope is matched in, and so is one for all of a shadow tree. in is where
// the rules are used.
func eachRoot(scopes []*scoping, in places, n, scope *dom.Node, try func(root *dom.Node, far int) bool) bool {
	if len(scopes) == 0 {
		return try(scope, 0)
	}
	sc := scopes[len(scopes)-1]
	if sc.whole {
		return eachWhole(scopes, n, scope, try)
	}
	far := 0
	for r := n; r != nil && r.Type == dom.TypeElement; r = r.Parent {
		if sc.implicit && in.of(r) != sc.root {
			far++
			continue
		}
		if eachRoot(scopes[:len(scopes)-1], in, r, scope, func(out *dom.Node, _ int) bool {
			if !sc.implicit && !MatchAnyScope(sc.roots, r, out) {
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

// eachWhole is eachRoot for a scope that is all of a shadow tree: its root is the host.
func eachWhole(scopes []*scoping, n, scope *dom.Node, try func(root *dom.Node, far int) bool) bool {
	for _, out := range scopes[:len(scopes)-1] {
		if !out.whole { // the host is in no scope that begins in the tree
			return false
		}
	}
	if isHostIn(n, scope) {
		return try(scope, 0)
	}
	far := 1
	for m := n; m.ShadowHost == nil; m = m.Parent {
		if m.Parent == nil {
			return false // not in a shadow tree
		}
		for _, sc := range scopes {
			if m.Type == dom.TypeElement && MatchAnyScope(sc.limits, m, scope) {
				return false
			}
		}
		far++
	}
	return try(scope, far)
}

// Matches reports whether the rule is for n, media queries aside.
func (r *Rule) Matches(n *dom.Node) bool {
	_, ok := r.matches(n, nil)
	return ok
}

// matches is Matches in scope. near says how close the root of its @scope is:
// of rules that are as specific the one with the closest wins.
func (r *Rule) matches(n, scope *dom.Node) (near uint16, ok bool) {
	return r.matchesIn(nil, nil, n, scope)
}

// scopeRoots are the roots that one element has in each @scope, found when the
// first rule asks for them: a scope has many rules.
type scopeRoots map[*scoping][]scopeRoot

type scopeRoot struct {
	at  *dom.Node
	far int
}

// places are the elements of a tree that stand for those of another, which the @scope rules
// without a root were made for.
type places map[*dom.Node]*dom.Node

func placesOf(here, there []*dom.Node) places {
	if slices.Equal(here, there) {
		return nil
	}
	m := places{}
	for i, n := range here {
		m[n] = there[i]
	}
	return m
}

func (p places) of(n *dom.Node) *dom.Node {
	if at := p[n]; at != nil {
		return at
	}
	return n
}

// matchesIn is matches in a tree with what is known of the roots of n, or nil.
func (r *Rule) matchesIn(known scopeRoots, in places, n, scope *dom.Node) (near uint16, ok bool) {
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
		ok = eachRoot(r.scopes, in, n, scope, try)
		return near, ok
	}
	inner := r.scopes[len(r.scopes)-1] // which is in the same others for each rule
	roots, ok := known[inner]
	if !ok {
		eachRoot(r.scopes, in, n, scope, func(root *dom.Node, far int) bool {
			roots = append(roots, scopeRoot{root, far})
			return false
		})
		known[inner] = roots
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
