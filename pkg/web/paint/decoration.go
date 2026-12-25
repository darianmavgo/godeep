package paint

import (
	"image"
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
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
		col := d.Color
		if len(p.lits) > 0 {
			col = p.lits[len(p.lits)-1].ink
		}
		p.decor(ln, runs, d, first.DecorRise(d), x0, x1, p.ink(col), over)
	}
}

// decor draws the lines d, whose baseline is rise above that of ln, from x0 to x1 along runs.
func (p painter) decor(ln *layout.Line, runs []layout.Run, d *layout.Decor, rise, x0, x1 float64, col color.NRGBA, over bool) {
	base := (ln.Baseline - rise + p.offY) * p.s
	thick := max(1, math.Floor(d.Thick*p.s))
	dashes := d.Style == "dotted" || d.Style == "dashed"
	if dashes {
		thick = max(1, d.Thick*p.s)
	}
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
				return
			}
			line(p.dst, x0, x1, math.Round(y), math.Floor(far))
		}
		return
	}
	if d.Lines&css.Overline != 0 {
		line(p.dst, x0, x1, math.Round(base-d.Ascent*p.s)-math.Floor(thick), -far)
	}
	if d.Lines&css.Underline == 0 {
		return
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
				if to := min(in[0]-thick, x1); to > from {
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

// within is p for what can be seen of b through its clip-path. It is false if
// that is nothing; undo, if there is one, takes back what is outside of it.
func (p painter) within(b *layout.Box) (in painter, undo func(), ok bool) {
	c := b.Style.Clip
	x0, y0, x1, y1, radii, points := c.Within(b.W, b.H, b.Style.FontSize)
	var shapes []skia.Cutout
	switch {
	case points != nil:
		shapes = []skia.Cutout{{Points: [][][2]float64{points}, EvenOdd: c.EvenOdd}}
	case c.Path != "":
		shapes = []skia.Cutout{skia.CutoutOf("path", map[string]string{"d": c.Path}, p.s)}
		shapes[0].EvenOdd = c.EvenOdd
	case c.Ref != "":
		if shapes, ok = p.clipPath(b, c.Ref); !ok {
			return p, nil, true // there is none
		}
	}
	if points == nil && c.Path+c.Ref != "" {
		x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, s := range shapes {
			for _, part := range s.Points {
				for _, pt := range part {
					x0, y0, x1, y1 = min(x0, pt[0]), min(y0, pt[1]), max(x1, pt[0]), max(y1, pt[1])
				}
			}
		}
		if !(x0 > -1e9 && y0 > -1e9 && x1 < 1e9 && y1 < 1e9) { // or not a number
			return p, nil, false
		}
	}
	if x1 <= x0 || y1 <= y0 {
		return p, nil, false
	}
	x, y := b.X*p.s, (b.Y+p.offY)*p.s
	box := snapped(x+x0*p.s, y+y0*p.s, x+x1*p.s, y+y1*p.s)
	if shapes != nil { // its edges may lie between pixels
		box = image.Rect(int(math.Floor(x+x0*p.s)), int(math.Floor(y+y0*p.s)), int(math.Ceil(x+x1*p.s)), int(math.Ceil(y+y1*p.s)))
	}
	clip := box.Intersect(p.dst.Bounds())
	if clip.Empty() {
		return p, nil, false
	}
	p.dst = p.dst.SubImage(clip).(*image.NRGBA)
	p.minX, p.minY = float64(clip.Min.X)/p.s, float64(clip.Min.Y)/p.s
	p.maxX, p.maxY = float64(clip.Max.X)/p.s, float64(clip.Max.Y)/p.s
	if shapes != nil {
		for _, s := range shapes {
			for _, points := range s.Points {
				for i, pt := range points {
					points[i] = [2]float64{x + pt[0]*p.s, y + pt[1]*p.s}
				}
			}
		}
		return p, skia.ClipShapes(p.dst, shapes), true
	}
	if rad := (skia.Radii{R: radii}); rad.Max() > 0 {
		undo = skia.ClipCorners(p.dst, box, rad.Scale(p.s))
	}
	return p, undo, true
}

// clipPath are the shapes in the <clipPath> id of b's page, in pixels of CSS
// from the corner of b. It is false if there is no such element.
func (p painter) clipPath(b *layout.Box, id string) ([]skia.Cutout, bool) {
	if b.Node == nil {
		return nil, false
	}
	n := b.Node.Root().ByID(id)
	if n == nil || !strings.EqualFold(n.Tag, "clippath") {
		return nil, false
	}
	k, sx, sy := p.s, 1.0, 1.0
	if strings.EqualFold(n.Get("clipPathUnits"), "objectBoundingBox") {
		sx, sy = b.W, b.H
		k *= max(b.W, b.H)
	}
	shapes := []skia.Cutout{}
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			continue
		}
		s := skia.CutoutOf(strings.ToLower(c.Tag), c.Attr, k, n.Get("transform"), c.Get("transform"))
		for _, part := range s.Points {
			for i, pt := range part {
				part[i] = [2]float64{pt[0] * sx, pt[1] * sy}
			}
		}
		shapes = append(shapes, s)
	}
	return shapes, true
}

// onPixels are the edges of a picture at x, y, moved to those of pixels.
func (p painter) onPixels(x, y, w, h float64) (x0, y0, x1, y1 float64) {
	at := func(v float64) float64 { return math.Round(v*p.s) / p.s }
	x0, y0, x1, y1 = at(x), at(y+p.offY), at(x+w), at(y+h+p.offY)
	return x0, y0 - p.offY, max(x1, x0+1/p.s), max(y1, y0+1/p.s) - p.offY
}
