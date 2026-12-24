package skia

import (
	"image"
	"math"
)

// Radii are the radii of a box's corners: top left, top right, bottom right
// and bottom left, first those across and then those down.
type Radii [8]float64

// Round gives every corner the radius r.
func Round(r float64) Radii { return Corners(r, r, r, r) }

// Corners gives each corner its radius.
func Corners(tl, tr, br, bl float64) Radii { return Radii{tl, tr, br, bl, tl, tr, br, bl} }

// Max is the largest radius.
func (r Radii) Max() float64 { return max(r[0], r[1], r[2], r[3], r[4], r[5], r[6], r[7]) }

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
	for i := range 4 {
		if r[i] <= 0 || r[i+4] <= 0 { // a square one
			r[i], r[i+4] = 0, 0
		}
	}
	for i, side := range [4]float64{w, h, w, h} {
		j := (i + 1) % 4
		if i%2 == 1 { // down the sides
			i, j = i+4, j+4
		}
		if sum := r[i] + r[j]; sum > side && sum > 0 {
			f = min(f, max(side, 0)/sum)
		}
	}
	return r.Scale(f)
}

// distance is how far a point is outside the box with round corners, less
// than zero inside.
func (r Radii) distance(px, py, x0, y0, x1, y1 float64) float64 {
	switch {
	case px < x0+r[0] && py < y0+r[4]:
		return beyond(px-x0-r[0], py-y0-r[4], r[0], r[4])
	case px > x1-r[1] && py < y0+r[5]:
		return beyond(px-x1+r[1], py-y0-r[5], r[1], r[5])
	case px > x1-r[2] && py > y1-r[6]:
		return beyond(px-x1+r[2], py-y1+r[6], r[2], r[6])
	case px < x0+r[3] && py > y1-r[7]:
		return beyond(px-x0-r[3], py-y1+r[7], r[3], r[7])
	}
	dx, dy := max(x0-px, px-x1), max(y0-py, py-y1)
	return hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0)
}

// beyond is how far x, y is outside an ellipse around 0, 0, near its edge.
func beyond(x, y, rx, ry float64) float64 {
	if rx == ry {
		return hypot(x, y) - rx
	}
	u, v := x/rx, y/ry
	f, slope := math.Hypot(u, v), math.Hypot(u/rx, v/ry)
	if slope == 0 {
		return -min(rx, ry)
	}
	return f * (f - 1) / slope
}

// Inner are the radii inside borders of these widths: top, right, bottom,
// left.
func (r Radii) Inner(bw [4]float64) Radii {
	for i := range 4 {
		across, down := bw[3], bw[0]
		if i == 1 || i == 2 {
			across = bw[1]
		}
		if i >= 2 {
			down = bw[2]
		}
		if r[i], r[i+4] = r[i]-across, r[i+4]-down; r[i] <= 0 || r[i+4] <= 0 {
			r[i], r[i+4] = 0, 0
		}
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
	for i := range 4 {
		n := image.Pt(int(math.Ceil(radii[i])), int(math.Ceil(radii[i+4])))
		if max(radii[i], radii[i+4]) <= 0.5 {
			continue
		}
		at := box.Min
		if i == 1 || i == 2 {
			at.X = box.Max.X - n.X
		}
		if i >= 2 {
			at.Y = box.Max.Y - n.Y
		}
		r := image.Rectangle{Min: at, Max: at.Add(n)}.Intersect(dst.Bounds())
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
