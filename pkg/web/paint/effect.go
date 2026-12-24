package paint

import (
	"image"
	"image/color"
	"math"

	"godeep/pkg/web/css"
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
	x0, y0 := max(r.x0, p.minX-out), max(r.y0+p.offY, p.minY-out)
	x1, y1 := min(r.x1, p.maxX+out), min(r.y1+p.offY, p.maxY+out)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	// What is blurred much needs no detail.
	q, zoom := p, 1.0
	for _, f := range st.Filters {
		if f.Op == "drop-shadow" {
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
	filter(s, st.Filters, q.s, false)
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
	p.opacity = 1
	p.minX, p.maxX = float64(area.Min.X)/p.s, float64(area.Max.X)/p.s
	p.minY, p.maxY = float64(area.Min.Y)/p.s, float64(area.Max.Y)/p.s
	var on [2]*image.NRGBA
	for i := range on {
		on[i] = image.NewNRGBA(area)
		for j := range on[i].Pix {
			if i == 1 || j&3 == 3 {
				on[i].Pix[j] = 255
			}
		}
		p.dst = on[i]
		draw(p)
	}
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
	filter(s, b.Style.Backdrop, p.s, true)
	undo := skia.ClipCorners(p.dst, r, rad.Scale(p.s))
	s.Draw(p.dst, 1, p.opacity)
	if undo != nil {
		undo()
	}
}

// spread is how far the filters carry the paint out of a box.
func spread(fs []css.Filter) (d float64) {
	for _, f := range fs {
		switch f.Op {
		case "blur":
			d += 3 * f.V
		case "drop-shadow":
			d += 3*f.Shadow.Blur + max(math.Abs(f.Shadow.OffsetX), math.Abs(f.Shadow.OffsetY))
		}
	}
	return d
}

func filter(s *skia.Sheet, fs []css.Filter, scale float64, edge bool) {
	for _, f := range fs {
		v := f.V
		switch f.Op {
		case "blur":
			s.Blur(v*scale, edge)
		case "drop-shadow":
			sh := f.Shadow
			s.Shadow(int(math.Round(sh.OffsetX*scale)), int(math.Round(sh.OffsetY*scale)), sh.Blur*scale, sh.Color)
		case "opacity":
			s.Fade(v)
		case "brightness":
			s.Recolor([12]float64{v, 0, 0, 0, 0, v, 0, 0, 0, 0, v, 0})
		case "contrast":
			c := (1 - v) / 2
			s.Recolor([12]float64{v, 0, 0, c, 0, v, 0, c, 0, 0, v, c})
		case "invert":
			k := 1 - 2*v
			s.Recolor([12]float64{k, 0, 0, v, 0, k, 0, v, 0, 0, k, v})
		case "grayscale":
			s.Recolor(saturation(1 - v))
		case "saturate":
			s.Recolor(saturation(v))
		case "sepia":
			k := 1 - v
			s.Recolor([12]float64{0.393 + 0.607*k, 0.769 - 0.769*k, 0.189 - 0.189*k, 0,
				0.349 - 0.349*k, 0.686 + 0.314*k, 0.168 - 0.168*k, 0,
				0.272 - 0.272*k, 0.534 - 0.534*k, 0.131 + 0.869*k, 0})
		case "hue-rotate":
			sin, cos := math.Sincos(v * math.Pi / 180)
			s.Recolor([12]float64{0.213 + cos*0.787 - sin*0.213, 0.715 - cos*0.715 - sin*0.715, 0.072 - cos*0.072 + sin*0.928, 0,
				0.213 - cos*0.213 + sin*0.143, 0.715 + cos*0.285 + sin*0.140, 0.072 - cos*0.072 - sin*0.283, 0,
				0.213 - cos*0.213 - sin*0.787, 0.715 - cos*0.715 + sin*0.715, 0.072 + cos*0.928 + sin*0.072, 0})
		}
	}
}

func saturation(v float64) [12]float64 {
	return [12]float64{0.213 + 0.787*v, 0.715 - 0.715*v, 0.072 - 0.072*v, 0,
		0.213 - 0.213*v, 0.715 + 0.285*v, 0.072 - 0.072*v, 0,
		0.213 - 0.213*v, 0.715 - 0.715*v, 0.072 + 0.928*v, 0}
}

// focusRing paints the ring of outline: auto as Chrome does: a dark one on the
// edge of b, whatever its width, with a white one around it.
func (p painter) focusRing(b *layout.Box, o css.Outline) {
	d := o.Offset - min(1, b.BorderW[0], b.BorderW[1], b.BorderW[2], b.BorderW[3])
	rad := skia.Round(3)
	switch own := styleRadii(b.Style, b.W, b.H); {
	case own.Max() > 0:
		rad = own.Grow(d)
		for i := range rad {
			rad[i] = max(rad[i], 3)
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
