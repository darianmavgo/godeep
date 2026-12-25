package paint

import (
	"image"
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// plain paints b as it is before it is turned. What a filter changes, or what
// is seen through as a whole, is painted apart first.
func (p painter) plain(b *layout.Box) {
	st := b.Style
	if st == nil || b.Anon {
		p.straight(b)
		return
	}
	if st.Clip != nil {
		in, undo, ok := p.within(b)
		if !ok {
			return
		}
		if undo != nil {
			defer undo()
		}
		p = in
	}
	if p.opacity >= 1 && st.Filters == nil && !st.Masked() {
		p.straight(b)
		return
	}
	opacity := p.opacity
	p.opacity = 1
	if st.Filters == nil && !st.Masked() && len(b.Children) == 0 && len(b.Lines) == 0 && len(b.Layers) == 0 && b.Image == nil && !st.Pictured() && !hasBorder(b) && b.Node != nil && b.Node.Tag == "div" {
		p.opacity = opacity // one color
		p.straight(b)
		return
	}
	r := ownReach(b)
	if st.Masked() { // nothing gets through outside of it
		r.x0, r.y0, r.x1, r.y1 = max(r.x0, b.X), max(r.y0, b.Y), min(r.x1, b.X+b.W), min(r.y1, b.Y+b.H)
	}
	if r.x0 >= r.x1 || r.y0 >= r.y1 {
		return
	}
	// The part of it that is seen, or that a filter spreads into what is.
	out := spread(st.Filters)
	by := make([]*skia.SVGFilter, len(st.Filters))
	for i, f := range st.Filters {
		if f.Op != "url" {
			continue
		}
		if n := rootOf(b.Node).ByID(strings.TrimPrefix(f.URL, "#")); n != nil && strings.HasPrefix(f.URL, "#") && n.Tag == "filter" {
			by[i] = skia.NewSVGFilter(n)
			out += by[i].Reach(b.W, b.H)
		}
	}
	x0, y0 := max(r.x0, p.minX-out), max(r.y0+p.offY, p.minY-out)
	x1, y1 := min(r.x1, p.maxX+out), min(r.y1+p.offY, p.maxY+out)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	// What is blurred much needs no detail.
	q, zoom := p, 1.0
	for _, f := range st.Filters {
		if f.Op == "drop-shadow" || f.Op == "url" {
			zoom = 1
			break
		}
		if f.Op == "blur" {
			zoom = max(1, math.Floor(f.V*p.s/4))
		}
	}
	q.s /= zoom
	pad := int(math.Ceil(out*q.s)) + 1
	area := image.Rect(int(math.Floor(x0*q.s))-pad, int(math.Floor(y0*q.s))-pad, int(math.Ceil(x1*q.s))+pad, int(math.Ceil(y1*q.s))+pad)
	s := q.lift(b, area)
	for i, f := range st.Filters {
		if by[i] != nil {
			by[i].Apply(s, css.Matrix{A: q.s, D: q.s, E: b.X * q.s, F: (b.Y + q.offY) * q.s}, [4]float64{0, 0, b.W, b.H}, float64(p.dst.Rect.Dx())/p.s, float64(p.dst.Rect.Dy())/p.s, st.Color)
		} else {
			s.Filter(f, q.s, false)
		}
	}
	if st.Masked() {
		s.Mask(q.mask(b, area))
	}
	s.Draw(p.dst, zoom, opacity)
}

// lift paints b on nothing.
func (p painter) lift(b *layout.Box, area image.Rectangle) *skia.Sheet {
	return p.lifted(area, func(q painter) { q.straight(b) })
}

// lifted is what draw paints, on nothing.
func (p painter) lifted(area image.Rectangle, draw func(q painter)) *skia.Sheet {
	on := p.pair(area, draw)
	return skia.Lift(on[0], on[1])
}

// backdrop filters what has been painted behind b.
func (p painter) backdrop(b *layout.Box, rad skia.Radii) {
	r := snapped(b.X*p.s, (b.Y+p.offY)*p.s, (b.X+b.W)*p.s, (b.Y+p.offY+b.H)*p.s)
	seen := r.Intersect(p.dst.Rect)
	if seen.Empty() || b.W <= 0 || b.H <= 0 {
		return
	}
	s := skia.Copy(p.dst, seen)
	for _, f := range b.Style.Backdrop {
		s.Filter(f, p.s, true)
	}
	undo := skia.ClipCorners(p.dst, r, rad.Scale(p.s))
	s.Draw(p.dst, 1, p.opacity)
	if undo != nil {
		undo()
	}
}

// spread is how far the filters carry the paint out of a box.
func spread(fs []css.Filter) (d float64) {
	for _, f := range fs {
		d += f.Reach()
	}
	return d
}

// focusRing paints the ring of outline: auto as Chrome does: a dark one on the
// edge of b, whatever its width, with a white one around it.
func (p painter) focusRing(b *layout.Box, o css.Outline) {
	d := o.Offset - min(1, b.BorderW[0], b.BorderW[1], b.BorderW[2], b.BorderW[3])
	rad := skia.Round(3)
	switch own := styleRadii(b.Style, b.W, b.H); {
	case own.Max() > 0:
		rad = own.Grow(d)
		for i := range rad.R {
			rad.R[i] = max(rad.R[i], 3)
		}
	case b.Node != nil && b.Style.Appearance != "none" && layout.FieldType(b.Node) == "radio":
		rad = skia.Round(math.Max(b.W, b.H) / 2)
	case ownField(b) || layout.FieldType(b.Node) == "checkbox":
		rad = skia.Round(2)
	}
	ring := func(d float64, c color.NRGBA) {
		x0, y0 := math.Round((b.X-d)*p.s), math.Round((b.Y+p.offY-d)*p.s)
		w, h := math.Round((b.X+b.W+d)*p.s)-x0, math.Round((b.Y+p.offY+b.H+d)*p.s)-y0
		skia.StrokeRoundedRect(p.dst, x0, y0, w, h, rad.Grow(1).Scale(p.s), max(1, math.Round(2*p.s)), p.applyOpacity(c))
	}
	inner, outer := o.Color, gray(255, 255)
	if b.Style.UsedDarkScheme {
		inner, outer = outer, gray(16, 255)
	}
	ring(d+2, outer)
	ring(d+1, inner)
}

// outline paints the line around b that takes no room.
func (p painter) outline(b *layout.Box, rad skia.Radii) {
	o, ok := b.Style.Outlined()
	if !ok {
		return
	}
	if o.Style == "auto" {
		p.focusRing(b, o)
		return
	}
	d := o.Offset + o.Width
	x0, y0 := math.Round((b.X-d)*p.s), math.Round((b.Y+p.offY-d)*p.s)
	w, h := math.Round((b.X+b.W+d)*p.s)-x0, math.Round((b.Y+p.offY+b.H+d)*p.s)-y0
	if o.Style != "solid" { // dashed, double and so on
		c, t := p.applyOpacity(o.Color), max(1, math.Floor(o.Width*p.s+0.01))
		line := skia.Border{Color: [4]color.NRGBA{c, c, c, c}, Width: [4]float64{t, t, t, t}, Style: [4]string{o.Style, o.Style, o.Style, o.Style}}
		line.Draw(p.dst, x0, y0, w, h, rad.Grow(d).Scale(p.s))
		return
	}
	skia.StrokeRoundedRect(p.dst, x0, y0, w, h, rad.Grow(d).Scale(p.s), max(1, math.Round(o.Width*p.s)), p.applyOpacity(o.Color))
}

// rootOf is the document or shadow tree that n is in.
func rootOf(n *dom.Node) *dom.Node {
	for n != nil && n.Parent != nil {
		n = n.Parent
	}
	return n
}
