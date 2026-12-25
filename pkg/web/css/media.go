package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Media queries, read and answered as Chromium 162 does
// (core/css/parser/media_query_parser.cc, conditional_parser.cc and
// media_query_evaluator.cc).

// truth is an answer in a logic of three values: a feature that isn't known is
// neither so nor not so.
type truth uint8

const (
	no truth = iota
	yes
	unknown
)

func truthOf(b bool) truth {
	if b {
		return yes
	}
	return no
}

func (t truth) not() truth {
	switch t {
	case yes:
		return no
	case no:
		return yes
	}
	return unknown
}

// tokKind is what a token is. One that is a character by itself has that as
// its kind.
type tokKind rune

const (
	tokEnd    tokKind = 0
	tokSpace  tokKind = ' '
	tokIdent  tokKind = 'a'
	tokCall   tokKind = 'f' // a name and the parenthesis after it
	tokNumber tokKind = '0' // with its unit, or %
	tokString tokKind = '"'
	tokBad    tokKind = 'b'
	tokOther  tokKind = 'o' // #name, @name, url(…)
)

type mediaTok struct {
	kind  tokKind
	text  string // of a name; the unit of a number
	v     float64
	whole bool // the number is written as an integer
	at    int  // where it begins and ends in the text
	end   int
}

func isNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

// beginsName reports whether s begins with a name.
func beginsName(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' {
		return len(s) > 1 && (s[1] == '-' || isNameStart(s[1]) || s[1] == '\\' && len(s) > 2 && s[2] != '\n')
	}
	return isNameStart(s[0]) || s[0] == '\\' && len(s) > 1 && s[1] != '\n'
}

// nameLen is how long the name is that s begins with, with its escapes.
func nameLen(s string) int {
	i := 0
	for i < len(s) {
		if s[i] != '\\' {
			if !nameByte(s[i]) {
				break
			}
			i++
			continue
		}
		if i+1 >= len(s) || s[i+1] == '\n' {
			break
		}
		i++
		n := 0
		for n < 6 && i+n < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[i+n]) >= 0 {
			n++
		}
		if n == 0 {
			_, n = utf8.DecodeRuneInString(s[i:])
		} else if i+n < len(s) && isSpace(s[i+n]) {
			n++
		}
		i += n
	}
	return i
}

// mediaTokens cuts s into the tokens of CSS. The last one is a tokEnd.
func mediaTokens(s string) []mediaTok {
	var out []mediaTok
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "/*") {
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				break
			}
			i += n + 4
			continue
		}
		t := mediaTok{at: i}
		c := s[i]
		switch {
		case isSpace(c):
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			t.kind = tokSpace
		case c == '"' || c == '\'':
			t.kind = tokString
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\n' {
					t.kind = tokBad
					break
				}
				if s[i] == '\\' {
					i++
				}
			}
			i = min(i+1, len(s))
		case numberLen(s[i:]) > 0:
			n := numberLen(s[i:])
			t.kind = tokNumber
			t.v, _ = strconv.ParseFloat(s[i:i+n], 64)
			t.whole = !strings.ContainsAny(s[i:i+n], ".eE")
			i += n
			if i < len(s) && s[i] == '%' {
				t.text = "%"
				i++
			} else if beginsName(s[i:]) {
				n = nameLen(s[i:])
				t.text = strings.ToLower(unescape(s[i : i+n]))
				i += n
			}
		case beginsName(s[i:]):
			n := nameLen(s[i:])
			t.kind, t.text = tokIdent, unescape(s[i:i+n])
			i += n
			if i < len(s) && s[i] == '(' {
				t.kind = tokCall
				i++
				if strings.EqualFold(t.text, "url") {
					if rest := strings.TrimLeft(s[i:], " \t\r\n\f"); rest == "" || rest[0] != '"' && rest[0] != '\'' {
						t.kind = tokOther
						if n = strings.IndexByte(s[i:], ')'); n < 0 {
							n = len(s) - i - 1
						}
						if strings.ContainsAny(strings.Trim(s[i:i+n], " \t\r\n\f"), "\"'( \t\r\n\f") {
							t.kind = tokBad
						}
						i += n + 1
					}
				}
			}
		case (c == '#' || c == '@') && i+1 < len(s) && (c == '#' && nameByte(s[i+1]) || beginsName(s[i+1:])):
			t.kind = tokOther
			i += 1 + nameLen(s[i+1:])
		default:
			t.kind = tokKind(c)
			i++
		}
		t.end = i
		out = append(out, t)
	}
	return append(out, mediaTok{at: len(s), end: len(s)})
}

