package soft

import (
	"errors"
	"math"
	"time"

	"godeep/pkg/h26x"
	"godeep/pkg/vp9"
)

// Encoder writes VP9. It has the prediction and the reconstruction of a
// Decoder, so that both have the same pictures. Its pictures refer to the one
// before, in square blocks of 8x8 to 64x64 samples with the largest transform
// that fits.
type Encoder struct {
	Bitrate int // bits per second
	// Quantizer is 1 to 255, or 0 for what Bitrate needs.
	Quantizer int
	// Aside is whether the next picture is one that those after it don't build
	// on, so that it can be left out. It needs Layered, and a key picture never is.
	Aside bool
	// Layered is whether some are, which keeps the others apart from them.
	Layered bool
	// Run is a Decoder's.
	Run func(n int, f func(i int))

	low  encoder[uint8]
	high encoder[uint16]
}

// Source is a picture to encode. Its planes have the depth's bits in their low
// ones, and Chroma's columns and rows are halved with SubX and SubY.
type Source[T uint8 | uint16] struct {
	Width, Height, Depth int
	SubX, SubY           int
	Color                h26x.Color
	Planes               [3][]T
	Stride               [3]int
}

var errEncode = errors.New("vp9: no picture that can be written")

// Encode writes m, which is shown for about as long as gap. key asks for a
// picture that stands alone. The bytes are valid until the next call.
func (e *Encoder) Encode(m *Source[uint8], key bool, gap time.Duration) (b []byte, isKey bool, err error) {
	if m.Depth != 8 {
		return nil, false, errEncode
	}
	e.low.eng.filter, e.low.eng.copy = filterBytes, copyBytes
	return e.low.encode(e, m, key, gap)
}

// EncodeDeep is Encode for more than 8 bits a sample.
func (e *Encoder) EncodeDeep(m *Source[uint16], key bool, gap time.Duration) (b []byte, isKey bool, err error) {
	if m.Depth != 10 && m.Depth != 12 {
		return nil, false, errEncode
	}
	e.high.eng.filter, e.high.eng.copy = filterWords(1<<m.Depth-1), copyWords
	return e.high.encode(e, m, key, gap)
}

type encoder[T sample] struct {
	eng     engine[T]
	f       vp9.Frame
	probs   vp9.Probs // that the stream has now
	src     planes[T]
	spare   *planes[T]
	ref     *planes[T]
	coders  []*coder[T]
	field   []vector // the 16x16 blocks' vectors, in whole samples
	depth   int
	started bool
	layered bool
	inter   bool // the last picture was no key picture
	qi      int
	debt    float64 // bits written beyond the bitrate
	out     []byte
	ac      int32
	lambda  int32 // what a bit costs, in 256ths of a sample's difference
}

