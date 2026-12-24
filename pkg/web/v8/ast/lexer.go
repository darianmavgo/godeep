package ast

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/v8/value"
)

// SyntaxError is an error in the source, found before any of it runs.
type SyntaxError struct {
	Msg  string
	Line int
	Col  int
	File string // the script's name, if the parser's caller has filled it in
	// Kind is the error's constructor when it is not SyntaxError.
	Kind string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Lexer tokenizes ECMAScript source code. The parser decides whether a slash
// starts a regular expression and whether a brace continues a template, by
// asking for the token again (RegExp, TemplateRest).
type Lexer struct {
	src  string
	pos  int
	html bool // <!-- and --> are comments
	bad  int  // where the last invalid escape sequence is wrong
}

// NewLexer creates a lexer for src.
func NewLexer(src string) *Lexer {
	l := &Lexer{src: src, html: true}
	if strings.HasPrefix(src, "#!") {
		l.pos = 2
		l.lineComment()
	}
	return l
}

func (l *Lexer) fail(pos int, msg string) {
	at := min(pos, len(l.src))
	line, start := 1, 0
	for i := LineEnd(l.src[:at], 0); i > 0; i = LineEnd(l.src[:at], i) {
		line, start = line+1, i
	}
	panic(&SyntaxError{Msg: msg, Line: line, Col: 1 + value.UTF16Len(l.src[start:at])})
}

// LineEnd returns where the line after the one that s[from:] is in begins, or
// -1. U+2028 and U+2029 end lines as well.
func LineEnd(s string, from int) int {
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '\n':
			return i + 1
		case '\r':
			if i+1 >= len(s) || s[i+1] != '\n' {
				return i + 1
			}
		case 0xE2:
			if i+2 < len(s) && s[i+1] == 0x80 && s[i+2]|1 == 0xA9 {
				return i + 3
			}
		}
	}
	return -1
}

func (l *Lexer) lineComment() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\n' || c == '\r' || (c == 0xE2 && l.isLS(l.pos)) {
			return
		}
		l.pos++
	}
}

// isLS reports whether U+2028 or U+2029 is at i.
func (l *Lexer) isLS(i int) bool {
	return i+2 < len(l.src) && l.src[i] == 0xE2 && l.src[i+1] == 0x80 && (l.src[i+2] == 0xA8 || l.src[i+2] == 0xA9)
}

// skip skips white space and comments and reports whether it crossed a line end.
func (l *Lexer) skip() (nl bool) {
	atStart := l.pos == 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\v' || c == '\f':
			l.pos++
		case c == '\n' || c == '\r':
			l.pos++
			nl = true
		case c == '/' && strings.HasPrefix(l.src[l.pos:], "//"):
			l.lineComment()
		case c == '/' && strings.HasPrefix(l.src[l.pos:], "/*"):
			end := strings.Index(l.src[l.pos+2:], "*/")
			if end < 0 {
				l.fail(l.pos, "Invalid or unexpected token")
			}
			c := l.src[l.pos : l.pos+2+end]
			if strings.ContainsAny(c, "\n\r") || strings.Contains(c, "\u2028") || strings.Contains(c, "\u2029") {
				nl = true
			}
			l.pos += end + 4
		case l.html && c == '<' && strings.HasPrefix(l.src[l.pos:], "<!--"):
			l.lineComment()
		case l.html && c == '-' && (nl || atStart) && strings.HasPrefix(l.src[l.pos:], "-->"):
			l.lineComment()
		case c >= utf8.RuneSelf:
			r, n := utf8.DecodeRuneInString(l.src[l.pos:])
			if !value.IsSpace(r) {
				return nl
			}
			if r == 0x2028 || r == 0x2029 {
				nl = true
			}
			l.pos += n
		default:
			return nl
		}
	}
	return nl
}

var puncts = []struct {
	s string
	k TokenKind
}{
	{">>>=", TokUShrAssign}, {"...", TokSpread}, {"===", TokStrictEq}, {"!==", TokStrictNeq}, {"**=", TokStarStarAssign},
	{"<<=", TokShlAssign}, {">>=", TokShrAssign}, {">>>", TokUShr}, {"&&=", TokLogAndAssign}, {"||=", TokLogOrAssign}, {"??=", TokNullishAssign},
	{"=>", TokArrow}, {"==", TokEq}, {"!=", TokNeq}, {"<=", TokLE}, {">=", TokGE}, {"&&", TokAnd}, {"||", TokOr}, {"??", TokNullish},
	{"++", TokInc}, {"--", TokDec}, {"+=", TokPlusAssign}, {"-=", TokMinusAssign}, {"*=", TokStarAssign}, {"/=", TokSlashAssign},
	{"%=", TokPctAssign}, {"&=", TokAndAssign}, {"|=", TokOrAssign}, {"^=", TokXorAssign}, {"<<", TokShl}, {">>", TokShr}, {"**", TokStarStar},
	{"?.", TokOptChain},
	{"(", TokLParen}, {")", TokRParen}, {"{", TokLBrace}, {"}", TokRBrace}, {"[", TokLBracket}, {"]", TokRBracket}, {".", TokDot},
	{",", TokComma}, {";", TokSemicolon}, {":", TokColon}, {"?", TokQuestion}, {"=", TokAssign}, {"+", TokPlus}, {"-", TokMinus},
	{"*", TokStar}, {"/", TokSlash}, {"%", TokPct}, {"&", TokBitAnd}, {"|", TokBitOr}, {"^", TokBitXor}, {"~", TokBitNot}, {"!", TokNot},
	{"<", TokLT}, {">", TokGT},
}

