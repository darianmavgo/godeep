package wm

import (
	"image"
	"image/color"
	"math"

	"godeep/kernel/gpu"
)

// Rounded outlines are anti-aliased: a row of one is a solid span, and the
// few pixels at each end that the quarter circle only partly covers are
// blended over what is there. Everything inside a clip is always painted
// from the desktop up, so blending twice can't happen.

// cornerDY is how far row y's middle is above or below the centers of
// frame's corner circles; 0: a row through the straight sides.
func cornerDY(frame image.Rectangle, rad, y int) float64 {
	yc := float64(y) + 0.5
	return max(0, float64(frame.Min.Y+rad)-yc, yc-float64(frame.Max.Y-rad))
}

func fitRadius(frame image.Rectangle, rad int) int {
	return max(0, min(rad, min(frame.Dx(), frame.Dy())/2))
}

// roundSpan is the inclusive-exclusive x range of frame's row y that lies
// wholly inside its rounded outline. rad 0, and rows through the middle,
// span the whole width.
func roundSpan(frame image.Rectangle, rad, y int) (int, int) {
	rad = fitRadius(frame, rad)
	if rad == 0 || y < frame.Min.Y || y >= frame.Max.Y {
		return frame.Min.X, frame.Max.X
	}
	dy := cornerDY(frame, rad, y)
	if dy == 0 {
		return frame.Min.X, frame.Max.X
	}
	half := 0.0
	if in := float64(rad) - 0.5; dy < in {
		half = math.Sqrt(in*in - dy*dy)
	}
	inset := min(rad, max(0, int(math.Ceil(float64(rad)-half-0.5))))
	return frame.Min.X + inset, frame.Max.X - inset
}

// roundCover is how much of pixel x, y the rounded outline covers, 0 to 255.
func roundCover(frame image.Rectangle, rad, x, y int) uint32 {
	rad = fitRadius(frame, rad)
	xc := float64(x) + 0.5
	dx := max(0, float64(frame.Min.X+rad)-xc, xc-float64(frame.Max.X-rad))
	dy := cornerDY(frame, rad, y)
	if dx == 0 || dy == 0 {
		return 255
	}
	return uint32(255*min(1, max(0, float64(rad)+0.5-math.Sqrt(dx*dx+dy*dy))) + 0.5)
}

// paintRounded paints r inside frame's rounded outline: solid draws pixels
// x0 to x1 of row y, at is the color of one pixel at the edge.
func (m *Manager) paintRounded(r, frame image.Rectangle, rad int, solid func(row []byte, x0, x1, y int), at func(x, y int) (b, g, rd byte)) {
	r = r.Intersect(frame)
	if r.Empty() {
		return
	}
	pix, stride := m.screen.Pix(), m.screen.Stride()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pix[y*stride:]
		s0, s1 := roundSpan(frame, rad, y)
		x0, x1 := max(s0, r.Min.X), min(s1, r.Max.X)
		if x0 < x1 {
			solid(row[4*x0:4*x1], x0, x1, y)
		}
		edge := func(from, to int) {
			for x := from; x < to; x++ {
				a := roundCover(frame, rad, x, y)
				if a == 0 {
					continue
				}
				b, g, rd := at(x, y)
				p := row[4*x : 4*x+4]
				p[0], p[1], p[2], p[3] = over(b, p[0], a), over(g, p[1], a), over(rd, p[2], a), 0xff
			}
		}
		edge(r.Min.X, min(s0, r.Max.X))
		edge(max(s1, r.Min.X), r.Max.X)
	}
}

func over(c, under byte, a uint32) byte {
	return byte((uint32(c)*a + uint32(under)*(255-a) + 127) / 255)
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
	m.paintRounded(r, frame, rad, func(row []byte, _, _, _ int) {
		for i := 0; i < len(row); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = c.B, c.G, c.R, 0xff
		}
	}, func(int, int) (byte, byte, byte) { return c.B, c.G, c.R })
}

// fillGradientRounded paints frame's rounded outline with a horizontal blend.
func (m *Manager) fillGradientRounded(frame, clip image.Rectangle, c1, c2 color.RGBA, rad int) {
	r := frame.Intersect(clip)
	if r.Empty() {
		return
	}
	colors := gradientRow(frame, r.Min.X, r.Max.X, c1, c2)
	m.paintRounded(r, frame, rad, func(row []byte, x0, x1, _ int) {
		copy(row, colors[4*(x0-r.Min.X):4*(x1-r.Min.X)])
	}, func(x, _ int) (byte, byte, byte) {
		p := colors[4*(x-r.Min.X):]
		return p[0], p[1], p[2]
	})
}
