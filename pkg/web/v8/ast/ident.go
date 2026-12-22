package ast

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// identStartAt reports whether an IdentifierName starts at src[i]: an ASCII
// start char, a backslash-u escape, or a non-ASCII ID_Start code point.
func identStartAt(src string, i int) bool {
	if i >= len(src) {
		return false
	}
	c := src[i]
	if isIdentStart(c) {
		return true
	}
	if c == '\\' {
		return i+1 < len(src) && src[i+1] == 'u'
	}
	if c >= utf8.RuneSelf {
		r, _ := utf8.DecodeRuneInString(src[i:])
		return unicode.IsLetter(r) || unicode.In(r, unicode.Nl, unicode.Other_ID_Start)
	}
	return false
}

// identPartAt reports whether src[i] continues an IdentifierName
// (ID_Continue, ZWNJ, ZWJ). Escapes are handled by scanIdentName.
func identPartAt(src string, i int) bool {
	c := src[i]
	if isIdentPart(c) {
		return true
	}
	if c >= utf8.RuneSelf {
		r, _ := utf8.DecodeRuneInString(src[i:])
		return r == 0x200c || r == 0x200d || unicode.IsLetter(r) ||
			unicode.In(r, unicode.Mn, unicode.Mc, unicode.Nd, unicode.Pc, unicode.Nl, unicode.Other_ID_Start, unicode.Other_ID_Continue)
	}
	return false
}

// hasIdentEscape reports whether the IdentifierName at i contains an escape
// (an escaped keyword is an identifier, not the keyword).
func hasIdentEscape(src string, i int) bool {
	for ; i < len(src); i++ {
		if src[i] == '\\' {
			return true
		}
		if !identPartAt(src, i) {
			return false
		}
	}
	return false
}

// scanIdentName consumes an IdentifierName at l.pos, decoding \uXXXX and
// \u{X...} escapes (ECMA-262 12.7), and returns its string value.
func (l *Lexer) scanIdentName() (string, bool) {
	start := l.pos
	var b strings.Builder
	plain := true
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			if plain {
				b.WriteString(l.src[start:l.pos])
				plain = false
			}
			if l.pos+1 >= len(l.src) || l.src[l.pos+1] != 'u' {
				return "", false
			}
			l.pos += 2
			var r rune
			if l.pos < len(l.src) && l.src[l.pos] == '{' {
				end := strings.IndexByte(l.src[l.pos:], '}')
				if end < 2 {
					return "", false
				}
				v, err := strconv.ParseUint(l.src[l.pos+1:l.pos+end], 16, 32)
				if err != nil || v > unicode.MaxRune {
					return "", false
				}
				r = rune(v)
				l.pos += end + 1
			} else {
				if l.pos+4 > len(l.src) {
					return "", false
				}
				v, err := strconv.ParseUint(l.src[l.pos:l.pos+4], 16, 32)
				if err != nil {
					return "", false
				}
				r = rune(v)
				l.pos += 4
			}
			b.WriteRune(r)
			continue
		}
		if !identPartAt(l.src, l.pos) {
			break
		}
		n := 1
		if c >= utf8.RuneSelf {
			_, n = utf8.DecodeRuneInString(l.src[l.pos:])
		}
		if !plain {
			b.WriteString(l.src[l.pos : l.pos+n])
		}
		l.pos += n
	}
	if plain {
		return l.src[start:l.pos], true
	}
	return b.String(), true
}
