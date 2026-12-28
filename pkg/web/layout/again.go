package layout

import (
	"image"
	"math"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

// A style that changes in one place rarely moves the rest of the page. Again
// lays out a box around it as the last layout did. If what is around that box
// would learn nothing new from it (its size, its margins, its baseline and the
// widths it asks for are what they were), the rest of the layout holds.

// call is how a layout laid out a box.
type call struct {
	x, y, cbW, cbH     float64
	fill, inFlow, item bool
	ways               *ways      // all in which it was laid out
	mixed              bool       // floats or lines around it, or what it leaves to be placed, tie it to them
	definite, inner    bool       // as the engine had them
	as                 *css.Style // the style it was laid out with
	own                *css.Style // the style that it has
	at                 [4]float64 // x, y, w and h, before what is around it moved or stretched it
	margin             [4]float64 // then
	gave               outcome
	leans              [2]lean // what its first and last lines said of where it stands
	like1              *call   // the first of its ways that is like it, which has the leans of all
}

// outcome is what a box tells those around it, besides its size and its place.
type outcome struct {
	contentW, contentH   float64
	pad, border          [4]float64
	end                  margins
	moved                [2]float64
	least, most, clamped float64
}

func (b *Box) outcome() outcome {
	return outcome{b.ContentW, b.ContentH, b.Pad, b.BorderW, b.end, b.moved, b.least, b.most, b.clamped}
}

// ways is how an element was laid out, which may be more than once, to measure it.
type ways struct {
	first  *call
	others []*call
	many   bool // there were more
	round  int  // since which layout of the page
}

// asked is a width that was asked for, in a box that is room wide.
type asked struct {
	w, room float64
	by      int // which layout asked
}

// leastItemWidth is minContentWidth without the width that n is given.
func (e *engine) leastItemWidth(n *dom.Node, cbW float64) float64 {
	key := e.widthKey(n, cbW, true)
	key.free = true
	if v, ok := e.told(key, cbW); ok {
		return v.w
	}
	v := e.minContentWidthUncached(n, cbW, false)
	e.learn(key, asked{w: v, room: cbW})
	return v
}

// layoutBlock lays out n in a box that is cbW wide and cbH high (or less than
// 0), with its margins at x, y.
func (e *engine) layoutBlock(n *dom.Node, x, y, cbW, cbH float64) *Box {
	if n == nil {
		return nil
	}
	if len(e.calls) == cap(e.calls) {
		e.calls = make([]call, 0, 64)
	}
	e.calls = append(e.calls, call{x: x, y: y, cbW: cbW, cbH: cbH, fill: e.fill == n, inFlow: e.inFlow == n, item: e.item == n,
		as: e.style(n), mixed: len(e.floats) > 0 || e.clamp != nil, definite: e.definite, inner: e.inner})
	c := &e.calls[len(e.calls)-1]
	floats, pending, waited := len(e.floats), len(e.pending), e.waited
	way, keeps := e.ofItem(c)
	var known *kept
	if keeps {
		if i := slices.IndexFunc(e.kept[n], func(k *kept) bool { return k.same(&way) }); i >= 0 {
			known = e.kept[n][i]
		}
	}
	var b *Box
	if known != nil && known.box != nil {
		known.used = e.memory.round
		b = e.keptBox(known, c)
	}
	if b == nil {
		b = e.stayedBox(n, c)
	}
	if b == nil {
		if b = e.layoutBlockIn(n, x, y, cbW, cbH); b == nil {
			return nil
		}
		c.mixed = c.mixed || len(e.floats) != floats || len(e.pending) != pending || e.waited != waited && e.waits(n)
		if keeps && !c.mixed && !e.tied {
			b = e.keep(n, known, &way, b)
		}
	}
	e.know(n, c)
	c.at, c.margin, c.gave = [4]float64{b.X, b.Y, b.W, b.H}, b.Margin, b.outcome()
	b.from = c
	return b
}

// waits reports whether something in n waits for a box further out. There may be no more
// of them than before n was laid out: they take the place of those of an earlier time.
func (e *engine) waits(n *dom.Node) bool {
	for _, c := range e.pending {
		for p := c.node; p != nil; p = parent(p) {
			if p == n {
				return true
			}
		}
	}
	return false
}

// like reports whether c and o give the same box, but for its place.
func (c *call) like(o *call) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 } // sums that were made in another order
	size := func(a, b css.Length) bool {
		return a == b || a.Unit == css.UnitPx && b.Unit == css.UnitPx && near(a.Value, b.Value)
	}
	if !near(c.cbW, o.cbW) || !near(c.cbH, o.cbH) || c.fill != o.fill || c.inFlow != o.inFlow || c.item != o.item || c.mixed != o.mixed {
		return false
	}
	a, b := c.as, o.as
	return a == b || size(a.Width, b.Width) && a.MinWidth == b.MinWidth && a.MaxWidth == b.MaxWidth && a.FlexBasis == b.FlexBasis &&
		size(a.Height, b.Height) && a.MinHeight == b.MinHeight && a.MaxHeight == b.MaxHeight && a.Margin == b.Margin && a.Padding == b.Padding && a.BorderWidth == b.BorderWidth
}

