package av1

import (
	"math"
	"math/bits"
)

// coder encodes a column of tiles.
type coder struct {
	e *Encoder
	w writer

	colStart, colEnd  int // of its tiles, in blocks of 8x8
	rowStart, rowEnd  int // of the tile
	bytes             []byte
	ends              []int         // of the tiles in bytes
	first             [atEnd]uint16 // the probabilities after the first tile
	aboveSome         [3][]uint8    // what tokens says, for each 4x4 samples
	leftSome          [3][16]uint8
	aboveParts        []uint8 // the sizes of the blocks, for each 8x8
	leftParts         [8]uint8
	row, col, size    int // of the block
	hasAbove, hasLeft bool

	// The plan for a block of 64x64: which blocks are split, by size and place,
	// and the vectors to begin with, in whole samples.
	split [4][64]bool
	seeds [64]vector

	edges  edges
	levels [3][1024]int16
	last   [3]int // how many levels can be other than 0
	coef   [1024]int32
	seen   [32 * 34]uint8
	wide   [4096]int32
	diff   [4096]float32
	freq   [4096]float32
	luma   [1024]int16
	try    [4096]uint8
	around [72 * 72]uint8
	half   [71 * 64]int32
}

func (c *coder) tile(row int) []byte {
	from := 0
	if row > 0 {
		from = c.ends[row-1]
	}
	return c.bytes[from:c.ends[row]]
}

// column makes the tiles from the column start to end.
func (c *coder) column(start, end int) {
	e := c.e
	c.colStart, c.colEnd = start, end
	c.bytes, c.ends = c.bytes[:0], c.ends[:0]
	for i := range c.aboveSome {
		c.aboveSome[i] = resized(c.aboveSome[i], 2*(end-start)+16)
	}
	c.aboveParts = resized(c.aboveParts, end-start+8)
	for i, from := range e.tileRow[:len(e.tileRow)-1] {
		c.rowStart, c.rowEnd = from*8, min(e.tileRow[i+1]*8, e.rows)
		for _, line := range c.aboveSome {
			empty(line)
		}
		clear(c.aboveParts)
		c.w.p = e.probs
		c.w.start()
		for row := c.rowStart; row < c.rowEnd; row += 8 {
			for i := range c.leftSome {
				empty(c.leftSome[i][:])
			}
			c.leftParts = [8]uint8{}
			for col := start; col < end; col += 8 {
				c.plan(row, col)
				c.partition(row, col, 3)
			}
		}
		if i == 0 {
			c.first = c.w.p
		}
		c.bytes = c.w.end(c.bytes)
		c.ends = append(c.ends, len(c.bytes))
	}
}

func resized(b []uint8, n int) []uint8 {
	if cap(b) < n {
		return make([]uint8, n)
	}
	return b[:n]
}

func empty(b []uint8) {
	for i := range b {
		b[i] = neutral
	}
}

// partition writes the block of 8<<n samples at (row, col) as it was planned.
func (c *coder) partition(row, col, n int) {
	if row >= c.rowEnd || col >= c.colEnd {
		return
	}
	size := 1 << n
	half := size >> 1
	above, left := c.aboveParts[col-c.colStart:][:size], c.leftParts[row&7:][:size]
	at := atPartition + 10*(4*n+int(above[0]>>n&1)+2*int(left[0]>>n&1))
	down, across := row+half < c.e.rows || n == 0, col+half < c.e.cols || n == 0
	// Chroma has no transform of 64x64.
	split := !down || !across || n > 0 && c.split[n][row&7<<3|col&7] || n == 3 && c.e.src.subX == 0
	switch {
	case down && across:
		k := 10
		if n == 0 {
			k = 4
		}
		c.w.symbol(at, k, 3*b2i(split))
	case down || across:
		// Only one of two ways to divide it is possible besides: how likely are
		// those that come to the same as a split?
		p := func(kinds ...int) (sum uint32) {
			for _, k := range kinds {
				if k < 9 {
					sum -= uint32(c.w.p[at+k])
				}
				if k > 0 {
					sum += uint32(c.w.p[at+k-1])
				} else {
					sum += 32768
				}
			}
			return sum
		}
		if across {
			c.w.chance(p(2, 3, 4, 6, 7, 9), 1)
		} else {
			c.w.chance(p(1, 3, 4, 5, 6, 8), 1)
		}
	}
	if split {
		for i := range 4 {
			c.partition(row+i>>1*half, col+i&1*half, n-1)
		}
		return
	}
	c.block(row, col, n)
	known := uint8(14 << n) // a larger block here would be split
	for i := range above {
		above[i], left[i] = known, known
	}
}

