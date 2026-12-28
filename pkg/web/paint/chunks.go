package paint

import (
	"image"
	"image/color"
	"math"
	"slices"
	"unicode"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// What a page paints, in the order in which Blink does (paint_layer_painter.cc and
// box_fragment_painter.cc), in pieces that have the same props (paint_chunker.cc).

// item is something painted, in the space of the props of its chunk.
type item struct {
	r      zone
	ops    []op
	p      painter // for its ops
	solid  bool    // it is a rectangle of the color, and nothing else
	color  color.NRGBA
	opaque zone // what it hides
	text   bool
}

type kind uint8

const (
	plainChunk kind = iota
	scrollHit       // where a wheel scrolls something
	barChunk
	foreign // a picture that the page doesn't draw: a canvas or a video
)

type chunk struct {
	props
	kind       kind
	node       *dom.Node // the one it belongs to, if any
	key        string    // which of that it is
	items      []item
	r          zone
	ink        zone // of the items
	opaque     zone
	text       bool
	onOpaque   bool // all of the text
	scroll     *scroller
	why        Reasons // of foreign
	corners    []zone  // by which boxes are resized
	background bool    // it begins with what a scroller has behind its contents
}

func (c *chunk) drawn() bool { return len(c.items) > 0 }

// chunker cuts what is painted into chunks.
type chunker struct {
	chunks  []*chunk
	at      props
	pending *owner
	force   bool
	texts   map[*dom.Node][]int // where the text nodes of an element end, in letters
	said    map[*dom.Node]int   // and how many were painted
}

type owner struct {
	node *dom.Node
	key  string
}

// within runs f with what it paints in the props of in, for a part of n.
func (w *chunker) within(in props, n *dom.Node, key string, f func()) {
	was := w.at
	if w.pending == nil || in != was {
		w.pending = &owner{n, key}
	}
	w.at = in
	f()
	w.at, w.pending = was, nil
}

// chunk is the one that goes on, or a new one.
func (w *chunker) chunk(n *dom.Node, key string) *chunk {
	if k := len(w.chunks); k > 0 && !w.force && w.chunks[k-1].props == w.at {
		w.pending = nil
		return w.chunks[k-1]
	}
	c := &chunk{props: w.at, node: n, key: key, onOpaque: true}
	if w.pending != nil {
		c.node, c.key = w.pending.node, w.pending.key
	}
	w.pending, w.force = nil, false
	w.chunks = append(w.chunks, c)
	return c
}

// alone is a chunk for one thing.
func (w *chunker) alone(k kind, n *dom.Node, key string, r zone) *chunk {
	c := &chunk{props: w.at, kind: k, node: n, key: key, r: r, onOpaque: true}
	w.chunks = append(w.chunks, c)
	w.pending, w.force = nil, true
	return c
}

func (w *chunker) add(n *dom.Node, key string, i item) {
	if !w.near(i.r) {
		return
	}
	c := w.chunk(n, key)
	if i.text {
		c.text = true
		c.onOpaque = c.onOpaque && c.opaque.has(i.r)
	}
	c.r, c.ink = c.r.with(i.r), c.ink.with(i.r)
	if i.opaque.w()*i.opaque.h() > c.opaque.w()*c.opaque.h() {
		c.opaque = i.opaque
	}
	c.items = append(c.items, i)
}

// near reports whether what is at r is painted at all: what a box cuts off isn't, unless
// scrolling or an animation may show it (cull_rect.cc).
func (w *chunker) near(r zone) bool {
	t := w.at.t
	for c := w.at.c; c != nil && c.scroll == nil && !c.view; c = c.up {
		for ; t != c.t; t = t.up {
			if t == nil || t.why&whyMove != 0 {
				return true
			}
			r = around(t.m, r)
		}
		if r = r.cut(c.r); r.empty() {
			return false
		}
	}
	return true
}

// touch notes where a box is for the mouse, painted or not.
func (w *chunker) touch(n *dom.Node, key string, r zone) {
	if !r.empty() {
		c := w.chunk(n, key)
		c.r = c.r.with(r)
	}
}

// loc is z, a place in the layout, in the space of what is painted now.
func (w *chunker) loc(z zone) zone { return z.move(-w.at.t.at[0], -w.at.t.at[1]) }

// page paints a page: what it has behind, and all that is in it.
func (g *tree) paint(w *chunker) {
	win, doc := g.win, g.look.Doc
	scrolls := g.page.t.scroll != nil
	still := g.page
	still.t = g.outer.t
	still.c = g.outer.c
	if scrolls {
		w.within(still, doc, "scroll", func() { w.alone(scrollHit, doc, "scroll", win.port).scroll = win })
		w.chunks[len(w.chunks)-1].props = still
	}
	w.within(g.page, doc, "page", func() {
		w.force = true
		base := pageBackground(g.root)
		i := item{r: g.extent, p: g.p, color: base, solid: true, opaque: g.extent}
		if g.outer.t.up != nil && !pageBacked(g.root) { // a frame shows what is behind it
			i = item{r: g.extent, p: g.p}
		} else {
			paint := inkSay(base)
			if base.A == 255 && g.outer.t.up == nil {
				paint["blendMode"] = "Src"
			}
			z := g.extent
			i.ops = []op{{[]Step{{"drawRect", dict{"paint": paint, "rect": z.say()}}}, func(p painter) { p.rect(z.x0, z.y0, z.w(), z.h(), base) }}}
			win.backside = z
		}
		if g.p.backed != nil && g.p.backed.Style.Pictured() {
			i.solid = false
			all := *g.root
			all.Style = g.p.backed.Style
			i.ops = append(i.ops, w.pictures(&all, g.extent, func(p painter) { p.behindPage(g.root) })...)
		}
		if i.ops != nil {
			w.add(doc, "page", i)
			w.chunks[len(w.chunks)-1].background = true
		} else {
			w.touch(doc, "page", i.r)
		}
		g.layer(w, g.root)
	})
	if win.x || win.y {
		win.addBars()
		w.within(still, nil, "", func() {
			for k, r := range win.bars {
				w.bar(win, k, r)
			}
		})
	}
}

func (w *chunker) bar(s *scroller, k int, r zone) {
	key := "bar down"
	if s.x && k == 0 {
		key = "bar along"
	}
	c := w.alone(barChunk, nil, key, r)
	c.scroll = s
}

// layer paints a box that is painted by itself, with all that is in it.
func (g *tree) layer(w *chunker, b *layout.Box) {
	bp := g.of[b]
	if bp == nil || bp.hides {
		return
	}
	n := b.Node
	if b == g.root {
		n = g.look.Doc
	}
	w.within(bp.self, n, "layer", func() {
		g.whole(w, b, true)
		if bp.self.e != bp.base && bp.self.e.mask {
			g.mask(w, b, bp)
		}
	})
}

// whole paints b in all its phases; layers says that the layers in it are its own.
func (g *tree) whole(w *chunker, b *layout.Box, layers bool) {
	bp := g.of[b]
	g.behind(w, b)
	n := 0
	in := func(key string, f func()) {
		if bp.inner {
			w.within(bp.in, b.Node, key, f)
		} else {
			f()
		}
	}
	if layers {
		for ; n < len(b.Layers) && b.Layers[n].Z < 0; n++ {
			g.layer(w, b.Layers[n].Box)
		}
	}
	in("contents", func() {
		g.backgrounds(w, b)
		g.floats(w, b)
		g.front(w, b)
		g.outlines(w, b)
	})
	g.outline(w, b)
	if layers {
		g.asides(w, b)
		for ; n < len(b.Layers); n++ {
			g.layer(w, b.Layers[n].Box)
		}
	}
	g.bars(w, b)
}

// aside reports whether b is painted by itself after what is around it, though it isn't in
// the order of z-index: a layer in the normal flow.
func aside(b *layout.Box) bool {
	return !b.Layer && !b.Anon && b.Style != nil && b.Style.Space != nil && b.Style.Space.BackHidden
}

func (g *tree) asides(w *chunker, b *layout.Box) {
	eachIn(b, func(c *layout.Box) {
		switch {
		case aside(c):
			g.layer(w, c)
		case !c.Layer:
			g.asides(w, c)
		}
	})
}

func (g *tree) bars(w *chunker, b *layout.Box) {
	if b.Style != nil && !b.Anon && b.Node != nil && layout.Resizable(b.Style) && visible(b) {
		x, y := round(b.X+b.W-b.BorderW[1]), round(b.Y+b.H-b.BorderW[2])
		at := w.loc(zone{x - 15, y - 15, x, y})
		x1, y1 := at.x1, at.y1
		pen := func(c color.NRGBA, far float64) Step {
			ink := penSay(c, 1)
			ink["flags"] = "none"
			path := pathSay([][2]float64{{x1 - 2, y1 - far}, {x1 - far, y1 - 2}, {x1 - 2, y1 - far + 4}, {x1 - far + 4, y1 - 2}}, false)
			path["pathPoints"].([]any)[2].(dict)["verb"] = "Move"
			return Step{"drawPath", dict{"paint": ink, "path": path}}
		}
		w.add(b.Node, "corner", item{r: at, p: g.p, ops: []op{{[]Step{pen(color.NRGBA{A: 0x99}, 9)}, func(p painter) { p.grip(b) }}, {steps: []Step{pen(color.NRGBA{255, 255, 255, 0x99}, 8)}}}})
		c := w.chunk(b.Node, "corner")
		c.corners = append(c.corners, zone{x1 - 30, y1 - 30, x1, y1})
	}
	if bp := g.of[b]; bp != nil && bp.scroll != nil {
		for k, r := range bp.scroll.bars {
			w.bar(bp.scroll, k, r)
		}
	}
}

// apart reports whether b, which is right in up, is painted in all its phases at once.
func apartIn(up, b *layout.Box) bool {
	if up.Style == nil || up.Anon {
		return false
	}
	switch up.Style.Display {
	case "flex", "inline-flex", "grid", "inline-grid":
		return true
	}
	return b.Style != nil && !b.Anon && b.Style.Float != "" && b.Style.Float != "none" || bulleted(b)
}

// bulleted reports whether b is the marker beside a list item, which goes before its text.
func bulleted(b *layout.Box) bool { return b.Node != nil && b.Node.Tag == "::marker" }

func floating(b *layout.Box) bool {
	return b.Style != nil && !b.Anon && (b.Style.Float == "left" || b.Style.Float == "right") && !bulleted(b)
}

// flow calls f with the boxes in the flow of b that are painted with it, phase by phase.
func (g *tree) flow(w *chunker, b *layout.Box, f func(c *layout.Box)) {
	for _, c := range b.Children {
		if c != nil && !c.Layer && !apartIn(b, c) && !aside(c) {
			bp := g.of[c]
			if bp == nil || bp.hides {
				continue
			}
			if bp.own {
				w.within(bp.self, c.Node, "box", func() { f(c) })
			} else {
				f(c)
			}
		}
	}
}

func (g *tree) inside(w *chunker, b *layout.Box, key string, f func()) {
	if bp := g.of[b]; bp.inner {
		w.within(bp.in, b.Node, key, f)
	} else {
		f()
	}
}

func (g *tree) backgrounds(w *chunker, b *layout.Box) {
	g.flow(w, b, func(c *layout.Box) {
		g.behind(w, c)
		g.inside(w, c, "backgrounds", func() { g.backgrounds(w, c) })
	})
	if len(b.Rules) > 0 && visible(b) {
		z := zone{b.X, b.Y, b.X + b.W, b.Y + b.H}
		var steps []Step
		for _, r := range b.Rules {
			at := zone{r.X, r.Y, r.X + r.W, r.Y + max(r.H, r.Thick)}
			if r.Down {
				at = zone{r.X, r.Y, r.X + max(r.W, r.Thick), r.Y + r.H}
			}
			steps = append(steps, fillStep(w.loc(at), r.Color))
		}
		w.add(b.Node, "rules", item{r: w.loc(z), p: g.p, ops: []op{{steps, func(p painter) {
			for _, r := range b.Rules {
				p.rule(b, r)
			}
		}}}})
	}
}

func (g *tree) floats(w *chunker, b *layout.Box) {
	for _, c := range b.Children {
		if c != nil && !c.Layer && floating(c) {
			g.atom(w, c)
		}
	}
	g.flow(w, b, func(c *layout.Box) { g.inside(w, c, "floats", func() { g.floats(w, c) }) })
}

// atom paints a box in the flow in all its phases.
func (g *tree) atom(w *chunker, c *layout.Box) {
	bp := g.of[c]
	if bp == nil || bp.hides || aside(c) {
		return
	}
	if bp.own {
		w.within(bp.self, c.Node, "box", func() { g.whole(w, c, false) })
	} else {
		g.whole(w, c, false)
	}
}

func (g *tree) outlines(w *chunker, b *layout.Box) {
	g.flow(w, b, func(c *layout.Box) {
		g.inside(w, c, "outlines", func() { g.outlines(w, c) })
		g.outline(w, c)
	})
}

func (g *tree) outline(w *chunker, b *layout.Box) {
	if b.Style == nil || b.Anon || !visible(b) {
		return
	}
	o, ok := b.Style.Outlined()
	if !ok {
		return
	}
	d := o.Offset + o.Width
	z := zone{round(b.X - d), round(b.Y - d), round(b.X + b.W + d), round(b.Y + b.H + d)}
	rad := boxRadius(b).Grow(d)
	var steps []Step
	if o.Style == "auto" {
		z = z.grow(1)
		steps = []Step{shapeStep(w.loc(z.grow(-1)), skia.Round(4), penSay(gray(255, 255), 2)), shapeStep(w.loc(z.grow(-2)), skia.Round(3), penSay(o.Color, 2))}
	} else {
		style := css.LineSolid
		for s := css.LineSolid; s <= css.LineOutset; s++ {
			if s.String() == o.Style {
				style = s
			}
		}
		steps = borderSteps(w.loc(z), [4]float64{o.Width, o.Width, o.Width, o.Width}, [4]color.NRGBA{o.Color, o.Color, o.Color, o.Color}, [4]css.LineStyle{style, style, style, style}, rad)
	}
	w.add(b.Node, "outline", item{r: w.loc(z), p: g.p, ops: []op{{steps, func(p painter) { p.outline(b, boxRadius(b)) }}}})
}

func visible(b *layout.Box) bool {
	return !b.Bare && (b.Style == nil || b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse")
}

// behind paints the decorations of b itself, and where it scrolls.
func (g *tree) behind(w *chunker, b *layout.Box) {
	bp := g.of[b]
	if b.Anon && visible(b) {
		w.touch(nil, "box", w.loc(boxZone(b)))
	}
	if b.Style == nil || b.Anon || b.Node == nil || !visible(b) {
		return
	}
	if b == g.root && b.Node.Tag == "html" || b.W < 0 || b.H < 0 {
		w.touch(b.Node, "box", w.loc(boxZone(b)))
		return
	}
	z := boxZone(b)
	s := bp.scroll
	inside := s != nil && (s.x || s.y) && b != g.p.backed && inContents(b.Style)
	i := g.decorations(w, b, z, inside)
	if len(i.ops) > 0 {
		w.add(b.Node, "box", i)
	}
	w.touch(b.Node, "box", w.loc(z))
	if s == nil || !s.x && !s.y {
		return
	}
	w.alone(scrollHit, b.Node, "scroll", s.port).scroll = s
	w.within(bp.in, b.Node, "scrolled", func() {
		w.force = true
		full := zone{0, 0, s.w, s.h}.move(s.port.x0, s.port.y0) // in the space of its contents
		if inside && b.Style.HasBG && b.Style.Background.A > 0 {
			c := b.Style.Background
			i := item{r: full, p: g.p, color: c, solid: true, ops: []op{{[]Step{fillStep(full, c)}, func(p painter) {
				at := full.move(bp.in.t.at[0], bp.in.t.at[1])
				p.rect(at.x0, at.y0, at.w(), at.h(), c)
			}}}}
			if c.A == 255 {
				i.opaque, s.backside = full, full
			}
			w.add(b.Node, "scrolled", i)
			w.chunks[len(w.chunks)-1].background = true
		}
		w.touch(b.Node, "scrolled", full)
	})
}

// inContents reports whether what is behind a box that scrolls can go with its contents.
func inContents(st *css.Style) bool {
	for _, s := range st.BoxShadows {
		if s.Inset {
			return false
		}
	}
	return !st.Pictured() && (st.Frame == nil || !st.Frame.Of[0].Shows())
}

// boxZone is where b is, on whole pixels.
func boxZone(b *layout.Box) zone {
	return zone{round(b.X), round(b.Y), round(b.X + b.W), round(b.Y + b.H)}
}

// decorations are the shadows, the background and the border of b. scrolled says that the
// background is painted with its contents.
func (g *tree) decorations(w *chunker, b *layout.Box, z zone, scrolled bool) (i item) {
	st := b.Style
	z.y0 += b.Caption[0]
	z.y1 -= b.Caption[1]
	if ownField(b) || b.Node.Tag == "input" && st.Appearance != "none" && !st.Restyled {
		return g.field(w, b, z)
	}
	i = item{r: w.loc(z), p: g.p}
	at := w.loc(z)
	rad := boxRadius(b)
	flat := *b // without what is in it
	flat.Lines, flat.Children, flat.Layers, flat.Turn, flat.Rules, flat.Caption = nil, nil, nil, nil, nil, [2]float64{}
	flat.Y, flat.H = b.Y+b.Caption[0], b.H-b.Caption[0]-b.Caption[1]
	c := &flat
	shadow := func(sh css.BoxShadow) func(p painter) {
		return func(p painter) {
			x0, y0 := math.Round(c.X*p.s), math.Round(c.Y*p.s)
			w0, h0 := math.Round((c.X+c.W)*p.s)-x0, math.Round((c.Y+c.H)*p.s)-y0
			under := !sh.Inset && st.HasBG && st.Background.A == 255 && p.opacity == 1
			skia.FillBoxShadow(p.dst, x0, y0, w0, h0, rad.Scale(p.s), sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), sh.Inset, under)
		}
	}
	{
		for k := len(st.BoxShadows) - 1; k >= 0; k-- {
			sh := st.BoxShadows[k]
			if sh.Inset || sh.Color.A == 0 {
				continue
			}
			hole, o := at, at.grow(sh.Spread)
			if st.HasBG && st.Background.A == 255 {
				hole = hole.grow(-1)
			}
			soft := rad.Max() > 0
			steps := []Step{saveStep, clipStep(hole, rad, soft, true)}
			ink := sh.Color
			if sh.Blur > 0 { // the color is in the blur
				ink = color.NRGBA{A: 255}
				steps = append(steps, saveStep, moveStep(sh.OffsetX, sh.OffsetY), shapeStep(o, rad.Grow(sh.Spread), inkSay(ink)), restoreStep)
			} else {
				steps = append(steps, shapeStep(o.move(sh.OffsetX, sh.OffsetY), rad.Grow(sh.Spread), inkSay(ink)))
			}
			i.ops = append(i.ops, op{append(steps, restoreStep), shadow(sh)})
			i.r = i.r.with(o.move(sh.OffsetX, sh.OffsetY).grow(2 * sh.Blur).out())
		}
	}
	line := b.Line()
	bg := false
	if b != g.p.backed && !(scrolled && opaqueLines(b)) && !g.obscured(b) {
		if st.HasBG && st.Background.A > 0 && !b.Bare {
			edge := edges(b, st.ColorClip())
			in := zone{at.x0 + edge[3], at.y0 + edge[0], at.x1 - edge[1], at.y1 - edge[2]}
			bg = true
			only := *st
			only.BG = nil
			fill := shapeStep(in, rad.Inner(edge), inkSay(st.Background))
			if bulleted(b) && rad.Max() > 0 {
				fill = Step{"drawOval", dict{"oval": in.say(), "paint": inkSay(st.Background)}}
			}
			i.ops = append(i.ops, op{[]Step{fill}, func(p painter) {
				q := *c
				q.Style = &only
				p.background(&q, rad)
			}})
			if st.Background.A == 255 && rad.Max() == 0 && st.ColorClip() != "text" {
				i.opaque, i.color = in, st.Background
				i.solid = in == at
			} else if rad.Max() == 0 && in == at {
				i.solid, i.color = true, st.Background
			}
		}
		if st.Pictured() {
			only := *st
			only.HasBG = false
			i.ops = append(i.ops, w.pictures(b, at, func(p painter) {
				q := *c
				q.Style = &only
				p.background(&q, rad)
			})...)
		}
	}
	for k := len(st.BoxShadows) - 1; k >= 0; k-- {
		sh := st.BoxShadows[k]
		if !sh.Inset || sh.Color.A == 0 {
			continue
		}
		in := zone{at.x0 + line[3], at.y0 + line[0], at.x1 - line[1], at.y1 - line[2]}
		r := rad.Inner(line)
		hole := in.grow(-sh.Spread).move(sh.OffsetX, sh.OffsetY)
		far := sh.Blur + max(0, sh.Spread)
		out := in.with(in.move(sh.OffsetX, sh.OffsetY)).grow(far)
		steps := []Step{saveStep, clipStep(in, r, r.Max() > 0, false), {"drawDRRect", dict{"outer": roundSay(out, skia.Radii{}), "inner": roundSay(hole, r.Grow(-sh.Spread)), "paint": inkSay(sh.Color)}}, restoreStep}
		i.ops = append(i.ops, op{steps, shadow(sh)})
	}
	if !b.Merged && len(b.Rules) == 0 && hasBorder(b) {
		if f := st.Frame; f != nil && f.Of[0].Shows() {
			i.ops = append(i.ops, op{[]Step{{"drawImageRect", dict{"dst": at.say(), "paint": inkSay(color.NRGBA{A: 255})}}}, func(p painter) { p.border(c, rad) }})
		} else if steps := borderSteps(at, line, st.BorderColors, st.BorderStyles, rad); steps != nil {
			i.ops = append(i.ops, op{steps, func(p painter) { p.withLegend(c, func(b *layout.Box) { p.border(b, rad) }) }})
			i.solid = false
		}
	}
	i.solid = i.solid && bg && len(i.ops) == 1
	return i
}

// obscured reports whether what is in b hides its background, which isn't painted then
// (LayoutBox::ComputeBackgroundIsKnownToBeObscured).
func (g *tree) obscured(b *layout.Box) bool {
	st := b.Style
	if bp := g.of[b]; bp == nil || bp.scroll != nil || len(st.BoxShadows) > 0 || !(st.HasBG && st.Background.A > 0 || st.Pictured()) {
		return false
	}
	line := b.Line()
	if b.Clips() {
		for i, w := range line {
			if w > 0 && (st.BorderColors[i].A < 255 || st.BorderStyles[i] != css.LineSolid) {
				return false
			}
		}
	}
	z := zone{b.X, b.Y, b.X + b.W, b.Y + b.H}
	if !st.Pictured() {
		edge := edges(b, st.ColorClip())
		z = zone{z.x0 + edge[3], z.y0 + edge[0], z.x1 - edge[1], z.y1 - edge[2]}
	}
	return hidden(b, z, 4)
}

// hidden reports whether a box in b is known to cover z.
func hidden(b *layout.Box, z zone, deep int) bool {
	if deep == 0 {
		return false
	}
	for _, c := range b.Children {
		if c == nil || c.Style == nil || c.Layer || aside(c) || c.Clips() || !visible(c) || !c.Anon && c.Style.Position != "" && c.Style.Position != "static" || c.W <= 0 || c.H <= 0 {
			continue
		}
		at := zone{c.X, c.Y, c.X + c.W, c.Y + c.H}
		if z.x0 < at.x0 || z.y0 < at.y0 {
			return false
		}
		if !at.has(z) {
			continue
		}
		if st := c.Style; !c.Anon && st.HasBG && st.Background.A == 255 && boxRadius(c).Max() == 0 && st.Blend == "" && st.Appearance != "auto" {
			edge := edges(c, st.ColorClip())
			if (zone{at.x0 + edge[3], at.y0 + edge[0], at.x1 - edge[1], at.y1 - edge[2]}).has(z) {
				return true
			}
		}
		if hidden(c, z, deep-1) {
			return true
		}
	}
	return false
}

func opaqueLines(b *layout.Box) bool {
	for i, w := range b.Line() {
		if w > 0 && b.Style.Background.A == 255 {
			return b.Style.ColorClip() == "padding-box" || b.Style.BorderColors[i].A == 255 && b.Style.BorderStyles[i] == css.LineSolid
		}
	}
	return true
}

// pictures are the ops of the pictures behind b, all painted at once.
func (w *chunker) pictures(b *layout.Box, at zone, draw func(p painter)) []op {
	var steps []Step
	for k := len(b.Style.BG) - 1; k >= 0; k-- {
		l := &b.Style.BG[k]
		if !l.Shows() {
			continue
		}
		edge := edges(b, l.Clip)
		in := zone{at.x0 + edge[3], at.y0 + edge[0], at.x1 - edge[1], at.y1 - edge[2]}
		paint := inkSay(color.NRGBA{A: 255})
		if l.Grad != nil {
			paint["flags"], paint["shader"] = "AntiAlias|Dither", dict{}
			steps = append(steps, Step{"drawRect", dict{"paint": paint, "rect": in.say()}})
			continue
		}
		if size := l.Img.Bounds().Size(); !(l.OnceX && l.Once) && (float64(size.X) < in.w() || float64(size.Y) < in.h()) {
			paint["shader"] = dict{}
			steps = append(steps, Step{"drawRect", dict{"paint": paint, "rect": in.say()}})
			continue
		}
		steps = append(steps, imageStep(l.Img, in, paint))
	}
	if steps == nil {
		return nil
	}
	return []op{{steps, draw}}
}

func imageStep(img image.Image, to zone, paint dict) Step {
	size := image.Point{}
	opaque := false
	if img != nil {
		size = img.Bounds().Size()
		if o, ok := img.(interface{ Opaque() bool }); ok {
			opaque = o.Opaque()
		}
	}
	return Step{"drawImageRect", dict{
		"dst": to.say(), "src": zone{0, 0, float64(size.X), float64(size.Y)}.say(), "paint": paint,
		"image":    dict{"width": size.X, "height": size.Y, "opaque": opaque, "uniqueID": 0},
		"sampling": dict{"filter": "kLinear", "mipmap": "kLinear"},
	}}
}

// field is a form field that the browser draws itself.
func (g *tree) field(w *chunker, b *layout.Box, z zone) (i item) {
	at := w.loc(z)
	i = item{r: at, p: g.p}
	n := b
	if ownField(b) {
		n = nativeField(b)
	}
	c := *b
	c.Lines, c.Children, c.Layers, c.Turn, c.Rules, c.Focused = nil, nil, nil, nil, nil, false
	st := *b.Style
	st.Outline, st.Clip, st.Filters, st.Backdrop, st.Opacity, st.Blend = css.Outline{}, nil, nil, nil, 1, ""
	c.Style = &st
	draw := func(p painter) { p.straight(&c) }
	steps := []Step{saveStep, clipStep(at, skia.Radii{}, false, false)}
	in := at.grow(-0.5)
	flags := "none"
	if isButton(b) {
		flags = "AntiAlias"
	}
	face, edge := inkSay(n.Style.Background), penSay(n.Style.BorderColors[0], 1)
	face["flags"], edge["flags"] = flags, flags
	switch t := layout.FieldType(b.Node); {
	case t == "checkbox" || t == "radio":
		rad := skia.Round(2)
		if t == "radio" {
			rad = skia.Round(at.w() / 2)
		}
		on := b.Node.HasAttr("checked")
		ink, line := color.NRGBA{255, 255, 255, 255}, gray(118, 255)
		steps = append(steps, shapeStep(at.grow(-0.2), rad, inkSay(ink)))
		switch {
		case !on:
			steps = append(steps, shapeStep(in, rad, penSay(line, 1)))
		case t == "radio":
			blue := color.NRGBA{0, 0x75, 0xff, 255}
			steps = append(steps, shapeStep(in, rad, penSay(blue, 1)), shapeStep(at.grow(-at.w()*3/13), skia.Round(at.w()/2), inkSay(blue)))
		default:
			k := at.w() / 13
			tick := [][2]float64{{at.x0 + 2.6*k, at.y0 + 6.5*k}, {at.x0 + 5.2*k, at.y0 + 9.1*k}, {at.x0 + 10.4*k, at.y0 + 2.6*k}}
			steps = append(steps, shapeStep(at, rad, inkSay(color.NRGBA{0, 0x75, 0xff, 255})), Step{"drawPath", dict{"paint": penSay(ink, 2.08*k), "path": pathSay(tick, true)}})
		}
	default:
		steps = append(steps, shapeStep(in, skia.Round(2), face), shapeStep(in, skia.Round(2), edge))
		if layout.IsMenu(b.Node) {
			x, y := at.x1-9, (at.y0+at.y1)/2
			steps = append(steps, Step{"drawPath", dict{"paint": penSay(n.Style.Color, 2), "path": pathSay([][2]float64{{x - 4, y - 2.5}, {x, y + 1.5}, {x + 4, y - 2.5}}, true)}})
		}
	}
	i.ops = []op{{append(steps, restoreStep), draw}}
	return i
}

// front paints the text of b, the pictures in it, and the boxes on its lines.
func (g *tree) front(w *chunker, b *layout.Box) {
	if b.Image != nil && b.ContentW > 0 && b.ContentH > 0 && visible(b) {
		x, y := b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0]
		g.image(w, b.Node, b.Style, b.Image, zone{x, y, x + b.ContentW, y + b.ContentH}, g.why(b, &context{}), true)
	}
	for _, c := range b.Children {
		if c != nil && bulleted(c) {
			g.atom(w, c)
		}
	}
	for k := range b.Lines {
		g.line(w, b, &b.Lines[k])
	}
	items := false
	for _, c := range b.Children {
		if c == nil || c.Layer || floating(c) || bulleted(c) {
			continue
		}
		if apartIn(b, c) {
			items = true
			g.atom(w, c)
		}
	}
	if !items {
		g.flow(w, b, func(c *layout.Box) {
			g.inside(w, c, "front", func() { g.front(w, c) })
			g.bars(w, c)
		})
	}
	if b.Focused && b.CaretH > 0 {
		z := zone{b.CaretX, b.CaretY, b.CaretX + 1, b.CaretY + b.CaretH}
		col := b.Style.Color
		if b.Style.HasCaret {
			col = b.Style.Caret
		}
		w.add(nil, "caret", item{r: w.loc(z.out()), p: g.p, ops: []op{{[]Step{fillStep(w.loc(z), col)}, func(p painter) { p.rect(z.x0, z.y0, z.w(), z.h(), col) }}}})
	}
}

