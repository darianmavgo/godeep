package value

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// JavaScript strings are sequences of UTF-16 code units. They are kept as Go
// strings in WTF-8: UTF-8, plus the three-byte form of a surrogate that has no
// partner. Every function here keeps the form canonical, so equal JavaScript
// strings are equal Go strings.

// What is known about a string value: see strInfo.
const (
	strUnknown = 0
	strASCII   = 1
	strWide    = 2
)

// IsASCII reports whether s consists exclusively of ASCII bytes (< 0x80).
func IsASCII(s string) bool {
	for len(s) >= 8 {
		if (s[0]|s[1]|s[2]|s[3]|s[4]|s[5]|s[6]|s[7])&0x80 != 0 {
			return false
		}
		s = s[8:]
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// DecodeRune decodes the first code point of s, which may be a lone surrogate.
func DecodeRune(s string) (r rune, size int) {
	if len(s) > 0 && s[0] < 0x80 {
		return rune(s[0]), 1
	}
	if len(s) >= 3 && s[0] == 0xED && s[1] >= 0xA0 && s[1] <= 0xBF && s[2]&0xC0 == 0x80 {
		return 0xD000 | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F), 3
	}
	return utf8.DecodeRuneInString(s)
}

// AppendRune appends code point r, which may be a lone surrogate, joining it
// to a high surrogate that ends b.
func AppendRune(b []byte, r rune) []byte {
	if r >= 0xDC00 && r <= 0xDFFF {
		if hi, ok := trailingHigh(string(b[max(0, len(b)-3):])); ok {
			return utf8.AppendRune(b[:len(b)-3], 0x10000+(hi-0xD800)<<10+(r-0xDC00))
		}
	}
	if r >= 0xD800 && r <= 0xDFFF {
		return append(b, 0xED, 0x80|byte(r>>6)&0x3F, 0x80|byte(r)&0x3F)
	}
	return utf8.AppendRune(b, r)
}

func trailingHigh(s string) (rune, bool) {
	if n := len(s); n >= 3 && s[n-3] == 0xED && s[n-2] >= 0xA0 && s[n-2] <= 0xAF {
		return 0xD000 | rune(s[n-2]&0x3F)<<6 | rune(s[n-1]&0x3F), true
	}
	return 0, false
}

// Concat joins two strings, merging a surrogate pair split across them.
func Concat(a, b string) string {
	if len(b) >= 3 && b[0] == 0xED && b[1] >= 0xB0 {
		if hi, ok := trailingHigh(a); ok {
			lo, _ := DecodeRune(b)
			return a[:len(a)-3] + string(0x10000+(hi-0xD800)<<10+(lo-0xDC00)) + b[3:]
		}
	}
	return appendConcat(a, b)
}

// A script that builds a long string with += would copy it on every step. The
// last few long results are kept with the buffer they live in, so appending
// to the newest one extends the buffer. Earlier results are untouched: they
// are views of the part already written.
type growing struct {
	b *strings.Builder
	s string
}

var (
	growMu   sync.Mutex
	grow     [4]growing
	growNext int
)

func appendConcat(a, b string) string {
	if len(a) < 1024 || len(b) >= len(a) {
		return a + b
	}
	growMu.Lock()
	defer growMu.Unlock()
	for i := range grow {
		g := &grow[i]
		if len(g.s) == len(a) && g.s == a {
			g.b.WriteString(b)
			g.s = g.b.String()
			if len(g.s) > 64<<20 {
				s := g.s
				*g = growing{}
				return s
			}
			return g.s
		}
	}
	g := &grow[growNext]
	growNext = (growNext + 1) % len(grow)
	g.b = &strings.Builder{}
	g.b.Grow(2*len(a) + len(b))
	g.b.WriteString(a)
	g.b.WriteString(b)
	g.s = g.b.String()
	return g.s
}

// Random access into a string with non-ASCII characters needs its code units;
// the last few strings asked about are kept decoded.
type units struct {
	s string
	u []uint16
}

var (
	unitsMu   sync.Mutex
	unitsLRU  [4]units
	unitsNext int
)

// UTF16 returns the code units of s. The caller must not modify them.
func UTF16(s string) []uint16 {
	if len(s) < 32 {
		return EncodeUTF16(s)
	}
	unitsMu.Lock()
	for i := range unitsLRU {
		if e := &unitsLRU[i]; len(e.s) == len(s) && e.s == s {
			// Equal strings in the same memory compare at once. After a reload
			// the text is the same in other memory, and is asked for again.
			e.s = s
			u := e.u
			unitsMu.Unlock()
			return u
		}
	}
	unitsMu.Unlock()
	u := EncodeUTF16(s)
	unitsMu.Lock()
	unitsLRU[unitsNext] = units{s, u}
	unitsNext = (unitsNext + 1) % len(unitsLRU)
	unitsMu.Unlock()
	return u
}

// EncodeUTF16 converts s to a new slice of code units.
func EncodeUTF16(s string) []uint16 {
	u := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		r, n := DecodeRune(s[i:])
		i += n
		if r > 0xFFFF {
			r -= 0x10000
			u = append(u, uint16(0xD800+r>>10), uint16(0xDC00+r&0x3FF))
		} else {
			u = append(u, uint16(r))
		}
	}
	return u
}

