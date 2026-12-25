// Package xpath is XPath 1.0 as document.evaluate has it, with what Chromium
// 162 does where the standard says something else.
package xpath

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrSyntax is for what is no XPath expression.
var ErrSyntax = errors.New("xpath: not an expression")

// Expr is an expression that Parse has read. It doesn't change.
type Expr struct {
	top expr
	// Prefixes are those of the names in it, in their order. Evaluate wants the
	// namespace of each.
	Prefixes []string
}

type axis byte

const (
	child axis = iota
	descendant
	parent
	ancestor
	followingSibling
	precedingSibling
	following
	preceding
	attribute
	namespace
	self
	descendantOrSelf
	ancestorOrSelf
)

var axes = map[string]axis{
	"child": child, "descendant": descendant, "parent": parent, "ancestor": ancestor, "following-sibling": followingSibling,
	"preceding-sibling": precedingSibling, "following": following, "preceding": preceding, "attribute": attribute,
	"namespace": namespace, "self": self, "descendant-or-self": descendantOrSelf, "ancestor-or-self": ancestorOrSelf,
}

type testKind byte

const (
	anyNode testKind = iota
	anyText
	anyComment
	anyInstruction
	named
)

// step is a step of a path.
type step struct {
	axis   axis
	test   testKind
	name   string // "*" is any
	prefix int    // where in Expr.Prefixes, or -1
	preds  []expr
}

type (
	number   float64
	literal  string
	variable string // there are none: it is empty
	negative struct{ of expr }
	call     struct {
		name string
		args []expr
	}
	binary struct {
		op   string
		l, r expr
	}
	filter struct {
		of    expr
		preds []expr
	}
	path struct {
		from  expr // nil: the context node, or the root of its tree if it's absolute
		root  bool
		steps []step
	}
)

// functions are how many arguments each takes, at least and at most.
var functions = map[string][2]int{
	"boolean": {1, 1}, "ceiling": {1, 1}, "concat": {2, math.MaxInt}, "contains": {2, 2}, "count": {1, 1}, "false": {0, 0},
	"floor": {1, 1}, "id": {1, 1}, "lang": {1, 1}, "last": {0, 0}, "local-name": {0, 1}, "name": {0, 1},
	"namespace-uri": {0, 1}, "normalize-space": {0, 1}, "not": {1, 1}, "number": {0, 1}, "position": {0, 0}, "round": {1, 1},
	"starts-with": {2, 2}, "string": {0, 1}, "string-length": {0, 1}, "substring": {2, 3}, "substring-after": {2, 2},
	"substring-before": {2, 2}, "sum": {1, 1}, "translate": {3, 3}, "true": {0, 0},
}

type tokenKind byte

const (
	atEnd tokenKind = iota
	sign            // text is one of ( ) [ ] @ , | . .. / // + - = != < <= > >=, or * div mod and or as operators
	axisName
	nodeType
	functionName
	literalText
	variableName
	numberText
	nameTest
	broken
)

type token struct {
	kind tokenKind
	text string
}

func (t token) is(s string) bool { return t.kind == sign && t.text == s }

type parser struct {
	s     string
	at    int
	tok   token
	deep  int
	names []string
}

// maxDepth is how deep parentheses, predicates and signs go.
const maxDepth = 1000

type failed struct{}

// Parse reads an expression. If it is wrong, err is ErrSyntax, and the
// Prefixes are those before the mistake: whoever can't resolve one of them says
// so before.
func Parse(s string) (e *Expr, err error) {
	p := &parser{s: s}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(failed); !ok {
				panic(r)
			}
			e, err = &Expr{Prefixes: p.names}, ErrSyntax
		}
	}()
	p.next()
	top := p.or()
	if p.tok.kind != atEnd {
		p.fail()
	}
	return &Expr{top: top, Prefixes: p.names}, nil
}

func (p *parser) fail() { panic(failed{}) }

func (p *parser) want(s string) {
	if !p.tok.is(s) {
		p.fail()
	}
	p.next()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (p *parser) space() {
	for p.at < len(p.s) && isSpace(p.s[p.at]) {
		p.at++
	}
}

func nameStart(r rune) bool {
	return r == '_' || r <= 0xffff && unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lo, unicode.Lt, unicode.Nl)
}

func namePart(r rune) bool {
	return nameStart(r) || r == '.' || r == '-' || r <= 0xffff && unicode.In(r, unicode.M, unicode.Lm, unicode.Nd)
}

func (p *parser) ncName() string {
	from := p.at
	for p.at < len(p.s) {
		r, n := utf8.DecodeRuneInString(p.s[p.at:])
		if p.at == from && !nameStart(r) || !namePart(r) {
			break
		}
		p.at += n
	}
	return p.s[from:p.at]
}

