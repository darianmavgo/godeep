package skia

import (
	"image"
	"image/color"
	"math"
)

// Border is the border of a box: its top, right, bottom and left sides.
// Styles are those of CSS; an empty one is solid.
type Border struct {
	Width [4]float64
	Color [4]color.NRGBA
	Style [4]string
}

// Draw draws the border inside x, y, w, h.
func (b Border) Draw(dst *image.NRGBA, x, y, w, h float64, radii Radii) {
	radii = radii.Fit(w, h)
	// Two rings make a side: outer from the edge, and inner below it from
	// the padding.
	outer, inner := b, Border{Color: b.Color}
	var broken [4]bool
	for i, wide := range b.Width {
		style := b.Style[i]
		if style == "double" && wide < 3 || (style == "groove" || style == "ridge") && wide < 2 {
			style = "solid"
		}
		switch style {
		case "none", "hidden":
			outer.Width[i] = 0
		case "dashed", "dotted":
			broken[i] = wide > 0
			outer.Color[i].A = 0
		case "double":
			outer.Width[i] = math.Floor((wide + 1) / 3)
			inner.Width[i] = outer.Width[i]
		case "inset", "outset":
			outer.Color[i] = edgeColor(b.Color[i], (i == 0 || i == 3) == (style == "inset"))
		case "groove", "ridge":
			first := math.Ceil(wide / 2) // of the upper or left part
			outer.Width[i], inner.Width[i] = first, wide-first
			if i == 1 || i == 2 {
				outer.Width[i], inner.Width[i] = wide-first, first
			}
			dark := (i == 0 || i == 3) == (style == "groove")
			outer.Color[i], inner.Color[i] = edgeColor(b.Color[i], dark), edgeColor(b.Color[i], !dark)
		}
	}
	outer.solid(dst, x, y, w, h, radii)
	if inner.Width != [4]float64{} {
		var in [4]float64
		for i := range in {
			in[i] = b.Width[i] - inner.Width[i]
		}
		inner.solid(dst, x+in[3], y+in[0], w-in[1]-in[3], h-in[0]-in[2], radii.Inner(in))
	}
	if broken != [4]bool{} {
		b.broken(dst, x, y, w, h, radii, broken)
	}
}

// solid draws sides without gaps. Straight ones that need no corner cut are
// rectangles.
func (b Border) solid(dst *image.NRGBA, x, y, w, h float64, radii Radii) {
	var first *color.NRGBA
	plain := radii.Max() <= 0.5
	for i := range b.Width {
		if b.Width[i] <= 0 {
			continue
		}
		if first == nil {
			first = &b.Color[i]
		} else if *first != b.Color[i] {
			// Only where two sides meet does it matter that they differ.
			before, after := (i+3)%4, (i+1)%4
			plain = plain && (b.Width[before] <= 0 || b.Color[before] == b.Color[i]) && (b.Width[after] <= 0 || b.Color[after] == b.Color[i])
		}
	}
	if first == nil {
		return
	}
	if !plain {
		StrokeBorder(dst, x, y, w, h, radii, b.Width, b.Color)
		return
	}
	t, r, bt, l := b.Width[0], b.Width[1], b.Width[2], b.Width[3]
	FillRect(dst, x, y, w, t, b.Color[0])
	FillRect(dst, x, y+h-bt, w, bt, b.Color[2])
	FillRect(dst, x, y+t, l, h-t-bt, b.Color[3])
	FillRect(dst, x+w-r, y+t, r, h-t-bt, b.Color[1])
}

// edgeColor is a colour in the shade or in the light, for borders that look
// raised or sunken. The numbers are Chromium's.
func edgeColor(c color.NRGBA, dark bool) color.NRGBA {
	black := c.R == 0 && c.G == 0 && c.B == 0
	if black {
		c.R, c.G, c.B = 0x54, 0x54, 0x54
	}
	if !dark && min(c.R, c.G, c.B) >= 0xec {
		return c // light enough
	}
	v := float64(max(c.R, c.G, c.B)) / 255
	by := min(1, v+0.33) / v
	if dark {
		if black {
			return c
		}
		by = max(0, v-0.33) / v
	}
	for _, p := range []*uint8{&c.R, &c.G, &c.B} {
		*p = uint8(math.Round(float64(*p) * by))
	}
	return c
}

