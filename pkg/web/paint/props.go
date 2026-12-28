package paint

import (
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// The property trees of a page, as Blink's paint_property_tree_builder.cc makes them: what
// moves, what clips and what blends. The layers of the developer tools are made by them.
// Nothing here is used to paint the window.

// zone is a rectangle of places that needn't be whole ones.
type zone struct{ x0, y0, x1, y1 float64 }

func (a zone) empty() bool { return a.x1 <= a.x0 || a.y1 <= a.y0 }
func (a zone) w() float64  { return max(0, a.x1-a.x0) }
func (a zone) h() float64  { return max(0, a.y1-a.y0) }
func (a zone) move(x, y float64) zone {
	return zone{a.x0 + x, a.y0 + y, a.x1 + x, a.y1 + y}
}
func (a zone) grow(d float64) zone { return zone{a.x0 - d, a.y0 - d, a.x1 + d, a.y1 + d} }
func (a zone) out() zone {
	return zone{math.Floor(a.x0 + 1e-4), math.Floor(a.y0 + 1e-4), math.Ceil(a.x1 - 1e-4), math.Ceil(a.y1 - 1e-4)}
}
func (a zone) has(b zone) bool {
	return b.empty() || a.x0 <= b.x0 && a.y0 <= b.y0 && a.x1 >= b.x1 && a.y1 >= b.y1
}
func (a zone) with(b zone) zone {
	switch {
	case a.empty():
		return b
	case b.empty():
		return a
	}
	return zone{min(a.x0, b.x0), min(a.y0, b.y0), max(a.x1, b.x1), max(a.y1, b.y1)}
}
func (a zone) cut(b zone) zone {
	a = zone{max(a.x0, b.x0), max(a.y0, b.y0), min(a.x1, b.x1), min(a.y1, b.y1)}
	if a.empty() {
		return zone{}
	}
	return a
}
func (a zone) meets(b zone) bool { return !a.cut(b).empty() }

var everywhere = zone{-1 << 30, -1 << 30, 1 << 30, 1 << 30}

// xform is a node of the transform tree.
type xform struct {
	up     *xform
	m      css.Matrix4 // from its space to that of up
	at     [2]float64  // the place in the layout of what is at 0, 0 of its space
	deep   bool        // it is in the space of up, which isn't put on a page
	hidden bool        // what is in it isn't seen from behind
	why    Reasons
	scroll *scroller
	fixed  *scroller // it stays where it is as that scrolls
	stick  *Sticky
	moving bool // an animation moves it
	gone   bool // it is taken for a part of what it is in: decomposite
	screen *css.Matrix4
}

// scroller is a box, or a window, that scrolls what is in it.
type scroller struct {
	node     *dom.Node
	port     zone // in the space around it
	w, h     float64
	x, y     bool // which ways by hand
	at       [2]float64
	layered  bool // it is moved without painting it again
	window   bool
	bars     []zone
	prefers  bool // it is better moved so, even if letters are less sharp for that
	backside zone // what its contents have a background for
}

// Sticky is what a sticky box goes by.
type Sticky struct {
	Box, Holder [4]float64 // x, y, width and height
}

// clip is a node of the clip tree.
type clip struct {
	points [][2]float64 // of a polygon that it is
	up     *clip
	t      *xform
	r      zone
	rad    skia.Radii
	of     *layout.Box // whose clip-path it is
	by     painter     // that paints of
	view   bool        // of a window
	scroll *scroller   // that it is the port of
}

// effect is a node of the effect tree.
type effect struct {
	up      *effect
	t       *xform
	out     *clip
	opacity float64
	blend   string
	filters []css.Filter
	mask    bool
	back    bool // it changes what is behind it
	b       *layout.Box
	by      painter
	why     Reasons
	twice   bool // an opacity and a filter
}

// props is what holds a piece of what is painted.
type props struct {
	t *xform
	c *clip
	e *effect
}

// boxed are the props of a box: those it is painted with, and those of what is in it.
type boxed struct {
	self, in props
	own      bool // self isn't what it is in
	inner    bool // in isn't self
	scroll   *scroller
	base     *effect
	hides    bool // it isn't painted at all
}

// context is what a box finds itself in.
type context struct {
	flow, abs, fixed place3
	e                *effect
	deep             bool // of an element with preserve-3d
	port             *scroller
	leaf             bool
}
type place3 struct {
	t *xform
	c *clip
}

// Look is what Layers asks of a page.
type Look struct {
	W, H             float64 // of the window
	AllW, AllH       float64 // of what it scrolls
	ScrollX, ScrollY float64
	NoHand           bool // it isn't scrolled by hand
	// Moving are the animations of an element.
	Moving func(n *dom.Node) Reasons
	// Frame is the page that an <iframe> shows, with its root.
	Frame func(n *dom.Node) (root *layout.Box, in *Look, ok bool)
	// Doc is the document.
	Doc *dom.Node
}

// tree is a page, or one in it, whose props are made.
type tree struct {
	look   *Look
	of     map[*layout.Box]*boxed
	root   *layout.Box
	p      painter // for what it has
	outer  props   // around the window
	page   props   // what is in it
	win    *scroller
	extent zone // of what it scrolls
	deep   map[*layout.Box]bool
	// scrolled are the spaces of what the scrollers scroll.
	scrolled map[*scroller]*xform
}

func (t *xform) child(m css.Matrix4, at [2]float64) *xform {
	return &xform{up: t, m: m, at: at, deep: false, hidden: t.hidden}
}

// grow builds the trees of a page whose window is at in.
func grow(root *layout.Box, look *Look, in props) *tree {
	g := &tree{look: look, of: map[*layout.Box]*boxed{}, root: root, outer: in, deep: map[*layout.Box]bool{}, scrolled: map[*scroller]*xform{}}
	g.p = painter{s: 1, minX: everywhere.x0, minY: everywhere.y0, maxX: everywhere.x1, maxY: everywhere.y1, wide: look.W, opacity: 1, view: layout.View{Still: true, H: look.H}}
	g.p.backed = backed(root)
	g.findDeep(root)
	view := zone{0, 0, look.W, look.H}
	g.extent = view
	g.extent = zone{0, 0, max(look.W, math.Round(look.AllW)), max(look.H, math.Round(look.AllH))}
	c := &clip{up: in.c, t: in.t, r: view, view: true}
	g.win = &scroller{node: look.Doc, port: view, w: g.extent.w(), h: g.extent.h(), at: [2]float64{look.ScrollX, look.ScrollY}, window: true, prefers: in.t.up == nil}
	g.win.x, g.win.y = !look.NoHand && g.win.w > look.W, !look.NoHand && g.win.h > look.H
	still := place3{in.t, c}
	t := in.t
	if in.t.up == nil || g.win.w > look.W || g.win.h > look.H {
		t = in.t.child(css.Move4(-look.ScrollX, -look.ScrollY, 0), in.t.at)
		t.scroll = g.win
		if in.t.up == nil {
			t.why = WhyRootScroller
		}
	}
	g.page = props{t, c, in.e}
	flow := place3{t, c}
	g.walk(root, context{flow: flow, abs: flow, fixed: still, e: in.e})
	return g
}

// findDeep notes the boxes that have something in them which a transform moves in space.
func (g *tree) findDeep(b *layout.Box) (deep bool) {
	if b == nil {
		return false
	}
	eachIn(b, func(c *layout.Box) {
		if g.findDeep(c) {
			deep = true
		}
	})
	g.deep[b] = deep
	if b.Style != nil && !b.Anon {
		if m, ok := b.Style.Transform4(b.W, b.H); ok && !m.Flat() {
			return true
		}
		if s := b.Style.Space; s != nil && s.Eye > 0 {
			return false
		}
	}
	return deep
}

// eachIn calls f with the boxes right in b.
func eachIn(b *layout.Box, f func(*layout.Box)) {
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			if c := b.Lines[i].Runs[j].Box; c != nil {
				f(c)
			}
		}
	}
	for _, c := range b.Children {
		if c != nil {
			f(c)
		}
	}
}