func (e *encoder[T]) encode(o *Encoder, m *Source[T], key bool, gap time.Duration) (b []byte, isKey bool, err error) {
	w, h := m.Width, m.Height
	if w <= 0 || h <= 0 || w > mostWide || h > mostWide || w*h > mostSamples || m.SubX>>1 != 0 || m.SubY>>1 != 0 {
		return nil, false, errEncode
	}
	for i := range 3 {
		pw, ph := w, h
		if i > 0 {
			pw, ph = (w+m.SubX)>>m.SubX, (h+m.SubY)>>m.SubY
		}
		if m.Stride[i] < pw || len(m.Planes[i]) < (ph-1)*m.Stride[i]+pw {
			return nil, false, errEncode
		}
	}
	g := &e.eng
	if g.width != w || g.height != h || g.subX[1] != m.SubX || g.subY[1] != m.SubY || e.depth != m.Depth {
		g.resize(w, h, m.SubX, m.SubY)
		e.depth = m.Depth
		e.src, e.spare, e.ref = *g.newPlanes(), g.newPlanes(), g.newPlanes()
		e.field = make([]vector, 16*g.superCols*g.superRows)
		e.started = false
	}
	key = key || !e.started || e.layered && !o.Layered
	e.layered = o.Layered
	e.load(m)

	run := o.Run
	if run == nil {
		run = func(n int, f func(int)) {
			for i := range n {
				f(i)
			}
		}
	}
	aside := o.Aside && o.Layered && !key
	head := &vp9.Header{Key: key, Show: true, Resilient: o.Layered, Depth: m.Depth, Color: m.Color, SubX: m.SubX, SubY: m.SubY,
		Width: w, Height: h, RefreshCtx: !o.Layered && !aside, Parallel: true, TXMode: 3}
	if m.Depth > 8 {
		head.Profile = 2
	}
	if m.SubX&m.SubY == 0 {
		head.Profile++
	}
	for 64<<head.TileCols < g.superCols {
		head.TileCols++
	}
	for head.TileCols < 3 && g.superCols>>(head.TileCols+1) >= 4 {
		head.TileCols++
	}
	if key || o.Layered {
		e.probs = vp9.DefaultProbs()
	}
	e.f = vp9.Frame{Header: head, PrevMotion: !key && !o.Layered && e.inter}

	// How many bits it should have, and which quantizer may give that.
	each := float64(max(o.Bitrate, 1000)) * min(max(gap.Seconds(), 1./120), 1)
	want := max(each/4, each-e.debt/12)
	if key {
		want = max(6*each, float64(o.Bitrate)/8)
	}
	if !e.started {
		perPixel := want / float64(w*h)
		e.qi = min(max(int(110-48*math.Log2(max(perPixel, 0.001))), 20), 230)
		e.debt = 0
	}
	refresh := uint32(1)
	if key {
		refresh = 0xff
	} else if aside {
		refresh = 0
	}
	for try := 0; ; try++ {
		if o.Quantizer > 0 {
			e.qi = min(o.Quantizer, 255)
		}
		b = e.write(run, refresh)
		over := float64(8*len(b)) / want
		if o.Quantizer > 0 {
			break
		}
		if try == 1 || over < 3 || e.qi >= 240 {
			e.debt = min(max(e.debt+float64(8*len(b))-each, -float64(o.Bitrate)/2), 2*float64(o.Bitrate))
			step := 24 * math.Log2(max(over, 0.01))
			if key { // those that follow need much less
				step = min(step, 0)
			}
			e.next(int(min(max(step, -10), 28)))
			break
		}
		e.next(int(32 * math.Log2(over)))
	}
	if !o.Layered && !aside {
		e.probs = e.f.Probs
	}
	if !aside {
		e.ref, e.spare = g.pic, e.ref
	}
	g.infos, g.oldInfos = g.oldInfos, g.infos
	e.started, e.inter = true, !key
	return b, key, nil
}

func (e *encoder[T]) next(step int) { e.qi = min(max(e.qi+step, 8), 255) }

// newPlanes makes the samples of a picture as large as the last.
func (e *engine[T]) newPlanes() *planes[T] {
	p := &planes[T]{subX: e.subX[1], subY: e.subY[1]}
	for i := range p.p {
		x, y := e.subX[i], e.subY[i]
		p.stride[i] = e.superCols * 64 >> x
		p.w[i], p.h[i] = (e.width+x)>>x, (e.height+y)>>y
		p.p[i] = make([]T, p.stride[i]*(e.superRows*64>>y)+64)
	}
	return p
}

// load copies m and goes on with its edges up to whole blocks of 64x64.
func (e *encoder[T]) load(m *Source[T]) {
	for i, to := range e.src.p {
		stride, w, h := e.src.stride[i], e.src.w[i], e.src.h[i]
		for y := range (len(to) - 64) / stride {
			row := to[y*stride:][:stride]
			if y >= h {
				copy(row, to[(h-1)*stride:][:stride])
				continue
			}
			copy(row, m.Planes[i][y*m.Stride[i]:][:w])
			last := row[w-1]
			for x := w; x < stride; x++ {
				row[x] = last
			}
		}
	}
}