// dashes is a line of dashes or dots along a path.
type dashes struct {
	on, period float64 // of a dash and up to the next one
	dot        float64 // the radius of a round dot, or 0
	whole      bool    // square dots, each on whole pixels
}

// newDashes is the pattern for a line of this length, with the gap nearest
// to the usual one that makes it end with a whole dash, or meet its start.
func newDashes(length, thick float64, style string, closed bool) dashes {
	on, gap := thick, thick
	if style == "dashed" {
		on, gap = 3*thick, 2*thick
		if thick >= 3 {
			on, gap = 2*thick, thick
		}
	}
	room, less := length+gap, 1.0
	if closed {
		room, less = length, 0
	}
	n := math.Floor(room / (on + gap))
	few, many := (length-n*on)/(n-less), (length-(n+1)*on)/(n+1-less)
	best := many
	if n > less && (many <= 0 || math.Abs(few-gap) < math.Abs(many-gap)) {
		best = few
	}
	if n < 1 || best <= 0 || math.IsInf(best, 0) || math.IsNaN(best) {
		best = max(gap, 0.01)
	}
	d := dashes{on: on, period: on + best}
	if style == "dotted" && thick > 3 {
		d.dot = thick / 2
	}
	d.whole = style == "dotted" && d.dot == 0 && !closed
	return d
}

// cover is how much of a pixel is in a dash, along away from the line's start
// and off away from its middle.
func (d dashes) cover(along, off float64) float64 {
	if d.whole {
		for n := math.Floor(along / d.period); n >= 0 && n <= along; n++ {
			start := math.Round(n * d.period)
			if along < start {
				break
			}
			if along < start+d.on {
				return 1
			}
		}
		return 0
	}
	along = math.Mod(along+d.period, d.period)
	if d.dot > 0 {
		near := math.Abs(along - d.dot)
		near = min(near, d.period-near)
		return max(0, min(1, d.dot+0.5-math.Hypot(near, off)))
	}
	in := func(start float64) float64 {
		return max(0, min(along+0.5, start+d.on)-max(along-0.5, start))
	}
	return min(1, in(0)+in(d.period)+in(-d.period))
}

