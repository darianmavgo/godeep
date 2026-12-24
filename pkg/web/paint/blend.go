package paint

import (
	"image"
	"math"

	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// passes is what is painted apart, once on black and once on white. What
// blends in it has to know what is behind it in there, which only both tell:
// it is painted again with what was found out.
type passes struct {
	white bool
	n     int // how many blended boxes this pass has had
	known []*skia.Sheet
	seen  []*skia.Sheet     // what was behind them, on black
	loose []image.Rectangle // where this pass has some that aren't blended yet
}

const maxPasses = 6

// pair is what draw paints on black and on white.
func (p painter) pair(area image.Rectangle, draw func(q painter)) (on [2]*image.NRGBA) {
	p.opacity = 1
	p.minX, p.maxX = float64(area.Min.X)/p.s, float64(area.Max.X)/p.s
	p.minY, p.maxY = float64(area.Min.Y)/p.s, float64(area.Max.Y)/p.s
	g := &passes{}
	p.group = g
	paint := func(i int) {
		on[i] = image.NewNRGBA(area)
		for j := range on[i].Pix {
			if i == 1 || j&3 == 3 {
				on[i].Pix[j] = 255
			}
		}
		p.dst = on[i]
		if p.page != nil {
			page := *p.page
			page.dst, page.s, page.group, page.opacity = p.dst, p.s, g, 1
			page.minX, page.maxX, page.minY, page.maxY = p.minX, p.maxX, p.minY, p.maxY
			page.page = &page
			p.page = &page
		}
		g.white, g.n, g.loose = i == 1, 0, nil
		draw(p)
	}
	for range maxPasses {
		paint(0)
		if len(g.loose) == 0 {
			paint(1)
			return on
		}
		paint(1)
		if len(g.loose) == 0 { // white is right, and now black can be
			paint(0)
			return on
		}
	}
	return on
}

// blend draws s, which has a mix-blend-mode.
func (p painter) blend(s *skia.Sheet, mode string) {
	r := s.Filled().Intersect(p.dst.Rect)
	if r.Empty() && p.group == nil {
		return
	}
	g := p.group
	if g == nil { // on the page, which is opaque
		s.Blend(skia.Copy(p.dst, r), mode)
		s.Draw(p.dst, 1, 1)
		return
	}
	i := g.n
	g.n++
	if i >= len(g.known) {
		g.known, g.seen = append(g.known, nil), append(g.seen, nil)
	}
	if g.known[i] == nil {
		sure := true // nothing behind it waits to be blended
		for _, l := range g.loose {
			sure = sure && !l.Overlaps(r)
		}
		switch {
		case !g.white && sure:
			g.seen[i] = skia.Copy(p.dst, r)
		case !g.white:
			g.seen[i] = nil
		case sure && g.seen[i] != nil:
			s.Blend(skia.Lift(g.seen[i].Image(), skia.Copy(p.dst, r).Image()), mode)
			g.known[i] = s
		}
		if g.known[i] == nil {
			g.loose = append(g.loose, r)
		}
	}
	if k := g.known[i]; k != nil {
		s = k
	}
	s.Draw(p.dst, 1, 1)
}

// pixels is the area of r that dst has.
func (p painter) pixels(r reach, offY float64) image.Rectangle {
	if r.x0 >= r.x1 || r.y0 >= r.y1 {
		return image.Rectangle{}
	}
	x0, y0 := max(r.x0*p.s, float64(p.dst.Rect.Min.X)), max((r.y0+offY)*p.s, float64(p.dst.Rect.Min.Y))
	x1, y1 := min(r.x1*p.s, float64(p.dst.Rect.Max.X)), min((r.y1+offY)*p.s, float64(p.dst.Rect.Max.Y))
	if x0 >= x1 || y0 >= y1 {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(x0))-1, int(math.Floor(y0))-1, int(math.Ceil(x1))+1, int(math.Ceil(y1))+1).Intersect(p.dst.Rect)
}

// blended paints b, which has a mix-blend-mode.
func (p painter) blended(b *layout.Box) {
	r := reach{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	r.add(b)
	area := p.pixels(r, p.offY)
	if area.Empty() {
		return
	}
	on := p.pair(area, func(q painter) {
		q.apart = true
		q.box(b)
	})
	s := skia.Lift(on[0], on[1])
	if p.opacity < 1 {
		s.Fade(p.opacity)
	}
	p.blend(s, b.Style.Blend)
}

// mixes is the area in which something blends with what else is in b. It is
// empty if that needs no care: b is the page, or opaque.
func (p painter) mixes(b *layout.Box) (area image.Rectangle) {
	if len(b.Layers) == 0 || b.Anon || b.Style == nil || b.Turn != nil || b.Node == nil || b.Node.Tag == "html" || p.opacity < 1 || b.Style.Opacity < 1 || b.Style.Filters != nil || b.Style.Masked() {
		return area
	}
	for i := range b.Layers {
		l := &b.Layers[i]
		if l.Box.Style == nil || l.Box.Style.Blend == "" || unseen(l.Box) {
			continue
		}
		if l.In != b.Inside {
			area = p.dst.Rect
			break
		}
		r := reach{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
		r.add(l.Box)
		area = area.Union(p.pixels(r, l.Box.Shift(p.offY, l.Span.Off(p.offY), p.view)))
	}
	if area.Empty() {
		return area
	}
	if b.Style.HasBG && b.Style.Background.A == 255 && b.Style.ColorClip() == "" && boxRadius(b).Max() == 0 && b.Style.Clip == nil &&
		area.In(snapped(b.X*p.s, (b.Y+p.offY)*p.s, (b.X+b.W)*p.s, (b.Y+p.offY+b.H)*p.s)) {
		return image.Rectangle{}
	}
	return area
}

// isolated paints b, in which something blends in area: with what b has there,
// and not with what is behind b.
func (p painter) isolated(b *layout.Box, area image.Rectangle) {
	draw := func(q painter) {
		q.apart = true
		q.box(b)
	}
	if area != p.dst.Rect {
		was := skia.Copy(p.dst, area)
		draw(p)
		was.Put(p.dst)
	}
	on := p.pair(area, draw)
	skia.Lift(on[0], on[1]).Draw(p.dst, 1, 1)
}