var punctStart = func() (t [256][2]int) {
	// Index range of puncts by first byte is not contiguous, so keep the first
	// and last candidates.
	for i := range t {
		t[i] = [2]int{len(puncts), -1}
	}
	for i, p := range puncts {
		c := p.s[0]
		t[c][0] = min(t[c][0], i)
		t[c][1] = max(t[c][1], i)
	}
	return
}()

// Next returns the next token.
func (l *Lexer) Next() Token {
	t := Token{NewlineBefore: l.skip(), Pos: l.pos}
	if l.pos >= len(l.src) {
		t.End = l.pos
		return t
	}
	c := l.src[l.pos]
	switch {
	case identStartAt(l.src, l.pos):
		name, ok := l.scanIdentName()
		if !ok {
			l.badName(t.Pos)
		}
		t.Kind, t.Lit = TokIdent, name
		t.Escaped = len(name) != l.pos-t.Pos
		if kw, ok := keywords[name]; ok {
			t.Kind = kw
		}
	case c == '#' && identStartAt(l.src, l.pos+1):
		l.pos++
		name, ok := l.scanIdentName()
		if !ok {
			l.badName(t.Pos)
		}
		t.Kind, t.Lit = TokPrivate, "#"+name
	case isDigit(c) || (c == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1])):
		l.number(&t)
	case c == '"' || c == '\'':
		l.str(&t, c)
	case c == '`':
		l.pos++
		l.template(&t, TokTemplate, TokTemplateHead)
	default:
		r := punctStart[c]
		for i := r[0]; i <= r[1]; i++ {
			p := &puncts[i]
			if p.s[0] == c && strings.HasPrefix(l.src[l.pos:], p.s) {
				if p.k == TokOptChain && l.pos+2 < len(l.src) && isDigit(l.src[l.pos+2]) {
					continue // a?.5:1
				}
				t.Kind, t.Lit = p.k, p.s
				l.pos += len(p.s)
				break
			}
		}
		if t.Kind == TokEOF {
			l.fail(l.pos, "Invalid or unexpected token")
		}
	}
	t.End = l.pos
	return t
}

// badName fails for the escape sequence at l.pos, past its \u, in the name at pos.
func (l *Lexer) badName(pos int) {
	if s := l.src[l.pos:]; strings.HasPrefix(s, "{") {
		i, v := 1, 0
		for i < len(s) && isHexDigit(s[i]) {
			if v = v<<4 | int(hexVal(s[i])); v > 0x10FFFF {
				l.fail(l.pos-2, "Undefined Unicode code-point")
			}
			i++
		}
		if i == 1 || i >= len(s) || s[i] != '}' {
			l.fail(l.pos+i, "Invalid Unicode escape sequence")
		}
	}
	l.fail(pos, "Invalid Unicode escape sequence")
}

// TemplateRest scans on from the } at t, which ends a template substitution.
func (l *Lexer) TemplateRest(t Token) Token {
	l.pos = t.Pos + 1
	l.template(&t, TokTemplateTail, TokTemplateMid)
	t.End = l.pos
	return t
}

func (l *Lexer) template(t *Token, end, more TokenKind) {
	start := l.pos
	var b []byte
	for {
		if l.pos >= len(l.src) {
			l.fail(l.pos, "Unexpected end of input")
		}
		c := l.src[l.pos]
		if c == '`' || (c == '$' && strings.HasPrefix(l.src[l.pos:], "${")) {
			t.Kind = more
			raw := l.src[start:l.pos]
			l.pos += 2
			if c == '`' {
				t.Kind = end
				l.pos--
			}
			t.Lit = string(b)
			t.Raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
			return
		}
		switch c {
		case '\\':
			var msg string
			l.bad = l.pos
			b, msg = l.escape(b, t, true)
			if msg != "" && t.BadEscape == "" {
				t.BadEscape, t.OctalPos = msg, l.bad
			}
		case '\r':
			b = append(b, '\n')
			l.pos++
			if l.pos < len(l.src) && l.src[l.pos] == '\n' {
				l.pos++
			}
		default:
			b = append(b, c)
			l.pos++
		}
	}
}

