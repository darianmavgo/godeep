package css

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// CalcText gives each calculation in a declared value the text that scripts read
// back: simplified as far as that goes without an element, and in the order that
// css-values-4 has for it. calc(10px + 1em) is calc(1em + 10px) and
// calc(1px + 2px) is calc(3px). The rules, and where they stop, are those of
// Chromium 162's CSSMathExpressionNode. What it can't read stays as it is.
func CalcText(val string) string {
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
		case nameByte(c) || c == '\\':
			end := i
			for end < len(val) && (nameByte(val[end]) || val[end] == '\\') {
				end++
			}
			if end == len(val) || val[end] != '(' {
				i = end - 1
				continue
			}
			name := strings.ToLower(val[i:end])
			if !calcFuncs[name] {
				if i = end; name == "url" {
					i = closeParen(val, end)
				}
				continue
			}
			p := calcReader{s: val, i: end + 1}
			n := p.function(name, calcState{})
			if n == nil {
				i = closeParen(val, end)
				continue
			}
			out.WriteString(val[from:i])
			out.WriteString(n.outerText())
			from, i = p.i, p.i-1
		}
	}
	if from == 0 {
		return val
	}
	out.WriteString(val[from:])
	return out.String()
}

// calcFuncs are the functions of calculations that a value can have by themselves.
// random() is missing: its text names the property.
var calcFuncs = map[string]bool{
	"calc": true, "-webkit-calc": true, "min": true, "max": true, "clamp": true, "round": true, "mod": true, "rem": true,
	"sin": true, "cos": true, "tan": true, "asin": true, "acos": true, "atan": true, "atan2": true,
	"pow": true, "sqrt": true, "hypot": true, "log": true, "exp": true, "abs": true, "sign": true,
	"progress": true, "calc-size": true, "sibling-index": true, "sibling-count": true, "anchor": true, "anchor-size": true,
}

// calcKind is what a part of a calculation gives.
type calcKind uint8

const (
	calcOther calcKind = iota // nothing that a calculation can have
	calcNumber
	calcLength
	calcPercent
	calcLengthPercent
	calcAngle
	calcAnglePercent
	calcTime
	calcFrequency
	calcResolution
	calcBetween // a product of units, like 1px * 1px, that something else has to undo
	calcIdent
)

// calcType is the powers of the units in a calculation, by the kinds in calcBases.
type calcType struct {
	pow  [6]int8
	hint int8 // what percentages are of, 1 + its place in calcBases; 0: not known
	bad  bool
}

// calcBases has percentages last, as category needs it.
var calcBases = [6]calcKind{calcLength, calcAngle, calcTime, calcFrequency, calcResolution, calcPercent}

const calcPercentAt = 5

func calcTypeOfKind(k calcKind) (t calcType) {
	switch k {
	case calcLengthPercent:
		k, t.hint = calcLength, 1
	case calcAnglePercent:
		k, t.hint = calcAngle, 2
	}
	if i := slices.Index(calcBases[:], k); i >= 0 {
		t.pow[i] = 1
	}
	return t
}

func (t calcType) kind() calcKind {
	if t.bad {
		return calcOther
	}
	at, sum := 0, int8(0)
	for i, p := range t.pow {
		if p == 0 {
			continue
		}
		if sum != 0 {
			if i != calcPercentAt {
				return calcBetween
			}
			sum += p // the percentages must be of the other one
			break
		}
		at, sum = i, sum+p
	}
	switch {
	case sum == 0:
		return calcNumber
	case sum != 1:
		return calcBetween
	case t.hint == 0:
		return calcBases[at]
	case t.pow[0] != 0:
		return calcLengthPercent
	case t.pow[1] != 0:
		return calcAnglePercent
	}
	return calcOther
}

// guess is the hint, or what it must be.
func (t calcType) guess() int8 {
	if t.hint != 0 || t.pow[calcPercentAt] == 0 {
		return t.hint
	}
	hint := int8(0)
	for i, p := range t.pow[:calcPercentAt] {
		if p != 0 {
			if hint != 0 {
				return 0
			}
			hint = int8(i) + 1
		}
	}
	return hint
}

func (t calcType) hinted(hint int8) calcType {
	if t.hint != 0 || hint == 0 {
		return t
	}
	t.hint = hint
	if i := hint - 1; i != calcPercentAt {
		t.pow[i] += t.pow[calcPercentAt]
		t.pow[calcPercentAt] = 0
	}
	return t
}

