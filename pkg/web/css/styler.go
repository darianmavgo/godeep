package css

import (
	"fmt"
	"hash/maphash"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	"godeep/pkg/web/dom"
)

// Styler keeps the computed style of every element of a document and, after
// the document changes, computes again only the styles the change can affect.
// It learns of changes from the marks package dom leaves on mutated nodes
// (dom.Node.StyleMarks) and traces them with the RuleSet's features.
//
// A Styler belongs to one goroutine.
type Styler struct {
	// Styles is the style of every element in the document.
	Styles map[*dom.Node]*Style
	// Animate, if set, gives the style that an element shows while it has
	// transitions or animations.
	Animate func(Step) *Style
	// Moving, if set, reports whether an element that is styled for the first time
	// has motions already, which a script gave it.
	Moving func(*dom.Node) bool
	// Shadow, if set, gives the CSS of shadow trees.
	Shadow ShadowSheets

	blocks     []*Block   // of the last SetSheets
	roots      scopeRoots // of the element that is matched
	stale      int        // rules taken out since rs.feat was collected
	rs         *RuleSet
	mediaOn    []bool
	on         *Screen // never changed: another takes its place
	screen     Screen  // SetScreen
	built      bool
	registered map[string]Property // by scripts

	rootFont float64
	units    *fontUnits
	remCache map[*declParsed]*remDecl
	shared   map[shareKey]*Style // styles by the rules that made them
	parsed   parsedSheets        // in the Styler of the document
	pools    pools               // that of the shadow trees, in the Styler of the document
	pooled   int                 // how many styles are shared, there
	swept    int                 // and how many were left when those of no use were dropped last

	filter     ancestorFilter
	inShadow   dom.State // that rules in shadow trees ask for
	restyling  bool
	context    bool        // a rule in a shadow tree asks what is around its host
	asks       hostContext // for what, in the Styler of the document
	containers []*dom.Node // also of shadow trees
	settling   int         // how many of the elements around got their room only now
	outer      *Styler     // of the tree around, if this is for a shadow tree
	host       *dom.Node
	ruleSets   map[string]*RuleSet // of shadow trees, by their CSS
	places     places              // of this tree, if its rules were made for another that is alike
	hits       []*crule
	rules      []*Rule

	gen      uint32
	mutated  []*dom.Node // changed since the last Update, for :has()
	empties  []*dom.Node // elements an :empty rule looks at
	has      *hasIndex   // nil until a :has() needs it
	root     *dom.Node
	res      Result
	gone     int         // how many of the elements around have display: none
	sheets   uint32      // counts the calls of SetSheets
	startsIn bool        // a shadow tree has @starting-style
	startHit uint8       // which parts of the element styled last have such rules (startBit)
	startAt  *dom.Node   // that @starting-style is for now, in the Styler of the document
	rebuilds int         // how often Styles was made anew
	snaps    bool        // see Snaps, in the Styler of the document
	kids     []*dom.Node // of the root, which has no record, as of the last update
}

// Result says what an Update did.
type Result struct {
	// Changed are the styles that are new since the last Update.
	Changed []*Style
	// Moves are the elements whose style changed, if what they are now has
	// transitions or animations.
	Moves []Move
	// Turned are the elements that only have another transform. A layout is
	// needed for them too, or layout.Box.Retransform.
	Turned []Move
	// Recolored are the elements whose text only has another color. A layout
	// is needed for them too, or layout.Recolor.
	Recolored []Move
	// Drawn are the elements of svg pictures that look different. The picture
	// must be drawn again.
	Drawn []*dom.Node
	// Layout is set when a new style needs another layout: it lays out
	// differently from the old one, or a layout holds copies of what changed.
	Layout bool
	// Resized are the elements it is set for.
	Resized []Move
	// Nodes are the elements that Changed is of.
	Nodes []*dom.Node
	// Elements is how many elements were restyled.
	Elements int
}

// unseen reports whether an element has no box with either style.
func (s *Styler) unseen(old, st *Style) bool {
	return old != nil && old.Display == "none" && st.Display == "none"
}

// Counts reports whether an element with this style, or a pseudo-element of
// it, takes part in counters or quotes.
func (st *Style) Counts() bool {
	if st == nil {
		return false
	}
	return st.Counters != nil || st.ContentParts != nil || st.Before.Counts() || st.After.Counts() || st.Marker.Counts()
}

// Renumbers reports whether the counters and quotes of the element itself are
// others now.
func (m Move) Renumbers() bool {
	var other func(a, b *Style) bool
	other = func(a, b *Style) bool {
		if a == nil || b == nil {
			return a.Counts() || b.Counts()
		}
		return !a.Counters.equal(b.Counters) || !slices.Equal(a.ContentParts, b.ContentParts) || !slices.Equal(a.Quotes, b.Quotes) ||
			other(a.Before, b.Before) || other(a.After, b.After) || other(a.Marker, b.Marker)
	}
	return other(m.Old, m.New)
}

// Move is an element whose style changed. Old is nil if it had none.
type Move struct {
	Node     *dom.Node
	Pseudo   string // ::before or ::after, if it is that of Node
	Old, New *Style
}

