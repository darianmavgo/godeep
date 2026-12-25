package js

import (
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/css"
)

// What each property takes is written down in cssom_grammar.txt, in the notation of
// the CSS specifications ("CSS Values and Units", 2): words, <types>, juxtaposition,
// && || | and the multipliers ? * + # {a,b} with [ ] around groups.

//go:embed cssom_grammar.txt
var cssomGrammarText string

// valuePart is a component of a value.
type valuePart struct {
	kind     byte // i(dent) n(umber) d(imension) % s(tring) u(rl) # f(unction) [ ( { or the character itself
	text     string
	unit     string
	num      float64
	whole    bool // a number without fraction or exponent
	args     []valuePart
	from, to int
	spaced   bool // there is space before it
}

// valueParts cuts v into its components. ok is false if that can't be done.
func valueParts(v string) ([]valuePart, bool) {
	p := &partReader{s: v}
	parts := p.until(0)
	return parts, !p.bad && p.i >= len(v)
}

type partReader struct {
	s   string
	i   int
	bad bool
}

func (p *partReader) until(end byte) []valuePart {
	var out []valuePart
	s, spaced := p.s, false
	for p.i < len(s) {
		c, from := s[p.i], p.i
		switch {
		case c == end && end != 0:
			p.i++
			return out
		case strings.IndexByte(" \t\n\r\f", c) >= 0:
			p.i++
			spaced = true
			continue
		case strings.HasPrefix(s[p.i:], "/*"):
			n := strings.Index(s[p.i+2:], "*/")
			if n < 0 {
				p.i = len(s)
			} else {
				p.i += n + 4
			}
			continue
		}
		t := valuePart{from: from, spaced: spaced}
		spaced = false
		switch {
		case c == '"' || c == '\'':
			j := p.i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			t.kind, t.text = 's', s[p.i+1:min(j, len(s))]
			p.i = min(j+1, len(s))
		case cssomNumLen(s, p.i) > 0:
			n := cssomNumLen(s, p.i)
			t.num, _ = strconv.ParseFloat(s[p.i:p.i+n], 64)
			t.whole = !strings.ContainsAny(s[p.i:p.i+n], ".eE")
			p.i += n
			t.kind = 'n'
			if p.i < len(s) && s[p.i] == '%' {
				t.kind = '%'
				p.i++
			} else if startsWord(s, p.i) {
				t.kind = 'd'
				from := p.i
				p.word()
				t.unit = strings.ToLower(s[from:p.i])
			}
		case startsWord(s, p.i):
			p.word()
			t.kind, t.text = 'i', s[from:p.i]
			if p.i < len(s) && s[p.i] == '(' {
				p.i++
				t.kind = 'f'
				t.text = strings.ToLower(t.text)
				if t.text == "url" {
					rest := strings.TrimLeft(s[p.i:], " \t\n\r\f")
					if rest == "" || rest[0] != '"' && rest[0] != '\'' {
						n := strings.IndexByte(s[p.i:], ')')
						if n < 0 {
							n = len(s) - p.i
						}
						raw := strings.TrimSpace(s[p.i : p.i+n])
						p.bad = p.bad || strings.ContainsAny(raw, " \t\n\"'(")
						p.i = min(p.i+n+1, len(s))
						t.kind = 'u'
						break
					}
				}
				t.args = p.until(')')
				if t.text == "url" || t.text == "src" {
					t.kind = 'u'
					p.bad = p.bad || len(t.args) == 0 || t.args[0].kind != 's'
				}
			}
		case c == '#':
			p.i++
			for p.i < len(s) && cssomIdentChar(s[p.i]) {
				p.i++
			}
			t.kind, t.text = '#', s[from+1:p.i]
		case c == '(' || c == '[' || c == '{':
			p.i++
			t.kind = c
			t.args = p.until(map[byte]byte{'(': ')', '[': ']', '{': '}'}[c])
		case c == ')' || c == ']' || c == '}' || c == ';' || c == '!':
			p.bad = true
			p.i = len(s)
			return out
		default:
			p.i++
			t.kind = c
		}
		t.to = p.i
		out = append(out, t)
	}
	return out
}