// write makes the picture with the quantizer e.qi.
func (e *encoder[T]) write(run func(int, func(int)), refresh uint32) []byte {
	g, f := &e.eng, &e.f
	f.Probs = e.probs
	f.QIndex = uint32(e.qi)
	table := &ac8Bits
	switch f.Depth {
	case 10:
		table = &ac10Bits
	case 12:
		table = &ac12Bits
	}
	e.ac = int32(table[e.qi])
	// As libvpx's vp9_pick_filter_level does without a search.
	level := (int(e.ac)>>(f.Depth-8)*20723 + 1015158) >> 18
	if f.Key {
		level -= 4
	}
	f.Level = uint32(min(max(level, 0), 63))
	e.lambda = int32(256 * (0.0418*float64(e.ac)/4 + 2.4107*float64(int(1)<<(f.Depth-8))))

	clear(g.aboveParts)
	clear(g.aboveModes)
	for i := range g.aboveSome {
		clear(g.aboveSome[i])
	}
	g.pic = e.spare
	for i := range g.refs {
		g.refs[i], g.scales[i] = e.ref, scale{}
	}
	g.shift = uint(f.Depth - 8)
	g.lossless = false
	g.tables(f)

	cols := 1 << f.TileCols
	for len(e.coders) < cols {
		e.coders = append(e.coders, &coder[T]{e: e, t: &tile[T]{e: g}})
	}
	coders := e.coders[:cols]
	run(cols, func(i int) {
		c := coders[i]
		t := c.t
		t.f, t.depth, t.top = f, f.Depth, 1<<f.Depth-1
		t.own = vp9.Counts{}
		t.counts = &t.own
		c.ops = c.ops[:0]
		t.colStart, t.colEnd = (i*g.superCols>>f.TileCols)*8, min(((i+1)*g.superCols>>f.TileCols)*8, g.miCols)
		for row := 0; row < g.miRows; row += 8 {
			t.leftParts, t.leftSome, t.leftModes = [8]uint8{}, [3][16]uint8{}, [16]uint8{}
			for col := t.colStart; col < t.colEnd; col += 8 {
				c.plan(row, col)
				c.partition(row, col, 3)
			}
		}
	})
	if f.Level > 0 {
		g.smoothAll(run, func() {})
	}

	for _, c := range coders {
		f.Counts.Add(&c.t.own)
	}
	after := better(&f.Probs, &f.Counts, f.Key)
	f.Counts = vp9.Counts{}
	out := f.Append(e.out[:0], &f.Probs, after, refresh)
	f.Probs = *after
	flat := flatten(after)
	run(cols, func(i int) { coders[i].spell(flat) })
	for i, c := range coders {
		if i < cols-1 {
			out = vp9.AppendSize(out, len(c.w.B))
		}
		out = append(out, c.w.B...)
	}
	e.out = out
	return out
}