// record is what a Styler remembers about one element (dom.Node.StyleRec).
type record struct {
	s                 *Styler
	style             *Style // what it shows
	starts            uint8  // which parts of it appeared with rules of @starting-style (startBit)
	unseen            bool   // something around it had display: none
	base              *Style // what the rules give it
	animated, tick    bool   // Animate changed it; it must do so again
	frames            []stepFrames
	with              []withStyle
	self, below, next uint64 // hashes of the names selectors test, by use
	was               was    // what they were made of
	kids              []*dom.Node
	has               uint64 // which RuleSet.feat.has compounds match
	need              restyle
	empty, watched    bool
	times             int // how often it got its style
	room              *room
	asked             []answer          // of queries about it
	ahead             func() *Style     // the new style, while its pseudo-elements get theirs
	undrawn           map[string]*Style // of pseudo-elements, for scripts (PartStyle)
	again             uint32            // the update of the document in which its answers were dropped
	contains, settle  bool              // it is among the containers; it got its room only now
	gen               uint32
	// Which conditions about siblings hold (compoundSet.holding), if placedAt
	// isn't 0: the gen of the trace that found it.
	placed, placedBelow uint64
	placedAt            uint32
	shadow              *Styler
	shadowSheets        []*Block
	shadowCSS           string // alike(shadowSheets)
	shadowAt            []*dom.Node
	shadowIn            []*dom.Node // what each of shadowSheets is for alone, nil if for more
	shadowRoot          *dom.Node
	foreign             uint64 // foreignNames
	around              uint64 // hostContext.names, as of the hostContext.version in aroundAt
	aroundAt            int
	from                *Style // what it inherits from, if it is in a slot
}

// restyle is how much of an element's subtree a change affects.
type restyle uint8

const (
	restyleNone restyle = iota
	restyleSelf         // the element, and what inherits from it
	restyleTree         // the element and everything below it
)

type shareKey struct {
	parent *Style
	rules  uint64
}

// pools are the shared styles of the shadow trees with the same rules. A page of
// components has many trees with a few elements each.
type pools map[*RuleSet]map[shareKey]*Style

var alone bool // for a test: no tree shares with another

// share has s.shared be what the trees with its rules share.
func (s *Styler) share() {
	if s.outer == nil {
		s.shared, s.pools = map[shareKey]*Style{}, nil
		return
	}
	if alone {
		s.shared = map[shareKey]*Style{}
		return
	}
	t := s.top()
	if t.pools == nil || len(t.pools) > 512 {
		t.pools = pools{}
	}
	if t.pools[s.rs] == nil {
		t.pools[s.rs] = map[shareKey]*Style{}
	}
	s.shared = t.pools[s.rs]
}

// sweep drops the shared styles that no element has any more, or that are below such a style and
// which nothing asks for again. s is the Styler of the document. It is done once there may be as
// many of them as others.
func (s *Styler) sweep() {
	if s.pooled < 2*s.swept+2048 {
		return
	}
	live := make(map[*Style]bool, len(s.Styles))
	for _, st := range s.Styles {
		live[st] = true
	}
	gone := func(k shareKey, st *Style) bool { return !live[k.parent] || !live[st] }
	maps.DeleteFunc(s.shared, gone)
	s.pooled = len(s.shared)
	for _, l := range s.pools {
		maps.DeleteFunc(l, gone)
		s.pooled += len(l)
	}
	s.swept = s.pooled
}

// NewStyler returns a Styler that has computed nothing yet.
func NewStyler(rs *RuleSet) *Styler {
	return &Styler{rs: rs, Styles: map[*dom.Node]*Style{}, rootFont: RootFontSize, units: &fontUnits{}, on: &Screen{}}
}

// SetScreen says what the page is shown on, from the next Update on. Its Dark
// doesn't count: see SetDarkMode.
func (s *Styler) SetScreen(on Screen) {
	on.Dark = false
	s.screen = on
}

// All has the next Update style everything.
func (s *Styler) All() { s.built = false }

// Update brings Styles up to date with doc.
func (s *Styler) Update(doc *dom.Node) Result { return s.update(doc, nil, false) }

func (s *Styler) update(root *dom.Node, inherit *Style, all bool) Result {
	s.res = Result{}
	s.root = root
	on := s.screen
	if s.outer != nil {
		on = *s.outer.on
	}
	on.Dark = s.rs.DarkMode()
	if !s.built || on != *s.on {
		all = true
		if on != *s.on {
			s.on, s.remCache = &on, map[*declParsed]*remDecl{}
		}
		s.evalMedia()
	}
	if !all {
		s.trace(root)
		if s.rs.feat.opaque && len(s.mutated) > 0 {
			all = true
		}
	}
	s.restyling = true // the document stays as s.has knows it
	defer func() { s.restyling = false }()
	if all {
		s.rebuild(root, inherit)
	} else if root.StyleMarks != 0 {
		if s.outer != nil {
			s.share() // those of the page may have been dropped
		}
		s.children(root, inherit, false, false)
		root.StyleMarks = 0
	}
	s.mutated = s.mutated[:0]
	s.kids = root.Children
	if s.outer == nil {
		s.sweep()
	}
	return s.res
}

func (s *Styler) evalMedia() {
	s.rs.placeOn(s.on)
	s.mediaOn = s.mediaOn[:0]
	for _, m := range s.rs.media {
		s.mediaOn = append(s.mediaOn, s.on.Matches(m))
	}
	if len(s.rs.registers) > 0 {
		s.rs.pickProps(s.mediaOn)
		s.rs.register(s.registered)
	}
}

func (s *Styler) rebuild(root *dom.Node, inherit *Style) {
	s.Styles = make(map[*dom.Node]*Style, len(s.Styles))
	s.rebuilds++
	s.share()
	s.empties = s.empties[:0]
	s.built = true
	s.has = nil
	s.gen++
	s.children(root, inherit, true, true)
	root.StyleMarks = 0
}

