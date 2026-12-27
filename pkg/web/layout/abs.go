package layout

import (
	"slices"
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
	cell   *Box      // the grid that it is a child of

	cornerX, cornerY float64 // of its area, from that of the grid it is in
	at               int     // the atom it stands before, on a line

	in           *Box // it is placed in, nil for the page
	loose        bool // in is the page: no box holds it
	placed       bool
	sx, sy       float64 // the place in the flow, from the corner of the box it is placed in
	roomW, roomH float64 // of which fx and fy say where it goes
}

func outOfFlow(st *css.Style) bool { return st.Position == "absolute" || st.Position == "fixed" }

func transformed(st *css.Style) bool { return st.Transform != "" && st.Transform != "none" }

// holdsFixed reports whether fixed descendants are placed in the box too.
func holdsFixed(st *css.Style) bool {
	return transformed(st) || st.Filters != nil || st.Masked() || st.Backdrop != nil || st.Contains(css.ContainLayout|css.ContainPaint)
}

// holdsAbsolute reports whether absolute descendants are placed in the box.
func holdsAbsolute(st *css.Style) bool {
	return st.Position != "" && st.Position != "static" || holdsFixed(st)
}

// hold makes the empty box of n, at the place the flow would give it.
func (e *engine) hold(n *dom.Node, x, y float64) *absChild {
	c := &absChild{node: n, box: &Box{Node: n, Style: e.style(n), X: x, Y: y}}
	e.pending = append(e.pending, c)
	e.waited++
	return c
}

