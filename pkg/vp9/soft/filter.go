package soft

// The loop filter (8.8), a 64x64 block at a time: its vertical edges, then
// its horizontal ones.

// marks say which edges of a 64x64 block are filtered, and how. The first
// index is 0 for luma and 1 for chroma. A bit is 8 samples of an edge.
type marks struct {
	left  [2][3][8]uint8 // by filter: 4, 8 and 16 samples
	above [2][3][8]uint8
	inner [2][8]uint8 // both ways, in the middle of 8x8 samples
	level [8][8]uint8
}

// limits are a filter level's.
type limits struct{ inside, edge, variance int32 }

func limitsOf(sharpness uint32) (t [64]limits) {
	for i := range t {
		v := int32(i)
		in := v
		if sharpness > 0 {
			if in >>= 1; sharpness > 4 {
				in >>= 1
			}
			in = min(in, 9-int32(sharpness))
		}
		in = max(in, 1)
		t[i] = limits{in, 2*(v+2) + in, v >> 4}
	}
	return t
}

// mark notes the edges of a block: w x h in 8x8 blocks, as much of it as is
// in the picture.
func (e *engine[T]) mark(row, col, w, h int, b *info, chroma int) {
	inter := b.ref[0] > 0
	mode := 0
	if inter && b.mode != modeZero {
		mode = 1
	}
	level := e.levels[b.segment&7][max(b.ref[0], 0)&3][mode]
	if level == 0 {
		return
	}
	m := &e.marks[row>>3*e.superCols+col>>3]
	x, y := col&7, row&7
	for i := y; i < y+h; i++ {
		l := m.level[i][x : x+w]
		for j := range l {
			l[j] = level
		}
	}
	whole := b.skip && inter
	m.add(0, x, y, w, h, int(b.tx), whole, false, false)
	if e.subX[1]&e.subY[1] == 1 && (row|col)&1 == 0 {
		m.add(1, x>>1, y>>1, (w+1)>>1, (h+1)>>1, chroma, whole, col+w == e.miCols && e.miCols&1 != 0, row+h == e.miRows && e.miRows&1 != 0)
	}
}

// add marks w x h places. whole is for a block without edges inside it;
// lastX and lastY for one whose last column or row is only half there.
func (m *marks) add(plane, x, y, w, h, tx int, whole, lastX, lastY bool) {
	across := uint8((1<<w - 1) << x)
	kind := min(tx, 2)
	left := across & [4]uint8{0xff, 0xff, 0x55, 0x11}[tx]
	if whole {
		left = 1 << x
	}
	for i := y; i < y+h; i++ {
		l := left
		if lastX && kind == 2 { // no wide filter there
			last := uint8(1) << (x + w - 1)
			m.left[plane][1][i] |= l & last
			l &^= last
		}
		if kind == 0 { // at least 8 samples between blocks of 32x32
			m.left[plane][1][i] |= l & 0x11
			l &= 0xee
		}
		m.left[plane][kind][i] |= l
		if i == y || !whole && i&(max(1<<tx>>1, 1)-1) == 0 {
			k := kind
			if k == 0 && i&3 == 0 || k == 2 && lastY && i == y+h-1 {
				k = 1
			}
			m.above[plane][k][i] |= across
		}
	}
	if !whole && tx == 0 {
		if lastX {
			across &^= 1 << (x + w - 1)
		}
		for i := y; i < y+h; i++ {
			m.inner[plane][i] |= across
		}
	}
}

