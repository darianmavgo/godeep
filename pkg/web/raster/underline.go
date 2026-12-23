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
// down, in one of the styles of text-decoration.
func DrawLine(dst *image.NRGBA, x0, x1, y, thick float64, style string, c color.NRGBA) {
	switch style {
	case "double":
		FillRect(dst, x0, y, x1-x0, thick, c)
		FillRect(dst, x0, y+2*thick, x1-x0, thick, c)
	case "dotted", "dashed":
		on, off := thick, thick
		if style == "dashed" {
			on, off = 3*thick, 2*thick
		}
		if n := math.Round((x1 - x0 - on) / (on + off)); n >= 1 { // it ends with a whole one
			off = (x1-x0-on)/n - on
		}
		for x := x0; x < x1-0.01; x += on + off {
			w := min(on, x1-x)
			if style == "dotted" && thick >= 3 {
				FillRoundedRect(dst, x, y, w, thick, Round(thick/2), c)
			} else {
				FillRect(dst, x, y, w, thick, c)
			}
		}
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
