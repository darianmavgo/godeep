package jxl

import "math/bits"

// A modular image is a list of channels of whole numbers. Each number is told
// from its neighbours by a predictor that a decision tree picks, and
// transforms turn the channels into the picture's own.

// channel is one of a modular image's channels.
type channel struct {
	w, h   int
	hs, vs int  // how much smaller it is than the picture; shifts
	meta   bool // a palette
	pix    []int32
}

func (c *channel) alloc() {
	if c.pix == nil {
		c.pix = make([]int32, c.w*c.h)
	}
}

func (c *channel) row(y int) []int32 { return c.pix[y*c.w : (y+1)*c.w] }

func (c *channel) like(o *channel) bool {
	return c.w == o.w && c.h == o.h && c.hs == o.hs && c.vs == o.vs && c.meta == o.meta
}

// weights are the settings of the weighted predictor.
type wpHeader struct {
	p1, p2 int64
	p3     [5]int64
	w      [4]uint32
}

func readWP(b *bitReader) wpHeader {
	h := wpHeader{p1: 16, p2: 10, p3: [5]int64{7, 7, 7, 0, 0}, w: [4]uint32{13, 12, 12, 12}}
	if !b.bool() {
		h.p1, h.p2 = int64(b.read(5)), int64(b.read(5))
		for i := range h.p3 {
			h.p3[i] = int64(b.read(5))
		}
		for i := range h.w {
			h.w[i] = b.read(4)
		}
	}
	return h
}

type squeeze struct {
	horizontal, inPlace bool
	begin, count        int
}

const (
	transformRCT     = 0
	transformPalette = 1
	transformSqueeze = 2
)

type transform struct {
	id, begin int
	rct       int
	count     int
	colours   int
	deltas    int
	predictor uint8
	squeezes  []squeeze
	wp        wpHeader

	palette *channel // while undoing it
}

type groupHeader struct {
	global     bool // uses the frame's tree
	wp         wpHeader
	transforms []*transform
}

func readGroupHeader(b *bitReader) *groupHeader {
	h := &groupHeader{global: b.bool(), wp: readWP(b)}
	n := int(b.u32(val(0), val(1), plus(4, 2), plus(8, 18)))
	where := func() int { return int(b.u32(nbits(3), plus(6, 8), plus(10, 72), plus(13, 1096))) }
	for range n {
		t := &transform{id: int(b.read(2)), wp: h.wp}
		switch t.id {
		case transformRCT:
			t.begin = where()
			t.rct = int(b.u32(val(6), nbits(2), plus(4, 2), plus(6, 10)))
			check(t.rct < 42, "a colour transform isn't known")
		case transformPalette:
			t.begin = where()
			t.count = int(b.u32(val(1), val(3), val(4), plus(13, 1)))
			t.colours = int(b.u32(nbits(8), plus(10, 256), plus(12, 1280), plus(16, 5376)))
			t.deltas = int(b.u32(val(0), plus(8, 1), plus(10, 257), plus(16, 1281)))
			t.predictor = uint8(b.read(4))
			check(t.predictor <= predictAll, "a predictor isn't known")
		case transformSqueeze:
			k := int(b.u32(val(0), plus(4, 1), plus(6, 9), plus(8, 41)))
			for range k {
				s := squeeze{horizontal: b.bool(), inPlace: b.bool()}
				s.begin = where()
				s.count = int(b.u32(val(1), val(2), val(3), plus(4, 4)))
				t.squeezes = append(t.squeezes, s)
			}
		default:
			fail("a transform isn't known")
		}
		b.done()
		h.transforms = append(h.transforms, t)
	}
	b.done()
	return h
}

// predictors.
const (
	predictZero = iota
	predictWest
	predictNorth
	predictWN
	predictSelect
	predictGradient
	predictWeighted
	predictNE
	predictNW
	predictWW
	predictWNW
	predictNNW
	predictNNE
	predictAll
)

// treeNode is a question about a sample's surroundings, or, when property is
// below zero, an answer.
type treeNode struct {
	property    int32
	value       int32
	left, right uint32 // more than value, or not

	predictor uint8
	offset    int32
	mul       uint32
	context   uint32
}

type tree struct {
	nodes      []treeNode
	codes      *codes
	properties int
	weighted   bool // some question or answer needs the weighted predictor
}

