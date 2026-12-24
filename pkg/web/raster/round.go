package skia

import (
	"image"
	"math"
)

// Radii are the radii of a box's corners: top left, top right, bottom right
// and bottom left, first those across and then those down. Shape is nil if
// they are round.
type Radii struct {
	R     [8]float64
	Shape *Shape
}

// Shape is that of corners which aren't round (CSS Borders 4, corner-shape).
type Shape struct {
	// K has a number for each corner, in the order of Radii, that is one less
	// than that of superellipse(): 0 is round, 1 a squircle, -1 straight, -2
	// scooped, and infinity is square or, less than zero, notched.
	K [4]float64
	// In is how far inside its curve a corner really goes, across and down,
	// as the inside of a border does; less than 0 is outside.
	In [8]float64
}

// Round gives every corner the radius r.
func Round(r float64) Radii { return Corners(r, r, r, r) }

// Corners gives each corner its radius.
func Corners(tl, tr, br, bl float64) Radii {
	return Radii{R: [8]float64{tl, tr, br, bl, tl, tr, br, bl}}
}

// Max is how far the largest corner reaches.
func (r Radii) Max() (m float64) {
	for i := range r.R {
		m = max(m, r.reach(i))
	}
	return m
}

// reach is how far from the corner of the box R[i] matters.
func (r *Radii) reach(i int) float64 {
	if r.Shape != nil && r.R[i] > 0 && r.Shape.K[i%4] != 0 {
		return max(r.R[i], r.R[i]-r.Shape.In[i])
	}
	return r.R[i]
}

// shaped reports whether the corner i isn't round.
func (r *Radii) shaped(i int) bool { return r.Shape != nil && r.Shape.K[i%4] != 0 }

// Scale multiplies the radii by s.
func (r Radii) Scale(s float64) Radii {
	for i := range r.R {
		r.R[i] *= s
	}
	if r.Shape != nil {
		shape := *r.Shape
		for i := range shape.In {
			shape.In[i] *= s
		}
		r.Shape = &shape
	}
	return r
}

// Grow adds d to the radii. A square corner stays square.
func (r Radii) Grow(d float64) Radii {
	if r.Shape != nil {
		shape := *r.Shape
		r.Shape = &shape
	}
	for i := range r.R {
		if r.shaped(i) {
			r.Shape.In[i] -= d
		} else if r.R[i] > 0 {
			r.R[i] = max(0, r.R[i]+d)
		}
	}
	return r
}

// Union takes the larger radius at each corner.
func (r Radii) Union(o Radii) Radii {
	for i := range r.R {
		r.R[i] = max(r.R[i], o.R[i])
	}
	return r
}

// Fit scales radii down together until those of each side of a w by h box
// fit in it (CSS Backgrounds 5.5).
func (r Radii) Fit(w, h float64) Radii {
	if r.Shape != nil && r.Shape.In != [8]float64{} {
		return r // it was fit to the box that it is in or around
	}
	f := 1.0
	for i := range 4 {
		if r.R[i] <= 0 || r.R[i+4] <= 0 { // a square one
			r.R[i], r.R[i+4] = 0, 0
		}
	}
	for i, side := range [4]float64{w, h, w, h} {
		j := (i + 1) % 4
		if i%2 == 1 { // down the sides
			i, j = i+4, j+4
		}
		if sum := r.R[i] + r.R[j]; sum > side && sum > 0 {
			f = min(f, max(side, 0)/sum)
		}
	}
	return r.Scale(f)
}

// distance is how far a point is outside the box with round corners, less
// than zero inside.
func (r *Radii) distance(px, py, x0, y0, x1, y1 float64) float64 {
	if r.Shape != nil {
		return r.shapedDistance(px, py, x0, y0, x1, y1)
	}
	switch {
	case px < x0+r.R[0] && py < y0+r.R[4]:
		return beyond(px-x0-r.R[0], py-y0-r.R[4], r.R[0], r.R[4])
	case px > x1-r.R[1] && py < y0+r.R[5]:
		return beyond(px-x1+r.R[1], py-y0-r.R[5], r.R[1], r.R[5])
	case px > x1-r.R[2] && py > y1-r.R[6]:
		return beyond(px-x1+r.R[2], py-y1+r.R[6], r.R[2], r.R[6])
	case px < x0+r.R[3] && py > y1-r.R[7]:
		return beyond(px-x0-r.R[3], py-y1+r.R[7], r.R[3], r.R[7])
	}
	return outside(px, py, x0, y0, x1, y1)
}

