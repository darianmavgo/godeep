// Package merge3 merges two edited versions of a text with the version both
// started from, line by line, as git's merge does: edits of one side are
// taken, equal edits are taken once, and edits that overlap or touch are a
// conflict, marked in the result.
package merge3

import "bytes"

// Labels name the two sides in conflict markers.
type Labels struct{ Ours, Theirs string }

// Merge returns the merged text and how many conflicts it holds.
func Merge(base, ours, theirs []byte, l Labels) ([]byte, int) {
	if bytes.Equal(ours, theirs) || bytes.Equal(base, theirs) {
		return ours, 0
	}
	if bytes.Equal(base, ours) {
		return theirs, 0
	}
	b, o, t := lines(base), lines(ours), lines(theirs)
	ids := map[string]int{}
	bi, oi, ti := number(ids, b), number(ids, o), number(ids, t)
	ho, ht := diff(bi, oi), diff(bi, ti)

	m := merger{l: l}
	at := 0        // base lines merged so far
	do, dt := 0, 0 // a side's line for base line at is at+do, at+dt
	for len(ho) > 0 || len(ht) > 0 {
		// The next run of edits, each touching the one before.
		lo := len(b) + 1
		if len(ho) > 0 {
			lo = ho[0].a0
		}
		if len(ht) > 0 {
			lo = min(lo, ht[0].a0)
		}
		hi, no, nt := lo, 0, 0
		for {
			if no < len(ho) && ho[no].a0 <= hi && (no == 0 || nt > 0) {
				hi = max(hi, ho[no].a1)
				no++
			} else if nt < len(ht) && ht[nt].a0 <= hi && (nt == 0 || no > 0) {
				hi = max(hi, ht[nt].a1)
				nt++
			} else {
				break
			}
		}
		m.text(b[at:lo])
		o0, t0 := lo+do, lo+dt
		for _, h := range ho[:no] {
			do += (h.b1 - h.b0) - (h.a1 - h.a0)
		}
		for _, h := range ht[:nt] {
			dt += (h.b1 - h.b0) - (h.a1 - h.a0)
		}
		ho, ht = ho[no:], ht[nt:]
		ourPart, theirPart := o[o0:hi+do], t[t0:hi+dt]
		switch {
		case nt == 0:
			m.text(ourPart)
		case no == 0:
			m.text(theirPart)
		default:
			m.both(ourPart, theirPart, oi[o0:hi+do], ti[t0:hi+dt])
		}
		at = hi
	}
	m.text(b[at:])
	return m.out, m.conflicts
}

type merger struct {
	l         Labels
	out       []byte
	conflicts int
}

func (m *merger) text(ls [][]byte) {
	for _, l := range ls {
		m.out = append(m.out, l...)
	}
}

// both writes a part both sides edited: what the two have in common once,
// and the rest as conflicts. Conflicts at most three lines apart are one.
func (m *merger) both(o, t [][]byte, oi, ti []int) {
	hs := diff(oi, ti)
	if len(hs) == 0 {
		m.text(o)
		return
	}
	joined := hs[:1]
	for _, h := range hs[1:] {
		if last := &joined[len(joined)-1]; h.a0-last.a1 <= 3 {
			last.a1, last.b1 = h.a1, h.b1
		} else {
			joined = append(joined, h)
		}
	}
	at := 0
	for _, h := range joined {
		m.text(o[at:h.a0])
		m.conflict(o[h.a0:h.a1], t[h.b0:h.b1])
		at = h.a1
	}
	m.text(o[at:])
}

func (m *merger) conflict(o, t [][]byte) {
	m.conflicts++
	eol := "\n"
	for _, side := range [][][]byte{o, t} {
		if len(side) > 0 && bytes.HasSuffix(side[0], []byte("\r\n")) {
			eol = "\r\n"
		}
	}
	mark := func(s string) {
		if n := len(m.out); n > 0 && m.out[n-1] != '\n' {
			m.out = append(m.out, eol...)
		}
		m.out = append(append(m.out, s...), eol...)
	}
	mark("<<<<<<< " + m.l.Ours)
	m.text(o)
	mark("=======")
	m.text(t)
	mark(">>>>>>> " + m.l.Theirs)
}

