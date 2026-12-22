// Package regexp is a backtracking implementation of ECMAScript regular
// expressions: capture groups, backreferences, lookahead and lookbehind, named
// groups, modifiers and the d, g, i, m, s, u, v and y flags.
package regexp

import (
	"slices"
	"sync"
	"unicode"
)

const maxRune = 0x10ffff

// Set is a set of characters: sorted, disjoint, inclusive ranges.
type Set struct {
	r   []rune // lo, hi, lo, hi, ...
	low [4]uint64
}

func newSet(r ...rune) *Set { return (&Set{r: r}).finish() }

// finish sorts and merges the ranges and fills the table of small characters.
func (s *Set) finish() *Set {
	sorted := true
	for i := 2; i < len(s.r); i += 2 {
		if s.r[i] <= s.r[i-1]+1 {
			sorted = false
			break
		}
	}
	if !sorted {
		type rg struct{ lo, hi rune }
		l := make([]rg, 0, len(s.r)/2)
		for i := 0; i < len(s.r); i += 2 {
			l = append(l, rg{s.r[i], s.r[i+1]})
		}
		slices.SortFunc(l, func(a, b rg) int { return int(a.lo - b.lo) })
		out := make([]rune, 0, len(s.r))
		for _, x := range l {
			if n := len(out); n > 0 && x.lo <= out[n-1]+1 {
				out[n-1] = max(out[n-1], x.hi)
				continue
			}
			out = append(out, x.lo, x.hi)
		}
		s.r = out
	}
	s.low = [4]uint64{}
	for i := 0; i < len(s.r) && s.r[i] < 256; i += 2 {
		for c := s.r[i]; c <= s.r[i+1] && c < 256; c++ {
			s.low[c>>6] |= 1 << (c & 63)
		}
	}
	return s
}

// Has reports whether c is in s.
func (s *Set) Has(c rune) bool {
	if c < 256 {
		return s.low[c>>6]>>(c&63)&1 != 0
	}
	lo, hi := 0, len(s.r)/2
	for lo < hi {
		m := (lo + hi) / 2
		if c > s.r[2*m+1] {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return 2*lo < len(s.r) && s.r[2*lo] <= c
}

func (s *Set) empty() bool { return len(s.r) == 0 }

func union(l ...*Set) *Set {
	var r []rune
	for _, s := range l {
		r = append(r, s.r...)
	}
	return newSet(r...)
}

func (s *Set) invert() *Set {
	var r []rune
	at := rune(0)
	for i := 0; i < len(s.r); i += 2 {
		if s.r[i] > at {
			r = append(r, at, s.r[i]-1)
		}
		at = s.r[i+1] + 1
	}
	if at <= maxRune {
		r = append(r, at, maxRune)
	}
	return newSet(r...)
}

func intersect(a, b *Set) *Set {
	var r []rune
	for i, j := 0, 0; i < len(a.r) && j < len(b.r); {
		lo, hi := max(a.r[i], b.r[j]), min(a.r[i+1], b.r[j+1])
		if lo <= hi {
			r = append(r, lo, hi)
		}
		if a.r[i+1] < b.r[j+1] {
			i += 2
		} else {
			j += 2
		}
	}
	return newSet(r...)
}

func disjoint(a, b *Set) bool {
	for i, j := 0, 0; i < len(a.r) && j < len(b.r); {
		if max(a.r[i], b.r[j]) <= min(a.r[i+1], b.r[j+1]) {
			return false
		}
		if a.r[i+1] < b.r[j+1] {
			i += 2
		} else {
			j += 2
		}
	}
	return true
}

var (
	setAll   = newSet(0, maxRune)
	setLine  = newSet('\n', '\n', '\r', '\r', 0x2028, 0x2029)
	setDot   = setLine.invert()
	setDigit = newSet('0', '9')
	setWord  = newSet('0', '9', 'A', 'Z', '_', '_', 'a', 'z')
	setSpace = newSet('\t', '\r', ' ', ' ', 0xa0, 0xa0, 0x1680, 0x1680, 0x2000, 0x200a, 0x2028, 0x2029, 0x202f, 0x202f, 0x205f, 0x205f, 0x3000, 0x3000, 0xfeff, 0xfeff)
	// setWordFold is \w with the i flag in Unicode mode.
	setWordFold = union(setWord, newSet(0x17f, 0x17f, 0x212a, 0x212a))
)

// upperMulti lists the characters whose full uppercase mapping has several
// characters, which makes them uncased for the i flag.
var upperMulti = func() map[rune]bool {
	m := map[rune]bool{}
	for _, r := range "ßŉǰΐΰևẖẗẘẙẚﬀﬁﬂﬃﬄﬅﬆﬓﬔﬕﬖﬗὐὒὔὖᾶῆῒΐῖῗῢΰῤῦῧῶᾳᾼῃῌῳῼᾲᾴῂῄῲῴᾷῇῷ" {
		m[r] = true
	}
	for r := rune(0x1f80); r < 0x1fb0; r++ {
		m[r] = true
	}
	return m
}()

// canon implements Canonicalize.
func canon(r rune, uni bool) rune {
	if uni {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		return m
	}
	if r < 128 {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return r
	}
	if upperMulti[r] {
		return r
	}
	u := unicode.ToUpper(r)
	if u < 128 || u > 0xffff && r <= 0xffff {
		return r
	}
	return u
}

type caseTable struct {
	once  sync.Once
	class map[rune][]rune // every cased character to all of its equals
	list  [][]rune
}

var caseTables [2]caseTable

func cases(uni bool) *caseTable {
	t := &caseTables[0]
	if uni {
		t = &caseTables[1]
	}
	t.once.Do(func() {
		by := map[rune][]rune{}
		top := rune(0xffff)
		if uni {
			top = 0x1ffff
		}
		for r := rune(0); r <= top; r++ {
			if r < 128 || unicode.SimpleFold(r) != r || unicode.ToUpper(r) != r {
				c := canon(r, uni)
				if c != r && by[c] == nil {
					by[c] = append(by[c], c)
				}
				if c != r {
					by[c] = append(by[c], r)
				}
			}
		}
		t.class = map[rune][]rune{}
		for _, l := range by {
			t.list = append(t.list, l)
			for _, r := range l {
				t.class[r] = l
			}
		}
	})
	return t
}

// fold adds to s every character that equals one of its members when case is
// ignored.
func (s *Set) fold(uni bool) *Set {
	var r []rune
	if len(s.r) > 0 && s.r[len(s.r)-1] < 128 && !uni {
		for c := rune('A'); c <= 'Z'; c++ {
			if s.Has(c) != s.Has(c+32) {
				r = append(r, c, c, c+32, c+32)
			}
		}
	} else {
		for _, l := range cases(uni).list {
			n := 0
			for _, c := range l {
				if s.Has(c) {
					n++
				}
			}
			if n > 0 && n < len(l) {
				for _, c := range l {
					r = append(r, c, c)
				}
			}
		}
	}
	if len(r) == 0 {
		return s
	}
	return newSet(append(r, s.r...)...)
}
