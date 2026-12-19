package skia

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"
)

// Fill paints r with c. Opaque colors replace pixels; others are blended.
func Fill(dst *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	if dst == nil || c.A == 0 {
		return
	}
	r = r.Intersect(dst.Bounds())
	fillPixels(dst, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, c)
}

// FillRect paints an axis-aligned rectangle in CSS pixel coordinates.
func FillRect(dst *image.NRGBA, x, y, w, h float64, c color.NRGBA) {
	if dst == nil || w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	fillPixels(dst, int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+h)), c)
}

func fillPixels(dst *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	b := dst.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x0 >= x1 || y0 >= y1 {
		return
	}
	if c.A == 255 {
		firstOff := dst.PixOffset(x0, y0)
		rowLen := (x1 - x0) * 4
		first := dst.Pix[firstOff : firstOff+rowLen]
		for i := 0; i < len(first); i += 4 {
			first[i] = c.R
			first[i+1] = c.G
			first[i+2] = c.B
			first[i+3] = 255
		}
		for y := y0 + 1; y < y1; y++ {
			off := dst.PixOffset(x0, y)
			copy(dst.Pix[off:off+rowLen], first)
		}
		return
	}
	a := int(c.A)
	inv := 255 - a
	ra, ga, ba := int(c.R)*a, int(c.G)*a, int(c.B)*a
	for y := y0; y < y1; y++ {
		row := dst.Pix[dst.PixOffset(x0, y):dst.PixOffset(x1, y)]
		for i := 0; i < len(row); i += 4 {
			row[i] = uint8((ra + int(row[i])*inv) / 255)
			row[i+1] = uint8((ga + int(row[i+1])*inv) / 255)
			row[i+2] = uint8((ba + int(row[i+2])*inv) / 255)
			row[i+3] = 255
		}
	}
}

// DrawImage scales src into r (destination coordinates; dst may be any
// sub-rectangle of the page, such as the visible viewport). Equal sizes are
// copied so canvas pixels stay exact; other sizes use bilinear filtering from
// golang.org/x/image/draw. A partly visible image is scaled as a whole and
// then clipped, so it is not squashed into the visible part.
func DrawImage(dst *image.NRGBA, r image.Rectangle, src image.Image) {
	DrawImageStyled(dst, r, src, 0, false)
}

