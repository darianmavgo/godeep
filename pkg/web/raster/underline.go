package skia

import (
	"image"
	"image/color"
	"math"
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
// down, in one of the styles of text-decoration. Dots and dashes are around
// the same middle as in Chromium, and may be less than whole pixels.
func DrawLine(dst *image.NRGBA, x0, x1, y, thick float64, style string, c color.NRGBA) {
	switch style {
	case "double":
		FillRect(dst, x0, y, x1-x0, thick, c)
		FillRect(dst, x0, y+2*thick, x1-x0, thick, c)
	case "dotted", "dashed":
		drawDashes(dst, math.Floor(x0), math.Floor(x1), y, thick, style, c)
	case "wavy":
		high, long := 1.6*thick, 8.5*thick
		for x := max(int(math.Round(x0)), dst.Rect.Min.X); x < min(int(math.Round(x1)), dst.Rect.Max.X); x++ {
			mid := y + thick/2 + high*math.Sin(2*math.Pi*(float64(x)+0.5-x0)/long)
			from, to := mid-0.6*thick, mid+0.6*thick
			for py := int(math.Floor(from)); float64(py) < to; py++ {
				if !(image.Point{X: x, Y: py}).In(dst.Rect) {
					continue
				}
				px := c
				px.A = uint8(float64(c.A) * (min(to, float64(py+1)) - max(from, float64(py))))
				blendPixel(dst, x, py, px)
			}
		}
	default:
		FillRect(dst, x0, y, x1-x0, thick, c)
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

// ClipPolygon keeps what is painted next inside a polygon: the function it
// returns puts back what lies outside of it.
func ClipPolygon(dst *image.NRGBA, points [][2]float64) (restore func()) {
	r := dst.Rect
	old := make([]byte, 0, 4*r.Dx()*r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		old = append(old, dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()]...)
	}
	return func() {
		in := image.NewNRGBA(r)
		fillPolygons(in, [][][2]float64{points}, color.NRGBA{A: 255})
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
