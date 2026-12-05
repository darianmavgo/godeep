package wm

import (
	"image"
	"image/color"
	"math"

	"godeep/kernel/gpu"
)

// roundSpan is the inclusive-exclusive x range of frame's row y that lies
// inside its rounded outline. rad 0, and rows through the middle, span the
// whole width. Pixels in the corner quarters outside the quarter-circle
// are left out.
func roundSpan(frame image.Rectangle, rad, y int) (int, int) {
	if rad <= 0 || frame.Empty() || y < frame.Min.Y || y >= frame.Max.Y {
		return frame.Min.X, frame.Max.X
	}
	rad = min(rad, min(frame.Dx(), frame.Dy())/2)
	cyTop := float64(frame.Min.Y + rad)
	cyBot := float64(frame.Max.Y - rad)
	yc := float64(y) + 0.5
	var dy float64
	switch {
	case yc < cyTop:
		dy = cyTop - yc
	case yc > cyBot:
		dy = yc - cyBot
	default:
		return frame.Min.X, frame.Max.X
	}
	rf := float64(rad)
	if dy >= rf {
		return frame.Min.X, frame.Min.X
	}
	half := math.Sqrt(rf*rf - dy*dy)
	x0 := int(math.Ceil(float64(frame.Min.X+rad) - half - 0.5))
	x1 := int(math.Floor(float64(frame.Max.X-rad)+half-0.5)) + 1
	if x0 < frame.Min.X {
		x0 = frame.Min.X
	}
	if x1 > frame.Max.X {
		x1 = frame.Max.X
	}
	return x0, x1
}

// fillRounded paints dst where it also lies inside frame's rounded outline.
func (m *Manager) fillRounded(dst, frame, clip image.Rectangle, rad int, c color.RGBA) {
	r := dst.Intersect(frame).Intersect(clip)
	if r.Empty() {
		return
	}
	if rad <= 0 {
		gpu.Fill(m.screen, r, c)
		return
	}
	pix, stride := m.screen.Pix(), m.screen.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		x0, x1 := roundSpan(frame, rad, y)
		x0 = max(x0, r.Min.X)
		x1 = min(x1, r.Max.X)
		if x0 >= x1 {
			continue
		}
		row := pix[y*stride:]
		for x := x0; x < x1; x++ {
			p := row[4*x:]
			p[0], p[1], p[2], p[3] = c.B, c.G, c.R, 0xff
		}
	}
}

// fillGradientRounded paints frame's rounded outline with a horizontal blend.
func (m *Manager) fillGradientRounded(frame, clip image.Rectangle, c1, c2 color.RGBA, rad int) {
	r := frame.Intersect(clip)
	if r.Empty() {
		return
	}
	w := max(1, frame.Dx()-1)
	pix, stride := m.screen.Pix(), m.screen.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		x0, x1 := r.Min.X, r.Max.X
		if rad > 0 {
			sx0, sx1 := roundSpan(frame, rad, y)
			x0 = max(x0, sx0)
			x1 = min(x1, sx1)
		}
		row := pix[y*stride:]
		for x := x0; x < x1; x++ {
			t := float64(x-frame.Min.X) / float64(w)
			c := mix(c1, c2, t)
			p := row[4*x:]
			p[0], p[1], p[2], p[3] = c.B, c.G, c.R, 0xff
		}
	}
}
