package jxl

import (
	"math"
	"sync"
)

// correlation says how much of the X and B channels goes along with Y.
type correlation struct {
	factor   float32
	bx, bb   float32
	lfx, lfb int32
}

func newCorrelation() correlation        { return correlation{factor: 84, bb: 1} }
func (c *correlation) x(v int32) float32 { return c.bx + float32(v)/c.factor }
func (c *correlation) b(v int32) float32 { return c.bb + float32(v)/c.factor }
func (c *correlation) lfX() float32      { return c.x(c.lfx) }
func (c *correlation) lfB() float32      { return c.b(c.lfb) }

func readCorrelation(b *bitReader) correlation {
	c := newCorrelation()
	if b.bool() {
		return c
	}
	c.factor = float32(b.u32(val(84), val(256), plus(8, 2), plus(16, 258)))
	c.bx, c.bb = b.f16(), b.f16()
	check(absf(c.bx) <= 4 && absf(c.bb) <= 4, "the colours' correlation is out of range")
	c.lfx, c.lfb = int32(b.read(8))-128, int32(b.read(8))-128
	return c
}

const (
	manyNonzeros = 37  // contexts for how many numbers aren't 0
	manyDensity  = 458 // contexts for the numbers
	orders       = 13
)

// vardct is a frame made of blocks of frequencies.
type vardct struct {
	scale   uint32 // of all quantisers, in 65536ths
	lfScale uint32
	cfl     correlation

	lfLimits [3][]int32
	qfLimits []uint32
	lfCount  int
	contexts int
	context  []uint8

	bw, bh   int // in blocks
	lf       [3]*plane
	bucket   []uint8 // by the LF of each block
	kind     []uint8 // of the block; 128 is added where it begins
	quant    []uint16
	sharp    []uint8
	yx, yb   []int8 // for each 64×64
	tw       int
	planes   [3]*plane
	tables   [quantTables][]float32
	large    [3]*plane // the averages, as large as the picture
	sets     int       // of histograms
	passes   []passCodes
	coefs    [3][]int32
	full     [3][32 * 32]bool // which blocks aren't empty
	nonzeros [3][32]uint8
	v, tmp   []float32
}

type passCodes struct {
	order [orders * 3][]uint32
	codes *codes
}

var usualContext = []uint8{
	0, 1, 2, 2, 3, 3, 4, 5, 6, 6, 6, 6, 6,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
}

func readVarDCT(b *bitReader, f *frame) *vardct {
	d := &vardct{bw: f.bw, bh: f.bh}
	d.scale = b.u32(plus(11, 1), plus(11, 2049), plus(12, 4097), plus(16, 8193))
	d.lfScale = b.u32(val(16), plus(5, 1), plus(8, 1), plus(16, 1))
	d.lfCount, d.contexts, d.context = 1, 15, usualContext
	if !b.bool() {
		for i := range d.lfLimits {
			for range b.read(4) {
				v := unsign(b.u32(nbits(4), plus(8, 16), plus(16, 272), plus(32, 65808)))
				d.lfLimits[i] = append(d.lfLimits[i], v)
			}
			d.lfCount *= len(d.lfLimits[i]) + 1
		}
		for range b.read(4) {
			d.qfLimits = append(d.qfLimits, b.u32(nbits(2), plus(3, 4), plus(5, 12), plus(8, 44))+1)
		}
		n := d.lfCount * (len(d.qfLimits) + 1)
		check(n <= 64, "too many contexts")
		d.context = readClusters(b, 3*orders*n)
		d.contexts = 0
		for _, v := range d.context {
			d.contexts = max(d.contexts, int(v)+1)
		}
		check(d.contexts <= 16, "too many contexts")
	}
	d.cfl = readCorrelation(b)
	b.done()
	n := d.bw * d.bh
	if f.flags&flagLFFrame != 0 {
		p := f.d.lf[f.lfLevel]
		check(p != nil, "a frame of averages is missing")
		for i := range 3 {
			check(p[i].w == d.bw && p[i].h == d.bh, "a frame of averages has the wrong size")
			check(f.hs[i] == 0 && f.vs[i] == 0, "averages of smaller channels can't be used")
			d.lf[i] = p[i]
		}
	}
	for i := range 3 {
		w, h := d.bw>>f.hs[i], d.bh>>f.vs[i]
		if d.lf[i] == nil {
			d.lf[i] = newPlane(w, h)
		}
		d.planes[i] = newPlane(w*8, h*8)
	}
	d.bucket, d.kind, d.quant, d.sharp = make([]uint8, n), make([]uint8, n), make([]uint16, n), make([]uint8, n)
	for i := range d.kind {
		d.kind[i] = 127
	}
	d.tw = ceilDiv(d.bw, 8)
	d.yx, d.yb = make([]int8, d.tw*ceilDiv(d.bh, 8)), make([]int8, d.tw*ceilDiv(d.bh, 8))
	return d
}

