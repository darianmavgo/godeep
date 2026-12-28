package css

import (
	"strings"

	"godeep/pkg/web/dom"
	"sync/atomic"
)

// crule is a rule prepared for matching.
type crule struct {
	r     *Rule
	seq   uint32
	set   uint32 // the number of its RuleSet, which no other has
	media int32  // index into RuleSet.media, or -1
	// anc are hashes of names that ancestors of a match must carry, so the
	// ancestor filter can reject the rule without walking up the tree.
	anc    [4]uint32
	nanc   uint8
	in     []containerQuery
	nearer map[uint16]*crule // it, for elements so near to the root of its scope
	simple bool              // being found through the index already proves the match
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
	bare := len(parts) == 1 && len(key.Attrs) == 0 && len(key.Pseudos) == 0 && !key.NoNS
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
	ua                                                                                     []Rule      // before rules, and shared with other RuleSets
	at                                                                                     []*dom.Node // which its @scope rules without a root are for, see alike
	rules                                                                                  []Rule
	declared                                                                               map[string][]declared // see declIndex
	main, before, after, placeholder, marker, backdrop, selection, parts, lines, bars, lit ruleIndex
	foreign                                                                                foreign
	layers                                                                                 []string            // from the weakest on
	media                                                                                  []string            // distinct @media queries
	frames                                                                                 []*crule            // the @keyframes rules
	registers                                                                              []*crule            // the @property rules
	props                                                                                  map[string]Property // of those that count, see pickProps
	sheetProps                                                                             map[string]Property // those before Styler.Register
	counts                                                                                 map[string]*numeral // the @counter-style rules
	tries                                                                                  map[string][]Decl   // of the @position-try rules
	feat                                                                                   features
	layerMedia                                                                             bool // the order of layers may depend on the media
	darkMode                                                                               bool
	room                                                                                   bool // a length is in parts of a container
	darkModeSet                                                                            bool
	starts                                                                                 bool // it has @starting-style
}

// NewRuleSet builds an indexed RuleSet from rules.
func NewRuleSet(rules []Rule) *RuleSet { return newRuleSet(nil, rules) }

// newRuleSet is NewRuleSet with the rules of the browser before the others. It doesn't
// change those.
func newRuleSet(ua, rules []Rule) *RuleSet {
	rs := indexRules(ua, rules)
	rs.feat.collect(ua, rules)
	rs.feat.anchors = newAnchors(rs.feat.has)
	return rs
}

var ruleSets atomic.Uint32 // how many there have been

func indexRules(ua, rules []Rule) *RuleSet {
	rs := &RuleSet{ua: ua, rules: rules, layers: placeLayers(rules, nil)}
	mediaIdx := map[string]int32{}
	compiled := make([]crule, len(ua)+len(rules))
	set := ruleSets.Add(1)
	for i := range compiled {
		var r *Rule
		if i < len(ua) {
			r = &ua[i]
		} else {
			r = &rules[i-len(ua)]
		}
		c := &compiled[i]
		c.r, c.seq, c.set, c.media = r, uint32(i), set, -1
		c.in = r.In
		rs.starts = rs.starts || r.starts
		for j := range r.Decls {
			if d := r.Decls[j].parsed; d != nil && d.room {
				rs.room = true
				break
			}
		}
		if r.Media != "" {
			rs.layerMedia = rs.layerMedia || r.Layer != ""
			m, ok := mediaIdx[r.Media]
			if !ok {
				m = int32(len(rs.media))
				mediaIdx[r.Media] = m
				rs.media = append(rs.media, r.Media)
			}
			c.media = m
		}
		if r.prop != "" {
			rs.registers = append(rs.registers, c)
			continue
		}
		if r.try != "" {
			if rs.tries == nil {
				rs.tries = map[string][]Decl{}
			}
			rs.tries[r.try] = r.Decls
			continue
		}
		if r.count != nil {
			if rs.counts == nil {
				rs.counts = map[string]*numeral{}
			}
			rs.counts[r.count.name] = r.count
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
		case "first-line", "first-letter": // not drawn yet, but scripts can ask
			rs.lines.add(c)
		default:
			if isLit(r.Sel.PseudoElem) {
				rs.lit.add(c)
				continue
			}
			if name, _, _ := strings.Cut(r.Sel.PseudoElem, ":"); barParts[name] {
				rs.bars.add(c)
				continue
			}
			rs.parts.add(c)
		}
	}
	return rs
}

