package vp8

// This file has what only pictures that are predicted from others need:
// their headers (section 9.7 to 9.11), the modes and motion vectors of their
// macroblocks (sections 16 and 17) and the prediction (section 18).

const (
	mvShort = 2 // the first of 7 probabilities for the values 0 to 7
	mvLong  = 9 // of 10 for the bits of larger ones
	nMVProb = 19
)

var (
	defaultYModeProb  = [4]uint8{112, 86, 140, 37}
	defaultUVModeProb = [3]uint8{162, 101, 204}
	keyUVModeProb     = [3]uint8{142, 114, 183}
	subModeProb       = [9]uint8{120, 90, 79, 133, 87, 85, 80, 111, 151}

	defaultMVProb = [2][nMVProb]uint8{
		{162, 128, 225, 146, 172, 147, 214, 39, 156, 128, 129, 132, 75, 145, 178, 206, 239, 254, 254},
		{164, 128, 204, 170, 119, 235, 140, 230, 228, 128, 130, 130, 74, 148, 180, 203, 236, 254, 254},
	}
	mvUpdateProb = [2][nMVProb]uint8{
		{237, 246, 253, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 250, 250, 252, 254, 254},
		{231, 243, 245, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 251, 251, 254, 254, 254},
	}

	modeContext = [6][4]uint8{{7, 1, 1, 143}, {14, 18, 14, 107}, {135, 64, 57, 68}, {60, 56, 128, 65}, {159, 134, 128, 34}, {234, 188, 128, 28}}
	splitProb   = [3]uint8{110, 111, 150}
	subMVProb   = [5][3]uint8{{147, 136, 18}, {106, 145, 1}, {179, 121, 1}, {223, 1, 34}, {208, 1, 1}}

	sixtap = [8][6]int32{
		{0, 0, 128, 0, 0, 0}, {0, -6, 123, 12, -1, 0}, {2, -11, 108, 36, -8, 1}, {0, -9, 93, 50, -6, 0},
		{3, -16, 77, 77, -16, 3}, {0, -6, 50, 93, -9, 0}, {1, -8, 36, 108, -11, 2}, {0, -1, 12, 123, -6, 0},
	}
)

// mv is a motion vector in quarters of a luma sample.
type mv struct{ x, y int16 }

func (a mv) plus(b mv) mv { return mv{a.x + b.x, a.y + b.y} }

// motion is where a macroblock is predicted from. The vectors are zero in one
// that is not predicted from another picture.
type motion struct {
	ref   uint8
	split bool
	zero  bool   // it was said to have none
	mv    [16]mv // of each 4x4 block; the last stands for the macroblock
}

func (d *Decoder) parseInterHeader() {
	eight := func() uint8 { return uint8(d.fp.readUint(uniformProb, 8)) }
	d.probIntra, d.probLast, d.probGolden = eight(), eight(), eight()
	if d.fp.readBit(uniformProb) {
		for i := range d.probs.yMode {
			d.probs.yMode[i] = eight()
		}
	}
	if d.fp.readBit(uniformProb) {
		for i := range d.probs.uvMode {
			d.probs.uvMode[i] = eight()
		}
	}
	for i := range d.probs.mv {
		for j := range d.probs.mv[i] {
			if d.fp.readBit(mvUpdateProb[i][j]) {
				p := uint8(d.fp.readUint(uniformProb, 7)) << 1
				d.probs.mv[i][j] = max(p, 1)
			}
		}
	}
}

// parseIntraModes reads the modes of a macroblock that is not predicted from
// another picture, in one that is.
func (d *Decoder) parseIntraModes() {
	p := &d.probs.yMode
	d.usePredY16 = true
	switch {
	case !d.fp.readBit(p[0]):
		d.predY16 = predDC
	case !d.fp.readBit(p[1]):
		d.predY16 = predVE
		if d.fp.readBit(p[2]) {
			d.predY16 = predHE
		}
	case !d.fp.readBit(p[3]):
		d.predY16 = predTM
	default:
		d.usePredY16 = false
		for j := range d.predY4 {
			for i := range d.predY4[j] {
				d.predY4[j][i] = d.readSubMode(&subModeProb)
			}
		}
	}
	d.parsePredModeC8(&d.probs.uvMode)
}