// rect is the part of the picture, in blocks, that a group is for.
func (f *frame) rect(i, dim, across int) (x, y, w, h int) {
	x, y = i%across*dim, i/across*dim
	return x, y, min(dim, f.bw-x), min(dim, f.bh-y)
}

// lfFactors is what the averages in the file are to be multiplied by.
func (d *vardct) lfFactors(f *frame) (v [3]float32) {
	for i, q := range f.quant {
		v[i] = q * 65536 / (float32(d.scale) * float32(d.lfScale))
	}
	return
}

func over(limits []int32, v int32) (n int) {
	for _, t := range limits {
		if v > t {
			n++
		}
	}
	return
}

// lfGroup reads the averages of blocks.
func (d *vardct) lfGroup(f *frame, group, stream int, b *bitReader) {
	by := 1 / float32(uint32(1)<<b.read(2))
	x0, y0, w, h := f.rect(group, f.dim, f.lgw)
	list := make([]*channel, 3)
	order := [3]int{1, 0, 2}
	for i, c := range order {
		list[i] = &channel{w: w >> f.hs[c], h: h >> f.vs[c]}
	}
	decodeImage(b, list, stream, f.tree, f.d.depth.bits)
	k := d.lfFactors(f)
	for i, c := range order {
		s := list[i]
		for y := range s.h {
			out := d.lf[c].row(y0>>f.vs[c] + y)[x0>>f.hs[c]:]
			for x, v := range s.row(y) {
				out[x] = float32(v) * k[c] * by
			}
		}
	}
	if f.hs == [3]uint{} && f.vs == [3]uint{} {
		cx, cb := d.cfl.lfX(), d.cfl.lfB()
		for y := y0; y < y0+h; y++ {
			px, py, pb := d.lf[0].row(y), d.lf[1].row(y), d.lf[2].row(y)
			for x := x0; x < x0+w; x++ {
				px[x] += py[x] * cx
				pb[x] += py[x] * cb
			}
		}
	}
	if d.lfCount > 1 {
		at := func(c, x, y int) int32 { return list[[3]int{1, 0, 2}[c]].row(y >> f.vs[c])[x>>f.hs[c]] }
		for y := range h {
			for x := range w {
				n := over(d.lfLimits[0], at(0, x, y))
				n = n*(len(d.lfLimits[2])+1) + over(d.lfLimits[2], at(2, x, y))
				n = n*(len(d.lfLimits[1])+1) + over(d.lfLimits[1], at(1, x, y))
				d.bucket[(y0+y)*d.bw+x0+x] = uint8(n)
			}
		}
	}
}

// metadata reads what kinds of blocks there are and how coarse each one is.
func (d *vardct) metadata(f *frame, group, stream int, b *bitReader) {
	x0, y0, w, h := f.rect(group, f.dim, f.lgw)
	n := int(b.read(ceilLog2(uint32(w*h)))) + 1
	tw, th := ceilDiv(w, 8), ceilDiv(h, 8)
	list := []*channel{{w: tw, h: th, hs: 3, vs: 3}, {w: tw, h: th, hs: 3, vs: 3}, {w: n, h: 2}, {w: w, h: h}}
	decodeImage(b, list, stream, f.tree, f.d.depth.bits)
	for y := range th {
		o := (y0/8+y)*d.tw + x0/8
		for x := range tw {
			d.yx[o+x] = int8(max(-128, min(127, list[0].row(y)[x])))
			d.yb[o+x] = int8(max(-128, min(127, list[1].row(y)[x])))
		}
	}
	plain := f.hs == [3]uint{} && f.vs == [3]uint{}
	kinds, quants, used := list[2].row(0), list[2].row(1), 0
	for y := range h {
		sharp := list[3].row(y)
		for x := range w {
			at := (y0+y)*d.bw + x0 + x
			check(sharp[x] >= 0 && sharp[x] < 8, "a block's sharpness is out of range")
			d.sharp[at] = uint8(sharp[x])
			if d.kind[at] != 127 {
				continue
			}
			check(used < n && kinds[used] >= 0 && kinds[used] < blockKinds, "the kinds of blocks are wrong")
			k, q := kinds[used], 1+max(0, min(255, quants[used]))
			used++
			cx, cy := int(acrossOf[k]), int(downOf[k])
			check(plain || cx == 1 && cy == 1, "a block is too large for smaller channels")
			check(x+cx <= min(w, (x/32+1)*32) && y+cy <= min(h, (y/32+1)*32), "a block goes past its group")
			for i := range cy {
				for j := range cx {
					o := at + i*d.bw + j
					check(d.kind[o] == 127, "blocks lie on each other")
					d.kind[o], d.quant[o] = uint8(k), uint16(q)
				}
			}
			d.kind[at] |= 128
		}
	}
}