// smooth filters the 64x64 block at (row, col), in 8x8 blocks.
func (e *engine[T]) smooth(row, col int) {
	m := &e.marks[row>>3*e.superCols+col>>3]
	var other marks
	if e.subX[1] != e.subY[1] {
		e.chromaMarks(&other, row, col)
	}
	for plane := range e.pic.p {
		m, sx, sy, sub := m, e.subX[plane], e.subY[plane], 0
		switch {
		case sx&sy == 1:
			sub = 1
		case sx != sy:
			m = &other
		}
		stride := e.pic.stride[plane]
		p := e.pic.p[plane]
		at := row*8>>sy*stride + col*8>>sx
		rows := (min(e.miRows-row, 8) + sy) >> sy
		for y := 0; y < rows; y++ {
			four, eight, wide, inner := m.left[sub][0][y], m.left[sub][1][y], m.left[sub][2][y], m.inner[sub][y]
			if col == 0 {
				four, eight, wide = four&^1, eight&^1, wide&^1
			}
			for x, bits := 0, four|eight|wide|inner; bits != 0; x, bits = x+1, bits>>1 {
				if bits&1 == 0 {
					continue
				}
				l := &e.limits[m.level[y<<sy&7][x<<sx&7]&63]
				at := at + y*8*stride + x*8
				switch b := uint8(1) << x; {
				case wide&b != 0:
					edge16(p, at, 1, stride, l, e.shift)
				case eight&b != 0:
					edge8(p, at, 1, stride, l, e.shift)
				case four&b != 0:
					edge4(p, at, 1, stride, l, e.shift)
				}
				if inner>>x&1 != 0 {
					edge4(p, at+4, 1, stride, l, e.shift)
				}
			}
		}
		for y := 0; y < rows; y++ {
			four, eight, wide, inner := m.above[sub][0][y], m.above[sub][1][y], m.above[sub][2][y], m.inner[sub][y]
			if row+y == 0 {
				four, eight, wide = 0, 0, 0
			}
			if sy == 1 && row+2*y == e.miRows-1 {
				inner = 0
			}
			for x, bits := 0, four|eight|wide|inner; bits != 0; x, bits = x+1, bits>>1 {
				if bits&1 == 0 {
					continue
				}
				l := &e.limits[m.level[y<<sy&7][x<<sx&7]&63]
				at := at + y*8*stride + x*8
				switch b := uint8(1) << x; {
				case wide&b != 0:
					edge16(p, at, stride, 1, l, e.shift)
				case eight&b != 0:
					edge8(p, at, stride, 1, l, e.shift)
				case four&b != 0:
					edge4(p, at, stride, 1, l, e.shift)
				}
				if inner>>x&1 != 0 {
					edge4(p, at+4*stride, stride, 1, l, e.shift)
				}
			}
		}
	}
}

// chromaMarks makes the luma marks of m those of chroma that is halved one way
// only, at (row, col). They depend on the blocks at every other place, as
// libvpx has it (vp9_filter_block_plane_non420).
func (e *engine[T]) chromaMarks(m *marks, row, col int) {
	sx, sy := e.subX[1], e.subY[1]
	from := &e.marks[row>>3*e.superCols+col>>3]
	m.level = from.level
	for r := 0; r < 8 && row+r < e.miRows; r += 1 << sy {
		for c := 0; c < 8 && col+c < e.miCols; c += 1 << sx {
			if from.level[r][c] == 0 {
				continue
			}
			b := &e.infos[(row+r)*e.miCols+col+c]
			w, h := int(b.size&3), int(b.size>>2)
			tx := 0
			if !b.small {
				tx = min(int(b.tx), w+1-sx, h+1-sy)
			}
			whole := b.skip && b.ref[0] > 0
			x, y := c>>sx, r>>sy
			bit := uint8(1) << x
			lastX, lastY := sx == 1 && col+c == e.miCols-1, sy == 1 && row+r == e.miRows-1
			// kind is the filter for an edge at place i, or -1.
			kind := func(i int, last bool) int {
				switch {
				case i&(1<<tx>>1-b2i(tx > 0)) != 0:
					return -1
				case tx >= 2 && last || tx == 0 && i&3 == 0:
					return 1
				}
				return min(tx, 2)
			}
			if k := kind(x, lastX); k >= 0 && (!whole || c&(1<<w-1) == 0) {
				m.left[0][k][y] |= bit
			}
			if k := kind(y, lastY); k >= 0 && (!whole || r&(1<<h-1) == 0) {
				m.above[0][k][y] |= bit
			}
			if !whole && tx == 0 && !lastX {
				m.inner[0][y] |= bit
			}
		}
	}
}

func abs(v int32) int32 {
	s := v >> 31
	return (v ^ s) - s
}

// narrow is the filter of 4 samples, for a and b on one side and c and d on
// the other.
func narrow[T sample](a, b, c, d int32, l *limits, shift uint) (T, T, T, T) {
	bound := int32(128) << shift
	limit := func(v int32) int32 { return min(max(v, -bound), bound-1) }
	rough := abs(a-b) > l.variance<<shift || abs(d-c) > l.variance<<shift
	f := 3 * (c - b)
	if rough {
		f += limit(a - d)
	}
	f = limit(f)
	f1, f2 := limit(f+4)>>3, limit(f+3)>>3
	top := 2*bound - 1
	b, c = b+f2, c-f1
	if !rough {
		f = (f1 + 1) >> 1
		a, d = a+f, d-f
	}
	return clip[T](a, top), clip[T](b, top), clip[T](c, top), clip[T](d, top)
}

// edge4 filters 8 lines, along apart, at an edge before p[at]; samples of a
// line are across apart.
func edge4[T sample](p []T, at, across, along int, l *limits, shift uint) {
	in, out := l.inside<<shift, l.edge<<shift
	for i := 0; i < 8; i, at = i+1, at+along {
		p3, p2, p1, p0 := int32(p[at-4*across]), int32(p[at-3*across]), int32(p[at-2*across]), int32(p[at-across])
		q0, q1, q2, q3 := int32(p[at]), int32(p[at+across]), int32(p[at+2*across]), int32(p[at+3*across])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > out || abs(p3-p2) > in || abs(p2-p1) > in || abs(p1-p0) > in ||
			abs(q1-q0) > in || abs(q2-q1) > in || abs(q3-q2) > in {
			continue
		}
		p[at-2*across], p[at-across], p[at], p[at+across] = narrow[T](p1, p0, q0, q1, l, shift)
	}
}

