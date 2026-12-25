package av1

import "math"

var inverse = [5]func(c []int32, at, stride int, low, high int32){invDct41d, invDct81d, invDct161d, invDct321d, invDct641d}

// addTransform adds what the coefficients of a block of 4<<tx samples say,
// which lie in columns, and clears them. end is how many can be other than 0.
func (c *coder) addTransform(dst []uint8, stride, tx, end int) {
	n := 4 << tx
	kept := min(n, 32)
	shift := min(tx, 2)
	coef, buf := &c.coef, c.wide[:n*n]
	if end == 1 {
		v := (coef[0]*181 + 128) >> 8
		coef[0] = 0
		v = (v + 1<<shift>>1) >> shift
		v = (v*181 + 128 + 2048) >> 12
		for y := range n {
			row := dst[y*stride:][:n]
			for x, p := range row {
				row[x] = uint8(clip(int32(p)+v, 0, 255))
			}
		}
		return
	}
	// The coefficients go in diagonals: none is beyond the last one's.
	most := 0
	for most*(most+1)/2 < end && most < kept {
		most++
	}
	clear(buf)
	for x := range most {
		column := coef[x*kept:][:most]
		for y, v := range column {
			buf[y*n+x] = v
		}
		clear(column)
	}
	first := inverse[tx]
	for y := range most {
		first(buf, y*n, 1, math.MinInt16, math.MaxInt16)
		row := buf[y*n:][:n]
		for x, v := range row {
			row[x] = clip((v+1<<shift>>1)>>shift, math.MinInt16, math.MaxInt16)
		}
	}
	for x := range n {
		first(buf, x, n, math.MinInt16, math.MaxInt16)
	}
	for y := range n {
		row, more := dst[y*stride:][:n], buf[y*n:][:n]
		for x, p := range row {
			row[x] = uint8(clip(int32(p)+(more[x]+8)>>4, 0, 255))
		}
	}
}

// secants are 1/(2 cos((i+1/2)π/n)) for n of 2 to 64.
var secants = func() (t [7][32]float32) {
	for i := 1; i < 7; i++ {
		n := 1 << i
		for j := range n / 2 {
			t[i][j] = float32(0.5 / math.Cos((float64(j)+0.5)*math.Pi/float64(n)))
		}
	}
	return t
}()

// cosines makes v the sums of v[i] cos((i+1/2)kπ/n), as Lee does. n is 1<<log.
func cosines(v, room []float32, log int) {
	if log == 2 {
		a, b, c, d := v[0]+v[3], v[1]+v[2], (v[0]-v[3])*secants[2][0], (v[1]-v[2])*secants[2][1]
		e, f := (a-b)*secants[1][0], (c-d)*secants[1][0]
		v[0], v[1], v[2], v[3] = a+b, c+d+f, e, f
		return
	}
	n := 1 << log
	h := n / 2
	v = v[:n]
	a, b, s := room[:h], room[h:n], secants[log][:h]
	for i := range a {
		x, y := v[i], v[n-1-i]
		a[i], b[i] = x+y, (x-y)*s[i]
	}
	cosines(a, v, log-1)
	cosines(b, v, log-1)
	for i := range h - 1 {
		v[2*i], v[2*i+1] = a[i], b[i]+b[i+1]
	}
	v[n-2], v[n-1] = a[h-1], b[h-1]
}

// forward is the inverse of addTransform: out gets the coefficients of v in
// columns.
func forward(v, out []float32, tx int) {
	n := 4 << tx
	kept := min(n, 32)
	by := 2 / float32(n)
	var line, room [64]float32
	for y := range n {
		row := line[:n]
		copy(row, v[y*n:])
		cosines(row, room[:n], tx+2)
		row[0] *= math.Sqrt2 / 2
		for x, a := range row[:kept] {
			out[x*n+y] = a
		}
	}
	by *= by * float32(int(1)<<min(4+tx, 6))
	scale := [2]float32{by * math.Sqrt2 / 2, by}
	for x := range kept {
		row := line[:n]
		copy(row, out[x*n:])
		cosines(row, room[:n], tx+2)
		to := out[x*kept:][:kept]
		for y := range to {
			to[y] = row[y] * scale[min(y, 1)]
		}
	}
}

// quantize makes the levels of the transform block at (x, y) of plane, leaves
// in c.coef what a decoder makes of them, and says how many can be other than 0.
func (c *coder) quantize(plane, tx, x, y int, inter bool, levels []int16) (end int) {
	e := c.e
	n := 4 << tx
	src, p, stride := e.src.p[plane], e.pic.p[plane], e.src.stride[plane]
	w, h := min(n, e.src.w[plane]-x), min(n, e.src.h[plane]-y)
	some := int32(0)
	for i := range n {
		row := c.diff[i*n:][:n]
		if i >= h {
			copy(row, c.diff[(h-1)*n:][:n])
			continue
		}
		a, b := src[(y+i)*stride+x:][:w], p[(y+i)*stride+x:][:w]
		for j, v := range a {
			d := int32(v) - int32(b[j])
			some |= d
			row[j] = float32(d)
		}
		for j := w; j < n; j++ {
			row[j] = row[w-1]
		}
	}
	if some == 0 {
		return 0
	}
	forward(c.diff[:n*n], c.freq[:n*n], tx)

	bias := float32(0.4)
	if inter {
		bias = 0.25
	}
	shift := max(tx-2, 0)
	first, step := int32(quants[0][e.qi]), int32(quants[1][e.qi])
	scale := float32(int(1)<<shift) / float32(step)
	scan := scans[min(tx, 3)]
	levels = levels[:len(scan)]
	clear(levels)
	for i, at := range scan {
		v, q, by := c.freq[at], step, scale
		if i == 0 {
			q, by = first, float32(int(1)<<shift)/float32(first)
		}
		a := v * by
		if a < 0 {
			a = -a
		}
		if a += bias; a < 1 {
			continue
		}
		l := int32(min(a, float32(math.MaxInt16/q)))
		if l == 0 {
			continue
		}
		end = i + 1
		r := l * q >> shift
		if v < 0 {
			l, r = -l, -r
		}
		levels[at], c.coef[at] = int16(l), r
	}
	return end
}