// smooth makes even the averages where they hardly differ.
func (f *frame) smooth() {
	d := f.vardct
	if f.flags&(flagNoSmooth|flagLFFrame) != 0 || d.bw <= 2 || d.bh <= 2 {
		return
	}
	for c := range 3 {
		if f.hs[c] != 0 || f.vs[c] != 0 {
			return
		}
	}
	const (
		side   = 0.20345139757231578
		corner = 0.0334829185968739
		centre = 1 - 4*(side+corner)
	)
	k := d.lfFactors(f)
	var out [3]*plane
	for c := range out {
		out[c] = &plane{d.bw, d.bh, append([]float32(nil), d.lf[c].pix...)}
		k[c] = 1 / k[c]
	}
	for y := 1; y < d.bh-1; y++ {
		for x := 1; x < d.bw-1; x++ {
			gap := float32(0.5)
			var s [3]float32
			i := y*d.bw + x
			for c := range s {
				p := d.lf[c].pix
				a, b, e := p[i-d.bw-1:][:3], p[i-1:][:3], p[i+d.bw-1:][:3]
				s[c] = b[1]*centre + (a[1]+b[0]+b[2]+e[1])*side + (a[0]+a[2]+e[0]+e[2])*corner
				gap = max(gap, absf(s[c]-b[1])*k[c])
			}
			by := max(0, 3-4*gap)
			for c := range s {
				v := d.lf[c].pix[i]
				out[c].pix[i] = v + (s[c]-v)*by
			}
		}
	}
	d.lf = out
}

// One kind of block for each order that numbers can come in.
var orderKind = [orders]int{blockDCT, blockIdentity, block16, block32, block8x16, block8x32, block16x32, block64, block32x64, block128, block64x128, block256, block128x256}

var orderOnce [orders]sync.Once
var orderList [orders][]uint32

// naturalOrder is a zigzag from low to high frequencies.
func naturalOrder(i int) []uint32 {
	orderOnce[i].Do(func() {
		k := orderKind[i]
		cx, cy := int(acrossOf[k]), int(downOf[k])
		w, s := cx*8, cx/cy
		out := make([]uint32, cx*cy*64)
		n := cx * cy
		put := func(x, y int, low bool) {
			if y%s != 0 {
				return
			}
			y /= s
			if low && x < cx && y < cy {
				out[y*cx+x] = uint32(y*w + x)
				return
			}
			out[n] = uint32(y*w + x)
			n++
		}
		for i := range w {
			for j := range i + 1 {
				if i%2 != 0 {
					put(i-j, j, true)
				} else {
					put(j, i-j, true)
				}
			}
		}
		for i := w - 2; i >= 0; i-- {
			for j := range i + 1 {
				x, y := w-1-(i-j), w-1-j
				if i%2 != 0 {
					x, y = y, x
				}
				put(x, y, false)
			}
		}
		orderList[i] = out
	})
	return orderList[i]
}

var usualOnce [quantTables]sync.Once
var usualTable [quantTables][]float32

// global reads what all groups need.
func (d *vardct) global(f *frame, b *bitReader) {
	if b.bool() {
		for i := range d.tables {
			d.tables[i] = d.usual(i)
		}
	} else {
		for i := range d.tables {
			if b.peek(3) == quantUsual {
				b.skip(3)
				d.tables[i] = d.usual(i)
				continue
			}
			q := readQuantiser(b, f, i, 1+3*f.lgw*f.lgh+i)
			d.tables[i] = q.weights(i)
			b.done()
		}
	}
	groups := f.gw * f.gh
	d.sets = int(b.read(ceilLog2(uint32(groups)))) + 1
	for range f.passes {
		var p passCodes
		used := b.u32(val(0x5f), val(0x13), val(0), nbits(13))
		for i := range p.order {
			p.order[i] = naturalOrder(i / 3)
		}
		if used != 0 {
			c := readCodes(b, 8, true)
			r := newReader(c, b, 0)
			for o := range orders {
				if used>>o&1 == 0 {
					continue
				}
				plain := naturalOrder(o)
				for i := range 3 {
					list := permutation(b, r, len(plain), len(plain)/64)
					mine := make([]uint32, len(plain))
					for j, k := range list {
						mine[j] = plain[k]
					}
					p.order[o*3+i] = mine
				}
			}
			r.end(b)
		}
		p.codes = readCodes(b, d.sets*d.contexts*(manyNonzeros+manyDensity), true)
		// Damaged files can lead a little past the end.
		p.codes.clusters = append(p.codes.clusters, make([]uint8, 512)...)
		d.passes = append(d.passes, p)
		b.done()
	}
	b.done()
	for c := range d.coefs {
		d.coefs[c] = make([]int32, f.dim*f.dim)
	}
	d.v, d.tmp = make([]float32, 3*256*256), make([]float32, 256*256+8*256)
}

