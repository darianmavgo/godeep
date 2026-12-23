package regexp

import (
	"slices"

	"godeep/pkg/web/v8/value"
)

type opcode uint8

const (
	opMatch    opcode = iota
	opFail            // never matches
	opStr             // units
	opSet             // one unit in set
	opSetU            // one code point in set
	opSetBack         // one unit before the position
	opSetBackU        // one code point before the position
	opStrBack         // units, ending at the position
	opSplit           // try x, then y; set and set2 tell what x and y may start with
	opJmp             // to x
	opSave            // position in register x
	opReset           // captures [x, y) of a repeat to -1
	opAssert          //
	opBackref         //
	opLoop            // greedy or lazy repeat of set, min x, max y
	opInit            // register x = 0
	opTest            // counted loop: register x, end y
	opEnd             // end of a counted loop: register x, position in x+1, back to y
	opMark            // register x = position
	opMoved           // fail if register x is the position
	opLook            // start of a lookaround: registers x (stack), x+1 (position)
	opLookEnd         // matched
	opNegLook         // start of a negative one that continues at y
	opNegEnd          // its body matched: fail
)

type inst struct {
	op     opcode
	assert assertKind
	greedy bool
	uni    bool
	behind bool
	fold   bool
	x, y   int
	min    int
	max    int
	set    *Set
	set2   *Set
	str    []uint16
	refs   []int
}

// Program is a compiled regular expression. It must not be used by two
// goroutines at a time.
type Program struct {
	Flags            Flags
	NCap             int // capture groups, with group 0
	Names            []Name
	code             []inst
	nreg             int
	uni              bool
	deep             bool  // a huge count of a body that can match nothing
	late             error // a size limit, which is reported when the pattern is run
	pattern          string
	Source, FlagText string
	// What a match must start with.
	first    *Set
	prefix   string // literal prefix, if ASCII
	anchored bool
	ascii    *Program // for ASCII input, without the parts that need other characters
	tried    bool     // whether ascii is set, if there is to be one
	m        matcher
}

type compiler struct {
	p    *Program
	size int
}

const maxCode = 1 << 20

// Check reports a syntax error in a regular expression.
func Check(pattern, flags string) error { return CheckWith(pattern, flags, false) }

// CheckWith is Check; experimental accepts V8's l flag.
func CheckWith(pattern, flags string, experimental bool) error {
	f, ok := ParseFlagsWith(flags, experimental)
	if !ok {
		return &Error{"Invalid regular expression flags"}
	}
	_, _, err := parse(pattern, f)
	return err
}

// Compile checks a pattern. Its code is made when it is first run: pages have
// many expressions that never are.
func Compile(pattern string, f Flags) (*Program, error) {
	_, ps, err := parse(pattern, f)
	if err != nil {
		return nil, err
	}
	return &Program{Flags: f, NCap: ps.ncap, Names: ps.names, uni: ps.uni, pattern: pattern}, nil
}

// prepare returns the program to run on ASCII or on other input.
func (p *Program) prepare(ascii bool) (*Program, error) {
	if p.late != nil {
		return nil, p.late
	}
	if ascii && p.ascii != nil {
		return p.ascii, nil
	}
	if p.code != nil && (p.tried || !ascii) {
		return p, nil
	}
	n, ps, err := parse(p.pattern, p.Flags)
	if err == nil {
		err = v8Size(n, ps.plain)
	}
	if err == nil && ascii {
		p.tried = true
		if !ps.uni {
			if a, pruned := asciiOnly(n); pruned {
				if p.ascii, err = build(a, ps, p.Flags); err == nil {
					p.ascii.Source, p.ascii.FlagText = p.Source, p.FlagText
					return p.ascii, nil
				}
			}
		}
	}
	if err == nil && p.code == nil {
		var q *Program
		if q, err = build(n, ps, p.Flags); err == nil {
			p.code, p.nreg, p.deep, p.first, p.prefix, p.anchored = q.code, q.nreg, q.deep, q.first, q.prefix, q.anchored
		}
	}
	p.late = err
	return p, err
}

func build(n *node, ps *parser, f Flags) (prog *Program, err error) {
	p := &Program{Flags: f, NCap: ps.ncap, Names: ps.names, uni: ps.uni, nreg: 2 * ps.ncap}
	defer func() {
		if r := recover(); r != nil {
			b, ok := r.(bail)
			if !ok {
				panic(r)
			}
			prog, err = nil, b.err
		}
	}()
	c := &compiler{p: p}
	c.node(n, false, nil)
	c.emit(inst{op: opMatch})
	p.code = slices.Clone(p.code)
	s, null := first(n)
	if !null {
		p.first = s
	}
	p.anchored = begins(n)
	if !p.anchored && len(p.code) > 0 && p.code[0].op == opStr {
		b := make([]byte, 0, len(p.code[0].str))
		for _, u := range p.code[0].str {
			if u > 127 {
				b = nil
				break
			}
			b = append(b, byte(u))
		}
		p.prefix = string(b)
	}
	return p, nil
}

