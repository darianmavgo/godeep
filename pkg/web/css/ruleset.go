package css

import (
	"strings"

	"godeep/pkg/web/dom"
)

// crule is a rule prepared for matching.
type crule struct {
	r     *Rule
	seq   uint32
	media int32 // index into RuleSet.media, or -1
	// anc are hashes of names that ancestors of a match must carry, so the
	// ancestor filter can reject the rule without walking up the tree.
	anc    [4]uint32
	nanc   uint8
	in     []containerQuery
	simple bool // being found through the index already proves the match
}

// ruleIndex files rules by one feature of the rightmost compound (as Blink's
// RuleSet does), so an element only looks at rules that could match it.
type ruleIndex struct {
	byID      map[string][]*crule
	byClass   map[string][]*crule
	byAttr    map[string][]*crule
	byTag     map[string][]*crule
	universal []*crule
	count     int
}

func (idx *ruleIndex) add(c *crule) {
	idx.count++
	put := func(m *map[string][]*crule, k string) {
		if *m == nil {
			*m = map[string][]*crule{}
		}
		(*m)[k] = append((*m)[k], c)
	}
	parts := c.r.Sel.Parts
	if len(parts) == 0 {
		return // never matches
	}
	key := &parts[len(parts)-1]
	bare := len(parts) == 1 && len(key.Attrs) == 0 && len(key.Pseudos) == 0
	hasTag := key.Tag != "" && key.Tag != "*"
	switch {
	case key.ID != "":
		c.simple = bare && !hasTag && len(key.Classes) == 0
		put(&idx.byID, key.ID)
	case len(key.Classes) > 0:
		c.simple = bare && !hasTag && len(key.Classes) == 1
		put(&idx.byClass, key.Classes[0])
	case hasTag:
		c.simple = bare
		put(&idx.byTag, key.Tag)
	case len(key.Attrs) > 0:
		put(&idx.byAttr, strings.ToLower(key.Attrs[0].Name))
	default:
		c.simple = bare
		idx.universal = append(idx.universal, c)
	}
}

// eachClass calls fn for every distinct class name in a class attribute.
func eachClass(attr string, fn func(string)) {
	for i := 0; i < len(attr); {
		for i < len(attr) && isSpace(attr[i]) {
			i++
		}
		start := i
		for i < len(attr) && !isSpace(attr[i]) {
			i++
		}
		if i > start && !dom.HasClassWord(attr[:start], attr[start:i]) {
			fn(attr[start:i])
		}
	}
}

// RuleSet holds a page's rules, indexed for matching, and what a change to
// the document can affect (see features).
type RuleSet struct {
	rules                                                         []Rule
	main, before, after, placeholder, marker, backdrop, selection ruleIndex
	foreign                                                       foreign
	layers                                                        []string            // from the weakest on
	media                                                         []string            // distinct @media queries
	frames                                                        []*crule            // the @keyframes rules
	props                                                         map[string]Property // of the @property rules
	feat                                                          features
	darkMode                                                      bool
	room                                                          bool // a length is in parts of a container
	darkModeSet                                                   bool
}

// NewRuleSet builds an indexed RuleSet from rules.
func NewRuleSet(rules []Rule) *RuleSet {
	rs := indexRules(rules)
	rs.feat.collect(rules)
	rs.feat.anchors = newAnchors(rs.feat.has)
	return rs
}

func indexRules(rules []Rule) *RuleSet {
	rs := &RuleSet{rules: rules, layers: placeLayers(rules)}
	mediaIdx := map[string]int32{}
	compiled := make([]crule, len(rules))
	for i := range rules {
		r := &rules[i]
		c := &compiled[i]
		c.r, c.seq, c.media = r, uint32(i), -1
		c.in = r.In
		for j := range r.Decls {
			if d := r.Decls[j].parsed; d != nil && d.room {
				rs.room = true
				break
			}
		}
		if r.Media != "" {
			m, ok := mediaIdx[r.Media]
			if !ok {
				m = int32(len(rs.media))
				mediaIdx[r.Media] = m
				rs.media = append(rs.media, r.Media)
			}
			c.media = m
		}
		if r.prop != "" {
			if rs.props == nil {
				rs.props = map[string]Property{}
			}
			rs.props[r.prop] = r.reg // the last one counts
			continue
		}
		if r.frames != nil {
			rs.frames = append(rs.frames, c)
			continue
		}
		for j := len(r.Sel.Combs) - 1; j >= 0 && int(c.nanc) < len(c.anc); j-- {
			if r.Sel.Combs[j] != ' ' && r.Sel.Combs[j] != '>' {
				continue
			}
			part := &r.Sel.Parts[j]
			add := func(h uint32) {
				if int(c.nanc) < len(c.anc) {
					c.anc[c.nanc] = h
					c.nanc++
				}
			}
			if part.ID != "" {
				add(nameHash('#', part.ID))
			}
			for _, cl := range part.Classes {
				add(nameHash('.', cl))
			}
			if part.Tag != "" && part.Tag != "*" {
				add(nameHash('<', part.Tag))
			}
		}
		if rs.foreign.add(c) {
			continue
		}
		switch r.Sel.PseudoElem {
		case "":
			rs.main.add(c)
		case "before":
			rs.before.add(c)
		case "after":
			rs.after.add(c)
		case "placeholder":
			rs.placeholder.add(c)
		case "marker":
			rs.marker.add(c)
		case "backdrop":
			rs.backdrop.add(c)
		case "selection":
			rs.selection.add(c)
		}
	}
	return rs
}