func (d *vardct) usual(i int) []float32 {
	usualOnce[i].Do(func() { usualTable[i] = usual[i].weights(i) })
	return usualTable[i]
}

var frequency = [64]uint16{
	0, 0, 2, 4, 6, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 28, 30, 30, 32, 32, 34, 34, 36, 36,
	38, 38, 40, 40, 42, 42, 44, 44, 46, 46, 46, 46, 48, 48, 48, 48, 50, 50, 50, 50, 52, 52, 52, 52,
	54, 54, 54, 54, 56, 56, 56, 56, 58, 58, 58, 58, 60, 60, 60, 60,
}

var density = [64]uint16{
	0, 0, 62, 124, 124, 186, 186, 186, 186, 246, 246, 246, 246, 304, 304, 304, 304, 304, 304,
	304, 304, 360, 360, 360, 360, 360, 360, 360, 360, 360, 360, 360, 360, 412, 412, 412, 412, 412,
	412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412, 412,
	412, 412, 412, 412, 412, 412, 412,
}

// start makes ready for the passes of a group.
func (d *vardct) start(f *frame, group int) {
	for c := range d.coefs {
		clear(d.coefs[c])
		clear(d.full[c][:])
	}
}

// pass reads one pass of a group.
func (d *vardct) pass(f *frame, group, pass int, b *bitReader) {
	set := int(b.read(ceilLog2(uint32(d.sets))))
	check(set < d.sets, "a set of codes isn't there")
	p := &d.passes[pass]
	r := newReader(p.codes, b, 0)
	base := set * d.contexts * (manyNonzeros + manyDensity)
	shift := uint(0)
	if pass < len(f.shift) {
		shift = f.shift[pass]
	}
	x0, y0, w, h := f.rect(group, f.dim/8, f.gw)
	at := 0 // of the block's numbers
	for y := range h {
		row := (y0+y)*d.bw + x0
		for x, k := range d.kind[row : row+w] {
			if k < 128 {
				continue
			}
			k &= 127
			cx, blocks := int(acrossOf[k]), int(acrossOf[k])*int(downOf[k])
			log, size, shape := log2(blocks), blocks*64, int(shapeOf[k])
			q, q1 := uint32(d.quant[row+x]), 0
			for _, t := range d.qfLimits {
				if q > t {
					q1++
				}
			}
			for _, c := range [3]int{1, 0, 2} {
				sx, sy := x>>f.hs[c], y>>f.vs[c]
				if sx<<f.hs[c] != x || sy<<f.vs[c] != y {
					continue
				}
				near := &d.nonzeros[c]
				guess := 32
				switch {
				case sx == 0 && sy > 0:
					guess = int(near[0])
				case sx > 0 && sy == 0:
					guess = int(near[sx-1])
				case sx > 0:
					guess = (int(near[sx]) + int(near[sx-1]) + 1) / 2
				}
				if guess >= 8 {
					guess = 4 + min(guess, 64)/2
				}
				i := [3]int{1, 0, 2}[c]*orders + shape
				i = (i*(len(d.qfLimits)+1)+q1)*d.lfCount + int(d.bucket[row+x])
				context := int(d.context[i])
				n := int(r.read(b, base+guess*d.contexts+context))
				check(n+blocks <= size, "a block has too many numbers")
				left := uint8((n + blocks - 1) >> log)
				for i := range cx {
					near[sx+i] = left
				}
				if n == 0 {
					continue
				}
				d.full[c][y*32+x] = true
				from := base + d.contexts*manyNonzeros + manyDensity*context
				order, out := p.order[shape*3+c][:size], d.coefs[c][at:at+size]
				before := 1
				if n > size/16 {
					before = 0
				}
				for k := blocks; k < size; k++ {
					v := r.read(b, from+int(density[(n+blocks-1)>>log&63])+int(frequency[k>>log&63])+before)
					if v == 0 {
						before = 0
						continue
					}
					before = 1
					out[order[k]] += unsign(v) << shift
					if n--; n == 0 {
						break
					}
				}
				check(n == 0, "a block's numbers don't end")
			}
			at += size
		}
		enough(b.left() >= 0)
	}
	r.end(b)
}

