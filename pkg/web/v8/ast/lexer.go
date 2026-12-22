package ast

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Lexer tokenizes ECMAScript source code.
type Lexer struct {
	src           string
	pos           int
	line          int
	canStartRegex bool
	tplBraces     []int
}

// NewLexer creates a lexer for src.
func NewLexer(src string) *Lexer {
	pos := 0
	if strings.HasPrefix(src, "#!") {
		if nl := strings.IndexByte(src, '\n'); nl >= 0 {
			pos = nl
		} else {
			pos = len(src)
		}
	}
	return &Lexer{src: src, pos: pos, line: 1, canStartRegex: true}
}

func (l *Lexer) finish(t Token) Token {
	t.End = l.pos
	switch t.Kind {
	case TokIdent, TokNumber, TokBigInt, TokString, TokTemplate, TokTemplateTail, TokRegExp,
		TokRParen, TokRBracket, TokRBrace, TokInc, TokDec,
		TokThis, TokTrue, TokFalse, TokNull, TokSuper:
		l.canStartRegex = false
	default:
		l.canStartRegex = true
	}
	return t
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

	if ch == '#' && identStartAt(l.src, l.pos+1) {
		l.pos++
		name, ok := l.scanIdentName()
		if !ok {
			return l.finish(Token{Kind: TokIllegal, Lit: "invalid identifier escape", Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: TokIdent, Lit: "#" + name, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	if identStartAt(l.src, l.pos) {
		escaped := hasIdentEscape(l.src, l.pos)
		lit, ok := l.scanIdentName()
		if !ok {
			return l.finish(Token{Kind: TokIllegal, Lit: "invalid identifier escape", Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		if kw, ok := keywords[lit]; ok && !escaped {
			return l.finish(Token{Kind: kw, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: TokIdent, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	if isDigit(ch) || (ch == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1])) {
		lit, isBig := l.scanNumber()
		if isBig {
			if strings.ContainsAny(lit, ".eE") {
				return l.finish(Token{Kind: TokIllegal, Lit: "invalid BigInt literal", Pos: start, Line: line, NewlineBefore: nlBefore})
			}
			return l.finish(Token{Kind: TokBigInt, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: TokNumber, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	if ch == '"' || ch == '\'' {
		lit, ok := l.scanString(ch)
		if !ok {
			return l.finish(Token{Kind: TokIllegal, Lit: "unterminated string", Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: TokString, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	if ch == '`' {
		l.pos++ // skip opening `
		kind, lit, ok := l.scanTemplatePart(true)
		if !ok {
			return l.finish(Token{Kind: TokIllegal, Lit: "unterminated template", Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: kind, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	if ch == '/' && l.canStartRegex {
		pat, flags, ok := l.scanRegExp()
		if !ok {
			return l.finish(Token{Kind: TokIllegal, Lit: "unterminated regexp", Pos: start, Line: line, NewlineBefore: nlBefore})
		}
		return l.finish(Token{Kind: TokRegExp, Lit: pat, Flags: flags, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	l.pos++
	tok := func(k TokenKind, lit string) Token {
		return l.finish(Token{Kind: k, Lit: lit, Pos: start, Line: line, NewlineBefore: nlBefore})
	}

	switch ch {
	case '(':
		return tok(TokLParen, "(")
	case ')':
		return tok(TokRParen, ")")
	case '{':
		if len(l.tplBraces) > 0 {
			l.tplBraces[len(l.tplBraces)-1]++
		}
		return tok(TokLBrace, "{")
	case '}':
		if len(l.tplBraces) > 0 {
			top := len(l.tplBraces) - 1
			if l.tplBraces[top] == 0 {
				l.tplBraces = l.tplBraces[:top]
				kind, lit, ok := l.scanTemplatePart(false)
				if !ok {
					return tok(TokIllegal, "unterminated template")
				}
				return tok(kind, lit)
			}
			l.tplBraces[top]--
		}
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
		if l.match("?=") {
			return tok(TokNullishAssign, "??=")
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
		if l.match("&=") {
			return tok(TokLogAndAssign, "&&=")
		}
		if l.match("&") {
			return tok(TokAnd, "&&")
		}
		if l.match("=") {
			return tok(TokAndAssign, "&=")
		}
		return tok(TokBitAnd, "&")
	case '|':
		if l.match("|=") {
			return tok(TokLogOrAssign, "||=")
		}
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

func (l *Lexer) scanNumber() (string, bool) {
	start := l.pos
	finishNum := func() (string, bool) {
		raw := strings.ReplaceAll(l.src[start:l.pos], "_", "")
		if l.pos < len(l.src) && l.src[l.pos] == 'n' {
			l.pos++
			return raw, true
		}
		return raw, false
	}
	if l.src[l.pos] == '0' && l.pos+1 < len(l.src) {
		next := l.src[l.pos+1]
		if next == 'x' || next == 'X' {
			l.pos += 2
			for l.pos < len(l.src) && (isHexDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
				l.pos++
			}
			return finishNum()
		}
		if next == 'b' || next == 'B' {
			l.pos += 2
			for l.pos < len(l.src) && (l.src[l.pos] == '0' || l.src[l.pos] == '1' || l.src[l.pos] == '_') {
				l.pos++
			}
			return finishNum()
		}
		if next == 'o' || next == 'O' {
			l.pos += 2
			for l.pos < len(l.src) && ((l.src[l.pos] >= '0' && l.src[l.pos] <= '7') || l.src[l.pos] == '_') {
				l.pos++
			}
			return finishNum()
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
	return finishNum()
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
				if l.pos < len(l.src) && l.src[l.pos] == '{' {
					end := strings.IndexByte(l.src[l.pos+1:], '}')
					if end > 0 {
						hexStr := l.src[l.pos+1 : l.pos+1+end]
						if v, err := strconv.ParseUint(hexStr, 16, 32); err == nil {
							var buf [4]byte
							n := utf8.EncodeRune(buf[:], rune(v))
							b.Write(buf[:n])
							l.pos += end + 2
						}
					}
				} else if l.pos+4 <= len(l.src) {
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

func (l *Lexer) scanTemplatePart(isHead bool) (TokenKind, string, bool) {
	var b strings.Builder
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '`' {
			l.pos++
			if isHead {
				return TokTemplate, b.String(), true
			}
			return TokTemplateTail, b.String(), true
		}
		if ch == '$' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '{' {
			l.pos += 2
			l.tplBraces = append(l.tplBraces, 0)
			if isHead {
				return TokTemplateHead, b.String(), true
			}
			return TokTemplateMid, b.String(), true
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
			case '0':
				b.WriteByte(0)
			case '`', '\\', '$':
				b.WriteByte(esc)
			case 'x':
				if l.pos+2 <= len(l.src) {
					if v, err := strconv.ParseUint(l.src[l.pos:l.pos+2], 16, 8); err == nil {
						b.WriteByte(byte(v))
						l.pos += 2
					}
				}
			case 'u':
				if l.pos < len(l.src) && l.src[l.pos] == '{' {
					end := strings.IndexByte(l.src[l.pos+1:], '}')
					if end > 0 {
						hexStr := l.src[l.pos+1 : l.pos+1+end]
						if v, err := strconv.ParseUint(hexStr, 16, 32); err == nil {
							var buf [4]byte
							n := utf8.EncodeRune(buf[:], rune(v))
							b.Write(buf[:n])
							l.pos += end + 2
						}
					}
				} else if l.pos+4 <= len(l.src) {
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
	return TokIllegal, "", false
}

// RescanRegExp rewinds the lexer to pos (which must point at '/') and scans
// a RegExp literal. Used by the parser when '/' appears in primary-expression
// position after a token like ')' or '}' where the lexer assumed division.
func (l *Lexer) RescanRegExp(pos, line int) Token {
	l.pos = pos
	l.line = line
	pat, flags, ok := l.scanRegExp()
	if !ok {
		return l.finish(Token{Kind: TokIllegal, Lit: "unterminated regexp", Pos: pos, Line: line})
	}
	return l.finish(Token{Kind: TokRegExp, Lit: pat, Flags: flags, Pos: pos, Line: line})
}

func (l *Lexer) scanRegExp() (string, string, bool) {
	l.pos++ // skip opening /
	start := l.pos
	inClass := false
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '\n' || ch == '\r' {
			return "", "", false
		}
		if ch == '\\' {
			l.pos += 2
			continue
		}
		if ch == '[' {
			inClass = true
			l.pos++
			continue
		}
		if ch == ']' {
			inClass = false
			l.pos++
			continue
		}
		if ch == '/' && !inClass {
			pat := l.src[start:l.pos]
			l.pos++ // skip closing /
			flagStart := l.pos
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			return pat, l.src[flagStart:l.pos], true
		}
		l.pos++
	}
	return "", "", false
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