// word goes past an identifier.
func (p *partReader) word() {
	for p.i < len(p.s) {
		if p.s[p.i] == '\\' {
			p.i = min(p.i+2, len(p.s))
			continue
		}
		if !cssomIdentChar(p.s[p.i]) {
			return
		}
		p.i++
	}
}

// valueRule is a node of a grammar.
type valueRule struct {
	op       byte // w(ord) t(ype) c(haracter) f(unction) q (one after another) & o(| |) | *(repeat)
	word     string
	min, max int // of a repeat
	comma    bool
	lo, hi   float64 // of a type with a range
	kids     []*valueRule
}

type grammars struct {
	props map[string]*valueRule
	types map[string]*valueRule
}

// valueGrammars are read when the first value is checked.
var valueGrammars = sync.OnceValue(func() *grammars {
	g := &grammars{map[string]*valueRule{}, map[string]*valueRule{}}
	names, text := "", ""
	put := func() {
		if names == "" {
			return
		}
		r := parseValueRule(text)
		for _, n := range strings.Fields(names) {
			if strings.HasPrefix(n, "<") {
				g.types[strings.Trim(n, "<>")] = r
			} else {
				g.props[n] = r
			}
		}
	}
	for line := range strings.Lines(cssomGrammarText) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "" || line[0] == '#':
		case line[0] == ' ' || line[0] == '\t':
			text += " " + strings.TrimSpace(line)
		default:
			put()
			names, text, _ = strings.Cut(line, " = ")
		}
	}
	put()
	return g
})

func parseValueRule(s string) *valueRule {
	p := &ruleReader{s: s}
	r := p.either()
	if p.skip(); p.i != len(s) {
		panic(fmt.Sprintf("value grammar %q: stopped at %d", s, p.i))
	}
	return r
}

type ruleReader struct {
	s string
	i int
}

func (p *ruleReader) skip() {
	for p.i < len(p.s) && p.s[p.i] == ' ' {
		p.i++
	}
}

func (p *ruleReader) list(op byte, sep string, next func() *valueRule) *valueRule {
	r := &valueRule{op: op, kids: []*valueRule{next()}}
	for {
		p.skip()
		if !strings.HasPrefix(p.s[p.i:], sep) || sep == "|" && strings.HasPrefix(p.s[p.i:], "||") {
			break
		}
		p.i += len(sep)
		r.kids = append(r.kids, next())
	}
	if len(r.kids) == 1 {
		return r.kids[0]
	}
	return r
}

func (p *ruleReader) either() *valueRule { return p.list('|', "|", p.some) }
func (p *ruleReader) some() *valueRule   { return p.list('o', "||", p.all) }
func (p *ruleReader) all() *valueRule    { return p.list('&', "&&", p.row) }

func (p *ruleReader) row() *valueRule {
	r := &valueRule{op: 'q'}
	for {
		p.skip()
		if p.i == len(p.s) || strings.IndexByte("|&])", p.s[p.i]) >= 0 {
			break
		}
		r.kids = append(r.kids, p.times(p.one()))
	}
	if len(r.kids) == 1 {
		return r.kids[0]
	}
	return r
}

func (p *ruleReader) one() *valueRule {
	s, from := p.s, p.i
	switch c := s[p.i]; {
	case c == '[':
		p.i++
		r := p.either()
		p.skip()
		p.i++ // ]
		return r
	case c == '<':
		n := strings.IndexByte(s[p.i:], '>')
		name := s[p.i+1 : p.i+n]
		p.i += n + 1
		r := &valueRule{op: 't', lo: math.Inf(-1), hi: math.Inf(1)}
		if name, limits, ok := strings.Cut(name, " ["); ok {
			lo, hi, _ := strings.Cut(strings.TrimSuffix(limits, "]"), ",")
			if lo != "-" {
				r.lo, _ = strconv.ParseFloat(lo, 64)
			}
			if hi != "+" {
				r.hi, _ = strconv.ParseFloat(hi, 64)
			}
			r.word = name
			return r
		}
		r.word = name
		return r
	case startsWord(s, p.i):
		for p.i < len(s) && cssomIdentChar(s[p.i]) {
			p.i++
		}
		r := &valueRule{op: 'w', word: s[from:p.i]}
		if p.i < len(s) && s[p.i] == '(' {
			p.i++
			r.op = 'f'
			r.kids = []*valueRule{p.either()}
			p.skip()
			p.i++ // )
		}
		return r
	default:
		if c == '\\' {
			p.i++
			c = s[p.i]
		}
		p.i++
		return &valueRule{op: 'c', word: string(c)}
	}
}

