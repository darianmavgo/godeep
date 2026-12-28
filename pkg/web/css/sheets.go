package css

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// Block is a piece of a stylesheet that is added to a page's rules or taken
// from them as a whole: a sheet, or one rule of a sheet scripts work on.
type Block struct {
	Text   string
	source string // Text, without the rules around the sheet
	origin Origin
	owner  *dom.Node // the element of the sheet, or nil if a script made it
	alter  []func(*Block)
	read   bool
	rules  []Rule
	decls  int
	snaps  bool    // see Styler.Snaps
	parsed *parsed // what rules are of, if other sheets with the same text have them too
}

// NewBlock is a block of CSS text.
func NewBlock(text string, origin Origin) *Block {
	return &Block{Text: text, source: text, origin: origin}
}

// OwnedBy says which element the sheet of b belongs to. A @scope rule without a root is
// for what is in its parent. It returns b.
func (b *Block) OwnedBy(owner *dom.Node) *Block {
	b.owner = owner
	return b
}

// Implicit reports whether b may have a @scope rule without a root.
func (b *Block) Implicit() bool {
	return strings.Contains(b.Text, "@") && implicitScope.MatchString(b.Text)
}

var implicitScope = regexp.MustCompile(`(?i)@scope\s*(to\b|\{|/\*)`)

// all are the rules of b. It is parsed when they are first asked for: of the sheets in
// shadow trees that are alike only one has to be, and p has what others of the page are.
func (b *Block) all(p parsedSheets) []Rule {
	if !b.read {
		b.read = true
		if !alone && len(b.alter) == 0 && b.shares() {
			light := b.light()
			b.parsed = p.parse(b, light)
			b.rules, b.decls, b.snaps = b.parsed.rules, b.parsed.decls, b.parsed.snaps
			if light {
				b.rules = scopedTo(b.rules, b.owner.Parent)
			}
			return b.rules
		}
		b.rules = Parse(b.source, b.origin, &b.decls)
		b.snaps = snapIn(b.rules)
		ownedBy(b.rules, b.owner)
		for _, fn := range b.alter {
			fn(b)
		}
	}
	return b.rules
}

// then has fn change the rules once they are there.
func (b *Block) then(fn func(*Block)) {
	if b.read {
		if b.parsed != nil { // it needs rules of its own
			b.parsed, b.decls = nil, 0
			b.rules = Parse(b.source, b.origin, &b.decls)
			ownedBy(b.rules, b.owner)
		}
		fn(b)
		return
	}
	b.alter = append(b.alter, fn)
}

// SplitRules cuts a sheet into its top-level rules, without the comments.
func SplitRules(text string) []string {
	s := stripComments(text)
	var out []string
	for i := 0; i < len(s); {
		if isSpace(s[i]) || s[i] == '}' || s[i] == ';' {
			i++
			continue
		}
		start, end := i, len(s)
	scan:
		for ; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"', '\'':
				i = skipString(s, i) - 1
			case ';':
				if s[start] == '@' { // @import, @charset
					end = i + 1
					break scan
				}
			case '{':
				_, end = readBlock(s, i)
				break scan
			}
		}
		out = append(out, strings.TrimSpace(s[start:end]))
		i = end
	}
	return out
}

func skipString(s string, i int) int {
	for q := s[i]; i+1 < len(s); {
		i++
		switch s[i] {
		case '\\':
			i++
		case '\n':
			return i // it was not closed
		case q:
			return i + 1
		}
	}
	return len(s)
}

// ShadowSheets is asked for the stylesheets of a shadow tree, in cascade order. By default
// they are its style elements.
type ShadowSheets func(root *dom.Node) []*Block

// pool is what the sheets of the page share.
func (s *Styler) pool() parsedSheets {
	t := s.top()
	if t.parsed == nil {
		t.parsed = parsedSheets{}
	}
	return t.parsed
}

// joined makes one list of the rules of blocks. base is added to the order of the first.
func (s *Styler) joined(blocks []*Block, base int) []Rule {
	p, total, snaps := s.pool(), 0, false
	for _, b := range blocks {
		total += len(b.all(p))
		snaps = snaps || b.snaps
	}
	if snaps {
		s.top().snaps = true
	}
	rules := make([]Rule, 0, total)
	for _, b := range blocks {
		for _, r := range b.rules {
			r.base = base
			rules = append(rules, r)
		}
		base += b.decls
	}
	return rules
}

// SetSheets makes blocks, in cascade order, the rules of the document. If only
// a few differ from those the Styler has, the next Update restyles just the
// elements their rules match.
func (s *Styler) SetSheets(doc *dom.Node, blocks []*Block) {
	s.sheets++
	rules := s.joined(blocks, 0)
	total := len(rules)
	was := s.blocks
	s.blocks = append([]*Block(nil), blocks...)
	added, removed, ok := diffBlocks(was, blocks)
	s.stale += len(removed)
	if ok && s.built && (len(added)+len(removed))*4 < total+100 && s.stale < 4096 {
		var more features
		more.collect(added)
		if !more.opaque && s.swap(doc, rules, append(added, removed...), &more) {
			return
		}
	}
	rs := NewRuleSet(rules)
	rs.register(s.registered)
	if s.rs != nil {
		rs.darkMode, rs.darkModeSet = s.rs.darkMode, s.rs.darkModeSet
	}
	s.rs, s.built, s.stale = rs, false, 0
}

