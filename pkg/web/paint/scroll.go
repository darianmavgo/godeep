package paint

import (
	"image"
	"math"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// Scroll paints root into dst like PaintScaled. dst holds what was painted
// when its top was at from and nothing but the scroll position has changed
// since, so what is still in view is moved, and only the rest is painted: the
// strip that came into view, and the boxes that move over the page (fixed and
// stuck ones). The pixels of dst are in in.
func Scroll(dst *image.NRGBA, in *Sliding, root *layout.Box, scale float64, from int) {
	r := dst.Rect
	by := r.Min.Y - from
	if by == 0 {
		return
	}
	if by >= r.Dy() || -by >= r.Dy() || root == nil || scale <= 0 {
		PaintScaled(dst, root, scale)
		return
	}
	strip := r
	if by > 0 {
		strip.Min.Y = r.Max.Y - by
	} else {
		strip.Max.Y = r.Min.Y - by
	}
	todo := []image.Rectangle{strip}
	area := strip.Dx() * strip.Dy()
	h := float64(r.Dy()) / scale
	m := movers{s: scale, old: layout.View{Top: float64(from) / scale, H: h, Scale: scale}, now: layout.View{Top: float64(r.Min.Y) / scale, H: h, Scale: scale}}
	m.find(root, 0, 0, layout.Endless, layout.Endless)
	for _, b := range m.found {
		if b = b.Intersect(r); b.Empty() || slices.ContainsFunc(todo, b.In) {
			continue
		}
		todo = slices.DeleteFunc(todo, func(t image.Rectangle) bool {
			if t.In(b) {
				area -= t.Dx() * t.Dy()
				return true
			}
			return false
		})
		todo = append(todo, b)
		area += b.Dx() * b.Dy()
	}
	if area > r.Dx()*r.Dy()*3/4 {
		PaintScaled(dst, root, scale)
		return
	}
	in.move(dst, by)
	for _, t := range todo {
		paintIn(dst.SubImage(t).(*image.NRGBA), root, scale, r)
	}
}

// Blurred is part and all of the boxes it touches that blur what is behind
// them: that isn't the same if only a piece of it is there.
func Blurred(root *layout.Box, scale float64, window, part image.Rectangle) image.Rectangle {
	v := layout.View{Top: float64(window.Min.Y) / scale, H: float64(window.Dy()) / scale, Scale: scale}
	var all []image.Rectangle
	var find func(b *layout.Box, off float64, in layout.Span)
	find = func(b *layout.Box, off float64, in layout.Span) {
		if b == nil || unseen(b) {
			return
		}
		off = b.Shift(off, in, v)
		if b.Style != nil && !b.Anon && slices.ContainsFunc(b.Style.Backdrop, func(f css.Filter) bool { return f.Op == "blur" }) {
			r := snapped(b.X*scale, (b.Y+off)*scale, (b.X+b.W)*scale, (b.Y+off+b.H)*scale).Intersect(window)
			if !r.Empty() && !r.In(part) {
				all = append(all, r)
			}
		}
		in = b.Holds(off, in)
		for _, c := range b.Children {
			find(c, off, in)
		}
		for _, l := range b.Lines {
			for i := range l.Runs {
				find(l.Runs[i].Box, off, in)
			}
		}
	}
	find(root, 0, layout.Endless)
	for more := true; more; {
		more = false
		for _, r := range all {
			if r.Overlaps(part) && !r.In(part) {
				part, more = part.Union(r), true
			}
		}
	}
	return part
}

// PaintPart paints part of dst again, which holds what PaintScaled painted.
func PaintPart(dst *image.NRGBA, root *layout.Box, scale float64, part image.Rectangle) {
	if part = part.Intersect(dst.Rect); !part.Empty() {
		paintIn(dst.SubImage(part).(*image.NRGBA), root, scale, dst.Rect)
	}
}

// PaintPartOf is PaintPart for a window that shows view.
func PaintPartOf(dst *image.NRGBA, root *layout.Box, scale float64, part, view image.Rectangle) {
	if part = part.Intersect(dst.Rect); !part.Empty() {
		paintIn(dst.SubImage(part).(*image.NRGBA), root, scale, view)
	}
}

// PaintView is PaintScaled for a window that shows view, of which dst is a part.
func PaintView(dst *image.NRGBA, root *layout.Box, scale float64, view image.Rectangle) {
	paintIn(dst, root, scale, view)
}

// PaintFrame paints root, which is a page in another, into dst: a part of view,
// which it shows. What is behind it is seen through it if it has no background.
func PaintFrame(dst *image.NRGBA, root *layout.Box, scale float64, view image.Rectangle) {
	paintOver(dst, root, scale, view, pageBacked(root))
}

// movers finds the boxes that are not where they were on the page.
type movers struct {
	s        float64
	old, now layout.View
	found    []image.Rectangle
}

// find looks in b. What holds it is off by was before and by is now, and goes
// as far as wasIn and isIn.
func (m *movers) find(b *layout.Box, was, is float64, wasIn, isIn layout.Span) {
	if b == nil || unseen(b) {
		return
	}
	was0, is0 := was, is
	was, is = b.Shift(was, wasIn, m.old), b.Shift(is, isIn, m.now)
	if is-was != is0-was0 || b.Style != nil && (b.Style.Backdrop != nil || b.Style.Blend != "" || slices.ContainsFunc(b.Style.BG, func(l css.BGLayer) bool { return l.Fixed && l.Shows() })) {
		e := reach{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
		e.add(b)
		if e.x0 < e.x1 && e.y0 < e.y1 {
			for _, off := range [2]float64{was, is} {
				m.found = append(m.found, image.Rect(int(math.Floor(e.x0*m.s))-2, int(math.Floor((e.y0+off)*m.s))-2,
					int(math.Ceil(e.x1*m.s))+2, int(math.Ceil((e.y1+off)*m.s))+2))
			}
		}
	}
	wasIn, isIn = b.Holds(was, wasIn), b.Holds(is, isIn)
	for _, c := range b.Children {
		m.find(c, was, is, wasIn, isIn)
	}
	for _, l := range b.Lines {
		for i := range l.Runs {
			if in := l.Runs[i].Box; in != nil {
				m.find(in, was, is, wasIn, isIn)
			}
		}
	}
}

// reach is how far the paint of boxes goes.
type reach struct{ x0, y0, x1, y1 float64 }

func (e *reach) rect(x, y, w, h float64) {
	e.x0, e.y0 = min(e.x0, x), min(e.y0, y)
	e.x1, e.y1 = max(e.x1, x+w), max(e.y1, y+h)
}

func (e *reach) add(b *layout.Box) {
	if b == nil || unseen(b) {
		return
	}
	if b.Turn != nil {
		in := reachIn(b)
		if in.x0 < in.x1 && in.y0 < in.y1 {
			e.rect(b.Turn.Around(b, in.x0, in.y0, in.x1-in.x0, in.y1-in.y0))
		}
		return
	}
	in := reachIn(b)
	e.x0, e.y0, e.x1, e.y1 = min(e.x0, in.x0), min(e.y0, in.y0), max(e.x1, in.x1), max(e.y1, in.y1)
}

// reachIn is how far b goes before it is turned.
func reachIn(b *layout.Box) reach {
	e := ownReach(b)
	if b.Style != nil && !b.Anon && e.x0 < e.x1 {
		d := spread(b.Style.Filters)
		e.x0, e.y0, e.x1, e.y1 = e.x0-d, e.y0-d, e.x1+d, e.y1+d
	}
	return e
}

// ownReach is how far it goes before its filters.
func ownReach(b *layout.Box) reach {
	e := reach{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	e.own(b)
	return e
}

func (e *reach) own(b *layout.Box) {
	if shows(b) {
		o := outside(b)
		e.rect(b.X-o, b.Y-o, b.W+2*o, b.H+2*o)
	}
	if b.Clips() {
		if p := b.Style.Position; p != "" && p != "static" || b.Style.Transform != "" && b.Style.Transform != "none" {
			e.rect(b.X, b.Y, b.W, b.H)
			return
		}
		// It doesn't clip the absolute boxes in it.
	}
	for _, l := range b.Lines {
		for i := range l.Runs {
			r := &l.Runs[i]
			if r.Box != nil {
				e.add(r.Box)
			} else {
				tall := l.H
				if r.Style != nil {
					tall = max(tall, r.Style.FontSize)
				}
				if b.Style != nil {
					tall = max(tall, b.Style.FontSize)
				}
				e.rect(r.X-tall, l.Y-tall, max(r.W, r.ImgW)+2*tall, l.H+2*tall)
				if r.Img != nil {
					d := spills(r.Img)
					e.rect(r.X-d, r.Y-d, r.ImgW+2*d, r.ImgH+2*d)
				}
			}
		}
		for i := range l.Inlines {
			if in := &l.Inlines[i]; in.Painted() {
				e.add(in.Box())
			}
		}
	}
	for _, c := range b.Children {
		e.add(c)
	}
}

// unseen reports whether nothing in b is painted.
func unseen(b *layout.Box) bool {
	return b.Style != nil && !b.Anon && (b.Style.Opacity <= 0)
}

// shows reports whether b itself may be painted, apart from what is in it.
func shows(b *layout.Box) bool {
	st := b.Style
	if b.Focused || b.Image != nil || len(b.Rules) > 0 || st == nil {
		return true
	}
	if b.Node != nil {
		switch b.Node.Tag {
		case "input", "select", "video", "audio", "progress", "meter", "textarea", "::marker", "::broken", "img":
			return true
		}
	}
	return !b.Anon && st.Visibility != "hidden" && st.Visibility != "collapse" &&
		(st.HasBG && st.Background.A > 0 || st.Pictured() || len(st.BoxShadows) > 0 || hasBorder(b) || st.Backdrop != nil || st.Outline.Width > 0)
}

// spills is how far a drawing that shows what is outside of its box may reach.
func spills(img image.Image) float64 {
	if s, ok := img.(*skia.SVG); ok && s.Spills {
		return skia.SpillReach
	}
	return 0
}

// outside is how far b's shadows, and a drawing in it, reach out of it.
func outside(b *layout.Box) (d float64) {
	d = spills(b.Image)
	if b.Style == nil || b.Anon {
		return d
	}
	for _, s := range b.Style.BoxShadows {
		if !s.Inset {
			d = max(d, max(math.Abs(s.OffsetX), math.Abs(s.OffsetY))+2*s.Blur+max(0, s.Spread)+1)
		}
	}
	if o, ok := b.Style.Outlined(); ok {
		d = max(d, o.Width+o.Offset+1)
	}
	return d
}

// Reach is the part of the layout that b and what is in it are painted in.
func Reach(b *layout.Box) (x0, y0, x1, y1 float64, ok bool) {
	e := reach{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	e.add(b)
	return e.x0, e.y0, e.x1, e.y1, e.x0 < e.x1 && e.y0 < e.y1
}