// trace finds which elements the marked changes affect and notes it in their
// records. Elements new to the document are left to the restyling walk.
func (s *Styler) trace(root *dom.Node) {
	s.gen++
	f := &s.rs.feat
	if len(s.empties) > 0 {
		// Changing a text node's data leaves no mark, but may change :empty.
		live := s.empties[:0]
		for _, n := range s.empties {
			rec := s.rec(n)
			if rec == nil || !rec.watched {
				continue
			}
			live = append(live, n)
			if isEmptyElement(n) != rec.empty {
				n.MarkStyle(dom.StyleKids)
			}
		}
		s.empties = live
	}
	if root.StyleMarks == 0 {
		return
	}
	if root.StyleMarks&dom.StyleKids != 0 {
		for _, k := range s.kids {
			if k.Parent != root {
				s.forget(k)
			}
		}
	}
	s.traceNode(root)
	if len(f.has) == 0 {
		return
	}
	for _, m := range s.mutated {
		if f.hasSibling {
			for _, c := range m.Children {
				if r := s.rec(c); r != nil {
					s.retryHas(c, r)
				}
			}
		}
		for n := m; n != nil && n != root; n = n.Parent {
			rec := s.rec(n)
			if rec == nil {
				continue
			}
			if rec.gen == s.gen {
				break // reached from another change already
			}
			rec.gen = s.gen
			s.retryHas(n, rec)
			if f.hasSibling && n.Parent != nil {
				for _, sib := range n.Parent.Children {
					if r := s.rec(sib); r != nil && sib != n {
						s.retryHas(sib, r)
					}
				}
			}
		}
	}
}

func (s *Styler) retryHas(n *dom.Node, rec *record) {
	bits, need := s.matchHasRules(n, rec.has)
	if bits == rec.has {
		return
	}
	if need == restyleTree && rec.need != restyleTree {
		var of []*about
		for i := range s.rs.feat.has {
			if h := &s.rs.feat.has[i]; h.below && (bits^rec.has)&(1<<(i&63)) != 0 {
				of = append(of, &h.subject)
			}
		}
		if s.restyleSubjects(n, of) {
			need = restyleSelf
		}
	}
	rec.has = bits
	rec.need = max(rec.need, need)
	if s.rs.feat.siblings && n.Parent != nil {
		s.traceSiblings(n.Parent)
	}
}

// matchHasRules tries the compounds with :has() on n. need is how much to
// restyle given the bits that differ from old.
func (s *Styler) matchHasRules(n *dom.Node, old uint64) (bits uint64, need restyle) {
	f := &s.rs.feat
	f.anchors.each(n, func(i int) {
		if s.matchHasCompound(&f.has[i], n) {
			bits ^= 1 << (i & 63)
		}
	})
	if diff := bits ^ old; diff != 0 {
		need = restyleSelf
		for i := range s.rs.feat.has {
			if diff&(1<<(i&63)) != 0 && s.rs.feat.has[i].below {
				need = restyleTree
			}
		}
	}
	return bits, need
}

func (s *Styler) rec(n *dom.Node) *record {
	rec, _ := n.StyleRec.(*record)
	if rec == nil || rec.s != s {
		return nil
	}
	return rec
}

// traceNode reports whether siblings after n may match differently now.
func (s *Styler) traceNode(n *dom.Node) (emptied bool) {
	f := &s.rs.feat
	siblings := false
	if n.StyleMarks&dom.StyleKids != 0 {
		siblings = true
		s.mutated = append(s.mutated, n)
		if rec := s.rec(n); rec != nil {
			for _, k := range rec.kids {
				if k.Parent != n {
					s.forget(k)
				}
			}
			if !f.empty.none() {
				need := f.empty.match(n)
				rec.need = max(rec.need, need)
				emptied = need != restyleNone
			}
		}
	}
	for _, c := range n.Children {
		if c.StyleMarks == 0 || c.Type != dom.TypeElement {
			continue
		}
		rec := s.rec(c)
		if rec == nil || c.StyleMarks&dom.StyleNew != 0 {
			s.forget(c)
			if s.has != nil {
				s.has.addTree(c)
			}
			continue // computed from scratch
		}
		if c.StyleMarks&dom.StyleAttr != 0 {
			if h := s.foreignNames(c, rec); h != rec.foreign {
				rec.foreign, rec.need = h, restyleTree
			}
			if s.context {
				if asks := &s.top().asks; asks.changed(c, rec) {
					rec.need = restyleTree
				}
			}
			self, below, next := s.names(c)
			if self != rec.self || below != rec.below || next != rec.next {
				s.mutated = append(s.mutated, c)
				if s.has != nil {
					s.has.remove(c)
					s.has.add(c)
				}
				rec.need = max(rec.need, restyleSelf)
				if below != rec.below && (rec.need == restyleTree || !s.renamed(c, &rec.was)) {
					rec.need = restyleTree
				}
				siblings = siblings || next != rec.next
				rec.self, rec.below, rec.next = self, below, next
				s.remember(c, &rec.was)
				if rec.placedAt != 0 {
					s.place(c, rec)
				}
			}
		}
		if s.traceNode(c) {
			siblings = true
		}
	}
	if siblings {
		s.traceSiblings(n)
	}
	return emptied
}

func (s *Styler) traceSiblings(parent *dom.Node) {
	f := &s.rs.feat
	if f.moved.none() {
		return
	}
	for _, c := range parent.Children {
		if c.Type != dom.TypeElement {
			continue
		}
		if rec := s.rec(c); rec != nil && rec.need != restyleTree {
			s.place(c, rec)
		}
	}
}

// place finds which conditions about siblings hold for n now, and what of it is
// to be restyled because others did before, or because that isn't known.
func (s *Styler) place(n *dom.Node, rec *record) {
	self, below, need := s.rs.feat.moved.holding(n)
	if rec.placedAt != 0 {
		switch {
		case below != rec.placedBelow:
			need = restyleTree
		case self != rec.placed:
			need = restyleSelf
		default:
			need = restyleNone
		}
	}
	if need == restyleTree && rec.need != restyleTree && s.moved(n) {
		need = restyleSelf
	}
	rec.need = max(rec.need, need)
	rec.placed, rec.placedBelow, rec.placedAt = self, below, s.gen
}

// settled notes which conditions about siblings hold for n, whose styles are
// worked out now, so that a sibling that comes or goes later doesn't have them
// done again for nothing.
func (s *Styler) settled(n *dom.Node, rec *record) {
	rec.placedAt = 0
	if f := &s.rs.feat; !f.moved.none() {
		rec.placed, rec.placedBelow, _ = f.moved.holding(n)
		rec.placedAt = s.gen
	}
}

