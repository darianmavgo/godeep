// Package av1 encodes AV1. Its pictures refer to the one before, in square
// blocks of 8x8 to 64x64 samples with the largest transform that fits, of 8
// bits a sample, in 4:2:0 or 4:4:4.
package av1

import (
	"errors"
	"math"
	"time"

	"godeep/pkg/h26x"
	"godeep/pkg/vp9/soft"
)

// Encoder writes AV1.
type Encoder struct {
	Bitrate int // bits per second
	// Quantizer is 1 to 255, or 0 for what Bitrate needs.
	Quantizer int
	// Aside is whether the next picture is one that those after it don't build
	// on, so that it can be left out. A key picture never is.
	Aside bool
	// Run calls f with 0 to n-1, at the same time if it can.
	Run func(n int, f func(i int))

	width, height     int
	cols, rows        int // in blocks of 8x8
	color             h26x.Color
	src, spare        *planes
	pic, ref          *planes
	infos             []info
	field             []vector // the 16x16 blocks' vectors, in whole samples
	fieldStride       int
	probs             [atEnd]uint16 // that the reference has
	coders            []*coder
	started           bool
	key               bool // the picture being made
	qi                int
	level             int
	lambda            int32   // what a bit costs, in 256ths of a sample's difference
	debt              float64 // bits written beyond the bitrate
	tilesAcross       int     // their logarithms
	tilesDown         int
	leastAcross       int
	tileCols, tileRow []int // where the tiles begin and the last one ends, in blocks of 64x64
	out               []byte
}

type vector struct{ y, x int16 } // in eighths of a sample

// info is what is known of a block, for each 8x8 samples of it.
type info struct {
	move  vector
	size  uint8 // 8<<size samples
	mode  uint8 // intra
	inter bool
	fresh bool // its vector was written
	skip  bool
}

type planes struct {
	p          [3][]uint8
	stride     [3]int
	w, h       [3]int
	subX, subY int
}

const (
	mostWide    = 1 << 15
	mostSamples = 1 << 26
)

var errEncode = errors.New("av1: no picture that can be written")