// outside is how far a point is outside a box with square corners.
func outside(px, py, x0, y0, x1, y1 float64) float64 {
	dx, dy := max(x0-px, px-x1), max(y0-py, py-y1)
	return hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0)
}

func (r *Radii) shapedDistance(px, py, x0, y0, x1, y1 float64) float64 {
	far := math.Inf(-1)
	for i := range 4 {
		rx, ry := r.R[i], r.R[i+4]
		if rx <= 0 || ry <= 0 {
			continue
		}
		// From the middle of the corner to the point, away from the box.
		k, inX, inY := r.Shape.K[i], 0.0, 0.0
		if k != 0 {
			inX, inY = r.Shape.In[i], r.Shape.In[i+4]
		}
		x, y := x0-inX+rx-px, y0-inY+ry-py
		if i == 1 || i == 2 {
			x = px - (x1 + inX - rx)
		}
		if i >= 2 {
			y = py - (y1 + inY - ry)
		}
		if k == 0 {
			if x > 0 && y > 0 {
				return beyond(x, y, rx, ry)
			}
			continue
		}
		// Inside or outside of its curve, it reaches as far along the sides.
		if x > -max(0, inX) && y > -max(0, inY) {
			thick := inX
			if inX != inY {
				thick = math.Hypot(inX*x/rx, inY*y/ry) / max(1e-9, math.Hypot(x/rx, y/ry))
				if inX < 0 {
					thick = -thick
				}
			}
			if k > -1 {
				x, y = max(x, 0), max(y, 0)
			}
			far = max(far, beyondShape(x, y, rx, ry, k+1)+thick)
		}
	}
	return max(far, outside(px, py, x0, y0, x1, y1))
}

// beyondShape is how far x, y is outside the superellipse with the parameter
// k around 0, 0, near its edge. One with a parameter below 0 is bent inward: it
// is that of -k around the outer corner.
func beyondShape(x, y, rx, ry, k float64) float64 {
	switch {
	case k <= -8:
		return min(x, y) // a notch
	case k >= 8:
		return max(x-rx, y-ry)
	}
	n := math.Exp2(math.Abs(k))
	u, v := x/rx, y/ry
	if k < 0 {
		u, v = max(0, 1-u), max(0, 1-v)
	}
	most := max(u, v)
	if most == 0 {
		if k < 0 {
			return min(rx, ry)
		}
		return -min(rx, ry)
	}
	f := most * math.Pow(1+math.Pow(min(u, v)/most, n), 1/n)
	slope := math.Hypot(math.Pow(u/f, n-1)/rx, math.Pow(v/f, n-1)/ry)
	d := (f - 1) / slope
	if k < 0 {
		return -d
	}
	return d
}

// cut is how much of the row at y, from the corner i of a box, is outside.
func (r *Radii) cut(i int, y float64) float64 {
	far := 4 * (r.Max() + 1)
	from, to := 0.0, r.reach(i)
	for range 16 {
		mid := (from + to) / 2
		px, py := mid, y
		if i == 1 || i == 2 {
			px = far - mid
		}
		if i >= 2 {
			py = far - y
		}
		if r.distance(px, py, 0, 0, far, far) > 0 {
			from = mid
		} else {
			to = mid
		}
	}
	return from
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
	if r.Shape != nil {
		shape := *r.Shape
		r.Shape = &shape
	}
	for i := range 4 {
		across, down := bw[3], bw[0]
		if i == 1 || i == 2 {
			across = bw[1]
		}
		if i >= 2 {
			down = bw[2]
		}
		if r.shaped(i) {
			r.Shape.In[i] += across
			r.Shape.In[i+4] += down
			continue
		}
		if r.R[i], r.R[i+4] = r.R[i]-across, r.R[i+4]-down; r.R[i] <= 0 || r.R[i+4] <= 0 {
			r.R[i], r.R[i+4] = 0, 0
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
		n := image.Pt(int(math.Ceil(radii.reach(i))), int(math.Ceil(radii.reach(i+4))))
		if max(radii.reach(i), radii.reach(i+4)) <= 0.5 {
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
