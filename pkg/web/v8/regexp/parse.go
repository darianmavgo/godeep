package regexp

import (
	"slices"
	"strings"
	"unicode"

	"godeep/pkg/web/v8/value"
)

// Error is a syntax error; its text is V8's.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

type nodeKind uint8

const (
	nEmpty nodeKind = iota
	nChar
	nSet
	nCat
	nAlt
	nGroup
	nBackref
	nLook
	nAssert
	nRepeat
)

type assertKind uint8

const (
	aBegin assertKind = iota
	aEnd
	aLineBegin
	aLineEnd
	aLastEnd // \Z: the end, or before a line terminator that ends the input
	aWord
	aNotWord
)

type node struct {
	kind   nodeKind
	c      rune
	set    *Set
	sub    []*node
	cap    int // of a group
	refs   []int
	name   string // of a named backreference, until resolved
	fold   bool
	assert assertKind
	neg    bool
	behind bool
	greedy bool
	min    int
	max    int // -1 for no limit
	c0, c1 int // captures within a repeat: [c0, c1)
}

const (
	maxCaptures = 1<<15 - 1
	maxRepeat   = 1<<31 - 1
	maxNest     = 2000
)

// Name is a named capture group.
type Name struct {
	Name  string
	Index []int // more than one if alternatives share the name
}

type mods struct{ i, m, s bool }

type parser struct {
	src   []rune
	i     int
	uni   bool // u or v
	sets  bool // v
	mods  mods
	ncap  int
	plain int  // non-capturing groups
	may   bool // the last class operand may contain strings
	total int
	names []Name
	named bool // \k is a backreference
	refs  []*node
	depth int
	// Alternatives enclosing the current position, to allow the same name in
	// different ones.
	path  []int
	paths map[string][][]int
	alts  int
}

type bail struct{ err *Error }

func (p *parser) fail(msg string) { panic(bail{&Error{msg}}) }

func (p *parser) peek(k int) rune {
	if p.i+k < len(p.src) {
		return p.src[p.i+k]
	}
	return -1
}

func (p *parser) eat(c rune) bool {
	if p.peek(0) == c {
		p.i++
		return true
	}
	return false
}

func (p *parser) looking(s string) bool {
	for k, c := range s {
		if p.peek(k) != c {
			return false
		}
	}
	return true
}

// chars splits a pattern into code points, or code units without u and v.
func chars(s string, uni bool) []rune {
	var l []rune
	if uni {
		for i := 0; i < len(s); {
			r, n := value.DecodeRune(s[i:])
			l = append(l, r)
			i += n
		}
		return l
	}
	for _, u := range value.EncodeUTF16(s) {
		l = append(l, rune(u))
	}
	return l
}

// Flags holds the flags of a regular expression.
type Flags struct {
	Indices, Global, IgnoreCase, Multiline, DotAll, Unicode, UnicodeSets, Sticky bool
	Linear                                                                       bool // V8's experimental l flag; the same engine runs it
}

// ParseFlags reads flags and reports false if one is unknown or repeated.
func ParseFlags(s string) (f Flags, ok bool) { return ParseFlagsWith(s, false) }

// ParseFlagsWith is ParseFlags; experimental accepts V8's l flag.
func ParseFlagsWith(s string, experimental bool) (f Flags, ok bool) {
	for _, c := range s {
		var p *bool
		switch c {
		case 'd':
			p = &f.Indices
		case 'g':
			p = &f.Global
		case 'i':
			p = &f.IgnoreCase
		case 'l':
			if !experimental {
				return f, false
			}
			p = &f.Linear
		case 'm':
			p = &f.Multiline
		case 's':
			p = &f.DotAll
		case 'u':
			p = &f.Unicode
		case 'v':
			p = &f.UnicodeSets
		case 'y':
			p = &f.Sticky
		default:
			return f, false
		}
		if *p {
			return f, false
		}
		*p = true
	}
	return f, !(f.Unicode && f.UnicodeSets)
}

