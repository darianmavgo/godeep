package ast

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Lexer tokenizes ECMAScript source code.
type Lexer struct {
	src  string
	pos  int
	line int
}

// NewLexer creates a lexer for src.
func NewLexer(src string) *Lexer {
	return &Lexer{src: src, line: 1}
}

// Next returns the next token from the input stream.
func (l *Lexer) Next() Token {
	nlBefore := l.skipSpaceAndComments()
	if l.pos >= len(l.src) {
		return Token{Kind: TokEOF, Pos: l.pos, Line: l.line, NewlineBefore: nlBefore}
	}
	start := l.pos
	line := l.line
	ch := l.src[l.pos]

	if isIdentStart(ch) {
		for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
			l.pos++
		}
		lit := l.src[start:l.pos]
		if kw, ok := keywords[lit]; ok {
			return Token{Kind: kw, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
		}
		return Token{Kind: TokIdent, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
	}

	if isDigit(ch) || (ch == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1])) {
		lit := l.scanNumber()
		return Token{Kind: TokNumber, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
	}

	if ch == '"' || ch == '\'' {
		lit, ok := l.scanString(ch)
		if !ok {
			return Token{Kind: TokIllegal, Lit: "unterminated string", Pos: start, Line: line, NewlineBefore: nlBefore}
		}
		return Token{Kind: TokString, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
	}

	if ch == '`' {
		lit, ok := l.scanTemplate()
		if !ok {
			return Token{Kind: TokIllegal, Lit: "unterminated template", Pos: start, Line: line, NewlineBefore: nlBefore}
		}
		return Token{Kind: TokTemplate, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
	}

	l.pos++
	tok := func(k TokenKind, lit string) Token {
		return Token{Kind: k, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore}
	}

	switch ch {
	case '(':
		return tok(TokLParen, "(")
	case ')':
		return tok(TokRParen, ")")
	case '{':
		return tok(TokLBrace, "{")
	case '}':
		return tok(TokRBrace, "}")
	case '[':
		return tok(TokLBracket, "[")
	case ']':
		return tok(TokRBracket, "]")
	case ',':
		return tok(TokComma, ",")
	case ';':
		return tok(TokSemicolon, ";")
	case ':':
		return tok(TokColon, ":")
	case '~':
		return tok(TokBitNot, "~")
	case '.':
		if l.match("..") {
			return tok(TokSpread, "...")
		}
		return tok(TokDot, ".")
	case '?':
		if l.match(".") {
			return tok(TokOptChain, "?.")
		}
		if l.match("?") {
			return tok(TokNullish, "??")
		}
		return tok(TokQuestion, "?")
	case '+':
		if l.match("+") {
			return tok(TokInc, "++")
		}
		if l.match("=") {
			return tok(TokPlusAssign, "+=")
		}
		return tok(TokPlus, "+")
	case '-':
		if l.match("-") {
			return tok(TokDec, "--")
		}
		if l.match("=") {
			return tok(TokMinusAssign, "-=")
		}
		return tok(TokMinus, "-")
	case '*':
		if l.match("*") {
			return tok(TokStarStar, "**")
		}
		if l.match("=") {
			return tok(TokStarAssign, "*=")
		}
		return tok(TokStar, "*")
	case '/':
		if l.match("=") {
			return tok(TokSlashAssign, "/=")
		}
		return tok(TokSlash, "/")
	case '%':
		if l.match("=") {
			return tok(TokPctAssign, "%=")
		}
		return tok(TokPct, "%")
	case '&':
		if l.match("&") {
			return tok(TokAnd, "&&")
		}
		if l.match("=") {
			return tok(TokAndAssign, "&=")
		}
		return tok(TokBitAnd, "&")
	case '|':
		if l.match("|") {
			return tok(TokOr, "||")
		}
		if l.match("=") {
			return tok(TokOrAssign, "|=")
		}
		return tok(TokBitOr, "|")
	case '^':
		if l.match("=") {
			return tok(TokXorAssign, "^=")
		}
		return tok(TokBitXor, "^")
	case '!':
		if l.match("==") {
			return tok(TokStrictNeq, "!==")
		}
		if l.match("=") {
			return tok(TokNeq, "!=")
		}
		return tok(TokNot, "!")
	case '=':
		if l.match("==") {
			return tok(TokStrictEq, "===")
		}
		if l.match("=") {
			return tok(TokEq, "==")
		}
		if l.match(">") {
			return tok(TokArrow, "=>")
		}
		return tok(TokAssign, "=")
	case '<':
		if l.match("<=") {
			return tok(TokShlAssign, "<<=")
		}
		if l.match("<") {
			return tok(TokShl, "<<")
		}
		if l.match("=") {
			return tok(TokLE, "<=")
		}
		return tok(TokLT, "<")
	case '>':
		if l.match(">>=") {
			return tok(TokUShrAssign, ">>>=")
		}
		if l.match(">>") {
			return tok(TokUShr, ">>>")
		}
		if l.match(">=") {
			return tok(TokShrAssign, ">>=")
		}
		if l.match(">") {
			return tok(TokShr, ">>")
		}
		if l.match("=") {
			return tok(TokGE, ">=")
		}
		return tok(TokGT, ">")
	}
	return tok(TokIllegal, string(ch))
}

func (l *Lexer) match(s string) bool {
	if strings.HasPrefix(l.src[l.pos:], s) {
		l.pos += len(s)
		return true
	}
	return false
}

func (l *Lexer) skipSpaceAndComments() bool {
	nl := false
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		switch ch {
		case ' ', '\t', '\r', '\f', '\v':
			l.pos++
		case '\n':
			l.pos++
			l.line++
			nl = true
		case '/':
			if l.pos+1 < len(l.src) && l.src[l.pos+1] == '/' {
				l.pos += 2
				for l.pos < len(l.src) && l.src[l.pos] != '\n' {
					l.pos++
				}
			} else if l.pos+1 < len(l.src) && l.src[l.pos+1] == '*' {
				l.pos += 2
				for l.pos+1 < len(l.src) && !(l.src[l.pos] == '*' && l.src[l.pos+1] == '/') {
					if l.src[l.pos] == '\n' {
						l.line++
						nl = true
					}
					l.pos++
				}
				if l.pos+1 < len(l.src) {
					l.pos += 2
				}
			} else {
				return nl
			}
		default:
			return nl
		}
	}
	return nl
}

func (l *Lexer) scanNumber() string {
	start := l.pos
	if l.src[l.pos] == '0' && l.pos+1 < len(l.src) {
		next := l.src[l.pos+1]
		if next == 'x' || next == 'X' {
			l.pos += 2
			for l.pos < len(l.src) && (isHexDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
				l.pos++
			}
			return strings.ReplaceAll(l.src[start:l.pos], "_", "")
		}
		if next == 'b' || next == 'B' {
			l.pos += 2
			for l.pos < len(l.src) && (l.src[l.pos] == '0' || l.src[l.pos] == '1' || l.src[l.pos] == '_') {
				l.pos++
			}
			return strings.ReplaceAll(l.src[start:l.pos], "_", "")
		}
		if next == 'o' || next == 'O' {
			l.pos += 2
			for l.pos < len(l.src) && ((l.src[l.pos] >= '0' && l.src[l.pos] <= '7') || l.src[l.pos] == '_') {
				l.pos++
			}
			return strings.ReplaceAll(l.src[start:l.pos], "_", "")
		}
	}
	for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
		l.pos++
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' {
		l.pos++
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.pos++
		}
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		l.pos++
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.pos++
		}
	}
	return strings.ReplaceAll(l.src[start:l.pos], "_", "")
}

