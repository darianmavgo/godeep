package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// spot is where an inline element with nothing to show would stand.
type spot struct {
	node *dom.Node
	x, y float64
}

// An inline element with a block in it is parted: what comes before the block
// is on lines above it, and what comes after on lines below. In the segments
// of a box these nodes, whose parent is the element, stand for the place where
// it begins and the one where it ends.
const (
	beginTag = "::begins"
	endTag   = "::ends"
)

func edgeNode(of *dom.Node, tag string) *dom.Node {
	return &dom.Node{Type: dom.TypeElement, Tag: tag, Parent: of}
}

func isEdge(n *dom.Node) bool { return n.Tag == beginTag || n.Tag == endTag }

func onlyEdges(nodes []*dom.Node) bool {
	for _, n := range nodes {
		if !isEdge(n) {
			return false
		}
	}
	return true
}

// edgeSides are the margin, and the border with the padding, of the side that
// the edge n stands for.
func (e *engine) edgeSides(n *dom.Node, w float64) (margin, inner float64) {
	st, side := e.style(n.Parent), 3
	if n.Tag == endTag {
		side = 1
	}
	margin, _ = marginUsed(st.Margin[side], st.FontSize, w)
	pad, _ := css.Resolve(st.Padding[side], st.FontSize, w)
	return margin, pad + st.BorderWidth[side]
}

// partEdges leaves out the borders that a parted element doesn't have on
// these lines, which nodes are on.
func (e *engine) partEdges(b *Box, lines []Line, nodes []*dom.Node) {
	var begins, ends, parted map[*dom.Node]bool
	mark := func(m *map[*dom.Node]bool, n *dom.Node) {
		if *m == nil {
			*m = map[*dom.Node]bool{}
		}
		(*m)[n] = true
	}
	for _, n := range nodes {
		switch n.Tag {
		case beginTag:
			mark(&begins, n.Parent)
		case endTag:
			mark(&ends, n.Parent)
		}
		for p := parent(n); p != nil && p != b.Node && p.Type == dom.TypeElement; p = parent(p) {
			if e.style(p).Display == "contents" {
				continue
			}
			if !e.isInline(p) {
				break
			}
			mark(&parted, p)
		}
	}
	for n := range parted {
		if e.style(n).Cloned {
			continue
		}
		var first, last *Inline
		for i := range lines {
			for j := range lines[i].Inlines {
				if in := &lines[i].Inlines[j]; in.Node == n {
					if last = in; first == nil {
						first = in
					}
				}
			}
		}
		if first != nil && !begins[n] {
			first.Cut[0], first.BorderW[3] = true, 0
		}
		if last != nil && !ends[n] {
			last.Cut[1], last.BorderW[1] = true, 0
		}
	}
}

// standEmpty notes where the inline elements of a line without content are.
func (e *engine) standEmpty(b *Box, runs []Run, x, y float64) {
	was := len(b.empties)
	for i := range runs {
		for n := runs[i].Node; n != nil && n != b.Node && n.Type == dom.TypeElement; n = parent(n) {
			if e.style(n).Display == "contents" {
				continue
			}
			if !e.isInline(n) {
				break
			}
			known := false
			for _, s := range b.empties[was:] {
				known = known || s.node == n
			}
			if !known {
				b.empties = append(b.empties, spot{n, x, y})
			}
		}
	}
}

// shrunk is the width of the border box of n where it goes by its content, in
// room: as wide as that wants, and no narrower than it can be.
func (e *engine) shrunk(n *dom.Node, room, cbW float64) float64 {
	w := e.intrinsicBorderBoxWidth(n, cbW)
	if w > room {
		w = min(w, max(room, e.minContentWidth(n, cbW)))
	}
	return w
}

// selfPlace is where justify-self puts n, a block in the flow, in the block
// around it, "" if it fills that.
func (e *engine) selfPlace(n *dom.Node, st *css.Style) string {
	how := st.JustifySelf
	up := parent(n)
	if up == nil || up.Type != dom.TypeElement || floats(st) || outOfFlow(st) || isAtomicInlineDisplay(st.Display) || tablePart(st.Display) {
		return ""
	}
	in := e.style(up)
	for in.Display == "contents" || in.Display == "inline" {
		if up = parent(up); up == nil || up.Type != dom.TypeElement {
			return ""
		}
		in = e.style(up)
	}
	switch in.Display {
	case "block", "flow-root", "list-item", "inline-block", "table-cell", "table-caption":
	default:
		return ""
	}
	if how == "" || how == "auto" {
		how = in.JustifyItems
	}
	if how == "stretch" || how == "normal" || how == "auto" {
		return ""
	}
	return css.Across(how, in.RTL, st.RTL)
}

// markedOutside reports whether n is an item of a list with its marker beside
// it, which makes a line there even if nothing else is on it.
func (e *engine) markedOutside(n *dom.Node, st *css.Style) bool {
	return st.Display == "list-item" && !st.ListInside && e.markerStyle(n, st) != nil
}

// isItem reports whether n is an item of a flex box or a grid.
func (e *engine) isItem(n *dom.Node) bool {
	up := parent(n)
	for up != nil && up.Type == dom.TypeElement && e.style(up).Display == "contents" {
		up = parent(up)
	}
	if up == nil || up.Type != dom.TypeElement {
		return false
	}
	d := e.style(up).Display
	return strings.HasSuffix(d, "flex") || strings.HasSuffix(d, "grid")
}

// takeIn makes inline elements as high as those in them that have padding or
// borders, as Blink does: one that shows nothing itself has no box, and is
// where what is in it is.
func (e *engine) takeIn(on []Inline) {
	for i := len(on) - 1; i > 0; i-- {
		in := &on[i]
		if in.BorderW[0]+in.BorderW[2] == 0 && noLength(in.Style.Padding[0]) && noLength(in.Style.Padding[2]) && !in.taller {
			continue
		}
		up := parent(in.Node)
		for j := i - 1; j >= 0; j-- {
			if o := &on[j]; o.Node == up {
				if e.boxless(o, in) {
					bottom := max(o.Y+o.H, in.Y+in.H)
					o.Y = min(o.Y, in.Y)
					o.H, o.taller = bottom-o.Y, true
				}
				break
			}
		}
	}
}

// boxless reports whether o shows nothing itself, and in, an element in it,
// stands there as text of its own would.
func (e *engine) boxless(o, in *Inline) bool {
	st, cst := o.Style, in.Style
	if o.Painted() || st.Position == "relative" || st.Opacity < 1 || st.Filters != nil || st.Anchor != nil {
		return false
	}
	for i := range 4 {
		if !noLength(st.Padding[i]) || !noLength(st.Margin[i]) || !noLength(cst.Margin[i]) {
			return false
		}
	}
	if cst.VerticalAlign != "" && cst.VerticalAlign != "baseline" {
		return false
	}
	f, g := e.styleFace(st), e.styleFace(cst)
	if f.Ascent != g.Ascent || f.Descent != g.Descent {
		return false
	}
	for _, c := range e.composedChildren(o.Node) {
		if c.Type == dom.TypeElement && c.Tag != "br" {
			if d := e.style(c); d.Display != "inline" && d.Display != "none" && d.Display != "contents" || replacedTag(c.Tag) {
				return false // a box on the line gives it one
			}
		}
	}
	return true
}

func noLength(l css.Length) bool { return l.Value == 0 && l.Unit != css.UnitCalc }
