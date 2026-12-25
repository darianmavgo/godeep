package vp8

import (
	"errors"
	"image"
	"math"
	"time"
)

// Encoder writes VP8. It has the prediction and the reconstruction of a
// Decoder, so that both have the same pictures. It uses one earlier picture,
// one vector for each macroblock, and no segments.
type Encoder struct {
	Bitrate int // bits per second
	// Aside is whether the next picture is one that those after it don't build
	// on, so that it can be left out. A key picture never is.
	Aside bool

	d       Decoder // refs, workspace and probabilities
	src     image.YCbCr
	blocks  []codedBlock
	left    [9]uint8 // whether the blocks around have levels: 4 of Y, 2, 2 and Y2
	up      [][9]uint8
	count   tokenCount
	first   writer
	second  writer
	out     []byte
	q       quant
	qi      int
	lambda  int // what a bit costs, in 256ths of a sample's difference
	started bool
	debt    float64 // bits written beyond the bitrate
}

// codedBlock is what is written of a macroblock.
type codedBlock struct {
	ref      uint8
	kind     uint8 // of the vector
	skip     bool
	whole    bool // 16x16 modes, with a block for the DC levels
	luma     uint8
	chroma   uint8
	sub      [16]uint8
	delta    mv
	contexts [4]int
	levels   [25][16]int16 // Y, Cb, Cr, Y2, each in the order of the file
	n        [25]uint8     // behind the last that isn't 0
}

const (
	kindZero = iota
	kindNear
	kindNext
	kindNew
)

var errEncode = errors.New("vp8: no picture of 4:2:0 that can be written")

// Encode writes m, which is shown for about as long as gap. key asks for a
// picture that stands alone. The bytes are valid until the next call.
func (e *Encoder) Encode(m *image.YCbCr, key bool, gap time.Duration) (b []byte, isKey bool, err error) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	if m.SubsampleRatio != image.YCbCrSubsampleRatio420 || w <= 0 || h <= 0 || w > 16383 || h > 16383 || w*h > maxPixels || m.Rect.Min.X&1 != 0 || m.Rect.Min.Y&1 != 0 {
		return nil, false, errEncode
	}
	d := &e.d
	if key = key || !e.started || w != d.width || h != d.height; w != d.width || h != d.height {
		if err := d.resize(w, h); err != nil {
			return nil, false, err
		}
		e.blocks = make([]codedBlock, d.mbw*d.mbh)
		e.up = make([][9]uint8, d.mbw)
		e.src = *image.NewYCbCr(image.Rect(0, 0, 16*d.mbw, 16*d.mbh), image.YCbCrSubsampleRatio420)
		e.started = false
	}
	e.load(m)
	d.key = key
	if key {
		d.probs = probs{token: defaultTokenProb, yMode: defaultYModeProb, uvMode: defaultUVModeProb, mv: defaultMVProb}
	}

	// How many bits it should have, and which quantizer may give that.
	each := float64(max(e.Bitrate, 1000)) * min(max(gap.Seconds(), 1./120), 1)
	want := max(each/4, each-e.debt/12)
	if key {
		want = max(6*each, float64(e.Bitrate)/8)
	}
	if !e.started {
		perPixel := want / float64(w*h)
		e.qi = min(max(int(50-24*math.Log2(max(perPixel, 0.001))), 8), 110)
		e.debt = 0
	}
	aside := e.Aside && !key
	old := d.probs
	for try := 0; ; try++ {
		b = e.write()
		over := float64(8*len(b)) / want
		if try == 1 || over < 3 || e.qi >= 120 {
			e.debt = min(max(e.debt+float64(8*len(b))-each, -float64(e.Bitrate)/2), 2*float64(e.Bitrate))
			step := 12 * math.Log2(max(over, 0.01))
			if key { // those that follow need much less
				step = min(step, 0)
			}
			e.next(int(min(max(step, -5), 14)))
			break
		}
		d.probs = old
		e.next(int(16 * math.Log2(over)))
	}
	if aside {
		d.probs = old
	}
	d.refreshLast, d.refreshGolden, d.refreshAlt = !aside, key, key
	d.copyToGolden, d.copyToAlt = 0, 0
	d.updateRefs()
	e.started = true
	return b, key, nil
}

