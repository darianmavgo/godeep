package soft

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// What an Encoder decides: which blocks, which modes, which vectors, which
// levels.

// choice is what the file needs to know of an inter block besides its info.
type choice struct {
	ctx  int
	from vector // what a new vector is written as a difference from
}

// weigh adds the cost of bits, in 256ths, to a sum of differences.
func (c *coder[T]) weigh(sad int, bits int32) int { return sad<<8 + int(c.e.lambda)*int(bits)>>8 }

// plan decides which parts of the 64x64 block at (row, col) are blocks of
// their own.
func (c *coder[T]) plan(row, col int) {
	e := c.t.e
	inter := !c.t.f.Key
	stride := e.superCols * 4 // of the field
	var costs [4][64]int
	for n := range 4 {
		size := 1 << n
		for y := 0; y < 8 && row+y < e.miRows; y += size {
			for x := 0; x < 8 && col+x < e.miCols; x += size {
				at := y<<3 | x
				c.split[n][at] = false
				if n > 0 {
					half := size >> 1
					apart := costs[n-1][at] + costs[n-1][at|half] + costs[n-1][at|half<<3] + costs[n-1][at|half<<3|half]
					c.split[n][at] = true
					costs[n][at] = apart
					if !inter && row+y+half < e.miRows && col+x+half < e.miCols {
						if whole := c.weigh(c.bestIntra(row+y, col+x, n, 10)); whole <= apart {
							c.split[n][at], costs[n][at] = false, whole
						}
					}
				} else if !inter {
					costs[n][at] = c.weigh(c.bestIntra(row+y, col+x, n, 10))
				}
			}
		}
		if n == 0 && inter {
			c.motion(row, col, stride, &costs)
			return
		}
	}
}

// bestIntra is the best intra mode's difference, and what the block costs
// besides. It takes the samples around from the source, as those of the
// picture aren't there yet. The mode is left in t.b.
func (c *coder[T]) bestIntra(row, col, n, modes int) (int, int32) {
	least, at := math.MaxInt, 0
	for _, mode := range []int{0, 9, 1, 2, 3, 4, 5, 6, 7, 8}[:modes] {
		if s := c.intraSAD(0, min(n+1, 3), n, row, col, mode, least); s < least {
			least, at = s, mode
		}
	}
	c.t.b.mode = uint8(at)
	return least, 12 << 8
}

func (c *coder[T]) edges(p []T, plane, tx, n, row, col, px, py, x int) {
	t, e, ed := c.t, c.t.e, &c.t.edges
	x0, y0 := col*8>>e.subX[plane], row*8>>e.subY[plane]
	stride := e.pic.stride[plane]
	ed.hasAbove, ed.hasLeft = py > y0 || row > 0, px > x0 || col > t.colStart
	ed.collect(p, py*stride+px, stride, 4<<tx, e.wide[plane]-px, e.high[plane]-py, tx == 0 && x+1 < 2<<n>>e.subX[plane], T(t.top/2+1))
}

func (c *coder[T]) intraSAD(plane, tx, n, row, col, mode, most int) (sum int) {
	e := c.t.e
	src, stride := c.e.src.p[plane], c.e.src.stride[plane]
	sx, sy, step := e.subX[plane], e.subY[plane], 4<<tx
	x0, y0 := col*8>>sx, row*8>>sy
	for y := y0; y < min(y0+8<<n>>sy, e.high[plane]); y += step {
		for x := x0; x < min(x0+8<<n>>sx, e.wide[plane]); x += step {
			c.edges(src, plane, tx, n, row, col, x, y, (x-x0)>>2)
			predict(mode, c.try[:], step, step, &c.t.edges, c.t.top)
			sum += difference(src[y*stride+x:], stride, c.try[:], step, min(step, e.wide[plane]-x), min(step, e.high[plane]-y))
			if sum >= most {
				return sum
			}
		}
	}
	return sum
}

// intra codes a block predicted from its own picture. In a key picture it
// chooses the mode first.
func (c *coder[T]) intra(n, chromaTX int) (uv int, some bool) {
	t := c.t
	b := &t.b
	b.filter = 3
	if t.f.Key {
		c.bestIntra(t.row, t.col, n, 10)
	}
	c.kinds = 0
	if b.tx < 3 {
		c.kinds = kinds[b.mode]
	}
	some = c.transforms(0, int(b.tx), n, int(b.mode))
	least := math.MaxInt
	for i, mode := range [5]int{int(b.mode), 0, 9, 1, 2} {
		if i > 0 && mode == int(b.mode) {
			continue
		}
		s := c.intraSAD(1, chromaTX, n, t.row, t.col, mode, least)
		s += c.intraSAD(2, chromaTX, n, t.row, t.col, mode, least-min(s, least))
		if s < least {
			least, uv = s, mode
		}
	}
	for plane := 1; plane < 3; plane++ {
		some = c.transforms(plane, chromaTX, n, uv) || some
	}
	return uv, some
}