func (c *compiler) emit(i inst) int {
	if len(c.p.code) >= maxCode {
		panic(bail{&Error{"Regular expression too large"}})
	}
	c.p.code = append(c.p.code, i)
	return len(c.p.code) - 1
}

func (c *compiler) reg(n int) int {
	r := c.p.nreg
	c.p.nreg += n
	return r
}

// begins reports whether n can only match at the start of the input.
func begins(n *node) bool {
	switch n.kind {
	case nAssert:
		return n.assert == aBegin
	case nCat:
		return begins(n.sub[0])
	case nGroup:
		return begins(n.sub[0])
	case nLook:
		return !n.neg && !n.behind && begins(n.sub[0])
	case nAlt:
		for _, s := range n.sub {
			if !begins(s) {
				return false
			}
		}
		return true
	}
	return false
}

// asciiOnly returns n without what cannot match in ASCII input, and whether
// that makes a difference. It saves searches that are bound to fail, some of
// which would take exponential time.
func asciiOnly(n *node) (*node, bool) {
	never := &node{kind: nSet, set: newSet()}
	switch n.kind {
	case nChar:
		if n.c > 0x7f {
			return never, true
		}
	case nSet:
		if !n.set.empty() && disjoint(n.set, newSet(0, 0x7f)) {
			return never, true
		}
	case nCat, nAlt, nGroup, nLook, nRepeat:
		var subs []*node
		pruned := false
		for _, s := range n.sub {
			x, p := asciiOnly(s)
			pruned = pruned || p
			if p && x.kind == nSet && x.set.empty() {
				switch {
				case n.kind == nCat, n.kind == nGroup, n.kind == nLook && !n.neg, n.kind == nRepeat && n.min > 0:
					return never, true
				case n.kind == nLook, n.kind == nRepeat:
					return &node{kind: nEmpty}, true
				}
				continue
			}
			subs = append(subs, x)
		}
		if len(subs) == 0 && n.kind == nAlt {
			return never, true
		}
		if pruned {
			c := *n
			c.sub = subs
			return &c, true
		}
	}
	return n, false
}

// minWidth is a lower bound of the characters n consumes.
func minWidth(n *node) int {
	switch n.kind {
	case nChar, nSet:
		return 1
	case nCat:
		w := 0
		for _, s := range n.sub {
			w = min(w+minWidth(s), 1<<20)
		}
		return w
	case nAlt:
		w := minWidth(n.sub[0])
		for _, s := range n.sub[1:] {
			w = min(w, minWidth(s))
		}
		return w
	case nGroup:
		return minWidth(n.sub[0])
	case nRepeat:
		if n.min == 0 {
			return 0
		}
		return minWidth(n.sub[0])
	}
	return 0
}

// first returns the characters n can start with, and whether it can match
// without consuming one. A nil set means anything.
func first(n *node) (*Set, bool) {
	switch n.kind {
	case nChar:
		return newSet(n.c, n.c), false
	case nSet:
		return n.set, false
	case nCat:
		var l []*Set
		for _, x := range n.sub {
			s, null := first(x)
			if s == nil {
				return nil, null
			}
			l = append(l, s)
			if !null {
				return union(l...), false
			}
		}
		return union(l...), true
	case nAlt:
		var l []*Set
		any, null := false, false
		for _, x := range n.sub {
			s, e := first(x)
			null = null || e
			any = any || s == nil
			l = append(l, s)
		}
		if any {
			return nil, null
		}
		return union(l...), null
	case nGroup:
		return first(n.sub[0])
	case nRepeat:
		if n.max == 0 {
			return newSet(), true
		}
		s, null := first(n.sub[0])
		return s, null || n.min == 0
	case nBackref:
		return nil, true
	}
	return newSet(), true // empty, assertions and lookarounds
}

// units converts a character to what the input holds.
func units(c rune) []uint16 {
	if c > 0xffff {
		c -= 0x10000
		return []uint16{uint16(0xd800 + c>>10), uint16(0xdc00 + c&0x3ff)}
	}
	return []uint16{uint16(c)}
}

func surrogate(c rune) bool { return c >= 0xd800 && c < 0xe000 }

