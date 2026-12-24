package v8

import "math/bits"

// sortList sorts l in place, stably, by asking the same questions in the same
// order as V8 does (array-sort.tq, a powersort): scripts can see which. A list
// that is in order already, or in parts, takes few of them.
func sortList(l []V, cmp func(a, b V) (float64, error)) error {
	s := sorting{l: l, cmp: cmp, gallop: minWins}
	n := len(l)
	if n < 2 {
		return nil
	}
	if n <= 16 {
		return s.insert(0, 0, n)
	}
	step, mask := n, 0
	for step >= 64 {
		step >>= 1
		mask = mask<<1 | 1
	}
	rest, accum := n&mask, 0
	for low := 0; low < n; {
		accum += rest
		least := step
		if accum > mask {
			accum -= mask + 1
			least++
		}
		size, err := s.run(low, n)
		if err != nil {
			return err
		}
		if size < least {
			full := min(least, n-low)
			if err := s.insert(low, low+size, low+full); err != nil {
				return err
			}
			size = full
		}
		if k := len(s.runs); k > 0 {
			last := s.runs[k-1]
			p := nodePower(last.at, last.n, size, n)
			for len(s.runs) > 1 && s.runs[len(s.runs)-2].power > p {
				if err := s.mergeAt(len(s.runs) - 2); err != nil {
					return err
				}
			}
			s.runs[len(s.runs)-1].power = p
		}
		s.runs = append(s.runs, sortRun{at: low, n: size})
		low += size
	}
	for len(s.runs) > 1 {
		k := len(s.runs) - 2
		if k > 0 && s.runs[k-1].n < s.runs[k+1].n {
			k--
		}
		if err := s.mergeAt(k); err != nil {
			return err
		}
	}
	return nil
}

const minWins = 7 // in a row, for galloping to pay

// sortRun is a part that is in order. Its power says when it is merged with
// the next.
type sortRun struct{ at, n, power int }

type sorting struct {
	l, tmp []V
	cmp    func(a, b V) (float64, error)
	runs   []sortRun
	gallop int
}

func nodePower(at, n1, n2, n int) int {
	a := 2*at + n1
	b := a + n1 + n2
	return bits.LeadingZeros32(uint32(a<<30/n) ^ uint32(b<<30/n))
}

// insert sorts l[low:high], of which l[low:start] is in order.
func (s *sorting) insert(low, start, high int) error {
	l := s.l
	for start = max(start, low+1); start < high; start++ {
		x, left, right := l[start], low, start
		for left < right {
			mid := left + (right-left)>>1
			c, err := s.cmp(x, l[mid])
			if err != nil {
				return err
			}
			if c < 0 {
				right = mid
			} else {
				left = mid + 1
			}
		}
		copy(l[left+1:start+1], l[left:start])
		l[left] = x
	}
	return nil
}

// run is how much of l[low:high] is in order from the start. What goes strictly
// down is turned round.
func (s *sorting) run(low, high int) (int, error) {
	l := s.l[low:high]
	if len(l) == 1 {
		return 1, nil
	}
	c, err := s.cmp(l[1], l[0])
	if err != nil {
		return 0, err
	}
	down, n := c < 0, 2
	for ; n < len(l); n++ {
		if c, err = s.cmp(l[n], l[n-1]); err != nil {
			return 0, err
		}
		if c < 0 != down {
			break
		}
	}
	if down {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			l[i], l[j] = l[j], l[i]
		}
	}
	return n, nil
}

func (s *sorting) mergeAt(i int) error {
	a, b := s.runs[i], s.runs[i+1]
	s.runs[i].n += b.n
	if i == len(s.runs)-3 {
		s.runs[i+1] = s.runs[i+2]
	}
	s.runs = s.runs[:len(s.runs)-1]
	k, err := s.right(s.l[a.at:a.at+a.n], s.l[b.at], 0)
	if err != nil {
		return err
	}
	a.at, a.n = a.at+k, a.n-k
	if a.n == 0 {
		return nil
	}
	if b.n, err = s.left(s.l[b.at:b.at+b.n], s.l[a.at+a.n-1], b.n-1); err != nil || b.n == 0 {
		return err
	}
	if a.n <= b.n {
		return s.mergeLow(a, b)
	}
	return s.mergeHigh(a, b)
}

// left is where x goes in l, before its equals, and right after them. They
// look from hint on, in steps that grow.
func (s *sorting) left(l []V, x V, hint int) (int, error) {
	return s.search(l, hint, func(y V) (bool, error) {
		c, err := s.cmp(y, x)
		return c < 0, err
	})
}

func (s *sorting) right(l []V, x V, hint int) (int, error) {
	return s.search(l, hint, func(y V) (bool, error) {
		c, err := s.cmp(x, y)
		return !(c < 0), err
	})
}