func parse(pattern string, f Flags) (n *node, p *parser, err error) {
	p = &parser{uni: f.Unicode || f.UnicodeSets, sets: f.UnicodeSets, mods: mods{f.IgnoreCase, f.Multiline, f.DotAll}, ncap: 1, paths: map[string][][]int{}}
	p.src = chars(pattern, p.uni)
	defer func() {
		if r := recover(); r != nil {
			b, ok := r.(bail)
			if !ok {
				panic(r)
			}
			err = b.err
		}
	}()
	p.scanGroups()
	n = p.disjunction()
	if p.i < len(p.src) {
		p.fail("Unmatched ')'")
	}
	for _, r := range p.refs {
		for _, x := range p.names {
			if x.Name == r.name {
				r.refs = x.Index
			}
		}
		if r.refs == nil {
			p.fail("Invalid named capture referenced")
		}
	}
	return n, p, nil
}

// scanGroups counts the capture groups and looks for named ones.
func (p *parser) scanGroups() {
	p.total = 1
	p.named = p.uni
	class := false
	for i := 0; i < len(p.src); i++ {
		switch p.src[i] {
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '(':
			if class {
				continue
			}
			if i+1 < len(p.src) && p.src[i+1] == '?' {
				if i+3 < len(p.src) && p.src[i+2] == '<' && p.src[i+3] != '=' && p.src[i+3] != '!' {
					p.named = true
					p.total++
				}
				continue
			}
			p.total++
		}
	}
}

func (p *parser) disjunction() *node {
	if p.depth++; p.depth > maxNest {
		p.fail("Regular expression too large")
	}
	defer func() { p.depth-- }()
	p.path = append(p.path, 0, 0)
	p.alts++
	at := len(p.path) - 2
	p.path[at] = p.alts
	alts := []*node{p.alternative()}
	for p.eat('|') {
		p.path[at+1]++
		alts = append(alts, p.alternative())
	}
	p.path = p.path[:at]
	if len(alts) == 1 {
		return alts[0]
	}
	return &node{kind: nAlt, sub: alts}
}

func (p *parser) char(c rune) *node {
	if p.mods.i {
		return charNode(c, true, p.uni)
	}
	return &node{kind: nChar, c: c}
}

// charNode matches one character, or its case variants.
func charNode(c rune, fold, uni bool) *node {
	if fold {
		if c < 128 && !uni {
			l := c | 32
			if l < 'a' || l > 'z' {
				return &node{kind: nChar, c: c}
			}
			return &node{kind: nSet, set: newSet(l-32, l-32, l, l)}
		}
		if l := cases(uni).class[c]; l != nil {
			var r []rune
			for _, x := range l {
				r = append(r, x, x)
			}
			return &node{kind: nSet, set: newSet(r...)}
		}
	}
	return &node{kind: nChar, c: c}
}

func (p *parser) alternative() *node {
	var l []*node
	for p.i < len(p.src) {
		c := p.src[p.i]
		if c == '|' || c == ')' {
			break
		}
		c0 := p.ncap
		var n *node
		quant := true
		p.i++
		switch c {
		case '^':
			n = &node{kind: nAssert, assert: aBegin}
			if p.mods.m {
				n.assert = aLineBegin
			}
			quant = false
		case '$':
			n = &node{kind: nAssert, assert: aEnd}
			if p.mods.m {
				n.assert = aLineEnd
			}
			quant = false
		case '(':
			n, quant = p.group()
		case '*', '+', '?':
			p.fail("Nothing to repeat")
		case '.':
			n = &node{kind: nSet, set: setDot}
			if p.mods.s {
				n.set = setAll
			}
		case '[':
			n = p.class()
		case '\\':
			n, quant = p.atomEscape()
		case '{':
			p.i--
			if _, _, ok := p.interval(); ok {
				p.fail("Nothing to repeat")
			}
			p.i++
			if p.uni {
				p.fail("Lone quantifier brackets")
			}
			n = p.char(c)
		case '}', ']':
			if p.uni {
				p.fail("Lone quantifier brackets")
			}
			n = p.char(c)
		default:
			n = p.char(c)
		}
		if quant {
			n = p.quantifier(n, c0)
		} else if n.kind == nLook && p.uni {
			switch p.peek(0) {
			case '*', '+', '?', '{':
				p.fail("Invalid quantifier")
			}
		}
		l = append(l, n)
	}
	switch len(l) {
	case 0:
		return &node{kind: nEmpty}
	case 1:
		return l[0]
	}
	return &node{kind: nCat, sub: l}
}