// block codes a block of 8<<n samples.
func (c *coder) block(row, col, n int) {
	e, w := c.e, &c.w
	c.row, c.col, c.size = row, col, n
	at := row*e.cols + col
	c.hasAbove, c.hasLeft = row > c.rowStart, col > c.colStart
	above, left := &info{}, &info{}
	if c.hasAbove {
		above = &e.infos[at-e.cols]
	}
	if c.hasLeft {
		left = &e.infos[at-1]
	}
	b := info{size: uint8(n)}
	tx := n + 1
	chroma := tx - e.src.subX

	var found motion
	mode := modeGlobal
	if !e.key {
		b.inter, mode = c.choose(&b, &found)
	}
	uv, alpha := predictDC, [2]int{}
	if b.inter {
		for plane := range 3 {
			c.interPlane(plane, b.move)
			c.transform(plane, [3]int{tx, chroma, chroma}[plane], true)
		}
	} else {
		if e.key {
			c.bestIntra(&b, n, len(tries))
		}
		c.edgesOf(e.pic, 0, tx)
		c.edges.predict(int(b.mode), tx, e.pic.p[0][row*8*e.pic.stride[0]+col*8:], e.pic.stride[0])
		c.transform(0, tx, false)
		uv, alpha = c.chroma(chroma, n)
	}
	b.skip = c.last == [3]int{}

	// The block in the order of the file.
	w.flag(atSkip+2*(b2i(above.skip)+b2i(left.skip)), b.skip)
	if !e.key {
		ctx := 0
		inner := b2i(c.hasAbove && !above.inter) + b2i(c.hasLeft && !left.inter)
		if c.hasAbove && c.hasLeft {
			ctx = [3]int{0, 1, 3}[inner]
		} else {
			ctx = 2 * inner
		}
		w.flag(atInter+2*ctx, b.inter)
	}
	switch {
	case b.inter:
		ctx := 1
		if above.inter || left.inter {
			ctx = 2
		}
		for _, k := range [3]int{0, 2, 3} { // the first of the references
			w.flag(atRef+(k*3+ctx)*2, false)
		}
		c.vector(&found, mode, b.move)
	default:
		if e.key {
			w.symbol(atKeyMode+(contexts[above.mode]*5+contexts[left.mode])*13, intraModes, int(b.mode))
		} else {
			w.symbol(atYMode+min(n+1, 3)*13, intraModes, int(b.mode))
		}
		angle := func(mode int) {
			if mode == predictV || mode == predictH {
				w.symbol(atAngle+(mode-1)*7, 7, 3)
			}
		}
		angle(int(b.mode))
		if n < 3 {
			w.symbol(atUV+(13+int(b.mode))*14, 14, uv)
		} else {
			w.symbol(atUV+int(b.mode)*14, 13, uv)
		}
		if uv == predictLuma {
			c.alphas(alpha)
		}
	}
	for plane := range 3 {
		size, sub := tx, 0
		if plane > 0 {
			size, sub = chroma, e.src.subX
		}
		units := 1 << size
		x, y := 2*(col-c.colStart)>>sub, 2*(row&7)>>sub
		above, left := c.aboveSome[plane][x:][:units], c.leftSome[plane][y:][:units]
		v := uint8(neutral)
		if !b.skip {
			v = c.tokens(size, plane > 0, b.inter, int(b.mode), c.levels[plane][:], c.last[plane], above, left)
		}
		empty(above)
		empty(left)
		for i := range min(units, 2*(e.cols-col)>>sub) {
			above[i] = v
		}
		for i := range min(units, 2*(e.rows-row)>>sub) {
			left[i] = v
		}
	}

	for y := range min(1<<n, e.rows-row) {
		line := e.infos[at+y*e.cols:][:min(1<<n, e.cols-col)]
		for x := range line {
			line[x] = b
		}
	}
}