// search is how many of l are before the place, which before tells.
func (s *sorting) search(l []V, hint int, before func(V) (bool, error)) (int, error) {
	last, ofs := 0, 1
	up, err := before(l[hint])
	if err != nil {
		return 0, err
	}
	most, dir := hint+1, -1
	if up {
		most, dir = len(l)-hint, 1
	}
	for ofs < most {
		is, err := before(l[hint+dir*ofs])
		if err != nil {
			return 0, err
		}
		if is != up {
			break
		}
		last, ofs = ofs, ofs<<1+1
	}
	ofs = min(ofs, most)
	if up {
		last, ofs = last+hint, ofs+hint
	} else {
		last, ofs = hint-ofs, hint-last
	}
	for last++; last < ofs; {
		m := last + (ofs-last)>>1
		is, err := before(l[m])
		if err != nil {
			return 0, err
		}
		if is {
			last = m + 1
		} else {
			ofs = m
		}
	}
	return ofs, nil
}

// mergeLow merges two runs next to each other, from the start: a is the
// shorter one, and its last element goes behind all of b.
func (s *sorting) mergeLow(a, b sortRun) error {
	l := s.l
	s.tmp = append(s.tmp[:0], l[a.at:a.at+a.n]...)
	t, r, d := s.tmp, l[b.at:b.at+b.n], a.at // what is left of the two, and where it goes
	fromT := func(n int) { copy(l[d:], t[:n]); d, t = d+n, t[n:] }
	fromR := func(n int) { copy(l[d:], r[:n]); d, r = d+n, r[n:] }
	end := func() error { // the rest is in order
		if len(r) > 0 {
			fromR(len(r))
		}
		fromT(len(t))
		return nil
	}
	fromR(1)
	if len(r) == 0 || len(t) == 1 {
		return end()
	}
	for gallop := s.gallop; ; {
		winsA, winsB := 0, 0
		for winsA < gallop && winsB < gallop {
			c, err := s.cmp(r[0], t[0])
			if err != nil {
				return err
			}
			if c < 0 {
				fromR(1)
				winsA, winsB = 0, winsB+1
				if len(r) == 0 {
					return end()
				}
			} else {
				fromT(1)
				winsA, winsB = winsA+1, 0
				if len(t) == 1 {
					return end()
				}
			}
		}
		gallop++
		for first := true; first || winsA >= minWins || winsB >= minWins; first = false {
			gallop = max(1, gallop-1)
			s.gallop = gallop
			var err error
			if winsA, err = s.right(t, r[0], 0); err != nil {
				return err
			}
			if fromT(winsA); len(t) == 1 {
				return end()
			} else if len(t) == 0 {
				return nil
			}
			if fromR(1); len(r) == 0 {
				return end()
			}
			if winsB, err = s.left(r, t[0], 0); err != nil {
				return err
			}
			if fromR(winsB); len(r) == 0 {
				return end()
			}
			if fromT(1); len(t) == 1 {
				return end()
			}
		}
		gallop++
		s.gallop = gallop
	}
}

// mergeHigh does it from the end, for a shorter b, the first element of which
// goes before all of a.
func (s *sorting) mergeHigh(a, b sortRun) error {
	l := s.l
	s.tmp = append(s.tmp[:0], l[b.at:b.at+b.n]...)
	t, r, d := s.tmp, l[a.at:a.at+a.n], b.at+b.n
	fromT := func(n int) { d -= n; copy(l[d:], t[len(t)-n:]); t = t[:len(t)-n] }
	fromR := func(n int) { d -= n; copy(l[d:], r[len(r)-n:]); r = r[:len(r)-n] }
	end := func() error {
		if len(r) > 0 {
			fromR(len(r))
		}
		fromT(len(t))
		return nil
	}
	fromR(1)
	if len(r) == 0 || len(t) == 1 {
		return end()
	}
	for gallop := s.gallop; ; {
		winsA, winsB := 0, 0
		for winsA < gallop && winsB < gallop {
			c, err := s.cmp(t[len(t)-1], r[len(r)-1])
			if err != nil {
				return err
			}
			if c < 0 {
				fromR(1)
				winsA, winsB = winsA+1, 0
				if len(r) == 0 {
					return end()
				}
			} else {
				fromT(1)
				winsA, winsB = 0, winsB+1
				if len(t) == 1 {
					return end()
				}
			}
		}
		gallop++
		for first := true; first || winsA >= minWins || winsB >= minWins; first = false {
			gallop = max(1, gallop-1)
			s.gallop = gallop
			k, err := s.right(r, t[len(t)-1], len(r)-1)
			if err != nil {
				return err
			}
			winsA = len(r) - k
			if fromR(winsA); len(r) == 0 {
				return end()
			}
			if fromT(1); len(t) == 1 {
				return end()
			}
			if k, err = s.left(t, r[len(r)-1], len(t)-1); err != nil {
				return err
			}
			winsB = len(t) - k
			if fromT(winsB); len(t) == 1 {
				return end()
			} else if len(t) == 0 {
				return nil
			}
			if fromR(1); len(r) == 0 {
				return end()
			}
		}
		gallop++
		s.gallop = gallop
	}
}
