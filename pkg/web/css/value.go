package css

import (
	"math"
	"strconv"
	"strings"
	"sync/atomic"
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
	UnitVmin
	UnitVmax
	UnitCh
	UnitCalc   // lazy calc(), clamp(), min(), max() expression resolved with containing block & viewport
	UnitNumber // unitless multiplier, used for line-height
	UnitAnchor // has anchor() or anchor-size() in Expr; see Untie

	UnitMinContent // as narrow as the content goes
	UnitMaxContent // as wide as the content would like to be
	UnitFitContent // that, or the room there is
	UnitStretch    // the room there is
)

// ByContent reports whether l is a word for a size that only layout knows.
func (l Length) ByContent() bool { return l.Unit >= UnitMinContent }

// OfRoom reports whether l is a part of the box around the element.
func (l Length) OfRoom() bool {
	return l.Unit == UnitPercent || l.Unit == UnitCalc && strings.Contains(l.Expr, "%")
}

// Length is an unresolved CSS length.
type Length struct {
	Unit  Unit
	Value float64
	Expr  string // populated only when Unit == UnitCalc
	Floor bool   // what is calculated is at least 0
}

// DefaultViewportW and DefaultViewportH are fallback viewport dimensions used
// when SetViewport has not been called.
const (
	DefaultViewportW = 1280.0
	DefaultViewportH = 800.0
	RootFontSize     = 16.0
)

var (
	activeViewportW atomic.Uint64
	activeViewportH atomic.Uint64
)

// SetViewport updates the active CSS viewport dimensions used by viewport units
// (vw, vh, dvh, vmin, vmax) and dynamic @media evaluation.
func SetViewport(w, h float64) {
	if w > 0 {
		activeViewportW.Store(math.Float64bits(w))
	}
	if h > 0 {
		activeViewportH.Store(math.Float64bits(h))
	}
}

// Viewport returns the active CSS viewport dimensions (or DefaultViewportW/H).
func Viewport() (w, h float64) {
	w = DefaultViewportW
	h = DefaultViewportH
	if bits := activeViewportW.Load(); bits != 0 {
		if v := math.Float64frombits(bits); v > 0 {
			w = v
		}
	}
	if bits := activeViewportH.Load(); bits != 0 {
		if v := math.Float64frombits(bits); v > 0 {
			h = v
		}
	}
	return w, h
}

// Resolve converts l to pixels using the active viewport. percentBase is the
// containing-block size; pass a negative percentBase when a percentage cannot
// be resolved. UnitNumber resolves to Value itself (not pixels).
func Resolve(l Length, fontSize, percentBase float64) (float64, bool) {
	vw, vh := Viewport()
	return ResolveViewport(l, fontSize, percentBase, vw, vh)
}

// ResolveViewport converts l to pixels against explicit viewport dimensions.
func ResolveViewport(l Length, fontSize, percentBase, vw, vh float64) (float64, bool) {
	if vw <= 0 {
		vw = DefaultViewportW
	}
	if vh <= 0 {
		vh = DefaultViewportH
	}
	switch l.Unit {
	case UnitPx:
		return l.Value, true
	case UnitEm:
		return l.Value * fontSize, true
	case UnitRem:
		return l.Value * RootFontSize, true
	case UnitVw:
		return l.Value * vw / 100.0, true
	case UnitVh:
		return l.Value * vh / 100.0, true
	case UnitVmin:
		return l.Value * math.Min(vw, vh) / 100.0, true
	case UnitVmax:
		return l.Value * math.Max(vw, vh) / 100.0, true
	case UnitCh:
		return l.Value * fontSize * 0.5, true
	case UnitPercent:
		if percentBase < 0 {
			return 0, false
		}
		return l.Value * percentBase / 100, true
	case UnitCalc:
		v, ok := evalMathFuncVP(l.Expr, fontSize, percentBase, vw, vh)
		if l.Floor {
			v = max(0, v)
		}
		return v, ok
	case UnitNumber:
		return l.Value, true
	default:
		return 0, false
	}
}

// ParseLength parses a CSS length value (px, em, rem, vw, vh, %, 0, auto).
func ParseLength(s string) (Length, bool) { return parseLen(s) }

