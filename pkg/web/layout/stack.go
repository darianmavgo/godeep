package layout

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Layer is a box that is painted over the text and the boxes in the flow, or
// under them if Z is negative (CSS 2.2, appendix E).
type Layer struct {
	Box    *Box
	Z      int
	In     *Place
	Bottom float64 // the parentBottom for its Shift, in the layout
	top    int32   // its place in the top layer
}

// Place is the inside of a box that clips what is in it, or moves in the page
// as it is scrolled. Up is what holds it. A nil Place is the page.
type Place struct {
	Box    *Box
	Up     *Place
	Bottom float64
}

// Stack finds the layers below root and puts them in the order in which they
// are painted.
func Stack(root *Box) {
	if root != nil {
		root.Layer = false
		stackIn(root, root, places{root: root}, math.Inf(1))
		sortLayers(root)
	}
}

// places is where boxes go: those in the flow, the absolute and the fixed ones.
type places struct {
	flow, abs, fixed *Place
	root             *Box // which has the top layer
}

func (at places) of(b *Box) *Place {
	if b.Style != nil && !b.Anon {
		switch b.Style.Position {
		case "absolute":
			return at.abs
		case "fixed":
			return at.fixed
		}
	}
	return at.flow
}

// stackIn gives the layers in b to context.
func stackIn(b, context *Box, at places, bottom float64) {
	b.Layers = nil
	at.flow = at.of(b)
	if b.Turn != nil { // what is in it is painted apart from the rest
		at.flow = &Place{Box: b, Bottom: bottom}
	} else if b.Clips() || b.Pinned || b.sticks() {
		at.flow = &Place{b, at.flow, bottom}
	}
	b.Inside = at.flow
	items := false
	if st := b.Style; st != nil && !b.Anon {
		if holdsAbsolute(st) {
			at.abs = at.flow
		}
		if holdsFixed(st) {
			at.fixed = at.flow
		}
		switch st.Display {
		case "flex", "inline-flex", "grid", "inline-grid":
			items = true
		}
	}
	bottom = b.bottomFor(0, bottom)
	visit := func(c *Box, item bool) {
		if c == nil {
			return
		}
		z, holds := 0, false
		c.Layer, holds, z = c.stacking(item)
		top := c.top()
		if top != 0 {
			c.Layer, holds = true, true
			at.root.Layers = append(at.root.Layers, Layer{Box: c, Bottom: math.Inf(1), top: top})
		} else if c.Layer {
			context.Layers = append(context.Layers, Layer{Box: c, Z: z, In: at.of(c), Bottom: bottom})
		}
		if top != 0 {
			stackIn(c, c, places{root: at.root}, math.Inf(1))
			sortLayers(c)
		} else if holds {
			stackIn(c, c, at, bottom)
			sortLayers(c)
		} else {
			stackIn(c, context, at, bottom)
		}
	}
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			visit(b.Lines[i].Runs[j].Box, false)
		}
	}
	kids := b.Children
	if items && slices.ContainsFunc(kids, func(c *Box) bool { return c != nil && c.rank != 0 }) {
		kids = slices.Clone(kids)
		slices.SortStableFunc(kids, func(a, c *Box) int { return cmp.Compare(a.rank, c.rank) })
	}
	for _, c := range kids {
		visit(c, items)
	}
}

// rankItems gives the items of the flex or grid box b of n, which has some out
// of the flow, the order in which they are painted: by their order, then as
// they are in the document. In Children those out of the flow come last.
func (e *engine) rankItems(b *Box, n *dom.Node, st *css.Style) {
	if !strings.HasSuffix(st.Display, "flex") && !strings.HasSuffix(st.Display, "grid") {
		return
	}
	var all []*dom.Node
	order := func(n *dom.Node) int {
		if n.Type != dom.TypeElement {
			return 0
		}
		return e.style(n).Order
	}
	var collect func(*dom.Node)
	collect = func(n *dom.Node) {
		for _, c := range e.composedChildren(n) {
			if c.Type == dom.TypeElement && e.style(c).Display == "contents" {
				collect(c)
			} else {
				all = append(all, c)
			}
		}
	}
	collect(n)
	slices.SortStableFunc(all, func(a, b *dom.Node) int { return cmp.Compare(order(a), order(b)) })
	at := make(map[*dom.Node]int32, len(all))
	for i, c := range all {
		at[c] = int32(i) + 1
	}
	last := int32(1)
	for _, c := range b.Children {
		if c == nil {
			continue
		}
		if r := at[c.Node]; r != 0 {
			last = r
		}
		c.rank = last // text goes with what is before it
	}
}

func sortLayers(b *Box) {
	slices.SortStableFunc(b.Layers, func(a, c Layer) int { return cmp.Or(cmp.Compare(a.top, c.top), cmp.Compare(a.Z, c.Z)) })
}

// top is the place of b in the top layer, or 0.
func (b *Box) top() int32 {
	if b.Anon || b.Node == nil {
		return b.over
	}
	return b.Node.Top
}

// stacking reports whether b is a layer, whether the layers in it belong to it
// (it's a stacking context), and its z-index. item says that it's in a flex
// box or a grid.
func (b *Box) stacking(item bool) (layer, context bool, z int) {
	st := b.Style
	if st == nil || b.Anon {
		return false, false, 0
	}
	placed := st.Position != "" && st.Position != "static"
	if st.HasZIndex && (placed || item) {
		return true, true, st.ZIndex
	}
	context = st.Opacity < 1 || holdsFixed(st) || st.Isolated || st.Position == "fixed" || st.Position == "sticky"
	return placed || context, context, 0
}

// at is how far below its place in the layout what is in pl is shown. ok is
// false if a box that clips it hides the point x, pageY of the page.
func (pl *Place) at(x, pageY float64, v View) (off float64, ok bool) {
	if pl == v.base {
		return v.baseOff, !v.baseOut
	}
	if pl == nil {
		return 0, true
	}
	if off, ok = pl.Up.at(x, pageY, v); !ok {
		return 0, false
	}
	b := pl.Box
	off = b.Shift(off, pl.Bottom+off, v)
	return off, !b.Clips() || b.contains(x, pageY-off)
}

func (b *Box) contains(x, y float64) bool {
	return x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H
}

func (l *Layer) hit(x, pageY float64, v View) *dom.Node {
	off, ok := l.In.at(x, pageY, v)
	if !ok {
		return nil
	}
	return l.Box.hit(x, pageY, l.Box.Shift(off, l.Bottom+off, v), v)
}