func (p *parser) digits() (n int, ok bool) {
	for p.i < len(p.src) && p.src[p.i] >= '0' && p.src[p.i] <= '9' {
		if n = n*10 + int(p.src[p.i]-'0'); n > maxRepeat {
			n = maxRepeat
		}
		p.i++
		ok = true
	}
	return n, ok
}

// interval reads {n}, {n,} or {n,m}; it moves only if it succeeds.
func (p *parser) interval() (lo, hi int, ok bool) {
	start := p.i
	if p.eat('{') {
		if lo, ok = p.digits(); ok {
			hi = lo
			if p.eat(',') {
				if h, ok := p.digits(); ok {
					hi = h
				} else {
					hi = -1
				}
			}
			if p.eat('}') {
				if hi == maxRepeat {
					hi = -1
				}
				return lo, hi, true
			}
		}
	}
	p.i = start
	return 0, 0, false
}

func (p *parser) quantifier(n *node, c0 int) *node {
	lo, hi := 0, -1
	switch p.peek(0) {
	case '*':
		p.i++
	case '+':
		p.i++
		lo = 1
	case '?':
		p.i++
		hi = 1
	case '{':
		var ok bool
		if lo, hi, ok = p.interval(); !ok {
			if p.uni {
				p.fail("Incomplete quantifier")
			}
			return n
		}
		if hi >= 0 && hi < lo {
			p.fail("numbers out of order in {} quantifier")
		}
	default:
		return n
	}
	r := &node{kind: nRepeat, sub: []*node{n}, min: lo, max: hi, greedy: true, c0: c0, c1: p.ncap}
	if p.eat('?') {
		r.greedy = false
	}
	return r
}

func (p *parser) group() (*node, bool) {
	end := func(n *node) *node {
		if !p.eat(')') {
			p.fail("Unterminated group")
		}
		return n
	}
	capture := func() *node {
		if p.ncap > maxCaptures {
			p.fail("Too many captures")
		}
		n := &node{kind: nGroup, cap: p.ncap}
		p.ncap++
		return n
	}
	if !p.eat('?') {
		n := capture()
		n.sub = []*node{p.disjunction()}
		return end(n), true
	}
	c := p.peek(0)
	p.i++
	switch c {
	case ':':
		p.plain++
		return end(p.disjunction()), true
	case '=', '!':
		n := &node{kind: nLook, neg: c == '!', c0: p.ncap}
		n.sub = []*node{p.disjunction()}
		n.c1 = p.ncap
		return end(n), !p.uni
	case '<':
		if c = p.peek(0); c == '=' || c == '!' {
			p.i++
			n := &node{kind: nLook, neg: c == '!', behind: true, c0: p.ncap}
			n.sub = []*node{p.disjunction()}
			n.c1 = p.ncap
			return end(n), false
		}
		n := capture()
		name := p.groupName("Invalid capture group name")
		for _, q := range p.paths[name] {
			if !exclusive(q, p.path) {
				p.fail("Duplicate capture group name")
			}
		}
		p.paths[name] = append(p.paths[name], slices.Clone(p.path))
		if k := slices.IndexFunc(p.names, func(x Name) bool { return x.Name == name }); k >= 0 {
			p.names[k].Index = append(p.names[k].Index, n.cap)
		} else {
			p.names = append(p.names, Name{name, []int{n.cap}})
		}
		n.sub = []*node{p.disjunction()}
		return end(n), true
	case 'i', 'm', 's', '-':
		p.i--
		old := p.mods
		on, seen := true, map[rune]bool{}
		count := 0
		for {
			c := p.peek(0)
			p.i++
			switch c {
			case '-':
				if !on {
					p.fail("Multiple dashes in flag group")
				}
				on = false
				continue
			case 'i', 'm', 's':
				if seen[c] {
					p.fail("Repeated flag in flag group")
				}
				seen[c] = true
				count++
				switch c {
				case 'i':
					p.mods.i = on
				case 'm':
					p.mods.m = on
				case 's':
					p.mods.s = on
				}
				continue
			case ':':
				if count == 0 {
					p.fail("Invalid flag group")
				}
				n := p.disjunction()
				p.mods = old
				return end(n), true
			}
			p.fail("Invalid flag group")
		}
	}
	p.fail("Invalid group")
	return nil, false
}

