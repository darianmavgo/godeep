package soft

import "godeep/pkg/vp9"

// Modes of prediction from other pictures; those inside a picture are 0 to 9.
const (
	modeNearest = 10 + iota
	modeNear
	modeZero
	modeNew
)

// vector is a motion vector in eighths of a sample.
type vector struct{ y, x int16 }

// info is what later blocks and pictures want to know of a block. Each 8x8
// samples of a picture have one.
type info struct {
	move      [2]vector
	ref       [2]int8 // 0 none (the first: intra), 1 last, 2 golden, 3 altref
	mode      uint8
	tx        uint8
	filter    uint8 // 3 for intra
	segment   uint8
	skip      bool
	predicted bool  // its segment
	small     bool  // less than 8x8
	size      uint8 // log2 of the 8x8 blocks across, and from bit 2 on down
}

// tile decodes a column of tiles.
type tile[T sample] struct {
	e      *engine[T]
	f      *vp9.Frame
	r      reader
	counts *vp9.Counts
	own    vp9.Counts
	depth  int
	top    int32 // the largest sample

	colStart, colEnd int // in 8x8 blocks

	// What the blocks to the left had, by place in the 64x64 block.
	leftParts [8]uint8
	leftSome  [3][16]uint8 // coefficients
	leftModes [16]uint8

	row, col          int // of the block, in 8x8
	toBottom, toRight int // from its end to the picture's, in eighths of a sample
	b                 info
	modes             [4]uint8     // of the 4x4 blocks in one of 8x8
	moves             [4][2]vector // the same

	coef    [1024]int32
	classes [1024]uint8
	edges   edges[T]
	around  [aroundStride * aroundRows]T
	middle  [64 * aroundRows]T
}

type damaged string

func (d damaged) Error() string { return "vp9: damaged: " + string(d) }

// partition decodes the block of 8<<n samples at (row, col), in 8x8 blocks.
func (t *tile[T]) partition(row, col, n int) {
	e := t.e
	if row >= e.miRows || col >= e.miCols {
		return
	}
	size := 1 << n
	half := size >> 1
	above, left := e.aboveParts[col:col+size], t.leftParts[row&7:][:size]
	ctx := n<<2 | int(left[0]>>n&1)<<1 | int(above[0]>>n&1)
	p := &t.f.Probs.Partition[ctx]
	if t.f.Intra() {
		p = &vp9.KeyPartition[ctx]
	}
	down, across := row+half < e.miRows, col+half < e.miCols
	kind := 3 // whole, two rows, two columns, four
	switch {
	case down && across:
		kind = t.r.symbol(treeFour, p[:])
	case across:
		kind = 1 + 2*t.r.bit(p[1])
	case down:
		kind = 2 + t.r.bit(p[2])
	}
	t.counts.Partition[ctx][kind]++
	w, h := n+1-kind>>1, n+1-kind&1 // log2, in 4x4 blocks
	switch {
	case n == 0:
		t.block(row, col, w, h)
	case kind == 3:
		t.partition(row, col, n-1)
		t.partition(row, col+half, n-1)
		t.partition(row+half, col, n-1)
		t.partition(row+half, col+half, n-1)
		return
	default:
		t.block(row, col, w, h)
		if kind == 1 && down {
			t.block(row+half, col, w, h)
		}
		if kind == 2 && across {
			t.block(row, col+half, w, h)
		}
	}
	for i := range above {
		above[i] = 15 << w & 15
	}
	for i := range left {
		left[i] = 15 << h & 15
	}
}

