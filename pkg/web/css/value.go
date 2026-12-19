package css

import (
	"math"
	"strconv"
	"strings"
)

// Unit is how a length is stored before layout resolves it.
type Unit uint8

const (
	UnitAuto Unit = iota
	UnitPx
	UnitPercent
	UnitEm
	UnitRem
	UnitVw
	UnitVh
	UnitNumber // unitless multiplier, used for line-height
)

// Length is an unresolved CSS length.
type Length struct {
	Unit  Unit
	Value float64
}

// DefaultViewportW and DefaultViewportH are fallback viewport dimensions used
// when resolving vw/vh outside layout (e.g. font-size: clamp(1.8rem, 4vw, 2.6rem)).
const (
	DefaultViewportW = 1280.0
	DefaultViewportH = 800.0
	RootFontSize     = 16.0
)

// Resolve converts l to pixels. percentBase is the containing-block size;
// pass a negative percentBase when a percentage cannot be resolved.
// UnitNumber resolves to Value itself (not pixels).
func Resolve(l Length, fontSize, percentBase float64) (float64, bool) {
	switch l.Unit {
	case UnitPx:
		return l.Value, true
	case UnitEm:
		return l.Value * fontSize, true
	case UnitRem:
		return l.Value * RootFontSize, true
	case UnitVw:
		return l.Value * DefaultViewportW / 100.0, true
	case UnitVh:
		return l.Value * DefaultViewportH / 100.0, true
	case UnitPercent:
		if percentBase < 0 {
			return 0, false
		}
		return l.Value * percentBase / 100, true
	case UnitNumber:
		return l.Value, true
	default:
		return 0, false
	}
}

// ParseLength parses a CSS length value (px, em, rem, vw, vh, %, 0, auto).
func ParseLength(s string) (Length, bool) { return parseLen(s) }

func parseLen(s string) (Length, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "auto":
		if s == "auto" {
			return Length{Unit: UnitAuto}, true
		}
		return Length{}, false
	case "0":
		return Length{Unit: UnitPx}, true
	}
	if strings.HasPrefix(s, "calc(") || strings.HasPrefix(s, "clamp(") || strings.HasPrefix(s, "min(") || strings.HasPrefix(s, "max(") {
		if px, ok := evalMathFunc(s, RootFontSize, DefaultViewportW); ok {
			return Length{Unit: UnitPx, Value: px}, true
		}
	}
	switch {
	case strings.HasSuffix(s, "px"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v}, true
	case strings.HasSuffix(s, "rem"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "rem"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitRem, Value: v}, true
	case strings.HasSuffix(s, "em"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "em"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitEm, Value: v}, true
	case strings.HasSuffix(s, "vw"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "vw"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVw, Value: v}, true
	case strings.HasSuffix(s, "vh"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "vh"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVh, Value: v}, true
	case strings.HasSuffix(s, "%"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPercent, Value: v}, true
	default:
		return Length{}, false
	}
}

// evalMathFunc evaluates clamp(a,b,c), min(a,b,...), and max(a,b,...) to pixels.
func evalMathFunc(s string, fontSize, percentBase float64) (float64, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return 0, false
	}
	fn := strings.TrimSpace(s[:open])
	body := s[open+1 : len(s)-1]
	if fn == "calc" {
		return evalCalcExpr(body, fontSize, percentBase)
	}
	args := splitTopCommas(body)
	vals := make([]float64, 0, len(args))
	for _, a := range args {
		l, ok := parseLen(a)
		if !ok {
			return 0, false
		}
		px, ok := Resolve(l, fontSize, percentBase)
		if !ok {
			return 0, false
		}
		vals = append(vals, px)
	}
	switch fn {
	case "clamp":
		if len(vals) != 3 {
			return 0, false
		}
		return math.Max(vals[0], math.Min(vals[1], vals[2])), true
	case "min":
		if len(vals) == 0 {
			return 0, false
		}
		m := vals[0]
		for _, v := range vals[1:] {
			if v < m {
				m = v
			}
		}
		return m, true
	case "max":
		if len(vals) == 0 {
			return 0, false
		}
		m := vals[0]
		for _, v := range vals[1:] {
			if v > m {
				m = v
			}
		}
		return m, true
	}
	return 0, false
}

