package content

import (
	"image"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
	"github.com/darianmavgo/gomium/web/snap"
)

// What the developer tools draw over the page: boxes, grids and flex boxes.

// LocalQuad is where a rectangle is shown that is measured from the corner of n's border box.
func (p *Page) LocalQuad(n *dom.Node, x, y, w, h float64) [8]float64 {
	n = p.boxed(n)
	bx, by, _, _, _ := p.boxIndex().NodeRect(n)
	return p.corners(n, bx+x, by+y, w, h)
}

// GridOf tells the tracks of the grid that n is.
func (p *Page) GridOf(n *dom.Node) (cols, rows layout.GridAxis, areas map[string]layout.GridArea, ok bool) {
	if b := p.boxIndex().Box(p.boxed(n)); b != nil && b.Style != nil && strings.HasSuffix(b.Style.Display, "grid") {
		return b.Grid()
	}
	return cols, rows, nil, false
}

// FlexOf tells the items of the flex box that n is.
func (p *Page) FlexOf(n *dom.Node) (lines [][]layout.FlexItem, ok bool) {
	if b := p.boxIndex().Box(p.boxed(n)); b != nil && b.Style != nil && strings.HasSuffix(b.Style.Display, "flex") {
		return b.FlexLines(), true
	}
	return nil, false
}

// BaseSizeOf is the size that n starts from as an item of a flex box, and whether that
// box puts its items below each other. ok is false if n isn't one or its style doesn't say.
func (p *Page) BaseSizeOf(n *dom.Node) (size float64, column, border, ok bool) {
	b := p.boxIndex().Box(p.boxed(n))
	if b == nil || b.Style == nil || !p.InFlex(n) || b.Style.Position == "absolute" || b.Style.Position == "fixed" {
		return 0, false, false, false
	}
	column = strings.HasPrefix(p.Styles[p.boxParent(n)].FlexDirection, "column")
	size, ok = layout.BaseSize(b.Style, column)
	return size, column, b.Style.BoxSizing == "border-box", ok
}

// InFlex reports whether n is in a flex box, which makes an item of it.
func (p *Page) InFlex(n *dom.Node) bool {
	st := p.Styles[p.boxParent(n)]
	return st != nil && strings.HasSuffix(st.Display, "flex")
}

func (p *Page) boxParent(n *dom.Node) *dom.Node {
	up := n.Parent
	for up != nil && p.boxless(up) {
		up = up.Parent
	}
	return up
}

// SnapsOf tells where n, or the document for the window, comes to rest as it is scrolled.
func (p *Page) SnapsOf(n *dom.Node) (b snap.Box, at [2]float64, ok bool) {
	p.ensureBox()
	if n == p.Doc.First("html") {
		n = p.Doc
	}
	s := p.scroll.snaps[n]
	if s == nil {
		return b, at, false
	}
	if n == p.Doc {
		return s.Box, [2]float64{p.scrollX, p.scrollY}, true
	}
	if in := p.boxIndex().Box(n); in != nil {
		at = in.Scrolled
	}
	return s.Box, at, true
}

// BoxName is what Chromium calls the kind of box that n has: "" if it has none.
func (p *Page) BoxName(n *dom.Node) string {
	if n.Type == dom.TypeText {
		return "LayoutText"
	}
	st := p.Styles[n]
	if st == nil {
		if b := p.boxIndex().Box(p.boxed(n)); b != nil {
			st = b.Style
		}
	}
	if st == nil || st.Display == "none" || st.Display == "contents" {
		return ""
	}
	if n.NS != "" {
		switch n.Tag {
		case "svg":
			return "LayoutSVGRoot"
		case "g", "a":
			return "LayoutSVGContainer"
		case "text":
			return "LayoutSVGText"
		case "tspan":
			return "LayoutSVGTSpan"
		case "textPath":
			return "LayoutSVGTextPath"
		case "image":
			return "LayoutSVGImage"
		case "rect":
			return "LayoutSVGRect"
		case "circle", "ellipse":
			return "LayoutSVGEllipse"
		case "path", "line", "polyline", "polygon":
			return "LayoutSVGPath"
		}
	}
	switch n.Tag {
	case "br":
		return "LayoutBR"
	case "wbr":
		return "LayoutWordBreak"
	case "img":
		return "LayoutImage"
	case "iframe":
		return "LayoutIFrame"
	case "canvas":
		return "LayoutHTMLCanvas"
	case "video":
		return "LayoutVideo"
	case "audio":
		return "LayoutMedia"
	case "fieldset":
		return "LayoutFieldset"
	case "textarea":
		return "LayoutTextControlMultiLine"
	case "input":
		switch inputType(n) {
		case "checkbox", "radio", "button", "submit", "reset", "color", "image", "file", "range", "hidden":
		default:
			return "LayoutTextControlSingleLine"
		}
	}
	switch d := st.Display; {
	case strings.HasSuffix(d, "flex"):
		return "LayoutFlexibleBox"
	case strings.HasSuffix(d, "grid"):
		return "LayoutGrid"
	case d == "table", d == "inline-table":
		return "LayoutTable"
	case d == "table-row":
		return "LayoutTableRow"
	case d == "table-cell":
		return "LayoutTableCell"
	case d == "table-caption":
		return "LayoutTableCaption"
	case d == "table-column", d == "table-column-group":
		return "LayoutTableCol"
	case strings.HasPrefix(d, "table-"):
		return "LayoutTableSection"
	case d == "list-item":
		return "LayoutListItem"
	case d == "inline" && !p.standsAlone(n, st):
		return "LayoutInline"
	}
	return "LayoutBlockFlow"
}