// block decodes a block of 4<<w by 4<<h samples.
func (t *tile[T]) block(row, col, w, h int) {
	e, f := t.e, t.f
	t.row, t.col = row, col
	small := min(w, h) == 0
	bw, bh := 1<<w>>1, 1<<h>>1 // in 8x8 blocks
	bw, bh = max(bw, 1), max(bh, 1)
	t.toBottom, t.toRight = (e.miRows-bh-row)*64, (e.miCols-bw-col)*64
	cols, rows := min(bw, e.miCols-col), min(bh, e.miRows-row)
	at := row*e.miCols + col
	var above, left *info
	if row > 0 {
		above = &e.infos[at-e.miCols]
	}
	if col > t.colStart {
		left = &e.infos[at-1]
	}

	b := &t.b
	*b = info{small: small, size: uint8(max(w, 1) - 1 | (max(h, 1)-1)<<2)}
	if !small && (e.subX[1] > e.subY[1] && w < h || e.subX[1] < e.subY[1] && w > h) {
		panic(damaged("a block whose chroma has no size")) // as libvpx sees it
	}
	t.segment(at, cols, rows, above, left)
	seg := &f.Seg
	on := func(feature int) bool { return seg.Enabled && seg.On[b.segment][feature] }
	if on(3) {
		b.skip = true
	} else {
		ctx := 0
		if above != nil && above.skip {
			ctx++
		}
		if left != nil && left.skip {
			ctx++
		}
		v := t.r.bit(f.Probs.Skip[ctx])
		t.counts.Skip[ctx][v]++
		b.skip = v != 0
	}
	inter := false
	if !f.Intra() {
		if on(2) {
			inter = seg.Value[b.segment][2] != 0
		} else {
			ctx := 0
			switch {
			case above != nil && left != nil:
				switch {
				case above.ref[0] == 0 && left.ref[0] == 0:
					ctx = 3
				case above.ref[0] == 0 || left.ref[0] == 0:
					ctx = 1
				}
			case above != nil && above.ref[0] == 0 || left != nil && left.ref[0] == 0:
				ctx = 2
			}
			v := t.r.bit(f.Probs.IsInter[ctx])
			t.counts.IsInter[ctx][v]++
			inter = v != 0
		}
	}
	t.transform(min(w, h), !small && (!b.skip || !inter), above, left)
	uv := 0
	switch {
	case inter:
		t.interModes(at, w, h, above, left)
	default:
		uv = t.intraModes(w, h, bw, bh)
	}
	if t.r.over() {
		panic(damaged("a tile ends early"))
	}

	// The infos are needed for this block's own vectors only of others.
	for y := 0; y < rows; y++ {
		line := e.infos[at+y*e.miCols:][:cols]
		for x := range line {
			line[x] = *b
		}
	}
	if small && inter {
		e.smalls[at] = [2][2]vector{t.moves[1], t.moves[2]}
	}

	quant := &e.quants[b.segment]
	uvTX := 0
	if !small {
		uvTX = min(int(b.tx), w-e.subX[1], h-e.subY[1])
	}
	if b.skip {
		for plane := range 3 {
			sx, sy := e.subX[plane], e.subY[plane]
			clear(e.aboveSome[plane][col*2>>sx:][:bw*2>>sx])
			clear(t.leftSome[plane][(row&7)*2>>sy:][:bh*2>>sy])
		}
	}
	if inter {
		t.predictInter(w, h)
	}
	some := false
	if !inter || !b.skip {
		for plane := range 3 {
			sub := min(plane, 1)
			tx, mode := int(b.tx), int(b.mode)
			if plane > 0 {
				tx, mode = uvTX, uv
			}
			sx, sy := e.subX[plane], e.subY[plane]
			n4w, n4h := bw*2>>sx, bh*2>>sy // in 4x4 blocks
			maxW, maxH := min(n4w, (e.miCols-col)*2>>sx), min(n4h, (e.miRows-row)*2>>sy)
			x0, y0 := col*8>>sx, row*8>>sy
			stride := e.pic.stride[plane]
			p := e.pic.p[plane]
			step := 1 << tx
			for y := 0; y < maxH; y += step {
				for x := 0; x < maxW; x += step {
					px, py := x0+4*x, y0+4*y
					at := py*stride + px
					kind := 0
					if !inter {
						mode := mode
						if small && plane == 0 {
							mode = int(t.modes[y<<1|x])
						}
						ed := &t.edges
						ed.hasAbove, ed.hasLeft = y > 0 || row > 0, x > 0 || col > t.colStart
						ed.collect(p, at, stride, 4*step, e.wide[plane]-px, e.high[plane]-py, tx == 0 && x+1 < n4w, T(t.top/2+1))
						predict(mode, p[at:], stride, 4*step, ed, t.top)
						if plane == 0 && tx < 3 && !e.lossless {
							kind = int(kinds[mode])
						}
					}
					if b.skip {
						continue
					}
					if n := t.residual(plane, tx, kind, b2i(inter), x0>>2+x, y0>>2&(15>>sy)+y, maxW-x, maxH-y, &quant[sub]); n > 0 {
						some = true
						if e.lossless {
							addLossless(p[at:], stride, &t.coef, t.top)
						} else {
							addTransform(p[at:], stride, &t.coef, tx, kind, n, t.top)
						}
					}
				}
			}
		}
	}
	if inter && !small && !b.skip && !some {
		// As if it had been skipped, for the filter and for later blocks.
		b.skip = true
		for y := 0; y < rows; y++ {
			line := e.infos[at+y*e.miCols:][:cols]
			for x := range line {
				line[x].skip = true
			}
		}
	}
	if f.Level > 0 {
		e.mark(row, col, cols, rows, b, uvTX)
	}
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}

