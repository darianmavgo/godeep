package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// absChild is an element out of the flow (position absolute or fixed). It
// waits for the box it is placed in to have its size, with an empty box in
// the tree where the flow would have put it.
type absChild struct {
	node   *dom.Node
	box    *Box // becomes the element's box; before that, W and H are the room fx and fy are of
	fx, fy float64
	inside *dom.Node // the positioned inline element it is placed in, if any
	of     *Box      // the flex box that fx and fy are about
	at     int       // the atom it stands before, on a line

	placed       bool
	sx, sy       float64 // the place in the flow, from the corner of the box it is placed in
	roomW, roomH float64 // of which fx and fy say where it goes
}

func outOfFlow(st *css.Style) bool { return st.Position == "absolute" || st.Position == "fixed" }

func transformed(st *css.Style) bool { return st.Transform != "" && st.Transform != "none" }

// holdsAbsolute reports whether absolute descendants are placed in the box.
func holdsAbsolute(st *css.Style) bool {
	return st.Position != "" && st.Position != "static" || transformed(st)
}

// hold makes the empty box of n, at the place the flow would give it.
func (e *engine) hold(n *dom.Node, x, y float64) *absChild {
	c := &absChild{node: n, box: &Box{Node: n, Style: e.style(n), X: x, Y: y}}
	e.pending = append(e.pending, c)
	return c
}

// holdItem holds a child of a flex box, as if it were the only item in it.
func (e *engine) holdItem(n *dom.Node, b *Box, x, y float64) {
	c := e.hold(n, x, y)
	b.Children = append(b.Children, c.box)
	st := b.Style
	if !strings.HasSuffix(st.Display, "flex") {
		return
	}
	c.of = b
	c.box.W, c.box.H = b.ContentW, b.ContentH
	main := 0.0
	switch st.JustifyContent {
	case "center", "space-around", "space-evenly":
		main = 0.5
	case "flex-end":
		main = 1
	}
	if strings.HasSuffix(st.FlexDirection, "-reverse") {
		main = 1 - main
	}
	align := st.AlignItems
	if self := c.box.Style.AlignSelf; self != "" && self != "auto" {
		align = self
	}
	cross := 0.0
	switch align {
	case "center":
		cross = 0.5
	case "flex-end":
		cross = 1
	}
	c.fx, c.fy = main, cross
	if strings.HasPrefix(st.FlexDirection, "column") {
		c.fx, c.fy = cross, main
	}
}

// placeAll places what waits from mark on and belongs in b. The rest goes on
// waiting for a box further out.
func (e *engine) placeAll(b *Box, mark int) {
	if len(e.pending) == mark {
		return
	}
	st := b.Style
	wait := append([]*absChild(nil), e.pending[mark:]...)
	e.pending = e.pending[:mark]
	for _, c := range wait {
		if !holdsAbsolute(st) || c.box.Style.Position == "fixed" && !transformed(st) {
			e.pending = append(e.pending, c)
			continue
		}
		b.abs = append(b.abs, c)
		e.placeIn(b, c)
	}
}

// placeIn places c in the padding box of b.
func (e *engine) placeIn(b *Box, c *absChild) {
	bw := b.BorderW
	e.place(c, b.X+bw[3], b.Y+bw[0], max(0, b.W-bw[1]-bw[3]), max(0, b.H-bw[0]-bw[2]))
}

// placeAgain places what depends on the height of b, which has changed.
func (e *engine) placeAgain(b *Box) {
	for _, c := range b.abs {
		if c.of == b {
			c.roomH = b.ContentH
		}
		st := e.style(c.node)
		if st.Bottom.Unit != css.UnitAuto || c.fy != 0 ||
			st.Top.Unit == css.UnitPercent || st.Height.Unit == css.UnitPercent || st.MaxHeight.Unit == css.UnitPercent || st.MinHeight.Unit == css.UnitPercent {
			mark := len(e.pending)
			e.placeIn(b, c)
			e.pending = e.pending[:mark] // what is fixed waits already
		}
	}
}

// placeRest places what no box holds: in the page, or the window.
func (e *engine) placeRest(w, h float64) {
	for len(e.pending) > 0 {
		wait := e.pending
		e.pending = nil
		for _, c := range wait {
			if c.box.Style.Position != "fixed" {
				e.place(c, 0, 0, w, h)
				continue
			}
			vw, vh := css.Viewport()
			if vw <= 0 {
				vw = w
			}
			if vh <= 0 {
				vh = h
			}
			e.place(c, 0, 0, vw, vh)
			c.box.Pinned = true
		}
	}
}