// lines splits text after each newline.
func lines(b []byte) [][]byte {
	ls := bytes.SplitAfter(b, []byte("\n"))
	if len(ls[len(ls)-1]) == 0 {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// number gives equal lines equal numbers.
func number(ids map[string]int, ls [][]byte) []int {
	out := make([]int, len(ls))
	for i, l := range ls {
		id, ok := ids[string(l)]
		if !ok {
			id = len(ids)
			ids[string(l)] = id
		}
		out[i] = id
	}
	return out
}

// A hunk says lines a0 to a1 of one text became lines b0 to b1 of the other.
type hunk struct{ a0, a1, b0, b1 int }

// diff is the shortest list of hunks from a to b, in order, with at least
// one unchanged line between two.
func diff(a, b []int) []hunk {
	d := differ{a: a, b: b, gone: make([]bool, len(a)+1), added: make([]bool, len(b)+1)}
	n := 2*(len(a)+len(b)) + 4
	d.fwd, d.bwd = make([]int, n), make([]int, n)
	d.run(0, len(a), 0, len(b))
	slide(a, d.gone, d.added)
	slide(b, d.added, d.gone)
	var hs []hunk
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if !d.gone[i] && !d.added[j] {
			i++
			j++
			continue
		}
		h := hunk{a0: i, b0: j}
		for d.gone[i] {
			i++
		}
		for d.added[j] {
			j++
		}
		h.a1, h.b1 = i, j
		hs = append(hs, h)
	}
	return hs
}

// slide moves each run of changed lines down as far as equal lines let it,
// joining runs it meets, unless the run stands (on the way) at a change of
// the other text, where it stays. git places its hunks so, and both sides'
// hunks have to be placed alike to be compared.
func slide(x []int, changed, other []bool) {
	j := 0 // the line of the other text that i corresponds to
	for i := 0; i < len(x); {
		if !changed[i] {
			for other[j] {
				j++
			}
			i++
			j++
			continue
		}
		start, end := i, i
		for end < len(x) && changed[end] {
			end++
		}
		for {
			size := end - start
			// Up as far as it goes, joining runs above.
			for start > 0 && x[start-1] == x[end-1] {
				start--
				end--
				changed[start], changed[end] = true, false
				for start > 0 && changed[start-1] {
					start--
				}
				for j--; j > 0 && other[j-1]; j-- {
				}
			}
			meets := -1 // the end that faces a change of the other text
			if other[j] {
				meets = end
			}
			// Then down.
			for end < len(x) && x[start] == x[end] {
				changed[start], changed[end] = false, true
				start++
				end++
				for end < len(x) && changed[end] {
					end++
				}
				for other[j] {
					j++
				}
				j++
				if other[j] {
					meets = end
				}
			}
			if size != end-start {
				continue // joined another run: again, as one
			}
			if meets >= 0 {
				for end > meets {
					start--
					end--
					changed[start], changed[end] = true, false
					for j--; j > 0 && other[j-1]; j-- {
					}
				}
			}
			break
		}
		i = end
	}
}

// differ finds a shortest edit in linear space (Myers 1986).
type differ struct {
	a, b        []int
	gone, added []bool // one longer than a, b: the last stays false
	fwd, bwd    []int
}

func (d *differ) run(a0, a1, b0, b1 int) {
	for a0 < a1 && b0 < b1 && d.a[a0] == d.b[b0] {
		a0++
		b0++
	}
	for a0 < a1 && b0 < b1 && d.a[a1-1] == d.b[b1-1] {
		a1--
		b1--
	}
	if a0 == a1 || b0 == b1 {
		for i := a0; i < a1; i++ {
			d.gone[i] = true
		}
		for j := b0; j < b1; j++ {
			d.added[j] = true
		}
		return
	}
	i, j := d.middle(a0, a1, b0, b1)
	d.run(a0, i, b0, j)
	d.run(i, a1, j, b1)
}

// middle is a point on a shortest path, not a corner of the box.
func (d *differ) middle(a0, a1, b0, b1 int) (int, int) {
	n, m := a1-a0, b1-b0
	delta := n - m
	off := n + m + 1
	d.fwd[off+1], d.bwd[off+1] = 0, 0
	for e := 0; ; e++ {
		for k := -e; k <= e; k += 2 {
			x := 0
			if k == -e || k != e && d.fwd[off+k-1] < d.fwd[off+k+1] {
				x = d.fwd[off+k+1]
			} else {
				x = d.fwd[off+k-1] + 1
			}
			y := x - k
			for x < n && y >= 0 && y < m && d.a[a0+x] == d.b[b0+y] {
				x++
				y++
			}
			d.fwd[off+k] = x
			if r := delta - k; delta&1 != 0 && r > -e && r < e && x+d.bwd[off+r] >= n && x <= n && y >= 0 && y <= m {
				return a0 + x, b0 + y
			}
		}
		for k := -e; k <= e; k += 2 {
			x := 0
			if k == -e || k != e && d.bwd[off+k-1] < d.bwd[off+k+1] {
				x = d.bwd[off+k+1]
			} else {
				x = d.bwd[off+k-1] + 1
			}
			y := x - k
			for x < n && y >= 0 && y < m && d.a[a1-1-x] == d.b[b1-1-y] {
				x++
				y++
			}
			d.bwd[off+k] = x
			if r := delta - k; delta&1 == 0 && r >= -e && r <= e && x+d.fwd[off+r] >= n && x <= n && y >= 0 && y <= m {
				return a1 - x, b1 - y
			}
		}
	}
}