// broken draws dashed and dotted sides. On a box with round corners they
// follow one path around it, and otherwise each side is a line of its own.
func (b Border) broken(dst *image.NRGBA, x, y, w, h float64, radii Radii, which [4]bool) {
	round := radii.Max() > 0.5
	bw := b.Width
	var around float64
	var mid Radii
	var bend [4]float64 // how long the path is around each corner
	mx0, my0, mx1, my1 := x+bw[3]/2, y+bw[0]/2, x+w-bw[1]/2, y+h-bw[2]/2
	if round {
		mid = radii.Inner([4]float64{bw[0] / 2, bw[1] / 2, bw[2] / 2, bw[3] / 2}).Fit(mx1-mx0, my1-my0)
		for i := range bend {
			bend[i] = quarter(mid.R[i], mid.R[i+4])
			around += bend[i] - mid.R[i] - mid.R[i+4]
		}
		around += 2 * (mx1 - mx0 + my1 - my0)
	}
	var lines [4]dashes
	for i := range which {
		length := w
		if i%2 == 1 {
			length = h
		}
		if round {
			length = around
		}
		if which[i] {
			lines[i] = newDashes(length, bw[i], b.Style[i], round)
		}
	}
	area := image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+h))).Intersect(dst.Rect)
	put := func(px, py, i int, cov float64) {
		c := b.Color[i]
		c.A = uint8(math.Round(float64(c.A) * cov))
		if c.A > 0 {
			blendPixel(dst, px, py, c)
		}
	}
	if !round {
		for i := range which {
			if !which[i] {
				continue
			}
			side := [4]image.Rectangle{
				area.Intersect(image.Rect(area.Min.X, area.Min.Y, area.Max.X, int(math.Ceil(y+bw[0])))),
				area.Intersect(image.Rect(int(math.Floor(x+w-bw[1])), area.Min.Y, area.Max.X, area.Max.Y)),
				area.Intersect(image.Rect(area.Min.X, int(math.Floor(y+h-bw[2])), area.Max.X, area.Max.Y)),
				area.Intersect(image.Rect(area.Min.X, area.Min.Y, int(math.Ceil(x+bw[3])), area.Max.Y)),
			}[i]
			for py := side.Min.Y; py < side.Max.Y; py++ {
				for px := side.Min.X; px < side.Max.X; px++ {
					cx, cy := float64(px)+0.5, float64(py)+0.5
					along, off := cx-x, cy-[4]float64{my0, 0, my1, 0}[i]
					if i%2 == 1 {
						along, off = cy-y, cx-[4]float64{0, mx1, 0, mx0}[i]
					}
					if cov := lines[i].cover(along, off) * min(1, max(0, bw[i]/2+0.5-math.Abs(off))); cov > 0 {
						put(px, py, i, cov)
					}
				}
			}
		}
		return
	}
	in := radii.Inner(bw).Fit(w-bw[1]-bw[3], h-bw[0]-bw[2])
	var arcs [4]*arc
	starts := [4]float64{} // where along the path the top, right, bottom and left lines start
	starts[1] = mx1 - mx0 - mid.R[0] - mid.R[1] + bend[1]
	starts[2] = starts[1] + my1 - my0 - mid.R[5] - mid.R[6] + bend[2]
	starts[3] = starts[2] + mx1 - mx0 - mid.R[2] - mid.R[3] + bend[3]
	for py := area.Min.Y; py < area.Max.Y; py++ {
		for px := area.Min.X; px < area.Max.X; px++ {
			cx, cy := float64(px)+0.5, float64(py)+0.5
			if cx > x+bw[3]+radii.R[0]+1 && cx > x+bw[3]+radii.R[3]+1 && cx < x+w-bw[1]-radii.R[1]-1 && cx < x+w-bw[1]-radii.R[2]-1 && cy > y+bw[0]+1 && cy < y+h-bw[2]-1 {
				continue
			}
			ring := roundedRectCoverage(cx, cy, x, y, x+w, y+h, radii)
			if ring > 0 && w > bw[1]+bw[3] && h > bw[0]+bw[2] {
				ring -= roundedRectCoverage(cx, cy, x+bw[3], y+bw[0], x+w-bw[1], y+h-bw[2], in)
			}
			i := b.sideAt(cx, cy, x, y, x+w, y+h)
			if ring <= 0 || !which[i] {
				continue
			}
			var along, off float64
			// The path starts at the left of the top. Around corner n it is at
			// far, of the quarter it turns there.
			turn := func(n int, dx, dy float64) {
				rx, ry := mid.R[n], mid.R[n+4]
				var far float64 // from the end of the horizontal radius
				if rx == ry {
					off = math.Hypot(dx, dy) - rx
					far = math.Atan2(math.Abs(dy), math.Abs(dx)) / (math.Pi / 2)
				} else {
					if arcs[n] == nil {
						arcs[n] = newArc(rx, ry)
					}
					far, off = arcs[n].nearest(math.Abs(dx), math.Abs(dy))
				}
				if n == 1 || n == 3 {
					far = 1 - far
				}
				from := starts[n] - bend[n]
				if n == 0 {
					from = around - bend[0]
				}
				along = from + bend[n]*far
			}
			switch {
			case cx < mx0+mid.R[0] && cy < my0+mid.R[4]:
				turn(0, cx-mx0-mid.R[0], cy-my0-mid.R[4])
			case cx > mx1-mid.R[1] && cy < my0+mid.R[5]:
				turn(1, cx-mx1+mid.R[1], cy-my0-mid.R[5])
			case cx > mx1-mid.R[2] && cy > my1-mid.R[6]:
				turn(2, cx-mx1+mid.R[2], cy-my1+mid.R[6])
			case cx < mx0+mid.R[3] && cy > my1-mid.R[7]:
				turn(3, cx-mx0-mid.R[3], cy-my1+mid.R[7])
			case i == 0:
				along, off = cx-mx0-mid.R[0], cy-my0
			case i == 1:
				along, off = starts[1]+cy-my0-mid.R[5], cx-mx1
			case i == 2:
				along, off = starts[2]+mx1-mid.R[2]-cx, cy-my1
			default:
				along, off = starts[3]+my1-mid.R[7]-cy, cx-mx0
			}
			if lines[i].dot > 0 {
				along += lines[i].dot // the first dot is around the start
				ring = 1
			}
			put(px, py, i, ring*lines[i].cover(along, off))
		}
	}
}