func (t calcType) plus(u calcType) calcType {
	if t.hint != 0 && u.hint != 0 && t.hint != u.hint {
		return calcType{bad: true}
	}
	t, u = t.hinted(u.hint), u.hinted(t.hint)
	if t == u {
		return t
	}
	if t.pow[calcPercentAt] == 0 && u.pow[calcPercentAt] == 0 {
		return calcType{bad: true}
	}
	for hint := range int8(calcPercentAt) {
		if a, b := t.hinted(hint+1), u.hinted(hint+1); a == b {
			return a
		}
	}
	return calcType{bad: true}
}

func (t calcType) times(u calcType) calcType {
	if t.hint != 0 && u.hint != 0 && t.hint != u.hint {
		return calcType{bad: true}
	}
	t, u = t.hinted(u.hint), u.hinted(t.hint)
	for i := range t.pow {
		t.pow[i] += u.pow[i]
	}
	return t
}

func (t calcType) inverse() calcType {
	for i := range t.pow {
		t.pow[i] = -t.pow[i]
	}
	return t
}

// calcUnits are the units with what they are in the first of their kind, which they
// become at once. The rest are lengths that need an element.
var calcUnits = map[string]struct {
	kind calcKind
	unit string
	by   float64
}{
	"px": {calcLength, "px", 1}, "cm": {calcLength, "px", 96 / 2.54}, "mm": {calcLength, "px", 96 / 25.4}, "q": {calcLength, "px", 96 / 25.4 / 4},
	"in": {calcLength, "px", 96}, "pt": {calcLength, "px", 96.0 / 72}, "pc": {calcLength, "px", 16},
	"deg": {calcAngle, "deg", 1}, "rad": {calcAngle, "deg", 180 / math.Pi}, "grad": {calcAngle, "deg", 0.9}, "turn": {calcAngle, "deg", 360},
	"s": {calcTime, "s", 1}, "ms": {calcTime, "s", 0.001}, "hz": {calcFrequency, "hz", 1}, "khz": {calcFrequency, "hz", 1000},
	"dppx": {calcResolution, "dppx", 1}, "x": {calcResolution, "dppx", 1}, "dpi": {calcResolution, "dppx", 1.0 / 96}, "dpcm": {calcResolution, "dppx", 2.54 / 96},
}

var calcRelative = func() map[string]bool {
	m := map[string]bool{}
	for u := range strings.FieldsSeq("em ex ch ic lh cap rcap rlh rem rex rch ric cqw cqh cqi cqb cqmin cqmax") {
		m[u] = true
	}
	for _, a := range []string{"", "s", "l", "d"} {
		for _, b := range []string{"vw", "vh", "vi", "vb", "vmin", "vmax"} {
			m[a+b] = true
		}
	}
	return m
}()

// calcNode is a number, an operation of others, or a word or function that stands for
// itself.
type calcNode struct {
	op   string // "": a number; "word"; "+" "-" "*" "1/", or the name of a function
	v    float64
	unit string
	text string // of a word
	how  string // of round()
	args []*calcNode
	kind calcKind
	typ  calcType // of + - * and 1/
	// nested: there were parentheses around it. between: a product of units is in it.
	nested, between bool
}

func calcNum(v float64, unit string) *calcNode {
	n := &calcNode{v: v, unit: unit}
	switch u, ok := calcUnits[unit]; {
	case unit == "":
		n.kind = calcNumber
	case unit == "%":
		n.kind = calcPercent
	case ok:
		n.v, n.unit, n.kind = v*u.by, u.unit, u.kind
	case calcRelative[unit]:
		n.kind = calcLength
	default:
		return nil
	}
	return n
}

func (n *calcNode) num() bool     { return n.op == "" }
func (n *calcNode) sum() bool     { return n.op == "+" || n.op == "-" }
func (n *calcNode) product() bool { return n.op == "*" }

func (n *calcNode) copy() *calcNode {
	c := *n
	c.nested = false
	return &c
}

func (n *calcNode) typeOf() calcType {
	if n.sum() || n.product() || n.op == "1/" {
		return n.typ
	}
	t := calcTypeOfKind(n.kind)
	if len(n.args) == 0 || n.kind != calcNumber {
		return t
	}
	of := n.args[0].typeOf()
	for _, a := range n.args[1:] {
		if of = of.plus(a.typeOf()); of.bad {
			return t
		}
	}
	t.hint = of.guess()
	return t
}

func calcTypeOf(a, b *calcNode, op string) calcType {
	if a.op == "calc-size" || b.op == "calc-size" {
		return calcType{bad: true}
	}
	switch op {
	case "*":
		return a.typeOf().times(b.typeOf())
	case "/":
		return a.typeOf().times(b.typeOf().inverse())
	}
	return a.typeOf().plus(b.typeOf())
}

