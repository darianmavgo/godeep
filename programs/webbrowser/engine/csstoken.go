package engine

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// tokKind is a CSS Syntax Level 3 token type.
type tokKind uint8

const (
	tEOF tokKind = iota
	tIdent
	tFunction
	tAtKeyword
	tHash
	tString
	tBadString
	tURL
	tBadURL
	tDelim
	tNumber
	tPercentage
	tDimension
	tWhitespace
	tCDO
	tCDC
	tColon
	tSemicolon
	tComma
	tLBracket
	tRBracket
	tLParen
	tRParen
	tLBrace
	tRBrace
)

// token is one CSS token. Value holds the ident/function/at/hash/string/url
// text or the delimiter; Num and Unit the numeric parts.
type token struct {
	Kind    tokKind
	Value   string
	Num     float64
	IsInt   bool
	Unit    string // lower-cased dimension unit
	HashID  bool   // hash token whose value is a valid identifier
	numText string
}

func (t token) is(k tokKind) bool { return t.Kind == k }

// isDelim reports whether t is the delimiter c.
func (t token) isDelim(c string) bool { return t.Kind == tDelim && t.Value == c }

// isIdent reports whether t is the identifier s (ASCII case-insensitive).
func (t token) isIdent(s string) bool { return t.Kind == tIdent && strings.EqualFold(t.Value, s) }

type tokenizer struct {
	s   []rune
	pos int
}

// tokenize splits CSS source into tokens per CSS Syntax 3 §4.
func tokenize(src string) []token {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	src = strings.ReplaceAll(src, "\f", "\n")
	src = strings.ReplaceAll(src, "\x00", "�")
	tz := &tokenizer{s: []rune(src)}
	var out []token
	for {
		t := tz.next()
		if t.Kind == tEOF {
			return out
		}
		out = append(out, t)
	}
}

func (z *tokenizer) peek(n int) rune {
	if z.pos+n < len(z.s) {
		return z.s[z.pos+n]
	}
	return -1
}

func isNameStart(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r >= 0x80
}

