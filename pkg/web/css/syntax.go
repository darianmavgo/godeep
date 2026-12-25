package css

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Syntax is what the values of a registered custom property look like: one of
// several parts. A nil one stands for "*", which takes anything.
type Syntax []SyntaxPart

// SyntaxPart is a type ("length") or a word, and how often it can come.
type SyntaxPart struct {
	Type   string // "" for a word
	Word   string
	Repeat byte // '+' for a list with spaces, '#' for one with commas
}

var syntaxTypes = map[string]bool{
	"length": true, "number": true, "percentage": true, "length-percentage": true, "color": true, "image": true, "url": true, "integer": true,
	"angle": true, "time": true, "resolution": true, "transform-function": true, "transform-list": true, "custom-ident": true, "string": true,
}

// TakesType reports whether v is one value of a type of the CSS specifications,
// such as "length". Package js sets it once, before any page is open.
var TakesType func(typ, v string) bool

// ParseSyntax reads a syntax descriptor, as Chromium's CSSSyntaxStringParser.
func ParseSyntax(s string) (Syntax, bool) {
	s = strings.Trim(s, " \t\n\r\f")
	if s == "*" {
		return nil, true
	}
	var out Syntax
	for one := range strings.SplitSeq(s, "|") {
		one = strings.Trim(one, " \t\n\r\f")
		if one == "" {
			return nil, false
		}
		p := SyntaxPart{}
		if last := one[len(one)-1]; last == '+' || last == '#' {
			p.Repeat, one = last, one[:len(one)-1]
		}
		if in, ok := strings.CutPrefix(one, "<"); ok {
			if in, ok = strings.CutSuffix(in, ">"); !ok || !syntaxTypes[in] || in == "transform-list" && p.Repeat != 0 {
				return nil, false
			}
			p.Type = in
		} else {
			word, rest := syntaxWord(one)
			if word == "" || rest != "" || parseWide(word) != notWide || strings.EqualFold(word, "default") {
				return nil, false
			}
			p.Word = word
		}
		out = append(out, p)
	}
	return out, true
}

// syntaxWord takes the identifier at the start of s, with its escapes read.
func syntaxWord(s string) (word, rest string) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '\\' {
			if i++; i == len(s) || s[i] == '\n' {
				return "", s
			}
			n, from := 0, i
			for i < len(s) && i < from+6 && strings.IndexByte("0123456789abcdefABCDEF", s[i]) >= 0 {
				d, _ := strconv.ParseUint(s[i:i+1], 16, 8)
				n = n*16 + int(d)
				i++
			}
			if i == from {
				b.WriteByte(s[i])
				i++
				continue
			}
			if n == 0 || n > 0x10ffff || n >= 0xd800 && n < 0xe000 {
				n = 0xfffd
			}
			b.WriteRune(rune(n))
			if i < len(s) && strings.IndexByte(" \t\n\r\f", s[i]) >= 0 {
				i++
			}
			continue
		}
		if !isNameByte(c) || i == 0 && c >= '0' && c <= '9' || i == 1 && s[0] == '-' && c >= '0' && c <= '9' {
			break
		}
		b.WriteByte(c)
		i++
	}
	if b.String() == "-" {
		return "", s
	}
	return b.String(), s[i:]
}

// Match finds the first part that takes v, and the values that v has by it.
func (syn Syntax) Match(v string) (part SyntaxPart, vals []string, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return part, nil, false
	}
	for _, p := range syn {
		switch {
		case p.Repeat == '#':
			vals = splitTopCommas(v)
		case p.Repeat == '+' || p.Type == "transform-list":
			vals = syntaxFields(v)
		default:
			vals = []string{v}
		}
		ok = len(vals) > 0
		for i := range vals {
			vals[i] = strings.TrimSpace(vals[i])
			ok = ok && p.takes(vals[i])
		}
		if ok {
			return p, vals, true
		}
	}
	return SyntaxPart{}, nil, false
}

func (p SyntaxPart) takes(v string) bool {
	if TakesType == nil && p.Type != "" {
		return true
	}
	switch p.Type {
	case "":
		word, rest := syntaxWord(v)
		return word == p.Word && rest == ""
	case "transform-list":
		if strings.EqualFold(v, "none") {
			return true
		}
		return TakesType("transform-function", v)
	}
	if p.Type == "resolution" && strings.HasPrefix(v, "-") {
		return false
	}
	return TakesType(p.Type, v) || strings.HasSuffix(v, ")") && calcIs(p.Type, v)
}

