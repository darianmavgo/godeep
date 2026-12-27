package css

import (
	"regexp"
	"weak"
)

// Components bring the same sheet again and again, each in its own shadow tree: the
// developer tools have 19 MB of them, of which 0.3 MB differ. As in Chromium, sheets of a
// page with the same text share what was parsed. Nobody changes it.

// parsed are the rules of a text.
type parsed struct {
	rules []Rule
	decls int
}

type parsedKey struct {
	text   string
	origin Origin
}

// parsedSheets has what the sheets of a page share, for as long as one uses it.
type parsedSheets map[parsedKey]weak.Pointer[parsed]

// parse are the rules of b, which others may have as well.
func (s parsedSheets) parse(b *Block) *parsed {
	key := parsedKey{b.source, b.origin}
	if p := s[key].Value(); p != nil {
		return p
	}
	p := &parsed{}
	p.rules = Parse(b.source, b.origin, &p.decls)
	ownedBy(p.rules, b.owner)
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

// shares reports whether the rules of b say the same for each sheet with its text. In the
// document those of a @scope know the element that they are in, and a @layer without a name
// is another one in each sheet.
func (b *Block) shares() bool {
	if ownLayer.MatchString(b.source) {
		return false
	}
	in := b.owner != nil && (b.owner.Parent == nil || b.owner.Parent.ShadowHost == nil)
	return !in || !ownScope.MatchString(b.source)
}

var (
	ownLayer = regexp.MustCompile(`(?i)@layer\s*(\{|/\*)`)
	ownScope = regexp.MustCompile(`(?i)@scope`)
)