var willChange = map[string]Reasons{
	"backdrop-filter": WhyWillChangeBackdropFilter, "clip-path": WhyWillChangeClipPath, "filter": WhyWillChangeFilter,
	"mask": WhyWillChangeMask, "mask-image": WhyWillChangeMask, "mix-blend-mode": WhyWillChangeMixBlendMode,
	"opacity": WhyWillChangeOpacity, "rotate": WhyWillChangeRotate, "scale": WhyWillChangeScale, "translate": WhyWillChangeTranslate,
	"transform": WhyWillChangeTransform, "perspective": WhyWillChangeTransform, "transform-style": WhyWillChangeTransform,
}

func whyWillChange(v string) (why Reasons) {
	if v == "" {
		return 0
	}
	other := false
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		why |= willChange[p]
		switch p {
		case "contents":
			return 0
		case "offset", "offset-path", "offset-position", "top", "left", "bottom", "right", "inset":
			other = true
		}
	}
	if why == 0 && other {
		why = WhyWillChangeOther
	}
	return why
}

// why are the reasons that b itself gives.
func (g *tree) why(b *layout.Box, cx *context) (why Reasons) {
	st := b.Style
	if st == nil || b.Anon || b.Node == nil {
		return 0
	}
	if cx.leaf && !(st.Space != nil && st.Space.Deep) {
		why |= WhyTransform3DSceneLeaf
	}
	switch b.Node.Tag {
	case "canvas":
		if b.Node.NS == "" && b.Image != nil {
			why |= WhyCanvas
		}
	case "video":
		if b.Image != nil {
			why |= WhyVideo
		}
	}
	layer := b.Layer || b.Node.Tag == "html" || b.Clips()
	if !layer && (st.Space == nil || !st.Space.BackHidden) {
		return why
	}
	if g.look.Moving != nil {
		why |= g.look.Moving(b.Node)
	}
	why |= whyWillChange(st.WillChange)
	if m, ok := st.Transform4(b.W, b.H); ok {
		if !m.Flat() {
			why |= Why3DTransform
		} else if strings.Contains(st.Transform, "3d(") || strings.Contains(st.Transform, "translatez") || strings.Contains(st.Transform, "translateZ") || strings.Contains(st.Transform, "scaleZ") || strings.Contains(st.Transform, "rotateX") || strings.Contains(st.Transform, "rotateY") {
			why |= WhyTrivial3DTransform
		}
	}
	if s := st.Space; s != nil && g.deep[b] {
		if s.Eye > 0 {
			why |= WhyPerspectiveWith3DDescendants
		}
		if s.Deep {
			why |= WhyPreserve3DWith3DDescendants
		}
	}
	if b.Pinned && (g.win.w > g.look.W || g.win.h > g.look.H) {
		why |= WhyFixedPosition
	}
	if b.Pinned && st.Bottom.Unit != css.UnitAuto && st.Top.Unit == css.UnitAuto && g.outer.t.up == nil {
		why |= WhyFixedPosition | WhyAffectedByOuterViewportBoundsDelta
	}
	if _, inBox, ok := b.Sticks(); ok {
		port := cx.port
		if !inBox || port == nil {
			port = g.win
		}
		if port.w > port.port.w() || port.h > port.port.h() {
			why |= WhyStickyPosition
		}
	}
	if st.Backdrop != nil {
		why |= WhyBackdropFilter
	}
	return why
}