func (p *parser) peek(s string) bool { return strings.HasPrefix(p.s[p.at:], s) }

func digit(c byte) bool { return '0' <= c && c <= '9' }

// next reads the next token.
func (p *parser) next() { p.tok = p.lex(p.tok) }

func (p *parser) lex(before token) token {
	// After what can end an operand, * and names are operators.
	operator := before.kind != atEnd && before.kind != axisName &&
		(before.kind != sign || before.text == ")" || before.text == "]" || before.text == "." || before.text == "..")
	p.space()
	if p.at >= len(p.s) {
		return token{}
	}
	c := p.s[p.at]
	if digit(c) || c == '.' && p.at+1 < len(p.s) && digit(p.s[p.at+1]) {
		from, dot := p.at, false
		for ; p.at < len(p.s) && (digit(p.s[p.at]) || p.s[p.at] == '.' && !dot); p.at++ {
			dot = dot || p.s[p.at] == '.'
		}
		return token{numberText, p.s[from:p.at]}
	}
	for _, s := range []string{"..", "//", "!=", "<=", ">=", "(", ")", "[", "]", "@", ",", "|", ".", "/", "+", "-", "=", "<", ">"} {
		if p.peek(s) {
			p.at += len(s)
			return token{sign, s}
		}
	}
	switch c {
	case '\'', '"':
		end := strings.IndexByte(p.s[p.at+1:], c)
		if end < 0 {
			return token{kind: broken}
		}
		s := p.s[p.at+1:][:end]
		p.at += end + 2
		return token{literalText, s}
	case '*':
		p.at++
		if operator {
			return token{sign, "*"}
		}
		return token{nameTest, "*"}
	case '$':
		p.at++
		name := p.ncName()
		if name == "" {
			return token{kind: broken}
		}
		p.space()
		// Chromium looks for the colon one character too far, and so for a name
		// where the colon is.
		if p.at+1 < len(p.s) && p.s[p.at+1] == ':' {
			more := p.ncName()
			if more == "" {
				return token{kind: broken}
			}
			name += ":" + more
		}
		return token{variableName, name}
	}
	name := p.ncName()
	if name == "" {
		return token{kind: broken}
	}
	p.space()
	if operator {
		switch name {
		case "and", "or", "mod", "div":
			return token{sign, name}
		}
	}
	if p.peek(":") {
		p.at++
		if p.peek(":") {
			p.at++
			if _, ok := axes[name]; !ok {
				return token{kind: broken}
			}
			return token{axisName, name}
		}
		p.space()
		if p.peek("*") {
			p.at++
			return token{nameTest, name + ":*"}
		}
		more := p.ncName()
		if more == "" {
			return token{kind: broken}
		}
		name += ":" + more
	}
	p.space()
	if p.peek("(") {
		switch name {
		case "comment", "text", "processing-instruction", "node":
			return token{nodeType, name}
		}
		return token{functionName, name}
	}
	return token{nameTest, name}
}

func (p *parser) deeper() func() {
	if p.deep++; p.deep > maxDepth {
		p.fail()
	}
	return func() { p.deep-- }
}

// left reads operands with any of ops between them.
func (p *parser) left(operand func() expr, ops ...string) expr {
	l := operand()
again:
	for _, op := range ops {
		if p.tok.is(op) {
			p.next()
			l = binary{op, l, operand()}
			goto again
		}
	}
	return l
}

func (p *parser) or() expr {
	defer p.deeper()()
	return p.left(p.and, "or")
}
func (p *parser) and() expr        { return p.left(p.equality, "and") }
func (p *parser) equality() expr   { return p.left(p.relational, "=", "!=") }
func (p *parser) relational() expr { return p.left(p.additive, "<", "<=", ">", ">=") }
func (p *parser) additive() expr   { return p.left(p.times, "+", "-") }
func (p *parser) times() expr      { return p.left(p.unary, "*", "div", "mod") }

func (p *parser) unary() expr {
	if p.tok.is("-") {
		defer p.deeper()()
		p.next()
		return negative{p.unary()}
	}
	return p.left(p.pathExpr, "|")
}

