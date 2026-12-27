package skia

import (
	"image"
	"image/color"
	"math"
	"strings"
)

// Inked are the parts of s, drawn from x on the baseline y, whose letters reach
// between y0 and y1: where they begin and end, one after the other.
func (f *Face) Inked(s string, x, baseline, y0, y1 float64) (parts [][2]float64) {
	if f == nil || f.Face == nil {
		return nil
	}
	y := int(math.Round(baseline))
	top, end := int(math.Floor(y0)), int(math.Ceil(y1))
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			x += f.kern(prev, r)
		}
		prev = r
		at := to26(x) + 8
		g, _, _ := f.glyph(r, uint8(at&63)>>4)
		x += f.advance(r)
		if g.mask == nil {
			continue
		}
		to := g.at.Add(image.Pt(at.Floor(), y))
		box := g.mask.Rect.Sub(g.mask.Rect.Min).Add(to.Min)
		if box.Max.Y <= top || box.Min.Y >= end {
			continue
		}
		first, last := math.MaxInt, -1
		for row := max(top, box.Min.Y); row < min(end, box.Max.Y); row++ {
			for i, v := range g.mask.Pix[(row-box.Min.Y)*g.mask.Stride:][:box.Dx()] {
				if v > 32 {
					first, last = min(first, i), max(last, i)
				}
			}
		}
		if last >= 0 {
			parts = append(parts, [2]float64{float64(box.Min.X + first), float64(box.Min.X + last + 1)})
		}
	}
	return parts
}

// DrawLine draws a line along text from x0 to x1, thick pixels high from y
// down, in one of the styles of text-decoration: of a double one, one line. Dots and dashes are around
// the same middle as in Chromium, and may be less than whole pixels.
func DrawLine(dst *image.NRGBA, x0, x1, y, thick float64, style string, c color.NRGBA) {
	switch style {

	case "dotted", "dashed":
		drawDashes(dst, math.Floor(x0), math.Floor(x1), y, thick, style, c)
	case "wavy":
		drawWave(dst, x0, x1, y, thick, 1+2*math.Round(2*thick+0.5), 0.5+math.Round(3*thick+0.5), 0, c)
	case "spelling": // under a word that is misspelled; thick is the zoom
		drawWave(dst, x0, x1, y, thick, 6*thick, 5*thick, 0.25, c)
	default:
		FillRect(dst, x0, y, x1-x0, thick, c)
	}
}

// drawWave draws the wave of Chromium: a curve for each wavelength, whose two
// control points, high from it, are over and under its middle. shift is the part of a wave that it
// starts later.
func drawWave(dst *image.NRGBA, x0, x1, y, thick, long, high, shift float64, c color.NRGBA) {
	const parts = 32
	var points [3*parts + 1][2]float64 // a wave, and the ones beside it
	for i := range points {
		n, t := i/parts, float64(i%parts)/parts
		a, b := 3*(1-t)*(1-t)*t, 3*(1-t)*t*t
		points[i] = [2]float64{(float64(n-1) + shift + (a+b)/2 + t*t*t) * long, 0.5 + (a-b)*high}
	}
	reach := int(math.Ceil(0.3*high + thick/2 + 1))
	wide, top := int(long), int(math.Floor(y))-reach
	cover := make([]float64, wide*(2*reach+2))
	lead := x0 - math.Floor(x0)
	for i := range cover {
		px, py := float64(i%wide)+0.5-lead, float64(top+i/wide)+0.5-y
		near := math.Inf(1)
		for k := 1; k < len(points); k++ {
			p, q := points[k-1], points[k]
			dx, dy := q[0]-p[0], q[1]-p[1]
			t := min(1, max(0, ((px-p[0])*dx+(py-p[1])*dy)/(dx*dx+dy*dy)))
			near = min(near, math.Hypot(p[0]+t*dx-px, p[1]+t*dy-py))
		}
		cover[i] = min(1, max(0, thick/2-near+0.5))
	}
	left := int(math.Floor(x0))
	for py := max(top, dst.Rect.Min.Y); py < min(top+2*reach+2, dst.Rect.Max.Y); py++ {
		for x := max(left, dst.Rect.Min.X); x < min(int(math.Round(x1)), dst.Rect.Max.X); x++ {
			px := c
			if px.A = uint8(float64(c.A)*cover[(py-top)*wide+(x-left)%wide] + 0.5); px.A > 0 {
				blendPixel(dst, x, py, px)
			}
		}
	}
}

