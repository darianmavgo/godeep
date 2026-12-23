package value

import (
	"godeep/pkg/web/v8/fmath"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// NumberToString implements Number::toString for radix 10.
func NumberToString(f float64) string {
	switch {
	case f != f:
		return "NaN"
	case f == 0:
		return "0"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	if a := math.Abs(f); a < 1<<53 && a == math.Trunc(a) {
		return strconv.FormatInt(int64(f), 10)
	}
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], f, 'e', -1, 64)
	neg := b[0] == '-'
	if neg {
		b = b[1:]
	}
	e := 0
	digits := make([]byte, 0, 20)
	for i, c := range b {
		if c == 'e' {
			e, _ = strconv.Atoi(string(b[i+1:]))
			break
		}
		if c != '.' {
			digits = append(digits, c)
		}
	}
	return FormatDigits(neg, string(digits), e+1)
}

// FormatDigits lays out decimal digits whose point is after the nth, the way
// Number::toString does.
func FormatDigits(neg bool, digits string, n int) string {
	k := len(digits)
	var s string
	switch {
	case k <= n && n <= 21:
		s = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		s = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		s = "0." + strings.Repeat("0", -n) + digits
	default:
		s = digits[:1]
		if k > 1 {
			s += "." + digits[1:]
		}
		if n-1 >= 0 {
			s += "e+" + strconv.Itoa(n-1)
		} else {
			s += "e-" + strconv.Itoa(1-n)
		}
	}
	if neg {
		return "-" + s
	}
	return s
}

// IsSpace reports whether r is ECMAScript WhiteSpace or a LineTerminator.
func IsSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\v', '\f', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// TrimSpace removes ECMAScript white space from the chosen ends of s.
func TrimSpace(s string, start, end bool) string {
	if start {
		s = strings.TrimLeftFunc(s, IsSpace)
	}
	if end {
		s = strings.TrimRightFunc(s, IsSpace)
	}
	return s
}

// StringToNumber implements StringToNumber.
func StringToNumber(s string) float64 {
	s = TrimSpace(s, true, true)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			return parseDigits(s[2:], base)
		}
	}
	if n := decimalPrefix(s); n != len(s) {
		return math.NaN()
	}
	return parseDecimal(s)
}

// decimalPrefix returns the length of the longest StrDecimalLiteral that s
// starts with, 0 if none.
func decimalPrefix(s string) int {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	if strings.HasPrefix(s[i:], "Infinity") {
		return i + 8
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			digits++
		}
		if digits > 0 {
			i = j
		}
	}
	if digits == 0 {
		return 0
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > k {
			i = j
		}
	}
	return i
}

func parseDecimal(s string) float64 {
	if strings.HasSuffix(s, "Infinity") {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	f, _ := strconv.ParseFloat(s, 64) // out of range gives ±Inf, as wanted
	return f
}

// ParseFloatPrefix implements the global parseFloat.
func ParseFloatPrefix(s string) float64 {
	s = TrimSpace(s, true, false)
	n := decimalPrefix(s)
	if n == 0 {
		return math.NaN()
	}
	return parseDecimal(s[:n])
}

func digitVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 99
}

// parseDigits converts all of s in the given base, NaN if any character is
// not a digit of it.
func parseDigits(s string, base int) float64 {
	if s == "" {
		return math.NaN()
	}
	v, exact := 0.0, true
	for i := 0; i < len(s); i++ {
		d := digitVal(s[i])
		if d >= base {
			return math.NaN()
		}
		v = v*float64(base) + float64(d)
		if v >= 1<<53 {
			exact = false
		}
	}
	if !exact {
		b, _ := new(big.Int).SetString(s, base)
		v, _ = new(big.Float).SetInt(b).Float64()
	}
	return v
}

// ParseIntPrefix implements the global parseInt.
func ParseIntPrefix(s string, radix int32) float64 {
	s = TrimSpace(s, true, false)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	strip := radix == 0 || radix == 16
	if radix == 0 {
		radix = 10
	} else if radix < 2 || radix > 36 {
		return math.NaN()
	}
	if strip && len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		s, radix = s[2:], 16
	}
	n := 0
	for n < len(s) && digitVal(s[n]) < int(radix) {
		n++
	}
	if n == 0 {
		return math.NaN()
	}
	v := 0.0
	if radix == 10 {
		v = parseDecimal(s[:n])
	} else {
		v = parseDigits(s[:n], int(radix))
	}
	if neg {
		return -v
	}
	return v
}

// ToInt32 converts by the modular rule of ECMAScript.
func ToInt32(f float64) int32 {
	if i := int64(f); f >= -1<<62 && f <= 1<<62 {
		return int32(i)
	}
	if f != f || math.IsInf(f, 0) {
		return 0
	}
	m := math.Mod(math.Trunc(f), 1<<32)
	return int32(uint32(int64(m)))
}

// NumberValue returns f as a Smi when it is one, else as a Number.
func NumberValue(f float64) Value {
	if i := int32(f); float64(i) == f && (i != 0 || !math.Signbit(f)) {
		return Smi(i)
	}
	return FromNumber(f)
}

// Pow is Number::exponentiate, which differs from C in the NaN cases.
func Pow(a, b float64) float64 {
	if b != b || ((a == 1 || a == -1) && math.IsInf(b, 0)) {
		return math.NaN()
	}
	if b == 0.5 && !math.IsInf(a, 0) {
		return math.Sqrt(a + 0)
	}
	return fmath.Pow(a, b)
}