func (d *Decoder) readMV() (v mv) {
	v.y = d.readMVPart(&d.probs.mv[0])
	v.x = d.readMVPart(&d.probs.mv[1])
	return v
}

func (d *Decoder) readMVPart(p *[nMVProb]uint8) int16 {
	r, x := &d.fp, int16(0)
	bit := func(i, shift int) int16 {
		if r.readBit(p[i]) {
			return 1 << shift
		}
		return 0
	}
	if r.readBit(p[0]) {
		for i := range 3 {
			x += bit(mvLong+i, i)
		}
		for i := 9; i > 3; i-- {
			x += bit(mvLong+i, i)
		}
		if x&^15 == 0 || r.readBit(p[mvLong+3]) {
			x += 8
		}
	} else if !r.readBit(p[mvShort]) {
		if !r.readBit(p[mvShort+1]) {
			x = bit(mvShort+2, 0)
		} else {
			x = 2 + bit(mvShort+3, 0)
		}
	} else if !r.readBit(p[mvShort+4]) {
		x = 4 + bit(mvShort+5, 0)
	} else {
		x = 6 + bit(mvShort+6, 0)
	}
	if x != 0 && r.readBit(p[1]) {
		x = -x
	}
	return x
}

// around finds the vectors around a macroblock, the most frequent first (section
// 18.3): near has the best one to go on from and then those that a mode is for,
// count which probabilities the modes have.
func (d *Decoder) around(reference uint8, mbx, mby int) (near [3]mv, count [4]int) {
	at := (mby+1)*(d.mbw+1) + mbx + 1
	above, left, corner := &d.motion[at-d.mbw-1], &d.motion[at-1], &d.motion[at-d.mbw-2]
	var near4 [4]mv
	n := 0
	for i, o := range [3]*motion{above, left, corner} {
		weight := 2 - i/2
		if o.ref == refIntra {
			continue
		}
		v := o.mv[15]
		if v == (mv{}) {
			count[0] += weight
			continue
		}
		if d.signBias[o.ref] != d.signBias[reference] {
			v = mv{-v.x, -v.y}
		}
		if n == 0 || v != near4[n] {
			n++
			near4[n] = v
		}
		count[n] += weight
	}
	if count[3] > 0 && near4[3] == near4[1] {
		count[1]++
	}
	count[3] = 0
	for i, o := range [3]*motion{above, left, corner} {
		if o.split {
			count[3] += 2 - i/2
		}
	}
	if count[2] > count[1] {
		count[1], count[2] = count[2], count[1]
		near4[1], near4[2] = near4[2], near4[1]
	}
	if count[1] >= count[0] {
		near4[0] = near4[1]
	}
	// Not further from the picture than its own size.
	lo := mv{int16(-64*mbx - 64), int16(-64*mby - 64)}
	hi := mv{int16(64*(d.mbw-1-mbx) + 64), int16(64*(d.mbh-1-mby) + 64)}
	clamp := func(v mv) mv { return mv{min(max(v.x, lo.x), hi.x), min(max(v.y, lo.y), hi.y)} }
	return [3]mv{clamp(near4[0]), clamp(near4[1]), clamp(near4[2])}, count
}