func (e *Encoder) next(step int) { e.qi = min(max(e.qi+step, 4), 127) }

// load copies m and goes on with its edges up to whole macroblocks.
func (e *Encoder) load(m *image.YCbCr) {
	plane := func(to []uint8, stride int, from []uint8, by, w, h int) {
		rows := len(to) / stride
		for y := range rows {
			row := to[y*stride:][:stride]
			if y >= h {
				copy(row, to[(h-1)*stride:][:stride])
				continue
			}
			n := copy(row, from[y*by:][:w])
			for x := n; x < stride; x++ {
				row[x] = row[n-1]
			}
		}
	}
	w, h, r := e.d.width, e.d.height, m.Rect.Min
	plane(e.src.Y, e.src.YStride, m.Y[m.YOffset(r.X, r.Y):], m.YStride, w, h)
	c := m.COffset(r.X, r.Y)
	plane(e.src.Cb, e.src.CStride, m.Cb[c:], m.CStride, (w+1)/2, (h+1)/2)
	plane(e.src.Cr, e.src.CStride, m.Cr[c:], m.CStride, (w+1)/2, (h+1)/2)
}

// write makes the picture with the quantizer e.qi, as bytes and in e.d.img.
func (e *Encoder) write() []byte {
	d := &e.d
	i := e.qi
	e.q = quant{
		y1: [2]uint16{dequantTableDC[i], dequantTableAC[i]},
		y2: [2]uint16{2 * dequantTableDC[i], max(8, dequantTableAC[i]*155/100)},
		uv: [2]uint16{dequantTableDC[min(i, 117)], dequantTableAC[i]},
	}
	e.lambda = 1 + int(e.q.y1[1])/7
	d.filterHeader = filterHeader{level: int8(i / 4)}
	d.img = d.free()
	clear(d.upMB)
	param := d.filterParam(int(d.filterHeader.level))
	intra, skipped := 0, 0
	for y := range d.mbh {
		d.leftMB = mb{}
		for x := range d.mbw {
			c := &e.blocks[y*d.mbw+x]
			e.code(c, x, y)
			f := &d.perMBFilterParams[y*d.mbw+x]
			*f = param
			f.inner = !c.skip || !c.whole
			if c.ref == refIntra {
				intra++
			}
			if c.skip {
				skipped++
			}
		}
	}
	if d.filterHeader.level != 0 {
		d.normalFilter()
	}

	// The probabilities that suit the levels.
	e.count = tokenCount{}
	e.residuals(&tokens{count: &e.count})
	w := &e.first
	w.init()
	bit := func(v bool) { w.bit(uniformProb, v) }
	if d.key {
		w.uint(0, 2)
	}
	bit(false) // no segments
	bit(false) // the normal filter
	w.uint(uint32(d.filterHeader.level), 6)
	w.uint(0, 3)
	bit(false) // the same for all kinds
	w.uint(0, 2)
	w.uint(uint32(e.qi), 7)
	w.uint(0, 5)
	if !d.key {
		w.uint(0, 2) // golden and the other stay what they are
		w.uint(0, 4)
		w.uint(0, 2)
	}
	next := d.key || !e.Aside
	bit(next) // the next one goes on with these probabilities
	if !d.key {
		bit(next) // and with this picture
	}
	for i := range d.probs.token {
		for j := range d.probs.token[i] {
			for k := range d.probs.token[i][j] {
				for l := range d.probs.token[i][j][k] {
					p, n := &d.probs.token[i][j][k][l], &e.count[i][j][k][l]
					change := tokenProbUpdateProb[i][j][k][l]
					better := betterProb(*p, n, change)
					if w.bit(change, better != *p); better != *p {
						w.uint(uint32(better), 8)
						*p = better
					}
				}
			}
		}
	}
	all := len(e.blocks)
	share := func(n int) uint8 { return uint8(min(max(256*n/all, 1), 255)) }
	skipProb, probIntra := share(all-skipped), share(intra)
	bit(true)
	w.uint(uint32(skipProb), 8)
	if !d.key {
		w.uint(uint32(probIntra), 8)
		w.uint(255, 8) // nothing is from the golden one
		w.uint(128, 8)
		w.uint(0, 2)
		for i := range mvUpdateProb {
			for _, p := range mvUpdateProb[i] {
				w.bit(p, false)
			}
		}
	}
	clear(d.upMB)
	for y := range d.mbh {
		d.leftMB = mb{}
		for x := range d.mbw {
			c := &e.blocks[y*d.mbw+x]
			w.bit(skipProb, c.skip)
			e.modes(w, c, x, probIntra)
		}
	}
	e.second.init()
	e.residuals(&tokens{w: &e.second, probs: &d.probs.token})

	one, two := w.end(), e.second.end()
	head := uint32(len(one))<<5 | 1<<4
	if !d.key {
		head |= 1
	}
	e.out = append(e.out[:0], byte(head), byte(head>>8), byte(head>>16))
	if d.key {
		e.out = append(e.out, 0x9d, 0x01, 0x2a, byte(d.width), byte(d.width>>8), byte(d.height), byte(d.height>>8))
	}
	e.out = append(e.out, one...)
	e.out = append(e.out, two...)
	return e.out
}