// better is p changed to what the counts say, where that saves something.
func better(p *vp9.Probs, n *vp9.Counts, key bool) *vp9.Probs {
	q := *p
	for a := range p.Coef {
		for b := range p.Coef[a] {
			for c := range p.Coef[a][b] {
				for d := range p.Coef[a][b][c] {
					for x := range vp9.Contexts(d) {
						to, n, more := &q.Coef[a][b][c][d][x], &n.Coef[a][b][c][d][x], &n.More[a][b][c][d][x]
						to[0] = vp9.Better(to[0], more[1], more[0]-more[1])
						to[1] = vp9.Better(to[1], n[0], n[1]+n[2])
						to[2] = vp9.Better(to[2], n[1], n[2])
					}
				}
			}
		}
	}
	for i := range q.Skip {
		q.Skip[i] = vp9.Better(q.Skip[i], n.Skip[i][0], n.Skip[i][1])
	}
	if key {
		return &q
	}
	branches := func(t tree, p []uint8, n []uint32) {
		var sum func(c int8) uint32
		sum = func(c int8) uint32 {
			if c < 0 {
				return n[^c]
			}
			zeros, ones := sum(t[c][0]), sum(t[c][1])
			p[c] = vp9.Better(p[c], zeros, ones)
			return zeros + ones
		}
		sum(0)
	}
	for i := range q.InterMode {
		branches(treeInter, q.InterMode[i][:], n.InterMode[i][:])
	}
	for i := range q.IsInter {
		q.IsInter[i] = vp9.Better(q.IsInter[i], n.IsInter[i][0], n.IsInter[i][1])
	}
	for i := range q.SingleRef {
		q.SingleRef[i][0] = vp9.Better(q.SingleRef[i][0], n.SingleRef[i][0][0], n.SingleRef[i][0][1])
	}
	for i := range q.YMode {
		branches(treeIntra, q.YMode[i][:], n.YMode[i][:])
	}
	for i := range q.Partition {
		branches(treeFour, q.Partition[i][:], n.Partition[i][:])
	}
	return &q
}

// Symbols wait in coder.ops until the picture's probabilities are known. The
// lowest bit is the value; above it are the probability itself, or its place
// in flatten's list, or the place of a coefficient's third one, which says the
// probabilities of larger ones, and which of those.
const (
	opKnown = 1 << 30
	opLarge = 1 << 31

	atCoef      = 0
	atSkip      = atCoef + 4*2*2*6*6*3
	atInter     = atSkip + 3
	atRef       = atInter + 4
	atInterMode = atRef + 5
	atYMode     = atInterMode + 7*3
	atPartition = atYMode + 4*9
	atEnd       = atPartition + 16*3
)

func flatten(p *vp9.Probs) *[atEnd]uint8 {
	out := &[atEnd]uint8{}
	to := out[:0]
	for a := range p.Coef {
		for b := range p.Coef[a] {
			for c := range p.Coef[a][b] {
				for d := range p.Coef[a][b][c] {
					for x := range p.Coef[a][b][c][d] {
						to = append(to, p.Coef[a][b][c][d][x][:]...)
					}
				}
			}
		}
	}
	to = append(to, p.Skip[:]...)
	to = append(to, p.IsInter[:]...)
	for i := range p.SingleRef {
		to = append(to, p.SingleRef[i][0])
	}
	for i := range p.InterMode {
		to = append(to, p.InterMode[i][:]...)
	}
	for i := range p.YMode {
		to = append(to, p.YMode[i][:]...)
	}
	for i := range p.Partition {
		to = append(to, p.Partition[i][:]...)
	}
	return out
}

// path is how a tree gets to a symbol: which bit at which nodes.
type path []struct{ node, bit uint8 }

func paths(t tree, n int) []path {
	out := make([]path, n)
	var walk func(node int8, so path)
	walk = func(node int8, so path) {
		if node < 0 {
			out[^node] = so
			return
		}
		for bit := range 2 {
			walk(t[node][bit], append(so[:len(so):len(so)], struct{ node, bit uint8 }{uint8(node), uint8(bit)}))
		}
	}
	walk(0, nil)
	return out
}

var (
	pathsFour  = paths(treeFour, 4)
	pathsInter = paths(treeInter, 4)
	pathsIntra = paths(treeIntra, 10)
	pathsClass = paths(treeClass, 11)
)

func (p path) cost(probs []uint8) (sum int32) {
	for _, s := range p {
		if s.bit != 0 {
			sum += vp9.Cost[256-int(probs[s.node])]
		} else {
			sum += vp9.Cost[probs[s.node]]
		}
	}
	return sum
}

// coder encodes a column of tiles.
type coder[T sample] struct {
	e *encoder[T]
	t *tile[T]
	w vp9.Writer

	ops []uint32

	// The plan for a block of 64x64: which blocks are split, by size and place,
	// and the vectors to begin with, in whole samples.
	split [4][64]bool
	seeds [64]vector

	levels [3][4096]int16
	ends   [3][64]uint16 // of the transform blocks, in the order of the file
	kinds  uint8         // the luma's transform
	try    [1024]T
	diff   [1024]float32
	half   [1024]float32
}

