package jxl

import (
	"math"
	"math/bits"
	"sort"
)

// patch is a part of an earlier frame that is laid on this one.
type patch struct {
	from       []*plane
	x0, y0     int
	x, y, w, h int
	modes      []layer // for the colours and for each extra channel
}

func readPatches(b *bitReader, w, h, extra int, refs *[4]*stored) (list []patch) {
	c := readCodes(b, 10, true)
	r := newReader(c, b, 0)
	const (
		count = iota
		reference
		size
		source
		place
		mode
		offset
		copies
		alpha
		clamp
	)
	get := func(context int) int { return int(r.read(b, context)) }
	n := get(count)
	most := 1024 + w*h/4
	check(n <= most, "too many patches")
	area, total := 0, 0
	for range n {
		ref := get(reference)
		check(ref < len(refs) && refs[ref] != nil, "a patch is from a frame that isn't there")
		s := refs[ref]
		check(s.before, "a patch is from a frame whose colours differ")
		p := patch{from: s.planes}
		p.x0, p.y0 = get(source), get(source)
		p.w, p.h = get(size)+1, get(size)+1
		check(len(s.planes) == 3+extra, "a patch is from a frame with other channels")
		for _, o := range s.planes {
			check(p.x0+p.w <= o.w && p.y0+p.h <= o.h, "a patch is outside of its frame")
		}
		times := get(copies) + 1
		check(times <= 4*most, "too many patches")
		total += times
		area += times * p.w * p.h
		check(total <= 4*most && area <= max(8*w*h, 1<<20), "too many patches")
		for i := range times {
			if i == 0 {
				p.x, p.y = get(place), get(place)
			} else {
				p.x += int(r.signed(b, offset))
				p.y += int(r.signed(b, offset))
			}
			check(p.x >= 0 && p.y >= 0 && p.x+p.w <= w && p.y+p.h <= h, "a patch is outside of the picture")
			p.modes = make([]layer, 1+extra)
			for j := range p.modes {
				l := &p.modes[j]
				m := get(mode)
				check(m <= layAddBelow, "a patch's way of blending isn't known")
				l.mode = uint8(m)
				if m >= layAbove && extra > 1 {
					l.alpha = get(alpha)
					check(l.alpha < extra, "a patch's alpha channel isn't there")
				}
				if m >= layMul {
					l.clamp = get(clamp) != 0
				}
			}
			enough(b.left() >= 0)
			list = append(list, p)
		}
	}
	r.end(b)
	return
}

func (f *frame) drawPatches() {
	bg, fg := make([][]float32, len(f.planes)), make([][]float32, len(f.planes))
	for i := range f.patches {
		p := &f.patches[i]
		w := min(p.w, f.planes[0].w-p.x)
		if w <= 0 {
			continue
		}
		for y := range min(p.h, f.planes[0].h-p.y) {
			for c, o := range f.planes {
				check(o.w == f.planes[0].w && o.h == f.planes[0].h, "patches need channels of one size")
				bg[c] = o.row(p.y + y)[p.x:][:w]
				fg[c] = p.from[c].row(p.y0 + y)[p.x0:][:w]
			}
			lay(bg, fg, p.modes, f.d.extra)
		}
	}
}

type point struct{ x, y float32 }

func (a point) to(b point) (point, float32) {
	d := point{b.x - a.x, b.y - a.y}
	return d, float32(math.Hypot(float64(d.x), float64(d.y)))
}

// spline is a line that is as bright and as wide as two cosine series say.
type spline struct {
	start  [2]int
	deltas [][2]int32
	dct    [4][32]int32 // X, Y, B and the width
}

type splines struct {
	adjust   int32
	list     []spline
	segments []segment
	rows     [][]int32 // the segments that are in each row
}

type segment struct {
	x, y, reach, inverse, strength float32
	colour                         [3]float32
}