// drawDashes draws dots or dashes as Chromium does: as many as fit best, the
// last one whole. Small dots are square.
func drawDashes(dst *image.NRGBA, x0, x1, y, thick float64, style string, c color.NRGBA) {
	unit, long := math.Round(thick), x1-x0
	mid := math.Floor(y + max(thick/2, 0.5))
	if int(unit)%2 == 1 {
		mid += 0.5
	}
	on, off := unit, unit
	if style == "dashed" {
		if on, off = 3*unit, 2*unit; unit >= 3 {
			on, off = 2*unit, unit
		}
	}
	switch {
	case long <= 2*on && (style == "dashed" || unit <= 3):
		on, off = long, 0
	case long <= 2*on+off:
		k := long / (2*on + off)
		on, off = on*k, off*k
	case style == "dashed" || unit > 3: // small dots are as far apart as they are long
		off = dashGap(long, on, off)
	}
	for x := x0; x < x1-0.01; x += on + off {
		if style == "dotted" && unit > 3 {
			FillRoundedRect(dst, x+(unit-thick)/2, mid-thick/2, thick, thick, Round(thick/2), c)
		} else {
			w := min(on, x1-x)
			FillPolygon(dst, [][2]float64{{x, mid - thick/2}, {x + w, mid - thick/2}, {x + w, mid + thick/2}, {x, mid + thick/2}}, c)
		}
		if on+off <= 0 {
			break
		}
	}
}

// dashGap is the gap nearest to off that has a line of a length end with a
// whole dash.
func dashGap(long, on, off float64) float64 {
	n := math.Floor((long + off) / (on + off))
	few, many := (long-n*on)/(n-1), (long-(n+1)*on)/n
	if many <= 0 || math.Abs(few-off) < math.Abs(many-off) {
		return few
	}
	return many
}

// Cutout is a shape made of polygons.
type Cutout struct {
	Points  [][][2]float64
	EvenOdd bool // which part of lines that cross is inside
}

// CutoutOf is the outline of an SVG shape, turned by each of turns (transform
// attributes, the outer one first). Curves are smooth where a unit is k pixels.
func CutoutOf(tag string, attrs map[string]string, k float64, turns ...string) Cutout {
	m := svgMatrix{1, 0, 0, 1, 0, 0}
	for _, t := range turns {
		if t != "" {
			m = m.mul(parseSVGTransform(t))
		}
	}
	c := Cutout{Points: polygons(svgOutline(tag, attrs, k)), EvenOdd: strings.EqualFold(attrs["clip-rule"], "evenodd")}
	for _, part := range c.Points {
		for i, p := range part {
			x, y := m.at(p[0], p[1])
			part[i] = [2]float64{x, y}
		}
	}
	return c
}

// ClipShapes keeps what is painted next inside of any of shapes: the function it
// returns puts back what lies outside of it.
func ClipShapes(dst *image.NRGBA, shapes []Cutout) (restore func()) {
	r := dst.Rect
	old := make([]byte, 0, 4*r.Dx()*r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		old = append(old, dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()]...)
	}
	return func() {
		in := image.NewNRGBA(r)
		for _, s := range shapes {
			fillShape(in, s.Points, s.EvenOdd, func(_, _ int) color.NRGBA { return color.NRGBA{A: 255} })
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			pix, was := dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()], old[4*r.Dx()*(y-r.Min.Y):]
			cover := in.Pix[in.PixOffset(r.Min.X, y):]
			for i := range pix {
				a := int(cover[i|3])
				pix[i] = uint8((int(pix[i])*a + int(was[i])*(255-a) + 127) / 255)
			}
		}
	}
}

// WaveReach is how far the wave of a line of text goes, from where it is.
func WaveReach(thick float64) (top, bottom float64) {
	high := 0.5 + math.Round(3*thick+0.5)
	crest := high * math.Sqrt(3) / 6 // of 3t(1-t)(1-2t)
	return math.Floor(0.5 - crest - thick/2), math.Ceil(0.5 + crest + thick/2)
}