func (g *tree) line(w *chunker, b *layout.Box, ln *layout.Line) {
	if !visible(b) && !b.Anon {
		return
	}
	for k := range ln.Inlines {
		in := &ln.Inlines[k]
		if !in.Painted() {
			continue
		}
		ib := in.Box()
		ib.On = ln
		if i := g.decorations(w, ib, boxZone(ib), false); len(i.ops) > 0 {
			i.p.opacity *= 1 - in.Faint
			w.add(in.Node, "inline", i)
		}
	}
	for from := 0; from < len(ln.Runs); {
		r := &ln.Runs[from]
		to := from + 1
		switch {
		case r.Box != nil:
			if !r.Box.Layer {
				g.atom(w, r.Box)
			}
		case r.Img != nil:
			if !r.Hidden() {
				var why Reasons
				if r.Node != nil && r.Node.NS == "" {
					switch r.Node.Tag {
					case "canvas":
						why = WhyCanvas
					case "video":
						why = WhyVideo
					}
				}
				g.image(w, r.Node, r.Style, r.Img, zone{r.X, r.Y, r.X + r.ImgW, r.Y + r.ImgH}, why, false)
			}
		case r.Node != nil && r.Node.Tag == "iframe":
			g.frame(w, r.Node, zone{r.X, r.Y, r.X + r.ImgW, r.Y + r.ImgH})
		case r.Text != "":
			for to < len(ln.Runs) && ln.Runs[to].Text != "" && ln.Runs[to].Box == nil && ln.Runs[to].Img == nil && ln.Runs[to].Node == r.Node && ln.Runs[to].Face == r.Face && ln.Runs[to].Leftward() == r.Leftward() {
				to++
			}
			if !r.Hidden() {
				for _, runs := range w.apart(ln.Runs[from:to]) {
					g.text(w, ln, runs)
				}
			}
		}
		from = to
	}
}