const (
	whyMove = Why3DTransform | WhyTrivial3DTransform | WhyWillChangeTransform | WhyWillChangeOther | WhyPerspectiveWith3DDescendants | WhyPreserve3DWith3DDescendants | WhyActiveTransformAnimation |
		Why3DScale | Why3DRotate | Why3DTranslate | WhyWillChangeScale | WhyWillChangeRotate | WhyWillChangeTranslate | WhyActiveScaleAnimation | WhyActiveRotateAnimation | WhyActiveTranslateAnimation
	whyPlace  = WhyFixedPosition | WhyAffectedByOuterViewportBoundsDelta | WhyVideo | WhyCanvas | WhyIFrame
	whyEffect = WhyActiveOpacityAnimation | WhyWillChangeOpacity | WhyBackdropFilter | WhyWillChangeBackdropFilter | WhyWillChangeMixBlendMode | WhyActiveBackdropFilterAnimation | WhyTransform3DSceneLeaf | WhyActiveFilterAnimation | WhyWillChangeFilter
	whyMoves  = WhyActiveTransformAnimation | WhyActiveScaleAnimation | WhyActiveRotateAnimation | WhyActiveTranslateAnimation
)

func round(v float64) float64 { return math.Floor(v + 0.5) }

// walk makes the props of b and of all in it.
func (g *tree) walk(b *layout.Box, cx context) {
	at := cx.flow
	st := b.Style
	if st != nil && !b.Anon {
		switch st.Position {
		case "absolute":
			at = cx.abs
		case "fixed":
			at = cx.fixed
		}
	}
	bp := &boxed{self: props{at.t, at.c, cx.e}}
	g.of[b] = bp
	was := bp.self
	why := g.why(b, &cx)
	bp.base = cx.e
	deep := false // what is in it is in its space
	if st != nil && !b.Anon {
		dx, dy := b.Shove()
		m, turned := st.Transform4(b.W, b.H)
		back := st.Space != nil && st.Space.BackHidden
		_, inBox, sticky := b.Sticks()
		scrolls, byX, byY := b.Scrollable()
		if scrolls {
			x, y := b.ScrollRange()
			scrolls = byX && x > 0 || byY && y > 0 || b.Scrolled != [2]float64{}
		}
		if why != 0 || turned || back || sticky || scrolls || b.Contained() || b.Pinned {
			t := bp.self.t
			stuck := [2]float64{}
			if sticky {
				stuck, _, _ = b.Sticks()
			}
			x, y := round(b.X-dx-stuck[0]-t.at[0]), round(b.Y-dy-stuck[1]-t.at[1])
			n := t.child(css.Move4(x, y, 0), [2]float64{t.at[0] + x, t.at[1] + y})
			n.deep = cx.deep
			n.why = why & whyPlace
			if b.Pinned {
				n.fixed = g.win
			}
			t = n
			if sticky {
				by := stuck
				if !inBox {
					by[1] = b.Shift(0, layout.Endless, layout.View{Top: g.look.ScrollY, H: g.look.H})
				}
				s := t.child(css.Move4(by[0], by[1], 0), [2]float64{t.at[0] + stuck[0], t.at[1] + stuck[1]})
				s.deep = cx.deep
				s.why = why & WhyStickyPosition
				s.stick = g.stick(b, stuck, cx.port, inBox)
				t = s
			}
			if turned || back || why&whyMove != 0 {
				if !turned {
					m = css.Identity4
				}
				ox, oy := st.Origin(b.W, b.H)
				ox, oy = ox+b.X-dx-t.at[0], oy+b.Y-dy-t.at[1]
				s := t.child(css.Move4(ox, oy, 0).Mul(m).Mul(css.Move4(-ox, -oy, 0)), [2]float64{t.at[0] + dx, t.at[1] + dy})
				s.deep, s.hidden = cx.deep, back || t.hidden && !turned
				s.why = why & whyMove
				s.moving = why&whyMoves != 0
				t = s
			}
			bp.self.t = t
		}
		// What blends.
		over := why&whyEffect != 0 || g.blends(b)
		if st.Opacity < 1 || st.Blend != "" || st.Filters != nil || st.Masked() || over {
			e := &effect{up: bp.self.e, t: bp.self.t, out: bp.self.c, opacity: 1, blend: st.Blend, filters: st.Filters, mask: st.Masked(), back: st.Backdrop != nil, b: b, by: g.p}
			if st.Opacity < 1 {
				e.opacity = max(0, st.Opacity)
			}
			e.why = why & (whyEffect | Why3DTransform | WhyTrivial3DTransform | WhyWillChangeTransform)
			bp.self.e = e
			bp.hides = e.opacity == 0 && why&(WhyActiveOpacityAnimation|WhyWillChangeOpacity) == 0
		}
		if st.Clip != nil {
			x0, y0, x1, y1, radii, points := st.Clip.Within(b.W, b.H, st.FontSize)
			for i, q := range points {
				if i == 0 {
					x0, y0, x1, y1 = q[0], q[1], q[0], q[1]
				}
				x0, y0, x1, y1 = min(x0, q[0]), min(y0, q[1]), max(x1, q[0]), max(y1, q[1])
			}
			if st.Clip.Path+st.Clip.Ref != "" {
				x0, y0, x1, y1 = 0, 0, b.W, b.H
			}
			r := zone{b.X + x0, b.Y + y0, b.X + x1, b.Y + y1}.move(-bp.self.t.at[0], -bp.self.t.at[1])
			bp.self.c = &clip{up: bp.self.c, t: bp.self.t, r: r, rad: skia.Radii{R: radii}, of: b, by: g.p, points: points}
			for i := range points {
				points[i] = [2]float64{points[i][0] + r.x0 - x0, points[i][1] + r.y0 - y0}
			}
		}
		bp.own = bp.self != was
		bp.in = bp.self
		deep = st.Space != nil && st.Space.Deep
		if b.Clips() && (b.Node == nil || b.Node.Tag != "input") || cutsText(b) { // what an input shows is in a box that cuts it off
			t := bp.self.t
			line := b.BorderW
			r := zone{round(b.X + line[3]), round(b.Y + line[0]), round(b.X + b.W - line[1]), round(b.Y + b.H - line[2])}.move(-t.at[0], -t.at[1])
			rad := boxRadius(b)
			if ownField(b) {
				rad = skia.Radii{}
			}
			if rad.Max() > 0 {
				rad = rad.Inner(line)
			}
			if layout.IsMenu(b.Node) {
				r.x0, r.x1 = r.x0+4, r.x1-16
			}
			if up := bp.in.c; scrolls || up == nil || up.rad != rad || around(t.upTo(joint(t, up.t)), r) != around(up.t.upTo(joint(t, up.t)), up.r) {
				bp.in.c = &clip{up: bp.in.c, t: t, r: r, rad: rad}
			}
			if scrolls {
				w, h := b.ScrollExtent()
				_, x, y := b.Scrollable()
				rx, ry := b.ScrollRange()
				s := &scroller{node: b.Node, port: r, w: math.Round(w), h: math.Round(h), x: x && rx > 0, y: y && ry > 0, at: b.Scrolled, prefers: why != 0 || back}
				bp.scroll, bp.in.c.scroll = s, s
				n := t.child(css.Move4(-b.Scrolled[0], -b.Scrolled[1], 0), [2]float64{t.at[0] - b.Scrolled[0], t.at[1] - b.Scrolled[1]})
				n.scroll, g.scrolled[s] = s, n
				bp.in.t = n
				cx.port = s
				s.addBars()
			}
		}
		if s := st.Space; s != nil && s.Eye > 0 {
			t := bp.in.t
			x, y := s.EyeOver(b.W, b.H)
			x, y = x+b.X-t.at[0], y+b.Y-t.at[1]
			n := t.child(css.Move4(x, y, 0).Mul(css.Perspective4(s.Eye)).Mul(css.Move4(-x, -y, 0)), t.at)
			n.deep = deep
			bp.in.t = n
			deep = true
		}
	} else {
		bp.in = bp.self
		deep = cx.deep && b.Anon
	}
	bp.inner = bp.in != bp.self
	next := context{flow: place3{bp.in.t, bp.in.c}, abs: cx.abs, fixed: cx.fixed, e: bp.in.e, deep: deep, port: cx.port}
	next.leaf = cx.leaf && b.Anon || st != nil && !b.Anon && st.Space != nil && st.Space.Deep
	if b.HoldsAbsolute() {
		next.abs = next.flow
	}
	if b.HoldsFixed() {
		next.fixed = next.flow
	}
	eachIn(b, func(c *layout.Box) { g.walk(c, next) })
}