// betterProb is the probability that suits n, if saying so costs less than it
// saves, or old.
func betterProb(old uint8, n *[2]uint32, change uint8) uint8 {
	a, b := int(n[0]), int(n[1])
	if a+b == 0 {
		return old
	}
	p := min(max((256*a+(a+b)/2)/(a+b), 1), 255)
	cost := func(p int) int { return a*bitCost[p] + b*bitCost[256-p] }
	if cost(p)+8*256+bitCost[256-int(change)] < cost(int(old))+bitCost[change] {
		return uint8(p)
	}
	return old
}

// modes writes how a macroblock is predicted.
func (e *Encoder) modes(w *writer, c *codedBlock, mbx int, probIntra uint8) {
	d := &e.d
	if d.key {
		if w.bit(145, c.whole); c.whole {
			row := c.luma == predHE || c.luma == predTM
			if w.bit(156, row); row {
				w.bit(128, c.luma == predTM)
			} else {
				w.bit(163, c.luma == predVE)
			}
			for i := range 4 {
				d.upMB[mbx].pred[i], d.leftMB.pred[i] = c.luma, c.luma
			}
		} else {
			for i, mode := range c.sub {
				up, left := &d.upMB[mbx].pred[i&3], &d.leftMB.pred[i>>2]
				w.subMode(&predProb[*up][*left], mode)
				*up, *left = mode, mode
			}
		}
		w.chromaMode(&keyUVModeProb, c.chroma)
		return
	}
	if w.bit(probIntra, c.ref != refIntra); c.ref != refIntra {
		w.bit(255, false)
		for i := range 4 {
			w.bit(modeContext[c.contexts[i]][i], int(c.kind) != i)
			if int(c.kind) == i {
				break
			}
		}
		if c.kind == kindNew {
			w.vector(&d.probs.mv, c.delta)
		}
		return
	}
	p := &d.probs.yMode
	if w.bit(p[0], !c.whole || c.luma != predDC); !c.whole || c.luma != predDC {
		line := c.whole && c.luma != predTM
		if w.bit(p[1], !line); line {
			w.bit(p[2], c.luma == predHE)
		} else if w.bit(p[3], !c.whole); !c.whole {
			for _, mode := range c.sub {
				w.subMode(&subModeProb, mode)
			}
		}
	}
	w.chromaMode(&d.probs.uvMode, c.chroma)
}