// apart are runs, which are of one element, by the text nodes they are of: the layout
// doesn't keep these, so that it goes by how much of the element's text there was already.
func (w *chunker) apart(runs []layout.Run) (all [][]layout.Run) {
	n := runs[0].Node
	if n == nil {
		return [][]layout.Run{runs}
	}
	ends, ok := w.texts[n]
	if !ok {
		solid := 0
		for _, c := range n.Children {
			if c.Type == dom.TypeText {
				solid += solidIn(c.Text)
				ends = append(ends, solid)
			}
		}
		if w.texts == nil {
			w.texts, w.said = map[*dom.Node][]int{}, map[*dom.Node]int{}
		}
		w.texts[n] = ends
	}
	if len(ends) < 2 {
		return [][]layout.Run{runs}
	}
	var now []layout.Run
	for _, r := range runs {
		for {
			said := w.said[n]
			k, n1 := len(r.Text), said
			for i, c := range r.Text {
				if !unicode.IsSpace(c) {
					if i > 0 && slices.Contains(ends, n1) {
						k = i
						break
					}
					n1++
				}
			}
			if slices.Contains(ends, said) && len(now) > 0 && !unicode.IsSpace(rune(r.Text[0])) {
				all, now = append(all, now), nil
				r.X = math.Ceil(r.X*64) / 64
			}
			one := r
			one.Text = r.Text[:k]
			if k < len(r.Text) {
				one.W = r.Face.Measure(one.Text)
				r.Text, r.X, r.W = r.Text[k:], r.X+one.W, r.W-one.W
				r.X = math.Ceil(r.X*64) / 64 // what a piece of text takes is a whole number of these
			} else {
				r.Text = ""
			}
			w.said[n] += solidIn(one.Text)
			now = append(now, one)
			if r.Text == "" {
				break
			}
		}
	}
	return append(all, now)
}