// blends reports whether something in b blends with what is in it before: b is painted
// apart for that.
func (g *tree) blends(b *layout.Box) bool {
	if !b.Layer && b != g.root {
		return false
	}
	for i := range b.Layers {
		if s := b.Layers[i].Box.Style; s != nil && s.Blend != "" {
			return true
		}
	}
	return false
}

// stick is what b, which is stuck away from its place, goes by.
func (g *tree) stick(b *layout.Box, stuck [2]float64, port *scroller, inBox bool) *Sticky {
	in := g.root
	for q := range g.of {
		eachIn(q, func(c *layout.Box) {
			if c == b {
				in = q
			}
		})
	}
	st := b.Style
	ox, oy := 0.0, 0.0
	if inBox && port != nil {
		if at := g.scrolled[port]; at != nil {
			ox, oy = at.at[0]+port.port.x0, at.at[1]+port.port.y0
		}
	}
	s := &Sticky{}
	if st.Left.Unit != css.UnitAuto || st.Right.Unit != css.UnitAuto {
		s.Box[0], s.Box[2] = b.X-stuck[0]-ox, b.W
		x0, x1 := in.X+in.BorderW[3]+in.Pad[3]+b.Margin[3], in.X+in.W-in.BorderW[1]-in.Pad[1]-b.Margin[1]
		s.Holder[0], s.Holder[2] = x0-ox, x1-x0
	}
	if st.Top.Unit != css.UnitAuto || st.Bottom.Unit != css.UnitAuto {
		s.Box[1], s.Box[3] = b.Y-stuck[1]-oy, b.H
		y0, y1 := in.Y+in.BorderW[0]+in.Pad[0]+b.Margin[0], in.Y+in.H-in.BorderW[2]-in.Pad[2]-b.Margin[2]
		s.Holder[1], s.Holder[3] = y0-oy, y1-y0
	}
	return s
}