// SetDarkMode overrides prefers-color-scheme evaluation for this RuleSet.
func (rs *RuleSet) SetDarkMode(dark bool) {
	if rs == nil {
		return
	}
	rs.darkMode = dark
	rs.darkModeSet = true
}

// DarkMode reports whether prefers-color-scheme: dark is active for this RuleSet.
func (rs *RuleSet) DarkMode() bool {
	if rs != nil && rs.darkModeSet {
		return rs.darkMode
	}
	return DarkMode()
}

// Apply computes a style for every element in doc.
func (rs *RuleSet) Apply(doc *dom.Node) map[*dom.Node]*Style {
	s := NewStyler(rs)
	s.Update(doc)
	return s.Styles
}

// Apply computes a style for every element, parent before child.
func Apply(doc *dom.Node, rules []Rule) map[*dom.Node]*Style {
	return NewRuleSet(rules).Apply(doc)
}

func nameHash(kind byte, s string) uint32 {
	h := (uint32(2166136261) ^ uint32(kind)) * 16777619
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return h ^ h>>15
}

// ancestorFilter is a counting Bloom filter of the tags, ids and classes on
// the path from the root to the element being styled.
type ancestorFilter [4096]uint16

func (f *ancestorFilter) add(n *dom.Node, by uint16) {
	put := func(h uint32) {
		f[h&4095] += by
		f[h>>12&4095] += by
	}
	put(nameHash('<', n.Tag))
	if id := n.Get("id"); id != "" {
		put(nameHash('#', id))
	}
	if cl := n.Get("class"); cl != "" {
		eachClass(cl, func(c string) { put(nameHash('.', c)) })
	}
}

func (f *ancestorFilter) mayMatch(c *crule) bool {
	for _, h := range c.anc[:c.nanc] {
		if f[h&4095] == 0 || f[h>>12&4095] == 0 {
			return false
		}
	}
	return true
}

// features says which changes to the document can change which styles. It is
// the counterpart of Blink's RuleFeatureSet, one level coarser: a change is
// traced to elements, not to properties.
type features struct {
	// Names some selector tests. A change to any other class, id or
	// attribute styles nothing.
	class, id, attr map[string]featUse
	// moved are compounds whose match depends on an element's siblings
	// (:first-child, or right of + and ~).
	moved placedSet
	// empty are compounds with :empty, without it.
	empty compoundSet
	// has are compounds with :has(), with it (full) and without.
	has        []hasCompound
	anchors    *anchors // of has
	hasSibling bool     // some :has() looks at following siblings
	siblings   bool     // some selector uses + or ~
	// state are compounds with :hover and the like, without what else about
	// them can change unseen.
	state     map[string][]stateCompound // by their id, class or tag
	stateUsed dom.State
	count     uint64
	// opaque: a selector nests such conditions where they can't be traced, so
	// every change restyles the document.
	opaque bool
}

type featUse uint8

const (
	useSelf  featUse = 1 << iota // tested on the styled element or in :has()
	useBelow                     // tested on an ancestor of the styled element
	useNext                      // tested on an earlier sibling
)

type hasCompound struct {
	full, stripped Compound
	below          bool
}

type stateCompound struct {
	c    Compound
	bits dom.State
	u    featUse
	hash uint64
}

// compoundSet finds the compounds that match an element.
type compoundSet struct {
	byKey map[string][]looseCompound
	any   []looseCompound
}

type looseCompound struct {
	c     Compound
	below bool // it styles descendants of what it matches
}

// bucket is a name that whatever matches c has, or "".
func (c *Compound) bucket() string {
	switch {
	case c.ID != "":
		return "#" + c.ID
	case len(c.Classes) > 0:
		return "." + c.Classes[0]
	case c.Tag != "" && c.Tag != "*":
		return c.Tag
	}
	return ""
}