func parseLen(s string) (Length, bool) {
	if isTied(s) {
		return Length{Unit: UnitAnchor, Expr: strings.TrimSpace(s)}, true
	}
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "auto":
		if s == "auto" {
			return Length{Unit: UnitAuto}, true
		}
		return Length{}, false
	case "0":
		return Length{Unit: UnitPx}, true
	case "min-content", "-webkit-min-content", "-moz-min-content":
		return Length{Unit: UnitMinContent}, true
	case "max-content", "-webkit-max-content", "-moz-max-content", "content":
		return Length{Unit: UnitMaxContent}, true
	case "fit-content", "-webkit-fit-content", "-moz-fit-content":
		return Length{Unit: UnitFitContent}, true
	case "stretch", "-webkit-fill-available", "-moz-available":
		return Length{Unit: UnitStretch}, true
	}
	if isMathFunc(s) {
		if _, ok := evalMathFuncVP(s, RootFontSize, 100, DefaultViewportW, DefaultViewportH); ok {
			return Length{Unit: UnitCalc, Expr: s}, true
		}
		return Length{}, false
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
	case strings.HasSuffix(s, "dvw"), strings.HasSuffix(s, "svw"), strings.HasSuffix(s, "lvw"):
		v, err := strconv.ParseFloat(s[:len(s)-3], 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVw, Value: v}, true
	case strings.HasSuffix(s, "dvh"), strings.HasSuffix(s, "svh"), strings.HasSuffix(s, "lvh"):
		v, err := strconv.ParseFloat(s[:len(s)-3], 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVh, Value: v}, true
	case strings.HasSuffix(s, "vmin"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "vmin"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVmin, Value: v}, true
	case strings.HasSuffix(s, "vmax"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "vmax"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitVmax, Value: v}, true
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
	case strings.HasSuffix(s, "ch"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "ch"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitCh, Value: v}, true
	case strings.HasSuffix(s, "pt"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "pt"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * (96.0 / 72.0)}, true
	case strings.HasSuffix(s, "pc"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "pc"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * 16.0}, true
	case strings.HasSuffix(s, "in"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "in"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * 96.0}, true
	case strings.HasSuffix(s, "cm"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "cm"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * (96.0 / 2.54)}, true
	case strings.HasSuffix(s, "mm"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "mm"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * (96.0 / 25.4)}, true
	case strings.HasSuffix(s, "q"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "q"), 64)
		if err != nil {
			return Length{}, false
		}
		return Length{Unit: UnitPx, Value: v * (96.0 / 101.6)}, true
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

// evalMathFuncVP evaluates calc(...), clamp(a,b,c), min(a,b,...), and max(a,b,...) to pixels.
func evalMathFuncVP(s string, fontSize, percentBase, vw, vh float64) (float64, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return 0, false
	}
	fn := strings.TrimSpace(s[:open])
	body := s[open+1 : len(s)-1]
	if fn == "calc" {
		return evalCalcExprVP(body, fontSize, percentBase, vw, vh)
	}
	args := splitTopCommas(body)
	how := ""
	if fn == "round" && len(args) > 1 {
		switch args[0] {
		case "nearest", "up", "down", "to-zero":
			how, args = args[0], args[1:]
		}
	}
	vals := make([]float64, 0, len(args))
	for _, a := range args {
		v, ok := evalCalcExprVP(a, fontSize, percentBase, vw, vh)
		if !ok {
			return 0, false
		}
		vals = append(vals, v)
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
	case "mod", "rem":
		if len(vals) != 2 || vals[1] == 0 {
			return 0, false
		}
		m := math.Mod(vals[0], vals[1])
		if fn == "mod" && m != 0 && (m < 0) != (vals[1] < 0) {
			m += vals[1]
		}
		return m, true
	case "round":
		if len(vals) == 1 {
			vals = append(vals, 1)
		}
		if len(vals) != 2 || vals[1] == 0 {
			return 0, false
		}
		v := vals[0] / vals[1]
		switch how {
		case "up":
			v = math.Ceil(v)
		case "down":
			v = math.Floor(v)
		case "to-zero":
			v = math.Trunc(v)
		default:
			v = math.Floor(v + 0.5)
		}
		return v * vals[1], true
	case "abs":
		if len(vals) == 1 {
			return math.Abs(vals[0]), true
		}
	case "hypot":
		h := 0.0
		for _, v := range vals {
			h = math.Hypot(h, v)
		}
		return h, len(vals) > 0
	}
	if len(vals) == 1 {
		return mathOf(fn, vals[0])
	}
	if len(vals) == 2 {
		switch fn {
		case "pow":
			return math.Pow(vals[0], vals[1]), true
		case "atan2":
			return math.Atan2(vals[0], vals[1]), true
		case "log":
			return math.Log(vals[0]) / math.Log(vals[1]), true
		}
	}
	return 0, false
}