// exclusive reports whether two positions are in different alternatives of
// one disjunction, so that only one can take part in a match.
func exclusive(a, b []int) bool {
	for i := 0; i+1 < len(a) && i+1 < len(b); i += 2 {
		if a[i] != b[i] {
			return false
		}
		if a[i+1] != b[i+1] {
			return true
		}
	}
	return false
}

// groupName reads a name up to '>'.
func (p *parser) groupName(msg string) string {
	var b strings.Builder
	first := true
	for {
		c := p.peek(0)
		p.i++
		if c == '>' && !first {
			return b.String()
		}
		if c == '\\' {
			if !p.eat('u') {
				p.fail("Invalid Unicode escape")
			}
			old := p.uni
			p.uni = true
			c = p.unicodeEscape()
			p.uni = old
			if c < 0 {
				p.fail("Invalid Unicode escape")
			}
		} else if c >= 0xd800 && c < 0xdc00 {
			if d := p.peek(0); d >= 0xdc00 && d < 0xe000 {
				p.i++
				c = (c-0xd800)<<10 + d - 0xdc00 + 0x10000
			}
		}
		ok := c == '$' || c == '_' || c > 0 && (unicode.IsLetter(c) || unicode.Is(unicode.Nl, c) || unicode.Is(unicode.Other_ID_Start, c))
		if !first && !ok {
			ok = c == 0x200c || c == 0x200d || c > 0 && (unicode.Is(unicode.Mn, c) || unicode.Is(unicode.Mc, c) || unicode.Is(unicode.Nd, c) || unicode.Is(unicode.Pc, c) || unicode.Is(unicode.Other_ID_Continue, c))
		}
		if !ok {
			p.fail(msg)
		}
		b.WriteRune(c)
		first = false
	}
}

func hexVal(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|32 >= 'a' && c|32 <= 'f':
		return int(c|32-'a') + 10
	}
	return -1
}

func (p *parser) hex(n int) (rune, bool) {
	v := rune(0)
	for k := 0; k < n; k++ {
		h := hexVal(p.peek(k))
		if h < 0 {
			return 0, false
		}
		v = v<<4 | rune(h)
	}
	p.i += n
	return v, true
}

// unicodeEscape reads what follows \u; it returns -1 if it is malformed.
func (p *parser) unicodeEscape() rune {
	if p.uni && p.peek(0) == '{' {
		start := p.i
		p.i++
		v, n := rune(0), 0
		for hexVal(p.peek(0)) >= 0 {
			if v = v<<4 | rune(hexVal(p.peek(0))); v > maxRune {
				break
			}
			p.i++
			n++
		}
		if n == 0 || v > maxRune || !p.eat('}') {
			p.i = start
			return -1
		}
		return v
	}
	v, ok := p.hex(4)
	if !ok {
		return -1
	}
	if p.uni && v >= 0xd800 && v < 0xdc00 && p.peek(0) == '\\' && p.peek(1) == 'u' {
		start := p.i
		p.i += 2
		if lo, ok := p.hex(4); ok && lo >= 0xdc00 && lo < 0xe000 {
			return (v-0xd800)<<10 + lo - 0xdc00 + 0x10000
		}
		p.i = start
	}
	return v
}

func (p *parser) atomEscape() (n *node, quant bool) {
	if p.i >= len(p.src) {
		p.fail("\\ at end of pattern")
	}
	c := p.src[p.i]
	switch {
	case c == 'b' || c == 'B':
		p.i++
		n = &node{kind: nAssert, assert: aWord, fold: p.mods.i && p.uni}
		if c == 'B' {
			n.assert = aNotWord
		}
		return n, false
	case p.uni && (c == 'A' || c == 'z' || c == 'Z'):
		p.i++
		n = &node{kind: nAssert, assert: aBegin}
		if c == 'z' {
			n.assert = aEnd
		} else if c == 'Z' {
			n.assert = aLastEnd
		}
		return n, false
	case c >= '1' && c <= '9':
		start := p.i
		v, _ := p.digits()
		if v < p.total {
			return &node{kind: nBackref, refs: []int{v}, fold: p.mods.i}, true
		}
		if p.uni {
			p.fail("Invalid escape")
		}
		p.i = start
		if c >= '8' {
			p.i++
			return p.char(c), true
		}
		return p.char(p.octal()), true
	case c == '0':
		if d := p.peek(1); p.uni && d >= '0' && d <= '9' {
			p.fail("Invalid decimal escape")
		}
		return p.char(p.octal()), true
	case c == 'k':
		if p.named {
			p.i++
			if !p.eat('<') {
				p.fail("Invalid named reference")
			}
			n = &node{kind: nBackref, fold: p.mods.i, name: p.groupName("Invalid named reference")}
			p.refs = append(p.refs, n)
			return n, true
		}
	}
	if s, l := p.classEscape(false); s != nil || l != nil {
		return p.setNode(s, l), true
	}
	return p.char(p.charEscape(false)), true
}