func (l *Lexer) str(t *Token, q byte) {
	t.Kind = TokString
	l.pos++
	start := l.pos
	for l.pos < len(l.src) && l.src[l.pos] != q && l.src[l.pos] != '\\' && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' {
		l.pos++
	}
	b := []byte(nil)
	if l.pos < len(l.src) && l.src[l.pos] == q {
		t.Lit = l.src[start:l.pos]
		l.pos++
		return
	}
	b = append(b, l.src[start:l.pos]...)
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' || l.src[l.pos] == '\r' {
			l.fail(t.Pos, "Invalid or unexpected token")
		}
		c := l.src[l.pos]
		if c == q {
			l.pos++
			t.Lit = string(b)
			return
		}
		if c != '\\' {
			b = append(b, c)
			l.pos++
			continue
		}
		var msg string
		pos := l.pos
		l.bad = pos
		if b, msg = l.escape(b, t, false); msg == "Invalid or unexpected token" {
			l.fail(t.Pos, msg)
		} else if msg != "" {
			l.fail(l.bad, msg)
		}
	}
}

// escape decodes the escape sequence at l.pos.
func (l *Lexer) escape(b []byte, t *Token, tpl bool) ([]byte, string) {
	t.Escaped = true
	l.pos++
	if l.pos >= len(l.src) {
		return b, "Invalid or unexpected token"
	}
	c := l.src[l.pos]
	l.pos++
	switch c {
	case 'n':
		return append(b, '\n'), ""
	case 'r':
		return append(b, '\r'), ""
	case 't':
		return append(b, '\t'), ""
	case 'b':
		return append(b, '\b'), ""
	case 'v':
		return append(b, '\v'), ""
	case 'f':
		return append(b, '\f'), ""
	case '\r':
		if l.pos < len(l.src) && l.src[l.pos] == '\n' {
			l.pos++
		}
		return b, ""
	case '\n':
		return b, ""
	case 'x':
		if v, ok := l.hex(2); ok {
			return value.AppendRune(b, v), ""
		}
		return b, "Invalid hexadecimal escape sequence"
	case 'u':
		if l.pos < len(l.src) && l.src[l.pos] == '{' {
			i := l.pos + 1
			v, n := rune(0), 0
			for i < len(l.src) && isHexDigit(l.src[i]) {
				v = v<<4 | rune(hexVal(l.src[i]))
				if v > 0x10FFFF {
					return b, "Undefined Unicode code-point"
				}
				i++
				n++
			}
			if n == 0 || i >= len(l.src) || l.src[i] != '}' {
				l.bad = i
				return b, "Invalid Unicode escape sequence"
			}
			l.pos = i + 1
			return value.AppendRune(b, v), ""
		}
		if v, ok := l.hex(4); ok {
			return value.AppendRune(b, v), ""
		}
		return b, "Invalid Unicode escape sequence"
	}
	if isDigit(c) {
		next := l.pos < len(l.src) && isDigit(l.src[l.pos])
		if c == '0' && !next {
			return append(b, 0), ""
		}
		if tpl {
			l.bad = l.pos - 1
			return b, "Octal escape sequences are not allowed in template strings."
		}
		if !t.Octal {
			t.OctalPos = l.pos - 1
		}
		t.Octal = true
		if c >= '8' {
			if !t.Octal89 && t.OctalPos == l.pos-1 {
				t.OctalPos-- // the backslash
			}
			t.Octal89 = true
			return append(b, c), ""
		}
		v := rune(c - '0')
		for n := 1; n < 3 && l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '7' && v*8+rune(l.src[l.pos]-'0') < 256; n++ {
			v = v*8 + rune(l.src[l.pos]-'0')
			l.pos++
		}
		return value.AppendRune(b, v), ""
	}
	if c == 0xE2 && l.isLS(l.pos-1) {
		l.pos += 2
		return b, ""
	}
	return append(b, c), ""
}