// known reports whether each of args has a value without an element.
func calcKnown(args ...*calcNode) bool {
	for _, a := range args {
		if !a.num() || a.kind == calcPercent || calcRelative[a.unit] {
			return false
		}
	}
	return true
}

// calcSame is the kind of all args together, or calcOther.
func calcSame(args []*calcNode) calcKind {
	for _, a := range args {
		if a.op == "calc-size" {
			return calcOther
		}
	}
	if len(args) == 1 {
		return args[0].kind
	}
	for _, a := range args {
		if a.kind == calcOther || a.kind == calcIdent || a.kind == calcBetween {
			return calcOther
		}
	}
	t := args[0].typeOf()
	for _, a := range args[1:] {
		if t = t.plus(a.typeOf()); t.bad {
			return calcOther
		}
	}
	return t.kind()
}

// calcRaw is a op b as it is.
func calcRaw(a, b *calcNode, op string) *calcNode {
	t := calcTypeOf(a, b, op)
	kind := t.kind()
	if kind == calcOther {
		return nil
	}
	if op == "/" {
		b = calcInverse(b)
		if a.num() && a.unit == "" && a.v == 1 {
			return b
		}
		op = "*"
	}
	return &calcNode{op: op, args: []*calcNode{a, b}, kind: kind, typ: t, between: kind == calcBetween || a.between || b.between}
}

func calcInverse(a *calcNode) *calcNode {
	switch {
	case a.num() && a.unit == "" && a.v != 0:
		return calcNum(1/a.v, "")
	case a.op == "1/":
		return a.args[0].copy()
	}
	n := &calcNode{op: "1/", args: []*calcNode{a}, typ: a.typeOf().inverse(), kind: calcNumber}
	if a.kind != calcNumber {
		n.kind = calcBetween
	}
	n.between = n.typ.kind() == calcBetween || a.between
	return n
}

func calcDo(a, b float64, op string) float64 {
	switch {
	case math.IsNaN(a):
		return a
	case math.IsNaN(b):
		return b
	}
	switch op {
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	}
	return a / b
}

// calcOp is a op b, simplified if it can be.
func calcOp(a, b *calcNode, op string) *calcNode {
	if a.kind == calcIdent || b.kind == calcIdent {
		return nil
	}
	if n, ok := calcSpread(a, b, op); ok {
		return n
	}
	if !a.num() || !b.num() || (op == "*" || op == "/") && a.unit != "" && b.unit != "" || calcTypeOf(a, b, op).kind() == calcBetween {
		return calcRaw(a, b, op)
	}
	switch {
	case a.unit == b.unit && (a.unit == "" || op == "+" || op == "-"):
		return calcNum(calcDo(a.v, b.v, op), a.unit)
	case op == "+" || op == "-":
	case b.unit == "":
		return calcNum(calcDo(a.v, b.v, op), a.unit)
	case op == "/":
		return nil
	case a.unit == "":
		return calcNum(calcDo(b.v, a.v, op), b.unit)
	}
	return calcRaw(a, b, op)
}

// calcSpread is (a + b) * 2 as a * 2 + b * 2, and the same the other way round.
func calcSpread(a, b *calcNode, op string) (*calcNode, bool) {
	if op != "*" && op != "/" || a.kind == calcBetween || b.kind == calcBetween {
		return nil, false
	}
	plain := func(n *calcNode) bool { return n.sum() && n.args[0].num() && n.args[1].num() }
	var x, y *calcNode
	var sum string
	switch {
	case plain(a) && b.num() && b.unit == "":
		x, y, sum = calcOp(a.args[0], b, op), calcOp(a.args[1], b, op), a.op
	case plain(b) && a.num() && a.unit == "" && op == "*":
		x, y, sum = calcOp(a, b.args[0], op), calcOp(a, b.args[1], op), b.op
	default:
		return nil, false
	}
	if x == nil || y == nil {
		return nil, true
	}
	n := calcOp(x, y, sum)
	if n != nil {
		n.nested = true
	}
	return n, true
}

// calcTerm is a part of a sum or a product, with what is before it.
type calcTerm struct {
	op string
	n  *calcNode
}

// terms are the parts of the sum or product n, of those in it too.
func (n *calcNode) terms() (all []calcTerm) {
	var walk func(n *calcNode, op string, nested bool)
	walk = func(n *calcNode, op string, nested bool) {
		if n.between || op == "*" && !n.product() || op != "*" && !n.sum() {
			all = append(all, calcTerm{op, n})
			return
		}
		nested = nested || n.nested
		second := n.op
		if nested && op == "-" { // a - (b + c)
			if n.op == "+" {
				second = "-"
			} else {
				second = "+"
			}
		}
		walk(n.args[0], op, nested)
		walk(n.args[1], second, nested)
	}
	first := "+"
	if n.product() {
		first = "*"
	}
	walk(n, first, false)
	return all
}

