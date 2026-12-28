package css

import (
	"regexp"
	"slices"
	"weak"

	"godeep/pkg/web/dom"
)

// Components bring the same sheet again and again, each in its own shadow tree: the
// developer tools have 19 MB of them, of which 0.3 MB differ. As in Chromium, sheets of a
// page with the same text share what was parsed. Nobody changes it.

// parsed are the rules of a text.
type parsed struct {
	rules []Rule
	decls int
	snaps bool // see Styler.Snaps
}

type parsedKey struct {
	text   string
	origin Origin
	light  bool // it has a @scope, and its element is no child of a shadow root
}

// parsedSheets has what the sheets of a page share, for as long as one uses it.
type parsedSheets map[parsedKey]weak.Pointer[parsed]

// parse are the rules of b, which others may have as well. With light those of a @scope
// don't know yet which element they are in.
func (s parsedSheets) parse(b *Block, light bool) *parsed {
	key := parsedKey{b.source, b.origin, light}
	if p := s[key].Value(); p != nil {
		return p
	}
	p := &parsed{}
	p.rules = Parse(b.source, b.origin, &p.decls)
	p.snaps = snapIn(p.rules)
	if !light {
		ownedBy(p.rules, b.owner)
	}
	if len(s)%256 == 255 {
		for k, w := range s {
			if w.Value() == nil {
				delete(s, k)
			}
		}
	}
	s[key] = weak.Make(p)
	return p
}

// shares reports whether the rules of b say the same for each sheet with its text: a @layer
// without a name is another one in each sheet.
func (b *Block) shares() bool { return !ownLayer.MatchString(b.source) }

// light reports whether the rules of a @scope in b know the element that they are in. Right
// in a shadow tree that is the host.
func (b *Block) light() bool {
	in := b.owner != nil && (b.owner.Parent == nil || b.owner.Parent.ShadowHost == nil)
	return in && ownScope.MatchString(b.source)
}

// scopedTo are rules with root as the root of each @scope without one. What they say is
// shared.
func scopedTo(rules []Rule, root *dom.Node) []Rule {
	own := map[*scoping]*scoping{}
	of := func(sc *scoping) *scoping {
		if !sc.implicit {
			return sc
		}
		if own[sc] == nil {
			c := *sc
			c.root = root
			own[sc] = &c
		}
		return own[sc]
	}
	if !slices.ContainsFunc(rules, func(r Rule) bool {
		return slices.ContainsFunc(r.scopes, func(sc *scoping) bool { return sc.implicit })
	}) {
		return rules
	}
	rules = slices.Clone(rules)
	for i := range rules {
		r := &rules[i]
		if r.scopes = slices.Clone(r.scopes); r.scopes != nil {
			for k, sc := range r.scopes {
				r.scopes[k] = of(sc)
			}
		}
	}
	return rules
}

var (
	ownLayer = regexp.MustCompile(`(?i)@layer\s*(\{|/\*)`)
	ownScope = regexp.MustCompile(`(?i)@scope`)
)