// cutsText reports whether b is a drop-down, which cuts off its text itself. That of the
// other fields is in a box that does.
func cutsText(b *layout.Box) bool {
	return b.Node != nil && !b.Anon && layout.IsMenu(b.Node)
}

const barThick = 15 // of a scroll bar

// addBars are the bars of a scroller, the level one first.
func (s *scroller) addBars() {
	r := s.port
	if s.x {
		long := r.x1
		if s.y {
			long -= barThick
		}
		s.bars = append(s.bars, zone{r.x0, r.y1 - barThick, long, r.y1})
	}
	if s.y {
		long := r.y1
		if s.x {
			long -= barThick
		}
		s.bars = append(s.bars, zone{r.x1 - barThick, r.y0, r.x1, long})
	}
}

// onScreen is what t and all it is in do to its space.
func (t *xform) onScreen() css.Matrix4 {
	if t == nil {
		return css.Identity4
	}
	if t.screen == nil {
		up := t.up.onScreen()
		if !t.deep {
			up = pressed(up)
		}
		m := up.Mul(t.m)
		t.screen = &m
	}
	return *t.screen
}

// pressed is m with what it makes put on the page.
func pressed(m css.Matrix4) css.Matrix4 {
	for _, i := range [7]int{2, 6, 8, 9, 11, 14, 10} {
		m[i] = 0
	}
	m[10] = 1
	return m
}