func (c *coder[T]) known(p uint8, v int) { c.ops = append(c.ops, opKnown|uint32(p)<<1|uint32(v)) }
func (c *coder[T]) op(at, v int)         { c.ops = append(c.ops, uint32(at)<<1|uint32(v)) }

func (c *coder[T]) known2(p path, probs []uint8) {
	for _, s := range p {
		c.known(probs[s.node], int(s.bit))
	}
}

func (c *coder[T]) symbol(p path, at int) {
	for _, s := range p {
		c.op(at+int(s.node), int(s.bit))
	}
}

// spell writes the symbols.
func (c *coder[T]) spell(p *[atEnd]uint8) {
	c.w.Start(c.w.B[:0])
	for _, op := range c.ops {
		switch {
		case op&opLarge != 0:
			c.w.Bit(pareto[max(p[op&^opLarge>>4], 1)-1][op>>1&7], int(op&1))
		case op&opKnown != 0:
			c.w.Bit(uint8(op>>1), int(op&1))
		default:
			c.w.Bit(p[op>>1], int(op&1))
		}
	}
	c.w.End()
}

// partition writes the block of 8<<n samples at (row, col) as it was planned.
func (c *coder[T]) partition(row, col, n int) {
	t, e := c.t, c.t.e
	if row >= e.miRows || col >= e.miCols {
		return
	}
	size := 1 << n
	half := size >> 1
	above, left := e.aboveParts[col:col+size], t.leftParts[row&7:][:size]
	ctx := n<<2 | int(left[0]>>n&1)<<1 | int(above[0]>>n&1)
	probs := &vp9.KeyPartition[ctx]
	one := func(node, v int) {
		if t.f.Key {
			c.known(probs[node], v)
		} else {
			c.op(atPartition+3*ctx+node, v)
		}
	}
	down, across := row+half < e.miRows, col+half < e.miCols
	kind := 3
	switch {
	case down && across:
		if !c.split[n][row&7<<3|col&7] {
			kind = 0
		}
		for _, s := range pathsFour[kind] {
			one(int(s.node), int(s.bit))
		}
		t.own.Partition[ctx][kind]++
	case across:
		one(1, 1)
	case down:
		one(2, 1)
	}
	if kind == 3 {
		for i := range 4 {
			c.partition(row+i>>1*half, col+i&1*half, n-1)
		}
		return
	}
	c.block(row, col, n)
	for i := range above {
		above[i] = 15 << (n + 1) & 15
	}
	for i := range left {
		left[i] = 15 << (n + 1) & 15
	}
}