// signed is the first term of a sum by itself.
func (t calcTerm) signed() *calcNode {
	if t.op == "-" && t.n.num() {
		return calcNum(-t.n.v, t.n.unit)
	}
	return t.n
}

// calcTogether adds up what has the same unit in the sum or product n.
func calcTogether(n *calcNode) *calcNode {
	if n == nil || n.between || !n.sum() && !n.product() {
		return n
	}
	times, all := n.product(), n.terms()
	by := map[string]float64{}
	for _, t := range all {
		if !t.n.num() {
			continue
		}
		v := t.n.v
		if t.op == "-" {
			v = -v
		}
		if old, ok := by[t.n.unit]; ok && times {
			v *= old
		} else if ok {
			v += old
		}
		by[t.n.unit] = v
	}
	factor := 1.0
	if v, ok := by[""]; ok && times {
		factor = v
	}
	var out *calcNode
	used := map[string]bool{}
	for _, t := range all {
		if t.n.num() {
			if times && t.n.unit == "" || used[t.n.unit] {
				continue
			}
			used[t.n.unit] = true
			v := by[t.n.unit]
			switch {
			case times:
				v, factor = v*factor, 1
			case math.Signbit(v):
				t.op, v = "-", math.Abs(v)
			default:
				t.op = "+"
			}
			t.n = calcNum(v, t.n.unit)
		}
		if out == nil {
			out = t.signed().copy()
		} else if out = calcOp(out, t.n, t.op); out == nil {
			return nil
		}
	}
	if out == nil {
		out = calcNum(factor, "")
	} else if factor != 1 {
		if out = calcOp(out, calcNum(factor, ""), "*"); out == nil {
			return nil
		}
	}
	out.nested = true
	return out
}

// sorted has the terms of n in the order in which they are written.
func (n *calcNode) sorted() []calcTerm {
	all := n.terms()
	rank := func(t calcTerm) (int, string) {
		switch {
		case !t.n.num():
			return 3, ""
		case t.n.unit == "":
			return 0, ""
		case t.n.unit == "%":
			return 1, ""
		}
		return 2, t.n.unit
	}
	slices.SortStableFunc(all, func(a, b calcTerm) int {
		i, u := rank(a)
		j, v := rank(b)
		if i != j {
			return i - j
		}
		return strings.Compare(u, v)
	})
	return all
}

func calcNumText(v float64, unit string) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		s := "infinity"
		if math.IsNaN(v) {
			s = "NaN"
		} else if v < 0 {
			s = "-infinity"
		}
		if unit != "" {
			s += " * 1" + unit
		}
		return s
	case v == math.Trunc(v) && math.Abs(v) <= 999999:
		return strconv.Itoa(int(v)) + unit
	}
	s := strconv.FormatFloat(v, 'g', 6, 64)
	return s + unit
}

// outerText is the text of n as a value.
func (n *calcNode) outerText() string {
	s := n.String()
	switch n.op {
	case "", "+", "-", "*", "1/", "word", "sin", "cos", "tan", "asin", "acos", "atan", "atan2", "pow", "sqrt", "log", "exp":
		if s[0] == '(' {
			return "calc" + s
		}
		return "calc(" + s + ")"
	}
	return s
}

// inner is the text of n where a function has parentheses around it already.
func (n *calcNode) inner() string {
	if s := n.String(); s[0] == '(' {
		return s[1 : len(s)-1]
	} else {
		return s
	}
}

func (n *calcNode) String() string {
	var b strings.Builder
	switch n.op {
	case "":
		return calcNumText(n.v, n.unit)
	case "word", "self":
		return n.text
	case "1/":
		return "(1 / " + n.args[0].String() + ")"
	case "+", "-", "*":
		terms := n.sorted()
		if len(terms) == 1 {
			terms = []calcTerm{{"*", n.args[0]}, {n.op, n.args[1]}}
		}
		b.WriteString("(" + terms[0].signed().String())
		for _, t := range terms[1:] {
			if t.op == "*" && t.n.op == "1/" {
				b.WriteString(" / " + t.n.args[0].String())
				continue
			}
			if t.op != "*" && t.n.num() && t.n.v < 0 {
				t.n = calcNum(-t.n.v, t.n.unit)
				if t.op == "+" {
					t.op = "-"
				} else {
					t.op = "+"
				}
			}
			b.WriteString(" " + t.op + " " + t.n.String())
		}
		b.WriteString(")")
		return b.String()
	}
	b.WriteString(n.op + "(")
	if n.how != "" && n.how != "nearest" {
		b.WriteString(n.how + ", ")
	}
	args := n.args
	if n.op == "round" && args[0].kind == calcNumber && args[1].num() && args[1].unit == "" && args[1].v == 1 {
		args = args[:1]
	}
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.inner())
	}
	b.WriteString(")")
	return b.String()
}