// forget drops the styles of n, which left its place in the document, and of
// what is or was below it.
func (s *Styler) forget(n *dom.Node) {
	rec := s.rec(n)
	if rec == nil {
		return
	}
	s.unstyle(n)
	if s.has != nil {
		s.has.remove(n)
	}
	rec.watched = false
	n.StyleRec = nil
	if rec.shadow != nil {
		s.unstyleTree(rec.shadow, rec.shadow.Styles)
	}
	for _, k := range rec.kids {
		s.forget(k)
	}
	for _, k := range n.Children {
		s.forget(k)
	}
}

// unstyle takes the style of n out of Styles, and out of those of the trees around, which
// have it as well.
func (s *Styler) unstyle(n *dom.Node) {
	for ; s != nil; s = s.outer {
		delete(s.Styles, n)
	}
}

// unstyleTree does that for those of had, the styles that sub gave to what is in a shadow
// tree, that another tree has not styled since.
func (s *Styler) unstyleTree(sub *Styler, had map[*dom.Node]*Style) {
	for k := range had {
		if rec, _ := k.StyleRec.(*record); rec == nil || rec.s.within(sub) {
			s.unstyle(k)
		}
	}
}

// within reports whether s is of, or for a tree in that of of.
func (s *Styler) within(of *Styler) bool {
	for ; s != nil; s = s.outer {
		if s == of {
			return true
		}
	}
	return false
}

var nameSeed = maphash.MakeSeed()

// names hashes the attributes of n that selectors test: on n itself, on an
// ancestor, and on an earlier sibling of the element they style.
func (s *Styler) names(n *dom.Node) (self, below, next uint64) {
	f := &s.rs.feat
	put := func(u featUse, h uint64) {
		if u != 0 {
			self += h
		}
		if u&useBelow != 0 {
			below += h
		}
		if u&useNext != 0 {
			next += h
		}
	}
	for k, v := range n.Attr {
		if u := f.attr[k]; u != 0 {
			put(u, maphash.String(nameSeed, k)*31+maphash.String(nameSeed, v))
		}
		switch k {
		case "class":
			eachClass(n.FoldName(v), func(c string) {
				if u := f.class[c]; u != 0 {
					put(u, maphash.String(nameSeed, c)*17)
				}
			})
		case "id":
			if v = n.FoldName(v); f.id[v] != 0 {
				put(f.id[v], maphash.String(nameSeed, v)*13)
			}
		}
	}
	if n.State&f.stateUsed != 0 {
		f.eachState(n, n.State, func(sc *stateCompound) {
			h := sc.hash * uint64(sc.bits&n.State)
			if sc.bits&n.State&dom.Named != 0 {
				h += maphash.String(nameSeed, statesOf(n)) * 19
			}
			put(sc.u, h)
		})
	}
	return self, below, next
}

// Uses reports whether some rule asks for one of these states.
func (s *Styler) Uses(st dom.State) bool { return s.rs.feat.stateUsed&st != 0 || s.inShadow&st != 0 }

// watch notes whether n is empty, to see when that changes.
func (s *Styler) watch(n *dom.Node, rec *record) {
	rec.empty = isEmptyElement(n)
	if !rec.watched {
		rec.watched = true
		s.empties = append(s.empties, n)
	}
}

func isEmptyElement(n *dom.Node) bool { return matchPseudo(&Pseudo{Name: "empty"}, n, nil) }

// children visits the children of n. all is set when selectors may match
// differently below n, inherited when what they inherit from n changed.
func (s *Styler) children(n *dom.Node, st *Style, all, inherited bool) {
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			c.StyleMarks = 0
			continue
		}
		s.element(c, st, all, inherited)
	}
}