// block codes a block of 8<<n samples.
func (c *coder[T]) block(row, col, n int) {
	t, e, f := c.t, c.t.e, c.t.f
	w, size := n+1, 1<<n
	t.row, t.col = row, col
	t.toBottom, t.toRight = (e.miRows-size-row)*64, (e.miCols-size-col)*64
	cols, rows := min(size, e.miCols-col), min(size, e.miRows-row)
	at := row*e.miCols + col
	var above, left *info
	if row > 0 {
		above = &e.infos[at-e.miCols]
	}
	if col > t.colStart {
		left = &e.infos[at-1]
	}
	b := &t.b
	*b = info{size: uint8(n | n<<2)}
	b.tx = uint8(min(w, 3))
	uvTX := min(int(b.tx), w-e.subX[1], w-e.subY[1])

	inter, mode, uv := false, choice{}, 0
	if !f.Key {
		inter, mode = c.choose(at, n)
	}
	some := false
	if inter {
		t.predictInter(w, w)
		for plane := range 3 {
			tx := uvTX
			if plane == 0 {
				tx = int(b.tx)
			}
			some = c.transforms(plane, tx, n, -1) || some
		}
	} else {
		uv, some = c.intra(n, uvTX)
	}
	b.skip = !some

	// The block in the order of the file.
	ctx := b2i(above != nil && above.skip) + b2i(left != nil && left.skip)
	c.op(atSkip+ctx, b2i(b.skip))
	t.own.Skip[ctx][b2i(b.skip)]++
	if !f.Key {
		ctx := innerContext(above, left)
		c.op(atInter+ctx, b2i(inter))
		t.own.IsInter[ctx][b2i(inter)]++
	}
	am, lm := e.aboveModes[2*col:][:2*size], t.leftModes[2*(row&7):][:2*size]
	switch {
	case inter:
		ctx := firstContext(above, left)
		c.op(atRef+ctx, 0)
		t.own.SingleRef[ctx][0][0]++
		c.symbol(pathsInter[b.mode-modeNearest], atInterMode+3*mode.ctx)
		t.own.InterMode[mode.ctx][b.mode-modeNearest]++
		if b.mode == modeNew {
			c.vector(b.move[0], mode.from)
		}
	case f.Key:
		c.known2(pathsIntra[b.mode], keyYMode[am[0]][lm[0]][:])
		c.known2(pathsIntra[uv], vp9.KeyUVMode[b.mode][:])
	default:
		group := min(w, 3)
		c.symbol(pathsIntra[b.mode], atYMode+9*group)
		t.own.YMode[group][b.mode]++
		c.known2(pathsIntra[uv], f.Probs.UVMode[b.mode][:])
	}
	if !inter {
		for i := range am {
			am[i], lm[i] = b.mode, b.mode
		}
	}
	for plane := range 3 {
		sx, sy := e.subX[plane], e.subY[plane]
		if b.skip {
			clear(e.aboveSome[plane][col*2>>sx:][:size*2>>sx])
			clear(t.leftSome[plane][(row&7)*2>>sy:][:size*2>>sy])
			continue
		}
		tx, kind := int(b.tx), int(c.kinds)
		if plane > 0 {
			tx, kind = uvTX, 0
		}
		maxW, maxH := min(size*2>>sx, (e.miCols-col)*2>>sx), min(size*2>>sy, (e.miRows-row)*2>>sy)
		k, step := 0, 1<<tx
		for y := 0; y < maxH; y += step {
			for x := 0; x < maxW; x += step {
				c.tokens(plane, tx, kind, b2i(inter), col*2>>sx+x, row*2>>sy&(15>>sy)+y, maxW-x, maxH-y, c.levels[plane][k<<(4+2*tx):], int(c.ends[plane][k]))
				k++
			}
		}
	}

	for y := range rows {
		line := e.infos[at+y*e.miCols:][:cols]
		for x := range line {
			line[x] = *b
		}
	}
	if f.Level > 0 {
		e.mark(row, col, cols, rows, b, uvTX)
	}
}

func innerContext(above, left *info) int {
	switch {
	case above != nil && left != nil:
		switch {
		case above.ref[0] == 0 && left.ref[0] == 0:
			return 3
		case above.ref[0] == 0 || left.ref[0] == 0:
			return 1
		}
	case above != nil && above.ref[0] == 0 || left != nil && left.ref[0] == 0:
		return 2
	}
	return 0
}

// vector writes v as its difference from best. Both are in quarters.
func (c *coder[T]) vector(v, best vector) {
	p := &c.t.f.Probs
	dy, dx := int(v.y)-int(best.y), int(v.x)-int(best.x)
	c.known2(pathsFour[2*b2i(dy != 0)+b2i(dx != 0)], p.Joint[:])
	for i, d := range [2]int{dy, dx} {
		if d == 0 {
			continue
		}
		c.known(p.Sign[i], b2i(d < 0))
		d = max(d, -d) - 1
		class := 0
		for d >= 16<<class {
			class++
		}
		c.known2(pathsClass[class], p.Classes[i][:])
		if class == 0 {
			c.known(p.Class0[i], d>>3)
			c.known2(pathsFour[d>>1&3], p.Class0Fr[i][d>>3][:])
			continue
		}
		d -= 8 << class
		for j := range class {
			c.known(p.Bits[i][j], d>>3>>j&1)
		}
		c.known2(pathsFour[d>>1&3], p.Fr[i][:])
	}
}