// each calls do for b and the boxes in it, until it returns false.
func (b *Box) each(do func(*Box) bool) bool {
	if b == nil {
		return true
	}
	if !do(b) {
		return false
	}
	b.open()
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			if r := &b.Lines[i].Runs[j]; r.Box != nil && !r.Box.each(do) {
				return false
			}
		}
	}
	for _, c := range b.Children {
		if !c.each(do) {
			return false
		}
	}
	return true
}

// settled notes the styles that the boxes in b have in the end.
func (b *Box) settled() {
	b.each(func(b *Box) bool {
		if b.from != nil {
			b.from.own = b.Style
		}
		return true
	})
}

// found is a box that could be laid out again.
type found struct {
	box     *Box
	size    int  // how many boxes are in it
	twice   bool // the element has others
	columns bool // it is in columns, which part it
}

// Again brings root, the layout of a page, up to date after only the styles of
// the elements in changed have changed, or the text or the children in those whose
// styles are the same. It returns the boxes that it laid out
// again; before is told of each while it is as it was. If ok is false the page
// needs another layout, and root is of no use.
func Again(root *Box, styles map[*dom.Node]*css.Style, replaced map[*dom.Node]image.Image, fonts *skia.Fonts, focused *dom.Node, changed []css.Move, before func(*Box)) (parts []*Box, ok bool) {
	if root == nil || root.known == nil || root.known.tied || len(changed) > 256 {
		return nil, false
	}
	m := root.known
	if m.times > 1000 {
		return nil, false // it holds on to pseudo-elements that are gone
	}
	m.sweep()
	// from is the innermost element whose box may still be right around c.
	from := func(c css.Move) *dom.Node {
		if c.Old == c.New {
			return c.Node
		}
		return c.Node.Up()
	}
	around := map[*dom.Node]*found{}
	for _, c := range changed {
		if c.Old == nil || c.New == nil || m.counts && renumbers(c, styles) {
			return nil, false
		}
		for n := from(c); n != nil; n = n.Up() {
			if around[n] != nil {
				break
			}
			around[n] = &found{}
		}
	}
	all := survey(root, around, false)
	was := make(map[*dom.Node]answers, len(around))
	for n := range around {
		was[n] = m.answers(n)
	}
	for n := range around {
		m.drop(n)
		for at := parent(n); at != nil; at = parent(at) { // the slot that it is in, and what is around that
			if _, ok := was[at]; ok {
				break
			}
			was[at] = m.answers(at)
			m.drop(at)
		}
	}
	done := map[*dom.Node]bool{}
	spent, tied := 0, false
next:
	for _, c := range changed {
		for n := from(c); n != nil; n = n.Up() {
			if done[n] {
				continue next
			}
		}
		for n := from(c); ; n = n.Up() {
			if n == nil {
				return nil, false
			}
			f := around[n]
			if f.box == nil || f.twice || f.columns {
				continue
			}
			if spent += f.size; spent > all/2 {
				return nil, false // another layout is as cheap
			}
			before(f.box)
			e := newEngine(m, m.doc, styles, replaced, fonts, m.viewport, focused)
			e.leave(root.WindowBars[0], root.WindowBars[1])
			e.look(n, reachNone)
			if e.again(f.box, was[n]) {
				done[n] = true
				tied = tied || e.tied
				m.counts = m.counts || e.contents != nil
				parts = append(parts, f.box)
				break
			}
		}
	}
	// What is around the parts still has what it was told.
told:
	for n, a := range was {
		for up := n; up != nil; up = up.Up() {
			if done[up] {
				continue told
			}
		}
		m.restore(n, a)
	}
	m.tied = m.tied || tied
	Stack(root)
	return parts, true
}