// contexts are the groups of the intra modes, for the symbols of their
// neighbours.
var contexts = [intraModes]int{0, 1, 2, 3, 4, 4, 4, 4, 3, 0, 1, 2, 0}

// alphas writes how the chroma follows the luma.
func (c *coder) alphas(alpha [2]int) {
	sign := func(a int) int { return b2i(a < 0) + 2*b2i(a > 0) }
	u, v := sign(alpha[0]), sign(alpha[1])
	c.w.symbol(atAlphaSign, 8, u*3+v-1)
	if u != 0 {
		c.w.symbol(atAlpha+((u-1)*3+v)*16, 16, max(alpha[0], -alpha[0])-1)
	}
	if v != 0 {
		c.w.symbol(atAlpha+((v-1)*3+u)*16, 16, max(alpha[1], -alpha[1])-1)
	}
}

func (c *coder) place(plane int) (x, y int) {
	x, y = c.col*8, c.row*8
	if plane > 0 {
		x, y = x>>c.e.src.subX, y>>c.e.src.subX
	}
	return x, y
}

func (c *coder) interPlane(plane int, v vector) {
	x, y := c.place(plane)
	n := 8 << c.size
	if plane > 0 {
		n >>= c.e.src.subX
	}
	c.inter(plane, x, y, n, v)
}

// transform codes what the prediction leaves, and adds it again.
func (c *coder) transform(plane, tx int, inter bool) {
	p := c.e.pic
	x, y := c.place(plane)
	end := c.quantize(plane, tx, x, y, inter, c.levels[plane][:])
	c.last[plane] = end
	if end > 0 {
		c.addTransform(p.p[plane][y*p.stride[plane]+x:], p.stride[plane], tx, end)
	}
}

func (c *coder) edgesOf(p *planes, plane, tx int) {
	x, y := c.place(plane)
	wide, high := c.e.cols*8, c.e.rows*8
	if plane > 0 {
		wide, high = wide>>p.subX, high>>p.subX
	}
	c.collect(p.p[plane], p.stride[plane], x, y, 4<<tx, wide, high, c.hasAbove, c.hasLeft)
}

// chroma predicts and codes the chroma of an intra block: from its luma where
// that's better than a mean.
func (c *coder) chroma(tx, n int) (mode int, alpha [2]int) {
	e := c.e
	size := 4 << tx
	if n < 3 {
		x, y := c.place(0)
		c.shape(tx, x, y)
	}
	energy := 0
	for _, v := range c.luma[:size*size] {
		energy += int(v) * int(v)
	}
	for plane := 1; plane < 3; plane++ {
		if n == 3 || energy == 0 {
			break
		}
		x, y := c.place(plane)
		c.edgesOf(e.pic, plane, tx)
		mean := int(c.edges.mean(tx))
		w, h := min(size, e.src.w[plane]-x), min(size, e.src.h[plane]-y)
		sum := 0
		for i := range h {
			row, like := e.src.p[plane][(y+i)*e.src.stride[plane]+x:][:w], c.luma[i*size:]
			for j, v := range row {
				sum += (int(v) - mean) * int(like[j])
			}
		}
		// The best is where the squares are least: alpha is in eighths of the
		// luma, which is in eighths.
		a := (64*sum*2 + energy) / (2 * energy)
		if sum < 0 {
			a = -((-64*sum*2 + energy) / (2 * energy))
		}
		alpha[plane-1] = min(max(a, -16), 16)
		// It must save more than it takes to say.
		if saved := sum * alpha[plane-1] * 2 / 64; saved < energy*alpha[plane-1]*alpha[plane-1]/4096+size*size*8 {
			alpha[plane-1] = 0
		}
	}
	mode = predictDC
	if alpha != [2]int{} {
		mode = predictLuma
	}
	for plane := 1; plane < 3; plane++ {
		x, y := c.place(plane)
		c.edgesOf(e.pic, plane, tx)
		dst, stride := e.pic.p[plane][y*e.pic.stride[plane]+x:], e.pic.stride[plane]
		if a := alpha[plane-1]; a != 0 {
			c.fromLuma(tx, a, dst, stride)
		} else {
			c.edges.predict(predictDC, tx, dst, stride)
		}
		c.transform(plane, tx, false)
	}
	return mode, alpha
}