// placeOn is placeLayers for a page that is shown on on.
func (rs *RuleSet) placeOn(on *Screen) {
	if rs.layerMedia {
		rs.layers = placeLayers(rs.rules, on)
	}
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

// ApplyOn is Apply for a page that is shown on on.
func ApplyOn(doc *dom.Node, rules []Rule, on Screen) map[*dom.Node]*Style {
	s := NewStyler(NewRuleSet(rules))
	s.SetScreen(on)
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
	if id := n.IDName(); id != "" {
		put(nameHash('#', id))
	}
	if cl := n.ClassNames(); cl != "" {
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
	// under are what the rules style that test a name on an ancestor, by that
	// name: .class, #id or [attribute.
	under map[string]*subjects
	rule  subjectRule // being collected
	// moved are compounds whose match depends on an element's siblings
	// (:first-child, or right of + and ~), without that condition; full has it.
	moved compoundSet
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
	subject        about
}

type stateCompound struct {
	c    Compound
	bits dom.State
	u    featUse
	hash uint64
	of   about
}

// compoundSet finds the compounds that match an element.
type compoundSet struct {
	byKey map[string][]looseCompound
	any   []looseCompound
	count uint64
}

type looseCompound struct {
	c     Compound
	below bool // it styles descendants of what it matches
	full  Selector
	id    uint64 // in its set
	of    about
}

func (cs *compoundSet) add(c Compound, below bool, full Selector, of about) {
	cs.count++
	lc := looseCompound{c, below, full, cs.count, of}
	key := ""
	switch {
	case c.ID != "":
		key = "#" + c.ID
	case len(c.Classes) > 0:
		key = "." + c.Classes[0]
	case c.Tag != "" && c.Tag != "*":
		key = c.Tag
	default:
		cs.any = append(cs.any, lc)
		return
	}
	if cs.byKey == nil {
		cs.byKey = map[string][]looseCompound{}
	}
	cs.byKey[key] = append(cs.byKey[key], lc)
}

// merge adds those of o.
func (cs *compoundSet) merge(o *compoundSet) {
	more := func(to, from []looseCompound) []looseCompound {
		for _, lc := range from {
			lc.id += cs.count
			to = append(to, lc)
		}
		return to
	}
	cs.any = more(cs.any, o.any)
	for k, l := range o.byKey {
		if cs.byKey == nil {
			cs.byKey = map[string][]looseCompound{}
		}
		cs.byKey[k] = more(cs.byKey[k], l)
	}
	cs.count += o.count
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
	cs.each(n, try)
	return need
}

// each gives do the lists that may have a compound that matches n.
func (cs *compoundSet) each(n *dom.Node, do func([]looseCompound)) {
	do(cs.any)
	if len(cs.byKey) > 0 {
		do(cs.byKey[n.Tag])
		if id := n.IDName(); id != "" {
			do(cs.byKey["#"+id])
		}
		if cl := n.ClassNames(); cl != "" {
			eachClass(cl, func(c string) { do(cs.byKey["."+c]) })
		}
	}
}

// holding says which of the full conditions hold for n: those that style what
// is below it, and all. need is what is to be restyled if that isn't known of before.
func (cs *compoundSet) holding(n *dom.Node) (self, below uint64, need restyle) {
	cs.each(n, func(list []looseCompound) {
		for i := range list {
			lc := &list[i]
			if !matchCompound(&lc.c, n, nil) {
				continue
			}
			need = max(need, restyleSelf)
			if lc.below {
				need = restyleTree
			}
			if !Match(lc.full, n) {
				continue
			}
			h := (lc.id + 1) * 0x9e3779b97f4a7c15
			h ^= h >> 29
			if self += h * 0xbf58476d1ce4e5b9; lc.below {
				below += h * 0xbf58476d1ce4e5b9
			}
		}
	})
	return self, below, need
}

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
	"link": {"href"}, "any-link": {"href"}, "-webkit-any-link": {"href"}, "checked": {"checked", "selected"}, "open": {"open"},
	"disabled": {"disabled"}, "enabled": {"disabled"}, "placeholder-shown": {"placeholder", "value"},
	"muted": {"muted"}, "required": {"required"}, "optional": {"required"},
	"read-only": {"readonly", "disabled", "type", "contenteditable"}, "read-write": {"readonly", "disabled", "type", "contenteditable"},
	"in-range": {"min", "max", "value", "type", "readonly", "disabled"}, "out-of-range": {"min", "max", "value", "type", "readonly", "disabled"},
}

func (f *features) collect(lists ...[]Rule) {
	f.class, f.id, f.attr = map[string]featUse{}, map[string]featUse{}, map[string]featUse{}
	for k, u := range alwaysAttrs {
		f.attr[k] = u
	}
	for _, rules := range lists {
		for i := range rules {
			sel := &rules[i].Sel
			if rules[i].scopes != nil {
				sel = &rules[i].traced
			}
			f.rule = newSubjectRule(sel)
			f.rule.media = rules[i].Media
			f.selector(sel, 0, false)
		}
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
			from := i // of the siblings that it is right of
			for from > 0 && (sel.Combs[from-1] == '+' || sel.Combs[from-1] == '~') {
				from--
			}
			f.moved.add(strip(*c, isMoving), u&useBelow != 0, Selector{Parts: sel.Parts[from : i+1], Combs: sel.Combs[from:i]}, f.rule.of())
		}
		f.compound(c, u, alone)
	}
}