func (p *ruleReader) times(r *valueRule) *valueRule {
	for p.i < len(p.s) {
		m := &valueRule{op: '*', min: 1, max: 1 << 20, kids: []*valueRule{r}}
		switch p.s[p.i] {
		case '?':
			m.min, m.max = 0, 1
		case '*':
			m.min = 0
		case '+':
		case '#':
			m.comma = true
		case '{':
		default:
			return r
		}
		if p.s[p.i] != '{' {
			p.i++
		}
		if p.i < len(p.s) && p.s[p.i] == '{' && (m.comma || m.min == 1) {
			n := strings.IndexByte(p.s[p.i:], '}')
			lo, hi, two := strings.Cut(p.s[p.i+1:p.i+n], ",")
			m.min, _ = strconv.Atoi(lo)
			if m.max = m.min; two {
				if m.max, _ = strconv.Atoi(hi); hi == "" {
					m.max = 1 << 20
				}
			}
			p.i += n + 1
		}
		r = m
	}
	return r
}

// ruleMatch compares one value with a grammar.
type ruleMatch struct {
	g     *grammars
	text  string
	steps int
}

// takes reports whether the property prop can have the value v. known is false if
// there is no grammar for it.
func (g *grammars) takes(prop, v string) (ok, known bool) {
	r := g.props[prop]
	if r == nil {
		return true, false
	}
	parts, ok := valueParts(v)
	if !ok || len(parts) == 0 {
		return false, true
	}
	if strings.Contains(strings.ToLower(v), "anchor-size(") {
		switch strings.TrimPrefix(strings.TrimPrefix(prop, "min-"), "max-") {
		case "width", "height", "inline-size", "block-size":
		default:
			return false, true
		}
	}
	m := &ruleMatch{g: g, text: v}
	return m.whole(r, parts), true
}

const mostSteps = 200000

func (m *ruleMatch) whole(r *valueRule, parts []valuePart) bool {
	ok := m.match(r, parts, func(rest []valuePart) bool { return len(rest) == 0 })
	return ok || m.steps > mostSteps // it is too hard to tell
}

// match has then go on with what is left once r has taken its part, for each way
// that r can, until then agrees.
func (m *ruleMatch) match(r *valueRule, in []valuePart, then func([]valuePart) bool) bool {
	if m.steps++; m.steps > mostSteps {
		return false
	}
	switch r.op {
	case 'w':
		return len(in) > 0 && in[0].kind == 'i' && strings.EqualFold(in[0].text, r.word) && then(in[1:])
	case 'c':
		return len(in) > 0 && in[0].kind == r.word[0] && then(in[1:])
	case 'f':
		return len(in) > 0 && in[0].kind == 'f' && in[0].text == r.word && m.whole(r.kids[0], in[0].args) && then(in[1:])
	case 't':
		if t := m.g.types[r.word]; t != nil {
			return m.match(t, in, then)
		}
		return len(in) > 0 && m.isType(r, &in[0]) && then(in[1:])
	case 'q':
		return m.row(r.kids, in, then)
	case '|':
		for _, k := range r.kids {
			if m.match(k, in, then) {
				return true
			}
		}
		return false
	case 'o', '&':
		return m.anyOrder(r, 0, in, then)
	case '*':
		return m.repeat(r, 0, in, then)
	}
	return false
}

func (m *ruleMatch) row(kids []*valueRule, in []valuePart, then func([]valuePart) bool) bool {
	if len(kids) == 0 {
		return then(in)
	}
	return m.match(kids[0], in, func(rest []valuePart) bool { return m.row(kids[1:], rest, then) })
}

func (m *ruleMatch) anyOrder(r *valueRule, had uint32, in []valuePart, then func([]valuePart) bool) bool {
	for i, k := range r.kids {
		if had&(1<<i) != 0 {
			continue
		}
		if m.match(k, in, func(rest []valuePart) bool {
			if len(rest) == len(in) && r.op == 'o' {
				return false // it took nothing
			}
			return m.anyOrder(r, had|1<<i, rest, then)
		}) {
			return true
		}
	}
	return (r.op == 'o' && had != 0 || had == 1<<len(r.kids)-1) && then(in)
}