func hexVal(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

func (l *Lexer) hex(n int) (rune, bool) {
	if l.pos+n > len(l.src) {
		return 0, false
	}
	v := rune(0)
	for i := 0; i < n; i++ {
		c := l.src[l.pos+i]
		if !isHexDigit(c) {
			return 0, false
		}
		v = v<<4 | rune(hexVal(c))
	}
	l.pos += n
	return v, true
}

// digits consumes digits accepted by ok, with _ separators between them. start
// is where the number begins.
func (l *Lexer) digits(start int, ok func(byte) bool) int {
	n := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '_' {
			if n == 0 {
				l.fail(start, "Invalid or unexpected token")
			}
			l.pos++
			if l.pos < len(l.src) && l.src[l.pos] == '_' {
				l.fail(l.pos, "Only one underscore is allowed as numeric separator")
			}
			if l.pos >= len(l.src) || !ok(l.src[l.pos]) {
				l.fail(l.pos, "Numeric separators are not allowed at the end of numeric literals")
			}
			continue
		}
		if !ok(c) {
			break
		}
		l.pos++
		n++
	}
	return n
}

func (l *Lexer) number(t *Token) {
	t.Kind = TokNumber
	start := l.pos
	big := func() bool { return l.pos < len(l.src) && l.src[l.pos] == 'n' }
	done := func() {
		if l.pos < len(l.src) && (identStartAt(l.src, l.pos) || isDigit(l.src[l.pos])) {
			if t.Octal && l.src[l.pos] == '_' {
				start = l.pos
			}
			l.fail(start, "Invalid or unexpected token")
		}
	}
	if l.src[l.pos] == '0' && l.pos+1 < len(l.src) {
		ok := func(byte) bool { return false }
		base := 0
		switch c := l.src[l.pos+1]; {
		case c == 'x' || c == 'X':
			base, ok = 16, isHexDigit
		case c == 'o' || c == 'O':
			base, ok = 8, func(c byte) bool { return c >= '0' && c <= '7' }
		case c == 'b' || c == 'B':
			base, ok = 2, func(c byte) bool { return c == '0' || c == '1' }
		case isDigit(c):
			t.Octal = true
			base = 8
			for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
				if l.src[l.pos] >= '8' {
					base = 10
				}
				l.pos++
			}
			if base == 8 {
				t.Num = value.ParseIntPrefix(l.src[start:l.pos], 8)
				done()
				return
			}
		}
		if base != 0 && base != 10 {
			l.pos += 2
			if l.digits(start, ok) == 0 {
				l.fail(start, "Invalid or unexpected token")
			}
			lit := strings.ReplaceAll(l.src[start:l.pos], "_", "")
			if big() {
				t.Kind, t.Lit = TokBigInt, lit
				l.pos++
			} else {
				t.Num = value.StringToNumber(lit)
			}
			done()
			return
		}
		if l.pos == start && l.pos+1 < len(l.src) && l.src[l.pos+1] == '_' {
			l.fail(l.pos+1, "Numeric separator can not be used after leading 0.")
		}
	}
	if !t.Octal {
		l.digits(start, isDigit)
		if big() {
			t.Kind, t.Lit = TokBigInt, strings.ReplaceAll(l.src[start:l.pos], "_", "")
			l.pos++
			done()
			return
		}
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' {
		l.pos++
		if l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.digits(start, isDigit)
		}
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		l.pos++
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		if l.digits(start, isDigit) == 0 {
			l.fail(start, "Invalid or unexpected token")
		}
	}
	t.Num, _ = strconv.ParseFloat(strings.ReplaceAll(l.src[start:l.pos], "_", ""), 64)
	done()
}

// RegExp scans the regular expression literal that starts at token t.
func (l *Lexer) RegExp(t Token) Token {
	l.pos = t.Pos + 1
	start := l.pos
	class := false
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' || l.src[l.pos] == '\r' || l.isLS(l.pos) {
			l.fail(t.Pos, "Invalid regular expression: missing /")
		}
		c := l.src[l.pos]
		if c == '\\' {
			l.pos++
			if l.pos < len(l.src) && l.src[l.pos] != '\n' && l.src[l.pos] != '\r' && !l.isLS(l.pos) {
				l.pos++
			}
			continue
		}
		if c == '[' {
			class = true
		} else if c == ']' {
			class = false
		} else if c == '/' && !class {
			break
		}
		l.pos++
	}
	t.Kind, t.Lit = TokRegExp, l.src[start:l.pos]
	l.pos++
	start = l.pos
	for l.pos < len(l.src) && (identPartAt(l.src, l.pos) || l.src[l.pos] == '\\') {
		if l.src[l.pos] == '\\' {
			l.fail(t.Pos, "Invalid regular expression flags")
		}
		_, n := utf8.DecodeRuneInString(l.src[l.pos:])
		l.pos += n
	}
	t.Flags = l.src[start:l.pos]
	t.End = l.pos
	return t
}

func isIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$'
}

func isIdentPart(ch byte) bool { return isIdentStart(ch) || isDigit(ch) }

func isDigit(ch byte) bool { return ch >= '0' && ch <= '9' }

func isHexDigit(ch byte) bool {
	return isDigit(ch) || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
}