func (s *Styler) element(n *dom.Node, parent *Style, all, inherited bool) {
	rec := s.rec(n)
	if rec == nil || n.StyleMarks&dom.StyleNew != 0 {
		if was, _ := n.StyleRec.(*record); was != nil {
			was.s.forget(n) // it comes from another place, and may have left something behind
		}
		rec = &record{s: s}
		rec.tick = s.Moving != nil && s.Moving(n)
		n.StyleRec = rec
		all = true
	}
	switch rec.need {
	case restyleTree:
		all = true
	case restyleSelf:
		inherited = true
	}
	rec.need = restyleNone
	if rec.settle {
		rec.settle = false
		s.settling++
		defer func() { s.settling-- }()
	}
	marks := n.StyleMarks
	n.StyleMarks = 0
	if n.ShadowRoot != nil && (all || inherited || marks != 0 || rec.shadowRoot != n.ShadowRoot) {
		if sub, fresh := s.inner(n, rec); fresh {
			all = true
		} else if sub.rs.darkModeSet && s.on.Dark != sub.rs.darkMode {
			sub.rs.SetDarkMode(s.on.Dark)
		}
	}
	if all && rec.placedAt != s.gen {
		s.settled(n, rec) // something above has changed, which may be part of them
	}
	st := rec.style
	below := false // whether what children inherit changed
	tick := rec.tick
	rec.tick = false
	top, hit := s.top(), uint8(0)
	unseen := rec.unseen || rec.style == nil
	if all || inherited || tick {
		if all || inherited {
			top.startHit = 0
			st = s.compute(n, rec, parent, all)
			hit = top.startHit
		} else {
			st = rec.base
		}
		old, base, wasBase := rec.style, st, rec.base
		rec.base = base
		if s.settling > 0 {
			wasBase = nil // the style without the room was never shown: nothing moves from it
		}
		if hit != 0 && s.gone == 0 {
			rec.starts |= hit & appearing(old, base, unseen)
		}
		if s.Animate != nil && (rec.animated || tick || base.Moves()) {
			step := Step{Node: n, Old: wasBase, Shown: old, New: base, Hidden: s.gone > 0, s: s, rec: rec, parent: parent}
			s.start(&step, unseen, hit)
			st = s.Animate(step)
			step.Hidden, step.parent = s.gone > 0 || base.Display == "none", nil
			st = s.animateParts(step, st)
			rec.animated = st != base
		}
		rec.style = st
		if rec.unseen = s.gone > 0; s.mayStart() && old != nil && (old.Display == "none") != (st.Display == "none") {
			all = true // what is in it appears
		}
		all = s.contain(n, rec, old, all)
		s.Styles[n] = st
		rec.times++
		s.res.Elements++
		if st != old {
			s.res.Changed = append(s.res.Changed, st)
			s.res.Nodes = append(s.res.Nodes, n)
			if base != wasBase && base != st {
				s.res.Changed = append(s.res.Changed, base) // for the pictures it has
			}
			if !s.unseen(old, st) && !s.turned(n, old, st) {
				s.res.Layout = true
				s.res.Resized = append(s.res.Resized, Move{Node: n, Old: old, New: st})
			}
			below = !all && (old == nil || !st.inheritEqual(old))
		}
		if base != wasBase && base.Moves() {
			s.res.Moves = append(s.res.Moves, Move{Node: n, Old: wasBase, New: base})
		}
		if n.Parent != nil && n.Parent.Type == dom.TypeDocument && s.units.rooted(st) {
			all = true
		}
		if n.Parent != nil && n.Parent.Type == dom.TypeDocument && st.FontSize/st.Zoomed() != s.rootFont {
			s.rootFont = st.FontSize / st.Zoomed()
			s.remCache = map[*declParsed]*remDecl{}
			s.share()
			all = true
		}
	}
	if all || marks&dom.StyleKids != 0 {
		rec.kids = n.Children
	}
	if all || below || marks != 0 {
		if st.Display == "none" {
			s.gone++
			defer func() { s.gone-- }()
		}
		moved := false
		if n.ShadowRoot != nil {
			if moved = s.shadowTree(n, rec, st, all || below); moved && !rec.shadow.rs.foreign.none(&rec.shadow.rs.foreign.slotted) {
				below = true // a slot may match ::slotted differently
			}
		}
		if len(n.Children) > 0 {
			s.filter.add(n, 1)
			if n.ShadowRoot != nil {
				s.slotted(n, st, all, below, moved)
			} else {
				s.children(n, st, all, below)
			}
			s.filter.add(n, ^uint16(0))
		}
	}
}

func (s *Styler) shadowSheets(root *dom.Node) []*Block {
	if s.Shadow != nil {
		return s.Shadow(root)
	}
	var l []*Block
	root.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "style" {
			b := NewBlock(n.TextContent(), OriginAuthor).OwnedBy(n)
			if n.Quirks() {
				b.FoldNames()
			}
			l = append(l, b)
		}
	})
	return l
}

// alike is the same for lists of blocks whose rules do the same.
// at are the elements that their @scope rules without a root are for: what does the same in
// several trees has each its own.
func alike(l []*Block) (text string, at []*dom.Node) {
	var b strings.Builder
	for _, bl := range l {
		if bl.owner != nil && bl.owner.Parent != nil && bl.owner.Parent.ShadowHost == nil && bl.Implicit() {
			i := slices.Index(at, bl.owner.Parent)
			if i < 0 {
				i, at = len(at), append(at, bl.owner.Parent)
			}
			fmt.Fprintf(&b, "%d", i)
		}
		b.WriteString(bl.Text)
		b.WriteByte(0)
	}
	return b.String(), at
}

// SetDarkMode overrides prefers-color-scheme.
func (s *Styler) SetDarkMode(dark bool) { s.rs.SetDarkMode(dark) }

// uaRules are the rules of the browser, which all shadow trees share.
var uaRules = sync.OnceValues(func() ([]Rule, int) {
	rules, order := ParseUserAgent()
	placeLayers(rules, nil)
	return rules, order
})

// shadowTree styles the shadow tree of host n with the rules it holds, and
// reports whether anything in it was.
func (s *Styler) shadowTree(n *dom.Node, rec *record, st *Style, all bool) bool {
	sub := rec.shadow
	sub.Animate, sub.Moving, sub.gone = s.Animate, s.Moving, s.gone
	if sub.rootFont != s.rootFont {
		sub.rootFont = s.rootFont
		sub.remCache = map[*declParsed]*remDecl{}
		all = true
	}
	before, rebuilds := sub.Styles, sub.rebuilds
	res := sub.update(n.ShadowRoot, st, all)
	if sub.rebuilds != rebuilds { // else forget has seen to what is gone, and Nodes has what is new
		maps.DeleteFunc(before, func(k *dom.Node, _ *Style) bool { return sub.Styles[k] != nil })
		s.unstyleTree(sub, before)
		maps.Copy(s.Styles, sub.Styles)
	} else if all {
		maps.Copy(s.Styles, sub.Styles)
	}
	for _, k := range res.Nodes {
		if st := sub.Styles[k]; st != nil {
			s.Styles[k] = st
		}
	}
	s.res.Changed = append(s.res.Changed, res.Changed...)
	s.res.Nodes = append(s.res.Nodes, res.Nodes...)
	s.res.Moves = append(s.res.Moves, res.Moves...)
	s.res.Turned = append(s.res.Turned, res.Turned...)
	s.res.Recolored = append(s.res.Recolored, res.Recolored...)
	s.res.Drawn = append(s.res.Drawn, res.Drawn...)
	s.res.Layout = s.res.Layout || res.Layout
	s.res.Resized = append(s.res.Resized, res.Resized...)
	s.res.Elements += res.Elements
	s.inShadow |= sub.inShadow
	s.context = s.context || sub.context
	return res.Elements > 0
}