// DrawImageStyled draws src into r with optional object-fit: cover center-cropping
// and anti-aliased rounded-rectangle corner clipping (radius in device pixels).
func DrawImageStyled(dst *image.NRGBA, r image.Rectangle, src image.Image, radius float64, cover bool) {
	if dst == nil || src == nil || r.Empty() {
		return
	}
	vis := r.Intersect(dst.Bounds())
	if vis.Empty() {
		return
	}
	sb := src.Bounds()
	if sb.Empty() {
		return
	}

	// Compute source sub-rect (center-cropped when cover is true).
	sx0, sy0 := float64(sb.Min.X), float64(sb.Min.Y)
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	if cover && r.Dx() > 0 && r.Dy() > 0 && sw > 0 && sh > 0 {
		dstAspect := float64(r.Dx()) / float64(r.Dy())
		srcAspect := sw / sh
		if srcAspect > dstAspect {
			newW := sh * dstAspect
			sx0 += (sw - newW) / 2
			sw = newW
		} else if srcAspect < dstAspect {
			newH := sw / dstAspect
			sy0 += (sh - newH) / 2
			sh = newH
		}
	}

	maxR := math.Min(float64(r.Dx()), float64(r.Dy())) / 2
	if radius > maxR {
		radius = maxR
	}

	isOpaque := false
	if op, ok := src.(interface{ Opaque() bool }); ok {
		isOpaque = op.Opaque()
	}

	if radius <= 0.5 {
		if !cover && sb.Dx() == r.Dx() && sb.Dy() == r.Dy() {
			sp := sb.Min.Add(vis.Min.Sub(r.Min))
			if isOpaque {
				if sn, ok := src.(*image.NRGBA); ok {
					for y := 0; y < vis.Dy(); y++ {
						copy(dst.Pix[dst.PixOffset(vis.Min.X, vis.Min.Y+y):dst.PixOffset(vis.Max.X, vis.Min.Y+y)],
							sn.Pix[sn.PixOffset(sp.X, sp.Y+y):sn.PixOffset(sp.X+vis.Dx(), sp.Y+y)])
					}
					return
				}
				draw.Draw(dst, vis, src, sp, draw.Src)
				return
			}
			draw.Draw(dst, vis, src, sp, draw.Over)
			return
		}
		scaleX := float64(r.Dx()) / sw
		scaleY := float64(r.Dy()) / sh
		s2d := f64.Aff3{
			scaleX, 0, float64(r.Min.X) - sx0*scaleX,
			0, scaleY, float64(r.Min.Y) - sy0*scaleY,
		}
		op := draw.Over
		if isOpaque {
			op = draw.Src
		}
		xdraw.BiLinear.Transform(dst.SubImage(vis).(*image.NRGBA), s2d, src, sb, op, nil)
		return
	}

	// Render visible portion into a temporary buffer, then composite with rounded-rect mask.
	tmp := image.NewNRGBA(vis)
	scaleX := float64(r.Dx()) / sw
	scaleY := float64(r.Dy()) / sh
	s2d := f64.Aff3{
		scaleX, 0, float64(r.Min.X) - sx0*scaleX,
		0, scaleY, float64(r.Min.Y) - sy0*scaleY,
	}
	xdraw.BiLinear.Transform(tmp, s2d, src, sb, draw.Src, nil)

	rx0, ry0 := float64(r.Min.X), float64(r.Min.Y)
	rx1, ry1 := float64(r.Max.X), float64(r.Max.Y)
	midY0 := int(math.Ceil(ry0 + radius))
	midY1 := int(math.Floor(ry1 - radius))

	for y := vis.Min.Y; y < vis.Max.Y; y++ {
		dstRow := dst.Pix[dst.PixOffset(vis.Min.X, y):dst.PixOffset(vis.Max.X, y)]
		srcRow := tmp.Pix[tmp.PixOffset(vis.Min.X, y):tmp.PixOffset(vis.Max.X, y)]
		if y >= midY0 && y < midY1 && isOpaque {
			copy(dstRow, srcRow)
			continue
		}
		py := float64(y) + 0.5
		inMidY := y >= midY0 && y < midY1
		for x := vis.Min.X; x < vis.Max.X; x++ {
			off := (x - vis.Min.X) * 4
			sa := srcRow[off+3]
			if sa == 0 {
				continue
			}
			px := float64(x) + 0.5
			var cov float64
			if inMidY || (px >= rx0+radius && px <= rx1-radius) {
				cov = 1
			} else {
				cov = roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radius)
				if cov <= 0 {
					continue
				}
			}
			if cov >= 1 && sa == 255 {
				dstRow[off] = srcRow[off]
				dstRow[off+1] = srcRow[off+1]
				dstRow[off+2] = srcRow[off+2]
				dstRow[off+3] = 255
				continue
			}
			a := int(math.Round(float64(sa) * cov))
			inv := 255 - a
			dstRow[off] = uint8((int(srcRow[off])*a + int(dstRow[off])*inv) / 255)
			dstRow[off+1] = uint8((int(srcRow[off+1])*a + int(dstRow[off+1])*inv) / 255)
			dstRow[off+2] = uint8((int(srcRow[off+2])*a + int(dstRow[off+2])*inv) / 255)
			dstRow[off+3] = 255
		}
	}
}

// roundedRectCoverage returns anti-aliased coverage in [0, 1] for pixel center (px, py)
// inside rounded rectangle [x0, x1] x [y0, y1] with corner radius r.
func roundedRectCoverage(px, py, x0, y0, x1, y1, r float64) float64 {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hx := (x1-x0)*0.5 - r
	hy := (y1-y0)*0.5 - r
	if hx < 0 {
		hx = 0
	}
	if hy < 0 {
		hy = 0
	}
	qx := math.Abs(px-cx) - hx
	qy := math.Abs(py-cy) - hy
	outX := math.Max(qx, 0)
	outY := math.Max(qy, 0)
	sd := math.Hypot(outX, outY) + math.Min(math.Max(qx, qy), 0) - r
	cov := 0.5 - sd
	if cov <= 0 {
		return 0
	}
	if cov >= 1 {
		return 1
	}
	return cov
}