// follow is the set of characters that can come after a node, or nil if that
// isn't known.
func (c *compiler) node(n *node, back bool, follow *Set) {
	switch n.kind {
	case nEmpty:
	case nChar:
		if c.p.uni && surrogate(n.c) {
			c.set(newSet(n.c, n.c), back)
			return
		}
		u := units(n.c)
		op := opStr
		if back {
			op = opStrBack
		}
		c.emit(inst{op: op, str: u})
	case nSet:
		c.set(n.set, back)
	case nCat:
		if back {
			for i := len(n.sub) - 1; i >= 0; i-- {
				c.node(n.sub[i], true, nil)
			}
			return
		}
		for i := 0; i < len(n.sub); i++ {
			if s := n.sub[i]; s.kind == nChar && !(c.p.uni && surrogate(s.c)) {
				var u []uint16
				for ; i < len(n.sub) && n.sub[i].kind == nChar && !(c.p.uni && surrogate(n.sub[i].c)); i++ {
					u = append(u, units(n.sub[i].c)...)
				}
				i--
				c.emit(inst{op: opStr, str: u})
				continue
			}
			f := follow
			if n.sub[i].kind == nRepeat || n.sub[i].kind == nGroup || n.sub[i].kind == nAlt {
				if i+1 < len(n.sub) {
					s, null := first(&node{kind: nCat, sub: n.sub[i+1:]})
					switch {
					case s == nil:
						f = nil
					case !null:
						f = s
					case follow != nil:
						f = union(s, follow)
					default:
						f = nil
					}
				}
			}
			c.node(n.sub[i], false, f)
		}
	case nAlt:
		var ends []int
		for i, s := range n.sub {
			if i == len(n.sub)-1 {
				c.node(s, back, follow)
				break
			}
			at := c.emit(inst{op: opSplit})
			if !back {
				c.p.code[at].set = starts(s, follow)
			}
			c.p.code[at].x = len(c.p.code)
			c.node(s, back, follow)
			ends = append(ends, c.emit(inst{op: opJmp}))
			c.p.code[at].y = len(c.p.code)
		}
		for _, e := range ends {
			c.p.code[e].x = len(c.p.code)
		}
	case nGroup:
		a, b := 2*n.cap, 2*n.cap+1
		if back {
			a, b = b, a
		}
		c.emit(inst{op: opSave, x: a})
		c.node(n.sub[0], back, follow)
		c.emit(inst{op: opSave, x: b})
	case nBackref:
		c.emit(inst{op: opBackref, refs: n.refs, behind: back, fold: n.fold})
	case nAssert:
		c.emit(inst{op: opAssert, assert: n.assert, fold: n.fold})
	case nLook:
		r := c.reg(2)
		if n.neg {
			at := c.emit(inst{op: opNegLook, x: r})
			c.node(n.sub[0], n.behind, nil)
			c.emit(inst{op: opNegEnd, x: r})
			c.p.code[at].y = len(c.p.code)
			return
		}
		c.emit(inst{op: opLook, x: r})
		c.node(n.sub[0], n.behind, nil)
		c.emit(inst{op: opLookEnd, x: r})
	case nRepeat:
		c.repeat(n, back, follow)
	}
}

// starts returns what n, followed by follow, can start with; nil if unknown.
func starts(n *node, follow *Set) *Set {
	s, null := first(n)
	if s == nil || null && follow == nil {
		return nil
	}
	if null {
		return union(s, follow)
	}
	return s
}

func (c *compiler) set(s *Set, back bool) {
	op := opSet
	switch {
	case s.empty():
		op = opFail
	case back && c.p.uni:
		op = opSetBackU
	case back:
		op = opSetBack
	case c.p.uni:
		op = opSetU
	}
	c.emit(inst{op: op, set: s})
}