func (f *features) compound(c *Compound, u featUse, alone bool) {
	if c.ID != "" {
		f.id[c.ID] |= u
		f.addUnder("#"+c.ID, u)
	}
	for _, cl := range c.Classes {
		f.class[cl] |= u
		f.addUnder("."+cl, u)
	}
	for _, a := range c.Attrs {
		f.attr[strings.ToLower(a.Name)] |= u
		f.addUnder("["+strings.ToLower(a.Name), u)
	}
	for i := range c.Pseudos {
		p := &c.Pseudos[i]
		if p.Attr != nil {
			f.attr[p.Attr.Name] |= u
			f.addUnder("["+p.Attr.Name, u)
		}
		for _, a := range pseudoAttrs[p.Name] {
			u := u
			if a == "disabled" { // a fieldset's is for the fields in it
				u |= useBelow
			}
			f.attr[a] |= u
			f.addUnder("["+a, u)
		}
		if p.Name == "has" {
			continue
		}
		for j := range p.Args {
			if strings.HasPrefix(p.Name, "nth-") { // which siblings count
				f.selector(&p.Args[j], u|useNext, false)
				continue
			}
			around := f.rule.around
			f.rule.around = around || len(p.Args[j].Parts) > 1
			f.selector(&p.Args[j], u, len(p.Args[j].Parts) == 1)
			f.rule.around = around
		}
	}
	if alone {
		return // the compound holding the argument covers it
	}
	f.stateful(*c, u)
	below := u&useBelow != 0
	if anyPseudo(*c, isMoving) {
		f.moved.add(strip(*c, isMoving), below, Selector{Parts: []Compound{*c}}, f.rule.of())
	}
	if anyPseudo(*c, isEmpty) {
		f.empty.add(strip(*c, isEmpty), below, Selector{}, f.rule.of())
	}
	if anyPseudo(*c, isHas) {
		f.has = append(f.has, hasCompound{full: *c, stripped: strip(*c, isHas), below: below, subject: f.rule.of()})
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
		if a := c.Pseudos[i].Attr; a != nil {
			f.attr[a.Name] |= useSelf
		}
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
	key := ""
	switch {
	case c.ID != "":
		key = "#" + c.ID
	case len(c.Classes) > 0:
		key = "." + c.Classes[0]
	case c.Tag != "" && c.Tag != "*":
		key = c.Tag
	}
	if f.state == nil {
		f.state = map[string][]stateCompound{}
	}
	f.count++
	f.state[key] = append(f.state[key], stateCompound{c, bits, u, stateHash(f.count), f.rule.of()})
}

// stateHash makes a hash of a small number, such that sums of them differ.
func stateHash(n uint64) uint64 {
	n *= 0x9E3779B97F4A7C15
	n = (n ^ n>>30) * 0xBF58476D1CE4E5B9
	n = (n ^ n>>27) * 0x94D049BB133111EB
	return n ^ n>>31
}

// eachState calls fn for the compounds that a change of these states of n is about.
func (f *features) eachState(n *dom.Node, of dom.State, fn func(*stateCompound)) {
	try := func(list []stateCompound) {
		for i := range list {
			if sc := &list[i]; sc.bits&of != 0 && matchCompound(&sc.c, n, nil) {
				fn(sc)
			}
		}
	}
	try(f.state[""])
	try(f.state[n.Tag])
	if id := n.IDName(); id != "" {
		try(f.state["#"+id])
	}
	eachClass(n.ClassNames(), func(c string) { try(f.state["."+c]) })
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