// mediaNode is a condition: what it is worth, and how Chromium writes it. A nil
// one makes no sense.
type mediaNode struct {
	is   truth
	text string
}

type mediaParser struct {
	s     string
	toks  []mediaTok
	i     int
	on    Screen
	inBox bool // for @container
}

func (p *mediaParser) peek() mediaTok { return p.toks[p.i] }

// ended reports whether the parser is at the end, or at the end of the block that
// it is in.
func (p *mediaParser) ended() bool {
	k := p.peek().kind
	return k == tokEnd || k == ')'
}

func (p *mediaParser) space() {
	for p.peek().kind == tokSpace {
		p.i++
	}
}

func (p *mediaParser) atWord(w string) bool {
	t := p.peek()
	return t.kind == tokIdent && strings.EqualFold(t.text, w)
}

func (p *mediaParser) word(w string) bool {
	if !p.atWord(w) {
		return false
	}
	p.i++
	p.space()
	return true
}

// skip goes past the next token, with all that is in it if it opens a block. It
// is false if the block has something that can't be in one.
func (p *mediaParser) skip() bool {
	var end tokKind
	good := true
	switch p.peek().kind {
	case tokEnd:
		return true
	case '(', tokCall:
		end = ')'
	case '[':
		end = ']'
	case '{':
		end = '}'
	case tokBad, ')', ']', '}':
		good = false
	}
	p.i++
	if end == 0 {
		return good
	}
	for p.peek().kind != end && p.peek().kind != tokEnd {
		good = p.skip() && good
	}
	if p.peek().kind == end {
		p.i++
	}
	return good
}

func (p *mediaParser) condition(or bool) *mediaNode {
	if p.word("not") {
		n := p.inner()
		if n == nil {
			return nil
		}
		return &mediaNode{n.is.not(), "not " + n.text}
	}
	n := p.inner()
	if p.atWord("and") {
		for n != nil && p.word("and") {
			b := p.inner()
			if b == nil {
				return nil
			}
			switch {
			case n.is == no || b.is == no:
				n.is = no
			case b.is == unknown:
				n.is = unknown
			}
			n.text += " and " + b.text
		}
	} else if n != nil && or {
		for p.word("or") {
			b := p.inner()
			if b == nil {
				return nil
			}
			switch {
			case n.is == yes || b.is == yes:
				n.is = yes
			case b.is == unknown:
				n.is = unknown
			}
			n.text += " or " + b.text
		}
	}
	return n
}

func (p *mediaParser) inner() *mediaNode {
	start := p.i
	t := p.peek()
	if t.kind == '(' {
		p.i++
		p.space()
		in := p.i
		n := p.feature()
		if n == nil {
			p.i = in
			n = p.condition(true)
		}
		if n != nil && p.ended() {
			if p.peek().kind == ')' {
				p.i++
			}
			p.space()
			return &mediaNode{n.is, "(" + n.text + ")"}
		}
		p.i = start
	} else if t.kind != tokCall {
		return nil
	}
	if !p.skip() { // something that is in parentheses at least
		return nil
	}
	n := &mediaNode{unknown, p.s[t.at:p.toks[p.i-1].end]}
	p.space()
	return n
}

// The comparisons, in an order that turning a side around mirrors.
var mediaOps = map[string]string{"<": ">", "<=": ">=", "=": "=", ">=": "<=", ">": "<"}

func (p *mediaParser) comparison() string {
	k := p.peek().kind
	if k != '<' && k != '>' && k != '=' {
		return ""
	}
	op := string(rune(k))
	p.i++
	if k != '=' && p.peek().kind == '=' {
		op += "="
		p.i++
	}
	p.space()
	return op
}

