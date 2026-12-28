package devtools

import (
	"image"
	"image/color"
	"math"

	skia "github.com/darianmavgo/gomium/web/raster"
)

// "Scrolling performance issues" and "Layer borders" of Rendering. Gomium paints a page as
// one picture, so the layers are those that Chromium would make of it, without its tiles.

func (o *Overlay) setHeld(on bool) {
	if o.held != on {
		o.held = on
		o.changed()
	}
}

func (o *Overlay) setLayers(on bool) {
	if o.layers != on {
		o.layers = on
		o.changed()
	}
}

// areaPaint draws on dst, the picture of the window with scale pixels in one of the page's
// and dip in one of the window's.
type areaPaint struct {
	dst        *image.NRGBA
	scale, dip float64
	fonts      *skia.Fonts
}

func (d *areaPaint) at(r image.Rectangle) image.Rectangle {
	down := func(v int) int { return int(math.Floor(float64(v) * d.scale)) }
	up := func(v int) int { return int(math.Ceil(float64(v) * d.scale)) }
	return image.Rect(down(r.Min.X), down(r.Min.Y), up(r.Max.X), up(r.Max.Y)).Add(d.dst.Rect.Min)
}

func (d *areaPaint) fill(r, within image.Rectangle, c color.NRGBA) {
	if r = r.Intersect(within).Intersect(d.dst.Rect); !r.Empty() {
		skia.FillRect(d.dst, float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy()), c)
	}
}

// line draws the edge of r, with half of its width on either side.
func (d *areaPaint) line(r, within image.Rectangle, width float64, c color.NRGBA) {
	half := max(1, int(math.Round(width*d.dip/2)))
	in, out := r.Inset(half), r.Inset(-half)
	if in.Empty() {
		d.fill(out, within, c)
		return
	}
	d.fill(image.Rect(out.Min.X, out.Min.Y, out.Max.X, in.Min.Y), within, c)
	d.fill(image.Rect(out.Min.X, in.Max.Y, out.Max.X, out.Max.Y), within, c)
	d.fill(image.Rect(out.Min.X, in.Min.Y, in.Min.X, in.Max.Y), within, c)
	d.fill(image.Rect(in.Max.X, in.Min.Y, out.Max.X, in.Max.Y), within, c)
}

func (d *areaPaint) label(r image.Rectangle, text string, back color.NRGBA) {
	if r = r.Intersect(d.dst.Rect); r.Empty() {
		return
	}
	const size, pad = 12, 3
	if d.fonts == nil {
		d.fonts = skia.NewFonts()
	}
	face := d.fonts.Face("Arial", size*d.dip, 400, false)
	x, y := float64(r.Min.X), float64(r.Min.Y)
	to := d.dst.SubImage(r).(*image.NRGBA)
	skia.FillRect(to, x, y, face.Measure(text)+2*pad*d.dip, (size+2*pad)*d.dip, back)
	skia.DrawText(to, face, text, x+pad*d.dip, y+(size*0.8+pad)*d.dip, color.NRGBA{50, 50, 50, 255})
}

// drawAreas is for before the overlay's page draws.
func (o *Overlay) drawAreas(dst *image.NRGBA, scale, zoom float64) {
	p := o.s.Page()
	if p == nil || !o.held && !o.layers {
		return
	}
	d := &areaPaint{dst: dst, scale: scale * zoom, dip: scale}
	if o.layers {
		green := color.NRGBA{0, 128, 32, 128}
		faint := green
		faint.A = 38
		for _, l := range p.LayerAreas() {
			r, within := d.at(l.Rectangle), d.at(l.Within)
			if d.line(r, within, 2, green); !l.Opaque {
				continue
			}
			if in := r.Inset(int(math.Round(3 * d.dip))); !in.Empty() { // a wider and fainter line inside
				d.line(in, within, 6, faint)
			}
		}
	}
	if o.held {
		for _, a := range p.HeldAreas() {
			c, text := color.NRGBA{239, 229, 60, 255}, "touch event listener: "+a.May
			if a.Wheel {
				c, text = color.NRGBA{189, 209, 57, 255}, "mousewheel event listener"
			}
			r, light := d.at(a.Rectangle), c
			light.A = 30
			d.fill(r, dst.Rect, light)
			d.line(r, dst.Rect, 2, c)
			d.label(r, text, c)
		}
	}
}