func (cs *compoundSet) add(c Compound, below bool) {
	lc := looseCompound{c, below}
	key := c.bucket()
	if key == "" {
		cs.any = append(cs.any, lc)
		return
	}
	if cs.byKey == nil {
		cs.byKey = map[string][]looseCompound{}
	}
	cs.byKey[key] = append(cs.byKey[key], lc)
}

func (cs *compoundSet) none() bool { return len(cs.byKey) == 0 && len(cs.any) == 0 }

// match reports how much of n must be restyled when the condition that was
// left out of the compounds may have changed.
func (cs *compoundSet) match(n *dom.Node) restyle {
	need := restyleNone
	try := func(list []looseCompound) {
		for i := range list {
			if need == restyleTree || need == restyleSelf && !list[i].below {
				continue
			}
			if matchCompound(&list[i].c, n, nil) {
				need = restyleSelf
				if list[i].below {
					need = restyleTree
				}
			}
		}
	}
	try(cs.any)
	if len(cs.byKey) > 0 {
		try(cs.byKey[n.Tag])
		if id := n.Get("id"); id != "" {
			try(cs.byKey["#"+id])
		}
		if cl := n.Get("class"); cl != "" {
			eachClass(cl, func(c string) { try(cs.byKey["."+c]) })
		}
	}
	return need
}

// placedSet finds the compounds that match an element where it is among its
// siblings.
type placedSet struct {
	byKey map[string][]placed
	any   []placed
	n     uint64
}

type placed struct {
	sel   Selector // the compound, after those about earlier siblings
	below bool     // it styles descendants of what it matches
	hash  uint64
}

// spread makes a hash of a small number (splitmix64), such that no sum of a few
// is another one.
func spread(n uint64) uint64 {
	n *= 0x9E3779B97F4A7C15
	n = (n ^ n>>30) * 0xBF58476D1CE4E5B9
	n = (n ^ n>>27) * 0x94D049BB133111EB
	return n ^ n>>31
}

func (ps *placedSet) add(sel Selector, below bool) {
	ps.n++
	p := placed{sel, below, spread(ps.n)}
	key := subject(&sel).bucket()
	if key == "" {
		ps.any = append(ps.any, p)
		return
	}
	if ps.byKey == nil {
		ps.byKey = map[string][]placed{}
	}
	ps.byKey[key] = append(ps.byKey[key], p)
}

// merge adds the compounds of o to ps, and leaves in o what they are there.
func (ps *placedSet) merge(o *placedSet) {
	all := o.any
	for _, l := range o.byKey {
		all = append(all, l...)
	}
	from := ps.n
	for _, p := range all {
		ps.add(p.sel, p.below)
	}
	*o = placedSet{n: from}
	for _, p := range all {
		o.add(p.sel, p.below)
	}
}

func (ps *placedSet) none() bool { return len(ps.byKey) == 0 && len(ps.any) == 0 }

// place says which of the compounds match n: those that style n, and those
// that style what is below it.
func (ps *placedSet) place(n *dom.Node) (at place) {
	try := func(list []placed) {
		for i := range list {
			p := &list[i]
			if !matchFrom(&p.sel, len(p.sel.Parts)-1, n, nil) {
				continue
			}
			if p.below {
				at.below += p.hash
			} else {
				at.self += p.hash
			}
		}
	}
	try(ps.any)
	if len(ps.byKey) > 0 {
		try(ps.byKey[n.Tag])
		if n.NS != "" {
			if low := strings.ToLower(dom.Local(n.Tag)); low != n.Tag {
				try(ps.byKey[low])
			}
		}
		if id := n.Get("id"); id != "" {
			try(ps.byKey["#"+id])
		}
		if cl := n.Get("class"); cl != "" {
			eachClass(cl, func(c string) { try(ps.byKey["."+c]) })
		}
	}
	return at
}

// place sums up the compounds of a placedSet that match an element.
type place struct{ self, below uint64 }