// weigh adds the cost of bits, in 256ths, to a sum of differences.
func (c *coder) weigh(sad int, bits int32) int { return sad<<8 + int(c.e.lambda)*int(bits)>>8 }

// tries are the intra modes, those that are likely first.
var tries = [...]int{predictDC, predictPaeth, predictV, predictH, predictSmooth, predictSmoothV, predictSmoothH}

// bestIntra sets b.mode to the best intra mode for the block of 8<<n samples
// at (c.row, c.col), and is its difference. It takes the samples around from
// the source, as those of the picture may not be there yet.
func (c *coder) bestIntra(b *info, n, modes int) int {
	e := c.e
	size := 8 << n
	x, y := c.col*8, c.row*8
	c.edgesOf(e.src, 0, n+1)
	w, h := min(size, e.width-x), min(size, e.height-y)
	src, least := e.src.p[0][y*e.src.stride[0]+x:], math.MaxInt
	for _, mode := range tries[:modes] {
		c.edges.predict(mode, n+1, c.try[:], size)
		if s := difference(src, e.src.stride[0], c.try[:], size, w, h); s < least {
			least, b.mode = s, uint8(mode)
		}
	}
	return least
}

// plan decides which parts of the 64x64 block at (row, col) are blocks of
// their own.
func (c *coder) plan(row, col int) {
	e := c.e
	var costs [4][64]int
	if !e.key {
		c.motion(row, col, &costs)
		return
	}
	var b info
	for n := range 3 + c.e.src.subX {
		size := 1 << n
		half := size >> 1
		for y := 0; y < 8 && row+y < e.rows; y += size {
			for x := 0; x < 8 && col+x < e.cols; x += size {
				at := y<<3 | x
				c.row, c.col = row+y, col+x
				c.hasAbove, c.hasLeft = c.row > c.rowStart, c.col > c.colStart
				whole := func() int { return c.weigh(c.bestIntra(&b, n, len(tries)), 12<<8) }
				if n == 0 {
					costs[n][at] = whole()
					continue
				}
				apart := costs[n-1][at] + costs[n-1][at|half] + costs[n-1][at|half<<3] + costs[n-1][at|half<<3|half]
				c.split[n][at], costs[n][at] = true, apart
				if row+y+half < e.rows && col+x+half < e.cols {
					if v := whole(); v <= apart && (n < 3 || v < c.plain()) {
						c.split[n][at], costs[n][at] = false, v
					}
				}
			}
		}
	}
}

// plain is what a block of 64x64 may cost to be one block: its transform has
// only the lower half of the frequencies.
func (c *coder) plain() int { return c.weigh(4096*int(quants[1][c.e.qi])/48+4096, 0) }

// farthest is how many samples a vector may go.
const farthest = 256