func edge8[T sample](p []T, at, across, along int, l *limits, shift uint) {
	in, out, flat := l.inside<<shift, l.edge<<shift, int32(1)<<shift
	for i := 0; i < 8; i, at = i+1, at+along {
		p3, p2, p1, p0 := int32(p[at-4*across]), int32(p[at-3*across]), int32(p[at-2*across]), int32(p[at-across])
		q0, q1, q2, q3 := int32(p[at]), int32(p[at+across]), int32(p[at+2*across]), int32(p[at+3*across])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > out || abs(p3-p2) > in || abs(p2-p1) > in || abs(p1-p0) > in ||
			abs(q1-q0) > in || abs(q2-q1) > in || abs(q3-q2) > in {
			continue
		}
		if abs(p1-p0) > flat || abs(q1-q0) > flat || abs(p2-p0) > flat || abs(q2-q0) > flat || abs(p3-p0) > flat || abs(q3-q0) > flat {
			p[at-2*across], p[at-across], p[at], p[at+across] = narrow[T](p1, p0, q0, q1, l, shift)
			continue
		}
		p[at-3*across], p[at-2*across], p[at-across], p[at], p[at+across], p[at+2*across] = middle[T](p3, p2, p1, p0, q0, q1, q2, q3)
	}
}

// middle is the filter of 8 samples.
func middle[T sample](p3, p2, p1, p0, q0, q1, q2, q3 int32) (a, b, c, d, e, f T) {
	s := 3*p3 + 2*p2 + p1 + p0 + q0 + 4
	a = T(s >> 3)
	s += p1 + q1 - p3 - p2
	b = T(s >> 3)
	s += p0 + q2 - p3 - p1
	c = T(s >> 3)
	s += q0 + q3 - p3 - p0
	d = T(s >> 3)
	s += q1 + q3 - p2 - q0
	e = T(s >> 3)
	s += q2 + q3 - p1 - q1
	return a, b, c, d, e, T(s >> 3)
}

func edge16[T sample](p []T, at, across, along int, l *limits, shift uint) {
	in, out, flat := l.inside<<shift, l.edge<<shift, int32(1)<<shift
	for i := 0; i < 8; i, at = i+1, at+along {
		p3, p2, p1, p0 := int32(p[at-4*across]), int32(p[at-3*across]), int32(p[at-2*across]), int32(p[at-across])
		q0, q1, q2, q3 := int32(p[at]), int32(p[at+across]), int32(p[at+2*across]), int32(p[at+3*across])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > out || abs(p3-p2) > in || abs(p2-p1) > in || abs(p1-p0) > in ||
			abs(q1-q0) > in || abs(q2-q1) > in || abs(q3-q2) > in {
			continue
		}
		if abs(p1-p0) > flat || abs(q1-q0) > flat || abs(p2-p0) > flat || abs(q2-q0) > flat || abs(p3-p0) > flat || abs(q3-q0) > flat {
			p[at-2*across], p[at-across], p[at], p[at+across] = narrow[T](p1, p0, q0, q1, l, shift)
			continue
		}
		p7, p6, p5, p4 := int32(p[at-8*across]), int32(p[at-7*across]), int32(p[at-6*across]), int32(p[at-5*across])
		q4, q5, q6, q7 := int32(p[at+4*across]), int32(p[at+5*across]), int32(p[at+6*across]), int32(p[at+7*across])
		if abs(p4-p0) > flat || abs(q4-q0) > flat || abs(p5-p0) > flat || abs(q5-q0) > flat ||
			abs(p6-p0) > flat || abs(q6-q0) > flat || abs(p7-p0) > flat || abs(q7-q0) > flat {
			p[at-3*across], p[at-2*across], p[at-across], p[at], p[at+across], p[at+2*across] = middle[T](p3, p2, p1, p0, q0, q1, q2, q3)
			continue
		}
		// A window of 15 samples, the middle one twice, moves over the edge.
		v := [30]int32{p7, p7, p7, p7, p7, p7, p7, p7, p6, p5, p4, p3, p2, p1, p0, q0, q1, q2, q3, q4, q5, q6, q7, q7, q7, q7, q7, q7, q7, q7}
		s := 7*p7 + p6 + p5 + p4 + p3 + p2 + p1 + p0 + q0 + 8
		to := at - 7*across
		for j := 8; j < 22; j++ {
			p[to] = T((s + v[j]) >> 4)
			s += v[j+8] - v[j-7]
			to += across
		}
	}
}