// survey finds the boxes of the elements in around, and counts those in b.
func survey(b *Box, around map[*dom.Node]*found, columns bool) (size int) {
	if b == nil {
		return 0
	}
	in := columns || b.Style != nil && inColumns(b.Style)
	size = 1
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			size += survey(b.Lines[i].Runs[j].Box, around, in)
		}
	}
	for _, c := range b.Children {
		size += survey(c, around, in)
	}
	if b.Node != nil && !b.Anon {
		if f := around[b.Node]; f != nil {
			f.twice = f.box != nil
			f.box, f.size, f.columns = b, size, columns
		}
	}
	return size
}

// renumbers reports whether c may change what counters and quotes say further
// on in the page.
func renumbers(c css.Move, styles map[*dom.Node]*css.Style) bool {
	if c.Renumbers() {
		return true
	}
	if (c.Old.Display == "none") == (c.New.Display == "none") {
		return false
	}
	return counts(c.Node, styles)
}

// counts reports whether n or something in it takes part in counters or quotes.
func counts(n *dom.Node, styles map[*dom.Node]*css.Style) bool {
	if st := styles[n]; st != nil && st.Counts() {
		return true
	}
	for _, k := range n.Children {
		if counts(k, styles) {
			return true
		}
	}
	return n.ShadowRoot != nil && counts(n.ShadowRoot, styles)
}

// lean is an answer of lineBaseline, from the top of the box.
type lean struct {
	asked, ok bool
	at        float64
}

// steady reports whether nothing in b sticks to something further out.
func steady(b *Box) bool {
	return b.each(func(b *Box) bool { return !b.held && (b.Style == nil || b.Style.Position != "sticky") })
}

// anew lays out n as c did. It is nil if what is around n would learn something new.
func (e *engine) anew(n *dom.Node, c *call) *Box {
	if c.mixed {
		return nil
	}
	if c.fill {
		e.fill = n
	}
	if c.inFlow {
		e.inFlow = n
	}
	if c.item {
		e.item = n
	}
	var b *Box
	e.with(n, c.as, func() { b = e.layoutBlock(n, c.x, c.y, c.cbW, c.cbH) })
	if b == nil || b.from.mixed || b.from.at != c.at || b.from.margin != c.margin || b.from.gave != c.gave {
		return nil
	}
	for i, was := range c.like1.leans {
		if !was.asked {
			continue
		}
		lineBaseline(b, i == 1)
		if is := b.from.like1.leans[i]; is.ok != was.ok || math.Abs(is.at-was.at) > 1e-6 {
			return nil
		}
	}
	return b
}

// again lays out what is in old as it was laid out before, and reports whether
// that made no difference to what is around it.
func (e *engine) again(old *Box, told answers) bool {
	c, n := old.from, old.Node
	if c == nil || old.shares || c.ways.many || c.mixed || c.own != e.style(n) || isTable(c.own) || tablePart(c.own.Display) || byContent(c.own) || // what is around it asks in other ways too
		old.W != c.at[2] || old.H != c.at[3] || !steady(old) {
		return false
	}
	for i, k := range told.widths {
		was := told.asked[i]
		if k.cbW == math.MinInt64 && e.goesByRoom(n) {
			return false // nobody knows of which room
		}
		var w float64
		switch {
		case k.free:
			w = e.leastItemWidth(n, was.room)
		case k.min:
			w = e.minContentWidth(n, was.room)
		default:
			w = e.intrinsicBorderBoxWidth(n, was.room)
		}
		if w != was.w {
			return false
		}
	}
	if was := told.top; told.topped && e.topMargins(n, was.w) != was.topMargin {
		return false
	}
	if o := c.ways.first; o != c.like1 && e.anew(n, o) == nil {
		return false
	}
	for _, o := range c.ways.others {
		if o != c.like1 && e.anew(n, o) == nil {
			return false
		}
	}
	b := e.anew(n, c)
	if b == nil || b.outcome() != old.outcome() || !steady(b) {
		return false
	}
	shiftBox(b, old.X-b.X, old.Y-b.Y)
	b.X, b.Y = old.X, old.Y
	if b.barsChange(true) {
		return false
	}
	b.Style = c.own
	b.settled()
	b.unbar()
	b.Margin, b.rank, b.over, b.On = old.Margin, old.rank, old.over, old.On
	b.held, b.stuck, b.Pinned = old.held, old.stuck, old.Pinned
	b.WindowBars = old.WindowBars
	if outOfFlow(c.own) {
		b.Turn = old.Turn // place turns it
	}
	b.known = old.known
	*old = *b
	e.memory.stay(old)
	return true
}
