// Package calc implements GoDeep's built-in calculator app (CLI + Gio window).
package calc

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Eval parses and evaluates a mathematical expression supporting:
//   - Operators: +, -, *, /, %, ^ (right-associative), unary +, -
//   - Grouping: parentheses (...)
//   - Constants: pi, e
//   - Functions: sqrt, sin, cos, tan, log (base 10), ln (base e), abs
func Eval(expr string) (float64, error) {
	return EvalWithVars(expr, nil)
}

// EvalWithVars evaluates expr with optional named variables (e.g. "ans").
func EvalWithVars(expr string, vars map[string]float64) (float64, error) {
	p := &parser{
		src:  strings.TrimSpace(expr),
		vars: vars,
	}
	if p.src == "" {
		return 0, errors.New("empty expression")
	}
	v, err := p.parseAddSub()
	if err != nil {
		return 0, err
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return 0, fmt.Errorf("unexpected character %q at position %d", p.src[p.pos], p.pos+1)
	}
	if math.IsNaN(v) {
		return 0, errors.New("result is undefined (NaN)")
	}
	if math.IsInf(v, 0) {
		return 0, errors.New("result overflows (Inf)")
	}
	return v, nil
}

// FormatResult formats a finite float64 cleanly for display (avoiding "-0" and
// unnecessary trailing decimals).
func FormatResult(v float64) string {
	if v == 0 {
		return "0"
	}
	// Snap values extremely close to an integer (e.g. sin(pi), 0.1+0.2-0.3)
	// only when within floating-point rounding epsilon relative to magnitude.
	if math.Abs(v) < 1e15 {
		rounded := math.Round(v)
		if math.Abs(v-rounded) <= 1e-12*math.Max(1, math.Abs(rounded)) {
			if rounded == 0 {
				return "0"
			}
			return strconv.FormatInt(int64(rounded), 10)
		}
	}
	return strconv.FormatFloat(v, 'g', 12, 64)
}

type parser struct {
	src  string
	pos  int
	vars map[string]float64
}

func (p *parser) skipSpace() {
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}
}

func (p *parser) peek() byte {
	p.skipSpace()
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

// parseAddSub handles + and - (left-associative).
func (p *parser) parseAddSub() (float64, error) {
	left, err := p.parseMulDivMod()
	if err != nil {
		return 0, err
	}
	for {
		switch p.peek() {
		case '+':
			p.pos++
			right, err := p.parseMulDivMod()
			if err != nil {
				return 0, err
			}
			left += right
		case '-':
			p.pos++
			right, err := p.parseMulDivMod()
			if err != nil {
				return 0, err
			}
			left -= right
		default:
			return left, nil
		}
	}
}

// parseMulDivMod handles *, /, and % (left-associative).
func (p *parser) parseMulDivMod() (float64, error) {
	left, err := p.parseUnary()
	if err != nil {
		return 0, err
	}
	for {
		switch p.peek() {
		case '*':
			p.pos++
			right, err := p.parseUnary()
			if err != nil {
				return 0, err
			}
			left *= right
		case '/':
			p.pos++
			right, err := p.parseUnary()
			if err != nil {
				return 0, err
			}
			if right == 0 {
				return 0, errors.New("division by zero")
			}
			left /= right
		case '%':
			p.pos++
			right, err := p.parseUnary()
			if err != nil {
				return 0, err
			}
			if right == 0 {
				return 0, errors.New("modulo by zero")
			}
			left = math.Mod(left, right)
		default:
			return left, nil
		}
	}
}

// parseUnary handles unary + and -. Unary binds looser than ^ so -2^2 == -4
// while 2^-3 == 0.125 (parsePower calls parseUnary for the exponent).
func (p *parser) parseUnary() (float64, error) {
	switch p.peek() {
	case '+':
		p.pos++
		return p.parseUnary()
	case '-':
		p.pos++
		v, err := p.parseUnary()
		if err != nil {
			return 0, err
		}
		return -v, nil
	default:
		return p.parsePower()
	}
}

// parsePower handles ^ (right-associative).
func (p *parser) parsePower() (float64, error) {
	base, err := p.parsePrimary()
	if err != nil {
		return 0, err
	}
	if p.peek() == '^' {
		p.pos++
		exp, err := p.parseUnary()
		if err != nil {
			return 0, err
		}
		return math.Pow(base, exp), nil
	}
	return base, nil
}

// parsePrimary handles numbers, parentheses, constants, and function calls.
func (p *parser) parsePrimary() (float64, error) {
	ch := p.peek()
	if ch == 0 {
		return 0, errors.New("unexpected end of expression")
	}
	if ch == '(' {
		p.pos++
		v, err := p.parseAddSub()
		if err != nil {
			return 0, err
		}
		if p.peek() != ')' {
			return 0, errors.New("missing closing parenthesis ')'")
		}
		p.pos++
		return v, nil
	}
	if (ch >= '0' && ch <= '9') || ch == '.' {
		return p.parseNumber()
	}
	if unicode.IsLetter(rune(ch)) || ch == '_' {
		return p.parseIdent()
	}
	return 0, fmt.Errorf("unexpected character %q at position %d", ch, p.pos+1)
}

func (p *parser) parseNumber() (float64, error) {
	start := p.pos
	hasDot := false
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c >= '0' && c <= '9' {
			p.pos++
		} else if c == '.' && !hasDot {
			hasDot = true
			p.pos++
		} else {
			break
		}
	}
	// Optional scientific notation exponent (e.g. 1e-3, 2.5E+4).
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		expStart := p.pos
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		digitStart := p.pos
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == digitStart {
			// Roll back if 'e' wasn't followed by digits.
			p.pos = expStart
		}
	}
	tok := p.src[start:p.pos]
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q", tok)
	}
	return v, nil
}

func (p *parser) parseIdent() (float64, error) {
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if unicode.IsLetter(rune(c)) || (c >= '0' && c <= '9') || c == '_' {
			p.pos++
		} else {
			break
		}
	}
	name := strings.ToLower(p.src[start:p.pos])

	// Function call: name(arg)
	if p.peek() == '(' {
		p.pos++
		arg, err := p.parseAddSub()
		if err != nil {
			return 0, err
		}
		if p.peek() != ')' {
			return 0, fmt.Errorf("missing ')' after %s(", name)
		}
		p.pos++
		return evalFunc(name, arg)
	}

	// Built-in constants and caller-supplied variables.
	switch name {
	case "pi":
		return math.Pi, nil
	case "e":
		return math.E, nil
	}
	if p.vars != nil {
		if v, ok := p.vars[name]; ok {
			return v, nil
		}
	}
	return 0, fmt.Errorf("unknown identifier %q", name)
}

func evalFunc(name string, arg float64) (float64, error) {
	switch name {
	case "sqrt":
		if arg < 0 {
			return 0, errors.New("sqrt of negative number")
		}
		return math.Sqrt(arg), nil
	case "sin":
		return math.Sin(arg), nil
	case "cos":
		return math.Cos(arg), nil
	case "tan":
		return math.Tan(arg), nil
	case "log":
		if arg <= 0 {
			return 0, errors.New("log of non-positive number")
		}
		return math.Log10(arg), nil
	case "ln":
		if arg <= 0 {
			return 0, errors.New("ln of non-positive number")
		}
		return math.Log(arg), nil
	case "abs":
		return math.Abs(arg), nil
	default:
		return 0, fmt.Errorf("unknown function %q", name)
	}
}
