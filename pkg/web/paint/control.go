package paint

import (
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// control draws what the browser itself puts in a form field: the arrow of a
// drop-down, check boxes and radio buttons.
func (p painter) control(b *layout.Box) {
	if b.Node == nil || b.Style == nil || b.Style.Appearance == "none" {
		return
	}
	y := b.Y + p.offY
	if layout.IsMenu(b.Node) {
		x, y := b.X+b.W-b.BorderW[1]-9, y+b.H/2
		p.strokes(p.applyOpacity(b.Style.Color), 2, [][2]float64{{x - 4, y - 2}, {x, y + 2}, {x + 4, y - 2}})
		return
	}
	if b.Node.Tag != "input" {
		return
	}
	radio := false
	switch strings.ToLower(strings.TrimSpace(b.Node.Get("type"))) {
	case "checkbox":
	case "radio":
		radio = true
	default:
		return
	}
	edge := color.NRGBA{118, 118, 118, 255}
	accent, white := color.NRGBA{0, 117, 255, 255}, color.NRGBA{255, 255, 255, 255}
	if b.Node.HasAttr("disabled") {
		edge.A, accent = 0x4d, color.NRGBA{118, 118, 118, 0x4d}
	}
	edge, accent, white = p.applyOpacity(edge), p.applyOpacity(accent), p.applyOpacity(white)
	size := math.Min(b.W, b.H)
	x := b.X + (b.W-size)/2
	top := b.Y + (b.H-size)/2
	rad := skia.Round(2)
	if radio {
		rad = skia.Round(size / 2)
	}
	on := b.Node.HasAttr("checked")
	switch {
	case radio && on:
		p.roundedRect(x, top, size, size, rad, accent)
		p.roundedRect(x+1, top+1, size-2, size-2, skia.Round(size/2-1), white)
		in := size * 0.23
		p.roundedRect(x+in, top+in, size-2*in, size-2*in, skia.Round(size/2-in), accent)
	case on:
		p.roundedRect(x, top, size, size, rad, accent)
		k := size / 13
		at := func(dx, dy float64) [2]float64 { return [2]float64{x + dx*k, top + p.offY + dy*k} }
		p.strokes(white, 2*k, [][2]float64{at(3, 6.8), at(5.3, 9.2), at(10, 3.8)})
	default:
		p.roundedRect(x, top, size, size, rad, edge)
		p.roundedRect(x+1, top+1, size-2, size-2, rad.Grow(-1), white)
	}
}

// strokes draws lines of width w between points of the viewport.
func (p painter) strokes(c color.NRGBA, w float64, pts [][2]float64) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i := range pts {
		pts[i][0] *= p.s
		pts[i][1] *= p.s
		x0, x1 = min(x0, pts[i][0]), max(x1, pts[i][0])
		y0, y1 = min(y0, pts[i][1]), max(y1, pts[i][1])
	}
	half := w * p.s / 2
	r := p.dst.Bounds()
	for y := max(r.Min.Y, int(y0-half-1)); y < min(r.Max.Y, int(y1+half+2)); y++ {
		for x := max(r.Min.X, int(x0-half-1)); x < min(r.Max.X, int(x1+half+2)); x++ {
			d := math.Inf(1)
			for i := 1; i < len(pts); i++ {
				d = min(d, segmentDistance(float64(x)+0.5, float64(y)+0.5, pts[i-1], pts[i]))
			}
			if cover := min(1, half+0.5-d); cover > 0 {
				px := c
				px.A = uint8(float64(c.A)*cover + 0.5)
				skia.FillRect(p.dst, float64(x), float64(y), 1, 1, px)
			}
		}
	}
}

func segmentDistance(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = max(0, min(1, ((x-a[0])*dx+(y-a[1])*dy)/l))
	}
	return math.Hypot(x-a[0]-t*dx, y-a[1]-t*dy)
}

// ownBorder is the border color of fields and buttons without one from the page.
var ownBorder = color.NRGBA{R: 118, G: 118, B: 118, A: 255}

// plainField reports whether b is a text field or button whose border is the
// browser's own, which it draws as a thin line.
func plainField(b *layout.Box, cols [4]color.NRGBA) bool {
	if b.Node == nil || b.Node.Tag != "input" && b.Node.Tag != "button" || b.Style.Appearance == "none" || b.BorderW != [4]float64{2, 2, 2, 2} {
		return false
	}
	c := cols[0]
	c.A = 255 // less for one that is disabled
	return c == ownBorder && cols == [4]color.NRGBA{cols[0], cols[0], cols[0], cols[0]}
}

// isButton reports whether b is a button, of either element.
func isButton(b *layout.Box) bool {
	if b.Node == nil {
		return false
	}
	switch strings.ToLower(b.Node.Get("type")) {
	case "button", "submit", "reset":
		return b.Node.Tag == "input" || b.Node.Tag == "button"
	}
	return b.Node.Tag == "button"
}

// restyled reports whether the page gave b, which has the browser's border,
// another background or corners. Chrome then draws the border as a raised or
// sunken one.
func restyled(b *layout.Box) bool {
	if b.Style.UsedDarkScheme || b.Node.HasAttr("disabled") {
		return false
	}
	own := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if isButton(b) {
		own = color.NRGBA{R: 239, G: 239, B: 239, A: 255}
	}
	return !b.Style.HasBG || b.Style.Background != own || b.Style.BackgroundImage != "" || styleRadii(b.Style, b.W, b.H).Max() > 0
}