func splitTopCommas(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if start <= len(s) {
		out = append(out, strings.TrimSpace(s[start:]))
	}
	return out
}

// EvalCalcNumber evaluates a unitless integer/number or calc(...) expression (e.g. "calc(6 - 2 + 1)").
func EvalCalcNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v, true
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "calc(") && strings.HasSuffix(s, ")") {
		return evalCalcExpr(s[5:len(s)-1], RootFontSize, 0)
	}
	return 0, false
}

// evalCalcExpr evaluates a CSS calc() expression (+, -, *, /, parentheses, lengths, numbers).
func evalCalcExpr(expr string, fontSize, percentBase float64) (float64, bool) {
	p := calcParser{s: expr, fontSize: fontSize, percentBase: percentBase}
	v, ok := p.parseAddSub()
	p.skipWS()
	if !ok || p.i != len(p.s) || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

type calcParser struct {
	s           string
	i           int
	fontSize    float64
	percentBase float64
}

func (p *calcParser) skipWS() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

func (p *calcParser) parseAddSub() (float64, bool) {
	left, ok := p.parseMulDiv()
	if !ok {
		return 0, false
	}
	for {
		p.skipWS()
		if p.i >= len(p.s) {
			break
		}
		op := p.s[p.i]
		if op != '+' && op != '-' {
			break
		}
		p.i++
		right, ok := p.parseMulDiv()
		if !ok {
			return 0, false
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
	return left, true
}

func (p *calcParser) parseMulDiv() (float64, bool) {
	left, ok := p.parseUnary()
	if !ok {
		return 0, false
	}
	for {
		p.skipWS()
		if p.i >= len(p.s) {
			break
		}
		op := p.s[p.i]
		if op != '*' && op != '/' {
			break
		}
		p.i++
		right, ok := p.parseUnary()
		if !ok {
			return 0, false
		}
		if op == '*' {
			left *= right
		} else {
			if right == 0 {
				return 0, false
			}
			left /= right
		}
	}
	return left, true
}

func (p *calcParser) parseUnary() (float64, bool) {
	p.skipWS()
	if p.i < len(p.s) && p.s[p.i] == '+' {
		p.i++
		return p.parseUnary()
	}
	if p.i < len(p.s) && p.s[p.i] == '-' {
		p.i++
		v, ok := p.parseUnary()
		return -v, ok
	}
	return p.parsePrimary()
}

func (p *calcParser) parsePrimary() (float64, bool) {
	p.skipWS()
	if p.i >= len(p.s) {
		return 0, false
	}
	if p.s[p.i] == '(' {
		p.i++
		v, ok := p.parseAddSub()
		p.skipWS()
		if !ok || p.i >= len(p.s) || p.s[p.i] != ')' {
			return 0, false
		}
		p.i++
		return v, true
	}
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '+' || c == '-' || c == '*' || c == '/' || c == ')' {
			break
		}
		if c == '(' {
			// Nested math function like calc(...) or min(...)
			depth := 1
			p.i++
			for p.i < len(p.s) && depth > 0 {
				if p.s[p.i] == '(' {
					depth++
				} else if p.s[p.i] == ')' {
					depth--
				}
				p.i++
			}
			return evalMathFunc(p.s[start:p.i], p.fontSize, p.percentBase)
		}
		p.i++
	}
	tok := p.s[start:p.i]
	if tok == "" {
		return 0, false
	}
	if l, ok := parseLen(tok); ok {
		return Resolve(l, p.fontSize, p.percentBase)
	}
	if f, err := strconv.ParseFloat(tok, 64); err == nil {
		return f, true
	}
	return 0, false
}