// KeyboardFocusable reports whether the Tab key can get to n.
func (p *Page) KeyboardFocusable(n *dom.Node) bool {
	st := p.Styles[n]
	if n.Type != dom.TypeElement || st == nil || st.Visibility == "hidden" || p.BoxName(n) == "" {
		return false
	}
	at, err := strconv.Atoi(strings.TrimSpace(n.Get("tabindex")))
	if err == nil {
		return at >= 0 && !(n.Tag == "input" && inputType(n) == "hidden")
	}
	return takesFocus(n)
}

// Querying are the elements in the container n whose rules go by its size, without those that
// are not shown: Chromium has no styles for them.
func (p *Page) Querying(n *dom.Node) (l []*dom.Node) {
	var from []*css.Source
	for _, s := range p.InspectSheets() {
		if !s.Disabled && !s.Failed {
			src := css.NewSource(s.Text, css.OriginAuthor, s.In, s.Root)
			src.Drop(s.Gone)
			src.OwnedBy(s.Holder())
			from = append(from, src)
		}
	}
	in := p.Inspector(from)
	var walk func(n *dom.Node)
	walk = func(at *dom.Node) {
		for _, c := range at.Children {
			if st := p.Styles[c]; c.Type != dom.TypeElement || st == nil || st.Display == "none" {
				continue
			}
			if in.Asks(c, n) {
				l = append(l, c)
			}
			walk(c)
		}
	}
	walk(n)
	return l
}

// AnyNodeAt is what is seen at a point of the document, in a frame if there is one, also
// if it lets the mouse through.
func (p *Page) AnyNodeAt(docX, docY float64) *dom.Node {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.AnyNodeAt(x, y)
	}
	if box := p.ensureBox(); box != nil {
		v := p.view()
		v.All = true
		if n := box.HitTest(docX, docY, v); n != nil {
			return n
		}
	}
	return p.Doc.First("html")
}

// SeenAt is AnyNodeAt, or NodeAt if through isn't set, for the tools: with part, such as
// "::before", it is that pseudo-element of n.
func (p *Page) SeenAt(docX, docY float64, through bool) (n *dom.Node, part string) {
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.SeenAt(x, y, through)
	}
	if n = p.NodeAt(docX, docY); through {
		n = p.AnyNodeAt(docX, docY)
	}
	if box := p.ensureBox(); box != nil {
		v := p.view()
		v.All, v.Generated = through, true
		if g := box.HitTest(docX, docY, v); g != nil && g.Parent == n && strings.HasPrefix(g.Tag, "::") {
			return n, g.Tag
		}
	}
	return n, ""
}

// RenderOver paints the window of p over the picture dst, which is opaque, without the
// background that every page has.
func (p *Page) RenderOver(dst *image.NRGBA, scale float64) {
	if box := p.LayoutBox(p.viewportW, nil); box != nil {
		paint.PaintOnto(dst, box, scale)
	}
}

// AnchorFor is the element that n is placed by, that with this name or its default one if
// name is nil. ok is false if n has no box of its own.
func (p *Page) AnchorFor(n *dom.Node, name *string) (a *dom.Node, ok bool) {
	st := p.Styles[n]
	if st == nil || p.BoxName(n) == "" || p.BoxName(n) == "LayoutInline" {
		return nil, false
	}
	return layout.AnchorFor(p.Styles, n, name), true
}

// FloatShape is the shape of the float n that lines go along, nil if it has
// none. x and y are where its border box would be in the window without the
// transforms of n and of what it is in.
func (p *Page) FloatShape(n *dom.Node) (s *layout.FloatShape, x, y float64) {
	ix := p.boxIndex()
	b := ix.Box(n)
	if b == nil || b.FloatShape() == nil {
		return nil, 0, 0
	}
	at := p.LocalQuad(n, 0, 0, 0, 0)
	x, y = at[0], at[1]
	moved := false
	dx, dy := 0.0, 0.0
	for up := n; up != nil; up = up.Up() {
		if st := p.Styles[up]; st != nil && st.Transform != "" && st.Transform != "none" {
			if k := ix.Box(up); k != nil {
				sx, sy := k.Slid()
				dx, dy, moved = dx+sx, dy+sy, true
			}
		}
	}
	if moved {
		x, y = b.X-dx-p.scrollX, b.Y-dy-p.scrollY
	}
	return b.FloatShape(), x, y
}

// HeldBy tells what n goes by, if it is out of the flow, and where: put gives the place in
// the window of a point from the corner that the numbers in by are measured from.
func (p *Page) HeldBy(n *dom.Node) (by *layout.Held, put func(x, y float64) (float64, float64)) {
	b := p.boxIndex().Box(p.boxed(n))
	if b == nil || b.Held() == nil {
		return nil, nil
	}
	by = b.Held()
	if by.By == nil {
		return by, func(x, y float64) (float64, float64) {
			if b.Pinned {
				return x, y
			}
			return x - p.scrollX, y - p.scrollY
		}
	}
	return by, func(x, y float64) (float64, float64) {
		q := p.LocalQuad(by.By, x, y, 0, 0)
		return q[0], q[1]
	}
}

// AnchorName is what the developer tools call the anchor of n: by the name that n goes by,
// its own, its id or its tag.
func (p *Page) AnchorName(n, anchor *dom.Node) string {
	if st := p.Styles[n]; st != nil {
		if name := st.Anchor.Default(); strings.HasPrefix(name, "--") {
			return name
		}
	}
	if st := p.Styles[anchor]; st != nil && st.Anchor != nil && len(st.Anchor.Names) > 0 {
		return st.Anchor.Names[0]
	}
	if id := anchor.Attr["id"]; id != "" {
		return "#" + id
	}
	return strings.ToLower(anchor.Tag)
}
