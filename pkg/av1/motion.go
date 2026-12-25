package av1

// The ways to have a vector.
const (
	modeNearest = iota
	modeNear
	modeGlobal // none
	modeNew
)

// motion is what the blocks around say of a block's vector.
type motion struct {
	list           [10]candidate
	n              int
	newCtx, refCtx int
}

type candidate struct {
	move   vector
	weight int
}

// sure is the weight of candidates that touch the block.
const sure = 640

// add gives a candidate from the block b more weight.
func (m *motion) add(b *info, weight int, matches, fresh *int) {
	if !b.inter {
		return
	}
	*matches = 1
	if fresh != nil && b.fresh {
		*fresh = 1
	}
	for i := range m.list[:m.n] {
		if m.list[i].move == b.move {
			m.list[i].weight += weight
			return
		}
	}
	if m.n < 8 {
		m.list[m.n] = candidate{b.move, weight}
		m.n++
	}
}

// candidates looks at the blocks around the current one, as the specification
// says in 7.10.2. Lengths are in units of 4 samples.
func (c *coder) candidates(m *motion) {
	e := c.e
	*m = motion{}
	units := 2 << c.size
	at := c.row*e.cols + c.col
	wide, high := min(units, 2*(e.cols-c.col), 2*(c.colEnd-c.col)), min(units, 2*(c.rowEnd-c.row))
	// scan goes along the blocks beside: by is from one to the next, and rows
	// how many there are to look at. It says how many of them it has done.
	scan := func(first, by, most, rows, step int, matches, fresh *int) int {
		b := &e.infos[first]
		size := 2 << b.size
		if units <= size {
			weight := max(2, min(2*rows, size))
			m.add(b, max(step, units)*weight, matches, fresh)
			return weight / 2
		}
		for k := 0; ; {
			long := max(step, size)
			m.add(b, long*2, matches, fresh)
			if k += long; k >= most {
				return 1
			}
			b = &e.infos[first+k/2*by]
			size = 2 << b.size
		}
	}
	step := 1
	if units >= 16 {
		step = 4
	}
	fresh, above, left := 0, 0, 0
	rows, cols := min(c.row-c.rowStart, 3), min(c.col-c.colStart, 3)
	doneRows, doneCols := 0, 0
	if c.hasAbove {
		doneRows = scan(at-e.cols, 1, wide, rows, step, &above, &fresh)
	}
	if c.hasLeft {
		doneCols = scan(at-1, e.cols, high, cols, step, &left, &fresh)
	}
	size := 1 << c.size
	if c.hasAbove && c.col+size < c.colEnd && c.rightIsDone(size) {
		m.add(&e.infos[at-e.cols+size], 4, &above, &fresh)
	}
	near, touching := above+left, m.n
	for i := range m.list[:m.n] {
		m.list[i].weight += sure
	}
	if c.hasAbove && c.hasLeft {
		m.add(&e.infos[at-e.cols-1], 4, &above, nil)
	}
	step = max(step, 2)
	for n := 2; n <= 3; n++ {
		if c.hasAbove && n > doneRows && n <= rows {
			doneRows += scan(at-n*e.cols, 1, wide, 1+rows-n, step, &above, nil)
		}
		if c.hasLeft && n > doneCols && n <= cols {
			doneCols += scan(at-n, e.cols, high, 1+cols-n, step, &left, nil)
		}
	}
	all := above + left
	switch near {
	case 0:
		m.refCtx, m.newCtx = min(2, all), min(1, all)
	case 1:
		m.refCtx, m.newCtx = min(3*all, 4), 3-fresh
	default:
		m.refCtx, m.newCtx = 5, 5-fresh
	}
	order := func(list []candidate) {
		for i := range list {
			for k := i; k > 0 && list[k-1].weight < list[k].weight; k-- {
				list[k-1], list[k] = list[k], list[k-1]
			}
		}
	}
	order(m.list[:touching])
	order(m.list[touching:m.n])

	more := func(b *info) {
		if !b.inter {
			return
		}
		for _, o := range m.list[:m.n] {
			if o.move == b.move {
				return
			}
		}
		m.list[m.n] = candidate{b.move, 2}
		m.n++
	}
	least := min(wide, high)
	if c.hasAbove {
		for k := 0; k < least && m.n < 2; k += 2 << e.infos[at-e.cols+k/2].size {
			more(&e.infos[at-e.cols+k/2])
		}
	}
	if c.hasLeft {
		for k := 0; k < least && m.n < 2; k += 2 << e.infos[at-1+k/2*e.cols].size {
			more(&e.infos[at-1+k/2*e.cols])
		}
	}
	// They don't go far beyond the picture.
	for i := range m.list[:m.n] {
		v := &m.list[i].move
		v.x = int16(min(max(int(v.x), -(2*c.col+units+4)*32), (2*(e.cols-c.col)+4)*32))
		v.y = int16(min(max(int(v.y), -(2*c.row+units+4)*32), (2*(e.rows-c.row)+4)*32))
	}
}

// rightIsDone is whether the block above on the right was coded already.
func (c *coder) rightIsDone(size int) bool {
	row, col := c.row&7, c.col&7
	if row == 0 {
		return true
	}
	if col+size >= 8 {
		return false
	}
	order := func(row, col int) (n int) {
		for i := range 3 {
			n |= (col>>i&1 | row>>i&1<<1) << (2 * i)
		}
		return n
	}
	return order(row-1, col+size) < order(row, col)
}

// vector writes how a block gets its vector v.
func (c *coder) vector(m *motion, mode int, v vector) {
	w := &c.w
	first := func(i int) { // the first of the rest of the list
		ctx := 0
		if a, b := m.list[i].weight >= sure, m.list[i+1].weight >= sure; !b {
			ctx = 1 + b2i(!a)
		}
		w.flag(atDRL+2*ctx, false)
	}
	w.flag(atNew+2*m.newCtx, mode != modeNew)
	if mode != modeNew {
		w.flag(atGlobal, mode != modeGlobal)
		if mode != modeGlobal {
			w.flag(atRefMV+2*m.refCtx, mode == modeNear)
			if mode == modeNear && m.n > 2 {
				first(1)
			}
		}
		return
	}
	if m.n > 1 {
		first(0)
	}
	dy, dx := int(v.y)-int(m.list[0].move.y), int(v.x)-int(m.list[0].move.x)
	w.symbol(atJoint, 4, 2*b2i(dy != 0)+b2i(dx != 0))
	const other = atClassX - atClassY
	for i, d := range [2]int{dy, dx} {
		if d == 0 {
			continue
		}
		at := i * other
		w.flag(at+atMVSignY, d < 0)
		d = max(d, -d) - 1
		quarters := d >> 1 & 3
		if d >>= 3; d < 2 {
			w.symbol(at+atClassY, 11, 0)
			w.flag(at+atClass0Y, d == 1)
			w.symbol(at+atClass0FrY+4*d, 4, quarters)
			continue
		}
		class := 0
		for d>>class > 1 {
			class++
		}
		w.symbol(at+atClassY, 11, class)
		for k := range class {
			w.flag(at+atBitsY+2*k, d>>k&1 != 0)
		}
		w.symbol(at+atFrY, 4, quarters)
	}
}
