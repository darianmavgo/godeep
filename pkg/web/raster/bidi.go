package skia

import (
	"slices"

	"golang.org/x/text/unicode/bidi"
)

// The Unicode Bidirectional Algorithm (UAX #9), which says in what order text
// is seen that runs both to the left and to the right.

// GoesLeft reports whether r is a letter of a script that runs to the left.
func GoesLeft(r rune) bool {
	return r >= 0x590 && (r < 0x900 || r >= 0xfb1d && r < 0xfe00 || r >= 0xfe70 && r < 0xfeff || r >= 0x10800 && r < 0x11000 || r >= 0x1e800 && r < 0x1f000)
}

// Turns reports whether text with r in it may not all run to the right.
func Turns(r rune) bool {
	return r >= 0x590 && (GoesLeft(r) || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069)
}

// Levels are the levels of characters: those at an odd one run to the left.
// left says that the paragraphs of the text do. It is nil if all is at 0.
func Levels(text []rune, left bool) []uint8 {
	if !left && !slices.ContainsFunc(text, Turns) {
		return nil
	}
	p := paragraph{levels: make([]uint8, len(text)), class: make([]bidi.Class, len(text)), text: text}
	if left {
		p.base = 1
	}
	for i, r := range text {
		q, _ := bidi.LookupRune(r)
		p.class[i] = q.Class()
	}
	for from := 0; from < len(text); {
		to := from
		for to < len(text) && p.class[to] != bidi.B {
			to++
		}
		p.resolve(from, to)
		if to < len(text) {
			p.levels[to] = p.base
			to++
		}
		from = to
	}
	return p.levels
}

// VisualOrder is the order in which things with these levels stand from left
// to right (rule L2).
func VisualOrder(levels []uint8) []int {
	order := make([]int, len(levels))
	top := uint8(0)
	for i, l := range levels {
		order[i], top = i, max(top, l)
	}
	for ; top > 0; top-- {
		for i := 0; i < len(order); i++ {
			j := i
			for j < len(order) && levels[order[j]] >= top {
				j++
			}
			if j > i {
				slices.Reverse(order[i:j])
				i = j
			}
		}
	}
	return order
}

type paragraph struct {
	text   []rune
	base   uint8
	class  []bidi.Class // changes as the rules go
	levels []uint8
	said   []uint8 // the levels that the control characters gave
}

const deepest = 125 // max_depth

func isolates(c bidi.Class) bool { return c == bidi.LRI || c == bidi.RLI || c == bidi.FSI }

// removed reports whether rule X9 takes c out of the text.
func removed(c bidi.Class) bool {
	return c == bidi.BN || c == bidi.LRE || c == bidi.RLE || c == bidi.LRO || c == bidi.RLO || c == bidi.PDF
}

func ofLevel(l uint8) bidi.Class {
	if l%2 == 1 {
		return bidi.R
	}
	return bidi.L
}

// resolve finds the levels of text[from:to], which is one paragraph.
func (p *paragraph) resolve(from, to int) {
	was := slices.Clone(p.class[from:to])
	partner := p.explicit(from, to)
	p.said = slices.Clone(p.levels)
	// The runs of one level, without what X9 removes, make sequences that go
	// on after an isolate (BD13).
	type run struct {
		at    []int
		taken bool
	}
	var runs []run
	first := map[int]int{} // the run that begins with a character
	for i := from; i < to; i++ {
		if removed(was[i-from]) {
			continue
		}
		if n := len(runs); n == 0 || p.said[runs[n-1].at[0]] != p.said[i] {
			first[i] = n
			runs = append(runs, run{})
		}
		last := &runs[len(runs)-1]
		last.at = append(last.at, i)
	}
	for r := range runs {
		if runs[r].taken {
			continue
		}
		var seq []int
		for k := r; ; {
			runs[k].taken = true
			seq = append(seq, runs[k].at...)
			end, ok := partner[seq[len(seq)-1]]
			if !ok {
				break
			}
			if k, ok = first[end]; !ok || runs[k].taken {
				break
			}
		}
		p.sequence(seq, from, to, was, partner)
	}
	// Spaces at the end, and tabs, have the level of the paragraph (L1).
	end := true
	for i := to - 1; i >= from; i-- {
		switch c := was[i-from]; {
		case c == bidi.S:
			end = true
			p.levels[i] = p.base
		case c == bidi.WS || isolates(c) || c == bidi.PDI || removed(c):
			if end {
				p.levels[i] = p.base
			}
		default:
			end = false
		}
	}
	// What was removed goes with what is before it.
	for i := from; i < to; i++ {
		if removed(was[i-from]) {
			if p.levels[i] = p.base; i > from {
				p.levels[i] = p.levels[i-1]
			}
		}
	}
}

