package skia

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"

	xdraw "golang.org/x/image/draw"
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
	DrawImageStyled(dst, r, src, Radii{}, false)
}

// DrawImageStyled draws src into r with optional object-fit: cover center-cropping
// and anti-aliased rounded-rectangle corner clipping (radius in device pixels).
func DrawImageStyled(dst *image.NRGBA, r image.Rectangle, src image.Image, radii Radii, cover bool) {
	if dst == nil || src == nil || r.Empty() {
		return
	}
	vis := r.Intersect(dst.Bounds())
	if vis.Empty() {
		return
	}
	pic, _ := src.(*Picture)
	isOpaque := pic != nil && pic.opaque
	op, asks := src.(interface{ Opaque() bool })
	if pic != nil {
		src = pic.Image
		if c := pic.scaled(r.Size(), cover); c != nil {
			src, cover = c, false
		}
	} else if s, ok := src.(*SVG); ok {
		src = s.at(r.Size())
	} else if s, ok := src.(interface{ ForSize(image.Point) image.Image }); ok {
		isOpaque = asks && op.Opaque() // a video, whose frame would look at every pixel
		src = s.ForSize(r.Size()) // a video frame
		if src == nil {
			return
		}
	}
	sb := src.Bounds()
	if sb.Empty() {
		return
	}

	radii = radii.Fit(float64(r.Dx()), float64(r.Dy()))
	radius := radii.Max()

	if op, ok := src.(interface{ Opaque() bool }); ok && pic == nil && !isOpaque {
		isOpaque = op.Opaque()
	}

	if radius <= 0.5 {
		if sb.Dx() == r.Dx() && sb.Dy() == r.Dy() {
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
		if isOpaque {
			scale(dst.SubImage(vis).(*image.NRGBA), scaleTo(r, sb, cover), src, sb, true)
		} else {
			xdraw.BiLinear.Transform(dst.SubImage(vis).(*image.NRGBA), scaleTo(r, sb, cover), src, sb, draw.Over, nil)
		}
		return
	}

	// Render visible portion into a temporary buffer, then composite with rounded-rect mask.
	var tmp *image.NRGBA
	if sn, ok := src.(*image.NRGBA); ok && sb.Dx() == r.Dx() && sb.Dy() == r.Dy() {
		// Already the right size: a video frame.
		tmp = &image.NRGBA{Pix: sn.Pix, Stride: sn.Stride, Rect: sn.Rect.Add(r.Min.Sub(sb.Min))}
	} else {
		tmp = image.NewNRGBA(vis)
		xdraw.BiLinear.Transform(tmp, scaleTo(r, sb, cover), src, sb, draw.Src, nil)
	}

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
				cov = roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radii)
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
func roundedRectCoverage(px, py, x0, y0, x1, y1 float64, radii Radii) float64 {
	cov := 0.5 - radii.distance(px, py, x0, y0, x1, y1)
	if cov <= 0 {
		return 0
	}
	if cov >= 1 {
		return 1
	}
	return cov
}

// hypot is math.Hypot, and quick along the sides of a box.
func hypot(x, y float64) float64 {
	if x == 0 || y == 0 {
		return x + y
	}
	return math.Hypot(x, y)
}

// rowMiddle is the pixels from m0 to m1 of the row with centre py that are
// between the corners of a rounded rectangle, where roundedRectCoverage is
// cov for all.
func rowMiddle(py, x0, y0, x1, y1 float64, radii Radii) (m0, m1 int, cov float64) {
	in := radii.Max() + 1
	m0, m1 = int(math.Ceil(x0+in)), int(math.Floor(x1-in))
	return m0, max(m0, m1), min(max(0.5+min(py-y0, y1-py), 0), 1)
}

// FillRoundedRect fills a rounded rectangle with anti-aliased corners.
func FillRoundedRect(dst *image.NRGBA, x, y, w, h float64, radii Radii, c color.NRGBA) {
	if dst == nil || w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	radii = radii.Fit(w, h)
	radius := radii.Max()
	if radius <= 0.5 {
		FillRect(dst, x, y, w, h, c)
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
	rx0, ry0, rx1, ry1 := x, y, x+w, y+h
	midY0 := int(math.Ceil(ry0 + radius))
	midY1 := int(math.Floor(ry1 - radius))
	if midY0 < y0 {
		midY0 = y0
	}
	if midY1 > y1 {
		midY1 = y1
	}
	midY1 = max(midY0, midY1) // the row in the middle may belong to both halves
	if midY0 < midY1 {
		fillPixels(dst, x0, midY0, x1, midY1, c)
	}
	fillBand := func(by0, by1 int) {
		for pyi := by0; pyi < by1; pyi++ {
			py := float64(pyi) + 0.5
			row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
			m0, m1, mid := rowMiddle(py, rx0, ry0, rx1, ry1, radii)
			m0, m1 = max(m0, x0), min(m1, x1)
			for pxi := x0; pxi < x1; pxi++ {
				if pxi == m0 && m0 < m1 {
					c := c
					c.A = uint8(math.Round(float64(c.A) * mid))
					fillPixels(dst, m0, pyi, m1, pyi+1, c)
					pxi = m1 - 1
					continue
				}
				px := float64(pxi) + 0.5
				cov := roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radii)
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
func StrokeRoundedRect(dst *image.NRGBA, x, y, w, h float64, radii Radii, bw float64, c color.NRGBA) {
	StrokeBorder(dst, x, y, w, h, radii, [4]float64{bw, bw, bw, bw}, [4]color.NRGBA{c, c, c, c})
}

// holeIn is the pixels of a row, among those from x0 to x1, that lie wholly in
// the rounded box. As that has no dents, they are in one piece around its middle.
func holeIn(py float64, x0, x1 int, bx0, by0, bx1, by1 float64, radii Radii) (from, to int) {
	in := func(x int) bool { return roundedRectCoverage(float64(x)+0.5, py, bx0, by0, bx1, by1, radii) >= 1 }
	mid := int((bx0 + bx1) / 2)
	if mid < x0 || mid >= x1 || !in(mid) {
		return 0, 0
	}
	from = x0 + sort.Search(mid-x0, func(i int) bool { return in(x0 + i) })
	to = mid + sort.Search(x1-mid, func(i int) bool { return !in(mid + i) })
	return from, to
}

// StrokeBorder draws a box's border inside x, y, w, h: its top, right, bottom
// and left side each with a width, 0 for none, and a color.
func StrokeBorder(dst *image.NRGBA, x, y, w, h float64, radii Radii, bw [4]float64, cols [4]color.NRGBA) {
	if dst == nil || w <= 0 || h <= 0 || max(bw[0], bw[1], bw[2], bw[3]) <= 0 {
		return
	}
	radii = radii.Fit(w, h)
	b := dst.Bounds()
	x0 := max(b.Min.X, int(math.Floor(x)))
	y0 := max(b.Min.Y, int(math.Floor(y)))
	x1 := min(b.Max.X, int(math.Ceil(x+w)))
	y1 := min(b.Max.Y, int(math.Ceil(y+h)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	rx0, ry0, rx1, ry1 := x, y, x+w, y+h
	ix0, iy0, ix1, iy1 := x+bw[3], y+bw[0], x+w-bw[1], y+h-bw[2]
	inR := radii.inner(bw).Fit(ix1-ix0, iy1-iy0)
	hollow := ix0 < ix1 && iy0 < iy1

	// Rows between the corners have only the left and right sides.
	midY0 := max(y0, int(math.Ceil(max(ry0+max(radii[0], radii[1]), iy0))))
	midY1 := min(y1, int(math.Floor(min(ry1-max(radii[2], radii[3]), iy1))))
	if !hollow || midY0 >= midY1 {
		midY0, midY1 = y1, y1
	} else {
		if bw[3] > 0 {
			fillPixels(dst, x0, midY0, min(x1, int(math.Ceil(ix0))), midY1, cols[3])
		}
		if bw[1] > 0 {
			fillPixels(dst, max(x0, int(math.Floor(ix1))), midY0, x1, midY1, cols[1])
		}
	}
	oneColor := cols[0] == cols[1] && cols[1] == cols[2] && cols[2] == cols[3]
	sides := Border{Width: bw}
	for pyi := y0; pyi < y1; pyi++ {
		if pyi == midY0 {
			pyi = midY1
			if pyi >= y1 {
				break
			}
		}
		py := float64(pyi) + 0.5
		row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
		m0, m1, mid := rowMiddle(py, rx0, ry0, rx1, ry1, radii)
		if hollow {
			i0, i1, in := rowMiddle(py, ix0, iy0, ix1, iy1, inR)
			m0, m1, mid = max(m0, i0), min(m1, i1), mid-in
		}
		m0, m1 = max(m0, x0), min(m1, x1)
		h0, h1 := 0, 0
		if hollow {
			h0, h1 = holeIn(py, max(x0, int(ix0)), min(x1, int(math.Ceil(ix1))), ix0, iy0, ix1, iy1, inR)
		}
		for pxi := x0; pxi < x1; pxi++ {
			if pxi == h0 && h0 < h1 {
				pxi = h1 - 1
				continue
			}
			if pxi == m0 && m0 < m1 && (oneColor || mid <= 0) {
				if mid > 0 {
					c := cols[0]
					c.A = uint8(math.Round(float64(c.A) * mid))
					fillPixels(dst, m0, pyi, m1, pyi+1, c)
				}
				pxi = m1 - 1
				continue
			}
			px := float64(pxi) + 0.5
			cov := roundedRectCoverage(px, py, rx0, ry0, rx1, ry1, radii)
			if cov > 0 && hollow {
				cov -= roundedRectCoverage(px, py, ix0, iy0, ix1, iy1, inR)
			}
			if cov <= 0 {
				continue
			}
			c := cols[0]
			if !oneColor {
				c = sides.colorAt(px, py, rx0, ry0, rx1, ry1, cols)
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

// roundedRectSDF returns the signed distance from (px, py) to the rounded
// rectangle [x0, x1] x [y0, y1] with corner radius r (negative inside, positive outside).
func roundedRectSDF(px, py, x0, y0, x1, y1 float64, radii Radii) float64 {
	return radii.distance(px, py, x0, y0, x1, y1)
}

// FillBoxShadow renders one CSS box-shadow layer (outer or inset) with
// anti-aliased rounded corners and smooth SDF Gaussian falloff for blur > 0.
// under says that the box is painted opaque over it: then an outer shadow goes
// on under the pixels the box only partly covers, so nothing shows between.
func FillBoxShadow(dst *image.NRGBA, x, y, w, h float64, radii Radii, ox, oy, blur, spread float64, c color.NRGBA, inset, under bool) {
	if dst == nil || w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	if blur < 0 {
		blur = 0
	}
	radii = radii.Fit(w, h)
	radius := radii.Max()
	b := dst.Bounds()
	ex0, ey0, ex1, ey1 := x, y, x+w, y+h

	if inset {
		// Inset shadow: clipped inside the element box, darkens pixels outside the shifted inner cutout.
		x0 := max(b.Min.X, int(math.Floor(ex0)))
		y0 := max(b.Min.Y, int(math.Floor(ey0)))
		x1 := min(b.Max.X, int(math.Ceil(ex1)))
		y1 := min(b.Max.Y, int(math.Ceil(ey1)))
		if x0 >= x1 || y0 >= y1 {
			return
		}
		ix0, iy0 := ex0+ox+spread, ey0+oy+spread
		ix1, iy1 := ex1+ox-spread, ey1+oy-spread
		inR := radii.Grow(-spread).Fit(ix1-ix0, iy1-iy0)
		sigma := blur * 0.5
		var soft *blurredBox
		if sigma > 0.25 && ix0 < ix1 && iy0 < iy1 {
			soft = newBlurredBox(ix0, iy0, ix1, iy1, inR, sigma)
		}
		for pyi := y0; pyi < y1; pyi++ {
			py := float64(pyi) + 0.5
			if soft != nil {
				soft.row(py)
			}
			row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
			for pxi := x0; pxi < x1; pxi++ {
				px := float64(pxi) + 0.5
				elemCov := roundedRectCoverage(px, py, ex0, ey0, ex1, ey1, radii)
				if elemCov <= 0 {
					continue
				}
				var shCov float64
				if ix0 >= ix1 || iy0 >= iy1 {
					shCov = 1
				} else if soft != nil {
					shCov = 1 - soft.at(px)
				} else {
					shCov = min(1, max(0, 0.5+roundedRectSDF(px, py, ix0, iy0, ix1, iy1, inR)))
				}
				a := int(math.Round(float64(c.A) * elemCov * shCov))
				if a <= 0 {
					continue
				}
				off := (pxi - x0) * 4
				inv := 255 - a
				row[off] = uint8((int(c.R)*a + int(row[off])*inv) / 255)
				row[off+1] = uint8((int(c.G)*a + int(row[off+1])*inv) / 255)
				row[off+2] = uint8((int(c.B)*a + int(row[off+2])*inv) / 255)
				row[off+3] = 255
			}
		}
		return
	}

	// Outer shadow: positioned at (x+ox, y+oy), expanded by spread, blurred by blur,
	// masked outside the element's border box so semi-transparent elements stay clean.
	sx0, sy0 := ex0+ox-spread, ey0+oy-spread
	sx1, sy1 := ex1+ox+spread, ey1+oy+spread
	if sx0 >= sx1 || sy0 >= sy1 {
		return
	}
	shR := radii.Grow(spread).Fit(sx1-sx0, sy1-sy0)
	pad := math.Ceil(blur*1.5) + 1
	x0 := max(b.Min.X, int(math.Floor(sx0-pad)))
	y0 := max(b.Min.Y, int(math.Floor(sy0-pad)))
	x1 := min(b.Max.X, int(math.Ceil(sx1+pad)))
	y1 := min(b.Max.Y, int(math.Ceil(sy1+pad)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sigma := blur * 0.5
	var soft *blurredBox
	if sigma > 0.25 {
		soft = newBlurredBox(sx0, sy0, sx1, sy1, shR, sigma)
	}
	for pyi := y0; pyi < y1; pyi++ {
		py := float64(pyi) + 0.5
		row := dst.Pix[dst.PixOffset(x0, pyi):dst.PixOffset(x1, pyi)]
		// Nothing is painted where the element itself is.
		m0, m1, mid := rowMiddle(py, ex0, ey0, ex1, ey1, radii)
		if mid < 1 {
			m1 = m0
		}
		if py > ey0+radius+1 && py < ey1-radius-1 {
			m0, m1 = int(math.Ceil(ex0+1)), int(math.Floor(ex1-1))
		}
		if soft != nil {
			soft.row(py)
		}
		for pxi := x0; pxi < x1; pxi++ {
			if pxi >= m0 && pxi < m1 {
				pxi = m1 - 1
				continue
			}
			px := float64(pxi) + 0.5
			elemCov := 0.0
			if px >= ex0-1 && px <= ex1+1 && py >= ey0-1 && py <= ey1+1 {
				elemCov = roundedRectCoverage(px, py, ex0, ey0, ex1, ey1, radii)
				if elemCov >= 1 {
					continue
				}
				if under {
					elemCov = 0
				}
			}
			var shCov float64
			if soft != nil {
				shCov = soft.at(px)
			} else {
				shCov = min(1, 0.5-roundedRectSDF(px, py, sx0, sy0, sx1, sy1, shR))
			}
			if shCov <= 0.002 {
				continue
			}
			cov := shCov * (1 - elemCov)
			a := int(math.Round(float64(c.A) * cov))
			if a <= 0 {
				continue
			}
			off := (pxi - x0) * 4
			inv := 255 - a
			row[off] = uint8((int(c.R)*a + int(row[off])*inv) / 255)
			row[off+1] = uint8((int(c.G)*a + int(row[off+1])*inv) / 255)
			row[off+2] = uint8((int(c.B)*a + int(row[off+2])*inv) / 255)
			row[off+3] = 255
		}
	}
}
