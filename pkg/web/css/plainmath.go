package css

import (
	"math"
	"strconv"
	"strings"
)

// What a calculation gives, if it isn't a length that depends on the element.
type sumKind uint8

const (
	sumNumber  sumKind = iota
	sumPercent         // in hundredths, as it is written
	sumAngle           // in radians
	sumTime            // in seconds
	sumPixels          // only on the way: a length by itself is left as it is
)

type sum struct {
	v    float64
	kind sumKind
}

// wholeProps are the properties whose numbers are whole ones.
var wholeProps = map[string]bool{
	"z-index": true, "order": true, "column-count": true, "columns": true, "orphans": true, "widows": true, "-webkit-line-clamp": true, "line-clamp": true,
	"grid-row": true, "grid-column": true, "grid-area": true, "grid-row-start": true, "grid-row-end": true, "grid-column-start": true, "grid-column-end": true,
	"grid-template-columns": true, "grid-template-rows": true, "grid-template": true, "grid": true,
}

// numberRange is what the results of calculations are held to.
var numberRange = map[string][2]float64{
	"font-weight": {1, 1000}, "opacity": {0, 1}, "flex-grow": {0, math.MaxFloat32}, "flex-shrink": {0, math.MaxFloat32},
	"line-height": {0, math.MaxFloat32}, "tab-size": {0, math.MaxFloat32}, "column-count": {1, math.MaxInt32}, "orphans": {1, math.MaxInt32}, "widows": {1, math.MaxInt32},
	"fill-opacity": {0, 1}, "stroke-opacity": {0, 1}, "animation-iteration-count": {0, math.MaxFloat32}, "transition-duration": {0, math.MaxFloat32}, "animation-duration": {0, math.MaxFloat32},
}