// parseMotion reads where a macroblock is predicted from. m has its
// reference.
func (d *Decoder) parseMotion(m *motion, mbx, mby int) {
	near, count := d.around(m.ref, mbx, mby)
	best := near[0]
	var v mv
	switch r := &d.fp; {
	case !r.readBit(modeContext[count[0]][0]):
		m.zero = true
	case !r.readBit(modeContext[count[1]][1]):
		v = near[1]
	case !r.readBit(modeContext[count[2]][2]):
		v = near[2]
	case !r.readBit(modeContext[count[3]][3]):
		v = best.plus(d.readMV())
	default:
		at := (mby+1)*(d.mbw+1) + mbx + 1
		d.parseSplit(m, &d.motion[at-d.mbw-1], &d.motion[at-1], best)
		return
	}
	for i := range m.mv {
		m.mv[i] = v
	}
}

// parseSplit reads the vectors of a macroblock in parts.
func (d *Decoder) parseSplit(m, above, left *motion, best mv) {
	m.split = true
	w, h := 1, 1 // of a part, in blocks
	switch r := &d.fp; {
	case !r.readBit(splitProb[0]):
	case !r.readBit(splitProb[1]):
		w, h = 2, 2
	case !r.readBit(splitProb[2]):
		w, h = 4, 2
	default:
		w, h = 2, 4
	}
	for y := 0; y < 4; y += h {
		for x := 0; x < 4; x += w {
			i := 4*y + x
			var l, a mv
			if x > 0 {
				l = m.mv[i-1]
			} else {
				l = left.mv[i+3]
			}
			if y > 0 {
				a = m.mv[i-4]
			} else {
				a = above.mv[i+12]
			}
			context := 0
			switch {
			case l == a && l == (mv{}):
				context = 4
			case l == a:
				context = 3
			case a == (mv{}):
				context = 2
			case l == (mv{}):
				context = 1
			}
			var v mv
			switch p := &subMVProb[context]; {
			case !d.fp.readBit(p[0]):
				v = l
			case !d.fp.readBit(p[1]):
				v = a
			case !d.fp.readBit(p[2]):
			default:
				v = best.plus(d.readMV())
			}
			for j := range h {
				for k := range w {
					m.mv[i+4*j+k] = v
				}
			}
		}
	}
}

// predictInter fills the workspace with what m points at.
func (d *Decoder) predictInter(m *motion, mbx, mby int) {
	ref := d.refs[m.ref]
	luma := plane{ref.Y, ref.YStride, 16 * d.mbw, 16 * d.mbh}
	cb, cr := plane{ref.Cb, ref.CStride, 8 * d.mbw, 8 * d.mbh}, plane{ref.Cr, ref.CStride, 8 * d.mbw, 8 * d.mbh}
	chroma := func(x, y, n int, vx, vy int) {
		if d.version == 3 { // whole samples only
			vx, vy = vx&^7, vy&^7
		}
		px, py := 8*mbx+x+vx>>3, 8*mby+y+vy>>3
		d.predict(ybrBY+y, ybrBX+x, n, &cb, px, py, vx&7, vy&7)
		d.predict(ybrRY+y, ybrRX+x, n, &cr, px, py, vx&7, vy&7)
	}
	if !m.split {
		vx, vy := int(m.mv[0].x), int(m.mv[0].y)
		d.predict(ybrYY, ybrYX, 16, &luma, 16*mbx+vx>>2, 16*mby+vy>>2, vx&3*2, vy&3*2)
		chroma(0, 0, 8, vx, vy)
		return
	}
	for y := 0; y < 4; y += 2 {
		for x := 0; x < 4; x += 2 {
			i := 4*y + x
			q := [4]mv{m.mv[i], m.mv[i+1], m.mv[i+4], m.mv[i+5]}
			n, size := 4, 4
			if q[0] == q[1] && q[0] == q[2] && q[0] == q[3] {
				n, size = 1, 8
			}
			sx, sy := 0, 0
			for j, v := range q {
				sx, sy = sx+int(v.x), sy+int(v.y)
				if j < n {
					bx, by, vx, vy := 4*(x+j&1), 4*(y+j>>1), int(v.x), int(v.y)
					d.predict(ybrYY+by, ybrYX+bx, size, &luma, 16*mbx+bx+vx>>2, 16*mby+by+vy>>2, vx&3*2, vy&3*2)
				}
			}
			chroma(2*x, 2*y, 4, average(sx), average(sy))
		}
	}
}