// explicit does rules X1 to X8. It returns the end of each isolate that has
// one, by its beginning.
func (p *paragraph) explicit(from, to int) (partner map[int]int) {
	var open []int
	for i := from; i < to; i++ {
		switch c := p.class[i]; {
		case isolates(c):
			open = append(open, i)
		case c == bidi.PDI && len(open) > 0:
			if partner == nil {
				partner = map[int]int{}
			}
			partner[open[len(open)-1]] = i
			open = open[:len(open)-1]
		}
	}
	type status struct {
		level    uint8
		override bidi.Class // ON: none
		isolate  bool
	}
	stack := []status{{p.base, bidi.ON, false}}
	lost, lostIn, valid := 0, 0, 0 // too deep isolates and embeddings, and the isolates that count
	for i := from; i < to; i++ {
		top := stack[len(stack)-1]
		c := p.class[i]
		p.levels[i] = top.level
		push := func(left bool, override bidi.Class, isolate bool) {
			next := top.level + 1
			if left != (next%2 == 1) {
				next++
			}
			switch {
			case next <= deepest && lost == 0 && lostIn == 0:
				if isolate {
					valid++
				}
				stack = append(stack, status{next, override, isolate})
			case isolate:
				lost++
			case lost == 0:
				lostIn++
			}
		}
		switch c {
		case bidi.RLE:
			push(true, bidi.ON, false)
		case bidi.LRE:
			push(false, bidi.ON, false)
		case bidi.RLO:
			push(true, bidi.R, false)
		case bidi.LRO:
			push(false, bidi.L, false)
		case bidi.RLI, bidi.LRI, bidi.FSI:
			if top.override != bidi.ON {
				p.class[i] = top.override
			}
			left := c == bidi.RLI
			if c == bidi.FSI {
				left = p.firstStrong(i+1, to) == bidi.R
			}
			push(left, bidi.ON, true)
		case bidi.PDI:
			switch {
			case lost > 0:
				lost--
			case valid > 0:
				lostIn = 0
				for !stack[len(stack)-1].isolate {
					stack = stack[:len(stack)-1]
				}
				stack = stack[:len(stack)-1]
				valid--
			}
			top = stack[len(stack)-1]
			if p.levels[i] = top.level; top.override != bidi.ON {
				p.class[i] = top.override
			}
		case bidi.PDF:
			switch {
			case lost > 0:
			case lostIn > 0:
				lostIn--
			case !top.isolate && len(stack) > 1:
				stack = stack[:len(stack)-1]
			}
		case bidi.BN:
		default:
			if top.override != bidi.ON {
				p.class[i] = top.override
			}
		}
	}
	return partner
}

// firstStrong is the direction that the text from i on has by itself, up to
// the end of the isolate it is in (P2, P3).
func (p *paragraph) firstStrong(i, to int) bidi.Class {
	depth := 0
	for ; i < to; i++ {
		q, _ := bidi.LookupRune(p.text[i])
		switch c := q.Class(); {
		case isolates(c):
			depth++
		case c == bidi.PDI:
			if depth--; depth < 0 {
				return bidi.L
			}
		case depth > 0:
		case c == bidi.L:
			return bidi.L
		case c == bidi.R || c == bidi.AL:
			return bidi.R
		}
	}
	return bidi.L
}