// arc is a quarter of an ellipse, with how much of its length lies before each
// of its points.
type arc struct {
	rx, ry float64
	upTo   [65]float64
}

func newArc(rx, ry float64) *arc {
	a := &arc{rx: rx, ry: ry}
	x, y := rx, 0.0
	for i := 1; i < len(a.upTo); i++ {
		sin, cos := math.Sincos(math.Pi / 2 * float64(i) / float64(len(a.upTo)-1))
		a.upTo[i] = a.upTo[i-1] + math.Hypot(rx*cos-x, ry*sin-y)
		x, y = rx*cos, ry*sin
	}
	for i := range a.upTo {
		a.upTo[i] /= a.upTo[len(a.upTo)-1]
	}
	return a
}

// nearest is how much of the arc lies before the point of it that is nearest
// to x, y, and how far outside of it that is.
func (a *arc) nearest(x, y float64) (far, off float64) {
	t := math.Atan2(y/a.ry, x/a.rx)
	for range 6 { // to where the line from it to x, y is square to the arc
		sin, cos := math.Sincos(t)
		dx, dy := a.rx*cos-x, a.ry*sin-y
		tx, ty := -a.rx*sin, a.ry*cos
		f := dx*tx + dy*ty
		slope := tx*tx + ty*ty - dx*a.rx*cos - dy*a.ry*sin
		if slope <= 0 {
			break
		}
		t = min(math.Pi/2, max(0, t-f/slope))
	}
	sin, cos := math.Sincos(t)
	off = math.Hypot(x-a.rx*cos, y-a.ry*sin)
	if x*x/(a.rx*a.rx)+y*y/(a.ry*a.ry) < 1 {
		off = -off
	}
	at := t / (math.Pi / 2) * float64(len(a.upTo)-1)
	i := min(int(at), len(a.upTo)-2)
	return a.upTo[i] + (a.upTo[i+1]-a.upTo[i])*(at-float64(i)), off
}

// quarter is the length of a quarter of an ellipse.
func quarter(rx, ry float64) float64 {
	if rx+ry <= 0 {
		return 0
	}
	h := (rx - ry) * (rx - ry) / ((rx + ry) * (rx + ry))
	return math.Pi / 4 * (rx + ry) * (1 + 3*h/(10+math.Sqrt(4-3*h)))
}

// sideAt is the side that a point of the border belongs to: corners are split
// along the line from the outer to the inner corner.
func (b Border) sideAt(px, py, x0, y0, x1, y1 float64) int {
	best, at := math.Inf(1), 0
	for i, d := range [4]float64{py - y0, x1 - px, y1 - py, px - x0} {
		if b.Width[i] > 0 && d/b.Width[i] < best {
			best, at = d/b.Width[i], i
		}
	}
	return at
}

// colorAt is the colour of a pixel of the border, mixed where two sides meet.
func (b Border) colorAt(px, py, x0, y0, x1, y1 float64, cols [4]color.NRGBA) color.NRGBA {
	first := cols[b.sideAt(px-0.5, py-0.5, x0, y0, x1, y1)]
	same := true
	for _, d := range [3][2]float64{{0.5, -0.5}, {-0.5, 0.5}, {0.5, 0.5}} {
		same = same && cols[b.sideAt(px+d[0], py+d[1], x0, y0, x1, y1)] == first
	}
	if same {
		return first
	}
	const n = 4
	var r, g, bl, a int
	for i := range n * n {
		c := cols[b.sideAt(px+(float64(i%n)+0.5)/n-0.5, py+(float64(i/n)+0.5)/n-0.5, x0, y0, x1, y1)]
		r, g, bl, a = r+int(c.R)*int(c.A), g+int(c.G)*int(c.A), bl+int(c.B)*int(c.A), a+int(c.A)
	}
	if a == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{R: uint8(r / a), G: uint8(g / a), B: uint8(bl / a), A: uint8(a / (n * n))}
}