// Encode writes m, which is shown for about as long as gap. key asks for a
// picture that stands alone. The bytes are valid until the next call.
func (e *Encoder) Encode(m *soft.Source[uint8], key bool, gap time.Duration) (b []byte, isKey bool, err error) {
	w, h := m.Width, m.Height
	if w <= 0 || h <= 0 || w > mostWide || h > mostWide || w*h > mostSamples || m.Depth != 8 || m.SubX != m.SubY || m.SubX>>1 != 0 {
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
	if e.width != w || e.height != h || e.src.subX != m.SubX {
		e.resize(w, h, m.SubX)
	}
	key = key || !e.started || e.color != m.Color
	e.key, e.color = key, m.Color
	e.load(m)
	run := e.Run
	if run == nil {
		run = func(n int, f func(int)) {
			for i := range n {
				f(i)
			}
		}
	}
	aside := e.Aside && !key

	// How many bits it should have, and which quantizer may give that.
	each := float64(max(e.Bitrate, 1000)) * min(max(gap.Seconds(), 1./120), 1)
	want := max(each/4, each-e.debt/12)
	if key {
		want = max(6*each, float64(e.Bitrate)/8)
	}
	if !e.started {
		perPixel := want / float64(w*h)
		e.qi = min(max(int(110-48*math.Log2(max(perPixel, 0.001))), 20), 230)
		e.debt = 0
	}
	next := func(step float64) { e.qi = min(max(e.qi+int(step), 8), 255) }
	for try := 0; ; try++ {
		if e.Quantizer > 0 {
			e.qi = min(e.Quantizer, 255)
		}
		b = e.write(run, aside)
		if e.Quantizer > 0 {
			break
		}
		over := float64(8*len(b)) / want
		if try == 1 || over < 3 || e.qi >= 240 {
			e.debt = min(max(e.debt+float64(8*len(b))-each, -float64(e.Bitrate)/2), 2*float64(e.Bitrate))
			step := 24 * math.Log2(max(over, 0.01))
			if key { // those that follow need much less
				step = min(step, 0)
			}
			next(min(max(step, -10), 28))
			break
		}
		next(32 * math.Log2(over))
	}
	if !aside {
		e.probs = e.coders[0].first
		settle(&e.probs)
		e.ref, e.spare = e.pic, e.ref
	}
	e.started = true
	return b, key, nil
}

func log2(size, n int) (k int) {
	for size<<k < n {
		k++
	}
	return k
}

func (e *Encoder) resize(w, h, sub int) {
	e.width, e.height = w, h
	e.cols, e.rows = (w+7)/8, (h+7)/8
	across, down := (w+63)/64, (h+63)/64
	make1 := func() *planes {
		p := &planes{subX: sub, subY: sub}
		for i := range p.p {
			s := sub
			if i == 0 {
				s = 0
			}
			p.stride[i] = across * 64 >> s
			p.w[i], p.h[i] = (w+s)>>s, (h+s)>>s
			p.p[i] = make([]uint8, p.stride[i]*(down*64>>s)+64)
		}
		return p
	}
	e.src, e.spare, e.ref = make1(), make1(), make1()
	e.infos = make([]info, e.cols*e.rows)
	e.fieldStride = 4 * across
	e.field = make([]vector, 4*down*e.fieldStride)
	e.started = false

	// Tiles are at most 4096 samples wide, and have at most 4096x2304. The lower
	// levels allow only four beside each other, or six.
	most := 2
	if Level(w, h) >= 8 {
		most = 3
	}
	e.leastAcross = log2(64, across)
	e.tilesAcross = e.leastAcross
	for e.tilesAcross < most && across>>(e.tilesAcross+1) >= 4 {
		e.tilesAcross++
	}
	e.tilesDown = max(log2(4096/64*2304/64, across*down)-e.tilesAcross, 0)
	places := func(n, log int) (at []int) {
		each := (n + 1<<log - 1) >> log
		for i := 0; i < n; i += each {
			at = append(at, i)
		}
		return append(at, n)
	}
	e.tileCols, e.tileRow = places(across, e.tilesAcross), places(down, e.tilesDown)
}

// load copies m and goes on with its edges up to whole blocks of 64x64.
func (e *Encoder) load(m *soft.Source[uint8]) {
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
func (e *Encoder) write(run func(int, func(int)), aside bool) []byte {
	step := int(quants[1][e.qi])
	// As libaom's av1_pick_filter_level does without a search.
	e.level = (step*20723 + 1015158) >> 18
	if e.key {
		e.level -= 4
		class := 0
		for class < 3 && e.qi > [3]int{20, 60, 120}[class] {
			class++
		}
		copy(e.probs[:], firstCoefs[class][:])
		copy(e.probs[atRest:], firstRest[:])
	}
	e.level = min(max(e.level, 0), 63)
	e.lambda = int32(256 * (0.0418*float64(step)/4 + 2.4107))
	e.pic = e.spare

	cols := len(e.tileCols) - 1
	for len(e.coders) < cols {
		e.coders = append(e.coders, &coder{e: e})
	}
	coders := e.coders[:cols]
	run(cols, func(i int) { coders[i].column(e.tileCols[i]*8, min(e.tileCols[i+1]*8, e.cols)) })
	if e.level > 0 {
		for plane := range 3 {
			e.smoothPlane(plane, run)
		}
	}

	// The tiles in the order of the file, all but the last with its size.
	rows := len(e.tileRow) - 1
	most := 0
	for row := range rows {
		for col, c := range coders {
			if row < rows-1 || col < cols-1 {
				most = max(most, len(c.tile(row)))
			}
		}
	}
	bytes := 1
	for bytes < 4 && (most-1)>>(8*bytes) > 0 {
		bytes++
	}
	var h head
	e.frame(&h, aside, bytes)
	body := h.b
	if rows*cols > 1 {
		body = append(body, 0) // it has all tiles
	}
	for row := range rows {
		for col, c := range coders {
			t := c.tile(row)
			if row < rows-1 || col < cols-1 {
				for i := range bytes {
					body = append(body, byte((len(t)-1)>>(8*i)))
				}
			}
			body = append(body, t...)
		}
	}
	out := unit(e.out[:0], 2, nil)
	if e.key {
		out = unit(out, 1, e.sequence())
	}
	e.out = unit(out, 6, body)
	return e.out
}

// Config is what files say of the video: an av1C box's content.
func (e *Encoder) Config() []byte {
	full, level := e.src.subX == 0, Level(e.width, e.height)
	chroma := 3 << 2
	if full {
		chroma = 0
	}
	return unit([]byte{0x81, byte(b2i(full)<<5 | level), byte(chroma), 0}, 1, e.sequence())
}

// unit appends an OBU.
func unit(to []byte, kind byte, body []byte) []byte {
	to = append(to, kind<<3|2)
	n := len(body)
	for ; n > 127; n >>= 7 {
		to = append(to, byte(n)|128)
	}
	return append(append(to, byte(n)), body...)
}

// head is written bit by bit.
type head struct {
	b    []byte
	free int // bits of the last byte
}

func (h *head) put(v, n int) {
	for i := n - 1; i >= 0; i-- {
		if h.free == 0 {
			h.b, h.free = append(h.b, 0), 8
		}
		h.free--
		h.b[len(h.b)-1] |= byte(v>>i&1) << h.free
	}
}

// Level is the lowest one for pictures of this size, as the file has it.
func Level(width, height int) int {
	for _, l := range [...]struct{ level, samples, wide, high int }{
		{0, 147456, 2048, 1152}, {1, 278784, 2816, 1584}, {4, 665856, 4352, 2448}, {5, 1065024, 5504, 3096},
		{8, 2359296, 6144, 3456}, {12, 8912896, 8192, 4352}, {16, 35651584, 16384, 8704},
	} {
		if width*height <= l.samples && width <= l.wide && height <= l.high {
			return l.level
		}
	}
	return 31
}

// sequence is the body of a sequence header.
func (e *Encoder) sequence() []byte {
	var h head
	full := e.src.subX == 0
	h.put(b2i(full), 3) // the profile
	h.put(0, 1+1+1+1+5+12)
	level := Level(e.width, e.height)
	h.put(level, 5)
	if level > 7 {
		h.put(0, 1)
	}
	w, l := log2(1, e.width), log2(1, e.height)
	w, l = max(w, 1), max(l, 1)
	h.put(w-1, 4)
	h.put(l-1, 4)
	h.put(e.width-1, w)
	h.put(e.height-1, l)
	// No frame numbers, blocks of 128, filtered intra prediction and edges,
	// mixed prediction, masks, warps, second filters, order of pictures.
	h.put(0, 1+1+1+1+1+1+1+1+1)
	h.put(0, 1+1) // the tools for screens are off
	h.put(0, 1+1+1)
	h.put(0, 1) // 8 bits
	if !full {
		h.put(0, 1) // it has colours
	}
	matrix := int(e.color.Matrix)
	h.put(b2i(matrix != 0), 1)
	if matrix != 0 {
		primaries, transfer := matrix, matrix
		if matrix == 9 {
			transfer = 14
		}
		h.put(primaries, 8)
		h.put(transfer, 8)
		h.put(matrix, 8)
	}
	h.put(b2i(e.color.Full), 1)
	if !full {
		h.put(0, 2) // where the chroma's samples are isn't said
	}
	h.put(0, 1+1)
	h.put(1, 1)
	return h.b
}

// frame writes the frame header.
func (e *Encoder) frame(h *head, aside bool, bytes int) {
	h.put(0, 1)
	if e.key {
		h.put(0, 2)
		h.put(1, 1)
		h.put(0, 1+1) // the probabilities adapt; the size is the sequence's
		h.put(0, 1)
	} else {
		h.put(1, 2)
		h.put(1, 1)
		h.put(0, 1+1+1)
		h.put(0, 3) // the probabilities are the first reference's
		h.put(b2i(!aside), 8)
		h.put(0, 7*3) // all references are the same picture
		h.put(0, 1)
		h.put(0, 1) // quarters of a sample
		h.put(0, 1+2+1)
	}
	h.put(0, 1) // later pictures get the probabilities
	h.put(1, 1)
	limits := func(least, now, most int) {
		for i := least; i < most; i++ {
			h.put(b2i(i < now), 1)
			if i >= now {
				break
			}
		}
	}
	across, down := e.tileCols[len(e.tileCols)-1], e.tileRow[len(e.tileRow)-1]
	limits(e.leastAcross, e.tilesAcross, log2(1, min(across, 64)))
	limits(e.tilesDown, e.tilesDown, log2(1, min(down, 64)))
	if n := e.tilesAcross + e.tilesDown; n > 0 {
		h.put(0, n)
		h.put(bytes-1, 2)
	}
	h.put(e.qi, 8)
	h.put(0, 1+1+1+1)
	h.put(0, 1+1) // no segments, one quantizer
	h.put(e.level, 6)
	h.put(e.level, 6)
	if e.level > 0 {
		h.put(e.level, 6)
		h.put(e.level, 6)
	}
	h.put(0, 3+1)
	h.put(0, 1) // the largest transforms
	if !e.key {
		h.put(0, 1)
	}
	h.put(1, 1) // few kinds of them
	if !e.key {
		h.put(0, 7)
	}
}