func (p *parser) octal() rune {
	v := rune(0)
	for k := 0; k < 3; k++ {
		c := p.peek(0)
		if c < '0' || c > '7' || v*8+c-'0' > 0377 {
			break
		}
		v = v*8 + c - '0'
		p.i++
	}
	return v
}

// classEscape reads \d, \p{...} and the like; it returns nil if the escape is
// something else.
func (p *parser) classEscape(inClass bool) (*Set, []string) {
	c := p.src[p.i]
	word := setWord
	if p.mods.i && p.uni {
		word = setWordFold
	}
	var s *Set
	switch c {
	case 'd', 'D':
		s = setDigit
	case 's', 'S':
		s = setSpace
	case 'w', 'W':
		s = word
	case 'p', 'P':
		if !p.uni {
			return nil, nil
		}
		msg := "Invalid property name"
		if inClass {
			msg = "Invalid property name in character class"
		}
		p.i++
		if !p.eat('{') {
			p.fail(msg)
		}
		var b strings.Builder
		for {
			r := p.peek(0)
			p.i++
			if r == '}' {
				break
			}
			if r < 0 || r > 127 {
				p.fail(msg)
			}
			b.WriteRune(r)
		}
		name, val, has := strings.Cut(b.String(), "=")
		if s = property(name, val, has); s == nil {
			if p.sets && !has {
				if l, ok := stringProperty(name); ok {
					if c == 'P' {
						p.fail(msg)
					}
					return newSet(), l
				}
			}
			p.fail(msg)
		}
		if p.mods.i {
			if p.sets || c == 'p' {
				s = s.fold(true)
			}
		}
		if c == 'P' {
			s = s.invert()
			if p.mods.i && !p.sets {
				s = s.fold(true)
			}
		}
		return s, nil
	default:
		return nil, nil
	}
	p.i++
	if c < 'a' {
		s = s.invert()
	}
	return s, nil
}

// charEscape reads the escape of one character.
func (p *parser) charEscape(inClass bool) rune {
	if p.i >= len(p.src) {
		p.fail("\\ at end of pattern")
	}
	c := p.src[p.i]
	p.i++
	switch c {
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'v':
		return '\v'
	case 'c':
		l := p.peek(0)
		if l|32 >= 'a' && l|32 <= 'z' {
			p.i++
			return l & 31
		}
		if p.uni {
			p.fail("Invalid Unicode escape")
		}
		if inClass && (l >= '0' && l <= '9' || l == '_') {
			p.i++
			return l & 31
		}
		p.i--
		return '\\'
	case 'x':
		if v, ok := p.hex(2); ok {
			return v
		}
		if p.uni {
			p.fail("Invalid escape")
		}
		return c
	case 'u':
		if v := p.unicodeEscape(); v >= 0 {
			return v
		}
		if p.uni {
			p.fail("Invalid Unicode escape")
		}
		return c
	}
	if p.uni && !strings.ContainsRune("^$\\.*+?()[]{}|/", c) && !(inClass && c == '-') {
		p.fail("Invalid escape")
	}
	if c == 'k' && p.named {
		p.fail("Invalid escape")
	}
	return c
}