func (m *ruleMatch) repeat(r *valueRule, n int, in []valuePart, then func([]valuePart) bool) bool {
	if n < r.max {
		next := in
		if r.comma && n > 0 {
			if len(in) == 0 || in[0].kind != ',' {
				return n >= r.min && then(in)
			}
			next = in[1:]
		}
		if m.match(r.kids[0], next, func(rest []valuePart) bool {
			return len(rest) < len(next) && m.repeat(r, n+1, rest, then)
		}) {
			return true
		}
	}
	return n >= r.min && then(in)
}

func (m *ruleMatch) isType(r *valueRule, t *valuePart) bool {
	in := func() bool { return t.num >= r.lo && t.num <= r.hi }
	math := func(kinds string) bool {
		if t.kind != 'f' || !isMathName(t.text) {
			return false
		}
		k := mathKind(*t)
		return k != 0 && strings.IndexByte(kinds, k) >= 0
	}
	switch r.word {
	case "any":
		return true
	case "nothing":
		return false
	case "names":
		if t.kind != '[' {
			return false
		}
		for _, n := range t.args {
			if !isGridName(n) {
				return false
			}
		}
		return true
	case "grid-ident":
		return isGridName(*t)
	case "container-name":
		if t.kind != 'i' {
			return false
		}
		switch low := strings.ToLower(t.text); low {
		case "none", "and", "or", "not", "default":
			return false
		default:
			return !cssomWide[low]
		}
	case "counter-name":
		return t.kind == 'i' && !cssomWide[strings.ToLower(t.text)] && !strings.EqualFold(t.text, "default") && !strings.EqualFold(t.text, "none")
	case "will-change":
		if t.kind != 'i' {
			return false
		}
		switch low := strings.ToLower(t.text); low {
		case "none", "all", "auto", "default", "will-change":
			return false
		default:
			return !cssomWide[low]
		}
	case "appearance-word":
		return false
	case "area":
		return t.kind == 'i' && css.IsArea(t.text)
	case "number":
		return t.kind == 'n' && in() || math("n")
	case "integer":
		return t.kind == 'n' && t.whole && in() || math("n")
	case "percentage":
		return t.kind == '%' && in() || math("%")
	case "length":
		return t.kind == 'd' && cssomLengthUnits[t.unit] && in() || t.kind == 'n' && t.num == 0 || math("l")
	case "length-percentage":
		return t.kind == 'd' && cssomLengthUnits[t.unit] && in() || t.kind == 'n' && t.num == 0 || t.kind == '%' && in() || math("l%m")
	case "length-unit": // not 0, and nothing calculated
		return t.kind == 'd' && cssomLengthUnits[t.unit] && in()
	case "length-percentage-unit":
		return t.kind == 'd' && cssomLengthUnits[t.unit] && in() || t.kind == '%' && in() || math("l%m")
	case "angle-percentage":
		return t.kind == 'd' && cssomAngleUnits[t.unit] || t.kind == '%' || t.kind == 'n' && t.num == 0 || math("a%g")
	case "language-tag":
		if t.kind != 's' || t.text == "" || len(t.text) > 4 {
			return false
		}
		for _, c := range []byte(t.text) {
			if c < ' ' || c > '~' {
				return false
			}
		}
		return true
	case "area-string":
		return t.kind == 's' && strings.TrimSpace(t.text) != ""
	case "path-string":
		return t.kind == 's' && isPathData(t.text)
	case "scheme":
		return t.kind == 'i' && !cssomWide[strings.ToLower(t.text)] && !strings.EqualFold(t.text, "normal") && !strings.EqualFold(t.text, "only") && !strings.EqualFold(t.text, "default")
	case "angle":
		return t.kind == 'd' && cssomAngleUnits[t.unit] || math("a")
	case "angle-or-zero":
		return t.kind == 'd' && cssomAngleUnits[t.unit] || t.kind == 'n' && t.num == 0 || math("a")
	case "time":
		return t.kind == 'd' && (t.unit == "s" || t.unit == "ms") && in() || math("t")
	case "resolution":
		return t.kind == 'd' && (t.unit == "dpi" || t.unit == "dpcm" || t.unit == "dppx" || t.unit == "x") && in() || math("r")
	case "flex":
		return t.kind == 'd' && t.unit == "fr" && in() || math("f")
	case "string":
		return t.kind == 's'
	case "url":
		return t.kind == 'u'
	case "hash":
		return t.kind == '#'
	case "ident": // of any kind
		return t.kind == 'i'
	case "custom-ident":
		return t.kind == 'i' && !cssomWide[strings.ToLower(t.text)] && !strings.EqualFold(t.text, "default")
	case "dashed-ident":
		return t.kind == 'i' && strings.HasPrefix(t.text, "--")
	case "color":
		if t.kind == 'n' || t.kind == 's' || t.kind == 'd' {
			return false
		}
		text := m.text[t.from:t.to]
		if t.kind == 'f' && strings.Contains(strings.ToLower(text), "sibling-") { // which css works out only once there is an element
			return m.whole(m.g.types["color-function"], []valuePart{*t})
		}
		_, ok := cssomColor(text)
		return ok
	}
	panic("value grammar: no type <" + r.word + ">")
}