// FillRoundedRect fills a rounded rectangle with anti-aliased corners.
func FillRoundedRect(dst *image.NRGBA, x, y, w, h, radius float64, c color.NRGBA) {
	if dst == nil || w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	if radius <= 0.5 {
		FillRect(dst, x, y, w, h, c)
		return
	}
	maxR := math.Min(w, h) * 0.5
	if radius > maxR {
		radius = maxR
	}
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(x)))
	y0 := max(b.Min.Y, int(math.Floor(y)))
	x1 := min(b.Max.X, int(math.Ceil(x+w)))
	y1 := min(b.Max.Y, int(math.Ceil(y+h)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	rx0, ry0, rx1, ry1 := x, y, x+w, y+h
	midY0 := int(math.Ceil(ry0 + radius))
	midY1 := int(math.Floor(ry1 - radius))
	if midY0 < y0 {
		midY0 = y0
	}
	if midY1 > y1 {
		midY1 = y1
	}
	if midY0 < midY1 {
		fillPixels(dst, x0, midY0, x1, midY1, c)
	}
	fillBand := func(by0, by1 int) {
		for pyi := by0; pyi < by1; pyi++ {
			py := float64(pyi) + 0.5
			row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
			for pxi := x0; pxi < x1; pxi++ {
				px := float64(pxi) + 0.5
				cov := roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radius)
				if cov <= 0 {
					continue
				}
				off := (pxi - x0) * 4
				a := int(math.Round(float64(c.A) * cov))
				if a >= 255 {
					row[off] = c.R
					row[off+1] = c.G
					row[off+2] = c.B
					row[off+3] = 255
				} else if a > 0 {
					inv := 255 - a
					row[off] = uint8((int(c.R)*a + int(row[off])*inv) / 255)
					row[off+1] = uint8((int(c.G)*a + int(row[off+1])*inv) / 255)
					row[off+2] = uint8((int(c.B)*a + int(row[off+2])*inv) / 255)
					row[off+3] = 255
				}
			}
		}
	}
	if y0 < midY0 {
		fillBand(y0, min(y1, midY0))
	}
	if midY1 < y1 {
		fillBand(max(y0, midY1), y1)
	}
}

// StrokeRoundedRect draws an anti-aliased rounded rectangle border ring of thickness bw.
func StrokeRoundedRect(dst *image.NRGBA, x, y, w, h, radius, bw float64, c color.NRGBA) {
	if dst == nil || w <= 0 || h <= 0 || bw <= 0 || c.A == 0 {
		return
	}
	maxR := math.Min(w, h) * 0.5
	if radius > maxR {
		radius = maxR
	}
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(x)))
	y0 := max(b.Min.Y, int(math.Floor(y)))
	x1 := min(b.Max.X, int(math.Ceil(x+w)))
	y1 := min(b.Max.Y, int(math.Ceil(y+h)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	rx0, ry0, rx1, ry1 := x, y, x+w, y+h
	ix0, iy0, ix1, iy1 := x+bw, y+bw, x+w-bw, y+h-bw
	inR := math.Max(0, radius-bw)
	midY0 := max(y0, int(math.Ceil(ry0+radius)))
	midY1 := min(y1, int(math.Floor(ry1-radius)))

	// Straight left & right vertical segments in the middle band.
	if midY0 < midY1 {
		fillPixels(dst, x0, midY0, min(x1, int(math.Ceil(ix0))), midY1, c)
		fillPixels(dst, max(x0, int(math.Floor(ix1))), midY0, x1, midY1, c)
	}
	strokeBand := func(by0, by1 int) {
		for pyi := by0; pyi < by1; pyi++ {
			py := float64(pyi) + 0.5
			row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
			for pxi := x0; pxi < x1; pxi++ {
				px := float64(pxi) + 0.5
				outer := roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radius)
				if outer <= 0 {
					continue
				}
				inner := 0.0
				if ix0 < ix1 && iy0 < iy1 {
					inner = roundedRectCoverage(px, py, ix0, iy0, ix1, iy1, inR)
				}
				cov := outer - inner
				if cov <= 0 {
					continue
				}
				off := (pxi - x0) * 4
				a := int(math.Round(float64(c.A) * cov))
				if a >= 255 {
					row[off] = c.R
					row[off+1] = c.G
					row[off+2] = c.B
					row[off+3] = 255
				} else if a > 0 {
					inv := 255 - a
					row[off] = uint8((int(c.R)*a + int(row[off])*inv) / 255)
					row[off+1] = uint8((int(c.G)*a + int(row[off+1])*inv) / 255)
					row[off+2] = uint8((int(c.B)*a + int(row[off+2])*inv) / 255)
					row[off+3] = 255
				}
			}
		}
	}
	if y0 < midY0 {
		strokeBand(y0, min(y1, midY0))
	}
	if midY1 < y1 {
		strokeBand(max(y0, midY1), y1)
	}
}