// moves reports whether m only moves, and how far.
func moves(m css.Matrix4) (x, y float64, ok bool) {
	x, y = m[3], m[7]
	m[3], m[7] = 0, 0
	return x, y, m == css.Identity4
}

// around is what holds a after m.
func around(m css.Matrix4, a zone) zone {
	if a.empty() {
		return zone{}
	}
	if x, y, ok := moves(m); ok {
		return a.move(x, y)
	}
	r := zone{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range [4][2]float64{{a.x0, a.y0}, {a.x1, a.y0}, {a.x0, a.y1}, {a.x1, a.y1}} {
		k := m[12]*p[0] + m[13]*p[1] + m[15]
		if k <= 1e-6 {
			return everywhere
		}
		x, y := (m[0]*p[0]+m[1]*p[1]+m[3])/k, (m[4]*p[0]+m[5]*p[1]+m[7])/k
		r = zone{min(r.x0, x), min(r.y0, y), max(r.x1, x), max(r.y1, y)}
	}
	return r
}

func (t *xform) depth() (n int) {
	for ; t != nil; t = t.up {
		n++
	}
	return n
}

// joint is the nearest that both a and b are in.
func joint(a, b *xform) *xform {
	i, j := a.depth(), b.depth()
	for a != b {
		if i >= j {
			a, i = a.up, i-1
		} else {
			b, j = b.up, j-1
		}
	}
	return a
}

func jointClip(a, b *clip) *clip {
	in := map[*clip]bool{nil: true}
	for c := a; c != nil; c = c.up {
		in[c] = true
	}
	for !in[b] {
		b = b.up
	}
	return b
}

// upTo is what goes from the space of t to that of its ancestor to.
func (t *xform) upTo(to *xform) css.Matrix4 {
	m := css.Identity4
	for n := t; n != to && n != nil; n = n.up {
		m = n.m.Mul(m)
		if !n.deep {
			// What it is in puts it on the page.
			continue
		}
	}
	return m
}