// startsWord reports whether an identifier starts at s[i].
func startsWord(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	if s[i] == '\\' {
		return i+1 < len(s) && s[i+1] != '\n'
	}
	return s[i] != '#' && cssomIdentStart(s, i)
}

func isGridName(t valuePart) bool {
	if t.kind != 'i' {
		return false
	}
	switch low := strings.ToLower(t.text); low {
	case "span", "auto", "default":
		return false
	default:
		return !cssomWide[low]
	}
}

func isMathName(name string) bool {
	switch name {
	case "calc", "min", "max", "clamp", "round", "mod", "rem", "abs", "sign", "-webkit-calc", "sin", "cos", "tan", "asin", "acos", "atan", "atan2",
		"pow", "sqrt", "hypot", "log", "exp", "progress", "sibling-index", "sibling-count":
		return true
	}
	return false
}

// mathKind is what a component of a math function comes to: n(umber) l(ength) % m(ix of
// both) a(ngle) g (an angle and a percentage) t(ime) r(esolution) f(lex), or 0 if it is none of them.
func mathKind(t valuePart) byte {
	switch t.kind {
	case 'n':
		return 'n'
	case '%':
		return '%'
	case 'd':
		switch {
		case cssomLengthUnits[t.unit]:
			return 'l'
		case cssomAngleUnits[t.unit]:
			return 'a'
		case t.unit == "s" || t.unit == "ms":
			return 't'
		case t.unit == "dpi" || t.unit == "dpcm" || t.unit == "dppx" || t.unit == "x":
			return 'r'
		case t.unit == "fr":
			return 'f'
		}
		return 0
	case 'i':
		switch strings.ToLower(t.text) {
		case "e", "pi", "infinity", "-infinity", "nan":
			return 'n'
		}
		return 0
	case '(':
		return sumKind(t.args)
	case 'f':
		if t.text == "anchor-size" { // takes has seen to it that it can be here
			return 'l'
		}
	default:
		return 0
	}
	var args []byte
	from := 0
	round := t.text == "round" && len(t.args) > 1 && t.args[0].kind == 'i' && t.args[1].kind == ','
	if round {
		switch strings.ToLower(t.args[0].text) {
		case "nearest", "up", "down", "to-zero":
		default:
			return 0
		}
		from = 2
	}
	clamp := t.text == "clamp"
	for i := from; i <= len(t.args); i++ {
		if i < len(t.args) && t.args[i].kind != ',' {
			continue
		}
		if one := t.args[from:i]; clamp && len(one) == 1 && one[0].kind == 'i' && strings.EqualFold(one[0].text, "none") && len(args) != 1 {
			args = append(args, 0)
		} else if len(one) > 0 || i < len(t.args) || len(args) > 0 {
			k := sumKind(one)
			if k == 0 {
				return 0
			}
			args = append(args, k)
		}
		from = i + 1
	}
	same := byte(0)
	for _, k := range args {
		if k == 0 {
			continue
		}
		if same = addKinds(same, k); same == 0 {
			return 0
		}
	}
	n := len(args)
	switch t.text {
	case "calc", "-webkit-calc", "abs":
		if n == 1 {
			return same
		}
	case "min", "max", "hypot":
		if n > 0 {
			return same
		}
	case "clamp":
		if n == 3 {
			return same
		}
	case "round":
		if n == 2 || n == 1 && same == 'n' {
			return same
		}
	case "mod", "rem":
		if n == 2 {
			return same
		}
	case "sign":
		if n == 1 {
			return 'n'
		}
	case "progress":
		if n == 3 {
			return 'n'
		}
	case "sin", "cos", "tan":
		if n == 1 && (same == 'n' || same == 'a') {
			return 'n'
		}
	case "asin", "acos", "atan":
		if n == 1 && same == 'n' {
			return 'a'
		}
	case "atan2":
		if n == 2 {
			return 'a'
		}
	case "pow":
		if n == 2 && same == 'n' {
			return 'n'
		}
	case "sqrt", "exp":
		if n == 1 && same == 'n' {
			return 'n'
		}
	case "log":
		if (n == 1 || n == 2) && same == 'n' {
			return 'n'
		}
	case "sibling-index", "sibling-count":
		if n == 0 {
			return 'n'
		}
	}
	return 0
}

