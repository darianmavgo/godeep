package paint

import (
	"image"
	"image/color"
	"math"

	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// span is a part of a line from x0 to x1, in pixels, that a selection covers,
// or that lies between two of those.
type span struct {
	x0, x1 int
	mark   *layout.Mark
	lits   []lit       // the highlights
	run    *layout.Run // that they are of
}

// selected paints what a selection puts under the text of a line, and returns
// the parts to paint the text in, each with its own color. There are none if
// nothing is selected.
func (p painter) selected(ln *layout.Line) (parts []span) {
	b := p.dst.Bounds()
	at := math.MinInt32
	for i := range ln.Runs { // from the left to the right
		r := &ln.Runs[i]
		m := r.Marked
		if m == nil || r.Box != nil {
			continue
		}
		x0, x1 := r.X, r.X+r.ImgW
		if r.Text != "" {
			x0, x1 = r.Extent(m.From, m.To)
		}
		if m.Tail && r.Face != nil {
			if w := r.Face.Measure(" "); r.Leftward() {
				x0 -= w
			} else {
				x1 += w
			}
		}
		box := snapped(x0*p.s, (ln.Y+p.offY)*p.s, x1*p.s, (ln.Y+ln.H+p.offY)*p.s)
		box.Min.X = max(box.Min.X, at)
		if c := box.Intersect(b); m.Back.A > 0 && !r.Hidden() && !c.Empty() {
			skia.FillRect(p.dst, float64(c.Min.X), float64(c.Min.Y), float64(c.Dx()), float64(c.Dy()), p.applyOpacity(m.Back))
		}
		if box.Empty() {
			continue
		}
		if at < box.Min.X {
			parts = append(parts, span{x0: at, x1: box.Min.X})
		}
		parts = append(parts, span{x0: box.Min.X, x1: box.Max.X, mark: m})
		at = box.Max.X
	}
	if len(parts) > 0 {
		parts = append(parts, span{x0: at, x1: math.MaxInt32})
	}
	return parts
}

// inPart is p for one of the parts of a line.
func (p painter) inPart(s span) (painter, bool) {
	b := p.dst.Bounds()
	c := b.Intersect(image.Rect(s.x0, b.Min.Y, s.x1, b.Max.Y))
	if c.Empty() {
		return p, false
	}
	p.dst = p.dst.SubImage(c).(*image.NRGBA)
	p.minX, p.maxX = float64(c.Min.X)/p.s, float64(c.Max.X)/p.s
	p.mark = s.mark
	p.lits, p.litRun = s.lits, s.run
	return p, true
}

// ink is the color of what has the color c, in the part of a line that p is for.
func (p painter) ink(c color.NRGBA) color.NRGBA {
	if p.mark != nil {
		c = p.mark.Ink
	}
	return p.applyOpacity(c)
}
