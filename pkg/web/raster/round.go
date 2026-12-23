package skia

import "math"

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
// fit in it (CSS Backgrounds 5.5). One corner may take half of the shorter
// side at most.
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
	most := max(0, min(w, h)/2)
	for i := range r {
		r[i] = min(r[i]*f, most)
	}
	return r
}

// at is the radius of the corner nearest to a point.
func (r Radii) at(px, py, x0, y0, x1, y1 float64) float64 {
	right, low := px > (x0+x1)*0.5, py > (y0+y1)*0.5
	switch {
	case right && low:
		return r[2]
	case right:
		return r[1]
	case low:
		return r[3]
	}
	return r[0]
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
