package skia

import (
	"image"
	"image/color"
	"math"

	"github.com/go-text/typesetting/font/opentype"
)

// StrokeText draws a line of this width along the outlines of s, which begins
// at x on the baseline, as DrawText fills them.
func StrokeText(dst *image.NRGBA, face *Face, s string, x, baseline, width float64, col color.NRGBA) {
	if dst == nil || face == nil || face.Face == nil || s == "" || col.A == 0 || width <= 0 {
		return
	}
	fake := face.Size * (1.0/24 + (1.0/32-1.0/24)*max(0, min(1, (face.Size-9)/27))) // Skia makes a font without a bold one bold by that
	plain, bold := face.outlines(s, x, baseline)
	pen := svgPen{width: width, miter: 4, join: "miter", cap: "butt"}
	polys := pen.outline(plain, 1)
	pen.width += fake
	polys = append(polys, pen.outline(bold, 1)...)
	fillShape(dst, polys, false, func(_, _ int) color.NRGBA { return col })
}

// outlines are those of the characters of s, with their curves in pieces: in
// bold are those of fonts that aren't, but should be.
func (f *Face) outlines(s string, x, baseline float64) (plain, bold []subpath) {
	text := f.shape(s)
	f.shapes.mu.Lock()
	defer f.shapes.mu.Unlock()
	defer func() { _ = recover() }() // a damaged glyph is none
	base := math.Round(baseline)
	for _, p := range text.glyphs {
		out := &plain
		if p.font.bold > 0 {
			out = &bold
		}
		o, ok := p.font.face.GlyphDataOutline(p.gid)
		if !ok {
			continue
		}
		dx, dy := math.Floor((x+p.x)*4+0.5)/4, math.Round(base+p.y)
		k := float64(p.font.scale)
		at := func(q opentype.SegmentPoint) [2]float64 {
			return [2]float64{dx + k*float64(q.X) + k*float64(p.font.slant)*float64(q.Y), dy - k*float64(q.Y)}
		}
		var pts [][2]float64
		end := func() {
			if len(pts) > 2 {
				*out = append(*out, subpath{pts, true})
			}
			pts = nil
		}
		for _, seg := range o.Segments {
			switch seg.Op {
			case opentype.SegmentOpMoveTo:
				end()
				pts = append(pts, at(seg.Args[0]))
			case opentype.SegmentOpLineTo:
				pts = append(pts, at(seg.Args[0]))
			case opentype.SegmentOpQuadTo:
				pts = curve(pts, at(seg.Args[0]), at(seg.Args[1]))
			case opentype.SegmentOpCubeTo:
				pts = curve(pts, at(seg.Args[0]), at(seg.Args[1]), at(seg.Args[2]))
			}
		}
		end()
	}
	return plain, bold
}

// curve adds the pieces of a Bézier curve from the last point on.
func curve(pts [][2]float64, to ...[2]float64) [][2]float64 {
	if len(pts) == 0 {
		return pts
	}
	from, far := pts[len(pts)-1], 0.0
	last := from
	for _, p := range to {
		far += math.Hypot(p[0]-last[0], p[1]-last[1])
		last = p
	}
	n := min(max(int(math.Ceil(math.Sqrt(far)*1.5)), 2), 64)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		all := append([][2]float64{from}, to...)
		for m := len(all) - 1; m > 0; m-- {
			for j := range m {
				all[j] = [2]float64{all[j][0] + (all[j+1][0]-all[j][0])*t, all[j][1] + (all[j+1][1]-all[j][1])*t}
			}
		}
		pts = append(pts, all[0])
	}
	return pts
}
