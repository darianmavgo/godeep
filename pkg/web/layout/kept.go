package layout

import (
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// An item of a flex box or a grid is laid out by its content first, and again
// once its size is known. With columns in columns that doubles at each level:
// what is ten levels deep was laid out a thousand times. So the box of an item
// that is laid out for the second time in the same way is kept, and nobody
// changes it. Who asks for one gets a shell of it: a copy of the box alone, which
// knows whose what is in it is. That is copied only if somebody looks into the
// shell, and then it is shells too. Most of them are thrown away unopened.

// keepsLayouts is off in tests that compare the two.
var keepsLayouts = true

// keptWays is how many ways to lay out an item are known at most.
const keptWays = 6

// kept is how an item was laid out, and its box if that was so twice.
type kept struct {
	call
	definite, inner bool
	used            int  // the layout of the page since which it was last asked for
	box             *Box // as it was before what is around it moved it
}

// ofItem is what the layout of the item n goes by, but for its place. ok is
// false if more has a say in it: floats and lines around it, an anchor, or a grid whose
// tracks it shares.
func (e *engine) ofItem(c *call) (k kept, ok bool) {
	if !keepsLayouts || !c.item || c.mixed || e.tied || e.subs != nil || e.inside != nil {
		return k, false
	}
	k = kept{call: *c, definite: e.definite, inner: e.inner}
	if !e.old && !byRoomHeight(c.as) {
		k.cbH = -1 // nothing in it can tell
	}
	return k, true
}

// byRoomHeight reports whether a box with the style st goes by the height of
// the one around it.
func byRoomHeight(st *css.Style) bool {
	part := func(l css.Length) bool { return l.OfRoom() || l.ByContent() }
	return st.HeightFills || part(st.Height) || part(st.MinHeight) || part(st.MaxHeight) || part(st.Top) || part(st.Bottom)
}

// same reports whether k and o are one way to lay out an item. The styles of
// an item are its own, or copies of it with other sizes.
func (k *kept) same(o *kept) bool {
	if k.cbW != o.cbW || k.cbH != o.cbH || k.fill != o.fill || k.inFlow != o.inFlow || k.definite != o.definite || k.inner != o.inner {
		return false
	}
	a, b := k.as, o.as
	return a == b || a.Display == b.Display && a.BoxSizing == b.BoxSizing && a.AspectRatio == b.AspectRatio && a.FlexBasis == b.FlexBasis &&
		a.Width == b.Width && a.MinWidth == b.MinWidth && a.MaxWidth == b.MaxWidth &&
		a.Height == b.Height && a.MinHeight == b.MinHeight && a.MaxHeight == b.MaxHeight &&
		a.Margin == b.Margin && a.Padding == b.Padding && a.BorderWidth == b.BorderWidth &&
		a.Left == b.Left && a.Right == b.Right && a.Top == b.Top && a.Bottom == b.Bottom
}

// know notes that n was laid out as c says.
func (e *engine) know(n *dom.Node, c *call) {
	w := e.laid[n]
	if w == nil {
		w = &ways{first: c, round: e.memory.round}
		e.laid[n] = w
	}
	c.ways, c.like1 = w, c
	if c == w.first || c.like(w.first) {
		c.like1 = w.first
		return
	}
	for _, o := range w.others {
		if c.like(o) {
			c.like1 = o
			return
		}
	}
	if len(w.others) == keptWays {
		w.many = true
		return
	}
	w.others = append(w.others, c)
}

// keep notes that n was laid out the way it says, and that b came of it if that
// is known to happen more than once. It returns the box for who asked.
func (e *engine) keep(n *dom.Node, known, way *kept, b *Box) *Box {
	if known != nil {
		known.call, known.box, known.used = way.call, b, e.memory.round
		return shellOf(b, 0, 0)
	}
	if len(e.kept[n]) < keptWays {
		way.used, way.box = e.memory.round, b
		e.kept[n] = append(e.kept[n], way)
		return shellOf(b, 0, 0)
	}
	return b
}

// keptBox is the box that k kept, for the call c.
func (e *engine) keptBox(k *kept, c *call) *Box {
	e.fill, e.inFlow, e.item = nil, nil, nil
	b := shellOf(k.box, c.x-k.x, c.y-k.y)
	if b.Style == k.as {
		b.Style = c.as
	}
	return b
}

// shell is what a box has that wasn't opened yet: what is in of is in it too,
// by further on.
type shell struct {
	of *Box
	by [2]float64
}

// shellOf is b, which nobody changes any more, by dx, dy from its place.
func shellOf(b *Box, dx, dy float64) *Box {
	o := *b
	if b.shut.of == nil {
		o.shut = shell{of: b}
		o.Children, o.Lines, o.Rules, o.Between, o.empties, o.abs = nil, nil, nil, nil, nil, nil
		o.Legend, o.tracks, o.Turn = nil, nil, nil
	}
	if b.from != nil {
		c := *b.from
		c.x, c.y, c.at[0], c.at[1] = c.x+dx, c.y+dy, c.at[0]+dx, c.at[1]+dy
		o.from = &c
	}
	shiftBox(&o, dx, dy)
	return &o
}

// open puts in b what is in it, if it is a shell. Whoever looks at more than its
// size and its place calls it first.
func (b *Box) open() {
	if b != nil && b.shut.of != nil {
		b.fill(nil)
	}
}

// openAll opens b and all that is in it.
func (b *Box) openAll() { b.each(func(*Box) bool { return true }) }

// fill opens the shell b. at has the boxes that were copied, if something out of
// the flow is placed in what b is in: that points to them.
func (b *Box) fill(at map[*Box]*Box) {
	of, by := b.shut.of, b.shut.by
	b.shut = shell{}
	deep := at != nil
	if len(of.abs) > 0 && at == nil {
		at, deep = map[*Box]*Box{}, true
	}
	if deep {
		at[of] = b
	}
	in := func(c *Box) *Box {
		if c == nil {
			return nil
		}
		o := shellOf(c, by[0], by[1])
		if deep {
			if at[c] = o; c.shut.of == nil {
				o.fill(at)
			}
		}
		return o
	}
	if of.Turn != nil {
		t := *of.Turn
		b.Turn = &t
	}
	b.Rules, b.Between, b.empties = slices.Clone(of.Rules), slices.Clone(of.Between), slices.Clone(of.empties)
	for i := range b.empties {
		b.empties[i].x += by[0]
		b.empties[i].y += by[1]
	}
	if len(of.Lines) > 0 {
		b.Lines = slices.Clone(of.Lines)
		for i := range b.Lines {
			ln := &b.Lines[i]
			ln.Runs, ln.Inlines = slices.Clone(ln.Runs), slices.Clone(ln.Inlines)
			for j := range ln.Runs {
				ln.Runs[j].Box = in(ln.Runs[j].Box)
			}
			ln.Y += by[1]
			ln.Baseline += by[1]
			for j := range ln.Runs {
				ln.Runs[j].X += by[0]
				ln.Runs[j].Y += by[1]
			}
			for j := range ln.Inlines {
				ln.Inlines[j].X += by[0]
				ln.Inlines[j].Y += by[1]
			}
		}
	}
	if len(of.Children) > 0 {
		b.Children = make([]*Box, len(of.Children))
		for i, c := range of.Children {
			if b.Children[i] = in(c); c == of.Legend {
				b.Legend = b.Children[i]
			}
		}
	}
	if b.Legend == nil {
		b.Legend = in(of.Legend)
	}
	if of.tracks != nil {
		t := *of.tracks
		t.size, t.share, t.items = slices.Clone(t.size), slices.Clone(t.share), slices.Clone(t.items)
		for i := range t.items {
			if k := slices.Index(of.Children, t.items[i].box); k >= 0 {
				t.items[i].box = b.Children[k]
			}
		}
		b.tracks = &t
	}
	for _, a := range of.abs {
		o := *a
		for _, p := range []**Box{&o.box, &o.of, &o.cell, &o.in} {
			if c := at[*p]; c != nil {
				*p = c
			}
		}
		b.abs = append(b.abs, &o)
	}
}