// swap replaces the rules and marks what the changed ones match. It reports
// false if everything must be restyled.
func (s *Styler) swap(doc *dom.Node, rules, changed []Rule, more *features) bool {
	// Changes to the document since the last Update are traced with what the
	// old rules look at. Update traces them again, which does no harm.
	if doc.StyleMarks != 0 {
		s.trace(doc)
		mutated := len(s.mutated) > 0
		s.mutated = s.mutated[:0]
		if mutated && s.rs.feat.opaque {
			return false
		}
	}
	rs := indexRules(nil, rules)
	rs.placeOn(s.on)
	if len(rs.registers) > 0 {
		on := make([]bool, len(rs.media))
		for i, m := range rs.media {
			on[i] = s.on.Matches(m)
		}
		rs.pickProps(on)
	}
	rs.register(s.registered)
	if !slices.Equal(rs.layers, s.rs.layers) || !maps.Equal(rs.props, s.rs.props) || !maps.Equal(rs.counts, s.rs.counts) || rs.foreign.count() != 0 || s.rs.foreign.count() != 0 {
		return false
	}
	rs.feat = s.rs.feat
	rs.darkMode, rs.darkModeSet = s.rs.darkMode, s.rs.darkModeSet
	fresh := rs.feat.merge(more)
	s.rs = rs
	s.root = doc
	if len(more.has) > 0 {
		s.has = nil // it knows the names that the old ones look for
	}
	s.shared = map[shareKey]*Style{} // they are found by rule numbers
	eval := func(media []string) []bool {
		on := make([]bool, len(media))
		for i, m := range media {
			on[i] = s.on.Matches(m)
		}
		return on
	}
	idx := indexRules(nil, changed)
	s.mediaOn = eval(idx.media)
	defer func() { s.mediaOn = eval(rs.media) }()
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		for _, c := range n.Children {
			if c.Type != dom.TypeElement {
				continue
			}
			rec := s.rec(c)
			if rec == nil || c.StyleMarks&dom.StyleNew != 0 {
				continue // computed from scratch, with all below it
			}
			if fresh {
				s.note(c, rec)
			}
			if !more.moved.none() {
				s.settled(c, rec) // the new conditions aren't part of it
			}
			// What the new rules match is found below.
			if len(more.has) > 0 {
				rec.has, _ = s.matchHasRules(c, rec.has)
			}
			if !rec.watched && more.empty.match(c) != restyleNone {
				s.watch(c, rec)
			}
			if rec.need != restyleTree {
				s.hits = s.hits[:0]
				s.match(&idx.main, c, nil)
				s.match(&idx.before, c, nil)
				s.match(&idx.after, c, nil)
				s.match(&idx.placeholder, c, nil)
				s.match(&idx.marker, c, nil)
				s.match(&idx.bars, c, nil)
				if len(s.hits) > 0 {
					rec.need = restyleSelf
					c.MarkStyle(dom.StyleAttr)
				}
			}
			if len(c.Children) > 0 {
				s.filter.add(c, 1)
				walk(c)
				s.filter.add(c, ^uint16(0))
			}
		}
	}
	walk(doc)
	return true
}

// diffBlocks finds the rules only one of two lists of blocks has. ok is false
// if the blocks both have are in another order.
func diffBlocks(old, now []*Block) (added, removed []Rule, ok bool) {
	for len(old) > 0 && len(now) > 0 && old[0] == now[0] {
		old, now = old[1:], now[1:]
	}
	for len(old) > 0 && len(now) > 0 && old[len(old)-1] == now[len(now)-1] {
		old, now = old[:len(old)-1], now[:len(now)-1]
	}
	in := make(map[*Block]bool, len(now))
	for _, b := range now {
		in[b] = true
	}
	var kept []*Block
	for _, b := range old {
		if in[b] {
			kept = append(kept, b)
			delete(in, b)
		} else {
			removed = append(removed, b.rules...)
		}
	}
	for _, b := range now {
		if in[b] {
			added = append(added, b.rules...)
			continue
		}
		if len(kept) == 0 || kept[0] != b {
			return nil, nil, false
		}
		kept = kept[1:]
	}
	return added, removed, len(kept) == 0
}

// merge adds what o looks at to f, and reports whether that is anything new in
// names.
func (f *features) merge(o *features) (fresh bool) {
	names := func(to, from map[string]featUse) {
		for k, u := range from {
			if to[k]&u != u {
				to[k] |= u
				fresh = true
			}
		}
	}
	names(f.class, o.class)
	names(f.id, o.id)
	names(f.attr, o.attr)
	f.mergeUnder(o)
	f.moved.merge(&o.moved)
	f.empty.merge(&o.empty)
	if len(o.has) > 0 {
		f.has = append(f.has[:len(f.has):len(f.has)], o.has...)
		f.anchors = newAnchors(f.has)
		f.hasSibling = f.hasSibling || o.hasSibling
	}
	f.siblings = f.siblings || o.siblings
	if o.stateUsed != 0 {
		f.stateUsed |= o.stateUsed
		if f.state == nil {
			f.state = map[string][]stateCompound{}
		}
		for k, l := range o.state {
			for _, sc := range l {
				f.count++
				sc.hash = stateHash(f.count)
				f.state[k] = append(f.state[k], sc)
			}
		}
		fresh = true // names has them in its hashes
	}
	return fresh
}
