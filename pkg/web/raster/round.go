package skia

import (
	"image"
	"math"
)

// Radii are the radii of a box's corners: top left, top right, bottom right
// and bottom left.
type Radii [4]float64

// Round gives every corner the radius r.
func Round(r float64) Radii { return Radii{r, r, r, r} }

// Max is the largest radius.
func (r Radii) Max() float64 { return max(r[0], r[1], r[2], r[3]) }

// Scale multiplies the radii by s.
func (r Radii) Scale(s float64) Radii {
	for i := range r {
		r[i] *= s
	}
	return r
}

// Grow adds d to the radii. A square corner stays square.
func (r Radii) Grow(d float64) Radii {
	for i := range r {
		if r[i] > 0 {
			r[i] = max(0, r[i]+d)
		}
	}
	return r
}

// Union takes the larger radius at each corner.
func (r Radii) Union(o Radii) Radii {
	for i := range r {
		r[i] = max(r[i], o[i])
	}
	return r
}

// Fit scales radii down together until those of each side of a w by h box
// fit in it (CSS Backgrounds 5.5).
func (r Radii) Fit(w, h float64) Radii {
	f := 1.0
	for i := range r {
		r[i] = max(r[i], 0)
	}
	for i, side := range [4]float64{w, h, w, h} {
		if sum := r[i] + r[(i+1)%4]; sum > side && sum > 0 {
			f = min(f, max(side, 0)/sum)
		}
	}
	return r.Scale(f)
}

// distance is how far a point is outside the box with round corners, less
// than zero inside.
func (r Radii) distance(px, py, x0, y0, x1, y1 float64) float64 {
	switch {
	case px < x0+r[0] && py < y0+r[0]:
		return hypot(px-x0-r[0], py-y0-r[0]) - r[0]
	case px > x1-r[1] && py < y0+r[1]:
		return hypot(px-x1+r[1], py-y0-r[1]) - r[1]
	case px > x1-r[2] && py > y1-r[2]:
		return hypot(px-x1+r[2], py-y1+r[2]) - r[2]
	case px < x0+r[3] && py > y1-r[3]:
		return hypot(px-x0-r[3], py-y1+r[3]) - r[3]
	}
	dx, dy := max(x0-px, px-x1), max(y0-py, py-y1)
	return hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0)
}

// inner are the radii inside borders of these widths: top, right, bottom,
// left.
func (r Radii) inner(bw [4]float64) Radii {
	for i := range r {
		// Corner i lies between side i and the one before it.
		r[i] = math.Max(0, r[i]-max(bw[i], bw[(i+3)%4]))
	}
	return r
}

// ClipCorners keeps what is painted next inside a box with round corners: it
// saves the pixels at the corners, and the function it returns puts back what
// lies outside them. A nil function has nothing to put back.
func ClipCorners(dst *image.NRGBA, box image.Rectangle, radii Radii) (restore func()) {
	radii = radii.Fit(float64(box.Dx()), float64(box.Dy()))
	type corner struct {
		r   image.Rectangle
		pix []byte
	}
	var saved []corner
	for i, rad := range radii {
		n := int(math.Ceil(rad))
		if rad <= 0.5 {
			continue
		}
		at := box.Min
		if i == 1 || i == 2 {
			at.X = box.Max.X - n
		}
		if i >= 2 {
			at.Y = box.Max.Y - n
		}
		r := image.Rectangle{Min: at, Max: at.Add(image.Pt(n, n))}.Intersect(dst.Bounds())
		if r.Empty() {
			continue
		}
		pix := make([]byte, 0, r.Dx()*r.Dy()*4)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			pix = append(pix, dst.Pix[dst.PixOffset(r.Min.X, y):dst.PixOffset(r.Max.X-1, y)+4]...)
		}
		saved = append(saved, corner{r, pix})
	}
	if saved == nil {
		return nil
	}
	return func() {
		x0, y0, x1, y1 := float64(box.Min.X), float64(box.Min.Y), float64(box.Max.X), float64(box.Max.Y)
		for _, c := range saved {
			old := c.pix
			for y := c.r.Min.Y; y < c.r.Max.Y; y++ {
				off := dst.PixOffset(c.r.Min.X, y)
				for x := c.r.Min.X; x < c.r.Max.X; x, off, old = x+1, off+4, old[4:] {
					cov := roundedRectCoverage(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, radii)
					if cov >= 1 {
						continue
					}
					for k := range 4 {
						was, is := float64(old[k]), float64(dst.Pix[off+k])
						dst.Pix[off+k] = uint8(was + (is-was)*cov + 0.5)
					}
				}
			}
		}
	}
}