func (l *Lexer) scanString(quote byte) (string, bool) {
	l.pos++ // skip opening quote
	var b strings.Builder
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == quote {
			l.pos++
			return b.String(), true
		}
		if ch == '\\' && l.pos+1 < len(l.src) {
			l.pos++
			esc := l.src[l.pos]
			l.pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\':
				b.WriteByte('\\')
			case '\'':
				b.WriteByte('\'')
			case '"':
				b.WriteByte('"')
			case '0':
				b.WriteByte(0)
			case 'x':
				if l.pos+2 <= len(l.src) {
					if v, err := strconv.ParseUint(l.src[l.pos:l.pos+2], 16, 8); err == nil {
						b.WriteByte(byte(v))
						l.pos += 2
					}
				}
			case 'u':
				if l.pos+4 <= len(l.src) {
					if v, err := strconv.ParseUint(l.src[l.pos:l.pos+4], 16, 32); err == nil {
						var buf [4]byte
						n := utf8.EncodeRune(buf[:], rune(v))
						b.Write(buf[:n])
						l.pos += 4
					}
				}
			default:
				b.WriteByte(esc)
			}
			continue
		}
		if ch == '\n' {
			l.line++
		}
		b.WriteByte(ch)
		l.pos++
	}
	return "", false
}

func (l *Lexer) scanTemplate() (string, bool) {
	l.pos++ // skip opening `
	var b strings.Builder
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '`' {
			l.pos++
			return b.String(), true
		}
		if ch == '\\' && l.pos+1 < len(l.src) {
			l.pos++
			esc := l.src[l.pos]
			l.pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '`', '\\', '$':
				b.WriteByte(esc)
			default:
				b.WriteByte(esc)
			}
			continue
		}
		if ch == '\n' {
			l.line++
		}
		b.WriteByte(ch)
		l.pos++
	}
	return "", false
}

func isIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$'
}

func isIdentPart(ch byte) bool {
	return isIdentStart(ch) || isDigit(ch)
}

func isDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func isHexDigit(ch byte) bool {
	return isDigit(ch) || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
}