// finish makes the samples of a group whose passes have been read.
func (d *vardct) finish(f *frame, group int) {
	scale := 65536 / float32(d.scale)
	byX, byB := float32(math.Pow(0.8, float64(f.xScale)-2)), float32(math.Pow(0.8, float64(f.bScale)-2))
	bias := f.d.quantBias
	x0, y0, w, h := f.rect(group, f.dim/8, f.gw)
	var lf [32 * 32]float32
	at := 0
	for y := range h {
		row := (y0+y)*d.bw + x0
		for x, k := range d.kind[row : row+w] {
			if k < 128 {
				continue
			}
			k &= 127
			cx, cy := int(acrossOf[k]), int(downOf[k])
			size := cx * cy * 64
			tile := (y0+y)/8*d.tw + (x0+x)/8
			ccX, ccB := d.cfl.x(int32(d.yx[tile])), d.cfl.b(int32(d.yb[tile]))
			step := scale / float32(d.quant[row+x])
			steps := [3]float32{step * byX, step, step * byB}
			table := d.tables[tableOf[k]]
			some := [3]bool{}
			for c := range 3 {
				v := d.v[c*65536:][:size]
				clear(v)
				if !d.full[c][y*32+x] {
					continue
				}
				some[c] = true
				t := table[c*size:][:size]
				for i, q := range d.coefs[c][at:][:size] {
					if q == 0 {
						continue
					}
					n := float32(q)
					if q == 1 || q == -1 {
						n *= bias[c]
					} else {
						n -= bias[3] / n
					}
					v[i] = n * t[i] * steps[c]
				}
			}
			if some[1] {
				vx, vy, vb := d.v[:size], d.v[65536:][:size], d.v[2*65536:][:size]
				for i, v := range vy {
					vx[i] += ccX * v
					vb[i] += ccB * v
				}
				some = [3]bool{true, true, true}
			}
			at += size
			for c := range 3 {
				if x>>f.hs[c]<<f.hs[c] != x || y>>f.vs[c]<<f.vs[c] != y {
					continue
				}
				bx, by := (x0+x)>>f.hs[c], (y0+y)>>f.vs[c]
				for i := range cy {
					copy(lf[i*cx:][:cx], d.lf[c].row(by + i)[bx:])
				}
				p := d.planes[c]
				o := by*8*p.w + bx*8
				if size == 64 && !some[c] { // one colour
					for i := range 8 {
						out := p.pix[o+i*p.w:][:8]
						for j := range out {
							out[j] = lf[0]
						}
					}
					continue
				}
				v := d.v[c*65536:][:size]
				if !samples(v, d.tmp, lf[:cx*cy], int(k)) {
					for i := range cy * 8 {
						copy(p.pix[o+i*p.w:][:cx*8], v[i*cx*8:])
					}
					continue
				}
				for i := range cy * 8 {
					out := p.pix[o+i*p.w:][:cx*8]
					for j := range out {
						out[j] = v[j*cy*8+i]
					}
				}
			}
		}
	}
}

// coarse makes the samples of a group from nothing but the averages.
func (d *vardct) coarse(f *frame, group int) {
	x0, y0, w, h := f.rect(group, f.dim/8, f.gw)
	for c, p := range d.planes {
		if d.large[c] == nil {
			d.large[c] = enlarge(d.lf[c], 8, f.d.up[2])
		}
		hs, vs := f.hs[c], f.vs[c]
		for y := y0 >> vs * 8; y < (y0+h)>>vs*8; y++ {
			copy(p.row(y)[x0>>hs*8:(x0+w)>>hs*8], d.large[c].row(y)[x0>>hs*8:])
		}
	}
}

// sigma says for each block how much the filter for edges is to do there.
func (d *vardct) sigma(f *frame) *plane {
	r := &f.frameHeader.filter
	p := newPlane(d.bw, d.bh)
	for i := range p.pix {
		s := r.quantMul / (float32(d.scale) / 65536 * float32(d.quant[i]) * inverseBase) * r.sharp[d.sharp[i]]
		p.pix[i] = 1 / min(s, -1e-4)
	}
	return p
}