// residuals goes through the levels of all macroblocks.
func (e *Encoder) residuals(t *tokens) {
	clear(e.up)
	for i := range e.blocks {
		c, x := &e.blocks[i], i%e.d.mbw
		if x == 0 {
			e.left = [9]uint8{}
		}
		up, left := &e.up[x], &e.left
		if c.skip {
			keepUp, keepLeft := up[8], left[8]
			*up, *left = [9]uint8{}, [9]uint8{}
			if !c.whole {
				up[8], left[8] = keepUp, keepLeft
			}
			continue
		}
		plane, first := planeY1SansY2, 0
		if c.whole {
			nz := t.block(planeY2, up[8]+left[8], &c.levels[24], 0, int(c.n[24]))
			up[8], left[8] = nz, nz
			plane, first = planeY1WithY2, 1
		}
		for n := range 16 {
			u, l := &up[n&3], &left[n>>2]
			nz := t.block(plane, *u+*l, &c.levels[n], first, int(c.n[n]))
			*u, *l = nz, nz
		}
		for n := range 8 {
			at := 4 + n>>2*2
			u, l := &up[at+n&1], &left[at+n>>1&1]
			nz := t.block(planeUV, *u+*l, &c.levels[16+n], 0, int(c.n[16+n]))
			*u, *l = nz, nz
		}
	}
}

// code decides how macroblock x, y is predicted, finds its levels, and puts
// into the picture what a decoder will have.
func (e *Encoder) code(c *codedBlock, x, y int) {
	d := &e.d
	d.prepareYBR(x, y)
	clear(d.coeff[:])
	d.nzACMask, d.nzDCMask = 0, 0
	m := &d.motion[(y+1)*(d.mbw+1)+x+1]
	*m = motion{}
	c.ref, c.whole, c.skip = refIntra, true, false
	cost := math.MaxInt
	if !d.key {
		cost = e.search(c, m, x, y)
	}
	if d.key || cost > 256*2*256+e.lambda*1024 { // it is worth looking for something else
		e.intra(c, m, x, y, cost)
	}
	if c.ref != refIntra {
		c.whole = true
		d.predictInter(m, x, y)
	}
	if c.whole {
		e.wholeLuma(c, x, y)
	}
	if c.ref == refIntra {
		e.chromaMode(c, x, y)
	}
	e.chroma(c, x, y)
	d.addChroma()
	any := uint8(0)
	for i, n := range c.n {
		if i == 24 && !c.whole {
			break
		}
		if i < 16 && c.whole && n == 1 {
			n = 0
		}
		any |= n
	}
	c.skip = any == 0
	d.store(x, y)
}

// difference is the sum of those of n by n samples to the prediction in the
// workspace.
func (e *Encoder) difference(from []uint8, stride, row, col, n int) (sum int) {
	for y := range n {
		a, b := from[y*stride:][:n], e.d.ybr[row+y][col:][:n]
		for x, v := range a {
			sum += abs(int(v) - int(b[x]))
		}
	}
	return sum
}

func (e *Encoder) lumaAt(x, y int) []uint8 { return e.src.Y[(y*e.src.YStride+x)*16:] }