// DecodeUTF16 converts code units to a string.
func DecodeUTF16(u []uint16) string {
	b := make([]byte, 0, len(u)+len(u)/8)
	for i := 0; i < len(u); i++ {
		r := rune(u[i])
		if r < 0x80 {
			b = append(b, byte(r))
			continue
		}
		if r >= 0xD800 && r <= 0xDBFF && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF {
			r = 0x10000 + (r-0xD800)<<10 + (rune(u[i+1]) - 0xDC00)
			i++
		} else if r >= 0xD800 && r <= 0xDFFF {
			b = append(b, 0xED, 0x80|byte(r>>6)&0x3F, 0x80|byte(r)&0x3F)
			continue
		}
		b = utf8.AppendRune(b, r)
	}
	return string(b)
}

// UTF16Len returns the JavaScript string length (number of UTF-16 code units).
func UTF16Len(s string) int {
	if IsASCII(s) {
		return len(s)
	}
	n := 0
	for i := 0; i < len(s); i++ {
		// Every lead byte is one unit; a four-byte sequence is two.
		if c := s[i]; c&0xC0 != 0x80 {
			n++
			if c >= 0xF0 {
				n++
			}
		}
	}
	return n
}

func (v Value) strInfo() int32 { return int32(uint8(v.bits)) }

// StrLen is UTF16Len for a string value, using what is known about it.
func (v Value) StrLen() int {
	if v.strInfo() == strASCII {
		return len(v.Str())
	}
	if v.strInfo() == strWide && len(v.Str()) >= 256 {
		return len(UTF16(v.Str())) // scripts ask on every turn of a loop
	}
	return UTF16Len(v.Str())
}

// StrASCII reports whether a string value is all ASCII.
func (v Value) StrASCII() bool {
	return v.strInfo() == strASCII || (v.strInfo() == strUnknown && IsASCII(v.Str()))
}

// StrASCIISlice returns s[from:to] for an ASCII string value.
func (v Value) StrASCIISlice(from, to int) Value { return fromStr(v.Str()[from:to], strASCII) }

// StrUnit returns code unit i of a string value.
func (v Value) StrUnit(i int) (uint16, bool) {
	if v.strInfo() == strASCII {
		if i < 0 || i >= len(v.Str()) {
			return 0, false
		}
		return uint16(v.Str()[i]), true
	}
	if v.strInfo() == strWide && i >= 0 {
		if u := UTF16(v.Str()); i < len(u) {
			return u[i], true
		}
		return 0, false
	}
	return UTF16CharCodeAt(v.Str(), i)
}

// UTF16CharCodeAt returns the UTF-16 code unit at index idx.
func UTF16CharCodeAt(s string, idx int) (uint16, bool) {
	if idx < 0 || idx >= len(s) {
		return 0, false
	}
	if IsASCII(s) {
		return uint16(s[idx]), true
	}
	u := UTF16(s)
	if idx >= len(u) {
		return 0, false
	}
	return u[idx], true
}

const asciiChars = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f" +
	" !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~\x7f"

// UnitString returns the one-unit string for code unit c.
func UnitString(c uint16) string {
	if c < 0x80 {
		return asciiChars[c : c+1]
	}
	return DecodeUTF16([]uint16{c})
}

// UTF16CharAt returns the single UTF-16 code unit string at index idx.
func UTF16CharAt(s string, idx int) (string, bool) {
	c, ok := UTF16CharCodeAt(s, idx)
	if !ok {
		return "", false
	}
	return UnitString(c), true
}

// UTF16Slice slices s by UTF-16 code unit indices [start:end].
func UTF16Slice(s string, start, end int) string {
	start = max(start, 0)
	if end <= start {
		return ""
	}
	if IsASCII(s) {
		end = min(end, len(s))
		if end <= start {
			return ""
		}
		return s[start:end]
	}
	u := UTF16(s)
	end = min(end, len(u))
	if end <= start {
		return ""
	}
	return DecodeUTF16(u[start:end])
}

// CompareStrings orders strings by code units, as JavaScript does.
func CompareStrings(a, b string) int {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	if i == n {
		return len(a) - len(b)
	}
	x, y := a[i], b[i]
	// UTF-8 order is code point order; it differs from code unit order only
	// between astral characters (surrogates, D800-DFFF) and E000-FFFF.
	if x >= 0xEE && y >= 0xEE && (x >= 0xF0) != (y >= 0xF0) {
		return int(y) - int(x)
	}
	return int(x) - int(y)
}

// CompareUTF16 orders strings by their code units, as JavaScript does.
func CompareUTF16(a, b string) int {
	x, y := FromString(a), FromString(b)
	switch {
	case a == b:
		return 0
	case LessThan(x, y):
		return -1
	}
	return 1
}