func (p *mediaParser) name() string {
	t := p.peek()
	if t.kind != tokIdent {
		return ""
	}
	name := strings.ToLower(t.text)
	if strings.HasPrefix(name, "--") {
		return ""
	}
	switch strings.TrimPrefix(strings.TrimPrefix(name, "min-"), "max-") {
	case "inline-size", "block-size":
		if !p.inBox {
			return ""
		}
	}
	p.i++
	p.space()
	return name
}

func (p *mediaParser) rangeName() string {
	if name := p.name(); mediaRanges[name] || p.inBox && (name == "inline-size" || name == "block-size") {
		return name
	}
	return ""
}

func (p *mediaParser) feature() *mediaNode {
	start := p.i
	if name := p.name(); name != "" {
		if p.ended() {
			if is, ok := p.has(name); ok {
				return &mediaNode{truthOf(is), name}
			}
		}
		if p.peek().kind == ':' {
			p.i++
			p.space()
			if v, ok := p.value(name); ok && p.ended() {
				base, op := name, "="
				for _, side := range [...]string{"min-", "max-"} {
					if rest, found := strings.CutPrefix(name, side); found {
						base = rest
					} else if rest, found = strings.CutPrefix(name, "-webkit-"+side); found {
						base = "-webkit-" + rest
					} else {
						continue
					}
					op = map[string]string{"min-": ">=", "max-": "<="}[side]
				}
				return &mediaNode{truthOf(p.holds(base, op, v)), name + ": " + v.text}
			}
		}
	}
	p.i = start
	if name := p.rangeName(); name != "" {
		if op := p.comparison(); op != "" {
			if v, ok := p.value(name); ok && p.ended() {
				return &mediaNode{truthOf(p.holds(name, op, v)), name + " " + op + " " + v.text}
			}
		}
	}
	// The value comes first, and what it may be depends on the name after it.
	p.i = start
	for !p.ended() && !slices.Contains([]tokKind{'<', '>', '=', ':'}, p.peek().kind) {
		p.skip()
	}
	op1At := p.i
	op1 := p.comparison()
	if op1 == "" {
		return nil
	}
	name := p.rangeName()
	if name == "" {
		return nil
	}
	after := p.i
	p.i = start
	v1, ok := p.value(name)
	if !ok || p.i != op1At {
		return nil
	}
	p.i = after
	n := &mediaNode{truthOf(p.holds(name, mediaOps[op1], v1)), v1.text + " " + op1 + " " + name}
	if p.ended() {
		return n
	}
	op2 := p.comparison()
	if op2 == "" || op1[0] != op2[0] || op1 == "=" {
		return nil
	}
	v2, ok := p.value(name)
	if !ok {
		return nil
	}
	n.is = truthOf(n.is == yes && p.holds(name, op2, v2))
	n.text += " " + op2 + " " + v2.text
	return n
}

// mediaRanges are the features that can be compared.
var mediaRanges = map[string]bool{
	"height": true, "width": true, "device-height": true, "device-width": true, "aspect-ratio": true, "device-aspect-ratio": true, "resolution": true,
	"color": true, "color-index": true, "monochrome": true, "-webkit-device-pixel-ratio": true, "horizontal-viewport-segments": true, "vertical-viewport-segments": true,
}

// mediaWords are the words that a feature can be, with a + at those that are so of
// a window on a common screen.
var mediaWords = map[string]string{
	"display-mode": "fullscreen standalone minimal-ui window-controls-overlay +browser tabbed picture-in-picture unframed",
	"orientation":  "portrait landscape", "pointer": "none coarse +fine", "any-pointer": "none coarse +fine", "hover": "none +hover", "any-hover": "none +hover",
	"scan": "interlace progressive", "color-gamut": "+srgb p3 rec2020", "prefers-color-scheme": "dark light", "prefers-contrast": "+no-preference more less custom",
	"prefers-reduced-motion": "no-preference reduce", "dynamic-range": "+standard high", "prefers-reduced-transparency": "+no-preference reduce", "forced-colors": "+none active",
	"device-posture": "+continuous folded", "overflow-inline": "none +scroll", "overflow-block": "none +scroll paged", "update": "none +fast slow", "scripting": "+enabled initial-only none",
}