func solidIn(s string) (n int) {
	for _, c := range s {
		if !unicode.IsSpace(c) {
			n++
		}
	}
	return n
}

// text paints the runs of ln, which are one piece of text.
func (g *tree) text(w *chunker, ln *layout.Line, runs []layout.Run) {
	first, last := &runs[0], &runs[len(runs)-1]
	base := round(ln.Baseline - first.Rise)
	up, down := math.Round(first.Face.Ascent), math.Round(first.Face.Descent)
	z := zone{first.X, base - up, last.X + last.W, base + down}
	for k := range runs {
		if x0, y0, x1, y1, ok := runs[k].Face.Ink(runs[k].Text, runs[k].X, base); ok {
			// As ClearType gives it, which looks at thirds of a pixel and has each go over the
			// ones next to it.
			z = z.with(zone{(math.Floor(x0*3+0.1) - 1) / 3, y0, (math.Ceil(x1*3-0.1) + 1) / 3, y1})
		}
	}
	part := *ln
	part.Runs = runs
	draw := func(p painter) { p.text(&part) }
	col := first.Color
	var steps []Step
	for k := len(first.Shadows) - 1; k >= 0; k-- {
		sh := first.Shadows[k]
		z = z.with(z.move(sh.OffsetX, sh.OffsetY).grow(2 * sh.Blur))
	}
	at := w.loc(zone{first.X, base, last.X + last.W, base})
	lines := func(over bool) {
		for k := range first.Decor() {
			d := &first.Decor()[k]
			thick := max(1, math.Floor(d.Thick))
			row := func(y float64) {
				r := zone{at.x0, y, at.x1, y + thick}
				steps = append(steps, fillStep(r, d.Color))
				z = z.with(r.move(w.at.t.at[0], w.at.t.at[1]))
			}
			b := round(ln.Baseline-first.DecorRise(d)) - w.at.t.at[1]
			if over {
				if d.Lines&css.LineThrough != 0 {
					row(math.Round(b - d.Ascent + 2*d.Ascent/3 - thick/2))
				}
				continue
			}
			if d.Lines&css.Underline != 0 {
				row(b + math.Round(d.Under))
			}
			if d.Lines&css.Overline != 0 {
				row(math.Round(b-d.Ascent) - thick)
			}
		}
	}
	lines(false)
	paint := inkSay(col)
	steps = append(steps, Step{"drawTextBlob", dict{"paint": paint, "x": math.Floor(at.x0*64) / 64, "y": at.y0}})
	lines(true)
	w.add(nil, "text", item{r: w.loc(z).out(), p: g.p, text: true, ops: []op{{steps, draw}}})
}