// calcState is what can be in the calculation that is read.
type calcState struct {
	depth      int
	size, none bool // the words of calc-size() and clamp()
}

const calcMaxDepth = 100

type calcReader struct {
	s string
	i int
}

func (p *calcReader) space() bool {
	from := p.i
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			p.i++
		case strings.HasPrefix(p.s[p.i:], "/*"):
			end := strings.Index(p.s[p.i+2:], "*/")
			if end < 0 {
				p.i = len(p.s)
				return true
			}
			p.i += end + 4
		default:
			return p.i > from
		}
	}
	return p.i > from
}

func (p *calcReader) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

// end reads the parenthesis that ends a function, which may be missing at the very end.
func (p *calcReader) end() bool {
	p.space()
	if p.i == len(p.s) {
		return true
	}
	if p.s[p.i] != ')' {
		return false
	}
	p.i++
	return true
}

func (p *calcReader) atEnd() bool { return p.i == len(p.s) || p.s[p.i] == ')' }

func (p *calcReader) comma() bool {
	if p.space(); p.peek() != ',' {
		return false
	}
	p.i++
	p.space()
	return true
}

// word is the name that is next, in small letters.
func (p *calcReader) word() string {
	i := p.i
	if i < len(p.s) && (p.s[i] >= '0' && p.s[i] <= '9' || p.s[i] == '-' && i+1 < len(p.s) && p.s[i+1] >= '0' && p.s[i+1] <= '9') {
		return ""
	}
	for i < len(p.s) && nameByte(p.s[i]) {
		i++
	}
	if i < len(p.s) && p.s[i] == '(' {
		return ""
	}
	return dom.SmallName(p.s[p.i:i]) // as long as it was
}

// expression is a sum with all that is in it.
func (p *calcReader) expression(st calcState) *calcNode {
	if st.depth++; st.depth > calcMaxDepth {
		return nil
	}
	p.space()
	n, space := p.products(st)
	depth := st.depth + 1
	for n != nil {
		c := p.peek()
		if c != '+' && c != '-' {
			break
		}
		if !space {
			return nil // 1px+ 2px
		}
		if p.i++; !p.space() {
			return nil // 1px +2px
		}
		var b *calcNode
		if b, space = p.products(st); b == nil {
			return nil
		}
		if n = calcOp(n, b, string(c)); n == nil {
			return nil
		}
		if depth = calcDepth(n, depth, st); depth > calcMaxDepth {
			return nil
		}
	}
	if n != nil && n.sum() {
		n = calcTogether(n)
	}
	return n
}

func calcDepth(n *calcNode, depth int, st calcState) int {
	if len(n.args) > 0 {
		return depth + 1
	}
	return st.depth + 1
}

func (p *calcReader) products(st calcState) (n *calcNode, space bool) {
	n, space = p.term(st)
	depth := st.depth + 1
	for n != nil {
		c := p.peek()
		if c != '*' && c != '/' {
			break
		}
		p.i++
		p.space()
		var b *calcNode
		if b, space = p.term(st); b == nil {
			return nil, false
		}
		if n = calcOp(n, b, string(c)); n == nil {
			return nil, false
		}
		if depth = calcDepth(n, depth, st); depth > calcMaxDepth {
			return nil, false
		}
	}
	if n != nil && n.product() {
		n = calcTogether(n)
	}
	return n, space
}

func (p *calcReader) term(st calcState) (n *calcNode, space bool) {
	if p.peek() == '(' {
		p.i++
		n = p.inParens(st)
	} else if l := numberLen(p.s[p.i:]); l > 0 {
		v, err := strconv.ParseFloat(p.s[p.i:p.i+l], 64)
		if err != nil && !math.IsInf(v, 0) {
			return nil, false
		}
		p.i += l
		from := p.i
		if p.peek() == '%' {
			p.i++
		} else {
			for p.i < len(p.s) && nameByte(p.s[p.i]) {
				p.i++
			}
		}
		n = calcNum(v, strings.ToLower(p.s[from:p.i]))
	} else {
		from := p.i
		for p.i < len(p.s) && nameByte(p.s[p.i]) {
			p.i++
		}
		name := strings.ToLower(p.s[from:p.i])
		if name == "" {
			return nil, false
		}
		if p.peek() != '(' {
			n = calcWord(name, st)
		} else if p.i++; name == "calc" {
			n = p.inParens(st)
		} else if calcFuncs[name] {
			n = p.function(name, st)
		}
	}
	if n == nil {
		return nil, false
	}
	return n, p.space()
}