// calcIs reports whether v is a calculation of a type, also one that has units
// multiplied and divided on the way.
func calcIs(typ, v string) bool {
	short := oneNumber.ReplaceAllString(CalcText(v), "$1")
	return short != v && !strings.HasSuffix(short, ")") && TakesType(typ, short)
}

// wellFormed reports whether v can be the value of a custom property: what is
// open in it is closed, and there is no ; or ! outside of that.
func wellFormed(v string) bool {
	var open []byte
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case '\\':
			i++
		case '"', '\'':
			end := i + 1
			for end < len(v) && v[end] != c && v[end] != '\n' {
				if v[end] == '\\' {
					end++
				}
				end++
			}
			if end < len(v) && v[end] == '\n' {
				return false
			}
			i = end
		case '(':
			if i >= 3 && strings.EqualFold(v[i-3:i], "url") {
				end := closeParen(v, i)
				in := strings.TrimSpace(v[i+1 : min(end, len(v))])
				if in != "" && in[0] != '"' && in[0] != '\'' && strings.ContainsAny(in, "\"'( \t\n") {
					return false
				}
				i = end
				continue
			}
			open = append(open, ')')
		case '[':
			open = append(open, ']')
		case '{':
			open = append(open, '}')
		case ')', ']', '}':
			if len(open) == 0 || open[len(open)-1] != c {
				return false
			}
			open = open[:len(open)-1]
		case ';', '!':
			if len(open) == 0 {
				return false
			}
		}
	}
	return true
}

// syntaxFields cuts v at the spaces outside of parentheses and strings, and
// after a function.
func syntaxFields(v string) (out []string) {
	from := 0
	add := func(end int) {
		if s := strings.TrimSpace(v[from:end]); s != "" {
			out = append(out, s)
		}
		from = end
	}
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '"', '\'':
			i = skipString(v, i) - 1
		case '(':
			i = closeParen(v, i)
			add(min(i+1, len(v)))
		case ' ', '\t', '\n', '\r', '\f':
			add(i)
		}
	}
	add(len(v))
	return out
}

// text puts the values of a part together again.
func (p SyntaxPart) text(vals []string) string {
	if p.Repeat == '#' {
		return strings.Join(vals, ", ")
	}
	return strings.Join(vals, " ")
}

// Independent reports whether v, a value of a registered property, means the
// same for every element: it has no length that depends on a font or on a
// container, and no variable.
func Independent(v string) bool {
	low := strings.ToLower(v)
	for _, fn := range [...]string{"var(", "attr(", "random(", "sibling-index(", "sibling-count("} {
		if at := strings.Index(low, fn); at >= 0 && (at == 0 || !isNameByte(low[at-1])) {
			return false
		}
	}
	if hasFontUnit(low) || hasRemUnit(low) || inRoom(low) {
		return false
	}
	for _, m := range dimension.FindAllStringSubmatch(low, -1) {
		switch m[3] {
		case "em", "rem", "ex", "rex", "ch", "rch", "cap", "rcap", "ic", "ric", "lh", "rlh":
			return false
		}
	}
	return true
}

// PropertyError is why a script can't register a property: the name of the
// DOMException and its message.
type PropertyError struct{ Name, Message string }

// NewProperty checks what CSS.registerProperty is given but for the name.
// initial is nil if there is none.
func NewProperty(syntax string, inherits bool, initial *string) (Property, *PropertyError) {
	syn, ok := ParseSyntax(syntax)
	if !ok {
		return Property{}, &PropertyError{"SyntaxError", "The syntax provided is not a valid custom property syntax."}
	}
	p := Property{Syntax: syntax, Inherits: inherits}
	if syn == nil {
		p.Syntax = "*"
	}
	if initial == nil {
		if syn != nil {
			return p, &PropertyError{"SyntaxError", "An initial value must be provided if the syntax is not '*'"}
		}
		return p, nil
	}
	v := withEnv(strings.TrimSpace(*initial))
	if syn != nil {
		if _, _, ok := syn.Match(v); !ok || parseWide(v) != notWide {
			return p, &PropertyError{"SyntaxError", "The initial value provided does not parse for the given syntax."}
		}
	}
	if syn == nil && (parseWide(v) != notWide || !wellFormed(*initial)) {
		return p, &PropertyError{"SyntaxError", "The initial value provided does not parse for the given syntax."}
	}
	if !Independent(v) && (syn != nil || strings.Contains(strings.ToLower(v), "var(")) {
		return p, &PropertyError{"SyntaxError", "The initial value provided is not computationally independent."}
	}
	if v == "" {
		v = " " // empty, which isn't the same as not there
	}
	if part, vals, ok := syn.Match(v); ok && (part.Type == "url" || part.Type == "image") {
		for i, one := range vals {
			if strings.HasPrefix(strings.ToLower(one), "url(") {
				vals[i] = quotedURL(one)
			}
		}
		v = part.text(vals)
	}
	p.Initial = v
	return p, nil
}