// mathOf is a function of one number. Angles are in radians here.
func mathOf(fn string, v float64) (float64, bool) {
	switch fn {
	case "sin":
		return math.Sin(v), true
	case "cos":
		return math.Cos(v), true
	case "tan":
		return math.Tan(v), true
	case "asin":
		return math.Asin(v), true
	case "acos":
		return math.Acos(v), true
	case "atan":
		return math.Atan(v), true
	case "sqrt":
		return math.Sqrt(v), true
	case "exp":
		return math.Exp(v), true
	case "log":
		return math.Log(v), true
	case "sign":
		if v > 0 {
			return 1, true
		} else if v < 0 {
			return -1, true
		}
		return v, true
	}
	return 0, false
}

// mostPx is what lengths without an end come out as in Blink.
const mostPx = 1<<25 - 1

// mathWord is a constant, or an angle in radians.
func mathWord(s string) (float64, bool) {
	switch strings.ToLower(s) {
	case "pi":
		return math.Pi, true
	case "e":
		return math.E, true
	case "infinity":
		return math.Inf(1), true
	}
	i := len(s)
	for i > 0 && s[i-1] >= 'A' {
		i--
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, false
	}
	switch strings.ToLower(s[i:]) {
	case "deg":
		return v * math.Pi / 180, true
	case "grad":
		return v * math.Pi / 200, true
	case "turn":
		return v * 2 * math.Pi, true
	case "rad":
		return v, true
	}
	return 0, false
}

// isMathFunc reports whether s begins with a function that makes a number or
// a length of others.
func isMathFunc(s string) bool {
	open := strings.IndexByte(s, '(')
	if open < 3 || open > 5 {
		return false
	}
	switch s[:open] {
	case "calc", "clamp", "min", "max", "mod", "rem", "round", "abs", "hypot":
		return true
	}
	return false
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

// evalCalcExprVP evaluates a CSS calc() expression (+, -, *, /, parentheses, lengths, numbers).
func evalCalcExprVP(expr string, fontSize, percentBase, vw, vh float64) (float64, bool) {
	p := calcParser{s: expr, fontSize: fontSize, percentBase: percentBase, vw: vw, vh: vh}
	v, ok := p.parseAddSub()
	p.skipWS()
	if !ok || p.i != len(p.s) || math.IsNaN(v) {
		return 0, false
	}
	if math.IsInf(v, 0) {
		v = math.Copysign(mostPx, v)
	}
	return v, true
}

func evalCalcExpr(expr string, fontSize, percentBase float64) (float64, bool) {
	vw, vh := Viewport()
	return evalCalcExprVP(expr, fontSize, percentBase, vw, vh)
}

type calcParser struct {
	s           string
	i           int
	fontSize    float64
	percentBase float64
	vw          float64
	vh          float64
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
			return evalMathFuncVP(p.s[start:p.i], p.fontSize, p.percentBase, p.vw, p.vh)
		}
		p.i++
	}
	tok := p.s[start:p.i]
	if tok == "" {
		return 0, false
	}
	if l, ok := parseLen(tok); ok {
		return ResolveViewport(l, p.fontSize, p.percentBase, p.vw, p.vh)
	}
	if v, ok := mathWord(tok); ok {
		return v, true
	}
	if f, err := strconv.ParseFloat(tok, 64); err == nil {
		return f, true
	}
	return 0, false
}