// kinds are the transforms that go with the modes: 1 is ADST down, 2 across.
var kinds = [10]uint8{0, 1, 2, 0, 3, 1, 2, 2, 1, 3}

// residual reads the coefficients of the transform block at (x, y) of a
// plane, in 4x4 blocks; y counts from the 64x64 block. right and below are
// how many of them are in the picture.
func (t *tile[T]) residual(plane, tx, kind, inter, x, y, right, below int, quant *[2]int32) int {
	n := 1 << tx
	above, left := t.e.aboveSome[plane][x:x+n], t.leftSome[plane][y:y+n]
	var a, l uint8
	for i := range above {
		a |= above[i]
		l |= left[i]
	}
	eob := t.coefficients(min(plane, 1), tx, inter, scans[tx][kind], int(a+l), quant)
	v := uint8(0)
	if eob > 0 {
		v = 1
	}
	for i := range above {
		above[i], left[i] = 0, 0
		if i < right {
			above[i] = v
		}
		if i < below {
			left[i] = v
		}
	}
	return eob
}

// segment reads the block's segment (6.4.7, 6.4.12).
func (t *tile[T]) segment(at, cols, rows int, above, left *info) {
	e, seg, b := t.e, &t.f.Seg, &t.b
	if !seg.Enabled {
		return
	}
	before := uint8(7)
	for y := 0; y < rows; y++ {
		for _, v := range e.oldSegments[at+y*e.miCols:][:cols] {
			before = min(before, v)
		}
	}
	if !seg.UpdateMap {
		for y := 0; y < rows; y++ {
			copy(e.segments[at+y*e.miCols:][:cols], e.oldSegments[at+y*e.miCols:])
		}
		if !t.f.Intra() {
			b.segment = before
		}
		return
	}
	if seg.Temporal && !t.f.Intra() {
		ctx := 0
		if above != nil && above.predicted {
			ctx++
		}
		if left != nil && left.predicted {
			ctx++
		}
		b.predicted = t.r.bit(seg.PredProbs[ctx]) != 0
	}
	if b.predicted {
		b.segment = before
	} else {
		b.segment = uint8(t.r.symbol(treeSegment, seg.TreeProbs[:]))
	}
	for y := 0; y < rows; y++ {
		line := e.segments[at+y*e.miCols:][:cols]
		for x := range line {
			line[x] = b.segment
		}
	}
}

// transform reads the block's transform size, at most most.
func (t *tile[T]) transform(most int, coded bool, above, left *info) {
	most = min(most, 3)
	f := t.f
	if f.TXMode != vp9.TXSelect || !coded {
		t.b.tx = uint8(min(most, int(min(f.TXMode, 3))))
		return
	}
	a, l := most, most
	if above != nil && !above.skip {
		a = int(above.tx)
	}
	if left != nil && !left.skip {
		l = int(left.tx)
	}
	if left == nil {
		l = a
	}
	if above == nil {
		a = l
	}
	ctx := b2i(a+l > most)
	v := 0
	switch most {
	case 1:
		v = t.r.bit(f.Probs.TX8[ctx][0])
		t.counts.TX8[ctx][v]++
	case 2:
		v = t.r.symbol(treeThree, f.Probs.TX16[ctx][:])
		t.counts.TX16[ctx][v]++
	case 3:
		v = t.r.symbol(treeFour, f.Probs.TX32[ctx][:])
		t.counts.TX32[ctx][v]++
	}
	t.b.tx = uint8(v)
}

