package paint

import (
	"math"

	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// text paints what is on a line.
func (p painter) text(ln *layout.Line) {
	parts := p.selected(ln)
	for _, s := range parts {
		if q, ok := p.inPart(s); ok {
			q.runs(ln)
		}
	}
	if parts == nil {
		p.runs(ln)
	}
}

func (p painter) runs(ln *layout.Line) {
	plain := p.opacity
	from := 0 // where the lines along the text of run i begin
	for i := range ln.Runs {
		r := &ln.Runs[i]
		p.opacity = plain
		if len(r.Decor()) > 0 {
			if i == 0 || !r.SameDecor(&ln.Runs[i-1]) {
				from = i
				p.decorate(ln, sameDecor(ln.Runs[i:]), false)
			}
		}
		if f := r.Faint(); f > 0 {
			p.opacity *= 1 - f
		}
		p.run(ln, r)
		if len(r.Decor()) > 0 && (i+1 == len(ln.Runs) || !r.SameDecor(&ln.Runs[i+1])) {
			p.opacity = plain
			p.decorate(ln, ln.Runs[from:i+1], true)
		}
	}
}

// sameDecor are the first runs, as far as the same lines go along them.
func sameDecor(runs []layout.Run) []layout.Run {
	n := 1
	for n < len(runs) && runs[n].SameDecor(&runs[0]) {
		n++
	}
	return runs[:n]
}

func (p painter) run(ln *layout.Line, r *layout.Run) {
	if p.opacity <= 0 {
		return
	}
	if r.Box != nil {
		if !r.Box.Layer {
			p.mark = nil
			p.box(r.Box)
		}
		return
	}
	if r.Hidden() {
		return
	}
	if r.Img != nil {
		var rad skia.Radii
		if r.Style != nil {
			rad = styleRadii(r.Style, r.ImgW, r.ImgH)
		}
		x0, y0, x1, y1 := p.onPixels(r.X, r.Y, r.ImgW, r.ImgH)
		p.object(r.Style, r.Node, x0, y0, x1, y1, r.Img, rad)
		if r.Marked != nil {
			skia.FillRect(p.dst, x0, y0, x1-x0, y1-y0, p.applyOpacity(r.Marked.Back))
		}
		return
	}
	if r.Text == "" {
		return
	}
	for i := len(r.Shadows) - 1; i >= 0 && p.mark == nil; i-- {
		sh := r.Shadows[i]
		skia.DrawTextShadow(p.dst, r.Face.Scaled(p.s), r.Text, (r.X+sh.OffsetX)*p.s, math.Round((ln.Baseline-r.Rise+p.offY+sh.OffsetY)*p.s), sh.Blur*p.s/2, p.applyOpacity(sh.Color))
	}
	if r.X <= p.maxX+ln.H && r.X+r.W+ln.H >= p.minX {
		skia.DrawText(p.dst, r.Face.Scaled(p.s), r.Text, r.X*p.s, math.Round((ln.Baseline-r.Rise+p.offY)*p.s), p.ink(r.Color))
		if o := r.Stroke; o != nil {
			skia.StrokeText(p.dst, r.Face.Scaled(p.s), r.Text, r.X*p.s, (ln.Baseline-r.Rise+p.offY)*p.s, o.Width*p.s, p.ink(o.Color))
		}
		if m := r.Emphasis; m != nil {
			ink := r.Color
			if m.HasColor {
				ink = m.Color
			}
			skia.DrawMarks(p.dst, r.Face.Marking().Scaled(p.s), r.Face.Scaled(p.s), m.Mark, r.Text, r.X*p.s, math.Round((ln.Baseline-r.Rise-r.MarkRise()+p.offY)*p.s), r.Leftward(), p.ink(ink))
		}
	}
}
