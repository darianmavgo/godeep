package soft

import "godeep/pkg/vp9"

// near are the places, by block size, where vectors to predict from are
// looked for: rows and columns of 8x8 blocks (6.4.23).
var near = [13][8][2]int8{ // row, column
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{-1, 0}, {0, -1}, {-1, -1}, {-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {-2, -2}},
	{{0, -1}, {-1, 0}, {1, -1}, {-1, -1}, {0, -2}, {-2, 0}, {-2, -1}, {-1, -2}},
	{{-1, 0}, {0, -1}, {-1, 1}, {-1, -1}, {-2, 0}, {0, -2}, {-1, -2}, {-2, -1}},
	{{-1, 0}, {0, -1}, {-1, 1}, {1, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{0, -1}, {-1, 0}, {2, -1}, {-1, -1}, {-1, 1}, {0, -3}, {-3, 0}, {-3, -3}},
	{{-1, 0}, {0, -1}, {-1, 2}, {-1, -1}, {1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{-1, 1}, {1, -1}, {-1, 2}, {2, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-3, -3}},
	{{0, -1}, {-1, 0}, {4, -1}, {-1, 2}, {-1, -1}, {0, -3}, {-3, 0}, {2, -1}},
	{{-1, 0}, {0, -1}, {-1, 4}, {2, -1}, {-1, -1}, {-3, 0}, {0, -3}, {-1, 2}},
	{{-1, 3}, {3, -1}, {-1, 4}, {4, -1}, {-1, -1}, {-1, 0}, {0, -1}, {-1, 6}},
}

// sizeOf is a block size's place in such a table: 4x4, 4x8, 8x4, 8x8 and on.
func sizeOf(w, h int) int {
	switch {
	case w < h:
		return 3*w + 1
	case w > h:
		return 3*h + 2
	}
	return 3 * w
}

// both is a block that refers to two pictures.
func (b *info) both() bool { return b.ref[1] > 0 }

func (b *info) has(ref int8) bool { return b.ref[0] == ref || b.ref[1] == ref }

// modeContext is what the two nearest blocks say of a block's mode.
func (t *tile[T]) modeContext(at int, places *[8][2]int8) int {
	ctx := 0
	for _, p := range places[:2] {
		if c := t.neighbour(at, p); c != nil {
			switch {
			case c.mode < modeNearest:
				ctx += 9
			case c.mode == modeZero:
				ctx += 3
			case c.mode == modeNew:
				ctx++
			}
		}
	}
	return int([19]uint8{2, 3, 4, 1, 3, 0, 0, 0, 0, 5, 5, 0, 5, 0, 0, 0, 0, 0, 6}[ctx])
}

// interModes reads how a block is predicted from other pictures.
func (t *tile[T]) interModes(at, w, h int, above, left *info) {
	e, f, b := t.e, t.f, &t.b
	t.references(above, left)

	places := &near[sizeOf(w, h)]
	ctx := t.modeContext(at, places)

	mode := func() uint8 {
		v := t.r.symbol(treeInter, f.Probs.InterMode[ctx][:])
		t.counts.InterMode[ctx][v]++
		return uint8(modeNearest + v)
	}
	if f.Seg.Enabled && f.Seg.On[b.segment][3] {
		if b.small {
			panic(damaged("a small block in a segment of skipped ones"))
		}
		b.mode = modeZero
	} else if !b.small {
		b.mode = mode()
	}
	if f.Filter == vp9.FilterSwitchable {
		a, l := uint8(3), uint8(3)
		if above != nil {
			a = above.filter
		}
		if left != nil {
			l = left.filter
		}
		ctx := 3
		switch {
		case a == l, a == 3:
			ctx = int(l)
		case l == 3:
			ctx = int(a)
		}
		v := t.r.symbol(treeThree, f.Probs.Filter[ctx][:])
		t.counts.Filter[ctx][v]++
		b.filter = uint8(v)
	} else {
		b.filter = uint8(f.Filter)
	}

	n := 1
	if b.both() {
		n = 2
	}
	if !b.small {
		if b.mode == modeZero {
			return
		}
		for i := range n {
			list := t.candidates(at, places, b.ref[i], -1, b.mode != modeNear)
			v := list[0]
			if b.mode == modeNear {
				v = list[1]
			}
			b.move[i] = t.precise(v)
		}
		if b.mode == modeNew {
			for i := range n {
				b.move[i] = t.read(b.move[i])
			}
		}
		return
	}
	_ = e
	var best [2]vector // to add to
	found := false
	for y := 0; y < 2; y += 1 << h {
		for x := 0; x < 2; x += 1 << w {
			j := y<<1 | x
			b.mode = mode()
			var m [2]vector
			switch b.mode {
			case modeNearest, modeNear:
				for i := range n {
					m[i] = t.smallMove(at, places, i, j, b.mode == modeNear)
				}
			case modeNew:
				if !found {
					found = true
					for i := range n {
						best[i] = t.precise(t.candidates(at, places, b.ref[i], -1, true)[0])
					}
				}
				for i := range n {
					m[i] = t.read(best[i])
				}
			}
			for i := y; i < y+1<<h; i++ {
				for k := x; k < x+1<<w; k++ {
					t.moves[i<<1|k] = m
				}
			}
		}
	}
	b.move = t.moves[3]
}

// smallMove is the nearest or near vector of the 4x4 block j in one of 8x8
// (6.4.22).
func (t *tile[T]) smallMove(at int, places *[8][2]int8, i, j int, second bool) vector {
	ref := t.b.ref[i]
	if j == 0 {
		list := t.candidates(at, places, ref, 0, !second)
		if second {
			return list[1]
		}
		return list[0]
	}
	first := t.moves[0][i]
	if j == 3 {
		first = t.moves[2][i]
	}
	if !second {
		return first
	}
	if j == 3 {
		for _, k := range [2]int{1, 0} {
			if v := t.moves[k][i]; v != first {
				return v
			}
		}
	}
	for _, v := range t.candidates(at, places, ref, j, false) {
		if v != first {
			return v
		}
	}
	return vector{}
}

// neighbour is the block at a place relative to the one at at, or nil
// outside the tile.
func (t *tile[T]) neighbour(at int, p [2]int8) *info {
	row, col := t.row+int(p[0]), t.col+int(p[1])
	if row < 0 || row >= t.e.miRows || col < t.colStart || col >= t.colEnd {
		return nil
	}
	return &t.e.infos[at+int(p[0])*t.e.miCols+int(p[1])]
}

// candidates looks for up to two vectors to ref in the blocks around, and
// in the last picture (6.4.23). With one the first is enough. j is a 4x4
// block whose own neighbours count, or -1.
func (t *tile[T]) candidates(at int, places *[8][2]int8, ref int8, j int, one bool) (list [2]vector) {
	n := 0
	add := func(v vector) bool { // whether that's enough
		if n == 0 {
			list[0] = v
			n = 1
			return one
		}
		if v != list[0] {
			list[1] = v
			return true
		}
		return false
	}
	turned := func(c *info, i int) vector {
		v := c.move[i]
		if t.f.SignBias[c.ref[i]-1] != t.f.SignBias[ref-1] {
			return vector{-v.y, -v.x}
		}
		return v
	}
	search := func() bool {
		var around [8]*info
		for i, p := range places {
			c := t.neighbour(at, p)
			if c == nil {
				continue
			}
			around[i] = c
			for k := range 2 {
				if c.ref[k] != ref {
					continue
				}
				v := c.move[k]
				if j >= 0 && i < 2 && c.small {
					// The nearest 4x4 block there; the last is c.move.
					small := &t.e.smalls[at+int(p[0])*t.e.miCols+int(p[1])]
					if p[1] == 0 { // above
						if j&1 == 0 {
							v = small[1][k]
						}
					} else if j < 2 {
						v = small[0][k]
					}
				}
				if add(v) {
					return true
				}
				break
			}
		}
		var old *info
		if t.f.PrevMotion {
			old = &t.e.oldInfos[at]
			for k := range 2 {
				if old.ref[k] == ref {
					if add(old.move[k]) {
						return true
					}
					break
				}
			}
		}
		others := func(c *info) bool {
			if c.ref[0] <= 0 {
				return false
			}
			if c.ref[0] != ref && add(turned(c, 0)) {
				return true
			}
			return c.ref[1] > 0 && c.ref[1] != ref && c.move[1] != c.move[0] && add(turned(c, 1))
		}
		for _, c := range around {
			if c != nil && others(c) {
				return true
			}
		}
		return old != nil && others(old)
	}
	search()
	for i, v := range list {
		list[i] = t.clamp(v)
	}
	return list
}

// clamp keeps a vector within 16 samples of the picture's edges.
func (t *tile[T]) clamp(v vector) vector {
	const border = 16 << 3
	limit := func(v, low, high int) int16 { return int16(min(max(v, low), high)) }
	return vector{
		limit(int(v.y), -t.row*64-border, t.toBottom+border),
		limit(int(v.x), -t.col*64-border, t.toRight+border),
	}
}

func fine(v vector) bool {
	return max(v.y, -v.y)>>3 < 8 && max(v.x, -v.x)>>3 < 8
}

// precise takes the eighths away where they aren't used.
func (t *tile[T]) precise(v vector) vector {
	if t.f.HighPrecision && fine(v) {
		return v
	}
	even := func(v int16) int16 {
		if v > 0 {
			return v - v&1
		}
		return v + v&1
	}
	return vector{even(v.y), even(v.x)}
}

// read reads a vector, as its difference from best.
func (t *tile[T]) read(best vector) vector {
	p, c := &t.f.Probs, t.counts
	high := t.f.HighPrecision && fine(best)
	joint := t.r.symbol(treeFour, p.Joint[:])
	c.Joint[joint]++
	part := func(i int) int {
		sign := t.r.bit(p.Sign[i])
		class := t.r.symbol(treeClass, p.Classes[i][:])
		c.Sign[i][sign]++
		c.Classes[i][class]++
		whole, start := 0, 0
		var fraction, eighth int
		if class == 0 {
			whole = t.r.bit(p.Class0[i])
			c.Class0[i][whole]++
			fraction = t.r.symbol(treeFour, p.Class0Fr[i][whole][:])
			c.Class0Fr[i][whole][fraction]++
			eighth = 1
			if high {
				eighth = t.r.bit(p.Class0HP[i])
			}
			c.Class0HP[i][eighth]++
		} else {
			for j := range class {
				v := t.r.bit(p.Bits[i][j])
				c.Bits[i][j][v]++
				whole |= v << j
			}
			start = 2 << (class + 2)
			fraction = t.r.symbol(treeFour, p.Fr[i][:])
			c.Fr[i][fraction]++
			eighth = 1
			if high {
				eighth = t.r.bit(p.HP[i])
			}
			c.HP[i][eighth]++
		}
		v := start + whole<<3 + fraction<<1 + eighth + 1
		if sign != 0 {
			return -v
		}
		return v
	}
	y, x := int(best.y), int(best.x)
	if joint >= 2 {
		y += part(0)
	}
	if joint&1 != 0 {
		x += part(1)
	}
	if max(y, -y, x, -x) >= 1<<14 {
		panic(damaged("a motion vector"))
	}
	return vector{int16(y), int16(x)}
}

// references reads which pictures a block refers to (6.4.18).
func (t *tile[T]) references(above, left *info) {
	f, b := t.f, &t.b
	if f.Seg.Enabled && f.Seg.On[b.segment][2] {
		b.ref[0] = int8(f.Seg.Value[b.segment][2] & 3)
		return
	}
	both := f.ReferenceMode == vp9.CompoundReference
	if f.ReferenceMode == vp9.ReferenceSelect {
		ctx := t.bothContext(above, left)
		v := t.r.bit(f.Probs.CompMode[ctx])
		t.counts.CompMode[ctx][v]++
		both = v != 0
	}
	if both {
		fixed := b2i(f.SignBias[t.e.fixed-1])
		ctx := t.pairContext(above, left, 1-fixed)
		v := t.r.bit(f.Probs.CompRef[ctx])
		t.counts.CompRef[ctx][v]++
		b.ref[fixed], b.ref[1-fixed] = t.e.fixed, t.e.varied[v]
		return
	}
	ctx := firstContext(above, left)
	v := t.r.bit(f.Probs.SingleRef[ctx][0])
	t.counts.SingleRef[ctx][0][v]++
	b.ref[0] = 1
	if v != 0 {
		ctx := secondContext(above, left)
		v := t.r.bit(f.Probs.SingleRef[ctx][1])
		t.counts.SingleRef[ctx][1][v]++
		b.ref[0] = int8(2 + v)
	}
}

// The contexts of 9.3.1. one is the only neighbour there is.

func (t *tile[T]) bothContext(above, left *info) int {
	fixed := t.e.fixed
	switch {
	case above != nil && left != nil:
		switch {
		case !above.both() && !left.both():
			return b2i(above.ref[0] == fixed) ^ b2i(left.ref[0] == fixed)
		case !above.both():
			return 2 + b2i(above.ref[0] == fixed || above.ref[0] == 0)
		case !left.both():
			return 2 + b2i(left.ref[0] == fixed || left.ref[0] == 0)
		}
		return 4
	case above != nil || left != nil:
		one := either(above, left)
		if one.both() {
			return 3
		}
		return b2i(one.ref[0] == fixed)
	}
	return 1
}

func either(a, b *info) *info {
	if a != nil {
		return a
	}
	return b
}

func (t *tile[T]) pairContext(above, left *info, varied int) int {
	fixed, first, second := t.e.fixed, t.e.varied[0], t.e.varied[1]
	of := func(b *info) int8 {
		if b.both() {
			return b.ref[varied]
		}
		return b.ref[0]
	}
	switch {
	case above != nil && left != nil:
		aIntra, lIntra := above.ref[0] == 0, left.ref[0] == 0
		if aIntra && lIntra {
			return 2
		}
		if aIntra || lIntra {
			one := above
			if aIntra {
				one = left
			}
			return 1 + 2*b2i(of(one) != second)
		}
		a, l := of(above), of(left)
		aOne, lOne := !above.both(), !left.both()
		switch {
		case a == l && a == second:
			return 0
		case aOne && lOne:
			switch {
			case a == fixed && l == first || l == fixed && a == first:
				return 4
			case a == l:
				return 3
			}
			return 1
		case aOne || lOne:
			single, pair := a, l
			if lOne {
				single, pair = l, a
			}
			switch {
			case pair == second && single != second:
				return 1
			case single == second && pair != second:
				return 2
			}
			return 4
		case a == l:
			return 4
		}
		return 2
	case above != nil || left != nil:
		one := either(above, left)
		switch {
		case one.ref[0] == 0:
			return 2
		case one.both():
			return 4 * b2i(of(one) != second)
		}
		return 3 * b2i(of(one) != second)
	}
	return 2
}

// firstContext is for whether the only reference isn't the last picture.
func firstContext(above, left *info) int {
	of := func(one *info) int {
		if one.both() {
			return 1 + b2i(one.has(1))
		}
		return 4 * b2i(one.ref[0] == 1)
	}
	switch {
	case above != nil && left != nil:
		aIntra, lIntra := above.ref[0] == 0, left.ref[0] == 0
		switch {
		case aIntra && lIntra:
			return 2
		case aIntra:
			return of(left)
		case lIntra:
			return of(above)
		case above.both() && left.both():
			return 1 + b2i(above.has(1) || left.has(1))
		case above.both() || left.both():
			single, pair := above, left
			if above.both() {
				single, pair = left, above
			}
			return 3*b2i(single.ref[0] == 1) + b2i(pair.has(1))
		}
		return 2*b2i(above.ref[0] == 1) + 2*b2i(left.ref[0] == 1)
	case above != nil || left != nil:
		one := either(above, left)
		if one.ref[0] == 0 {
			return 2
		}
		return of(one)
	}
	return 2
}

// secondContext is for whether it's the altref rather than the golden one.
func secondContext(above, left *info) int {
	switch {
	case above != nil && left != nil:
		aIntra, lIntra := above.ref[0] == 0, left.ref[0] == 0
		if aIntra && lIntra {
			return 2
		}
		if aIntra || lIntra {
			one := above
			if aIntra {
				one = left
			}
			switch {
			case one.both():
				return 1 + 2*b2i(one.has(2))
			case one.ref[0] == 1:
				return 3
			}
			return 4 * b2i(one.ref[0] == 2)
		}
		switch {
		case above.both() && left.both():
			if above.ref == left.ref {
				return 3 * b2i(above.has(2))
			}
			return 2
		case above.both() || left.both():
			single, pair := above, left
			if above.both() {
				single, pair = left, above
			}
			golden := b2i(pair.has(2))
			switch single.ref[0] {
			case 2:
				return 3 + golden
			case 3:
				return golden
			}
			return 1 + 2*golden
		}
		a, l := above.ref[0], left.ref[0]
		switch {
		case a == 1 && l == 1:
			return 3
		case a == 1:
			return 4 * b2i(l == 2)
		case l == 1:
			return 4 * b2i(a == 2)
		}
		return 2*b2i(a == 2) + 2*b2i(l == 2)
	case above != nil || left != nil:
		one := either(above, left)
		switch {
		case one.ref[0] == 0 || one.ref[0] == 1 && !one.both():
			return 2
		case !one.both():
			return 4 * b2i(one.ref[0] == 2)
		}
		return 3 * b2i(one.has(2))
	}
	return 2
}