// search finds the vector for a macroblock. Costs are differences times 256.
func (e *Encoder) search(c *codedBlock, m *motion, mbx, mby int) int {
	d := &e.d
	near, count := d.around(refLast, mbx, mby)
	c.contexts = count
	src, stride := e.lumaAt(mbx, mby), e.src.YStride
	ref := d.refs[refLast]
	luma := plane{ref.Y, ref.YStride, 16 * d.mbw, 16 * d.mbh}
	// at is the difference with v, given up beyond most.
	at := func(v mv, most int) int {
		x, y := 16*mbx+int(v.x)>>2, 16*mby+int(v.y)>>2
		if v.x&3 != 0 || v.y&3 != 0 || x < 0 || y < 0 || x+16 > luma.w || y+16 > luma.h {
			d.predict(ybrYY, ybrYX, 16, &luma, x, y, int(v.x)&3*2, int(v.y)&3*2)
			return e.difference(src, stride, ybrYY, ybrYX, 16)
		}
		sum := 0
		for j := range 16 {
			a, b := src[j*stride:][:16], luma.pix[(y+j)*luma.stride+x:][:16]
			for i, v := range a {
				sum += abs(int(v) - int(b[i]))
			}
			if sum > most {
				break
			}
		}
		return sum
	}
	mode := func(kind int) (bits int) {
		for i := range 4 {
			p := int(modeContext[count[i]][i])
			if i == kind {
				return bits + bitCost[p]
			}
			bits += bitCost[256-p]
		}
		return bits
	}
	best, cost, sum := mv{}, 0, 0
	use := func(kind int, v, delta mv) {
		c.kind, c.delta, best = uint8(kind), delta, v
	}
	sum = at(mv{}, math.MaxInt)
	cost = 256*sum + e.lambda*mode(kindZero)
	use(kindZero, mv{}, mv{})
	if sum > 256 {
		for i, v := range near[1:] {
			if v == (mv{}) {
				continue
			}
			if s := at(v, sum); 256*s+e.lambda*mode(1+i) < cost {
				sum, cost = s, 256*s+e.lambda*mode(1+i)
				use(1+i, v, mv{})
			}
		}
	}
	if sum > 2*256 {
		fixed := e.lambda * mode(kindNew)
		// Not further than a macroblock from the picture, nor than can be written.
		lo := mv{int16(-64*mbx - 60), int16(-64*mby - 60)}
		hi := mv{int16(64*(d.mbw-1-mbx) + 60), int16(64*(d.mbh-1-mby) + 60)}
		try := func(v mv) bool {
			delta := mv{v.x - near[0].x, v.y - near[0].y}
			if v.x < lo.x || v.x > hi.x || v.y < lo.y || v.y > hi.y || abs(int(delta.x)) > 1023 || abs(int(delta.y)) > 1023 {
				return false
			}
			price := fixed + e.lambda*vectorCost(delta)
			if price >= cost {
				return false
			}
			s := at(v, sum)
			if 256*s+price >= cost {
				return false
			}
			sum, cost = s, 256*s+price
			use(kindNew, v, delta)
			return true
		}
		whole := func(v mv) mv { return mv{(v.x + 2) &^ 3, (v.y + 2) &^ 3} }
		try(whole(near[0]))
		steps := []int16{64, 32, 16, 8, 4, 2, 1}
		for _, step := range steps {
			for range 8 {
				from := best
				if step >= 4 {
					from = whole(from)
				}
				better := false
				for _, by := range [4]mv{{step, 0}, {-step, 0}, {0, step}, {0, -step}} {
					better = try(from.plus(by)) || better
				}
				if !better {
					break
				}
			}
			if sum <= 256 {
				break
			}
		}
	}
	m.ref, c.ref = refLast, refLast
	m.zero = c.kind == kindZero
	for i := range m.mv {
		m.mv[i] = best
	}
	return cost
}