func (p *calcReader) inParens(st calcState) *calcNode {
	n := p.expression(st)
	if n == nil || n.kind == calcIdent || !p.end() {
		return nil
	}
	n.nested = true
	return n
}

func calcWord(name string, st calcState) *calcNode {
	switch name {
	case "infinity":
		return calcNum(math.Inf(1), "")
	case "-infinity":
		return calcNum(math.Inf(-1), "")
	case "nan":
		return calcNum(math.NaN(), "")
	case "pi":
		return calcNum(math.Pi, "")
	case "e":
		return calcNum(math.E, "")
	case "size":
		if st.size {
			return &calcNode{op: "word", text: name, kind: calcLengthPercent}
		}
	case "none":
		if st.none {
			return &calcNode{op: "word", text: name, kind: calcIdent}
		}
	case "alpha", "r", "g", "b", "h", "s", "l", "w", "a", "c", "x", "y", "z": // of a relative color
		return &calcNode{op: "word", text: name, kind: calcNumber}
	}
	return nil
}

// function reads what is in the parentheses of the function name, and the one that
// ends it.
func (p *calcReader) function(name string, st calcState) *calcNode {
	st.none = false
	from := p.i
	p.space()
	least, most := 1, 1
	switch name {
	case "anchor", "anchor-size":
		return p.anchor(name)
	case "sibling-index", "sibling-count":
		if !p.end() {
			return nil
		}
		return &calcNode{op: "self", text: name + "()", kind: calcNumber}
	case "calc-size":
		return p.calcSize(st)
	case "min", "max", "hypot":
		most = math.MaxInt
	case "clamp":
		least, most, st.none = 3, 3, true
	case "progress":
		least, most = 3, 3
	case "pow", "mod", "rem", "atan2":
		least, most = 2, 2
	case "log":
		most = 2
	case "round":
		most = 2
	}
	how := ""
	if name == "round" {
		how = "nearest"
		switch w := p.word(); w {
		case "nearest", "up", "down", "to-zero":
			how = w
			if p.i += len(w); !p.comma() {
				return nil
			}
		}
	}
	var args []*calcNode
	for p.space(); !p.atEnd() && len(args) < most; p.space() {
		if len(args) > 0 && !p.comma() {
			return nil
		}
		a := p.expression(st)
		if a == nil {
			return nil
		}
		args = append(args, a)
	}
	if len(args) < least || !p.end() || p.i <= from && p.i < len(p.s) {
		return nil
	}
	return calcCall(name, how, args)
}

func (p *calcReader) calcSize(st calcState) *calcNode {
	var basis *calcNode
	w := p.word()
	switch w {
	case "any", "auto", "content", "min-content", "max-content", "fit-content", "stretch", "-webkit-fill-available", "-webkit-min-content", "-webkit-max-content", "-webkit-fit-content", "min-intrinsic", "intrinsic":
		p.i += len(w)
		basis = &calcNode{op: "word", text: w, kind: calcLengthPercent}
	default:
		if basis = p.expression(st); basis == nil {
			return nil
		}
	}
	if !p.comma() {
		return nil
	}
	st.size = w != "any"
	size := p.expression(st)
	if size == nil || !p.end() || size.op == "calc-size" {
		return nil
	}
	for _, n := range []*calcNode{basis, size} {
		if n.kind != calcLength && n.kind != calcPercent && n.kind != calcLengthPercent {
			return nil
		}
	}
	return &calcNode{op: "calc-size", args: []*calcNode{basis, size}, kind: calcLengthPercent}
}

// anchor reads anchor() and anchor-size(). They stay as they are, but for the order
// of what is in them and the length that stands in for them.
func (p *calcReader) anchor(name string) *calcNode {
	var of, side string
	for p.space(); !p.atEnd() && p.peek() != ','; p.space() {
		from := p.i
		w := p.word()
		switch {
		case strings.HasPrefix(w, "--") && of == "":
			p.i += len(w)
			of = p.s[from:p.i]
		case w != "" && side == "":
			p.i += len(w)
			side = w
		case w == "" && side == "" && name == "anchor":
			n, _ := p.term(calcState{})
			if n == nil || n.kind != calcPercent {
				return nil
			}
			if side = n.String(); !n.num() || p.s[from] == 'c' {
				side = n.outerText()
			}
		case w == "" && side == "" && of == "":
			back := p.fallback()
			if back == nil || !p.end() {
				return nil
			}
			return &calcNode{op: "self", text: name + "(" + back.text + ")", kind: back.kind}
		default:
			return nil
		}
	}
	text, kind := strings.TrimSpace(of+" "+side), calcLength
	if name == "anchor" && side == "" {
		return nil
	}
	if p.peek() == ',' {
		p.i++
		p.space()
		back := p.fallback()
		if back == nil {
			return nil
		}
		text, kind = text+", "+back.text, back.kind
	}
	if !p.end() {
		return nil
	}
	return &calcNode{op: "self", text: name + "(" + text + ")", kind: kind}
}