func readSplines(b *bitReader, pixels int) *splines {
	c := readCodes(b, 6, true)
	r := newReader(c, b, 0)
	const (
		adjust = iota
		start
		count
		points
		delta
		series
	)
	most := min(1<<20, pixels/2)
	n := int(r.read(b, count)) + 1
	check(n <= most, "too many splines")
	s := &splines{list: make([]spline, n)}
	x, y := 0, 0
	for i := range s.list {
		if i == 0 {
			x, y = int(r.read(b, start)), int(r.read(b, start))
		} else {
			x += int(r.signed(b, start))
			y += int(r.signed(b, start))
		}
		check(max(x, -x, y, -y) < 1<<23, "a spline is too far away")
		s.list[i].start = [2]int{x, y}
		enough(b.left() >= 0)
	}
	s.adjust = r.signed(b, adjust)
	total := 0
	for i := range s.list {
		l := &s.list[i]
		k := int(r.read(b, points))
		total += k
		check(total <= most, "splines have too many points")
		for range k {
			d := [2]int32{r.signed(b, delta), r.signed(b, delta)}
			check(max(d[0], -d[0], d[1], -d[1]) < 1<<30 && d[0] != math.MinInt32 && d[1] != math.MinInt32, "a spline goes too far")
			l.deltas = append(l.deltas, d)
			enough(b.left() >= 0)
		}
		for j := range l.dct {
			for k := range l.dct[j] {
				l.dct[j][k] = r.signed(b, series)
			}
		}
		enough(b.left() >= 0)
	}
	r.end(b)
	return s
}

// prepare turns the splines into spots, one for each pixel of length.
func (s *splines) prepare(w, h int, base correlation) {
	limit := uint64(min(8*w*h+1<<25, 1<<30))
	inv := 1 - 0.125*float32(s.adjust)
	if s.adjust >= 0 {
		inv = 1 / (1 + 0.125*float32(s.adjust))
	}
	s.rows = make([][]int32, h)
	yx, yb := base.x(0), base.b(0)
	total := 0.0
	for i := range s.list {
		l := &s.list[i]
		inside := func(x, y int) { check(max(x, y) < 1<<23 && min(x, y) >= -1<<23, "a spline is too far away") }
		x, y, dx, dy, far := l.start[0], l.start[1], 0, 0, uint64(0)
		points := []point{{float32(x), float32(y)}}
		for _, d := range l.deltas {
			dx, dy = dx+int(d[0]), dy+int(d[1])
			inside(dx, dy)
			far += uint64(max(dx, -dx) + max(dy, -dy))
			check(far <= limit, "a spline is too long")
			x, y = x+dx, y+dy
			inside(x, y)
			check(dx != 0 || dy != 0, "a spline stands still")
			points = append(points, point{float32(x), float32(y)})
		}
		weights := [4]float32{0.0042, 0.075, 0.07, 0.3333}
		var dct [4][32]float32
		var sums [3]float64
		for c := range dct {
			for k, v := range l.dct[c] {
				by := weights[c] * inv
				if k == 0 {
					by *= math.Sqrt2 / 2
				}
				dct[c][k] = float32(v) * by
				if c < 3 {
					sums[c] += math.Ceil(math.Abs(float64(inv) * float64(v)))
				}
			}
		}
		for k := range 32 {
			dct[0][k] += yx * dct[1][k]
			dct[2][k] += yb * dct[1][k]
		}
		sums[0] += math.Ceil(math.Abs(float64(yx))) * sums[1]
		sums[2] += math.Ceil(math.Abs(float64(yb))) * sums[1]
		logs := max(1, math.Ceil(math.Log2(1+max(sums[0], sums[1], sums[2]))))
		most := math.Ceil(math.Sqrt(float64(limit) / logs / float64(max(far, 1))))
		width := 0.0
		for _, v := range l.dct[3] {
			w := min(most, max(1, math.Ceil(math.Abs(float64(inv)*float64(v)))))
			width += w * w * logs
		}
		total += width * float64(far)
		check(total <= float64(limit), "splines are too large")
		s.spots(points, &dct)
	}
}

