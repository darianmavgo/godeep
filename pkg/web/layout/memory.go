package layout

import (
	"hash/maphash"
	"image"
	"maps"
	"math"
	"reflect"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// Most of a page is the same from one layout to the next, as in Chromium, which
// keeps a layout result with each box. The memory is what layouts have found out.
// Before it is used, the page is compared with what it was then, and what is known of
// an element that differs, or that has one in it, is dropped.

// memory is what a layout knows for the next one of the page or a part of it.
type memory struct {
	doc      *dom.Node
	fonts    *skia.Fonts
	viewport float64
	window   [2]float64
	asked    map[intrKey]asked
	widths   map[*dom.Node][]intrKey // the keys of asked, by node
	tops     map[*dom.Node]knownTop
	laid     map[*dom.Node]*ways
	kept     map[*dom.Node][]*kept
	stayed   map[*dom.Node]*Box // the blocks of the last layout that the next may use as they are
	seen     map[*dom.Node]sight
	counts   bool // it has counters or quotes
	tied     bool // something goes by the place of an anchor
	times    int  // how many layouts have used it
	round    int  // and how many of those were of the whole page
	clean    int  // how many seen had when what is gone was dropped last
}

func newMemory(doc *dom.Node, fonts *skia.Fonts, viewport, w, h float64) *memory {
	return &memory{doc: doc, fonts: fonts, viewport: viewport, window: [2]float64{w, h}, asked: map[intrKey]asked{}, widths: map[*dom.Node][]intrKey{}, tops: map[*dom.Node]knownTop{},
		laid: map[*dom.Node]*ways{}, kept: map[*dom.Node][]*kept{}, stayed: map[*dom.Node]*Box{}, seen: map[*dom.Node]sight{}}
}

// fits reports whether m can be used for a layout of doc.
func (m *memory) fits(doc *dom.Node, fonts *skia.Fonts, viewport, w, h float64) bool {
	return keepsLayouts && m.doc == doc && m.fonts == fonts && m.viewport == viewport && m.window == [2]float64{w, h} && !m.tied && m.times < 1000
}

// Forget has the next layout find out everything anew: something has changed that isn't
// seen in the document or its styles, as the fonts.
func (b *Box) Forget() {
	if b != nil && b.known != nil {
		b.known.times = 1 << 30
	}
}

// learn notes a width that was asked for.
func (e *engine) learn(key intrKey, v asked) {
	if _, ok := e.intrCache[key]; !ok {
		e.memory.widths[key.node] = append(e.memory.widths[key.node], key)
	}
	v.by = e.memory.times
	e.intrCache[key] = v
}

// told is the width for key, if it is known, in a room that is cbW wide. The key has that
// rounded, which is only good enough within one layout.
func (e *engine) told(key intrKey, cbW float64) (v asked, ok bool) {
	v, ok = e.intrCache[key]
	return v, ok && (v.by == e.memory.times || v.room == cbW || key.cbW == math.MinInt64)
}

// sight is what a layout sees of a node by itself.
type sight struct {
	style *css.Style
	text  string
	other uint64 // its children, attributes and so on
	img   image.Image
	round int
}

var sightSeed = maphash.MakeSeed()

// see is what n is like now. kids are its children in the flat tree.
func (e *engine) see(n *dom.Node, kids []*dom.Node) sight {
	s := sight{style: e.styles[n], text: n.Text, img: e.replaced[n], round: e.memory.round}
	if n.Type != dom.TypeElement {
		return s
	}
	h := uint64(len(kids))
	add := func(v uint64) { h = (h ^ v) * 0x9e3779b97f4a7c15; h ^= h >> 29 }
	for _, c := range kids {
		add(maphash.Comparable(sightSeed, c))
	}
	attrs := uint64(0)
	for k, v := range n.Attr {
		if k != "class" && k != "style" { // they count by their styles
			attrs += maphash.String(sightSeed, k)*31 ^ maphash.String(sightSeed, v)
		}
	}
	add(attrs)
	add(uint64(n.State)<<2 | flag(n == e.focused)<<1 | flag(n.UprightBar))
	add(uint64(n.Top)<<1 | flag(n.LevelBar))
	if n.Density != 0 || n.Suggested != "" || n.Chosen != "" {
		add(maphash.Comparable(sightSeed, n.Density) ^ maphash.String(sightSeed, n.Suggested) ^ maphash.String(sightSeed, n.Chosen)*3)
	}
	if s.style != nil && s.style.Display == "list-item" {
		add(uint64(e.number(n)))
	}
	if s.style != nil { // what comes before n in the page has a say in counters and quotes
		for i, p := range [...]*css.Style{s.style.Marker, s.style.Before, s.style.After} {
			if p != nil && p.ContentParts != nil {
				for _, t := range e.content(n, [...]string{"::marker", "::before", "::after"}[i], p) {
					add(maphash.String(sightSeed, t))
				}
			}
		}
	}
	s.other = h
	return s
}

func flag(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// differs reports whether n, which was o, is another now. What it plays or is asked for
// is not in s.
func (s sight) differs(o sight, n *dom.Node) bool {
	return s.style != o.style || s.other != o.other || s.text != o.text || n.Media != nil || n.Date != nil || !sameImage(s.img, o.img)
}

func sameImage(a, b image.Image) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	t := reflect.TypeOf(a)
	return t == reflect.TypeOf(b) && t.Comparable() && a == b
}

// How much of what is known of the things in an element holds no more when it changes.
type reach int

const (
	reachNone    reach = iota
	reachHeights       // what goes by heights further out: only pictures do (highAround)
	reachAll
)

// reaches is what a change of the style of an element from a to b does to what is in it,
// though that gets the same room: it goes by the kind of box around it as well.
func reaches(a, b *css.Style) reach {
	switch {
	case a == nil || b == nil || a.Display != b.Display || a.Position != b.Position || a.FontSize != b.FontSize || a.AlignItems != b.AlignItems ||
		a.FlexDirection != b.FlexDirection || a.FlexWrap != b.FlexWrap || holdsFixed(a) != holdsFixed(b) || holdsAbsolute(a) != holdsAbsolute(b):
		return reachAll
	case a.Height != b.Height || a.MinHeight != b.MinHeight || a.MaxHeight != b.MaxHeight || a.BoxSizing != b.BoxSizing || a.Padding != b.Padding ||
		a.BorderWidth != b.BorderWidth || a.Margin != b.Margin || a.AlignSelf != b.AlignSelf || a.Top != b.Top || a.Bottom != b.Bottom:
		return reachHeights
	}
	return reachNone
}

// look compares n and what is in it with what they were, and drops what is known of what
// differs, and of what the change of something around it reaches. It reports whether any
// differ, and whether n is or has a picture that goes by the height around it.
func (e *engine) look(n *dom.Node, by reach) (differs, high bool) {
	m := e.memory
	kids := e.flat(n)
	now := e.see(n, kids)
	was, known := m.seen[n]
	differs = !known || now.differs(was, n)
	if differs && n.Type == dom.TypeElement {
		if !known {
			by = reachAll
		} else {
			by = max(by, reaches(was.style, now.style))
		}
	}
	if differs || was.round != now.round {
		m.seen[n] = now
	}
	if n.Type == dom.TypeElement && (now.style == nil || now.style.Display == "none") {
		if differs {
			m.drop(n)
		}
		return differs, false
	}
	if st := now.style; st != nil && n.Type == dom.TypeElement {
		high = (st.Height.OfRoom() || st.MinHeight.OfRoom() || st.MaxHeight.OfRoom()) && e.isReplaced(n)
	}
	for _, c := range kids {
		d, h := e.look(c, by)
		differs, high = differs || d, high || h
	}
	if w := m.laid[n]; w != nil && w.many && m.round-w.round > 2 {
		differs = true // so many ways that what is around it can't leave it, most of them of the past
	}
	if differs || by == reachAll || by == reachHeights && high {
		m.drop(n)
		for _, c := range kids {
			if c.Type == dom.TypeText { // the first of some texts stands for all
				m.drop(c)
			}
		}
	}
	return differs, high
}

// drop forgets n.
func (m *memory) drop(n *dom.Node) {
	delete(m.kept, n)
	delete(m.stayed, n)
	delete(m.laid, n)
	delete(m.tops, n)
	for _, k := range m.widths[n] {
		delete(m.asked, k)
	}
	delete(m.widths, n)
}

// compare looks at the whole page before its next layout, and drops what is gone.
func (e *engine) compare(root *dom.Node) {
	m := e.memory
	if m.round++; !keepsLayouts {
		return
	}
	e.look(root, reachNone)
	for n, s := range m.seen {
		if s.round != m.round {
			m.drop(n)
			delete(m.seen, n)
		}
	}
	m.unseen()
}

// sweep drops what has left the page since the last time, once that may be as much as what
// is there: layouts of parts of the page don't come across it, and it would be kept.
func (m *memory) sweep() {
	if len(m.seen) < 2*m.clean+16 {
		return
	}
	for n := range m.seen {
		if n.ShadowRootNode().Type != dom.TypeDocument {
			m.drop(n)
			delete(m.seen, n)
		}
	}
	m.unseen()
}

// unseen drops what a layout has made up, such as what stands for ::before: that is made anew.
func (m *memory) unseen() {
	m.clean = len(m.seen)
	gone := func(n *dom.Node) bool { _, ok := m.seen[n]; return !ok }
	maps.DeleteFunc(m.kept, func(n *dom.Node, _ []*kept) bool { return gone(n) })
	maps.DeleteFunc(m.stayed, func(n *dom.Node, _ *Box) bool { return gone(n) })
	maps.DeleteFunc(m.laid, func(n *dom.Node, _ *ways) bool { return gone(n) })
	maps.DeleteFunc(m.tops, func(n *dom.Node, _ knownTop) bool { return gone(n) })
	for n := range m.widths {
		if gone(n) {
			m.drop(n)
		}
	}
}

// compared notes what the layout of the page that has ended says for the next one.
func (e *engine) compared() {
	m := e.memory
	m.tied, m.counts = e.tied, e.contents != nil
	for n, l := range m.kept {
		if l = slices.DeleteFunc(l, func(k *kept) bool { return m.round-k.used > 1 }); len(l) == 0 {
			delete(m.kept, n)
		} else {
			m.kept[n] = l
		}
	}
}

// answers is what what is around an element was told of it.
type answers struct {
	widths []intrKey
	asked  []asked
	top    knownTop
	topped bool
	laid   *ways
	box    *Box // of stayed
}

func (m *memory) answers(n *dom.Node) (a answers) {
	a.widths = m.widths[n]
	for _, k := range a.widths {
		a.asked = append(a.asked, m.asked[k])
	}
	a.top, a.topped = m.tops[n]
	a.laid, a.box = m.laid[n], m.stayed[n]
	return a
}

func (m *memory) restore(n *dom.Node, a answers) {
	m.drop(n)
	for i, k := range a.widths {
		m.asked[k] = a.asked[i]
	}
	if len(a.widths) > 0 {
		m.widths[n] = a.widths
	}
	if a.topped {
		m.tops[n] = a.top
	}
	if a.laid != nil {
		m.laid[n] = a.laid
	}
	if a.box != nil {
		m.stayed[n] = a.box
	}
}