// intra looks for a prediction from the picture itself that costs less than
// cost, and takes it. One of 4 by 4 blocks is then done, all but its chroma.
func (e *Encoder) intra(c *codedBlock, m *motion, mbx, mby, cost int) {
	d := &e.d
	src, stride := e.lumaAt(mbx, mby), e.src.YStride
	taken := false
	take := func() {
		taken = true
		*m = motion{}
		c.ref = refIntra
	}
	extra := 0 // a picture's later ones go on better from others
	if !d.key {
		extra = e.lambda * 6 * 256
	}
	for _, mode := range [4]uint8{predDC, predVE, predHE, predTM} {
		predFunc16[checkTopLeftPred(mbx, mby, mode)](d, ybrYY, ybrYX)
		if s := 256*e.difference(src, stride, ybrYY, ybrYX, 16) + extra + e.lambda*2*256; s < cost {
			cost = s
			c.luma = mode
			take()
		}
	}
	if cost <= 256*256+extra {
		e.setModes(c, mbx)
		return
	}
	// The blocks go on from each other, so that they have to be done to know.
	saved := d.ybr
	var up, left [4]uint8
	up, left = d.upMB[mbx].pred, d.leftMB.pred
	sum := extra + e.lambda*2*256
	for n := range 16 {
		row, col := n&^3+ybrYY, n&3*4+ybrYX
		p := &subModeProb
		if d.key {
			p = &predProb[up[n&3]][left[n>>2]]
		}
		from := src[n&^3*stride+n&3*4:]
		best, least := uint8(0), math.MaxInt
		for mode := range uint8(nPred) {
			predFunc4[mode](d, row, col)
			if s := 256*e.difference(from, stride, row, col, 4) + e.lambda*subModeCost(p, mode); s < least {
				best, least = mode, s
			}
		}
		if sum += least; sum >= cost {
			break
		}
		c.sub[n], up[n&3], left[n>>2] = best, best, best
		predFunc4[best](d, row, col)
		e.transform(c, n, from, stride, row, col, 0, &e.q.y1, 16*n)
		d.addLuma(n)
	}
	if sum < cost {
		take()
		c.whole = false
		d.upMB[mbx].pred, d.leftMB.pred = up, left
		return
	}
	d.ybr = saved
	clear(d.coeff[:])
	d.nzACMask, d.nzDCMask = 0, 0
	if taken {
		e.setModes(c, mbx)
	}
}

func (e *Encoder) setModes(c *codedBlock, mbx int) {
	for i := range 4 {
		e.d.upMB[mbx].pred[i], e.d.leftMB.pred[i] = c.luma, c.luma
	}
}

// transform finds the levels of a block whose prediction is in the workspace,
// and leaves what a decoder makes of them in d.coeff. first is 1 if the DC
// coefficient, which is returned, goes elsewhere.
func (e *Encoder) transform(c *codedBlock, n int, src []uint8, stride, row, col, first int, q *[2]uint16, base int) int32 {
	var r [16]int32
	for y := range 4 {
		a, b := src[y*stride:][:4], e.d.ybr[row+y][col:][:4]
		a0, a1, a2, a3 := int32(a[0])-int32(b[0]), int32(a[1])-int32(b[1]), int32(a[2])-int32(b[2]), int32(a[3])-int32(b[3])
		p, s, t, u := (a0+a3)*8, (a1+a2)*8, (a1-a2)*8, (a0-a3)*8
		o := r[4*y:][:4]
		o[0], o[2] = p+s, p-s
		o[1] = (t*2217 + u*5352 + 14500) >> 12
		o[3] = (u*2217 - t*5352 + 7500) >> 12
	}
	for x := range 4 {
		p, s, t, u := r[x]+r[12+x], r[4+x]+r[8+x], r[4+x]-r[8+x], r[x]-r[12+x]
		r[x], r[8+x] = (p+s+7)>>4, (p-s+7)>>4
		r[4+x] = (t*2217+u*5352+12000)>>16 + int32(btou(u != 0))
		r[12+x] = (u*2217 - t*5352 + 51000) >> 16
	}
	if last := e.quantize(c, n, &r, first, q, base); last > first {
		e.d.nzACMask |= 1 << n
	}
	return r[0]
}