func (s *splines) spots(points []point, dct *[4][32]float32) {
	path := curve(points)
	type spot struct {
		point
		by float32
	}
	list := []spot{{path[0], 1}}
	if len(path) > 1 {
		gone := float32(0)
		for i := range path[1:] {
			at := path[i]
			d, n := at.to(path[i+1])
			ux, uy := d.x/n, d.y/n
			if gone+n >= 1 {
				at = point{at.x + ux*(1-gone), at.y + uy*(1-gone)}
				list = append(list, spot{at, 1})
				gone--
			}
			gone += n
			for gone >= 1 {
				at = point{at.x + ux, at.y + uy}
				list = append(list, spot{at, 1})
				gone--
			}
		}
		list = append(list, spot{path[len(path)-1], gone})
	}
	length := float32(len(list)-2) + list[len(list)-1].by
	if !(length > 0) {
		return
	}
	for i, p := range list {
		t := float64(31*min(float32(i)/length, 1)) + 0.5
		var v [4]float32
		for k := range 32 {
			cos := float32(math.Cos(math.Pi / 32 * float64(k) * t))
			for c := range v {
				v[c] += dct[c][k] * cos
			}
		}
		for c := range v {
			v[c] *= math.Sqrt2
		}
		s.add(p.point, p.by, [3]float32(v[:3]), v[3])
	}
}

func (s *splines) add(p point, by float32, colour [3]float32, sigma float32) {
	if v := float64(sigma); v == 0 || math.IsInf(v, 0) || math.IsNaN(v) || math.IsInf(float64(1/sigma), 0) {
		return
	}
	most := float32(0.01)
	for _, v := range colour {
		most = max(most, absf(v*by))
	}
	reach := math.Sqrt(-2 * float64(sigma) * float64(sigma) * (math.Log(0.1)*3 - math.Log(float64(most))))
	if math.IsNaN(reach) || math.IsInf(reach, 0) {
		return
	}
	y0 := max(0, int(math.Round(float64(p.y)-reach)))
	y1 := min(len(s.rows), int(math.Round(float64(p.y)+reach))+1)
	n := int32(len(s.segments))
	for y := y0; y < y1; y++ {
		s.rows[y] = append(s.rows[y], n)
	}
	s.segments = append(s.segments, segment{p.x, p.y, float32(reach), 1 / sigma, 0.25 * sigma * by, colour})
}

// curve is a smooth line through points.
func curve(points []point) (out []point) {
	n := len(points)
	if n == 1 {
		return points
	}
	past := func(a, b point) point { return point{2*a.x - b.x, 2*a.y - b.y} }
	all := append([]point{past(points[0], points[1])}, points...)
	all = append(all, past(points[n-1], points[n-2]))
	mix := func(a, b point, t float32) point { return point{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t} }
	for i := range n - 1 {
		p := all[i : i+4]
		var d [3]float32
		var t [4]float32
		for k := range d {
			_, l := p[k].to(p[k+1])
			d[k] = float32(math.Sqrt(float64(l)))
			t[k+1] = t[k] + d[k]
		}
		out = append(out, p[1])
		for i := 1; i < 16; i++ {
			at := d[0] + float32(i)/16*d[1]
			var a [3]point
			for k := range a {
				a[k] = mix(p[k], p[k+1], (at-t[k])/d[k])
			}
			b0 := mix(a[0], a[1], (at-t[0])/(d[0]+d[1]))
			b1 := mix(a[1], a[2], (at-t[1])/(d[1]+d[2]))
			out = append(out, mix(b0, b1, (at-t[1])/d[1]))
		}
	}
	return append(out, points[n-1])
}

func erf(x float32) float32 {
	a := absf(x)
	d := (((a*7.77394369e-02+2.05260015e-04)*a+2.32120216e-01)*a+2.77820801e-01)*a + 1
	d *= d
	v := 1 - 1/(d*d)
	if x < 0 {
		return -v
	}
	return v
}