// fallback is the length or percentage at the end of an anchor function, with its text.
func (p *calcReader) fallback() *calcNode {
	from, plain := p.i, numberLen(p.s[p.i:]) > 0
	n, _ := p.term(calcState{})
	if n == nil || p.s[from] == '(' {
		return nil
	}
	if plain && n.kind == calcNumber && n.v == 0 {
		n.kind, n.unit = calcLength, "px"
	}
	switch n.kind {
	case calcLength:
	case calcPercent, calcLengthPercent:
		n.kind = calcLengthPercent
	default:
		return nil
	}
	if n.text = n.outerText(); plain {
		l := numberLen(p.s[from:])
		end := from + l
		for end < len(p.s) && (nameByte(p.s[end]) || p.s[end] == '%') {
			end++
		}
		v, _ := strconv.ParseFloat(p.s[from:from+l], 64)
		if n.text = calcNumText(v, strings.ToLower(p.s[from+l:end])); end == from+l {
			n.text += "px"
		}
	}
	return n
}

// calcCall is the function name of args: its result if that is known, or the call.
func calcCall(name, how string, args []*calcNode) *calcNode {
	a := args[0]
	kind := a.kind
	unit := a.unit
	switch name {
	case "calc", "-webkit-calc":
		if a.op == "calc-size" {
			return nil
		}
		return a
	case "clamp":
		none := func(n *calcNode) bool { return n.kind == calcIdent }
		switch lo, v, hi := args[0], args[1], args[2]; {
		case none(v):
			return nil
		case none(lo) && none(hi):
			return v.copy()
		case none(lo):
			return calcCall("min", "", []*calcNode{v.copy(), hi.copy()})
		case none(hi):
			return calcCall("max", "", []*calcNode{lo.copy(), v.copy()})
		}
		kind = calcSame(args)
	case "min", "max", "hypot":
		kind = calcSame(args)
	case "round":
		if len(args) == 1 {
			if kind != calcNumber {
				return nil
			}
			args = append(args, calcNum(1, ""))
		}
		kind = calcSame(args)
	case "mod", "rem":
		kind = calcSame(args)
	case "sin", "cos", "tan":
		if kind != calcNumber && kind != calcAngle {
			return nil
		}
		kind, unit = calcNumber, ""
	case "asin", "acos", "atan":
		if kind != calcNumber {
			return nil
		}
		kind, unit = calcAngle, "deg"
	case "atan2":
		if kind != args[1].kind {
			return nil
		}
		kind, unit = calcAngle, "deg"
	case "pow":
		if kind = calcSame(args); kind != calcNumber {
			return nil
		}
	case "log":
		if kind != calcNumber || args[len(args)-1].kind != calcNumber {
			return nil
		}
	case "sqrt", "exp":
		if a.op == "calc-size" || kind == calcBetween || calcKnown(a) && kind != calcNumber {
			return nil
		}
		if name == "exp" {
			kind = calcNumber
		}
	case "abs", "sign":
		if a.op == "calc-size" || kind == calcBetween {
			return nil
		}
		if name == "sign" {
			kind, unit = calcNumber, ""
		}
	case "progress":
		if a.op == "calc-size" || kind == calcBetween || kind != args[1].kind || kind != args[2].kind {
			return nil
		}
		kind, unit = calcNumber, ""
		if a.num() && args[1].num() && args[2].num() && a.unit == args[1].unit && a.unit == args[2].unit {
			v := (a.v - args[1].v) / (args[2].v - args[1].v)
			if !math.IsNaN(v) {
				v = max(0, min(1, v))
			}
			return calcNum(v, "")
		}
		return &calcNode{op: name, args: args, kind: kind}
	}
	if kind == calcOther {
		return nil
	}
	if calcKnown(args...) {
		vals := make([]float64, len(args))
		for i, a := range args {
			vals[i] = a.v
			if a.kind == calcNumber && (name == "sin" || name == "cos" || name == "tan") {
				vals[i] *= 180 / math.Pi
			}
		}
		return calcNum(calcValue(name, how, vals), unit)
	}
	if len(args) == 1 && (name == "min" || name == "max") {
		return a.copy()
	}
	return &calcNode{op: name, how: how, args: args, kind: kind}
}