// alwaysAttrs style an element without a selector naming them: inline style,
// presentational attributes, and the state pseudo-classes read.
var alwaysAttrs = map[string]featUse{
	"slot": useSelf, "part": useSelf,
	"style": useSelf, "dir": useSelf | useBelow, "lang": useSelf | useBelow, "bgcolor": useSelf, "width": useSelf, "height": useSelf, "frameborder": useSelf,
	"fill": useSelf, "stroke": useSelf, "stroke-width": useSelf, "fill-opacity": useSelf, "stroke-opacity": useSelf,
	"stroke-linecap": useSelf, "stroke-linejoin": useSelf, "stroke-miterlimit": useSelf, "stroke-dasharray": useSelf, "stroke-dashoffset": useSelf, "fill-rule": useSelf,
	"face": useSelf, "text": useSelf, "link": useSelf | useBelow, "background": useSelf, "clear": useSelf, "nowrap": useSelf, "rules": useSelf | useBelow, "frame": useSelf, "wrap": useSelf, "type": useSelf,
	"topmargin": useSelf, "leftmargin": useSelf, "marginwidth": useSelf, "marginheight": useSelf,
	"hspace": useSelf, "vspace": useSelf, "color": useSelf, "noshade": useSelf, "size": useSelf,
	"align": useSelf, "valign": useSelf, "cellpadding": useSelf | useBelow, "cellspacing": useSelf, "border": useSelf | useBelow, "bordercolor": useSelf | useBelow,
}

var pseudoAttrs = map[string][]string{
	"link": {"href"}, "any-link": {"href"}, "checked": {"checked", "selected"}, "open": {"open"},
	"disabled": {"disabled"}, "enabled": {"disabled"}, "placeholder-shown": {"placeholder", "value"},
	"required": {"required"}, "optional": {"required"},
	"read-only": {"readonly", "disabled", "type", "contenteditable"}, "read-write": {"readonly", "disabled", "type", "contenteditable"},
	"in-range": {"min", "max", "value", "type", "readonly", "disabled"}, "out-of-range": {"min", "max", "value", "type", "readonly", "disabled"},
}

func (f *features) collect(rules []Rule) {
	f.class, f.id, f.attr = map[string]featUse{}, map[string]featUse{}, map[string]featUse{}
	for k, u := range alwaysAttrs {
		f.attr[k] = u
	}
	for i := range rules {
		f.selector(&rules[i].Sel, 0, false)
	}
}

// selector notes what sel tests. outer is the use of the compound that holds
// this selector as an argument.
//
// A compound that is alone in an argument of :not(), :is() or :where() is a
// condition on the same element, and the compound that holds it covers it.
// Those of a longer argument are about other elements. They count like those
// of a rule's own selector, for all that the compound holding them does.
func (f *features) selector(sel *Selector, outer featUse, alone bool) {
	last := len(sel.Parts) - 1
	for i := range sel.Parts {
		u := outer
		if i == last {
			u |= useSelf
		}
		for j := i; j < last; j++ {
			if sel.Combs[j] != '+' && sel.Combs[j] != '~' {
				u |= useBelow
			}
		}
		if i < last && (sel.Combs[i] == '+' || sel.Combs[i] == '~') {
			u |= useNext
		}
		c := &sel.Parts[i]
		if i > 0 && (sel.Combs[i-1] == '+' || sel.Combs[i-1] == '~') {
			f.siblings = true
			j := i - 1
			for j > 0 && (sel.Combs[j-1] == '+' || sel.Combs[j-1] == '~') {
				j--
			}
			f.moved.add(Selector{Parts: sel.Parts[j : i+1], Combs: sel.Combs[j:i]}, u&useBelow != 0)
		}
		f.compound(c, u, alone)
	}
}

func (f *features) compound(c *Compound, u featUse, alone bool) {
	if c.ID != "" {
		f.id[c.ID] |= u
	}
	for _, cl := range c.Classes {
		f.class[cl] |= u
	}
	for _, a := range c.Attrs {
		f.attr[strings.ToLower(a.Name)] |= u
	}
	for i := range c.Pseudos {
		p := &c.Pseudos[i]
		for _, a := range pseudoAttrs[p.Name] {
			f.attr[a] |= u
		}
		if p.Name == "has" {
			continue
		}
		for j := range p.Args {
			f.selector(&p.Args[j], u, len(p.Args[j].Parts) == 1)
		}
	}
	if alone {
		return // the compound holding the argument covers it
	}
	f.stateful(*c, u)
	below := u&useBelow != 0
	if anyPseudo(*c, isMoving) {
		f.moved.add(Selector{Parts: []Compound{*c}}, below)
	}
	if anyPseudo(*c, isEmpty) {
		f.empty.add(strip(*c, isEmpty), below)
	}
	if anyPseudo(*c, isHas) {
		f.has = append(f.has, hasCompound{full: *c, stripped: strip(*c, isHas), below: below})
		eachHas(*c, func(p *Pseudo) {
			for j := range p.Args {
				arg := &p.Args[j]
				for k := range arg.Parts {
					f.hasArg(&arg.Parts[k])
				}
				for _, comb := range arg.Combs {
					if comb == '+' || comb == '~' {
						f.hasSibling = true
					}
				}
			}
		})
	}
}