// plainMath puts in place of each calculation in a value the number, the
// percentage, the angle or the time that comes out. The ones that give lengths
// stay.
func plainMath(prop, val string) string {
	if strings.IndexByte(val, '(') < 0 {
		return val
	}
	var out strings.Builder
	from := 0
	for i := 0; i < len(val); i++ {
		switch c := val[i]; {
		case c == '"' || c == '\'':
			for i++; i < len(val) && val[i] != c; i++ {
				if val[i] == '\\' {
					i++
				}
			}
		case nameByte(c) && (i == 0 || !nameByte(val[i-1])):
			end := i
			for end < len(val) && nameByte(val[end]) {
				end++
			}
			if end == len(val) || val[end] != '(' {
				i = end - 1
				continue
			}
			name := strings.ToLower(val[i:end])
			if !mathNames[name] {
				if name == "url" || colorFuncs[name] != nil || strings.HasPrefix(name, "color") || name == "alpha" || name == "contrast-color" { // colors read their own
					i = closeParen(val, end)
				} else {
					i = end
				}
				continue
			}
			p := sumParser{s: val, i: i}
			s, ok := p.term()
			if !ok || s.kind == sumPixels || math.IsNaN(s.v) {
				i = closeParen(val, end) // what is in it is part of a length
				continue
			}
			out.WriteString(val[from:i])
			out.WriteString(s.text(prop))
			from, i = p.i, p.i-1
		}
	}
	if from == 0 {
		return val
	}
	out.WriteString(val[from:])
	return out.String()
}

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// closeParen is where the parenthesis that opens at i closes.
func closeParen(s string, i int) int {
	depth := 0
	for ; i < len(s); i++ {
		if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

func (s sum) text(prop string) string {
	v, unit := s.v, ""
	switch s.kind {
	case sumNumber:
		if wholeProps[prop] {
			v = math.Floor(v + 0.5)
			v = max(math.MinInt32, min(math.MaxInt32, v))
		}
	case sumPercent:
		unit = "%"
	case sumAngle:
		v, unit = v*180/math.Pi, "deg"
	case sumTime:
		unit = "s"
	}
	if r, ok := numberRange[prop]; ok {
		if s.kind == sumPercent {
			r[1] *= 100
		}
		v = max(r[0], min(r[1], v))
	}
	v = max(-math.MaxFloat32, min(math.MaxFloat32, v))
	if near := math.Round(v*1e9) / 1e9; math.Abs(v) < 1e6 {
		v = near // 0.1 + 0.2
	}
	return strconv.FormatFloat(v+0, 'f', -1, 64) + unit
}

var mathNames = map[string]bool{
	"calc": true, "-webkit-calc": true, "min": true, "max": true, "clamp": true, "round": true, "mod": true, "rem": true, "abs": true, "sign": true, "hypot": true,
	"sin": true, "cos": true, "tan": true, "asin": true, "acos": true, "atan": true, "atan2": true, "pow": true, "sqrt": true, "log": true, "exp": true, "progress": true,
}

// sumParser reads a calculation and works it out with its units.
type sumParser struct {
	s     string
	i     int
	loose bool // em and its like have the size they have where nothing is set
}

func (p *sumParser) space() (any bool) {
	for p.i < len(p.s) && strings.IndexByte(" \t\n\r\f", p.s[p.i]) >= 0 {
		p.i++
		any = true
	}
	return any
}

func (p *sumParser) sum() (sum, bool) {
	a, ok := p.product()
	for ok {
		at := p.i
		if !p.space() || p.i+1 >= len(p.s) || p.s[p.i] != '+' && p.s[p.i] != '-' || strings.IndexByte(" \t\n\r\f", p.s[p.i+1]) < 0 {
			p.i = at
			break
		}
		less := p.s[p.i] == '-'
		p.i++
		b, good := p.product()
		if !good || a.kind != b.kind {
			return a, false
		}
		if less {
			b.v = -b.v
		}
		a.v += b.v
	}
	return a, ok
}

func (p *sumParser) product() (sum, bool) {
	a, ok := p.term()
	for ok {
		at := p.i
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '*' && p.s[p.i] != '/' {
			p.i = at
			break
		}
		times := p.s[p.i] == '*'
		p.i++
		b, good := p.term()
		switch {
		case !good:
			return a, false
		case times && b.kind == sumNumber:
			a.v *= b.v
		case times && a.kind == sumNumber:
			a = sum{a.v * b.v, b.kind}
		case !times && b.kind == sumNumber:
			a.v /= b.v
		case !times && a.kind == b.kind && a.kind != sumPercent:
			a = sum{a.v / b.v, sumNumber}
		default:
			return a, false
		}
	}
	return a, ok
}

// closed is what is in parentheses.
func (p *sumParser) closed() bool {
	p.space()
	if p.i >= len(p.s) || p.s[p.i] != ')' {
		return false
	}
	p.i++
	return true
}

func (p *sumParser) term() (sum, bool) {
	p.space()
	if p.i >= len(p.s) {
		return sum{}, false
	}
	if p.s[p.i] == '(' {
		p.i++
		s, ok := p.sum()
		return s, ok && p.closed()
	}
	if n := numberLen(p.s[p.i:]); n > 0 {
		v, err := strconv.ParseFloat(p.s[p.i:p.i+n], 64)
		p.i += n
		at := p.i
		for p.i < len(p.s) && (nameByte(p.s[p.i]) || p.s[p.i] == '%') {
			p.i++
		}
		unit := strings.ToLower(p.s[at:p.i])
		if s, ok := unitOf(v, unit, err == nil); ok || !p.loose {
			return s, ok
		}
		if len(unit) > 2 && unit[:2] == "cq" { // of no container, which is of the window
			unit = strings.NewReplacer("cqi", "vw", "cqb", "vh", "cq", "v").Replace(unit)
		}
		one, ok := evalCalcExprVP("1"+unit, RootFontSize, 0, DefaultViewportW, DefaultViewportH)
		return sum{v * one, sumPixels}, ok
	}
	at := p.i
	for p.i < len(p.s) && nameByte(p.s[p.i]) {
		p.i++
	}
	name := strings.ToLower(p.s[at:p.i])
	if p.i < len(p.s) && p.s[p.i] == '(' && mathNames[name] {
		p.i++
		return p.call(name)
	}
	switch name {
	case "pi":
		return sum{math.Pi, sumNumber}, true
	case "e":
		return sum{math.E, sumNumber}, true
	case "nan":
		return sum{math.NaN(), sumNumber}, true
	case "infinity":
		return sum{math.Inf(1), sumNumber}, true
	case "-infinity":
		return sum{math.Inf(-1), sumNumber}, true
	}
	return sum{}, false
}

func unitOf(v float64, unit string, ok bool) (sum, bool) {
	switch unit {
	case "":
		return sum{v, sumNumber}, ok
	case "%":
		return sum{v, sumPercent}, ok
	case "s":
		return sum{v, sumTime}, ok
	case "ms":
		return sum{v / 1000, sumTime}, ok
	case "deg":
		return sum{v * math.Pi / 180, sumAngle}, ok
	case "grad":
		return sum{v * math.Pi / 200, sumAngle}, ok
	case "rad":
		return sum{v, sumAngle}, ok
	case "turn":
		return sum{v * 2 * math.Pi, sumAngle}, ok
	case "px", "pt", "pc", "in", "cm", "mm", "q":
		l, good := parseLen("1" + unit)
		return sum{v * l.Value, sumPixels}, ok && good
	}
	return sum{}, false
}

// numberLen is how long the number is that s begins with, 0 if with none.
func numberLen(s string) int {
	i, digits := 0, 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		digits++
	}
	if i+1 < len(s) && s[i] == '.' && s[i+1] >= '0' && s[i+1] <= '9' {
		for i++; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	if j := i + 1; i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && s[j] >= '0' && s[j] <= '9' {
			for ; j < len(s) && s[j] >= '0' && s[j] <= '9'; j++ {
			}
			i = j
		}
	}
	return i
}

// word reads w, if it is next.
func (p *sumParser) word(w string) bool {
	p.space()
	if rest := p.s[p.i:]; len(rest) <= len(w) || !strings.EqualFold(rest[:len(w)], w) || nameByte(rest[len(w)]) {
		return false
	}
	p.i += len(w)
	return true
}

// progress is how far v is on the way from a to b. It stays between 0 and 1
// unless free is set.
func progress(v, a, b float64, free bool) float64 {
	if a == b { // as Blink has it: v is before or after both
		switch {
		case v < a:
			v = math.Inf(-1)
		case v > a:
			v = math.Inf(1)
		default:
			return 0
		}
	} else {
		v = (v - a) / (b - a)
	}
	if free {
		return v
	}
	return max(0, min(1, v))
}

// call reads the arguments of a function and what comes after them.
func (p *sumParser) call(name string) (sum, bool) {
	how := ""
	if name == "round" {
		p.space()
		for _, w := range [...]string{"nearest", "up", "down", "to-zero"} {
			if rest := p.s[p.i:]; len(rest) > len(w) && strings.EqualFold(rest[:len(w)], w) && !nameByte(rest[len(w)]) {
				how = w
				p.i += len(w)
				if p.space(); p.i >= len(p.s) || p.s[p.i] != ',' {
					return sum{}, false
				}
				p.i++
				break
			}
		}
	}
	free := name == "progress" && p.word("no-clamp")
	var args []sum
	none := -1 // the limit that clamp leaves open
	for {
		var a sum
		var ok bool
		if name == "clamp" && len(args) != 1 && p.word("none") {
			if ok = true; len(args) == 0 {
				none, a.v = 0, math.Inf(-1)
			} else {
				a = sum{math.Inf(1), args[1].kind}
			}
		} else {
			a, ok = p.sum()
		}
		if !ok {
			return a, false
		}
		args = append(args, a)
		if p.space(); p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			continue
		}
		if !p.closed() {
			return a, false
		}
		break
	}
	if none == 0 && len(args) > 1 {
		args[0].kind = args[1].kind
	}
	a, same := args[0], true
	for _, b := range args {
		same = same && b.kind == a.kind
	}
	if !same {
		return a, false
	}
	n := len(args)
	switch name {
	case "calc", "-webkit-calc":
		return a, n == 1
	case "min", "max":
		for _, b := range args {
			if name == "min" {
				a.v = min(a.v, b.v)
			} else {
				a.v = max(a.v, b.v)
			}
		}
		return a, true
	case "clamp":
		if n != 3 {
			return a, false
		}
		a.v = max(a.v, min(args[1].v, args[2].v))
		return a, true
	case "progress":
		if n != 3 {
			return a, false
		}
		return sum{progress(a.v, args[1].v, args[2].v, free), sumNumber}, true
	case "round":
		if n == 1 && a.kind == sumNumber {
			args, n = append(args, sum{1, sumNumber}), 2
		}
		if n != 2 || args[1].v == 0 {
			return a, false
		}
		v := a.v / args[1].v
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
		a.v = v * args[1].v
		return a, true
	case "mod", "rem":
		if n != 2 || args[1].v == 0 {
			return a, false
		}
		b := args[1].v
		if a.v = math.Mod(a.v, b); name == "mod" && a.v != 0 && (a.v < 0) != (b < 0) {
			a.v += b
		}
		return a, true
	case "abs":
		a.v = math.Abs(a.v)
		return a, n == 1
	case "hypot":
		h := 0.0
		for _, b := range args {
			h = math.Hypot(h, b.v)
		}
		a.v = h
		return a, true
	case "atan2":
		return sum{math.Atan2(a.v, args[n-1].v), sumAngle}, n == 2
	case "sign":
		v, ok := mathOf(name, a.v)
		return sum{v, sumNumber}, ok && n == 1
	case "sin", "cos", "tan":
		v, ok := mathOf(name, a.v)
		return sum{v, sumNumber}, ok && n == 1 && (a.kind == sumNumber || a.kind == sumAngle)
	}
	if a.kind != sumNumber {
		return a, false
	}
	switch {
	case name == "pow" && n == 2:
		return sum{math.Pow(a.v, args[1].v), sumNumber}, true
	case name == "log" && n == 2:
		return sum{math.Log(a.v) / math.Log(args[1].v), sumNumber}, true
	case n != 1:
		return a, false
	}
	v, ok := mathOf(name, a.v)
	if name == "asin" || name == "acos" || name == "atan" {
		return sum{v, sumAngle}, ok
	}
	return sum{v, sumNumber}, ok
}

// propNames are the names of the properties, the shortest of each.
var propNames = func() (out [propCount]string) {
	for name, id := range propByName {
		if old := out[id]; old == "" || len(name) < len(old) || len(name) == len(old) && name < old {
			out[id] = name
		}
	}
	return out
}()