// holdItem holds a child of a flex box, as if it were the only item in it.
func (e *engine) holdItem(n *dom.Node, b *Box, x, y float64) {
	c := e.hold(n, x, y)
	b.Children = append(b.Children, c.box)
	st := b.Style
	if strings.HasSuffix(st.Display, "grid") {
		c.cell = b
		c.box.W, c.box.H = b.ContentW, b.ContentH
		c.fx, c.fy = inCell(st, c.box.Style)
		return
	}
	if !strings.HasSuffix(st.Display, "flex") {
		return
	}
	c.of = b
	c.box.W, c.box.H = b.ContentW, b.ContentH
	main := 0.0
	switch strings.TrimPrefix(st.JustifyContent, "safe ") {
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
	switch strings.TrimPrefix(align, "safe ") {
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
	for i := 0; i < len(wait); i++ {
		c := wait[i]
		if c.node.Top != 0 || !holdsAbsolute(st) || c.box.Style.Position == "fixed" && !holdsFixed(st) {
			e.pending = append(e.pending, c)
			continue
		}
		b.abs = append(b.abs, c)
		from := len(e.pending)
		e.placeIn(b, c)
		wait = append(wait, e.pending[from:]...) // what is fixed in it may belong in b too
		e.pending = e.pending[:from]
	}
}

// placeIn places c in the padding box of b.
func (e *engine) placeIn(b *Box, c *absChild) {
	c.in, c.loose = b, false
	bw := b.BorderW
	if b.cells != nil {
		e.placeInCells(b, c)
		return
	}
	e.place(c, b.X+bw[3], b.Y+bw[0], max(0, b.W-bw[1]-bw[3]), max(0, b.H-bw[0]-bw[2]))
}

// placeAgain places what depends on the height of b, which has changed.
func (e *engine) placeAgain(b *Box) {
	b.open()
	for _, c := range b.abs {
		if c.of == b {
			c.roomH = b.ContentH
		}
		st := e.style(c.node)
		if st.Bottom.Unit != css.UnitAuto || c.fy != 0 || b.cells != nil ||
			tied(st) || st.Top.Unit == css.UnitPercent || st.Height.Unit == css.UnitPercent || st.MaxHeight.Unit == css.UnitPercent || st.MinHeight.Unit == css.UnitPercent {
			e.placeAnew(b, c)
		}
	}
}

// placeAnew places c in b once more. What is fixed in it has new boxes then, which take
// the place of those that b or a box further out has.
func (e *engine) placeAnew(b *Box, c *absChild) {
	mark := len(e.pending)
	e.placeIn(b, c)
	fresh := slices.Clone(e.pending[mark:])
	e.pending = e.pending[:mark]
	for _, f := range fresh {
		same := func(o *absChild) bool { return o.node == f.node }
		if i := slices.IndexFunc(b.abs, same); i >= 0 {
			b.abs[i] = f
			e.placeAnew(b, f)
		} else if i := slices.IndexFunc(e.pending, same); i >= 0 {
			e.pending[i] = f
		} else {
			e.pending = append(e.pending, f)
		}
	}
}

// placeRest places what no box holds: in the page, or the window.
func (e *engine) placeRest(root *Box, w, h float64) {
	for len(e.pending) > 0 {
		wait := e.pending
		e.pending = nil
		for _, c := range wait {
			c.in = root
			c.loose = true
			if c.box.Style.Position != "fixed" {
				e.place(c, 0, 0, w, h)
				continue
			}
			vw, vh := e.windowW, e.windowH
			if vw <= 0 {
				vw = w
			}
			if vh <= 0 {
				vh = h
			}
			if st := e.style(c.node); tied(st) {
				if a := e.anchorOf(c, st.Anchor.Default()); a.ok && !a.pinned {
					// It goes with its anchor when the page scrolls.
					e.place(c, 0, e.doc.Scrolled, vw, vh)
					continue
				}
			}
			e.place(c, 0, 0, vw, vh)
			c.box.Pinned = true
		}
	}
}

// place lays c out and places it in the box at x, y.
func (e *engine) place(c *absChild, x, y, w, h float64) {
	st := e.style(c.node)
	if !c.placed {
		c.placed = true
		c.sx, c.sy = c.box.X-x, c.box.Y-y
		c.roomW, c.roomH = c.box.W, c.box.H
	}
	if tied(st) {
		e.placeTied(c, st, x, y, w, h)
		return
	}
	e.placeBy(c, st, x, y, w, h, nil)
}

// placeBy places c in the box at x, y as st says (CSS 2.1, 10.3.7 and 10.6.4).
// If t isn't nil, the box is the area that t is about.
func (e *engine) placeBy(c *absChild, st *css.Style, x, y, w, h float64, t *tie) {
	n := c.node
	font := st.FontSize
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
	var how [2]string
	if t != nil {
		how = t.how
		hasL, hasR = hasL || t.area || how[0] == "anchor", hasR || t.area || how[0] == "anchor"
		hasT, hasB = hasT || t.area || how[1] == "anchor", hasB || t.area || how[1] == "anchor"
		t.flip[0], t.flip[1] = t.flip[0] && (hasL || hasR), t.flip[1] && (hasT || hasB) // its place in the flow is the same any way around
	}
	fills := func(axis int) bool { return how[axis] == "" || how[axis] == "stretch" }

	var m [4]float64
	var auto [4]bool
	for i := range m {
		m[i], auto[i] = marginUsed(st.Margin[i], font, w)
		if auto[i] && how[(i+1)%2] != "" {
			m[i], auto[i] = 0, false
		}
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
	if isField(n) || n.Tag == "button" {
		repl = true // it has a size of its own
	}
	if st.Width.Unit == css.UnitAuto && !repl {
		chrome := pad[1] + pad[3] + bw[1] + bw[3]
		if hasL && hasR && fills(0) {
			cp.Width = px(w-left-right-m[1]-m[3], chrome)
		} else if v, ok := inset(st.Height, h); ok && st.AspectRatio > 0 {
			cp.Width = css.Length{Unit: css.UnitPx, Value: v * st.AspectRatio}
		} else {
			fit := e.intrinsicBorderBoxWidth(n, w)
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
	if st.Height.Unit == css.UnitAuto && !st.HeightFits && !repl && hasT && hasB && fills(1) && (st.AspectRatio <= 0 || st.Width.Unit == css.UnitAuto) {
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
		*c.box = Box{Anon: true, rank: c.box.rank}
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
	held := e.holdAs(c, st, x, y, w, h, [4]float64{left, top, right, bottom}, [4]bool{hasL, hasT, hasR, hasB}, t)
	if t != nil {
		if hasL && hasR && !fills(0) {
			dx = t.align(0, left+m[3], w-right-m[1], b.W)
		}
		if hasT && hasB && !fills(1) {
			dy = t.align(1, top+m[0], h-bottom-m[2], b.H)
		}
		t.fits = dx-m[3] >= left-0.02 && dx+b.W+m[1] <= w-right+0.02 && dy-m[0] >= top-0.02 && dy+b.H+m[2] <= h-bottom+0.02
		x, y, dx, dy = t.turned(x, y, dx, dy, b.W, b.H, &m)
	}
	b.goesBy = held
	if b.Margin = m; t != nil {
		b.Place = t.place
	}
	if transformed(st) {
		tx, ty := b.turn(st)
		dx, dy = dx+tx, dy+ty
	}
	shiftBox(b, x+dx-b.X, y+dy-b.Y)
	b.rank = c.box.rank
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
		face := e.styleFace(st)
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
