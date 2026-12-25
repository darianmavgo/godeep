package jxl

import "math/bits"

// plane holds one channel of a frame that is being put together.
type plane struct {
	w, h int
	pix  []float32
}

func newPlane(w, h int) *plane { return &plane{w, h, make([]float32, w*h)} }

func (p *plane) row(y int) []float32 { return p.pix[y*p.w : (y+1)*p.w] }

// cut returns the top left part of p.
func (p *plane) cut(w, h int) *plane {
	if p.w == w && p.h == h {
		return p
	}
	o := newPlane(w, h)
	for y := range min(h, p.h) {
		copy(o.row(y), p.row(y))
	}
	return o
}

// stored is a frame that later ones use.
type stored struct {
	planes []*plane
	before bool // its colours aren't converted
}

// decoder reads the frames of a picture one after the other.
type decoder struct {
	*fileHeader
	refs  [4]*stored
	lf    [4][]*plane
	seen  int // frames shown so far
	quiet int // frames not shown since
}

// frame is one that is being read.
type frame struct {
	*frameHeader
	d       *decoder
	data    []byte // the sections
	at      []int
	size    []int
	one     *bitReader // when all sections are one
	tree    *tree
	quant   [3]float32
	patches []patch
	splines *splines
	noise   []float32
	colours int // channels of the modular image that are colours
	full    *groupHeader
	list    []*channel // of the whole frame, still transformed
	split   int        // the first of them that is in groups
	vardct  *vardct
	planes  []*plane
}

// section returns the reader for a section: 0 is for the whole frame.
func (f *frame) section(i int) *bitReader {
	if len(f.at) == 1 {
		return f.one
	}
	from, to := f.at[i], f.at[i]+f.size[i]
	if to > len(f.data) {
		panic(failure{ErrShort})
	}
	return newBits(f.data[from:to])
}

// there reports whether a section is in the file. A picture that stands still
// is shown without those that a file, cut off at its end, lacks.
func (f *frame) there(i int) bool {
	return len(f.at) == 1 || f.d.animated || !f.visible() && f.kind != frameLF || f.at[i]+f.size[i] <= len(f.data)
}

// next reads one frame. It returns how many bytes that took, and the frame's
// channels if it is to be shown.
func (d *decoder) next(data []byte) (used int, shown []*plane, h *frameHeader) {
	b := newBits(data)
	h = readFrame(b, d.fileHeader, d.width, d.height)
	check(h.uw*h.uh <= mostSamples, "a frame is too large")
	f := &frame{frameHeader: h, d: d}
	f.at, f.size = readTOC(b, h.entries())
	b.done()
	start := b.at() / 8
	f.data = data[start:]
	total := 0
	for _, s := range f.size {
		total += s
	}
	if len(f.at) == 1 {
		f.one = newBits(f.data[:min(len(f.data), f.size[0])])
	}
	f.global()
	for i := range f.lgw * f.lgh {
		if !f.modular || f.there(1+i) {
			f.lfGroup(i, f.section(1+i))
		}
	}
	coarse := false // only the averages of blocks are there
	if !f.modular {
		f.smooth()
		if n := 1 + f.lgw*f.lgh; f.there(n) {
			f.vardct.global(f, f.section(n))
		} else {
			coarse = true
		}
	}
	first := 2 + f.lgw*f.lgh
	for g := range f.gw * f.gh {
		if !f.modular && !coarse {
			f.vardct.start(f, g)
		}
		some := false
		for p := range f.passes {
			n := first + p*f.gw*f.gh + g
			if coarse || !f.there(n) {
				break
			}
			some = true
			b := f.section(n)
			if !f.modular {
				f.vardct.pass(f, g, p, b)
			}
			low, high := f.bracket(p)
			f.stream(b, g, f.stream0(p, g), low, high, f.dim, f.gw)
			b.done()
		}
		if !f.modular {
			if some {
				f.vardct.finish(f, g)
			} else {
				f.vardct.coarse(f, g)
			}
		}
	}
	shown = f.render()
	if shown != nil {
		d.seen++
		d.quiet = 0
	} else {
		d.quiet++
	}
	return start + total, shown, h
}

// visible reports whether the frame is one to look at.
func (f *frameHeader) visible() bool { return f.regular() && (f.last || f.duration > 0) }

const quantTables = 17

func (f *frame) stream0(pass, group int) int {
	return 1 + 3*f.lgw*f.lgh + quantTables + f.gw*f.gh*pass + group
}