// average is a quarter of s, rounded away from zero at a half.
func average(s int) int {
	if s < 0 {
		return -((2 - s) >> 2)
	}
	return (s + 2) >> 2
}

type plane struct {
	pix          []uint8
	stride, w, h int
}

// predict puts the n by n samples at x, y of p in the workspace at row and
// col, moved on by fx and fy eighths of a sample. Beyond its edges a picture
// goes on with the samples at the edge.
func (d *Decoder) predict(row, col, n int, p *plane, x, y, fx, fy int) {
	pix, stride, at := p.pix, p.stride, y*p.stride+x
	if x < 2 || y < 2 || x+n+3 > p.w || y+n+3 > p.h {
		size := n + 5
		for j := range size {
			from := p.pix[min(max(y-2+j, 0), p.h-1)*p.stride:][:p.w]
			for i := range size {
				d.edge[j*size+i] = from[min(max(x-2+i, 0), p.w-1)]
			}
		}
		pix, stride, at = d.edge[:], size, 2*size+2
	}
	if fx == 0 && fy == 0 {
		for j := range n {
			copy(d.ybr[row+j][col:col+n], pix[at+j*stride:])
		}
		return
	}
	if d.version != 0 {
		a, b := int32(128-16*fx), int32(16*fx)
		for j := range n + 1 {
			from, to := pix[at+j*stride:][:n+1], d.tmp[j*n:][:n]
			for i := range to {
				to[i] = uint8((int32(from[i])*a + int32(from[i+1])*b + 64) >> 7)
			}
		}
		a, b = int32(128-16*fy), int32(16*fy)
		for j := range n {
			from, next, to := d.tmp[j*n:][:n], d.tmp[(j+1)*n:][:n], d.ybr[row+j][col:][:n]
			for i := range to {
				to[i] = uint8((int32(from[i])*a + int32(next[i])*b + 64) >> 7)
			}
		}
		return
	}
	if fy == 0 {
		f := &sixtap[fx]
		for j := range n {
			tapRow(d.ybr[row+j][col:][:n], pix[at-2+j*stride:][:n+5], f)
		}
		return
	}
	from, step, first := pix, stride, at-2*stride
	if fx != 0 {
		f := &sixtap[fx]
		for j := range n + 5 {
			tapRow(d.tmp[j*n:][:n], pix[first-2+j*stride:][:n+5], f)
		}
		from, step, first = d.tmp[:], n, 0
	}
	f := &sixtap[fy]
	f0, f1, f2, f3, f4, f5 := f[0], f[1], f[2], f[3], f[4], f[5]
	for j := range n {
		r := first + j*step
		r0, r1, r2, r3, r4, r5 := from[r:][:n], from[r+step:][:n], from[r+2*step:][:n], from[r+3*step:][:n], from[r+4*step:][:n], from[r+5*step:][:n]
		to := d.ybr[row+j][col:][:n]
		for i := range to {
			to[i] = clip8((int32(r0[i])*f0 + int32(r1[i])*f1 + int32(r2[i])*f2 + int32(r3[i])*f3 + int32(r4[i])*f4 + int32(r5[i])*f5 + 64) >> 7)
		}
	}
}

// tapRow filters from, which begins 2 samples before to does.
func tapRow(to, from []uint8, f *[6]int32) {
	f0, f1, f2, f3, f4, f5 := f[0], f[1], f[2], f[3], f[4], f[5]
	for i := range to {
		s := from[i : i+6 : i+6]
		to[i] = clip8((int32(s[0])*f0 + int32(s[1])*f1 + int32(s[2])*f2 + int32(s[3])*f3 + int32(s[4])*f4 + int32(s[5])*f5 + 64) >> 7)
	}
}