// hasArg notes the names in a compound inside :has(): a change to one makes
// the element count as changed, and :has() is then tried again above it.
func (f *features) hasArg(c *Compound) {
	f.stateful(*c, useSelf)
	if anyPseudo(*c, isHas) {
		f.opaque = true
	}
	if c.ID != "" {
		f.id[c.ID] |= useSelf
	}
	for _, cl := range c.Classes {
		f.class[cl] |= useSelf
	}
	for _, a := range c.Attrs {
		f.attr[strings.ToLower(a.Name)] |= useSelf
	}
	for i := range c.Pseudos {
		for _, a := range pseudoAttrs[c.Pseudos[i].Name] {
			f.attr[a] |= useSelf
		}
		for j := range c.Pseudos[i].Args {
			for k := range c.Pseudos[i].Args[j].Parts {
				f.hasArg(&c.Pseudos[i].Args[j].Parts[k])
			}
		}
	}
}

// amongSiblings reports whether sel is a chain of siblings, as in :not(a + b).
func amongSiblings(sel *Selector) bool {
	for _, c := range sel.Combs {
		if c != '+' && c != '~' {
			return false
		}
	}
	return len(sel.Combs) > 0
}

// isMoving is for pseudo-classes that depend on the element's siblings.
func isMoving(p *Pseudo) bool {
	if p.Name != "has" {
		for i := range p.Args {
			if amongSiblings(&p.Args[i]) {
				return true
			}
		}
	}
	switch p.Name {
	case "first-child", "last-child", "only-child", "first-of-type", "last-of-type", "only-of-type",
		"nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		return true
	}
	return false
}
func isState(p *Pseudo) bool { return stateOf[p.Name] != 0 }

// stateful notes c if it asks about a state.
func (f *features) stateful(c Compound, u featUse) {
	var bits dom.State
	anyPseudo(c, func(p *Pseudo) bool {
		bits |= stateOf[p.Name]
		return false
	})
	if bits == 0 {
		return
	}
	f.stateUsed |= bits
	c = strip(c, func(p *Pseudo) bool { return isState(p) || isMoving(p) || isEmpty(p) || isHas(p) })
	f.addState(stateCompound{c: c, bits: bits, u: u})
}

func (f *features) addState(sc stateCompound) {
	if f.state == nil {
		f.state = map[string][]stateCompound{}
	}
	f.count++
	sc.hash = spread(f.count)
	key := sc.c.bucket()
	f.state[key] = append(f.state[key], sc)
}

// eachState calls fn for the compounds that a change of n's state is about.
func (f *features) eachState(n *dom.Node, fn func(*stateCompound)) {
	try := func(list []stateCompound) {
		for i := range list {
			if sc := &list[i]; sc.bits&n.State != 0 && matchCompound(&sc.c, n, nil) {
				fn(sc)
			}
		}
	}
	try(f.state[""])
	try(f.state[n.Tag])
	if id := n.Get("id"); id != "" {
		try(f.state["#"+id])
	}
	eachClass(n.Get("class"), func(c string) { try(f.state["."+c]) })
}

func isEmpty(p *Pseudo) bool { return p.Name == "empty" }
func isHas(p *Pseudo) bool   { return p.Name == "has" }

// anyPseudo reports whether c, or a one-compound argument of its :not() and
// :is(), has a pseudo-class that is accepts.
func anyPseudo(c Compound, is func(*Pseudo) bool) bool {
	for i := range c.Pseudos {
		p := &c.Pseudos[i]
		if is(p) {
			return true
		}
		if p.Name == "has" {
			continue
		}
		for j := range p.Args {
			if len(p.Args[j].Parts) == 1 && anyPseudo(p.Args[j].Parts[0], is) {
				return true
			}
		}
	}
	return false
}

func eachHas(c Compound, fn func(*Pseudo)) {
	for i := range c.Pseudos {
		p := &c.Pseudos[i]
		if p.Name == "has" {
			fn(p)
			continue
		}
		for j := range p.Args {
			for k := range p.Args[j].Parts {
				eachHas(p.Args[j].Parts[k], fn)
			}
		}
	}
}

// strip returns c without the pseudo-classes that depend on is, so that it
// matches every element c could match when only that condition changes.
func strip(c Compound, is func(*Pseudo) bool) Compound {
	var keep []Pseudo
	for i := range c.Pseudos {
		if !anyPseudo(Compound{Pseudos: c.Pseudos[i : i+1]}, is) {
			keep = append(keep, c.Pseudos[i])
		}
	}
	c.Pseudos = keep
	return c
}