// transforms codes what the prediction of a block's plane leaves, and adds it
// again. For an intra mode it predicts too; -1 is for none.
func (c *coder[T]) transforms(plane, tx, n, mode int) (some bool) {
	t, e := c.t, c.t.e
	p, stride := e.pic.p[plane], e.pic.stride[plane]
	sx, sy, step := e.subX[plane], e.subY[plane], 4<<tx
	x0, y0 := t.col*8>>sx, t.row*8>>sy
	quant := &e.quants[0][min(plane, 1)]
	kind := 0
	if plane == 0 && mode >= 0 {
		kind = int(c.kinds)
	}
	k := 0
	for y := y0; y < min(y0+8<<n>>sy, e.high[plane]); y += step {
		for x := x0; x < min(x0+8<<n>>sx, e.wide[plane]); x += step {
			if mode >= 0 {
				c.edges(p, plane, tx, n, t.row, t.col, x, y, (x-x0)>>2)
				predict(mode, p[y*stride+x:], stride, step, &t.edges, t.top)
			}
			eob := c.quantize(plane, tx, kind, x, y, mode < 0, quant, c.levels[plane][k<<(4+2*tx):][:step*step])
			c.ends[plane][k] = uint16(eob)
			k++
			if eob > 0 {
				some = true
				addTransform(p[y*stride+x:], stride, &t.coef, tx, kind, eob, t.top)
			}
		}
	}
	return some
}

// quantize makes the levels of a transform block at (x, y), and leaves in
// t.coef what a decoder makes of them.
func (c *coder[T]) quantize(plane, tx, kind, x, y int, inter bool, quant *[2]int32, levels []int16) (eob int) {
	t, e := c.t, c.t.e
	n := 4 << tx
	src, p, stride := c.e.src.p[plane], e.pic.p[plane], e.pic.stride[plane]
	w, h := min(n, e.wide[plane]-x), min(n, e.high[plane]-y)
	sum := int32(0)
	for i := range n {
		row := c.diff[i*n:][:n]
		if i >= h {
			copy(row, c.diff[(h-1)*n:][:n])
			continue
		}
		a, b := src[(y+i)*stride+x:][:w], p[(y+i)*stride+x:][:w]
		for j, v := range a {
			d := int32(v) - int32(b[j])
			sum |= d
			row[j] = float32(d)
		}
		for j := w; j < n; j++ {
			row[j] = row[w-1]
		}
	}
	if sum == 0 {
		return 0
	}
	forward(c.diff[:n*n], c.half[:n*n], tx, kind)

	bias := float32(0.4)
	if inter {
		bias = 0.25
	}
	shift := tx / 3
	most := float32(int32(1)<<(7+t.depth) - 1)
	s := scans[tx][kind]
	scale := float32(int(1)<<shift) / float32(quant[1])
	clear(levels)
	for i := range n * n {
		at := s.at[i] & 1023
		v, q, by := c.diff[at], quant[1], scale
		if i == 0 {
			q = quant[0]
			by = float32(int(1)<<shift) / float32(q)
		}
		a := v * by
		if a < 0 {
			a = -a
		}
		if a += bias; a < 1 {
			continue
		}
		l := int32(min(a, most/float32(q)))
		if l == 0 {
			continue
		}
		eob = i + 1
		r := l * q >> shift
		if v < 0 {
			l, r = -l, -r
		}
		levels[at], t.coef[at] = int16(l), r
	}
	return eob
}

// waves are the outputs of the inverse transforms for each coefficient, over
// their energy: the forward ones for those that aren't a DCT.
var waves = func() (t [3][16][16]float32) {
	for size := range t {
		n := 4 << size
		for k := range n {
			var in, out [32]int32
			in[k] = 1 << 14
			line(size, true, in[:n], out[:n])
			sum := float64(0)
			for _, v := range out[:n] {
				sum += float64(v) * float64(v)
			}
			for i, v := range out[:n] {
				t[size][k][i] = float32(float64(v) * (1 << 14) / sum)
			}
		}
	}
	return t
}()

