package skia

import (
	"image"
	"image/color"
	"math"
)

// Stop is a color at a part of the way along a gradient.
type Stop struct {
	At    float64
	Color color.NRGBA
}

// Gradient is colors that go over into each other, in the pixels of what it
// is painted on.
type Gradient struct {
	// A linear one goes from X0, Y0 to X1, Y1. One with RX goes out from X0,
	// Y0 to an ellipse, and with Round set around X0, Y0 once from Angle, in
	// degrees from the top.
	X0, Y0, X1, Y1 float64
	Radial, Round  bool
	RX, RY         float64
	Angle          float64
	Stops          []Stop // in order
	Repeat         bool
}

// LinearGradient is one that crosses a box at an angle, 0 up and 90 to the
// right, from corner to corner.
func LinearGradient(x, y, w, h, angle float64, stops []Stop) Gradient {
	sin, cos := math.Sincos(angle * math.Pi / 180)
	half := (math.Abs(w*sin) + math.Abs(h*cos)) / 2
	x, y = x+w/2, y+h/2
	return Gradient{X0: x - sin*half, Y0: y + cos*half, X1: x + sin*half, Y1: y - cos*half, Stops: stops}
}

// premul is a color times how solid it is.
type premul [4]float64

func solid(c color.NRGBA) premul {
	a := float64(c.A) / 255
	return premul{float64(c.R) * a, float64(c.G) * a, float64(c.B) * a, float64(c.A)}
}

func (c premul) color() color.NRGBA {
	if c[3] < 0.5 {
		return color.NRGBA{}
	}
	k := 255 / c[3]
	return color.NRGBA{uint8(min(255, c[0]*k+0.5)), uint8(min(255, c[1]*k+0.5)), uint8(min(255, c[2]*k+0.5)), uint8(c[3] + 0.5)}
}