// place lays c out and places it in the box at x, y (CSS 2.1, 10.3.7 and
// 10.6.4).
func (e *engine) place(c *absChild, x, y, w, h float64) {
	n, st := c.node, e.style(c.node)
	font := st.FontSize
	if !c.placed {
		c.placed = true
		c.sx, c.sy = c.box.X-x, c.box.Y-y
		c.roomW, c.roomH = c.box.W, c.box.H
	}
	inset := func(l css.Length, of float64) (float64, bool) {
		if l.Unit == css.UnitAuto {
			return 0, false
		}
		return css.Resolve(l, font, of)
	}
	left, hasL := inset(st.Left, w)
	right, hasR := inset(st.Right, w)
	top, hasT := inset(st.Top, h)
	bottom, hasB := inset(st.Bottom, h)

	var m [4]float64
	var auto [4]bool
	for i := range m {
		m[i], auto[i] = marginUsed(st.Margin[i], font, w)
	}
	cp := *st
	for i := range m {
		cp.Margin[i] = css.Length{Unit: css.UnitPx, Value: m[i]}
	}
	pad, bw := resolveSides(st.Padding, font, w), st.BorderWidth
	px := func(v, chrome float64) css.Length {
		if st.BoxSizing != "border-box" {
			v -= chrome
		}
		return css.Length{Unit: css.UnitPx, Value: max(0, v)}
	}
	_, repl := e.replacedElem(n)
	if t := strings.ToLower(n.Get("type")); n.Tag == "input" && (t == "checkbox" || t == "radio") {
		repl = true // it has a size of its own
	}
	if st.Width.Unit == css.UnitAuto && !repl {
		chrome := pad[1] + pad[3] + bw[1] + bw[3]
		if hasL && hasR {
			cp.Width = px(w-left-right-m[1]-m[3], chrome)
		} else if v, ok := inset(st.Height, h); ok && st.AspectRatio > 0 {
			cp.Width = css.Length{Unit: css.UnitPx, Value: v * st.AspectRatio}
		} else if fit := e.intrinsicBorderBoxWidth(n, w); fit > 0 {
			room := w - left - right - m[1] - m[3]
			if !hasL && !hasR && c.fx == 0 {
				room -= c.sx
			}
			if fit > room {
				fit = min(fit, max(room, e.minContentWidth(n, w)))
			}
			cp.Width = px(fit, chrome)
		}
	}
	if st.Height.Unit == css.UnitAuto && !repl && hasT && hasB && (st.AspectRatio <= 0 || st.Width.Unit == css.UnitAuto) {
		cp.Height = px(h-top-bottom-m[0]-m[2], pad[0]+pad[2]+bw[0]+bw[2])
	}
	orig, had := e.styles[n]
	e.styles[n] = &cp
	b := e.layoutBlock(n, x, y, w, h)
	if had {
		e.styles[n] = orig
	} else {
		delete(e.styles, n)
	}
	if b == nil {
		*c.box = Box{Anon: true}
		return
	}
	if b.Style == &cp {
		b.Style = st
	}

	// along places the box on one axis: from is the margin before it, to the
	// one after.
	along := func(size, whole, a, z float64, hasA, hasZ bool, from, to int, static, room, f float64, up bool) float64 {
		switch {
		case hasA && hasZ:
			free := whole - a - z - size - m[from] - m[to]
			switch {
			case auto[from] && auto[to]:
				if free > 0 || up {
					m[from], m[to] = free/2, free/2
				}
			case auto[from]:
				m[from] = free
			case auto[to]:
				m[to] = free
			}
			return a + m[from]
		case hasA:
			return a + m[from]
		case hasZ:
			return whole - z - m[to] - size
		}
		return static + (room-size-m[from]-m[to])*f + m[from]
	}
	dx := along(b.W, w, left, right, hasL, hasR, 3, 1, c.sx, c.roomW, c.fx, false)
	dy := along(b.H, h, top, bottom, hasT, hasB, 0, 2, c.sy, c.roomH, c.fy, true)
	b.Margin = m
	if transformed(st) {
		tx, ty := evalTransformTranslate(st.Transform, font, b.W, b.H)
		dx, dy = dx+tx, dy+ty
	}
	shiftBox(b, x+dx-b.X, y+dy-b.Y)
	*c.box = *b
}

// placeHeld gives the elements held on lines their place in the flow, and
// places those that belong in an inline element.
func (e *engine) placeHeld(held []heldAt, lines []Line, x, y, w float64, align string) {
	for _, h := range held {
		c := h.child
		inline := strings.HasPrefix(c.box.Style.Display, "inline")
		c.box.X, c.box.Y = x, y
		if h.line < len(lines) {
			ln := lines[h.line]
			c.box.Y = ln.Y
			if len(ln.Runs) > 0 && inline {
				c.box.X = ln.Runs[0].X + h.x
			} else if h.x > 0 && !inline {
				c.box.Y = ln.Y + ln.H
			}
		} else if n := len(lines); n > 0 {
			c.box.Y = lines[n-1].Y + lines[n-1].H
		}
		if h.line >= len(lines) && inline {
			switch align {
			case "center":
				c.box.X = x + w/2
			case "right":
				c.box.X = x + w
			}
		}
		if c.inside == nil {
			e.pending = append(e.pending, c)
			continue
		}
		// The first and last lines of the element make the box.
		st := e.style(c.inside)
		face := e.fonts.Face(st.FontFamily, st.FontSize, st.FontWeight, st.FontStyle == "italic")
		x0, y0, x1, y1 := c.box.X, c.box.Y, c.box.X, c.box.Y
		found := false
		for _, ln := range lines {
			for i := range ln.Runs {
				r := &ln.Runs[i]
				if !within(r.Node, c.inside) {
					continue
				}
				if !found {
					x0, y0, x1, found = r.X, ln.Baseline-face.Ascent, r.X+r.W, true
				}
				x0, x1, y1 = min(x0, r.X), max(x1, r.X+r.W), ln.Baseline+face.Descent
			}
		}
		e.place(c, x0, y0, x1-x0, y1-y0)
	}
}

// heldAt is where on the lines an element is held.
type heldAt struct {
	child *absChild
	line  int
	x     float64 // from the start of the line
}

func within(n, of *dom.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == of {
			return true
		}
	}
	return false
}

// sortTree puts the boxes in the order they are painted.
func sortTree(b *Box) {
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			if in := b.Lines[i].Runs[j].Box; in != nil {
				sortTree(in)
			}
		}
	}
	for _, c := range b.Children {
		sortTree(c)
	}
	sortChildrenPaintOrder(b, b.Node)
}