// at is the difference of the size x size samples at (x, y), as far as they
// are in the picture, and those v away in the reference; or a lot if these
// aren't all in it.
func (c *coder) at(x, y, size int, v vector) int {
	src, ref := c.e.src, c.e.ref
	w, h := min(size, src.w[0]-x), min(size, src.h[0]-y)
	if w <= 0 || h <= 0 {
		return 0
	}
	x1, y1 := x+int(v.x), y+int(v.y)
	if x1 < 0 || y1 < 0 || x1+w > src.w[0] || y1+h > src.h[0] || max(v.x, -v.x, v.y, -v.y) > farthest {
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

// search goes from v to a better place, with crosses from size step on.
func (c *coder) search(x, y, size, step int, v, from vector, cost int) (vector, int) {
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
func (c *coder) motion(row, col int, costs *[4][64]int) {
	e := c.e
	const each = 8 << 8 // what a block takes besides its vector
	for y := 0; y < 8 && row+y < e.rows; y += 2 {
		for x := 0; x < 8 && col+x < e.cols; x += 2 {
			px, py := (col+x)*8, (row+y)*8
			f := (row+y)/2*e.fieldStride + (col+x)/2
			var from vector
			tries := [4]vector{{}, e.field[f]}
			if col+x > c.colStart {
				tries[2] = e.field[f-1]
				from = whole(tries[2])
			}
			if row+y > 0 {
				tries[3] = e.field[f-e.fieldStride]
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
			good := c.weigh(256*int(quants[1][e.qi])/64, 0) // no more than the quantizer leaves
			if cost > good {
				v, cost = c.search(px, py, 16, 16, v, from, cost)
			}
			e.field[f] = v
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
	for n := 2; n < 3+c.e.src.subX; n++ {
		size := 1 << n
		half := size >> 1
		for y := 0; y < 8 && row+y < e.rows; y += size {
			for x := 0; x < 8 && col+x < e.cols; x += size {
				at := y<<3 | x
				places := [4]int{at, at | half, at | half<<3, at | half<<3 | half}
				apart, split := 0, false
				for _, p := range places {
					if row+p>>3 < e.rows && col+p&7 < e.cols {
						apart += costs[n-1][p]
						split = split || c.split[n-1][p]
					}
				}
				c.split[n][at], costs[n][at] = true, apart
				if split || row+y+half >= e.rows || col+x+half >= e.cols {
					continue
				}
				if n == 3 {
					apart = min(apart, c.plain())
				}
				for i, p := range places {
					v := c.seeds[p]
					if i > 0 && v == c.seeds[at] {
						continue
					}
					if whole := c.weigh(c.at((col+x)*8, (row+y)*8, 8*size, v), each+1024); whole <= apart {
						c.split[n][at], costs[n][at], apart = false, whole, whole
						c.seeds[at] = v
					}
				}
			}
		}
	}
}

// choose decides how a block is predicted in a picture that has a reference.
// It is false for a block to predict from its own picture.
func (c *coder) choose(b *info, found *motion) (bool, int) {
	e := c.e
	x, y, size := c.col*8, c.row*8, 8<<c.size
	w, h := min(size, e.width-x), min(size, e.height-y)
	src, pic := e.src.p[0][y*e.src.stride[0]+x:], e.pic.p[0][y*e.pic.stride[0]+x:]

	c.candidates(found)
	nearest, second := found.list[0].move, found.list[1].move
	written := c.w.cost(atNew+2*found.newCtx, 0)
	kept := c.w.cost(atNew+2*found.newCtx, 1)
	still, moves := c.w.cost(atGlobal, 0), c.w.cost(atGlobal, 1)
	prices := [4]int32{
		modeNearest: kept + moves + c.w.cost(atRefMV+2*found.refCtx, 0),
		modeNear:    kept + moves + c.w.cost(atRefMV+2*found.refCtx, 1),
		modeGlobal:  kept + still,
		modeNew:     written,
	}

	cost, mode, move, sad := math.MaxInt, modeGlobal, vector{}, 0
	try := func(m int, v vector) {
		c.inter(0, x, y, size, v)
		s := difference(src, e.src.stride[0], pic, e.pic.stride[0], w, h)
		rate := prices[m]
		if m == modeNew {
			rate += length(v, nearest)
		}
		if n := c.weigh(s, rate); n < cost {
			cost, mode, move, sad = n, m, v, s
		}
	}
	try(modeGlobal, vector{})
	if nearest != (vector{}) {
		try(modeNearest, nearest)
	}
	if second != nearest && second != (vector{}) {
		try(modeNear, second)
	}
	pixels := size * size
	step := int(quants[1][e.qi])
	if sad*64 > pixels*step {
		seed := whole(c.seeds[c.row&7<<3|c.col&7])
		if seed != nearest && seed != second && seed != (vector{}) {
			try(modeNew, seed)
		}
		for step := int16(4); step > 1; step >>= 1 {
			from := move
			for _, d := range [4]vector{{0, step}, {0, -step}, {step, 0}, {-step, 0}} {
				v := vector{from.y + d.y, from.x + d.x}
				if v == nearest || v == second || v == (vector{}) || max(v.x, -v.x, v.y, -v.y) > 8*farthest+64 {
					continue
				}
				try(modeNew, v)
			}
		}
	}
	if sad*24 > pixels*step && c.size < 3 {
		if c.weigh(c.bestIntra(b, c.size, 4), 12<<8) < cost {
			return false, 0
		}
		b.mode = 0
	}
	b.move, b.fresh = move, mode == modeNew
	return true, mode
}