// setNode matches a character of s or one of the strings, longest first.
func (p *parser) setNode(s *Set, strs []string) *node {
	if len(strs) == 0 {
		return &node{kind: nSet, set: s}
	}
	l := make([][]rune, 0, len(strs))
	empty := false
	for _, x := range strs {
		r := chars(x, true)
		if len(r) == 0 {
			empty = true
		} else if len(r) == 1 {
			t := newSet(r[0], r[0])
			if p.mods.i {
				t = t.fold(true)
			}
			s = union(s, t)
		} else {
			l = append(l, r)
		}
	}
	slices.SortStableFunc(l, func(a, b []rune) int { return len(b) - len(a) })
	alt := &node{kind: nAlt}
	for _, r := range l {
		cat := &node{kind: nCat}
		for _, c := range r {
			cat.sub = append(cat.sub, p.char(c))
		}
		alt.sub = append(alt.sub, cat)
	}
	if !s.empty() {
		alt.sub = append(alt.sub, &node{kind: nSet, set: s})
	}
	if empty {
		alt.sub = append(alt.sub, &node{kind: nEmpty})
	}
	if len(alt.sub) == 1 {
		return alt.sub[0]
	}
	return alt
}

func (p *parser) class() *node {
	neg := p.eat('^')
	if p.sets {
		s, l := p.classSet()
		if neg {
			if p.may {
				p.fail("Negated character class may contain strings")
			}
			for _, x := range l {
				if len(chars(x, true)) != 1 {
					p.fail("Negated character class may contain strings")
				}
			}
			n := p.setNode(s, l)
			return &node{kind: nSet, set: n.set.invert()}
		}
		return p.setNode(s, l)
	}
	var r []rune
	var sets []*Set
	// atom returns a character or a set.
	atom := func() (rune, *Set) {
		if p.i >= len(p.src) {
			p.fail("Unterminated character class")
		}
		c := p.src[p.i]
		p.i++
		if c != '\\' {
			return c, nil
		}
		if p.i >= len(p.src) {
			p.fail("\\ at end of pattern")
		}
		if s, _ := p.classEscape(true); s != nil {
			return 0, s
		}
		switch c = p.src[p.i]; {
		case c == 'b':
			p.i++
			return '\b', nil
		case c == '-' && p.uni:
			p.i++
			return c, nil
		case c >= '0' && c <= '9':
			if p.uni {
				if c != '0' {
					p.fail("Invalid escape")
				}
				if d := p.peek(1); d >= '0' && d <= '9' {
					p.fail("Invalid decimal escape")
				}
			}
			if c < '8' {
				return p.octal(), nil
			}
		}
		return p.charEscape(true), nil
	}
	for {
		if p.i >= len(p.src) {
			p.fail("Unterminated character class")
		}
		if p.eat(']') {
			break
		}
		a, s := atom()
		if p.peek(0) == '-' && p.peek(1) != ']' && p.peek(1) >= 0 {
			p.i++
			b, t := atom()
			if s != nil || t != nil {
				if p.uni {
					p.fail("Invalid character class")
				}
				r = append(r, '-', '-')
				for _, x := range []struct {
					c rune
					s *Set
				}{{a, s}, {b, t}} {
					if x.s != nil {
						sets = append(sets, x.s)
					} else {
						r = append(r, x.c, x.c)
					}
				}
				continue
			}
			if a > b {
				p.fail("Range out of order in character class")
			}
			r = append(r, a, b)
			continue
		}
		if s != nil {
			sets = append(sets, s)
		} else {
			r = append(r, a, a)
		}
	}
	s := newSet(r...)
	if len(sets) > 0 {
		s = union(append(sets, s)...)
	}
	if p.mods.i {
		s = s.fold(p.uni)
	}
	if neg {
		s = s.invert()
	}
	return &node{kind: nSet, set: s}
}

const setPunct = "&!#%,:;<=>@`~"

// setChar reads a character of a class with the v flag.
func (p *parser) setChar() rune {
	if p.i >= len(p.src) {
		p.fail("Unterminated character class")
	}
	c := p.src[p.i]
	if c != '\\' {
		if c < 128 && p.peek(1) == c && strings.ContainsRune("&!#$%*+,.:;<=>?@^`~", c) {
			p.fail("Invalid set operation in character class")
		}
		if strings.ContainsRune("()[]{}/-|", c) {
			p.fail("Invalid character in character class")
		}
		p.i++
		return c
	}
	p.i++
	if p.i >= len(p.src) {
		p.fail("\\ at end of pattern")
	}
	c = p.src[p.i]
	switch {
	case c == 'b':
		p.i++
		return '\b'
	case c == '-' || strings.ContainsRune(setPunct, c):
		p.i++
		return c
	case c == '0':
		if d := p.peek(1); d >= '0' && d <= '9' {
			p.fail("Invalid decimal escape")
		}
		p.i++
		return 0
	case c >= '1' && c <= '9':
		p.fail("Invalid escape")
	}
	return p.charEscape(true)
}