func (s *splines) draw(p []*plane) {
	for y, row := range s.rows {
		if y >= p[0].h {
			return
		}
		sort.Slice(row, func(i, j int) bool { return row[i] < row[j] })
		r0, r1, r2 := p[0].row(y), p[1].row(y), p[2].row(y)
		for _, i := range row {
			g := &s.segments[i]
			x0 := max(0, int(math.Round(float64(g.x-g.reach))))
			x1 := min(len(r0), int(math.Round(float64(g.x+g.reach)))+1)
			dy := float32(y) - g.y
			for x := x0; x < x1; x++ {
				dx := float32(x) - g.x
				d := float32(math.Sqrt(float64(dx*dx + dy*dy)))
				v := erf((d*0.5+0.353553391)*g.inverse) - erf((d*0.5-0.353553391)*g.inverse)
				v *= v * g.strength
				r0[x] += g.colour[0] * v
				r1[x] += g.colour[1] * v
				r2[x] += g.colour[2] * v
			}
		}
	}
}

// chance makes the numbers for noise, 16 at a time.
type chance struct{ a, b [8]uint64 }

func split(z uint64) uint64 {
	z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
	z = (z ^ z>>27) * 0x94D049BB133111EB
	return z ^ z>>31
}

func newChance(s1, s2, s3, s4 uint32) *chance {
	var c chance
	c.a[0] = split(uint64(s1)<<32 + uint64(s2) + 0x9E3779B97F4A7C15)
	c.b[0] = split(uint64(s3)<<32 + uint64(s4) + 0x9E3779B97F4A7C15)
	for i := 1; i < 8; i++ {
		c.a[i], c.b[i] = split(c.a[i-1]), split(c.b[i-1])
	}
	return &c
}

func (c *chance) fill(out *[16]float32) {
	for i := range c.a {
		s1, s0 := c.a[i], c.b[i]
		v := s1 + s0
		out[2*i], out[2*i+1] = float32(uint16(v>>16)), float32(uint16(v>>48))
		s1 ^= s1 << 23
		c.a[i] = s0
		c.b[i] = s1 ^ s0 ^ s1>>18 ^ s0>>5
	}
}

func (f *frame) addNoise() {
	quiet := true
	for _, v := range f.noise {
		quiet = quiet && v == 0
	}
	if quiet {
		return
	}
	w, h := f.planes[0].w, f.planes[0].h
	var noise [3]*plane
	for c := range noise {
		noise[c] = newPlane(w, h)
	}
	for y0 := 0; y0 < h; y0 += f.dim {
		for x0 := 0; x0 < w; x0 += f.dim {
			r := newChance(uint32(f.d.seen), uint32(f.d.quiet), uint32(x0), uint32(y0))
			var v [16]float32
			for _, p := range noise {
				for y := y0; y < min(y0+f.dim, h); y++ {
					row := p.row(y)[x0:min(x0+f.dim, w)]
					for len(row) > 0 {
						r.fill(&v)
						row = row[copy(row, v[:]):]
					}
				}
			}
		}
	}
	for c, p := range noise {
		in := framed(p, 2)
		for y := range h {
			out := p.row(y)
			for x := range out {
				sum := float32(0)
				for i := range 5 {
					r := in.pix[(y+i)*in.w+x:][:5]
					sum += r[0] + r[1] + r[2] + r[3] + r[4]
				}
				out[x] = (sum*0.16 - 4*in.pix[(y+2)*in.w+x+2]) / 65536
			}
		}
		noise[c] = p
	}
	strength := func(v float32) float32 {
		v = max(v*6, 0)
		i := min(int(min(v, 100)), 6)
		t := min(v-float32(i), 1)
		return max(0, min(1, f.noise[i]+(f.noise[i+1]-f.noise[i])*t))
	}
	base := newCorrelation()
	if f.vardct != nil {
		base = f.vardct.cfl
	}
	yx, yb := base.lfX(), base.lfB()
	px, py, pb := f.planes[0].pix, f.planes[1].pix, f.planes[2].pix
	for i := range px {
		g, r := strength((py[i]-px[i])*0.5), strength((py[i]+px[i])*0.5)
		c := noise[2].pix[i] * 0.22 * 0.9921875
		r *= noise[0].pix[i]*0.22*0.0078125 + c
		g *= noise[1].pix[i]*0.22*0.0078125 + c
		px[i] += (r+g)*yx + r - g
		py[i] += r + g
		pb[i] += (r + g) * yb
	}
}

func log2(n int) uint { return uint(bits.Len(uint(n)) - 1) }