func addKinds(a, b byte) byte {
	switch {
	case a == 0 || a == b:
		return b
	case strings.IndexByte("l%m", a) >= 0 && strings.IndexByte("l%m", b) >= 0:
		return 'm'
	case strings.IndexByte("a%g", a) >= 0 && strings.IndexByte("a%g", b) >= 0:
		return 'g'
	}
	return 0
}

// isPathData reports whether s is the data of an SVG path, whole and not empty.
func isPathData(s string) bool {
	skip := func() { s = strings.TrimLeft(s, " \t\n\r\f") }
	sep := func() {
		skip()
		if strings.HasPrefix(s, ",") {
			s = s[1:]
			skip()
		}
	}
	if skip(); s == "" || s[0] != 'M' && s[0] != 'm' {
		return false
	}
	counts := map[byte]int{'m': 2, 'l': 2, 'h': 1, 'v': 1, 'c': 6, 's': 4, 'q': 4, 't': 2, 'a': 7}
	for skip(); s != ""; skip() {
		c := s[0] | 0x20
		if s = s[1:]; c == 'z' {
			continue
		}
		n := counts[c]
		if n == 0 {
			return false
		}
		for first := true; ; first = false {
			if first {
				skip()
			} else if sep(); s == "" || s[0]|0x20 >= 'a' && s[0]|0x20 <= 'z' {
				break
			}
			for i := range n {
				if i > 0 {
					sep()
				}
				if c == 'a' && (i == 3 || i == 4) {
					if s == "" || s[0] != '0' && s[0] != '1' {
						return false
					}
					s = s[1:]
					continue
				}
				l := cssomNumLen(s, 0)
				if l == 0 {
					return false
				}
				s = s[l:]
			}
		}
	}
	return true
}

// sumKind is mathKind for a sum of products. + and - need space on both sides.
func sumKind(ts []valuePart) byte {
	if len(ts) == 0 {
		return 0
	}
	var total, product byte
	over := false // the next one divides
	want := true  // a value comes next
	for i, t := range ts {
		if want {
			k := mathKind(t)
			switch {
			case k == 0:
				return 0
			case product == 0:
				product = k
			case over && k == product:
				product = 'n' // 10px / 1px
			case over && k != 'n':
				return 0
			case over:
			case product == 'n':
				product = k
			case k != 'n':
				return 0
			}
			want = false
			continue
		}
		switch t.kind {
		case '*', '/':
			over = t.kind == '/'
		case '+', '-':
			if !t.spaced || i+1 == len(ts) || !ts[i+1].spaced {
				return 0
			}
			if total = addKinds(total, product); total == 0 {
				return 0
			}
			product, over = 0, false
		default:
			return 0
		}
		want = true
	}
	if want {
		return 0
	}
	return addKinds(total, product)
}

// takesType reports whether v is one value of a type, such as "length".
func takesType(typ, v string) bool {
	parts, ok := valueParts(v)
	if !ok || len(parts) == 0 {
		return false
	}
	m := &ruleMatch{g: valueGrammars(), text: v}
	return m.whole(&valueRule{op: 't', word: typ, lo: math.Inf(-1), hi: math.Inf(1)}, parts)
}