func (p *parser) pathExpr() expr {
	switch {
	case p.tok.is("/"):
		p.next()
		if !p.stepAhead() {
			return path{root: true}
		}
		return path{root: true, steps: p.steps(nil)}
	case p.tok.is("//"):
		p.next()
		return path{root: true, steps: p.steps([]step{{axis: descendantOrSelf, prefix: -1}})}
	case p.stepAhead():
		return path{steps: p.steps(nil)}
	}
	e := p.primary()
	if preds := p.predicates(); preds != nil {
		e = filter{e, preds}
	}
	switch {
	case p.tok.is("/"):
		p.next()
		return path{from: e, steps: p.steps(nil)}
	case p.tok.is("//"):
		p.next()
		return path{from: e, steps: p.steps([]step{{axis: descendantOrSelf, prefix: -1}})}
	}
	return e
}

func (p *parser) stepAhead() bool {
	return p.tok.kind == nameTest || p.tok.kind == nodeType || p.tok.kind == axisName || p.tok.is(".") || p.tok.is("..") || p.tok.is("@")
}

func (p *parser) steps(to []step) []step {
	for {
		to = addStep(to, p.step())
		switch {
		case p.tok.is("/"):
			p.next()
		case p.tok.is("//"):
			p.next()
			to = append(to, step{axis: descendantOrSelf, prefix: -1})
		default:
			return to
		}
	}
}

// addStep makes descendant::x of //x where that is the same.
func addStep(to []step, s step) []step {
	if n := len(to); n > 0 && to[n-1].axis == descendantOrSelf && to[n-1].test == anyNode && len(to[n-1].preds) == 0 && s.axis == child {
		for _, e := range s.preds {
			if placed(e) {
				return append(to, s)
			}
		}
		s.axis = descendant
		to[n-1] = s
		return to
	}
	return append(to, s)
}

// placed reports whether the predicate e may ask where in the list a node is.
func placed(e expr) bool {
	return isNumber(e) || asks(e)
}

// asks reports whether e has position() or last(), but for predicates in it.
func asks(e expr) bool {
	switch e := e.(type) {
	case negative:
		return asks(e.of)
	case binary:
		return asks(e.l) || asks(e.r)
	case filter:
		return asks(e.of)
	case path:
		return e.from != nil && asks(e.from)
	case call:
		if e.name == "position" || e.name == "last" {
			return true
		}
		for _, a := range e.args {
			if asks(a) {
				return true
			}
		}
	}
	return false
}

func isNumber(e expr) bool {
	switch e := e.(type) {
	case number, negative:
		return true
	case binary:
		return strings.Contains(" + - * div mod ", " "+e.op+" ")
	case call:
		switch e.name {
		case "ceiling", "count", "floor", "last", "number", "position", "round", "string-length", "sum":
			return true
		}
	}
	return false
}

func (p *parser) step() step {
	s := step{prefix: -1}
	switch {
	case p.tok.is("."):
		p.next()
		s.axis = self
		return s
	case p.tok.is(".."):
		p.next()
		s.axis = parent
		return s
	case p.tok.is("@"):
		p.next()
		s.axis = attribute
	case p.tok.kind == axisName:
		s.axis = axes[p.tok.text]
		p.next()
	}
	full := p.tok.text
	switch p.tok.kind {
	case nameTest:
		p.next()
		s.test, s.name = named, full
	case nodeType:
		p.next()
		p.want("(")
		switch full {
		case "text":
			s.test = anyText
		case "comment":
			s.test = anyComment
		case "processing-instruction":
			s.test = anyInstruction
			if p.tok.kind == literalText {
				s.name = strings.TrimSpace(p.tok.text)
				p.next()
			}
		}
		p.want(")")
	default:
		p.fail()
	}
	s.preds = p.predicates()
	if prefix, local, ok := strings.Cut(s.name, ":"); ok && s.test == named {
		s.name, s.prefix = local, len(p.names)
		p.names = append(p.names, prefix)
	}
	return s
}

func (p *parser) predicates() (out []expr) {
	for p.tok.is("[") {
		p.next()
		out = append(out, p.or())
		p.want("]")
	}
	return out
}

func (p *parser) primary() expr {
	t := p.tok
	switch {
	case t.kind == variableName:
		p.next()
		return variable(t.text)
	case t.kind == literalText:
		p.next()
		return literal(t.text)
	case t.kind == numberText:
		p.next()
		f, err := strconv.ParseFloat(t.text, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			f = 0
		}
		return number(f)
	case t.is("("):
		p.next()
		e := p.or()
		p.want(")")
		return e
	case t.kind == functionName:
		p.next()
		p.want("(")
		var args []expr
		if !p.tok.is(")") {
			for {
				args = append(args, p.or())
				if !p.tok.is(",") {
					break
				}
				p.next()
			}
		}
		p.want(")")
		if n, ok := functions[t.text]; !ok || len(args) < n[0] || len(args) > n[1] {
			p.fail()
		}
		return call{t.text, args}
	}
	p.fail()
	return nil
}