// has answers a feature without a value. ok is false for one that can't be asked
// so.
func (p *mediaParser) has(name string) (is, ok bool) {
	switch name {
	case "monochrome", "color-index", "grid", "scan", "prefers-contrast", "prefers-reduced-transparency", "forced-colors":
		return false, true
	case "prefers-reduced-motion":
		return ReducedMotion(), true
	case "height", "block-size":
		return p.on.H != 0, true
	case "width", "inline-size":
		return p.on.W != 0, true
	case "-webkit-transform-3d":
		return true, true
	}
	return true, mediaRanges[name] || mediaWords[name] != ""
}

// mediaValue is what a feature is compared with.
type mediaValue struct {
	kind  valueKind
	v     float64 // a number, pixels, or pixels of the screen in a CSS pixel
	below float64 // of a ratio
	word  string
	dpcm  bool
	text  string
}

type valueKind uint8

const (
	aNumber valueKind = iota
	aLength
	aResolution
	aRatio
	aWord
)

func (p *mediaParser) value(name string) (mediaValue, bool) {
	v, whole, ok := p.quantity()
	if !ok {
		t := p.peek()
		if t.kind != tokIdent {
			return v, false
		}
		p.i++
		p.space()
		v = mediaValue{kind: aWord, word: strings.ToLower(t.text)}
		v.text = v.word
		return v, slices.Contains(strings.Fields(strings.ReplaceAll(mediaWords[name], "+", "")), v.word)
	}
	base := strings.TrimPrefix(strings.TrimPrefix(name, "min-"), "max-")
	switch base {
	case "aspect-ratio", "device-aspect-ratio":
		if v.kind != aNumber || v.v < 0 {
			return v, false
		}
		v.kind, v.below = aRatio, 1
		if p.peek().kind != '/' {
			v.text += " / 1"
			return v, true
		}
		p.i++
		p.space()
		b, _, ok := p.quantity()
		if !ok || b.kind != aNumber || b.v < 0 {
			return v, false
		}
		if v.v == 0 && b.v == 0 {
			v.v, v.text = 1, "1"
		}
		v.below = b.v
		v.text += " / " + b.text
		return v, true
	case "color", "color-index", "monochrome", "horizontal-viewport-segments", "vertical-viewport-segments":
		return v, v.kind == aNumber && whole && (base == name || !strings.HasSuffix(base, "segments"))
	case "grid":
		return v, name == base && v.kind == aNumber && whole && (v.v == 0 || v.v == 1)
	case "resolution":
		return v, v.kind == aResolution && v.v >= 0
	case "width", "height", "device-width", "device-height", "inline-size", "block-size":
		return v, v.kind == aLength || v.kind == aNumber && v.v == 0
	}
	switch name {
	case "-webkit-transform-3d", "-webkit-device-pixel-ratio", "-webkit-min-device-pixel-ratio", "-webkit-max-device-pixel-ratio":
		return v, v.kind == aNumber
	}
	return v, false
}

func mediaNumber(v float64) string {
	if math.Abs(v) < 1e21 {
		v = math.Round(v*1e6) / 1e6
	}
	return strconv.FormatFloat(v+0, 'f', -1, 64)
}