// typed reports whether values of a property registered like this are checked
// and computed.
func (p Property) typed() bool { return p.Syntax != "" && p.Syntax != "*" }

// fits reports whether v is a value for p.
func (p Property) fits(v string) bool {
	if !p.typed() {
		return true
	}
	syn, _ := ParseSyntax(p.Syntax)
	_, _, ok := syn.Match(v)
	return ok
}

// compute is the computed value of v, a value of p that fits. In lengths, puts
// pixels in place of what depends on the element. st is whose value it is.
func (p Property) compute(v string, st *Style, lengths func(string) string) string {
	syn, _ := ParseSyntax(p.Syntax)
	part, vals, ok := syn.Match(v)
	if !ok {
		return v
	}
	for i, one := range vals {
		vals[i] = part.compute(one, st, lengths)
	}
	return part.text(vals)
}

func (p SyntaxPart) compute(v string, st *Style, lengths func(string) string) string {
	switch p.Type {
	case "length", "length-percentage", "percentage":
		v = plainCalc(st.inPixels(lengths(v)))
		if f, err := strconv.ParseFloat(v, 64); err == nil && f == 0 {
			return "0px"
		}
		return v
	case "number", "angle", "time", "resolution", "integer":
		v = plainCalc(inBase(st.inPixels(lengths(v))))
		if f, err := strconv.ParseFloat(v, 64); err == nil && p.Type == "integer" {
			return strconv.FormatFloat(math.Floor(f+0.5), 'f', -1, 64)
		}
		return v
	case "transform-function", "transform-list":
		return oneNumber.ReplaceAllString(CalcText(st.inPixels(lengths(v))), "$1")
	case "color":
		if hasCurrent(v) {
			return st.currentText(v)
		}
		return st.colorText(v)
	case "image":
		if len(v) > 4 && strings.EqualFold(v[:4], "url(") {
			return quotedURL(v)
		}
		if s, ok := st.valueOf("background-image", lengths(v)); ok {
			return s
		}
	case "url":
		return quotedURL(v)
	case "string":
		if s := unquoted(v); s != nil {
			return quoted(*s)
		}
	}
	return v
}

// oneNumber is a calculation with nothing left to do.
var oneNumber = regexp.MustCompile(`calc\((-?[0-9.]+(?:e[+-]?[0-9]+)?(?:[a-z]+|%)?)\)`)

// quotedURL writes url(a) as url("a").
func quotedURL(v string) string {
	in := strings.TrimSpace(strings.TrimSuffix(v[4:], ")"))
	if in == "" || in[0] == '"' || in[0] == '\'' || strings.Contains(in, "\\") {
		return v
	}
	return "url(" + quoted(in) + ")"
}