func readTree(b *bitReader, limit int) *tree {
	c := readCodes(b, 6, true)
	r := newReader(c, b, 0)
	t := &tree{}
	leaves := uint32(0)
	for todo := 1; todo > 0; {
		check(len(t.nodes) <= limit, "a tree is too large")
		todo--
		if p := r.read(b, 1); p != 0 {
			check(p <= 256, "a tree is broken")
			t.properties = max(t.properties, int(p))
			if p-1 == 15 {
				t.weighted = true
			}
			n := treeNode{property: int32(p - 1), value: r.signed(b, 0)}
			n.left = uint32(len(t.nodes) + todo + 1)
			n.right = n.left + 1
			t.nodes = append(t.nodes, n)
			todo += 2
		} else {
			n := treeNode{property: -1, context: leaves}
			p := r.read(b, 2)
			check(p <= predictAll, "a predictor isn't known")
			n.predictor = uint8(p)
			if p == predictWeighted {
				t.weighted = true
			}
			n.offset = r.signed(b, 3)
			log := r.read(b, 4)
			check(log < 31, "a tree is broken")
			m := (uint64(r.read(b, 5)) + 1) << log
			check(m < 1<<32, "a tree is broken")
			n.mul = uint32(m)
			leaves++
			t.nodes = append(t.nodes, n)
		}
		if len(t.nodes)&255 == 0 {
			b.done()
		}
	}
	r.end(b)
	t.verify()
	t.codes = readCodes(b, (len(t.nodes)+1)/2, true)
	return t
}

// verify checks that every question has two possible answers, and that the
// tree isn't too deep.
func (t *tree) verify() {
	type span struct{ low, high int32 }
	spans := make([]span, max(t.properties, 1))
	for i := range spans {
		spans[i] = span{-1 << 31, 1<<31 - 1}
	}
	var walk func(at uint32, depth int)
	walk = func(at uint32, depth int) {
		check(depth <= 2048, "a tree is too deep")
		n := &t.nodes[at]
		if n.property < 0 {
			return
		}
		s := &spans[n.property]
		old := *s
		check(old.low <= n.value && old.high > n.value, "a tree asks for nothing")
		s.low = n.value + 1
		walk(n.left, depth+1)
		*s = span{old.low, n.value}
		walk(n.right, depth+1)
		*s = old
	}
	walk(0, 0)
}