// quantity reads a number, a length or a resolution, or a calculation that gives one.
func (p *mediaParser) quantity() (v mediaValue, whole, ok bool) {
	t := p.peek()
	switch t.kind {
	case tokNumber:
		v, whole, ok = mediaValue{v: t.v, text: mediaNumber(t.v) + t.text}, t.whole, true
		switch t.text {
		case "":
		case "%":
			return v, false, false
		case "x", "dppx", "dpi", "dpcm":
			v.kind = aResolution
			v.dpcm = t.text == "dpcm"
			switch t.text {
			case "dpi":
				v.v /= 96
			case "dpcm":
				v.v /= 96 / 2.54
			}
		default:
			v.kind = aLength
			v.v, ok = p.length(strconv.FormatFloat(t.v, 'f', -1, 64) + t.text)
			whole = false
		}
		if ok {
			p.i++
		}
	case tokCall:
		name := strings.ToLower(t.text)
		if !mathNames[name] {
			return v, false, false
		}
		start := p.i
		if !p.skip() {
			p.i = start
			return v, false, false
		}
		text := p.s[t.at:p.toks[p.i-1].end]
		if n := strings.Count(text, "(") - strings.Count(text, ")"); n > 0 {
			text += strings.Repeat(")", n)
		}
		calc := sumParser{s: text}
		v.text, ok = text, true
		switch r, good := calc.term(); {
		case !good:
			v.kind = aLength
			v.v, ok = p.length(text)
		case r.kind == sumNumber:
			v.v, whole = r.v, true // it is rounded where a whole number is wanted
			v.text = "calc(" + mediaNumber(r.v) + ")"
		case r.kind == sumPixels:
			v.kind, v.v = aLength, r.v
			v.text = "calc(" + mediaNumber(r.v) + "px)"
		case r.kind == sumDots:
			v.kind, v.v = aResolution, r.v
			v.text = "calc(" + mediaNumber(r.v) + "dppx)"
		default:
			ok = false
		}
		if !ok {
			p.i = start
		}
	}
	if ok {
		p.space()
	}
	return v, whole, ok
}

func (p *mediaParser) length(s string) (float64, bool) {
	l, ok := parseLen(s)
	if !ok {
		// As fonts usually are: the browser's own is not at hand here.
		n := numberLen(s)
		em := map[string]float64{"ex": 0.5, "rex": 0.5, "ch": 0.5, "rch": 0.5, "cap": 0.7, "rcap": 0.7, "ic": 1, "ric": 1, "lh": 1.15, "rlh": 1.15}[s[n:]]
		v, err := strconv.ParseFloat(s[:n], 64)
		return v * em * p.on.medium(), em > 0 && err == nil
	}
	if l.Unit == UnitAuto || l.Unit == UnitPercent || l.Unit == UnitNumber {
		return 0, false
	}
	return p.on.Px(l, p.on.W)
}

// near is how much two lengths may differ that count as the same: a LayoutUnit.
const near = 1.0 / 64

func compare(is float64, op string, with, near float64) bool {
	if with < 0 {
		return op[0] == '>'
	}
	switch op {
	case ">=":
		return is >= with-near
	case "<=":
		return is <= with+near
	case "<":
		return is < with
	case ">":
		return is > with
	}
	return math.Abs(is-with) <= near
}

// holds reports whether the feature called name is what op and v say.
func (p *mediaParser) holds(name, op string, v mediaValue) bool {
	if v.kind == aWord {
		switch name {
		case "orientation":
			return (p.on.W > p.on.H) == (v.word == "landscape")
		case "prefers-color-scheme":
			return p.on.Dark == (v.word == "dark")
		case "prefers-reduced-motion":
			return ReducedMotion() == (v.word == "reduce")
		}
		return slices.Contains(strings.Fields(mediaWords[name]), "+"+v.word)
	}
	whole := math.Trunc(v.v)
	switch name {
	case "width", "device-width", "inline-size":
		return compare(p.on.W, op, v.v, near)
	case "height", "device-height", "block-size":
		return compare(p.on.H, op, v.v, near)
	case "aspect-ratio", "device-aspect-ratio":
		return compare(math.Trunc(p.on.W)*v.below, op, math.Trunc(p.on.H)*v.v, near)
	case "color":
		return compare(8, op, whole, 0)
	case "color-index", "monochrome":
		return compare(0, op, whole, 0)
	case "horizontal-viewport-segments", "vertical-viewport-segments", "-webkit-transform-3d":
		return compare(1, op, whole, 0)
	case "grid":
		return whole == 0
	case "resolution", "-webkit-device-pixel-ratio":
		is, with := float64(float32(p.on.ratio())), float64(float32(v.v))
		if v.dpcm {
			is, with = math.Floor(0.5+100*is), math.Floor(0.5+100*with)
		}
		return compare(is, op, with, 0)
	}
	return false
}