// global reads what is for the whole frame.
func (f *frame) global() {
	b := f.section(0)
	extra := len(f.d.extra)
	if f.flags&flagPatches != 0 {
		f.patches = readPatches(b, f.bw*8, f.bh*8, extra, &f.d.refs)
	}
	if f.flags&flagSplines != 0 {
		f.splines = readSplines(b, f.width*f.height)
	}
	if f.flags&flagNoise != 0 {
		f.noise = make([]float32, 8)
		for i := range f.noise {
			f.noise[i] = float32(b.read(10)) / 1024
		}
	}
	f.quant = [3]float32{1.0 / 4096, 1.0 / 512, 1.0 / 256}
	if !b.bool() {
		for i := range f.quant {
			f.quant[i] = b.f16() / 128
			check(f.quant[i] >= 1e-8, "a factor is too small")
		}
	}
	base := newCorrelation()
	if !f.modular {
		f.vardct = readVarDCT(b, f)
		base = f.vardct.cfl
	}
	if f.splines != nil {
		f.splines.prepare(f.w, f.h, base)
	}
	f.colours = 3
	if !f.ycbcr && !f.d.xyb && f.d.colour.space == spaceGray {
		f.colours = 1
	}
	if b.bool() {
		f.tree = readTree(b, min(1024+f.width*f.height*(f.colours+extra)/16, 1<<22))
	}
	if !f.modular {
		f.colours = 0
	}
	for c := range f.colours {
		f.list = append(f.list, &channel{w: ceilDiv(f.w, 1<<f.hs[c]), h: ceilDiv(f.h, 1<<f.vs[c]), hs: int(f.hs[c]), vs: int(f.vs[c])})
	}
	for _, up := range f.extraUp {
		s := bits.Len(uint(up)) - bits.Len(uint(f.upsampling))
		f.list = append(f.list, &channel{w: ceilDiv(f.uw, up), h: ceilDiv(f.uh, up), hs: s, vs: s})
	}
	if len(f.list) == 0 {
		return
	}
	f.full = readGroupHeader(b)
	f.list = applyTransforms(f.full, f.list, 1<<26)
	for f.split < len(f.list) {
		c := f.list[f.split]
		if !c.meta && (c.w > f.dim || c.h > f.dim) {
			break
		}
		f.split++
	}
	for _, c := range f.list {
		c.alloc()
	}
	n := 0
	for _, c := range f.list[:f.split] {
		n += c.w * c.h
	}
	if n > 0 {
		t := f.tree
		if !f.full.global {
			t = readTree(b, min(1024+n, 1<<20))
		}
		check(t != nil, "a tree is missing")
		decodeChannels(b, f.list[:f.split], 0, f.full.wp, t)
	}
	b.done()
}

// stream reads the part of the modular image that is in one group: channels
// whose shifts are between low and high.
func (f *frame) stream(b *bitReader, group, id, low, high, dim, across int) {
	gx, gy := group%across, group/across
	var parts, whole []*channel
	var xs, ys []int
	if f.split >= len(f.list) {
		return
	}
	for _, c := range f.list[f.split:] {
		s := min(c.hs, c.vs)
		if c.meta || s < low || s > high {
			continue
		}
		dw, dh := dim>>c.hs, dim>>c.vs
		x, y := gx*dw, gy*dh
		w, h := min(dw, c.w-x), min(dh, c.h-y)
		if w <= 0 || h <= 0 {
			w, h = 0, 0
		}
		parts = append(parts, &channel{w: w, h: h, hs: c.hs, vs: c.vs})
		whole, xs, ys = append(whole, c), append(xs, x), append(ys, y)
	}
	if len(parts) == 0 {
		return
	}
	decodeImage(b, parts, id, f.tree, f.d.depth.bits)
	for i, p := range parts {
		for y := range p.h {
			copy(whole[i].row(ys[i] + y)[xs[i]:], p.row(y))
		}
	}
}

func (f *frame) lfGroup(i int, b *bitReader) {
	n := f.lgw * f.lgh
	if !f.modular && f.flags&flagLFFrame == 0 {
		f.vardct.lfGroup(f, i, 1+i, b)
	}
	f.stream(b, i, 1+n+i, 3, 1<<30, f.dim*8, f.lgw)
	if !f.modular {
		f.vardct.metadata(f, i, 1+2*n+i, b)
	}
	b.done()
}