// classSet reads a class with the v flag after its '[' or "[^".
func (p *parser) classSet() (*Set, []string) {
	if p.depth++; p.depth > maxNest {
		p.fail("Regular expression too large")
	}
	defer func() { p.depth-- }()
	fold := func(s *Set) *Set {
		if p.mods.i {
			return s.fold(true)
		}
		return s
	}
	key := func(s string) string {
		if !p.mods.i {
			return s
		}
		var b strings.Builder
		for _, c := range s {
			b.WriteRune(canon(c, true))
		}
		return b.String()
	}
	// operand reads a nested class, an escape or a character.
	operand := func() (s *Set, l []string, c rune) {
		if p.eat('[') {
			neg := p.eat('^')
			s, l = p.classSet()
			if neg {
				if p.may || len(l) > 0 {
					p.fail("Negated character class may contain strings")
				}
				s = s.invert()
			}
			return s, l, -1
		}
		if p.peek(0) == '\\' && p.peek(1) == 'q' && p.peek(2) == '{' {
			p.i += 3
			s = newSet()
			var b []byte
			n := 0
			end := func() {
				if n == 1 {
					r, _ := value.DecodeRune(string(b))
					s = union(s, newSet(r, r))
				} else {
					l = append(l, string(b))
				}
				b, n = nil, 0
			}
			for {
				if p.eat('}') {
					end()
					p.may = len(l) > 0
					return fold(s), l, -1
				}
				if p.eat('|') {
					end()
					continue
				}
				if p.i >= len(p.src) {
					p.fail("Invalid escape")
				}
				c := p.setChar()
				if c >= 0xD800 && c <= 0xDFFF {
					b = append(b, 0xED, 0x80|byte(c>>6)&0x3F, 0x80|byte(c)&0x3F)
				} else {
					b = value.AppendRune(b, c)
				}
				n++
			}
		}
		if p.peek(0) == '\\' && p.i+1 < len(p.src) {
			p.i++
			if s, l = p.classEscape(true); s != nil {
				p.may = len(l) > 0
				return s, l, -1
			}
			p.i--
		}
		c = p.setChar()
		p.may = false
		return newSet(c, c), nil, c
	}
	closed := func() bool {
		if p.i >= len(p.src) {
			p.fail("Unterminated character class")
		}
		return p.eat(']')
	}
	if closed() {
		p.may = false
		return newSet(), nil
	}
	s, l, c := operand()
	may := p.may
	if op := string(p.src[p.i:min(p.i+2, len(p.src))]); op == "--" || op == "&&" {
		s = fold(s)
		for !closed() {
			if !p.looking(op) {
				p.fail("Invalid set operation in character class")
			}
			p.i += 2
			if op == "&&" && p.peek(0) == '&' {
				p.fail("Invalid character in character class")
			}
			t, m, _ := operand()
			if op == "&&" {
				may = may && p.may
			}
			t = fold(t)
			in := map[string]bool{}
			for _, x := range m {
				in[key(x)] = true
			}
			var keep []string
			for _, x := range l {
				if in[key(x)] == (op == "&&") {
					keep = append(keep, x)
				}
			}
			l = keep
			if op == "&&" {
				s = intersect(s, t)
			} else {
				s = intersect(s, t.invert())
			}
		}
		p.may = may
		return s, l
	}
	sets := []*Set{}
	for {
		if c >= 0 && p.peek(0) == '-' && p.peek(1) != '-' {
			p.i++
			d := p.setChar()
			if c > d {
				p.fail("Range out of order in character class")
			}
			s = newSet(c, d)
		}
		sets = append(sets, s)
		if closed() {
			break
		}
		if p.looking("--") || p.looking("&&") {
			p.fail("Invalid set operation in character class")
		}
		var m []string
		s, m, c = operand()
		may = may || p.may
		l = append(l, m...)
	}
	p.may = may
	return fold(union(sets...)), l
}