func (on Screen) mediaParser(s string) *mediaParser {
	if on.W <= 0 {
		on.W = defaultMediaWidth
	}
	if on.H <= 0 {
		on.H = defaultMediaHeight
	}
	p := &mediaParser{s: s, toks: mediaTokens(s), on: on}
	p.space()
	return p
}

// query reads one query of a list.
func (p *mediaParser) query() *mediaNode {
	start := p.i
	how := ""
	if p.word("not") {
		how = "not "
	} else if p.word("only") {
		how = "only "
	}
	if t := p.peek(); t.kind == tokIdent && !slices.Contains([]string{"not", "and", "or", "only", "layer"}, strings.ToLower(t.text)) {
		p.i++
		p.space()
		typ := strings.ToLower(t.text)
		n := &mediaNode{truthOf(typ == "all" || typ == "screen"), how + identText(typ)}
		if p.word("and") {
			c := p.condition(false)
			if c == nil {
				return nil
			}
			if n.is == yes {
				n.is = c.is
			}
			if typ == "all" && how == "" {
				n.text = c.text
			} else {
				n.text += " and " + c.text
			}
		}
		if how == "not " {
			n.is = n.is.not()
		}
		return n
	}
	p.i = start
	return p.condition(true)
}

// Media evaluates a list of media queries, and writes it as Chromium does
// (CSSOM, "serialize a media query list").
func (on Screen) Media(s string) (matches bool, text string) {
	matches, texts := on.media(s)
	return matches, strings.Join(texts, ", ")
}

// MediaQueries are the queries of a list, each as Chromium writes it.
func MediaQueries(s string) []string {
	_, texts := Screen{}.media(s)
	return texts
}

func (on Screen) media(s string) (matches bool, texts []string) {
	p := on.mediaParser(s)
	if p.peek().kind == tokEnd {
		return true, nil
	}
	for {
		n := p.query()
		if k := p.peek().kind; n == nil || k != tokEnd && k != ',' {
			n = &mediaNode{no, "not all"}
		}
		matches = matches || n.is == yes
		texts = append(texts, n.text)
		for k := p.peek().kind; k != tokEnd && k != ','; k = p.peek().kind {
			p.skip()
		}
		if p.peek().kind == tokEnd {
			return matches, texts
		}
		p.i++
		p.space()
	}
}

// Sizes is how wide a picture is by an attribute sizes, in pixels: the first length
// whose condition holds, or the width of the window. What auto gives is for the
// page to know (Blink's SizesAttributeParser).
func (on Screen) Sizes(sizes string) float64 {
	p := on.mediaParser(sizes)
	for p.peek().kind != tokEnd {
		p.space()
		start := p.i
		if n := p.condition(true); n == nil || n.is != yes {
			p.i = start
		}
		called := p.peek().kind == tokCall
		v, _, ok := p.quantity()
		if called && !math.IsInf(v.v, 0) {
			v.v = max(v.v, 0)
		}
		if k := p.peek().kind; ok && (k == tokEnd || k == ',') && v.v >= 0 && !math.IsInf(v.v, 0) && (v.kind == aLength || v.kind == aNumber && v.v == 0) {
			return v.v
		}
		for k := p.peek().kind; k != tokEnd && k != ','; k = p.peek().kind {
			p.skip()
		}
		if p.peek().kind == ',' {
			p.i++
		}
	}
	return p.on.W
}

// boxed answers the condition of an @container.
func (on Screen) boxed(cond string) bool {
	p := Screen{W: 1, H: 1}.mediaParser(cond)
	p.on, p.inBox = on, true
	n := p.condition(true)
	return n != nil && n.is == yes && p.peek().kind == tokEnd
}

// identText writes a name with the escapes that it needs (CSSOM, "serialize an
// identifier").
func identText(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == 0:
			b.WriteRune(utf8.RuneError)
		case r < 0x20 || r == 0x7f || r >= '0' && r <= '9' && (i == 0 || i == 1 && s[0] == '-'):
			b.WriteString("\\" + strconv.FormatInt(int64(r), 16) + " ")
		case r >= 0x80 || nameByte(byte(r)) && s != "-":
			b.WriteRune(r)
		default:
			b.WriteString("\\" + string(r))
		}
	}
	return b.String()
}
