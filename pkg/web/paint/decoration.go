package paint

import (
	"image"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// decorate draws the lines along the text of runs, which all have the same:
// those that go over it, or those that go behind it.
func (p painter) decorate(ln *layout.Line, runs []layout.Run, over bool) {
	for len(runs) > 0 && (runs[0].Text == "" || runs[0].Hidden()) {
		runs = runs[1:]
	}
	for len(runs) > 0 && (runs[len(runs)-1].Text == "" || runs[len(runs)-1].Hidden()) {
		runs = runs[:len(runs)-1]
	}
	if len(runs) == 0 {
		return
	}
	first, last := &runs[0], &runs[len(runs)-1]
	x0, x1 := first.X*p.s, (last.X+last.W)*p.s
	if x1 < p.minX*p.s || x0 > p.maxX*p.s {
		return
	}
	p.opacity *= 1 - first.Faint()
	for i := range first.Decor() {
		d := &first.Decor()[i]
		base := (ln.Baseline - first.DecorRise(d) + p.offY) * p.s
		thick := max(1, math.Floor(d.Thick*p.s))
		dashes := d.Style == "dotted" || d.Style == "dashed"
		if dashes {
			thick = max(1, d.Thick*p.s)
		}
		col := p.ink(d.Color)
		far := 0.0 // how far on the second of two lines is, where a wave is too
		if d.Style == "wavy" || d.Style == "double" {
			far = thick + 1
		}
		line := func(dst *image.NRGBA, x0, x1, y, far float64) {
			if d.Style != "wavy" {
				skia.DrawLine(dst, x0, x1, y, thick, d.Style, col)
			}
			if far != 0 {
				skia.DrawLine(dst, x0, x1, math.Round(y+far), thick, d.Style, col)
			}
		}
		if over {
			if d.Lines&css.LineThrough != 0 {
				y := base - d.Ascent*p.s + 2*d.Ascent*p.s/3 - thick/2
				if d.Style == "wavy" {
					skia.DrawLine(p.dst, x0, x1, math.Floor(y), thick, d.Style, col)
					continue
				}
				line(p.dst, x0, x1, math.Round(y), math.Floor(far))
			}
			continue
		}
		if d.Lines&css.Overline != 0 {
			line(p.dst, x0, x1, math.Round(base-d.Ascent*p.s)-math.Floor(thick), -far)
		}
		if d.Lines&css.Underline == 0 {
			continue
		}
		y := math.Round(base) + math.Round(d.Under*p.s)
		y0, y1 := y, y+far+thick
		if d.Style == "wavy" {
			y0, y1 = skia.WaveReach(thick)
			y0, y1 = y0+y+far, y1+y+far
		}
		from := x0
		piece := func(to float64) {
			if !dashes && d.Style != "wavy" {
				line(p.dst, from, to, y, far)
				return
			}
			// What makes room for a letter hides a part of the dashes.
			r := p.dst.Rect
			r.Min.X, r.Max.X = max(r.Min.X, int(math.Floor(from))), min(r.Max.X, int(math.Ceil(to)))
			if !r.Empty() {
				line(p.dst.SubImage(r).(*image.NRGBA), x0, x1, y, far)
			}
		}
		if d.Skip {
			for j := range runs {
				r := &runs[j]
				if r.Text == "" || r.Text == " " {
					continue
				}
				for _, in := range r.Face.Scaled(p.s).Inked(r.Text, r.X*p.s, (ln.Baseline-r.Rise+p.offY)*p.s, y0, y1) {
					if to := in[0] - thick; to > from {
						piece(to)
					}
					from = max(from, in[1]+thick)
				}
			}
		}
		if from < x1 {
			piece(x1)
		}
	}
}

// within is p for what can be seen of b through its clip-path. It is false if
// that is nothing; undo, if there is one, takes back what is outside of it.
func (p painter) within(b *layout.Box) (in painter, undo func(), ok bool) {
	x0, y0, x1, y1, radii, points := b.Style.Clip.Within(b.W, b.H, b.Style.FontSize)
	parts := [][][2]float64{points}
	if d := b.Style.Clip.Path; d != "" {
		if parts, x0, y0, x1, y1 = skia.PathPoints(d, p.s); parts != nil {
			points = parts[0]
		}
	}
	if x1 <= x0 || y1 <= y0 {
		return p, nil, false
	}
	x, y := b.X*p.s, (b.Y+p.offY)*p.s
	box := snapped(x+x0*p.s, y+y0*p.s, x+x1*p.s, y+y1*p.s)
	if points != nil { // its edges may lie between pixels
		box = image.Rect(int(math.Floor(x+x0*p.s)), int(math.Floor(y+y0*p.s)), int(math.Ceil(x+x1*p.s)), int(math.Ceil(y+y1*p.s)))
	}
	clip := box.Intersect(p.dst.Bounds())
	if clip.Empty() {
		return p, nil, false
	}
	p.dst = p.dst.SubImage(clip).(*image.NRGBA)
	p.minX, p.minY = float64(clip.Min.X)/p.s, float64(clip.Min.Y)/p.s
	p.maxX, p.maxY = float64(clip.Max.X)/p.s, float64(clip.Max.Y)/p.s
	if points != nil {
		for _, points := range parts {
			for i, pt := range points {
				points[i] = [2]float64{x + pt[0]*p.s, y + pt[1]*p.s}
			}
		}
		return p, skia.ClipPolygon(p.dst, parts...), true
	}
	if rad := skia.Radii(radii); rad.Max() > 0 {
		undo = skia.ClipCorners(p.dst, box, rad.Scale(p.s))
	}
	return p, undo, true
}

// onPixels are the edges of a picture at x, y, moved to those of pixels.
func (p painter) onPixels(x, y, w, h float64) (x0, y0, x1, y1 float64) {
	at := func(v float64) float64 { return math.Round(v*p.s) / p.s }
	x0, y0, x1, y1 = at(x), at(y+p.offY), at(x+w), at(y+h+p.offY)
	return x0, y0 - p.offY, max(x1, x0+1/p.s), max(y1, y0+1/p.s) - p.offY
}