// unquoted reads a string with its quotes, if it has no escapes.
func unquoted(v string) *string {
	if len(v) < 2 || strings.Contains(v, `\`) {
		return nil
	}
	s := v[1 : len(v)-1]
	return &s
}

// hasCurrent reports whether a color depends on that of the text.
func hasCurrent(v string) bool { return strings.Contains(strings.ToLower(v), "currentcolor") }

// currentText is a computed color that depends on that of the text. It stays
// so: Chromium puts the color of the text in only where the property is used.
func (st *Style) currentText(v string) string {
	name, rest, call := strings.Cut(v, "(")
	if !call || !strings.HasSuffix(rest, ")") {
		return "currentcolor"
	}
	args := splitTopCommas(rest[:len(rest)-1])
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "light-dark":
		if len(args) == 2 {
			v = strings.TrimSpace(args[0])
			if st.UsedDarkScheme {
				v = strings.TrimSpace(args[1])
			}
			if hasCurrent(v) {
				return st.currentText(v)
			}
			return st.colorText(v)
		}
	case "color-mix":
		at := len(args) - 2
		if at < 0 {
			return v
		}
		var share [2]string
		for i := range 2 {
			var of string
			for _, w := range tokenize(strings.TrimSpace(args[at+i])) {
				switch {
				case strings.HasSuffix(w, "%"):
					share[i] = w
				case hasCurrent(w):
					of = st.currentText(w)
				default:
					of = st.colorText(w)
				}
			}
			args[at+i] = of
		}
		for i, s := range share {
			if f, err := strconv.ParseFloat(strings.TrimSuffix(share[1-i], "%"), 64); s == "" && err == nil {
				share[i] = cssNumber(100-f) + "%"
			}
		}
		for i, s := range share {
			if s != "" {
				args[at+i] += " " + s
			}
		}
		for i := range args {
			args[i] = strings.TrimSpace(args[i])
		}
		return "color-mix(" + strings.Join(args, ", ") + ")"
	}
	return v
}

// colorText is a computed color as scripts read it.
func (st *Style) colorText(v string) string {
	low := strings.ToLower(strings.TrimSpace(v))
	f := strings.Fields(strings.NewReplacer("(", " ", ",", " ", ")", " ").Replace(low))
	mixed := len(f) > 3 && (f[0] == "color-mix" && f[1] == "in" && f[2] == "srgb" || f[0] == "color" && (f[1] == "srgb" || f[1] == "from" && f[3] == "srgb"))
	if mixed {
		if t, ok := parseTint(plainMath("", low), st.UsedDarkScheme, st.Color); ok {
			c := rgb255.from(t.c)
			s := "color(srgb " + cssNumber(c[0]/255) + " " + cssNumber(c[1]/255) + " " + cssNumber(c[2]/255)
			if t.a < 1 {
				s += " / " + cssNumber(t.a)
			}
			return s + ")"
		}
	}
	c, current, ok := parsePlainColor(v, st.UsedDarkScheme, st.Color)
	switch {
	case current:
		return cssColor(st.Color)
	case ok:
		return cssColor(c)
	}
	return v
}

// inBase writes times in seconds and resolutions in dppx.
func inBase(v string) string {
	return dimension.ReplaceAllStringFunc(v, func(s string) string {
		m := dimension.FindStringSubmatch(s)
		f, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return s
		}
		unit := "dppx"
		switch m[3] {
		case "ms":
			f, unit = f/1000, "s"
		case "x":
		case "dpi":
			f /= 96
		case "dpcm":
			f = f * 2.54 / 96
		default:
			return s
		}
		return m[1] + strconv.FormatFloat(f, 'f', -1, 64) + unit
	})
}

// plainCalc is a number with its unit, calculated if it can be.
func plainCalc(v string) string {
	if !strings.HasSuffix(v, ")") {
		at := numberLen(v)
		if f, err := strconv.ParseFloat(v[:at], 64); err == nil && at > 0 {
			return cssNumber(f) + strings.ToLower(v[at:])
		}
		return v
	}
	if t := CalcTree(v); len(t) == 3 && t[0] == "unit" {
		if one, ok := t[1].(float64); ok {
			unit, _ := t[2].(string)
			return cssNumber(one) + unit
		}
	}
	return CalcText(v)
}

// unitLoop reports whether v has a unit that depends on the property id of the
// same element.
func unitLoop(id propID, v string, root bool) bool {
	font, metrics, line := false, false, false
	for _, m := range dimension.FindAllStringSubmatch(strings.ToLower(v), -1) {
		switch m[3] {
		case "em":
			font = true
		case "ex", "ch", "cap", "ic":
			metrics = true
		case "lh":
			line = true
		case "rem":
			font = font || root
		case "rex", "rch", "rcap", "ric":
			metrics = metrics || root
		case "rlh":
			line = line || root
		}
	}
	switch id {
	case propFontSize:
		return font || metrics || line
	case propLineHeight:
		return line
	case propFontFamily, propFontWeight, propFontStyle:
		return metrics || line
	}
	return false
}

// Typed is the type of the registered custom property name, "" for a word, and
// the values it has here. It is nil for one without a type.
func (st *Style) Typed(name string) []string {
	p := st.Vars.registered(name)
	if !p.typed() {
		return nil
	}
	syn, _ := ParseSyntax(p.Syntax)
	part, vals, ok := syn.Match(st.Vars.Get(name))
	if !ok {
		return nil
	}
	return append([]string{part.Type}, vals...)
}