// calcValue is the function name of v, angles in degrees.
func calcValue(name, how string, v []float64) float64 {
	for _, x := range v {
		if math.IsNaN(x) {
			return x
		}
	}
	a, b := v[0], 0.0
	if len(v) > 1 {
		b = v[1]
	}
	const deg = 180 / math.Pi
	switch name {
	case "min":
		return slices.MinFunc(v, calcOrder)
	case "max":
		return slices.MaxFunc(v, calcOrder)
	case "clamp":
		return math.Max(a, math.Min(b, v[2]))
	case "round", "mod", "rem":
		if name != "round" {
			how = name
		}
		return calcStep(how, a, b)
	case "sin", "cos", "tan":
		return calcTrig(name, a)
	case "asin":
		return math.Asin(a) * deg
	case "acos":
		return math.Acos(a) * deg
	case "atan":
		return math.Atan(a) * deg
	case "atan2":
		return math.Atan2(a, b) * deg
	case "pow":
		if math.Abs(a) == 1 && math.IsInf(b, 0) {
			return math.NaN()
		}
		return math.Pow(a, b)
	case "sqrt":
		return math.Sqrt(a)
	case "hypot":
		h := 0.0
		for _, x := range v {
			h = math.Hypot(h, x)
		}
		return h
	case "log":
		switch {
		case len(v) > 1 && b == 1:
			return math.NaN()
		case a == 1:
			return 0
		case len(v) > 1:
			return math.Log2(a) / math.Log2(b)
		}
		return math.Log(a)
	case "exp":
		return math.Exp(a)
	case "abs":
		return math.Abs(a)
	case "sign":
		switch {
		case a > 0:
			return 1
		case a < 0:
			return -1
		}
	}
	return a
}

// calcOrder has -0 before 0.
func calcOrder(a, b float64) int {
	switch {
	case a < b || a == 0 && b == 0 && math.Signbit(a) && !math.Signbit(b):
		return -1
	case a > b || a == 0 && b == 0 && math.Signbit(b) && !math.Signbit(a):
		return 1
	}
	return 0
}

func calcTrig(name string, a float64) float64 {
	if name == "tan" {
		if n := a / 45; math.Abs(a) < 90000000 && n == math.Trunc(n) {
			return [8]float64{0, 1, math.Inf(1), -1, 0, 1, math.Inf(-1), -1}[int(n)&7]
		}
		return math.Tan(a * math.Pi / 180)
	}
	if n := a / 90; math.Abs(a) < 90000000 && n == math.Trunc(n) {
		k := int(n)
		if name == "cos" {
			k++
		}
		return [4]float64{0, 1, 0, -1}[k&3]
	}
	if name == "cos" {
		return math.Cos(a * math.Pi / 180)
	}
	return math.Sin(a * math.Pi / 180)
}

// calcStep is round(how, a, b), mod(a, b) or rem(a, b).
func calcStep(how string, a, b float64) float64 {
	round := how != "mod" && how != "rem"
	switch {
	case b == 0 || math.IsInf(a, 0) && math.IsInf(b, 0):
		return math.NaN()
	case round && (math.IsInf(a, 0) || math.Mod(a, b) == 0):
		return a
	case !round && math.IsInf(a, 0):
		return math.NaN()
	}
	left := math.Mod(a, b) // has the sign of a
	switch how {
	case "rem":
		return left
	case "mod":
		switch {
		case math.IsInf(b, 0) && math.Signbit(a) != math.Signbit(b):
			return math.NaN()
		case left == 0:
			return math.Copysign(0, b)
		case math.Signbit(left) != math.Signbit(b):
			return left + b
		}
		return left
	}
	if math.IsInf(b, 0) {
		switch {
		case how == "up" && a > 0:
			return math.Inf(1)
		case how == "down" && a < 0:
			return math.Inf(-1)
		}
		return math.Copysign(0, a)
	}
	// The multiples of b around a, from small to large without its sign.
	rest, step := math.Abs(left), math.Abs(b)
	near := math.Abs(a) - rest
	far := near + step
	below, above := near, far
	if a < 0 {
		below, above = -far, -near
	}
	switch how {
	case "up":
		return above
	case "down":
		return below
	case "to-zero":
		return math.Copysign(near, a)
	}
	switch {
	case rest < step/2 || a < 0 && rest == step/2:
		return math.Copysign(near, a)
	}
	return math.Copysign(far, a)
}
