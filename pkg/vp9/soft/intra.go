package soft

// Intra prediction (8.5.1).

// predict fills an n x n block at dst[at:] in one of the modes: DC 0, V 1,
// H 2, D45 3, D135 4, D117 5, D153 6, D207 7, D63 8, TM 9. e holds the
// samples around it.
func predict[T sample](mode int, dst []T, stride, n int, e *edges[T], top int32) {
	above, left := e.above[1:], e.left[:n]
	corner := e.above[0]
	row := func(y int) []T { return dst[y*stride:][:n] }
	three := func(a, b, c T) T { return T((uint32(a) + 2*uint32(b) + uint32(c) + 2) >> 2) }
	two := func(a, b T) T { return T((uint32(a) + uint32(b) + 1) >> 1) }
	switch mode {
	case 0:
		sum, count := uint32(0), uint32(0)
		if e.hasAbove {
			for _, v := range above[:n] {
				sum += uint32(v)
			}
			count += uint32(n)
		}
		if e.hasLeft {
			for _, v := range left {
				sum += uint32(v)
			}
			count += uint32(n)
		}
		v := T(top/2 + 1)
		if count > 0 {
			v = T((sum + count/2) / count)
		}
		for y := 0; y < n; y++ {
			row := row(y)
			for x := range row {
				row[x] = v
			}
		}
	case 1:
		for y := 0; y < n; y++ {
			copy(row(y), above[:n])
		}
	case 2:
		for y, v := range left {
			row := row(y)
			for x := range row {
				row[x] = v
			}
		}
	case 9:
		for y, v := range left {
			d := int32(v) - int32(corner)
			row := row(y)
			for x, a := range above[:n] {
				row[x] = clip[T](int32(a)+d, top)
			}
		}
	case 3:
		var line [64]T
		for i := 0; i < 2*n-2; i++ {
			line[i] = three(above[i], above[i+1], above[i+2])
		}
		line[2*n-2] = above[2*n-1]
		for y := 0; y < n; y++ {
			copy(row(y), line[y:y+n])
		}
	case 8:
		var even, odd [48]T
		for i := 0; i < n+n/2; i++ {
			even[i], odd[i] = two(above[i], above[i+1]), three(above[i], above[i+1], above[i+2])
		}
		for y := 0; y < n; y += 2 {
			copy(row(y), even[y/2:][:n])
			copy(row(y+1), odd[y/2:][:n])
		}
	case 7:
		var line [96]T // 2 for each row
		for y := 0; y < n; y++ {
			b, c := left[min(y+1, n-1)], left[min(y+2, n-1)]
			line[2*y], line[2*y+1] = two(left[y], b), three(left[y], b, c)
		}
		for i := 2 * n; i < 3*n; i++ {
			line[i] = left[n-1]
		}
		for y := 0; y < n; y++ {
			copy(row(y), line[2*y:][:n])
		}
	default:
		// Along the edge from the bottom left to the top right.
		var edge [65]T
		for i, v := range left {
			edge[n-1-i] = v
		}
		edge[n] = corner
		copy(edge[n+1:], above[:n])
		smooth := func(i int) T { return three(edge[i-1], edge[i], edge[i+1]) }
		switch mode {
		case 4:
			var line [64]T
			for i := 1; i < 2*n; i++ {
				line[i] = smooth(i)
			}
			for y := 0; y < n; y++ {
				copy(row(y), line[n-y:][:n])
			}
		case 5:
			// The rows two apart are the same, one to the right.
			var even, odd [48]T
			h := n / 2
			for i := 0; i < n; i++ {
				even[h+i], odd[h+i] = two(edge[n+i], edge[n+1+i]), smooth(n+i)
			}
			for i := 1; i < h; i++ {
				even[h-i], odd[h-i] = smooth(n+1-2*i), smooth(n-2*i)
			}
			for y := 0; y < n; y += 2 {
				copy(row(y), even[h-y/2:][:n])
				copy(row(y+1), odd[h-y/2:][:n])
			}
		case 6:
			var line [96]T
			for y := 0; y < n; y++ {
				line[2*(n-1-y)], line[2*(n-1-y)+1] = two(edge[n-y], edge[n-1-y]), smooth(n-y)
			}
			for x := 2; x < n; x++ {
				line[2*n+x-2] = smooth(n + x - 1)
			}
			for y := 0; y < n; y++ {
				copy(row(y), line[2*(n-1-y):][:n])
			}
		}
	}
}

// edges are the samples around a block: above has the corner first.
type edges[T sample] struct {
	above             [65]T
	left              [32]T
	hasAbove, hasLeft bool
}

// collect gets the edges of the n x n block at p[at:]. right and below are
// how many samples there are that way before the picture ends, and wide is
// whether those above right of the block can be used.
func (e *edges[T]) collect(p []T, at, stride, n, right, below int, wide bool, base T) {
	above := e.above[1:]
	if e.hasAbove {
		have := n
		if wide {
			have = 2 * n
		}
		have = min(have, right)
		copy(above, p[at-stride:][:have])
		last := above[have-1]
		for i := have; i < 2*n; i++ {
			above[i] = last
		}
	} else {
		for i := range above[:2*n] {
			above[i] = base - 1
		}
	}
	switch {
	case !e.hasAbove:
		e.above[0] = base - 1
	case !e.hasLeft:
		e.above[0] = base + 1
	default:
		e.above[0] = p[at-stride-1]
	}
	if e.hasLeft {
		have := min(n, below)
		for i := 0; i < have; i++ {
			e.left[i] = p[at-1+i*stride]
		}
		for i := have; i < n; i++ {
			e.left[i] = e.left[have-1]
		}
	} else {
		for i := range e.left[:n] {
			e.left[i] = base + 1
		}
	}
}