// image paints a picture at z; boxed says that it has props of its own already.
func (g *tree) image(w *chunker, n *dom.Node, st *css.Style, img image.Image, z zone, why Reasons, boxed bool) {
	z = zone{round(z.x0), round(z.y0), round(z.x1), round(z.y1)}
	if n != nil && n.Tag == "iframe" {
		g.frame(w, n, z)
		return
	}
	if why&(WhyCanvas|WhyVideo) != 0 {
		in := w.at
		at := w.loc(z)
		if !boxed {
			in.t = w.at.t.child(css.Move4(at.x0, at.y0, 0), [2]float64{z.x0, z.y0})
			in.t.why = why & whyPlace
			at = zone{0, 0, at.w(), at.h()}
		}
		w.within(in, n, "picture", func() {
			c := w.alone(foreign, n, "picture", at)
			c.why = why & (WhyCanvas | WhyVideo)
			c.items = []item{{r: at, p: g.p, ops: []op{{nil, func(p painter) { p.object(st, n, z.x0, z.y0, z.x1, z.y1, img, skia.Radii{}) }}}}}
		})
		return
	}
	at := w.loc(z)
	var steps []Step
	size := img.Bounds().Size()
	if _, drawn := img.(interface{ Sized() bool }); drawn || n != nil && n.Tag == "svg" {
		m := css.Move4(at.x0, at.y0, 0)
		in := zone{0, 0, float64(size.X), float64(size.Y)}
		steps = []Step{saveStep, clipStep(at, skia.Radii{}, false, false), {"concat44", dict{"matrix44": Columns(m)}}, saveStep, clipStep(in, skia.Radii{}, true, false), imageStep(img, in, inkSay(color.NRGBA{A: 255})), restoreStep, restoreStep}
	} else {
		in := zone{0, 0, float64(size.X), float64(size.Y)}
		m := css.Move4(at.x0, at.y0, 0)
		if size.X > 0 && size.Y > 0 {
			m[0], m[5] = at.w()/in.x1, at.h()/in.y1
		}
		steps = []Step{saveStep, {"concat44", dict{"matrix44": Columns(m)}}, imageStep(img, in, inkSay(color.NRGBA{A: 255})), restoreStep}
	}
	rad := skia.Radii{}
	if st != nil {
		rad = styleRadii(st, z.w(), z.h())
	}
	w.add(n, "picture", item{r: at, p: g.p, ops: []op{{steps, func(p painter) { p.object(st, n, z.x0, z.y0, z.x1, z.y1, img, rad) }}}})
}

// frame paints the page that is in n.
func (g *tree) frame(w *chunker, n *dom.Node, z zone) {
	if g.look.Frame == nil {
		return
	}
	root, look, ok := g.look.Frame(n)
	if !ok || root == nil {
		return
	}
	at := w.loc(z)
	in := w.at
	if c := in.c; c != nil && !c.view && c.scroll == nil && c.t == in.t && c.r == at && c.rad.Max() == 0 {
		in.c = c.up // the window in it cuts off the same
	}
	in.t = in.t.child(css.Move4(at.x0, at.y0, 0), [2]float64{})
	look.W, look.H = z.w(), z.h()
	w.within(in, n, "frame", func() { grow(root, look, in).paint(w) })
}

// mask paints what lets b through.
func (g *tree) mask(w *chunker, b *layout.Box, bp *boxed) {
	// The effect draws it (picture.go), so that nothing of it is a layer.
	w.touch(b.Node, "mask", w.loc(boxZone(b)))
}