// quantize fills the levels of block n from r.
func (e *Encoder) quantize(c *codedBlock, n int, r *[16]int32, first int, q *[2]uint16, base int) int {
	last := 0
	levels, coeff := &c.levels[n], e.d.coeff[base:][:16]
	*levels = [16]int16{}
	round := int32(3) // of eighths
	if c.ref != refIntra {
		round = 2
	}
	for i := first; i < 16; i++ {
		z := zigzag[i]
		step := int32(q[btou(i > 0)])
		v := r[z]
		a := max(v, -v) + step*round>>3
		if a < step {
			continue
		}
		a = min(a/step, 2047)
		if v < 0 {
			a = -a
		}
		levels[i], coeff[z], last = int16(a), int16(min(max(a*step, -32768), 32767)), i+1
	}
	c.n[n] = uint8(last)
	return last
}

// wholeLuma does the luma of a macroblock with one prediction, which is in the
// workspace unless it is one of 16 by 16.
func (e *Encoder) wholeLuma(c *codedBlock, mbx, mby int) {
	d := &e.d
	if c.ref == refIntra {
		predFunc16[checkTopLeftPred(mbx, mby, c.luma)](d, ybrYY, ybrYX)
	}
	src, stride := e.lumaAt(mbx, mby), e.src.YStride
	var r [16]int32
	for n := range 16 {
		r[n] = e.transform(c, n, src[n&^3*stride+n&3*4:], stride, n&^3+ybrYY, n&3*4+ybrYX, 1, &e.q.y1, 16*n)
	}
	// The DC coefficients have a transform of their own.
	for y := range 4 {
		o := r[4*y:][:4]
		p, u, t, s := (o[0]+o[2])*4, (o[1]+o[3])*4, (o[1]-o[3])*4, (o[0]-o[2])*4
		o[0], o[1], o[2], o[3] = p+u+int32(btou(p != 0)), s+t, s-t, p-u
	}
	for x := range 4 {
		p, u, t, s := r[x]+r[8+x], r[4+x]+r[12+x], r[4+x]-r[12+x], r[x]-r[8+x]
		for i, v := range [4]int32{p + u, s + t, s - t, p - u} {
			r[4*i+x] = (v + int32(btou(v < 0)) + 3) >> 3
		}
	}
	e.quantize(c, 24, &r, 0, &e.q.y2, whtCoeffBase)
	d.inverseWHT16()
	for n := range 16 {
		if d.coeff[16*n] != 0 {
			d.nzDCMask |= 1 << n
		}
		d.addLuma(n)
	}
}

func (e *Encoder) chromaAt(x, y int) (cb, cr []uint8, stride int) {
	at := (y*e.src.CStride + x) * 8
	return e.src.Cb[at:], e.src.Cr[at:], e.src.CStride
}

// chromaMode finds the best mode for chroma and predicts it.
func (e *Encoder) chromaMode(c *codedBlock, mbx, mby int) {
	d := &e.d
	cb, cr, stride := e.chromaAt(mbx, mby)
	predict := func(mode uint8) {
		p := checkTopLeftPred(mbx, mby, mode)
		predFunc8[p](d, ybrBY, ybrBX)
		predFunc8[p](d, ybrRY, ybrRX)
	}
	least := math.MaxInt
	for i, mode := range [4]uint8{predDC, predVE, predHE, predTM} {
		predict(mode)
		s := 256*(e.difference(cb, stride, ybrBY, ybrBX, 8)+e.difference(cr, stride, ybrRY, ybrRX, 8)) + e.lambda*256*i
		if s < least {
			c.chroma, least = mode, s
		}
	}
	predict(c.chroma)
}

func (e *Encoder) chroma(c *codedBlock, mbx, mby int) {
	cb, cr, stride := e.chromaAt(mbx, mby)
	for n := range 4 {
		y, x := n>>1*4, n&1*4
		e.transform(c, 16+n, cb[y*stride+x:], stride, ybrBY+y, ybrBX+x, 0, &e.q.uv, bCoeffBase+16*n)
		e.transform(c, 20+n, cr[y*stride+x:], stride, ybrRY+y, ybrRX+x, 0, &e.q.uv, rCoeffBase+16*n)
	}
}