// FillRadialGradient blends an elliptical radial gradient over [x, x+w] x [y, y+h].
func FillRadialGradient(dst *image.NRGBA, x, y, w, h, cxFrac, cyFrac, rxFrac, ryFrac float64, startCol, endCol color.NRGBA, endStop float64) {
	if dst == nil || w <= 0 || h <= 0 || (startCol.A == 0 && endCol.A == 0) {
		return
	}
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(x)))
	y0 := max(b.Min.Y, int(math.Floor(y)))
	x1 := min(b.Max.X, int(math.Ceil(x+w)))
	y1 := min(b.Max.Y, int(math.Ceil(y+h)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	cx := x + w*cxFrac
	cy := y + h*cyFrac
	rx := w * rxFrac
	ry := h * ryFrac
	if rx <= 0 {
		rx = 1
	}
	if ry <= 0 {
		ry = 1
	}
	if endStop <= 0 {
		endStop = 1
	}
	invRx := 1.0 / (rx * endStop)
	invRy := 1.0 / (ry * endStop)
	sr, sg, sb, sa := float64(startCol.R), float64(startCol.G), float64(startCol.B), float64(startCol.A)
	er, eg, eb, ea := float64(endCol.R), float64(endCol.G), float64(endCol.B), float64(endCol.A)
	if endCol.A == 0 {
		er, eg, eb = sr, sg, sb // premultiplied fade to transparent without dark fringes
	}
	for pyi := y0; pyi < y1; pyi++ {
		dy := (float64(pyi) + 0.5 - cy) * invRy
		dy2 := dy * dy
		row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
		for pxi := x0; pxi < x1; pxi++ {
			dx := (float64(pxi) + 0.5 - cx) * invRx
			d2 := dx*dx + dy2
			if d2 >= 1.0 && endCol.A == 0 {
				continue
			}
			t := math.Sqrt(d2)
			if t > 1 {
				t = 1
			}
			u := 1 - t
			a := int(math.Round(sa*u + ea*t))
			if a <= 0 {
				continue
			}
			r := int(math.Round(sr*u + er*t))
			g := int(math.Round(sg*u + eg*t))
			bl := int(math.Round(sb*u + eb*t))
			off := (pxi - x0) * 4
			inv := 255 - a
			row[off] = uint8((r*a + int(row[off])*inv) / 255)
			row[off+1] = uint8((g*a + int(row[off+1])*inv) / 255)
			row[off+2] = uint8((bl*a + int(row[off+2])*inv) / 255)
			row[off+3] = 255
		}
	}
}

// DrawText draws s with its baseline at (x, baseline), matching GoFar's
// glyph loop in engine/fonts.go (x/image/font masks, no hinting).
func DrawText(dst *image.NRGBA, face *Face, s string, x, baseline float64, col color.NRGBA) {
	if dst == nil || face == nil || face.Face == nil || s == "" || col.A == 0 {
		return
	}
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: face.Face,
		Dot: fixed.Point26_6{
			X: fixed.Int26_6(math.Round(x * 64)),
			Y: fixed.Int26_6(math.Round(baseline * 64)),
		},
	}
	d.DrawString(s)
}