// bakedEqual compares what a layout copies out of the style although it only
// matters to paint: text colors and images.
func (a *Style) bakedEqual(b *Style) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Display == "inline" && a.Opacity != b.Opacity {
		return false // the text on the lines has it
	}
	return a.Color == b.Color && slices.Equal(a.TextShadows, b.TextShadows) && a.Decoration == b.Decoration && a.UnderlineOffset == b.UnderlineOffset && a.InkThrough == b.InkThrough && a.SVG.equal(b.SVG) && a.Ink() == b.Ink() &&
		a.Before.bakedEqual(b.Before) && a.After.bakedEqual(b.After) && a.Marker.bakedEqual(b.Marker) && a.Placeholder.bakedEqual(b.Placeholder) && a.Behind.bakedEqual(b.Behind) && a.FieldParts.equal(b.FieldParts, (*Style).bakedEqual)
}

// inheritEqual reports whether children inherit the same from a and b.
func (a *Style) inheritEqual(b *Style) bool {
	return a == b || a.Color == b.Color && a.HasFill == b.HasFill && a.TextFill == b.TextFill && a.SVG.equal(b.SVG) &&
		a.BorderCollapse == b.BorderCollapse && a.BorderSpacing == b.BorderSpacing && a.CaptionBottom == b.CaptionBottom && a.HideEmpty == b.HideEmpty && a.ColorScheme == b.ColorScheme && a.UsedDarkScheme == b.UsedDarkScheme &&
		a.zoomed == b.zoomed && a.ownZoom == b.ownZoom && a.FontSize == b.FontSize && a.FontWeight == b.FontWeight && a.FontStyle == b.FontStyle && a.FontFamily == b.FontFamily && a.mono == b.mono && a.fixedSize == b.fixedSize &&
		a.TextAlign == b.TextAlign && a.AlignLast == b.AlignLast && a.Cursor == b.Cursor && a.Emphasis == b.Emphasis && a.TextStroke == b.TextStroke && a.WhiteSpace == b.WhiteSpace && a.LineHeight == b.LineHeight &&
		a.OverflowWrap == b.OverflowWrap && a.WordBreak == b.WordBreak && a.LineBreak == b.LineBreak && a.LetterSpacing == b.LetterSpacing && a.WordSpacing == b.WordSpacing && a.TextIndent == b.TextIndent && a.IndentHangs == b.IndentHangs && a.IndentEach == b.IndentEach && a.TextWrap == b.TextWrap && a.SmallCaps == b.SmallCaps && a.FontNumeric == b.FontNumeric && a.FontLigatures == b.FontLigatures && a.FontFeatures == b.FontFeatures && a.FontAxes == b.FontAxes && a.RTL == b.RTL && a.AlignWord == b.AlignWord && a.TextTransform == b.TextTransform && a.Accent == b.Accent && a.Caret == b.Caret && a.HasCaret == b.HasCaret && a.ListType == b.ListType && a.ListInside == b.ListInside && sameLayers(a.ListPic, b.ListPic) && a.TabSize == b.TabSize && slices.Equal(a.Quotes, b.Quotes) && slices.Equal(a.TextShadows, b.TextShadows) && a.UnderlineOffset == b.UnderlineOffset && a.InkThrough == b.InkThrough &&
		a.VerticalAlign == b.VerticalAlign && a.Visibility == b.Visibility && a.PointerEvents == b.PointerEvents && a.UserSelect == b.UserSelect && (a.Selected == b.Selected || a.Selected.bakedEqual(b.Selected) && a.Selected != nil && b.Selected != nil && a.Selected.Background == b.Selected.Background) && litEqual(a.Lit, b.Lit) &&
		a.Vars.equal(b.Vars)
}

// match appends the rules of idx that match n to s.hits.
func (s *Styler) match(idx *ruleIndex, n, scope *dom.Node) {
	if s.roots == nil {
		s.roots = scopeRoots{}
	}
	clear(s.roots)
	try := func(list []*crule) {
		for _, c := range list {
			if c.media >= 0 && !s.mediaOn[c.media] {
				continue
			}
			if c.in != nil && !matchContained(c, n) {
				continue
			}
			if !c.simple || c.r.scopes != nil {
				if c.nanc > 0 && !s.filter.mayMatch(c) {
					continue
				}
				near, ok := c.r.matchesIn(s.roots, s.places, n, scope)
				if !ok {
					continue
				}
				c = c.at(near)
			}
			if c.r.starts {
				s.top().startHit |= startBit(c.r.Sel.PseudoElem)
				if !s.starting(n, c.r.Sel.PseudoElem) {
					continue
				}
			}
			s.hits = append(s.hits, c)
		}
	}
	try(idx.universal)
	if n.NS == "" {
		try(idx.byTag[n.Tag])
	} else {
		try(idx.byTag[strings.ToLower(dom.Local(n.Tag))])
	}
	if len(idx.byAttr) > 0 {
		for k := range n.Attr {
			if n.NS != "" {
				k = strings.ToLower(k)
			}
			try(idx.byAttr[k])
		}
	}
	if len(idx.byID) > 0 {
		if id := n.IDName(); id != "" {
			try(idx.byID[id])
		}
	}
	if len(idx.byClass) > 0 {
		if cl := n.ClassNames(); cl != "" {
			eachClass(cl, func(c string) { try(idx.byClass[c]) })
		}
	}
}

// Beneath is the style n has where it is shown a second time, in an element with
// the style parent, by an svg <use>. The rules are those for its own place.
func (s *Styler) Beneath(n *dom.Node, parent *Style) *Style {
	in := s.of(n)
	if in == nil {
		return nil
	}
	rec := in.rec(n)
	if rec == nil {
		return nil
	}
	for up := n.Parent; up != nil; up = up.Parent {
		in.filter.add(up, 1)
		defer in.filter.add(up, ^uint16(0))
	}
	as := *rec // what it depends on where it is stays noted
	return in.compute(n, &as, parent, false)
}

