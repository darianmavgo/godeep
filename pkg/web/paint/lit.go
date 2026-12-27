package paint

import (
	"image"
	"image/color"
	"math"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// Drawing of ::highlight() (CSS Pseudo-Elements 4, "Highlight Pseudo-elements"): each
// highlight is a layer over the text and under the selection. What has no color of its
// own has that of the layer below.

// lit is a highlight in a part of a line, with the color of the text there.
type lit struct {
	*layout.Light
	ink color.NRGBA
}

// lights paints what the highlights of a line put under its text, and gives the parts in
// which the text differs, from the left to the right.
func (p painter) lights(ln *layout.Line) (parts []span) {
	for i := range ln.Runs {
		r := &ln.Runs[i]
		if len(r.Lights) == 0 || r.Face == nil || r.Hidden() {
			continue
		}
		var cuts []int
		for _, l := range r.Lights {
			cuts = append(cuts, l.From, l.To)
		}
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		var of []span
		for k := range len(cuts) - 1 {
			s := span{}
			ink := r.Color
			for j := range r.Lights {
				if l := &r.Lights[j]; l.From <= cuts[k] && l.To >= cuts[k+1] {
					if l.Style.SetsInk() {
						ink = l.Style.Ink()
					}
					s.lits = append(s.lits, lit{l, ink})
				}
			}
			if s.lits == nil {
				continue
			}
			x0, x1 := r.Extent(cuts[k], cuts[k+1])
			base := math.Round((ln.Baseline - r.Rise + p.offY) * p.s)
			box := snapped(x0*p.s, base-math.Round(r.Face.Ascent*p.s), x1*p.s, base+math.Round(r.Face.Descent*p.s))
			s.x0, s.x1 = box.Min.X, box.Max.X
			s.run = r
			for _, l := range s.lits {
				back := l.Style.Background
				if c := box.Intersect(p.dst.Bounds()); back.A > 0 && !c.Empty() {
					skia.FillRect(p.dst, float64(c.Min.X), float64(c.Min.Y), float64(c.Dx()), float64(c.Dy()), p.applyOpacity(back))
				}
				if !l.Style.SetsShadow() {
					continue
				}
				for _, sh := range slices.Backward(l.Style.TextShadows) {
					skia.DrawTextShadow(p.dst, r.Face.Scaled(p.s), r.Text[cuts[k]:cuts[k+1]], (x0+sh.OffsetX)*p.s, base+math.Round(sh.OffsetY*p.s), sh.Blur*p.s/2, p.applyOpacity(sh.Color))
				}
			}
			of = append(of, s)
		}
		parts = append(parts, of...)
	}
	slices.SortStableFunc(parts, func(a, b span) int { return a.x0 - b.x0 })
	return parts
}

// apart puts the spans with highlights and those of the selection, which begin where
// they begin and end where they end, into one list of parts side by side.
func apart(lights, marks []span) (parts []span) {
	if len(lights) == 0 {
		return marks
	}
	cuts := []int{math.MinInt32, math.MaxInt32}
	for _, s := range slices.Concat(lights, marks) {
		cuts = append(cuts, s.x0, s.x1)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	for i := range len(cuts) - 1 {
		s := span{x0: cuts[i], x1: cuts[i+1]}
		for _, l := range lights {
			if l.x0 <= s.x0 && l.x1 >= s.x1 {
				s.lits, s.run = l.lits, l.run
				break
			}
		}
		for _, m := range marks {
			if m.x0 <= s.x0 && m.x1 >= s.x1 {
				s.mark = m.mark
				break
			}
		}
		parts = append(parts, s)
	}
	return parts
}

// litLines draws the lines that the highlights of the part put along r.
func (p painter) litLines(ln *layout.Line, r *layout.Run, over bool) {
	if p.litRun != r {
		return
	}
	for _, l := range p.lits {
		if l.Lines.Lines == 0 {
			continue
		}
		col := l.ink
		if l.Style.Decoration.HasColor {
			col = l.Style.Decoration.Color
		}
		x0, x1 := r.Extent(l.From, l.To)
		p.decor(ln, []layout.Run{*r}, &l.Lines, r.Rise, x0*p.s, x1*p.s, p.applyOpacity(col), over)
	}
}

// lightOver puts the highlights of a picture over it.
func (p painter) lightOver(l []*css.Style, box image.Rectangle) {
	for _, st := range l {
		if c := box.Intersect(p.dst.Bounds()); st.Background.A > 0 && !c.Empty() {
			skia.FillRect(p.dst, float64(c.Min.X), float64(c.Min.Y), float64(c.Dx()), float64(c.Dy()), p.applyOpacity(st.Background))
		}
	}
}