// intraModes reads the modes of a block predicted from its own picture,
// and returns the chroma's.
func (t *tile[T]) intraModes(w, h, bw, bh int) int {
	f, b := t.f, &t.b
	b.filter = 3
	key := f.Intra()
	above, left := t.e.aboveModes[2*t.col:][:2*bw], t.leftModes[2*(t.row&7):][:2*bh]
	read := func(a, l uint8, group int) uint8 {
		if key {
			return uint8(t.r.symbol(treeIntra, keyYMode[a][l][:]))
		}
		v := t.r.symbol(treeIntra, f.Probs.YMode[group][:])
		t.counts.YMode[group][v]++
		return uint8(v)
	}
	if b.small {
		for y := 0; y < 2; y += 1 << h {
			for x := 0; x < 2; x += 1 << w {
				v := read(above[x], left[y], 0)
				for i := y; i < y+1<<h; i++ {
					for j := x; j < x+1<<w; j++ {
						t.modes[i<<1|j], above[j], left[i] = v, v, v
					}
				}
			}
		}
		b.mode = t.modes[3]
	} else {
		b.mode = read(above[0], left[0], min(w, h, 3))
		for i := range above {
			above[i] = b.mode
		}
		for i := range left {
			left[i] = b.mode
		}
	}
	if key {
		return t.r.symbol(treeIntra, vp9.KeyUVMode[b.mode][:])
	}
	v := t.r.symbol(treeIntra, f.Probs.UVMode[b.mode][:])
	t.counts.UVMode[b.mode][v]++
	return v
}

// predictInter fills the block from the pictures it refers to.
func (t *tile[T]) predictInter(w, h int) {
	e, b := t.e, &t.b
	k := &kernels[b.filter&3]
	for i := range 2 {
		if b.ref[i] <= 0 {
			break
		}
		ref := int(b.ref[i]) - 1
		scaled := e.scales[ref].on
		for plane := range 3 {
			sx, sy := e.subX[plane], e.subY[plane]
			x, y := t.col*8>>sx, t.row*8>>sy
			bw, bh := max(4<<w, 8)>>sx, max(4<<h, 8)>>sy
			switch {
			case !b.small && scaled:
				t.scaledBlock(plane, ref, x, y, bw, bh, 0, 0, bw, bh, b.move[i], k, i > 0)
			case !b.small:
				t.interBlock(plane, ref, x, y, bw, bh, b.move[i], k, i > 0)
			case sx+sy == 0 && !scaled:
				for j := 0; j < 4; j++ {
					if w > 0 && j&1 != 0 || h > 0 && j&2 != 0 {
						continue
					}
					t.interBlock(plane, ref, x+j&1*4, y+j>>1*4, 4<<w, 4<<h, t.moves[j][i], k, i > 0)
				}
			case sx+sy == 0:
				for j := 0; j < 4; j++ {
					t.scaledBlock(plane, ref, x, y, bw, bh, j&1*4, j>>1*4, 4, 4, t.moves[j][i], k, i > 0)
				}
			case sx+sy == 1:
				// Two blocks of 4x4, each with the mean of two vectors. That the
				// second of 4:2:2 has the second and third's is libvpx's way.
				for j := range 2 {
					a, b := t.moves[j][i], t.moves[j+1+sy][i]
					m := vector{halved(int(a.y) + int(b.y)), halved(int(a.x) + int(b.x))}
					dx, dy := 4*j*sy, 4*j*sx
					if scaled {
						t.scaledBlock(plane, ref, x, y, bw, bh, dx, dy, 4, 4, m, k, i > 0)
					} else {
						t.interBlock(plane, ref, x+dx, y+dy, 4, 4, m, k, i > 0)
					}
				}
			default: // the mean of the four
				var sx, sy int
				for j := range t.moves {
					sx, sy = sx+int(t.moves[j][i].x), sy+int(t.moves[j][i].y)
				}
				mean := func(v int) int16 {
					if v < 0 {
						return int16((v - 2) / 4)
					}
					return int16((v + 2) / 4)
				}
				m := vector{mean(sy), mean(sx)}
				if scaled {
					t.scaledBlock(plane, ref, x, y, bw, bh, 0, 0, bw, bh, m, k, i > 0)
				} else {
					t.interBlock(plane, ref, x, y, bw, bh, m, k, i > 0)
				}
			}
		}
	}
}

// halved is half of v, rounded away from zero.
func halved(v int) int16 {
	if v < 0 {
		return int16((v - 1) / 2)
	}
	return int16((v + 1) / 2)
}