// Times is how often n, which has a style, was styled, whatever came out.
func (s *Styler) Times(n *dom.Node) int {
	if in := s.of(n); in != nil {
		if rec := in.rec(n); rec != nil {
			return rec.times
		}
	}
	return 0
}

// PartStyle is the style of a pseudo-element of n such as "::before", also
// if there is none to be seen.
func (s *Styler) PartStyle(n *dom.Node, pseudo string) *Style {
	in := s.of(n)
	if in == nil {
		return nil
	}
	rec := in.rec(n)
	if rec == nil || rec.style == nil {
		return nil
	}
	name, at, idx := strings.TrimLeft(pseudo, ":"), -1, &in.rs.parts
	if part, ok := litPart(name); ok || name == "selection" || slices.Contains(litPlain[:], name) { // what it inherits is of the element around n
		if st := rec.undrawn[name]; st != nil {
			return st
		}
		of := func(st *Style) *Style {
			if ok {
				return st.LitBy(part[len(litAny):])
			} else if name != "selection" {
				return st.Lit[name]
			}
			return st.Selected
		}
		up := of(rec.style)
		if around := n.Above(); up != nil && (around == nil || s.Styles[around] == nil || of(s.Styles[around]) != up) {
			return up
		}
		st := in.light(n, rec.style, up, nil, in.rootFont)
		if rec.undrawn == nil {
			rec.undrawn = map[string]*Style{}
		}
		rec.undrawn[name] = st
		return st
	} else if strings.HasPrefix(name, "highlight") {
		return nil
	}
	switch name {
	case "before":
		at, idx = 1, &in.rs.before
	case "after":
		at, idx = 2, &in.rs.after
	case "backdrop":
		idx = &in.rs.backdrop
	case "marker":
		idx = &in.rs.marker
	case "placeholder":
		idx = &in.rs.placeholder
	case "first-line", "first-letter":
		idx = &in.rs.lines
	}
	if at > 0 || name == "backdrop" {
		if st := rec.style.Part("::" + name); st != nil {
			return st
		}
	}
	if st := rec.undrawn[name]; st != nil {
		return st
	}
	for up := n.Parent; up != nil; up = up.Parent {
		in.filter.add(up, 1)
		defer in.filter.add(up, ^uint16(0))
	}
	was := in.hits
	in.hits = nil
	in.match(idx, n, nil)
	if at > 0 {
		in.reach(n, rec, at)
	}
	var rules []*Rule
	for _, c := range in.hits {
		if c.r.Sel.PseudoElem == name {
			rules = append(rules, c.r)
		}
	}
	in.hits = was
	st := computeStyle(n, rec.style, rules, name, in.on, in.rootFont, in.remCache, in.units)
	switch name {
	case "backdrop":
		st.Position = "absolute"
		if st.Display == "inline" {
			st.Display = "block"
		}
	case "marker":
		if st.Display == "inline" {
			st.Display = "inline-block"
		}
	}
	if rec.undrawn == nil {
		rec.undrawn = map[string]*Style{}
	}
	rec.undrawn[name] = st
	return st
}