func (c *compiler) repeat(n *node, back bool, follow *Set) {
	body := n.sub[0]
	if n.max == 0 {
		return
	}
	if !back && (body.kind == nSet || body.kind == nChar && (body.c <= 0xffff || c.p.uni)) {
		s := body.set
		if body.kind == nChar {
			s = newSet(body.c, body.c)
		}
		in := inst{op: opLoop, set: s, min: n.min, max: n.max, greedy: n.greedy, uni: c.p.uni, set2: follow}
		// Giving back characters cannot help if what follows is not one.
		in.fold = follow != nil && disjoint(s, follow)
		c.emit(in)
		return
	}
	w := minWidth(body)
	if w == 0 && n.min > 1<<21 && body.kind != nEmpty {
		c.p.deep = true
	}
	reset := func() {
		if n.c1 > n.c0 {
			c.emit(inst{op: opReset, x: 2 * n.c0, y: 2 * n.c1})
		}
	}
	var sb, sf *Set
	inner := follow
	if !back {
		sb, sf = starts(body, nil), follow
		if follow != nil {
			if s, _ := first(body); s != nil {
				inner = union(follow, s)
			} else {
				inner = nil
			}
		}
	}
	split := func(at int) {
		in := &c.p.code[at]
		if n.greedy {
			in.x, in.y, in.set, in.set2 = at+1, len(c.p.code), sb, sf
		} else {
			in.x, in.y, in.set, in.set2 = len(c.p.code), at+1, sf, sb
		}
	}
	if n.min == 0 && n.max == 1 {
		at := c.emit(inst{op: opSplit})
		reset()
		if w == 0 {
			r := c.reg(1)
			c.emit(inst{op: opMark, x: r})
			c.node(body, back, follow)
			c.emit(inst{op: opMoved, x: r})
		} else {
			c.node(body, back, follow)
		}
		split(at)
		return
	}
	if n.min == 0 && n.max < 0 {
		at := c.emit(inst{op: opSplit})
		reset()
		r := -1
		if w == 0 {
			r = c.reg(1)
			c.emit(inst{op: opMark, x: r})
		}
		c.node(body, back, inner)
		if r >= 0 {
			c.emit(inst{op: opMoved, x: r})
		}
		c.emit(inst{op: opJmp, x: at})
		split(at)
		return
	}
	r := c.reg(2)
	c.emit(inst{op: opInit, x: r})
	at := c.emit(inst{op: opTest, x: r, min: n.min, max: n.max, greedy: n.greedy, set: sb, set2: sf})
	reset()
	c.node(body, back, inner)
	c.emit(inst{op: opEnd, x: r, y: at, min: n.min})
	c.p.code[at].y = len(c.p.code)
}

// Input is a string prepared for matching.
type Input struct {
	s string // if ASCII
	u []uint16
	n int
}

// NewInput prepares the string v.
func NewInput(v value.Value) *Input {
	s := v.Str()
	if v.StrASCII() {
		return &Input{s: s, n: len(s)}
	}
	u := value.UTF16(s)
	return &Input{u: u, n: len(u)}
}

// Len is the length in code units.
func (in *Input) Len() int { return in.n }

// Slice returns the text between two code units.
func (in *Input) Slice(a, b int) string {
	if in.u == nil {
		return in.s[a:b]
	}
	return value.DecodeUTF16(in.u[a:b])
}

// v8Size refuses patterns that V8's regexp compiler cannot hold. V8 counts
// each atom of the compiled program, unrolls repetitions of two or three,
// and runs out of compiler stack on long chains of groups and choices.
func v8Size(n *node, plain int) error {
	size, depth := 0, plain*10
	root := n
	var walk func(n *node)
	walk = func(n *node) {
		switch n.kind {
		case nEmpty, nAssert:
		case nChar, nSet:
			size++
		case nBackref:
			size++
			depth += 8
		case nCat:
			for _, s := range n.sub {
				walk(s)
			}
		case nAlt:
			for _, s := range n.sub {
				if n == root && s.kind == nGroup {
					d := depth
					walk(s)
					depth = d + (depth-d)/3
					continue
				}
				walk(s)
			}
			// A lone disjunction is not a chain of compiler frames.
			if n != root {
				depth += 10 * (len(n.sub) - 1)
			}
		case nGroup:
			depth += 30
			walk(n.sub[0])
		case nLook:
			walk(n.sub[0])
		case nRepeat:
			s0 := size
			walk(n.sub[0])
			body := size - s0
			switch {
			case n.min >= 2 && n.min <= 3 && n.max == n.min && body > 100:
				size = s0 + body*n.min
			case n.min == 0 && n.max == 1, n.min == 1 && n.max < 0:
				depth += 20
			case n.min == 0 && n.max < 0:
				depth += 10
			}
		}
	}
	walk(n)
	if depth > 104200 {
		return &Error{"Stack overflow"}
	}
	if size > 32767 {
		return &Error{"Regular expression too large"}
	}
	return nil
}

// SetSource remembers the pattern and flags for errors raised at run time.
func (p *Program) SetSource(pattern, flags string) {
	p.Source, p.FlagText = pattern, flags
}

// Next returns the index after i, by code point if uni is set.
func (in *Input) Next(i int, uni bool) int {
	if uni && in.u != nil && i+1 < len(in.u) && in.u[i]&0xfc00 == 0xd800 && in.u[i+1]&0xfc00 == 0xdc00 {
		return i + 2
	}
	return i + 1
}