// tokens writes a transform block, as tile.residual reads it.
func (c *coder[T]) tokens(plane, tx, kind, inter, x, y, right, below int, levels []int16, eob int) {
	t := c.t
	n := 1 << tx
	above, left := t.e.aboveSome[plane][x:x+n], t.leftSome[plane][y:y+n]
	var a, l uint8
	for i := range above {
		a |= above[i]
		l |= left[i]
	}
	v := uint8(b2i(eob > 0))
	for i := range above {
		above[i], left[i] = 0, 0
		if i < right {
			above[i] = v
		}
		if i < below {
			left[i] = v
		}
	}

	ctx, chroma := int(a+l), min(plane, 1)
	s, band, end := scans[tx][kind], &bands[min(tx, 1)], 16<<(2*tx)
	base := atCoef + ((tx*2+chroma)*2+inter)*6*6*3
	counts, more := &t.own.Coef[tx][chroma][inter], &t.own.More[tx][chroma][inter]
	asks := true
	for i := 0; i < end; i++ {
		b := band[i]
		if i > 0 {
			near := &s.near[i]
			ctx = int(1+t.classes[near[0]]+t.classes[near[1]]) >> 1
		}
		p := base + (int(b)*6+ctx)*3
		if asks {
			more[b][ctx][0]++
			if i >= eob {
				more[b][ctx][1]++
				c.op(p, 0)
				return
			}
			c.op(p, 1)
		}
		at := s.at[i]
		v := int(levels[at])
		if asks = v != 0; !asks {
			c.op(p+1, 0)
			counts[b][ctx][0]++
			t.classes[at] = 0
			continue
		}
		c.op(p+1, 1)
		sign := b2i(v < 0)
		if v = max(v, -v); v == 1 {
			c.op(p+2, 0)
			counts[b][ctx][1]++
			t.classes[at] = 1
		} else {
			c.op(p+2, 1)
			counts[b][ctx][2]++
			t.classes[at] = c.large(p+2, v)
		}
		c.known(128, sign)
	}
}

// large writes a coefficient above 1, and returns its class.
func (c *coder[T]) large(at, v int) uint8 {
	node := func(n, bit int) { c.ops = append(c.ops, opLarge|uint32(at)<<4|uint32(n)<<1|uint32(bit)) }
	bits := func(v int, p []uint8) {
		for i, q := range p {
			c.known(q, v>>(len(p)-1-i)&1)
		}
	}
	switch {
	case v < 5:
		node(0, 0)
		node(1, b2i(v > 2))
		if v == 2 {
			return 2
		}
		node(2, v-3)
		return 3
	case v < 11:
		node(0, 1)
		node(3, 0)
		node(4, b2i(v > 6))
		if v < 7 {
			c.known(159, v-5)
		} else {
			bits(v-7, cat2)
		}
		return 4
	case v < 35:
		node(0, 1)
		node(3, 1)
		node(5, 0)
		node(6, b2i(v > 18))
		if v < 19 {
			bits(v-11, cat3)
		} else {
			bits(v-19, cat4)
		}
	default:
		node(0, 1)
		node(3, 1)
		node(5, 1)
		node(7, b2i(v > 66))
		if v < 67 {
			bits(v-35, cat5)
			break
		}
		if v -= 67; c.t.depth == 12 {
			bits(v>>16, []uint8{255, 255})
			bits(v, cat6)
		} else {
			bits(v, cat6[10-c.t.depth:])
		}
	}
	return 5
}