func (s *Styler) compute(n *dom.Node, rec *record, parent *Style, fresh bool) *Style {
	rec.undrawn = nil
	f := &s.rs.feat
	if fresh {
		s.note(n, rec)
		rec.foreign = s.foreignNames(n, rec)
	}
	if len(f.has) > 0 {
		rec.has, _ = s.matchHasRules(n, rec.has)
	}
	if !f.empty.none() && f.empty.match(n) != restyleNone {
		s.watch(n, rec)
	}
	if parent == nil {
		parent = s.rs.initial(s.on)
	}
	s.hits = s.hits[:0]
	foreign := false
	reach := func(at int) { foreign = s.reach(n, rec, at) || foreign }
	s.match(&s.rs.main, n, nil)
	reach(0)
	main := len(s.hits)
	if len(s.hits) > 0 { // rules for its pseudo-elements may ask for the style it is about to get
		var st *Style
		rec.ahead = func() *Style {
			if st == nil {
				rules := make([]*Rule, 0, main)
				for _, c := range s.hits[:main] {
					rules = append(rules, c.r)
				}
				root := s.rootFont
				if n.Parent != nil && n.Parent.Type == dom.TypeDocument {
					root = s.on.medium()
				}
				st = computeStyle(n, parent, rules, "", s.on, root, s.remCache, s.units)
			}
			return st
		}
		defer func() { rec.ahead = nil }()
	}
	if s.rs.before.count > 0 {
		s.match(&s.rs.before, n, nil)
	}
	reach(1)
	before := len(s.hits)
	if s.rs.after.count > 0 {
		s.match(&s.rs.after, n, nil)
	}
	reach(2)
	after := len(s.hits)
	if s.rs.placeholder.count > 0 && (n.Tag == "input" || n.Tag == "textarea") {
		s.match(&s.rs.placeholder, n, nil)
	}
	placeholder := len(s.hits)
	if s.rs.marker.count > 0 {
		s.match(&s.rs.marker, n, nil)
	}
	marker := len(s.hits)
	if n.Top != 0 {
		s.match(&s.rs.backdrop, n, nil)
	}
	backdrop := len(s.hits)
	if s.rs.selection.count > 0 {
		s.match(&s.rs.selection, n, nil)
	}
	selection := len(s.hits)
	partFrom, partTo := partsIn(n.Tag, strings.ToLower(n.Get("type")))
	if partFrom < partTo {
		s.match(&s.rs.parts, n, nil)
	}
	partsEnd := len(s.hits)
	if s.rs.bars.count > 0 {
		s.match(&s.rs.bars, n, nil)
	}
	barsEnd := len(s.hits)
	if s.rs.lit.count > 0 {
		s.match(&s.rs.lit, n, nil)
	}

	// Elements with the same parent style and rules have the same style,
	// unless their attributes take part. style and those of svg elements do so by value.
	share := n.Top == 0 && !n.HasAttr("bgcolor") && n.Get("dir") == "" && !hinted(n)
	switch n.Tag {
	case "table", "td", "th", "tr", "form", "bdi":
		share = false
	}
	var key shareKey
	if share {
		// Attribute buckets are visited in map order, so hash commutatively.
		var h uint64
		for i, c := range s.hits {
			x := uint64(c.seq) + 1
			if i >= backdrop {
				x |= 7 << 32
			} else if i >= placeholder {
				x |= 5 << 32
			} else if i >= after {
				x |= 3 << 32
			} else if i >= before {
				x |= 2 << 32
			} else if i >= main {
				x |= 1 << 32
			}
			x |= uint64(c.set) << 35
			x *= 0x9e3779b97f4a7c15
			x ^= x >> 29
			h += x * 0xbf58476d1ce4e5b9
		}
		own := ""
		if n.Get("style") != "" {
			own = s.on.inline(n)
			h = (h ^ maphash.String(nameSeed, own)) * 0x9e3779b97f4a7c15
		}
		if s.rs.room || foreign || own != "" {
			for _, tall := range [2]bool{false, true} {
				if r := container(n.Above(), "", tall); r != nil {
					h = (h^math.Float64bits(r.w))*0x100000001b3 ^ math.Float64bits(r.h)
					r.units = true
				}
			}
		}
		h ^= s.units.gen * 0x9e3779b97f4a7c15
		if n.Tag == "svg" {
			for i, a := range [2]string{"width", "height"} {
				if v := n.Get(a); v != "" {
					h = (h ^ maphash.String(nameSeed, v)) * (uint64(2*i) + 0x100000001b3)
				}
			}
		}
		if sized(n) {
			for i, a := range [7]string{"width", "height", "frameborder", "border", "hspace", "vspace", "align"} {
				if v := n.Get(a); v != "" || a == "frameborder" && n.HasAttr(a) {
					h = (h ^ maphash.String(nameSeed, v)) * (uint64(2*i) + 0x100000001b3)
				}
			}
		}
		if svgElement(n) {
			for i, a := range svgAttrs {
				if v := n.Get(a); v != "" {
					h = (h ^ maphash.String(nameSeed, v)) * (uint64(2*i) + 0x100000001b3)
				}
			}
			for i, a := range svgText {
				if v := n.Get(a); v != "" {
					h = (h ^ maphash.String(nameSeed, v)) * (uint64(2*i) + 0x10000000233)
				}
			}
		}
		key = shareKey{parent, h}
		if st := s.shared[key]; st != nil {
			return st
		}
	}
	root := s.rootFont
	if n.Parent != nil && n.Parent.Type == dom.TypeDocument {
		root = s.on.medium() // rem on the root element itself is the initial size
	}
	take := func(from, to int) []*Rule {
		s.rules = s.rules[:0]
		for _, c := range s.hits[from:to] {
			s.rules = append(s.rules, c.r)
		}
		return s.rules
	}
	st := computeStyle(n, parent, take(0, main), "", s.on, root, s.remCache, s.units)
	if st.SnapType.Axis != "" || st.ScrollFirst {
		s.top().snaps = true
	}
	if before > main {
		if p := computeStyle(n, st, take(main, before), "before", s.on, root, s.remCache, s.units); p.HasContent && p.Display != "none" {
			st.Before = p
		}
	}
	if after > before {
		if p := computeStyle(n, st, take(before, after), "after", s.on, root, s.remCache, s.units); p.HasContent && p.Display != "none" {
			st.After = p
		}
	}
	if n.Top != 0 {
		if st.Position != "fixed" && n.Tag != "html" {
			st.Position = "absolute"
		}
		st.Behind = computeStyle(n, st, take(marker, backdrop), "backdrop", s.on, root, s.remCache, s.units)
		if st.Behind.Display == "inline" {
			st.Behind.Display = "block"
		}
	}
	if selection > backdrop {
		st.Selected = s.light(n, st, st.Selected, take(backdrop, selection), root)
	}
	if marker > placeholder && st.Display == "list-item" {
		st.Marker = computeStyle(n, st, take(placeholder, marker), "marker", s.on, root, s.remCache, s.units)
	}
	if placeholder > after {
		st.Placeholder = computeStyle(n, st, take(after, placeholder), "placeholder", s.on, root, s.remCache, s.units)
	}
	if partFrom < partTo && (st.Appearance == "none" || slices.ContainsFunc(s.hits[selection:partsEnd], func(c *crule) bool { return c.r.Origin != OriginUA })) {
		st.FieldParts = &Parts{}
		for i := partFrom; i < partTo; i++ {
			s.rules = s.rules[:0]
			for _, c := range s.hits[selection:partsEnd] {
				if c.r.Sel.PseudoElem == partNames[i] {
					s.rules = append(s.rules, c.r)
				}
			}
			st.FieldParts[i] = computeStyle(n, st, s.rules, partNames[i], s.on, root, s.remCache, s.units)
			st.ByFont = st.ByFont || st.FieldParts[i].ByFont
		}
	}
	for _, p := range [...]*Style{st.Before, st.After, st.Behind, st.Marker, st.Placeholder, st.Selected} {
		st.ByFont = st.ByFont || p != nil && p.ByFont
	}
	st.Bars = s.barsOf(n, st, s.hits[partsEnd:barsEnd], root)
	if len(s.hits) > barsEnd {
		st.Lit = s.lights(n, st, s.hits[barsEnd:], root)
		for _, of := range st.Lit {
			st.ByFont = st.ByFont || of.ByFont
		}
	}
	if share {
		if len(s.shared) > 1<<14 {
			clear(s.shared)
		}
		if s.shared == nil {
			s.shared = map[shareKey]*Style{}
		}
		s.shared[key] = st
		s.top().pooled++
	}
	return st
}