// sequence does rules X10 to I2 for an isolating run sequence, the characters
// at the places in seq.
func (p *paragraph) sequence(seq []int, from, to int, was []bidi.Class, partner map[int]int) {
	level := p.said[seq[0]]
	beside := func(i, step, end int) uint8 { // the level next to the sequence
		for i += step; i != end; i += step {
			if !removed(was[i-from]) {
				return p.said[i]
			}
		}
		return p.base
	}
	sos := ofLevel(max(level, beside(seq[0], -1, from-1)))
	last := seq[len(seq)-1]
	after := p.base
	if _, ok := partner[last]; !isolates(was[last-from]) || ok {
		after = beside(last, 1, to)
	}
	eos := ofLevel(max(level, after))
	c := make([]bidi.Class, len(seq))
	for k, i := range seq {
		c[k] = p.class[i]
	}

	// Marks, numbers and what is around them (W1 to W7).
	prev, strong := sos, sos
	for k := range c {
		switch {
		case c[k] == bidi.NSM:
			if c[k] = prev; isolates(prev) || prev == bidi.PDI {
				c[k] = bidi.ON
			}
		case c[k] == bidi.EN && strong == bidi.AL:
			c[k] = bidi.AN
		}
		if prev = c[k]; prev == bidi.L || prev == bidi.R || prev == bidi.AL {
			strong = prev
		}
	}
	for k := range c {
		if c[k] == bidi.AL {
			c[k] = bidi.R
		}
	}
	for k := 1; k+1 < len(c); k++ {
		if a, b := c[k-1], c[k+1]; a == b && (a == bidi.EN && (c[k] == bidi.ES || c[k] == bidi.CS) || a == bidi.AN && c[k] == bidi.CS) {
			c[k] = a
		}
	}
	for k := 0; k < len(c); k++ {
		if c[k] != bidi.ET {
			continue
		}
		j := k
		for j < len(c) && c[j] == bidi.ET {
			j++
		}
		if k > 0 && c[k-1] == bidi.EN || j < len(c) && c[j] == bidi.EN {
			for i := k; i < j; i++ {
				c[i] = bidi.EN
			}
		}
		k = j - 1
	}
	strong = sos
	for k := range c {
		switch c[k] {
		case bidi.ES, bidi.ET, bidi.CS:
			c[k] = bidi.ON
		case bidi.L, bidi.R:
			strong = c[k]
		case bidi.EN:
			if strong == bidi.L {
				c[k] = bidi.L
			}
		}
	}

	own := ofLevel(level)
	p.brackets(c, seq, was, from, sos, own)

	// The neutral ones go with both sides if these agree (N1, N2).
	for k := 0; k < len(c); k++ {
		if side(c[k]) != bidi.ON {
			continue
		}
		j := k
		for j < len(c) && side(c[j]) == bidi.ON {
			j++
		}
		a, b := sos, eos
		if k > 0 {
			a = side(c[k-1])
		}
		if j < len(c) {
			b = side(c[j])
		}
		if a != b {
			a = own
		}
		for i := k; i < j; i++ {
			c[i] = a
		}
		k = j - 1
	}
	for k, i := range seq {
		switch {
		case level%2 == 0 && c[k] == bidi.R, level%2 == 1 && (c[k] == bidi.L || c[k] == bidi.EN || c[k] == bidi.AN):
			p.levels[i] = level + 1
		case level%2 == 0 && (c[k] == bidi.EN || c[k] == bidi.AN):
			p.levels[i] = level + 2
		}
	}
}

// side is the direction that c is for what is beside it, ON for none.
func side(c bidi.Class) bidi.Class {
	switch c {
	case bidi.L:
		return bidi.L
	case bidi.R, bidi.EN, bidi.AN:
		return bidi.R
	}
	return bidi.ON
}

// brackets gives both of a pair the direction of what is in them (N0).
func (p *paragraph) brackets(c []bidi.Class, seq []int, was []bidi.Class, from int, sos, own bidi.Class) {
	type opened struct {
		closer rune
		at     int
	}
	var open []opened
	var pairs [][2]int
	for k, i := range seq {
		if c[k] != bidi.ON {
			continue
		}
		q, _ := bidi.LookupRune(p.text[i])
		if !q.IsBracket() {
			continue
		}
		r := p.text[i]
		if q.IsOpeningBracket() {
			if len(open) == 63 {
				break
			}
			open = append(open, opened{closer(r), k})
			continue
		}
		if r == 0x232a {
			r = 0x3009
		}
		for n := len(open) - 1; n >= 0; n-- {
			if open[n].closer == r {
				pairs = append(pairs, [2]int{open[n].at, k})
				open = open[:n]
				break
			}
		}
	}
	slices.SortFunc(pairs, func(a, b [2]int) int { return a[0] - b[0] })
	for _, pair := range pairs {
		found := bidi.ON
		for k := pair[0] + 1; k < pair[1]; k++ {
			if s := side(c[k]); s == own {
				found = own
				break
			} else if s != bidi.ON {
				found = s
			}
		}
		if found == bidi.ON {
			continue
		}
		if found != own {
			before := sos
			for k := pair[0] - 1; k >= 0; k-- {
				if s := side(c[k]); s != bidi.ON {
					before = s
					break
				}
			}
			if before != found {
				found = own
			}
		}
		for _, k := range pair {
			c[k] = found
			for k++; k < len(c) && was[seq[k]-from] == bidi.NSM; k++ { // and the marks on it
				c[k] = found
			}
		}
	}
}

// closer is the bracket that closes r.
func closer(r rune) rune {
	switch r {
	case '[', '{', 0xff3b, 0xff5b:
		return r + 2
	case 0x2329: // the same as another one
		return 0x3009
	case 0x298d:
		return 0x2990
	case 0x298f:
		return 0x298e
	}
	return r + 1
}