// prune leaves out the questions about the channel and the stream, whose
// answers are the same for a whole channel.
func (t *tree) prune(channel, stream int32) []treeNode {
	var out []treeNode
	type job struct{ from, to uint32 }
	out = append(out, treeNode{})
	todo := []job{{0, 0}}
	for len(todo) > 0 {
		j := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		n := t.nodes[j.from]
		for n.property == 0 || n.property == 1 {
			v := channel
			if n.property == 1 {
				v = stream
			}
			if v > n.value {
				n = t.nodes[n.left]
			} else {
				n = t.nodes[n.right]
			}
		}
		if n.property >= 0 {
			l := uint32(len(out))
			out = append(out, treeNode{}, treeNode{})
			todo = append(todo, job{n.left, l}, job{n.right, l + 1})
			n.left, n.right = l, l+1
		}
		out[j.to] = n
	}
	return out
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func gradient(w, n, nw int64) int64 {
	low, high := min(w, n), max(w, n)
	if nw < low {
		return high
	}
	if nw > high {
		return low
	}
	return w + n - nw
}

// around are the samples around the one that is told.
type around struct{ w, n, nn, nw, ne, ww, nee int32 }

// see looks at the samples around x. up and up2 are nil where the row has none.
func see(row, up, up2 []int32, x int) (a around) {
	if x > 0 {
		a.w = row[x-1]
	} else if up != nil {
		a.w = up[0]
	}
	a.n, a.nw = a.w, a.w
	if up != nil {
		a.n = up[x]
		if x > 0 {
			a.nw = up[x-1]
		}
	}
	a.ne = a.n
	if up != nil && x+1 < len(row) {
		a.ne = up[x+1]
	}
	a.ww = a.w
	if x > 1 {
		a.ww = row[x-2]
	}
	a.nn = a.n
	if up2 != nil {
		a.nn = up2[x]
	}
	a.nee = a.ne
	if up != nil && x+2 < len(row) {
		a.nee = up[x+2]
	}
	return
}

func predict(p uint8, a *around, weighted int64) int64 {
	w, n, nw := int64(a.w), int64(a.n), int64(a.nw)
	switch p {
	case predictWest:
		return w
	case predictNorth:
		return n
	case predictWN:
		return (w + n) / 2
	case predictSelect:
		g := w + n - nw
		if abs64(g-w) < abs64(g-n) {
			return w
		}
		return n
	case predictGradient:
		return gradient(w, n, nw)
	case predictWeighted:
		return weighted
	case predictNE:
		return int64(a.ne)
	case predictNW:
		return nw
	case predictWW:
		return int64(a.ww)
	case predictWNW:
		return (w + nw) / 2
	case predictNNW:
		return (n + nw) / 2
	case predictNNE:
		return (n + int64(a.ne)) / 2
	case predictAll:
		return (6*n - 2*int64(a.nn) + 7*w + int64(a.ww) + int64(a.nee) + 3*int64(a.ne) + 8) / 16
	}
	return 0
}

// weighted is the predictor that mixes four others by how well they did close
// by.
type weighted struct {
	h      wpHeader
	w      int
	told   [4]int64
	pred   int64
	errors [2][][4]uint32
	off    [2][]int32
}

func newWeighted(h wpHeader, w int) *weighted {
	p := &weighted{h: h, w: w}
	for i := range p.errors {
		p.errors[i] = make([][4]uint32, w+1)
		p.off[i] = make([]int32, w+1)
	}
	return p
}

var divide = func() (t [64]uint32) {
	for i := range t {
		t[i] = uint32(1 << 24 / (i + 1))
	}
	return
}()

// predict returns the prediction and the property that questions ask about.
func (p *weighted) predict(x, y int, a *around) (int64, int32) {
	cur, prev := y&1, y&1^1
	e, o, oc := p.errors[prev], p.off[prev], p.off[cur]
	xe, xw := x, x
	if x+1 < p.w {
		xe++
	}
	if x > 0 {
		xw--
	}
	en, ee, ew := &e[x], &e[xe], &e[xw]
	var weights [4]uint32
	sum := uint32(0)
	for i := range weights {
		v := en[i] + ee[i] + ew[i]
		shift := max(bits.Len64(uint64(v)+1)-6, 0)
		weights[i] = 4 + p.h.w[i]*divide[v>>shift]>>shift
		sum += weights[i]
	}
	tw, tn, tnw, tne := int64(oc[x]), int64(o[x+1]), int64(o[xw+1]), int64(o[xe+1])
	prop := tw
	if abs64(tn) > abs64(prop) {
		prop = tn
	}
	if abs64(tnw) > abs64(prop) {
		prop = tnw
	}
	if abs64(tne) > abs64(prop) {
		prop = tne
	}
	n, w, ne, nw, nn := int64(a.n)<<3, int64(a.w)<<3, int64(a.ne)<<3, int64(a.nw)<<3, int64(a.nn)<<3
	p.told[0] = w + ne - n
	p.told[1] = n - (tn+tw+tne)*p.h.p1>>5
	p.told[2] = w - (tn+tw+tnw)*p.h.p2>>5
	p.told[3] = n - (tnw*p.h.p3[0]+tn*p.h.p3[1]+tne*p.h.p3[2]+(nn-n)*p.h.p3[3]+(nw-w)*p.h.p3[4])>>5
	log := bits.Len32(sum) - 1
	total, s := int64(0), int64(0)
	for i, v := range weights {
		v := int64(v >> (log - 4))
		total += v
		s += v * p.told[i]
	}
	s += total>>1 - 1
	pred := s * int64(divide[total-1]) >> 24
	if (tn^tw)|(tn^tnw) <= 0 {
		pred = max(min(w, ne, n), min(max(w, ne, n), pred))
	}
	p.pred = pred
	return (pred + 3) >> 3, int32(prop)
}

// learn takes in the sample that predict was asked about.
func (p *weighted) learn(x, y int, v int32) {
	cur, prev := y&1, y&1^1
	s := int64(v) << 3
	p.off[cur][x+1] = int32(p.pred - s)
	e, up := &p.errors[cur][x], &p.errors[prev][x+1]
	for i := range e {
		d := uint32((abs64(p.told[i]-s) + 3) >> 3)
		e[i] = d
		up[i] += d
	}
}

// decodeChannels reads the samples of channels, which are one stream.
func decodeChannels(b *bitReader, list []*channel, stream int, wp wpHeader, t *tree) {
	width := 0
	for _, c := range list {
		width = max(width, c.w)
	}
	r := newReader(t.codes, b, width)
	for i, c := range list {
		if c.w == 0 || c.h == 0 {
			continue
		}
		c.alloc()
		decodeChannel(b, r, list, i, stream, wp, t)
		b.done()
	}
	r.end(b)
}

func decodeChannel(b *bitReader, r *reader, list []*channel, index, stream int, wp wpHeader, t *tree) {
	c := list[index]
	nodes := t.prune(int32(index), int32(stream))
	needWP, refs := false, 0
	simple := true // no question asks for more than the first samples around
	for i := range nodes {
		n := &nodes[i]
		if n.property == 15 || n.property < 0 && n.predictor == predictWeighted {
			needWP = true
		}
		if n.property >= 16 {
			refs = max(refs, int(n.property)-15)
		}
		if n.property >= 0 {
			simple = false
		}
	}
	if simple && !needWP {
		decodeFlat(b, r, c, &nodes[0])
		return
	}
	var others []*channel
	for j := index - 1; j >= 0 && len(others)*4 < refs; j-- {
		if o := list[j]; o.w == c.w && o.h == c.h && o.hs == c.hs && o.vs == c.vs && o.meta == c.meta {
			others = append(others, o)
		}
	}
	var guess *weighted
	if needWP {
		guess = newWeighted(wp, c.w)
	}
	var prop [16 + 256]int32
	prop[0], prop[1] = int32(index), int32(stream)
	var up, up2 []int32
	for y := range c.h {
		row := c.row(y)
		prop[2] = int32(y)
		prop[9] = 0
		for x := range row {
			a := see(row, up, up2, x)
			if y == 1 {
				a.nn = a.n
			}
			prop[3] = int32(x)
			prop[4], prop[5] = abs32(a.n), abs32(a.w)
			prop[6], prop[7] = a.n, a.w
			prop[8] = a.w - prop[9]
			prop[9] = a.w + a.n - a.nw
			prop[10] = a.w - a.nw
			prop[11] = a.nw - a.n
			prop[12] = a.n - a.ne
			prop[13] = a.n - a.nn
			prop[14] = a.w - a.ww
			told := int64(0)
			if guess != nil {
				told, prop[15] = guess.predict(x, y, &a)
			}
			for i, o := range others {
				reference(prop[16+4*i:], o, x, y)
			}
			n := &nodes[0]
			for n.property >= 0 {
				if prop[n.property] > n.value {
					n = &nodes[n.left]
				} else {
					n = &nodes[n.right]
				}
			}
			d := r.signed(b, int(n.context))
			v := int32(predict(n.predictor, &a, told) + int64(n.offset) + int64(n.mul)*int64(d))
			row[x] = v
			if guess != nil {
				guess.learn(x, y, v)
			}
		}
		up, up2 = row, up
		if y&15 == 0 {
			b.done()
		}
	}
}

// reference says what an earlier channel has in the same place, and how that
// differs from what was to be expected.
func reference(p []int32, o *channel, x, y int) {
	v := o.pix[y*o.w+x]
	var w, n, nw int64
	if x > 0 {
		w = int64(o.pix[y*o.w+x-1])
	}
	want := w
	if y > 0 {
		up := o.pix[(y-1)*o.w:]
		n = int64(up[x])
		if x > 0 {
			nw = int64(up[x-1])
			want = gradient(w, n, nw)
		} else {
			want = n
		}
	}
	d := int32(int64(v) - want)
	p[0], p[1], p[2], p[3] = abs32(v), v, abs32(d), d
}

// decodeFlat reads a channel that has one predictor all over.
func decodeFlat(b *bitReader, r *reader, c *channel, n *treeNode) {
	cluster := r.c.clusters[n.context]
	if n.predictor == predictZero {
		for y := range c.h {
			row := c.row(y)
			for x := range row {
				row[x] = int32(int64(n.offset) + int64(n.mul)*int64(unsign(r.cluster(b, cluster))))
			}
			b.done()
		}
		return
	}
	plain := n.predictor == predictGradient && n.offset == 0 && n.mul == 1
	var up, up2 []int32
	for y := range c.h {
		row := c.row(y)
		if plain && y > 0 {
			w, nw := int64(up[0]), int64(up[0])
			for x := range row {
				north := int64(up[x])
				v := int32(gradient(w, north, nw) + int64(unsign(r.cluster(b, cluster))))
				row[x] = v
				w, nw = int64(v), north
			}
		} else {
			for x := range row {
				a := see(row, up, up2, x)
				d := unsign(r.cluster(b, cluster))
				row[x] = int32(predict(n.predictor, &a, 0) + int64(n.offset) + int64(n.mul)*int64(d))
			}
		}
		up, up2 = row, up
		if y&15 == 0 {
			b.done()
		}
	}
}

// decodeImage reads a modular image of its own: its header, its tree and its
// channels, and undoes its transforms.
func decodeImage(b *bitReader, list []*channel, stream int, global *tree, bitsPer uint) {
	empty := true
	for _, c := range list {
		if c.w > 0 && c.h > 0 {
			empty = false
		}
		c.alloc()
	}
	if empty {
		return
	}
	h := readGroupHeader(b)
	work := make([]*channel, len(list))
	for i, c := range list {
		v := *c
		work[i] = &v
	}
	work = applyTransforms(h, work, 1<<26)
	t := global
	if !h.global {
		n := 0
		for _, c := range work {
			n += c.w * c.h
		}
		t = readTree(b, min(1024+n, 1<<20))
	}
	check(t != nil, "a tree is missing")
	decodeChannels(b, work, stream, h.wp, t)
	work = undoTransforms(h, work, bitsPer)
	for i, c := range list {
		copy(c.pix, work[i].pix)
	}
}