func isName(r rune) bool { return isNameStart(r) || r >= '0' && r <= '9' || r == '-' }

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isHex(r rune) bool { return isDigit(r) || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' }

func isWS(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }

func validEscape(a, b rune) bool { return a == '\\' && b != '\n' && b != -1 }

func (z *tokenizer) startsIdent(a, b, c rune) bool {
	switch {
	case a == '-':
		return isNameStart(b) || b == '-' || validEscape(b, c)
	case isNameStart(a):
		return true
	case a == '\\':
		return validEscape(a, b)
	}
	return false
}

func startsNumber(a, b, c rune) bool {
	switch {
	case a == '+' || a == '-':
		return isDigit(b) || b == '.' && isDigit(c)
	case a == '.':
		return isDigit(b)
	}
	return isDigit(a)
}

func (z *tokenizer) next() token {
	// Comments.
	for z.peek(0) == '/' && z.peek(1) == '*' {
		z.pos += 2
		for z.pos < len(z.s) && !(z.peek(0) == '*' && z.peek(1) == '/') {
			z.pos++
		}
		z.pos = min(z.pos+2, len(z.s))
	}
	if z.pos >= len(z.s) {
		return token{Kind: tEOF}
	}
	c := z.s[z.pos]
	switch {
	case isWS(c):
		for z.pos < len(z.s) && isWS(z.s[z.pos]) {
			z.pos++
		}
		return token{Kind: tWhitespace, Value: " "}
	case c == '"' || c == '\'':
		z.pos++
		return z.string(c)
	case c == '#':
		if isName(z.peek(1)) || validEscape(z.peek(1), z.peek(2)) {
			z.pos++
			id := z.startsIdent(z.peek(0), z.peek(1), z.peek(2))
			return token{Kind: tHash, Value: z.name(), HashID: id}
		}
	case c == '(':
		z.pos++
		return token{Kind: tLParen}
	case c == ')':
		z.pos++
		return token{Kind: tRParen}
	case c == '+' || c == '.':
		if startsNumber(c, z.peek(1), z.peek(2)) {
			return z.numeric()
		}
	case c == ',':
		z.pos++
		return token{Kind: tComma}
	case c == '-':
		if startsNumber(c, z.peek(1), z.peek(2)) {
			return z.numeric()
		}
		if z.peek(1) == '-' && z.peek(2) == '>' {
			z.pos += 3
			return token{Kind: tCDC}
		}
		if z.startsIdent(c, z.peek(1), z.peek(2)) {
			return z.identLike()
		}
	case c == ':':
		z.pos++
		return token{Kind: tColon}
	case c == ';':
		z.pos++
		return token{Kind: tSemicolon}
	case c == '<':
		if z.peek(1) == '!' && z.peek(2) == '-' && z.peek(3) == '-' {
			z.pos += 4
			return token{Kind: tCDO}
		}
	case c == '@':
		if z.startsIdent(z.peek(1), z.peek(2), z.peek(3)) {
			z.pos++
			return token{Kind: tAtKeyword, Value: z.name()}
		}
	case c == '[':
		z.pos++
		return token{Kind: tLBracket}
	case c == '\\':
		if validEscape(c, z.peek(1)) {
			return z.identLike()
		}
	case c == ']':
		z.pos++
		return token{Kind: tRBracket}
	case c == '{':
		z.pos++
		return token{Kind: tLBrace}
	case c == '}':
		z.pos++
		return token{Kind: tRBrace}
	case isDigit(c):
		return z.numeric()
	case isNameStart(c):
		return z.identLike()
	}
	z.pos++
	return token{Kind: tDelim, Value: string(c)}
}

func (z *tokenizer) escape() rune {
	// z.pos is just after the backslash.
	if z.pos >= len(z.s) {
		return 0xFFFD
	}
	c := z.s[z.pos]
	if isHex(c) {
		n := 0
		var v rune
		for n < 6 && z.pos < len(z.s) && isHex(z.s[z.pos]) {
			d, _ := strconv.ParseUint(string(z.s[z.pos]), 16, 8)
			v = v*16 + rune(d)
			z.pos++
			n++
		}
		if z.pos < len(z.s) && isWS(z.s[z.pos]) {
			z.pos++
		}
		if v == 0 || v > 0x10FFFF || v >= 0xD800 && v <= 0xDFFF {
			return 0xFFFD
		}
		return v
	}
	z.pos++
	return c
}

func (z *tokenizer) name() string {
	var b strings.Builder
	for z.pos < len(z.s) {
		c := z.s[z.pos]
		switch {
		case isName(c):
			b.WriteRune(c)
			z.pos++
		case validEscape(c, z.peek(1)):
			z.pos++
			b.WriteRune(z.escape())
		default:
			return b.String()
		}
	}
	return b.String()
}

func (z *tokenizer) string(q rune) token {
	var b strings.Builder
	for z.pos < len(z.s) {
		c := z.s[z.pos]
		switch {
		case c == q:
			z.pos++
			return token{Kind: tString, Value: b.String()}
		case c == '\n':
			return token{Kind: tBadString}
		case c == '\\':
			if z.peek(1) == -1 {
				z.pos++
				continue
			}
			if z.peek(1) == '\n' {
				z.pos += 2
				continue
			}
			z.pos++
			b.WriteRune(z.escape())
		default:
			b.WriteRune(c)
			z.pos++
		}
	}
	return token{Kind: tString, Value: b.String()}
}

func (z *tokenizer) numeric() token {
	start := z.pos
	isInt := true
	if c := z.peek(0); c == '+' || c == '-' {
		z.pos++
	}
	for isDigit(z.peek(0)) {
		z.pos++
	}
	if z.peek(0) == '.' && isDigit(z.peek(1)) {
		isInt = false
		z.pos++
		for isDigit(z.peek(0)) {
			z.pos++
		}
	}
	if c := z.peek(0); (c == 'e' || c == 'E') && (isDigit(z.peek(1)) || (z.peek(1) == '+' || z.peek(1) == '-') && isDigit(z.peek(2))) {
		isInt = false
		z.pos += 2
		for isDigit(z.peek(0)) {
			z.pos++
		}
	}
	text := string(z.s[start:z.pos])
	v, _ := strconv.ParseFloat(text, 64)
	if z.startsIdent(z.peek(0), z.peek(1), z.peek(2)) {
		u := z.name()
		return token{Kind: tDimension, Num: v, IsInt: isInt, Unit: strings.ToLower(u), Value: u, numText: text}
	}
	if z.peek(0) == '%' {
		z.pos++
		return token{Kind: tPercentage, Num: v, numText: text}
	}
	return token{Kind: tNumber, Num: v, IsInt: isInt, numText: text}
}

func (z *tokenizer) identLike() token {
	n := z.name()
	if z.peek(0) == '(' {
		z.pos++
		if strings.EqualFold(n, "url") {
			// url( with optional whitespace then a quote is a function.
			p := z.pos
			for isWS(z.peek(0)) {
				z.pos++
			}
			if c := z.peek(0); c == '"' || c == '\'' {
				z.pos = p
				return token{Kind: tFunction, Value: n}
			}
			return z.url()
		}
		return token{Kind: tFunction, Value: n}
	}
	return token{Kind: tIdent, Value: n}
}

func (z *tokenizer) url() token {
	var b strings.Builder
	for isWS(z.peek(0)) {
		z.pos++
	}
	for z.pos < len(z.s) {
		c := z.s[z.pos]
		switch {
		case c == ')':
			z.pos++
			return token{Kind: tURL, Value: b.String()}
		case isWS(c):
			for isWS(z.peek(0)) {
				z.pos++
			}
			if z.peek(0) == ')' || z.peek(0) == -1 {
				z.pos = min(z.pos+1, len(z.s))
				return token{Kind: tURL, Value: b.String()}
			}
			z.badURL()
			return token{Kind: tBadURL}
		case c == '"' || c == '\'' || c == '(' || c < 0x20 && c != '\t' || c == 0x7f:
			z.badURL()
			return token{Kind: tBadURL}
		case c == '\\':
			if validEscape(c, z.peek(1)) {
				z.pos++
				b.WriteRune(z.escape())
				continue
			}
			z.badURL()
			return token{Kind: tBadURL}
		default:
			b.WriteRune(c)
			z.pos++
		}
	}
	return token{Kind: tURL, Value: b.String()}
}

func (z *tokenizer) badURL() {
	for z.pos < len(z.s) {
		c := z.s[z.pos]
		if c == ')' {
			z.pos++
			return
		}
		if validEscape(c, z.peek(1)) {
			z.pos++
			z.escape()
			continue
		}
		z.pos++
	}
}

// --- Component values and rules (CSS Syntax 3 §5) ---

// cv is a component value: a preserved token, a function or a simple block.
type cv struct {
	token
	Block    bool // simple block; token.Kind is the opening bracket
	Children []cv // function arguments or block contents
}

func (c cv) isFunc(name string) bool {
	return c.Kind == tFunction && !c.Block && strings.EqualFold(c.Value, name)
}

type rule struct {
	At      string // at-keyword name for at-rules ("" for qualified rules)
	Prelude []cv
	Block   []cv // nil for at-rules without a block
	HasBody bool
}

type declaration struct {
	Name      string
	Value     []cv
	Important bool
}

type parser struct {
	toks []token
	pos  int
}

func (p *parser) peek() token {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return token{Kind: tEOF}
}

func (p *parser) consume() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func mirror(k tokKind) tokKind {
	switch k {
	case tLBrace:
		return tRBrace
	case tLBracket:
		return tRBracket
	}
	return tRParen
}

func (p *parser) componentValue() cv {
	t := p.consume()
	switch t.Kind {
	case tLBrace, tLBracket, tLParen:
		return cv{token: t, Block: true, Children: p.blockContents(mirror(t.Kind))}
	case tFunction:
		return cv{token: t, Children: p.blockContents(tRParen)}
	}
	return cv{token: t}
}

func (p *parser) blockContents(end tokKind) []cv {
	var out []cv
	for {
		t := p.peek()
		if t.Kind == tEOF {
			return out
		}
		if t.Kind == end {
			p.consume()
			return out
		}
		out = append(out, p.componentValue())
	}
}

// parseDeclarations parses a declaration list (the contents of a style
// block or a style attribute). Invalid declarations are dropped.
func parseDeclarations(vals []cv) []declaration {
	var out []declaration
	i := 0
	for i < len(vals) {
		v := vals[i]
		switch {
		case v.Kind == tWhitespace && !v.Block, v.Kind == tSemicolon && !v.Block:
			i++
		case v.Kind == tAtKeyword && !v.Block:
			// Nested at-rule: skip to the end of its block or semicolon.
			for i < len(vals) && !(vals[i].Kind == tSemicolon && !vals[i].Block) && !(vals[i].Block && vals[i].Kind == tLBrace) {
				i++
			}
			i++
		case v.Kind == tIdent && !v.Block:
			j := i
			for j < len(vals) && !(vals[j].Kind == tSemicolon && !vals[j].Block) {
				j++
			}
			if d, ok := declarationFrom(vals[i:j]); ok {
				out = append(out, d)
			}
			i = j
		default:
			// Parse error: skip to the next semicolon.
			for i < len(vals) && !(vals[i].Kind == tSemicolon && !vals[i].Block) {
				i++
			}
		}
	}
	return out
}

func declarationFrom(vals []cv) (declaration, bool) {
	d := declaration{Name: strings.ToLower(vals[0].Value)}
	i := 1
	for i < len(vals) && vals[i].Kind == tWhitespace && !vals[i].Block {
		i++
	}
	if i >= len(vals) || vals[i].Kind != tColon || vals[i].Block {
		return d, false
	}
	i++
	val := trimWS(vals[i:])
	// !important
	n := len(val)
	if n >= 2 {
		last := val[n-1]
		k := n - 2
		for k >= 0 && val[k].Kind == tWhitespace && !val[k].Block {
			k--
		}
		if k >= 0 && last.isIdent("important") && !last.Block && val[k].isDelim("!") && !val[k].Block {
			d.Important = true
			val = trimWS(val[:k])
		}
	}
	d.Value = val
	return d, true
}

func trimWS(v []cv) []cv {
	for len(v) > 0 && v[0].Kind == tWhitespace && !v[0].Block {
		v = v[1:]
	}
	for len(v) > 0 && v[len(v)-1].Kind == tWhitespace && !v[len(v)-1].Block {
		v = v[:len(v)-1]
	}
	return v
}

// parseComponentValues parses source into a flat list of component values.
func parseComponentValues(src string) []cv {
	p := &parser{toks: tokenize(src)}
	var out []cv
	for p.peek().Kind != tEOF {
		out = append(out, p.componentValue())
	}
	return out
}

// cvString serializes component values back to CSS-ish text (used for
// debugging and for values such as font-family names).
func cvString(vals []cv) string {
	var b strings.Builder
	for _, v := range vals {
		writeCV(&b, v)
	}
	return b.String()
}

func writeCV(b *strings.Builder, v cv) {
	if v.Block {
		open, closeS := "(", ")"
		switch v.Kind {
		case tLBrace:
			open, closeS = "{", "}"
		case tLBracket:
			open, closeS = "[", "]"
		}
		b.WriteString(open)
		for _, c := range v.Children {
			writeCV(b, c)
		}
		b.WriteString(closeS)
		return
	}
	switch v.Kind {
	case tFunction:
		b.WriteString(v.Value + "(")
		for _, c := range v.Children {
			writeCV(b, c)
		}
		b.WriteString(")")
	case tIdent:
		b.WriteString(v.Value)
	case tAtKeyword:
		b.WriteString("@" + v.Value)
	case tHash:
		b.WriteString("#" + v.Value)
	case tString:
		b.WriteString(strconv.Quote(v.Value))
	case tURL:
		b.WriteString("url(" + v.Value + ")")
	case tDelim:
		b.WriteString(v.Value)
	case tNumber:
		b.WriteString(v.numText)
	case tPercentage:
		b.WriteString(v.numText + "%")
	case tDimension:
		b.WriteString(v.numText + v.Value)
	case tWhitespace:
		b.WriteString(" ")
	case tColon:
		b.WriteString(":")
	case tSemicolon:
		b.WriteString(";")
	case tComma:
		b.WriteString(",")
	case tCDO:
		b.WriteString("<!--")
	case tCDC:
		b.WriteString("-->")
	}
}

var _ = utf8.RuneError