// FillGradient paints g in the rounded box at x, y, as solid as opacity says.
func FillGradient(dst *image.NRGBA, x, y, w, h float64, radii Radii, g Gradient, opacity float64) {
	n := len(g.Stops)
	if dst == nil || w <= 0 || h <= 0 || n == 0 || opacity <= 0 {
		return
	}
	b := dst.Rect
	x0, y0 := max(b.Min.X, int(math.Floor(x))), max(b.Min.Y, int(math.Floor(y)))
	x1, y1 := min(b.Max.X, int(math.Ceil(x+w))), min(b.Max.Y, int(math.Ceil(y+h)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	colors := make([]premul, n)
	for i, s := range g.Stops {
		colors[i] = solid(s.Color)
		for k := range colors[i] {
			colors[i][k] *= min(opacity, 1)
		}
	}
	first, last := g.Stops[0].At, g.Stops[n-1].At
	long := last - first
	flat := n == 1 || g.Repeat && long <= 0
	at := func(t float64, hint *int) premul { // hint is the stop before the last pixel, which this one is close to
		if flat || t != t {
			return colors[n-1]
		}
		if g.Repeat {
			t = first + math.Mod(t-first, long)
			if t < first+long*1e-6 { // the end of the one before
				t += long
			}
		}
		if t < first {
			return colors[0]
		}
		if t >= last {
			return colors[n-1]
		}
		near := *hint
		for near > 0 && g.Stops[near].At > t {
			near--
		}
		for near+2 < n && g.Stops[near+1].At <= t {
			near++
		}
		*hint = near
		p, q := g.Stops[near].At, g.Stops[near+1].At
		k := 0.0
		if q > p {
			k = (t - p) / (q - p)
		}
		u, v := &colors[near], &colors[near+1]
		return premul{u[0] + (v[0]-u[0])*k, u[1] + (v[1]-u[1])*k, u[2] + (v[2]-u[2])*k, u[3] + (v[3]-u[3])*k}
	}

	dx, dy := g.X1-g.X0, g.Y1-g.Y0
	if g.Radial {
		flat = flat || g.RX <= 0 || g.RY <= 0
	} else if !g.Round {
		if l := dx*dx + dy*dy; l > 0 {
			dx, dy = dx/l, dy/l
		} else {
			flat = true
		}
	}
	along := func(px, py float64) float64 {
		px, py = px-g.X0, py-g.Y0
		switch {
		case g.Radial:
			return math.Hypot(px/g.RX, py/g.RY)
		case g.Round:
			t := math.Atan2(px, -py)/(2*math.Pi) - g.Angle/360
			return t - math.Floor(t)
		}
		return px*dx + py*dy
	}

	radii = radii.Fit(w, h)
	round := radii.Max() > 0.5
	line := !g.Radial && !g.Round
	same := line && math.Abs(dx)*w < 1e-6 // along each row
	const no = math.MinInt
	inStrips(y0, y1, 4*(x1-x0), func(y0, y1 int) {
		row := make([]premul, x1-x0)
		near, done := 0, no // done is the row whose colors row has
		for py := y0; py < y1; py++ {
			cy := float64(py) + 0.5
			m0, m1, mid := x0, x1, 1.0
			if round {
				m0, m1, mid = rowMiddle(cy, x, y, x+w, y+h, radii)
				m0, m1 = max(m0, x0), min(m1, x1)
			}
			if same || flat {
				c := at(along(x+w/2, cy), &near)
				if c[3] <= 0 {
					continue
				}
				for i := range row {
					row[i] = c
				}
			} else if done == no || !line || math.Abs(dy)*h >= 1e-6 {
				for i := range row {
					row[i] = at(along(float64(x0+i)+0.5, cy), &near)
				}
				done = py
			}
			pix := dst.Pix[dst.PixOffset(x0, py):][:4*(x1-x0)]
			tones := &noTones
			if n > 1 {
				tones = &ditherTones[py&7]
			}
			var eight [8]color.NRGBA // the pixels of a row of one solid color
			even := (same || flat) && row[0][3] >= 255
			if even {
				for i := range eight {
					eight[i] = row[0].dithered(tones[i]).color()
				}
			}
			if even && !round {
				for i := range min(8, x1-x0) {
					c := &eight[(x0+i)&7]
					to := pix[4*i:][:4]
					to[0], to[1], to[2], to[3] = c.R, c.G, c.B, 255
				}
				for done := 32; done < len(pix); done *= 2 {
					copy(pix[done:], pix[:done])
				}
				continue
			}
			for px := x0; px < x1; px++ {
				cov := mid
				if round && (px < m0 || px >= m1) {
					cov = roundedRectCoverage(float64(px)+0.5, cy, x, y, x+w, y+h, radii)
				}
				if cov <= 0 {
					continue
				}
				to := pix[4*(px-x0):][:4:4]
				if even && cov >= 1 {
					c := &eight[px&7]
					to[0], to[1], to[2], to[3] = c.R, c.G, c.B, 255
					continue
				}
				if c, d := &row[px-x0], tones[px&7]+0.5; cov >= 1 && c[3] >= 255 {
					to[0], to[1], to[2], to[3] = uint8(c[0]+d), uint8(c[1]+d), uint8(c[2]+d), 255
					continue
				}
				c := row[px-x0].dithered(tones[px&7])
				if cov < 1 {
					for k := range c {
						c[k] *= cov
					}
				}
				if to[3] != 255 {
					if c := c.color(); c.A > 0 {
						blendPixel(dst, px, py, c)
					}
					continue
				}
				left := 1 - c[3]/255
				to[0] = uint8(c[0] + float64(to[0])*left + 0.5)
				to[1] = uint8(c[1] + float64(to[1])*left + 0.5)
				to[2] = uint8(c[2] + float64(to[2])*left + 0.5)
			}
		}
	})
}

// ditherTones is how much lighter or darker a pixel is than its color, by where
// it is among 8 by 8, so that a gradient has no bands: always less than half a
// step. The pattern is that of Skia, which Chromium asks for in every gradient.
var noTones, ditherTones = [8]float64{}, func() (all [8][8]float64) {
	for y := range all {
		for x := range all[y] {
			y := y ^ x
			m := y&1<<5 | x&1<<4 | y&2<<2 | x&2<<1 | y&4>>1 | x&4>>2
			all[y^x][x] = float64(2*m-63) / 128
		}
	}
	return all
}()

// dithered is c with d more, but no more than it is solid.
func (c premul) dithered(d float64) premul {
	for k := range 3 {
		c[k] = min(max(c[k]+d, 0), c[3])
	}
	return c
}