// secants are 1/(2 cos((i+1/2)π/n)) for n of 2 to 32.
var secants = func() (t [6][16]float32) {
	for i := 1; i < 6; i++ {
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

// forward is the inverse of addTransform.
func forward(v, room []float32, size, kind int) {
	n := 4 << size
	pass := func(adst bool, in, out []float32) {
		var line, more [32]float32
		by := 2 / float32(n)
		for y := range n {
			row := line[:n]
			copy(row, in[y*n:])
			if adst {
				for k := range n {
					sum := float32(0)
					for i, w := range waves[size][k][:n] {
						sum += w * row[i]
					}
					out[k*n+y] = sum
				}
				continue
			}
			cosines(row, more[:n], size+2)
			out[y] = row[0] * by * math.Sqrt2 / 2
			for k := 1; k < n; k++ {
				out[k*n+y] = row[k] * by
			}
		}
	}
	scale := float32(int(1) << min(4+size, 6))
	pass(kind&2 != 0, v, room)
	pass(kind&1 != 0, room, v)
	for i := range v {
		v[i] *= scale
	}
}

// Difference is the sum of the differences of the w x h samples at the beginning
// of a and b, whose lines are as and bs apart.
func Difference(a []uint8, as int, b []uint8, bs, w, h int) int { return difference(a, as, b, bs, w, h) }

// difference is the sum of the differences of w x h samples.
func difference[T sample](a []T, as int, b []T, bs, w, h int) (sum int) {
	if a, ok := any(a).([]uint8); ok && w&7 == 0 {
		b := any(b).([]uint8)
		const one, top = 1 * lanes, 0x100 * lanes
		for y := range h {
			a, b := a[y*as:][:w], b[y*bs:][:w]
			acc := uint64(0)
			for x := 0; x < w; x += 8 {
				u, v := binary.LittleEndian.Uint64(a[x:]), binary.LittleEndian.Uint64(b[x:])
				d, e := u&low|top-v&low, u>>8&low|top-v>>8&low
				n, m := ^d>>8&one, ^e>>8&one
				acc += (d&low ^ n*0xff) + n + (e&low ^ m*0xff) + m
			}
			sum += int(acc * lanes >> 48)
		}
		return sum
	}
	for y := range h {
		a, b := a[y*as:][:w], b[y*bs:][:w]
		for x, v := range a {
			d := int(v) - int(b[x])
			sum += max(d, -d)
		}
	}
	return sum
}

// far is how many samples a vector may go.
const far = 256

// at is the difference of the size x size samples at (x, y), as far as they
// are in the picture, and those v away in the reference; or none if these
// aren't all in it.
func (c *coder[T]) at(x, y, size int, v vector) int {
	src, ref := &c.e.src, c.e.ref
	w, h := min(size, src.w[0]-x), min(size, src.h[0]-y)
	if w <= 0 || h <= 0 {
		return 0
	}
	x1, y1 := x+int(v.x), y+int(v.y)
	if x1 < 0 || y1 < 0 || x1+w > src.w[0] || y1+h > src.h[0] || max(v.x, -v.x, v.y, -v.y) > far {
		return math.MaxInt32
	}
	return difference(src.p[0][y*src.stride[0]+x:], src.stride[0], ref.p[0][y1*ref.stride[0]+x1:], ref.stride[0], w, h)
}

// length is about what a vector's difference takes, in 256ths of a bit; in
// eighths of a sample.
func length(a, b vector) int32 {
	n := int32(256)
	for _, d := range [2]int{int(a.x) - int(b.x), int(a.y) - int(b.y)} {
		if d != 0 {
			n += 512 * int32(bits.Len(uint(max(d, -d)>>1)))
		}
	}
	return n
}

func whole(v vector) vector { return vector{v.y * 8, v.x * 8} }

// around goes from v to a better place, with crosses from size step on.
func (c *coder[T]) search(x, y, size, step int, v, from vector, cost int) (vector, int) {
	for ; step > 0; step >>= 1 {
		s := int16(step)
		for range 6 {
			best := v
			for _, d := range [4]vector{{0, s}, {0, -s}, {s, 0}, {-s, 0}} {
				u := vector{v.y + d.y, v.x + d.x}
				if n := c.weigh(c.at(x, y, size, u), length(whole(u), from)); n < cost {
					cost, best = n, u
				}
			}
			if best == v {
				break
			}
			v = best
		}
	}
	return v, cost
}

// motion plans a block of 64x64 by where its parts come from.
func (c *coder[T]) motion(row, col, stride int, costs *[4][64]int) {
	t, e := c.t, c.t.e
	const each = 8 << 8 // what a block takes besides its vector
	for y := 0; y < 8 && row+y < e.miRows; y += 2 {
		for x := 0; x < 8 && col+x < e.miCols; x += 2 {
			px, py := (col+x)*8, (row+y)*8
			f := (row+y)/2*stride + (col+x)/2
			var from vector
			tries := [4]vector{{}, c.e.field[f]}
			if col+x > t.colStart {
				tries[2] = c.e.field[f-1]
				from = whole(tries[2])
			}
			if row+y > 0 {
				tries[3] = c.e.field[f-stride]
			}
			v, cost := vector{}, math.MaxInt
			for i, u := range tries {
				if i > 0 && u == v {
					continue
				}
				if n := c.weigh(c.at(px, py, 16, u), length(whole(u), from)); n < cost {
					v, cost = u, n
				}
			}
			good := c.weigh(256*int(c.e.ac)/64, 0) // no more than the quantizer leaves
			if cost > good {
				v, cost = c.search(px, py, 16, 16, v, from, cost)
			}
			c.e.field[f] = v
			at := y<<3 | x
			for _, i := range [4]int{0, 1, 8, 9} {
				c.seeds[at|i] = v
			}
			cost += c.weigh(0, each)
			c.split[1][at] = false
			if cost > 4*good {
				var parts [4]vector
				sum := 0
				for i := range parts {
					qx, qy := px+i&1*8, py+i>>1*8
					u, n := v, c.weigh(c.at(qx, qy, 8, v), 256)
					u, n = c.search(qx, qy, 8, 2, u, whole(v), n)
					parts[i], sum = u, sum+n+c.weigh(0, each)
				}
				if sum < cost {
					c.split[1][at], cost = true, sum
					for i, k := range [4]int{0, 1, 8, 9} {
						c.seeds[at|k] = parts[i]
					}
				}
			}
			costs[1][at] = cost
		}
	}
	for n := 2; n < 4; n++ {
		size := 1 << n
		half := size >> 1
		for y := 0; y < 8 && row+y < e.miRows; y += size {
			for x := 0; x < 8 && col+x < e.miCols; x += size {
				at := y<<3 | x
				places := [4]int{at, at | half, at | half<<3, at | half<<3 | half}
				apart, split := 0, false
				for _, p := range places {
					if row+p>>3 < e.miRows && col+p&7 < e.miCols {
						apart += costs[n-1][p]
						split = split || c.split[n-1][p]
					}
				}
				c.split[n][at], costs[n][at] = true, apart
				if split || row+y+half >= e.miRows || col+x+half >= e.miCols {
					continue
				}
				for i, p := range places {
					v := c.seeds[p]
					if i > 0 && v == c.seeds[at] {
						continue
					}
					if n2 := c.weigh(c.at((col+x)*8, (row+y)*8, 8*size, v), each+1024); n2 <= costs[n][at] {
						c.split[n][at], costs[n][at] = false, n2
						c.seeds[at] = v
					}
				}
			}
		}
	}
}

// choose decides how a block is predicted in a picture that has a reference,
// and sets t.b. It is false for a block to predict from its own picture.
func (c *coder[T]) choose(at, n int) (bool, choice) {
	t, e, b := c.t, c.t.e, &c.t.b
	places := &near[sizeOf(n+1, n+1)]
	x, y, size := t.col*8, t.row*8, 8<<n
	w, h := min(size, e.wide[0]-x), min(size, e.high[0]-y)
	src := c.e.src.p[0][y*c.e.src.stride[0]+x:]
	pic := e.pic.p[0][y*e.pic.stride[0]+x:]

	list := t.candidates(at, places, 1, -1, false)
	nearest, second := t.precise(list[0]), t.precise(list[1])
	ch := choice{t.modeContext(at, places), nearest}
	probs := t.f.Probs.InterMode[ch.ctx][:]
	price := func(mode int) int32 { return pathsInter[mode-modeNearest].cost(probs) }

	cost, mode, move, sad := math.MaxInt, modeZero, vector{}, 0
	try := func(m int, v vector) {
		t.interBlock(0, 0, x, y, size, size, v, &kernels[0], false)
		s := difference(src, c.e.src.stride[0], pic, e.pic.stride[0], w, h)
		rate := price(m)
		if m == modeNew {
			rate += length(v, nearest)
		}
		if n := c.weigh(s, rate); n < cost {
			cost, mode, move, sad = n, m, v, s
		}
	}
	try(modeZero, vector{})
	if nearest != (vector{}) {
		try(modeNearest, nearest)
	}
	if second != nearest && second != (vector{}) {
		try(modeNear, second)
	}
	pixels := size * size
	if sad*64 > pixels*int(c.e.ac) {
		seed := whole(c.seeds[t.row&7<<3|t.col&7])
		if seed != nearest && seed != second && seed != (vector{}) {
			try(modeNew, seed)
		}
		for step := int16(4); step > 1; step >>= 1 {
			from := move
			for _, d := range [4]vector{{0, step}, {0, -step}, {step, 0}, {-step, 0}} {
				v := vector{from.y + d.y, from.x + d.x}
				if v == nearest || v == second || v == (vector{}) || max(v.x, -v.x, v.y, -v.y) > 8*far+64 {
					continue
				}
				try(modeNew, v)
			}
		}
	}
	if sad*24 > pixels*int(c.e.ac) {
		s, rate := c.bestIntra(t.row, t.col, n, 4)
		if c.weigh(s, rate) < cost {
			return false, ch
		}
	}
	b.ref[0], b.mode, b.move[0], b.filter = 1, uint8(mode), move, 0
	c.kinds = 0
	return true, ch
}
