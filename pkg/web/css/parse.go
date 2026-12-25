package css

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// Origin is a cascade origin. Author beats user-agent at the same importance.
type Origin int

const (
	OriginUA Origin = iota
	OriginAuthor
	OriginInner // of a shadow tree, for its host and what is in its slots
	OriginOuter // of the tree around a shadow tree, for its parts
)

// Decl is one longhand declaration.
type Decl struct {
	Prop      string
	Value     string
	Important bool
	Order     int

	parsed *declParsed
}

// Rule is one selector plus its longhands.
type Rule struct {
	Sel    Selector
	Decls  []Decl
	Rest   []Decl // of properties that no Style has a place for
	Origin Origin
	Spec   [3]int
	Media  string           // optional @media query evaluated dynamically against viewport/theme
	In     []containerQuery // the @container rules around it
	Layer  string           // the  it is in, a.b if that is in another one
	base   int              // added to the Order of its declarations
	place  uint16           // of its layer, from the weakest on
	frames *keyframes       // of a @keyframes rule, which has no selector
	prop   string           // that a @property rule is about
	reg    Property         // what it says
	count  *numeral         // of a @counter-style rule
	try    string           // that a @position-try rule is about, with its Decls
	scopes []*scoping       // the @scope rules around it, outermost first
	traced Selector         // stands for Sel in features then
	near   uint16           // how close the root of the scope is, of a rule that matched
}

// Parse parses a stylesheet. Unknown at-rules and selectors outside the
// supported subset (see selector.go) are skipped.
// order is incremented for every emitted longhand so later declarations win.
func Parse(cssText string, origin Origin, order *int) []Rule {
	if order == nil {
		n := 0
		order = &n
	}
	s := stripComments(cssText)
	var rules []Rule
	i := 0
	for i < len(s) {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '@' {
			i = consumeAt(s, i, nil, origin, order, &rules, func(body string) []Rule { return Parse(body, origin, order) })
			continue
		}
		j := i
		for j < len(s) && s[j] != '{' {
			if s[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(s) {
			break
		}
		prelude := s[i:j]
		body, after := readBlock(s, j)
		if strings.IndexByte(body, '{') >= 0 {
			parseNested(body, topParents(prelude), origin, order, &rules)
			i = after
			continue
		}
		sels := parseSelectorList(prelude)
		if len(sels) > 0 {
			decls, rest := parseRule(body, order)
			for _, sel := range sels {
				rules = append(rules, Rule{Sel: sel, Decls: decls, Rest: rest, Origin: origin, Spec: sel.Spec()})
			}
		}
		i = after
	}
	return rules
}

// Supports is what evaluates the condition of @supports. Package js sets it once,
// before any page is open: it knows which values each property takes. Without
// it the rules in every @supports apply.
var Supports func(condition string) bool

// consumeAt reads the at-rule at i, which may be in the rule p.
func consumeAt(s string, i int, p *parents, origin Origin, order *int, rules *[]Rule, parse func(body string) []Rule) int {
	j := i + 1
	name, n := ident(s[j:])
	j += n
	k := j
	for k < len(s) && s[k] != '{' && s[k] != ';' {
		k++
	}
	if k >= len(s) {
		return len(s)
	}
	prelude := s[j:k]
	if s[k] == ';' {
		if strings.EqualFold(name, "layer") { // only their order
			for _, l := range layerNames(prelude) {
				*rules = append(*rules, Rule{Origin: origin, Layer: l})
			}
		}
		return k + 1
	}
	body, after := readBlock(s, k)
	switch strings.ToLower(name) {
	case "keyframes", "-webkit-keyframes":
		*rules = append(*rules, Rule{Origin: origin, frames: parseKeyframes(prelude, body, order)})
	case "media":
		mq := strings.TrimSpace(prelude)
		inner := parse(body)
		for idx := range inner {
			if mq != "" {
				if inner[idx].Media != "" {
					inner[idx].Media = mq + mediaWithin + inner[idx].Media
				} else {
					inner[idx].Media = mq
				}
			}
		}
		*rules = append(*rules, inner...)
	case "container":
		inner := parse(body)
		q := parseContainerQuery(prelude)
		for i := range inner {
			inner[i].In = append([]containerQuery{q}, inner[i].In...)
		}
		*rules = append(*rules, inner...)
	case "layer":
		in := unnamedLayer()
		if names := layerNames(prelude); len(names) > 0 {
			in = names[0]
		}
		inner := parse(body)
		for i := range inner {
			if inner[i].Layer != "" {
				inner[i].Layer = in + "." + inner[i].Layer
			} else {
				inner[i].Layer = in
			}
		}
		*rules = append(append(*rules, Rule{Origin: origin, Layer: in}), inner...)
	case "property":
		if name, p, ok := parseProperty(prelude, body); ok {
			*rules = append(*rules, Rule{Origin: origin, prop: name, reg: p})
		}
	case "position-try":
		if name, set := parseTry(prelude, body); name != "" {
			*rules = append(*rules, Rule{Origin: origin, try: name, Decls: set})
		}
	case "counter-style":
		if name := numeralName(strings.TrimSpace(prelude)); name != "" && !fixedNumerals[name] && !strings.ContainsAny(name, " \t\"'") {
			if n := parseNumeral(body, numeralName); n != nil {
				n.name = name
				*rules = append(*rules, Rule{Origin: origin, count: n})
			}
		}
	case "scope":
		*rules = append(*rules, parseScope(prelude, body, p, origin, order)...)
	case "supports":
		if Supports == nil || Supports(prelude) {
			*rules = append(*rules, parse(body)...)
		}
	}
	return after
}

const (
	defaultMediaWidth  = 1280.0
	defaultMediaHeight = 800.0
)

var darkModeEnabled, reducedMotion atomic.Bool

// SetReducedMotion switches prefers-reduced-motion for the pages opened after.
func SetReducedMotion(on bool) { reducedMotion.Store(on) }

// ReducedMotion reports whether the user wants things not to move.
func ReducedMotion() bool { return reducedMotion.Load() }

// SetDarkMode switches @media (prefers-color-scheme: dark|light) evaluation.
func SetDarkMode(on bool) { darkModeEnabled.Store(on) }

// DarkMode reports whether prefers-color-scheme: dark is currently active.
func DarkMode() bool { return darkModeEnabled.Load() }

// EvalMediaFor is Matches for a window of a size, on a screen with a pixel for each
// CSS pixel.
func EvalMediaFor(s string, vw, vh float64, dark bool) bool {
	return Screen{W: vw, H: vh, Dark: dark}.Matches(s)
}

// mediaWithin is between the conditions of @media rules that are in one
// another: a list of queries can't be joined to another with "and".
const mediaWithin = " && "

// Matches evaluates a CSS @media query list.
func (on Screen) Matches(s string) bool {
	if out, in, ok := strings.Cut(s, mediaWithin); ok {
		return on.Matches(out) && on.Matches(in)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	if on.W <= 0 {
		on.W = defaultMediaWidth
	}
	if on.H <= 0 {
		on.H = defaultMediaHeight
	}
	if on.Ratio <= 0 {
		on.Ratio = 1
	}
	for _, part := range strings.Split(s, ",") {
		if evalMediaQueryFor(strings.TrimSpace(part), on) {
			return true
		}
	}
	return false
}

func evalMediaQueryFor(q string, on Screen) bool {
	l := strings.ToLower(strings.TrimSpace(q))
	if l == "" {
		return true
	}
	negate := false
	if strings.HasPrefix(l, "not ") {
		negate = true
		l = strings.TrimSpace(l[4:])
	} else if strings.HasPrefix(l, "only ") {
		l = strings.TrimSpace(l[5:])
	}
	ok := true
	// Check leading media type (before any '(' or 'and').
	if !strings.HasPrefix(l, "(") {
		first := l
		rest := ""
		if idx := strings.IndexAny(first, " \t("); idx >= 0 {
			rest = strings.TrimSpace(first[idx:])
			first = first[:idx]
		}
		switch first {
		case "", "all", "screen":
		case "print", "speech", "aural", "braille", "embossed", "handheld", "projection", "tty", "tv":
			ok = false
		}
		if strings.HasPrefix(rest, "and ") {
			l = strings.TrimSpace(rest[4:])
		} else if strings.HasPrefix(rest, "(") {
			l = rest
		} else {
			l = ""
		}
	}
	if ok && l != "" {
		ok = evalMediaConditionFor(l, on)
	}
	if negate {
		return !ok
	}
	return ok
}

// evalMediaConditionFor evaluates a Media Queries Level 4 condition supporting
// balanced nested parentheses, "and", "or", and "not (...)".
func evalMediaConditionFor(cond string, on Screen) bool {
	cond = stripOuterParens(strings.TrimSpace(cond))
	if cond == "" {
		return true
	}
	if parts := splitMediaTopLevel(cond, "or"); len(parts) > 1 {
		for _, p := range parts {
			if evalMediaConditionFor(p, on) {
				return true
			}
		}
		return false
	}
	if parts := splitMediaTopLevel(cond, "and"); len(parts) > 1 {
		for _, p := range parts {
			if !evalMediaConditionFor(p, on) {
				return false
			}
		}
		return true
	}
	if strings.HasPrefix(cond, "not ") {
		return !evalMediaConditionFor(strings.TrimSpace(cond[4:]), on)
	}
	if strings.HasPrefix(cond, "not(") {
		return !evalMediaConditionFor(strings.TrimSpace(cond[3:]), on)
	}
	return evalMediaFeatureFor(cond, on)
}

func stripOuterParens(s string) string {
	for len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
		depth := 0
		wrapsAll := true
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 && i < len(s)-1 {
					wrapsAll = false
				}
			}
		}
		if !wrapsAll || depth != 0 {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func splitMediaTopLevel(s, kw string) []string {
	var parts []string
	depth := 0
	start := 0
	kwLen := len(kw)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && i+kwLen <= len(s) && s[i:i+kwLen] == kw {
			beforeOK := i == 0 || isSpace(s[i-1]) || s[i-1] == ')'
			afterIdx := i + kwLen
			afterOK := afterIdx == len(s) || isSpace(s[afterIdx]) || s[afterIdx] == '('
			if beforeOK && afterOK {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = afterIdx
				i = afterIdx - 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(s[start:]))
	return parts
}

func evalMediaFeatureFor(expr string, on Screen) bool {
	vw, vh, dark := on.W, on.H, on.Dark
	if name, val, hasVal := strings.Cut(expr, ":"); hasVal {
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(val)
		if ok, known := on.ratioFeature(name, val); known {
			return ok
		}
		switch name {
		case "prefers-reduced-motion":
			return val == "reduce" == ReducedMotion()
		case "prefers-color-scheme":
			if dark {
				return val == "dark"
			}
			return val == "light"
		case "forced-colors":
			return val == "none"
		case "prefers-contrast", "prefers-reduced-transparency", "prefers-reduced-data":
			return val == "no-preference"
		case "inverted-colors", "scripting", "update", "color-gamut", "dynamic-range", "video-dynamic-range",
			"overflow-block", "overflow-inline", "display-mode", "grid":
			return slices.Contains(strings.Fields(mediaValues[name]), val)
		case "min-color":
			v, err := strconv.Atoi(val)
			return err == nil && v <= 8
		case "color":
			return val == "8"
		case "max-color":
			v, err := strconv.Atoi(val)
			return err == nil && v >= 8
		case "hover", "any-hover":
			return val == "hover"
		case "pointer", "any-pointer":
			return val == "fine"
		case "orientation":
			if vh > vw {
				return val == "portrait"
			}
			return val == "landscape"
		case "max-width", "max-device-width":
			if px, ok := on.mediaLengthPx(val, vw); ok {
				return vw <= px
			}
			return false
		case "min-width", "min-device-width":
			if px, ok := on.mediaLengthPx(val, vw); ok {
				return vw >= px
			}
			return false
		case "max-height", "max-device-height":
			if px, ok := on.mediaLengthPx(val, vh); ok {
				return vh <= px
			}
			return false
		case "min-height", "min-device-height":
			if px, ok := on.mediaLengthPx(val, vh); ok {
				return vh >= px
			}
			return false
		}
		return false // as every browser does with one that it doesn't know
	}
	switch expr = strings.TrimSpace(expr); expr {
	case "prefers-reduced-motion":
		return ReducedMotion()
	case "color", "hover", "any-hover", "pointer", "any-pointer", "width", "height", "device-width", "device-height", "aspect-ratio", "device-aspect-ratio", "orientation", "resolution",
		"-webkit-device-pixel-ratio", "-webkit-transform-3d", "prefers-color-scheme", "scripting", "update", "color-gamut", "display-mode", "overflow-block", "overflow-inline":
		return true // what it is isn't none or 0
	}
	// Media Queries Level 4 range syntax, e.g. (width >= 1012px), (width < 48rem),
	// (48rem <= width < 64rem), (height <= 600px).
	if ok, handled := evalMediaRangeFor(expr, on); handled {
		return ok
	}
	return false
}

// mediaValues are the values that are so of a window on a common screen.
var mediaValues = map[string]string{"inverted-colors": "none", "scripting": "enabled", "update": "fast", "color-gamut": "srgb", "dynamic-range": "standard",
	"video-dynamic-range": "standard", "overflow-block": "scroll", "overflow-inline": "scroll", "display-mode": "browser", "grid": "0"}

func evalMediaRangeFor(expr string, on Screen) (bool, bool) {
	vw, vh := on.W, on.H
	// Tokenize into alternating operands and comparison operators (<=, >=, <, >, =).
	var tokens []string
	var ops []string
	i := 0
	start := 0
	for i < len(expr) {
		if expr[i] == '<' || expr[i] == '>' || expr[i] == '=' {
			tokens = append(tokens, strings.TrimSpace(expr[start:i]))
			op := expr[i : i+1]
			if i+1 < len(expr) && expr[i+1] == '=' && (expr[i] == '<' || expr[i] == '>') {
				op = expr[i : i+2]
				i++
			}
			ops = append(ops, op)
			i++
			start = i
			continue
		}
		i++
	}
	if len(ops) == 0 {
		return true, false
	}
	tokens = append(tokens, strings.TrimSpace(expr[start:]))
	if len(tokens) != len(ops)+1 {
		return true, false
	}
	resolve := func(tok string) (float64, bool) {
		switch tok {
		case "width", "device-width":
			return vw, true
		case "height", "device-height":
			return vh, true
		case "resolution":
			return on.ratio(), true
		default:
			if r, ok := resolution(tok); ok {
				return r, true
			}
			return on.mediaLengthPx(tok, vw)
		}
	}
	vals := make([]float64, len(tokens))
	for idx, tok := range tokens {
		v, ok := resolve(tok)
		if !ok {
			return false, true
		}
		vals[idx] = v
	}
	for idx, op := range ops {
		a, b := vals[idx], vals[idx+1]
		switch op {
		case "<":
			if !(a < b) {
				return false, true
			}
		case "<=":
			if !(a <= b) {
				return false, true
			}
		case ">":
			if !(a > b) {
				return false, true
			}
		case ">=":
			if !(a >= b) {
				return false, true
			}
		case "=":
			if a != b {
				return false, true
			}
		}
	}
	return true, true
}

func (on Screen) mediaLengthPx(val string, basis float64) (float64, bool) {
	val = strings.TrimSpace(val)
	if val == "0" {
		return 0, true
	}
	if strings.HasPrefix(val, "calc(") || strings.HasPrefix(val, "min(") || strings.HasPrefix(val, "max(") {
		if l, ok := parseLen(val); ok {
			return ResolveViewport(l, on.medium(), basis, on.W, on.H)
		}
		return 0, false
	}
	var mult float64
	switch {
	case strings.HasSuffix(val, "px"):
		mult = 1
		val = strings.TrimSuffix(val, "px")
	case strings.HasSuffix(val, "rem"):
		mult = on.medium()
		val = strings.TrimSuffix(val, "rem")
	case strings.HasSuffix(val, "em"):
		mult = on.medium()
		val = strings.TrimSuffix(val, "em")
	default:
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
	if err != nil {
		return 0, false
	}
	return f * mult, true
}

func readBlock(s string, open int) (string, int) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\\': // as in the selector .a\'b
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1
			}
		}
	}
	return s[open+1:], len(s)
}

func stripComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				break
			}
			i += 2 + j + 2
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func parseDecls(s string, order *int) []Decl { return parseDeclsRest(s, order, nil) }

// parseDeclsRest is parseDecls, and puts what no Style has a place for in rest
// unless that is nil.
func parseDeclsRest(s string, order *int, rest *[]Decl) []Decl {
	var out []Decl
	for _, part := range splitSemi(s) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prop, val, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		prop = strings.TrimSpace(prop)
		if !strings.HasPrefix(prop, "--") {
			prop = strings.ToLower(prop)
			if name := aliases[prop]; name != "" {
				prop = name
			}
		}
		val = withEnv(strings.TrimSpace(val))
		imp := false
		if i := strings.LastIndex(strings.ToLower(val), "!important"); i >= 0 {
			imp = true
			val = strings.TrimSpace(val[:i])
		}
		first := len(out)
		expand(prop, val, imp, order, &out)
		if rest != nil {
			*order++
			keepRest(prop, val, imp, *order, rest)
		}
		if strings.Contains(prop, "-inline") || strings.HasPrefix(prop, "border-start-") || strings.HasPrefix(prop, "border-end-") {
			for i := first; i < len(out); i++ {
				out[i].parsed.inline = true
			}
		}
	}
	return out
}

// spaced puts a space where one part of a value ends and the next begins
// without one, as minifiers write it: "max(1px, 2px)auto", "\"a b\"1fr".
func spaced(s string) string {
	if !strings.ContainsAny(s, ")\"'") {
		return s
	}
	var out strings.Builder
	from := 0
	split := func(i int) {
		out.WriteString(s[from:i])
		out.WriteByte(' ')
		from = i
	}
	starts := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80 || strings.IndexByte("-+.#_\\\"'[", c) >= 0
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			i++
			continue
		case '"', '\'':
			if i > 0 && (s[i-1] == '%' || s[i-1] == ']' || s[i-1] != '"' && s[i-1] != '\'' && s[i-1] != '+' && starts(s[i-1])) {
				split(i)
			}
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case ')':
		default:
			continue
		}
		if i+1 < len(s) && starts(s[i+1]) {
			split(i + 1)
		}
	}
	if from == 0 {
		return s
	}
	out.WriteString(s[from:])
	return out.String()
}

func expand(prop, val string, imp bool, order *int, out *[]Decl) {
	if strings.HasPrefix(prop, "--") {
		emit(prop, val, imp, order, out)
		return
	}
	if val = spaced(val); !strings.Contains(val, "var(") {
		val = plainMath(prop, val)
	}
	if strings.HasPrefix(prop, "corner-") && expandCorners(prop, val, imp, order, out) {
		return
	}
	if all, ok := wideShorthands[prop]; ok && parseWide(val) != notWide {
		for _, name := range all {
			emit(name, val, imp, order, out)
		}
		return
	}
	if names := varShorthands[prop]; names != nil && parseWide(val) != notWide {
		for _, name := range names {
			emit(name, val, imp, order, out)
		}
		return
	}
	if names := varShorthands[prop]; names != nil && (strings.Contains(val, "var(") || inRoom(val)) {
		emitWhole(prop, names, val, imp, order, out)
		return
	}
	switch prop {
	case "margin", "padding":
		sides := varSides(val)
		if sides == nil {
			return
		}
		names := [4]string{prop + "-top", prop + "-right", prop + "-bottom", prop + "-left"}
		for i, name := range names {
			emit(name, sides[i], imp, order, out)
		}
	case "margin-block", "padding-block":
		base := strings.TrimSuffix(prop, "-block")
		parts := tokenize(val)
		if len(parts) == 1 {
			emit(base+"-top", parts[0], imp, order, out)
			emit(base+"-bottom", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit(base+"-top", parts[0], imp, order, out)
			emit(base+"-bottom", parts[1], imp, order, out)
		}
	case "margin-inline", "padding-inline":
		base := strings.TrimSuffix(prop, "-inline")
		parts := tokenize(val)
		if len(parts) == 1 {
			emit(base+"-left", parts[0], imp, order, out)
			emit(base+"-right", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit(base+"-left", parts[0], imp, order, out)
			emit(base+"-right", parts[1], imp, order, out)
		}
	case "margin-block-start":
		emit("margin-top", val, imp, order, out)
	case "margin-block-end":
		emit("margin-bottom", val, imp, order, out)
	case "margin-inline-start":
		emit("margin-left", val, imp, order, out)
	case "margin-inline-end":
		emit("margin-right", val, imp, order, out)
	case "padding-block-start":
		emit("padding-top", val, imp, order, out)
	case "padding-block-end":
		emit("padding-bottom", val, imp, order, out)
	case "padding-inline-start":
		emit("padding-left", val, imp, order, out)
	case "padding-inline-end":
		emit("padding-right", val, imp, order, out)
	case "inset-block":
		parts := tokenize(val)
		if len(parts) == 1 {
			emit("top", parts[0], imp, order, out)
			emit("bottom", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit("top", parts[0], imp, order, out)
			emit("bottom", parts[1], imp, order, out)
		}
	case "inset-inline":
		parts := tokenize(val)
		if len(parts) == 1 {
			emit("left", parts[0], imp, order, out)
			emit("right", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit("left", parts[0], imp, order, out)
			emit("right", parts[1], imp, order, out)
		}
	case "inset-block-start":
		emit("top", val, imp, order, out)
	case "inset-block-end":
		emit("bottom", val, imp, order, out)
	case "inset-inline-start":
		emit("left", val, imp, order, out)
	case "inset-inline-end":
		emit("right", val, imp, order, out)
	case "inline-size":
		emit("width", val, imp, order, out)
	case "block-size":
		emit("height", val, imp, order, out)
	case "min-inline-size":
		emit("min-width", val, imp, order, out)
	case "max-inline-size":
		emit("max-width", val, imp, order, out)
	case "min-block-size":
		emit("min-height", val, imp, order, out)
	case "max-block-size":
		emit("max-height", val, imp, order, out)
	case "margin-top", "margin-right", "margin-bottom", "margin-left",
		"padding-top", "padding-right", "padding-bottom", "padding-left",
		"width", "height", "min-width", "max-width", "min-height", "max-height",
		"display", "color", "background-color", "background-image", "background-size", "background-repeat", "mask-image", "mask-size", "mask-repeat", "mask-origin", "mask-clip", "mask-composite", "background-origin", "background-clip", "background-attachment", "-webkit-text-fill-color", "box-shadow", "opacity", "visibility", "pointer-events", "user-select", "transform", "transform-origin", "translate", "rotate", "scale",
		"box-sizing", "position", "float", "clear", "z-index", "isolation", "overflow-x", "overflow-y", "overscroll-behavior", "overscroll-behavior-y", "scroll-margin", "scroll-margin-top", "scroll-padding", "scroll-padding-top", "overflow-anchor", "text-shadow", "filter", "backdrop-filter", "outline-width", "outline-style", "outline-color", "outline-offset", "view-transition-name", "will-change", "mix-blend-mode", "top", "right", "bottom", "left",
		"flex-direction", "flex-wrap", "justify-content", "align-items", "align-self", "flex-grow", "flex-shrink", "flex-basis", "order",
		"gap", "column-gap", "row-gap", "column-count", "column-width", "column-span", "break-inside", "tab-size", "counter-reset", "counter-increment", "counter-set", "quotes", "word-spacing", "font-variant-caps", "text-box",
		"grid-template-columns", "grid-template-areas", "grid-column-start", "grid-column-end", "aspect-ratio", "object-fit", "object-position", "text-indent", "text-wrap-style", "container-type", "container-name", "contain", "content-visibility", "contain-intrinsic-width", "contain-intrinsic-height", "appearance", "-webkit-appearance", "accent-color", "caret-color", "resize", "content",
		"font-size", "font-weight", "font-style", "font-family",
		"border-image-source", "border-image-slice", "border-image-width", "border-image-outset", "border-image-repeat",
		"perspective", "perspective-origin", "transform-style", "backface-visibility",
		"column-rule-width", "column-rule-style", "column-rule-color", "text-align-last", "cursor", "shape-outside", "shape-margin", "-webkit-text-stroke-width", "-webkit-text-stroke-color", "text-emphasis-style", "text-emphasis-color", "text-emphasis-position", "box-decoration-break",
		"direction", "unicode-bidi", "text-align", "text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness", "text-underline-offset", "text-decoration-skip-ink", "clip", "clip-path", "line-height", "white-space-collapse", "text-wrap-mode", "text-overflow", "-webkit-line-clamp", "-webkit-box-orient", "-webkit-box-direction", "-webkit-box-pack", "-webkit-box-align", "-webkit-box-flex", "-webkit-box-ordinal-group", "overflow-wrap", "word-break", "letter-spacing", "text-transform", "list-style-type", "list-style-position", "vertical-align", "color-scheme",
		"table-layout", "border-collapse", "border-spacing", "caption-side", "empty-cells", "field-sizing", "anchor-name", "anchor-scope", "position-anchor", "position-area", "position-try-fallbacks", "fill", "stroke", "stroke-width", "fill-opacity", "stroke-opacity", "stroke-linecap", "stroke-linejoin", "stroke-miterlimit", "stroke-dasharray", "stroke-dashoffset", "fill-rule",
		"align-content", "grid-auto-flow", "grid-auto-columns", "grid-auto-rows",
		"justify-items", "justify-self", "grid-template-rows", "grid-row-start", "grid-row-end",
		"border-top-color", "border-right-color", "border-bottom-color", "border-left-color":
		emit(prop, val, imp, order, out)
	case "background-position-x", "background-position-y", "mask-position-x", "mask-position-y":
		emit(prop, fromSides(val, prop[len(prop)-1] == 'x'), imp, order, out)
	case "scroll-margin-block-start", "scroll-padding-block-start":
		emit(strings.Replace(prop, "block-start", "top", 1), val, imp, order, out)
	case "-webkit-transform", "-webkit-transform-origin":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "container":
		name, kind, _ := strings.Cut(val, "/")
		if parseWide(val) != notWide {
			kind = val
		}
		emit("container-name", strings.TrimSpace(name), imp, order, out)
		if kind = strings.TrimSpace(kind); kind == "" {
			kind = "normal"
		}
		emit("container-type", kind, imp, order, out)
	case "white-space":
		emit(prop, val, imp, order, out)
		if strings.Contains(val, "var(") {
			emitWhole(prop, []string{"white-space-collapse", "text-wrap-mode"}, val, imp, order, out)
			return
		}
		how, wrap := val, val
		if parseWide(val) == notWide {
			how, wrap = spaceParts(val)
		}
		emit("white-space-collapse", how, imp, order, out)
		emit("text-wrap-mode", wrap, imp, order, out)
	case "text-wrap":
		mode, style := "wrap", "auto"
		for _, w := range strings.Fields(strings.ToLower(val)) {
			switch w {
			case "nowrap":
				mode = w
			case "balance", "pretty", "stable":
				style = w
			}
		}
		if parseWide(val) != notWide {
			mode, style = val, val
		}
		emit("text-wrap-mode", mode, imp, order, out)
		emit("text-wrap-style", style, imp, order, out)
	case "word-wrap":
		emit("overflow-wrap", val, imp, order, out)
	case "border-color":
		sides := boxSides(val)
		if sides == nil {
			return
		}
		names := [4]string{"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"}
		for i, name := range names {
			emit(name, sides[i], imp, order, out)
		}
	case "grid":
		rows, cols, _ := strings.Cut(val, "/")
		flow, autoRows, autoCols := "row", "auto", "auto"
		// auto-flow takes the place of the template that isn't given.
		auto := func(side string) (sizes, dense string, ok bool) {
			var keep []string
			for _, w := range strings.Fields(side) {
				switch strings.ToLower(w) {
				case "auto-flow":
					ok = true
				case "dense":
					dense = " dense"
				default:
					keep = append(keep, w)
				}
			}
			if sizes = strings.Join(keep, " "); sizes == "" {
				sizes = "auto"
			}
			return sizes, dense, ok
		}
		if sizes, dense, ok := auto(rows); ok {
			flow, autoRows, rows = "row"+dense, sizes, "none"
		} else if sizes, dense, ok := auto(cols); ok {
			flow, autoCols, cols = "column"+dense, sizes, "none"
		}
		if strings.TrimSpace(cols) == "" {
			cols = "none"
		}
		emit("grid-auto-flow", flow, imp, order, out)
		emit("grid-auto-rows", autoRows, imp, order, out)
		emit("grid-auto-columns", autoCols, imp, order, out)
		expand("grid-template", rows+"/"+cols, imp, order, out)
	case "grid-row", "grid-column", "grid-area":
		names := gridSides[prop]
		parts := strings.Split(val, "/")
		if len(parts) > len(names) {
			return
		}
		var lines [4]string
		for i, name := range names {
			lines[i] = "auto"
			if i < len(parts) {
				lines[i] = strings.TrimSpace(parts[i])
			} else if from := lines[i/3]; isGridName(from) {
				lines[i] = from // the end that isn't said is of the same area as the start
			}
			emit(name, lines[i], imp, order, out)
		}
	case "grid-template":
		rowsPart, colsPart, _ := strings.Cut(val, "/")
		emit("grid-template-columns", cmp.Or(strings.TrimSpace(colsPart), "none"), imp, order, out)
		emit("grid-template-rows", gridRowSizes(rowsPart), imp, order, out)
		emit("grid-template-areas", cmp.Or(extractQuotedGridAreas(rowsPart), "none"), imp, order, out)
	case "flex":
		low := strings.ToLower(strings.TrimSpace(val))
		switch low {
		case "none":
			emit("flex-grow", "0", imp, order, out)
			emit("flex-shrink", "0", imp, order, out)
			emit("flex-basis", "auto", imp, order, out)
		case "auto":
			emit("flex-grow", "1", imp, order, out)
			emit("flex-shrink", "1", imp, order, out)
			emit("flex-basis", "auto", imp, order, out)
		case "initial":
			emit("flex-grow", "0", imp, order, out)
			emit("flex-shrink", "1", imp, order, out)
			emit("flex-basis", "auto", imp, order, out)
		default:
			fields := tokenize(val)
			if len(fields) > 1 {
				if _, err := strconv.ParseFloat(fields[0], 64); err != nil && !isMathFunc(fields[0]) {
					fields = append(fields[1:len(fields):len(fields)], fields[0]) // the basis may come first
				}
			}
			switch len(fields) {
			case 1:
				if f, err := strconv.ParseFloat(fields[0], 64); err == nil && f >= 0 {
					emit("flex-grow", fields[0], imp, order, out)
					emit("flex-shrink", "1", imp, order, out)
					emit("flex-basis", "0%", imp, order, out)
				} else {
					emit("flex-grow", "1", imp, order, out)
					emit("flex-shrink", "1", imp, order, out)
					emit("flex-basis", fields[0], imp, order, out)
				}
			case 2:
				emit("flex-grow", fields[0], imp, order, out)
				if f, err := strconv.ParseFloat(fields[1], 64); err == nil && f >= 0 {
					emit("flex-shrink", fields[1], imp, order, out)
					emit("flex-basis", "0%", imp, order, out)
				} else {
					emit("flex-shrink", "1", imp, order, out)
					emit("flex-basis", fields[1], imp, order, out)
				}
			case 3:
				emit("flex-grow", fields[0], imp, order, out)
				emit("flex-shrink", fields[1], imp, order, out)
				emit("flex-basis", fields[2], imp, order, out)
			}
		}
	case "transition", "animation", "-webkit-transition", "-webkit-animation":
		expandMotion(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "transition-property", "transition-duration", "transition-delay", "-webkit-transition-property", "-webkit-transition-duration", "-webkit-transition-delay",
		"animation-name", "animation-duration", "animation-delay", "animation-iteration-count", "animation-play-state",
		"transition-timing-function", "transition-behavior", "animation-timing-function", "animation-direction", "animation-fill-mode", "animation-composition",
		"-webkit-transition-timing-function", "-webkit-animation-timing-function", "-webkit-animation-direction", "-webkit-animation-fill-mode",
		"-webkit-animation-name", "-webkit-animation-duration", "-webkit-animation-delay", "-webkit-animation-iteration-count", "-webkit-animation-play-state":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "contain-intrinsic-inline-size":
		emit("contain-intrinsic-width", val, imp, order, out)
	case "contain-intrinsic-block-size":
		emit("contain-intrinsic-height", val, imp, order, out)
	case "contain-intrinsic-size":
		w, h := val, val
		if f := strings.Fields(val); !strings.Contains(val, "(") && len(f) > 1 {
			n := 1
			if strings.EqualFold(f[0], "auto") {
				n = 2
			}
			if len(f) > n {
				w, h = strings.Join(f[:n], " "), strings.Join(f[n:], " ")
			}
		}
		emit("contain-intrinsic-width", w, imp, order, out)
		emit("contain-intrinsic-height", h, imp, order, out)
	case "overflow":
		x, y := val, val
		if f := strings.Fields(val); len(f) == 2 && !strings.Contains(val, "(") {
			if x, y = f[0], f[1]; !isKeyword(propOverflowX, x) || !isKeyword(propOverflowY, y) {
				return
			}
		}
		emit("overflow-x", x, imp, order, out)
		emit("overflow-y", y, imp, order, out)
	case "-webkit-column-count", "-webkit-column-width", "-webkit-column-span", "-webkit-column-gap":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "-webkit-perspective", "-webkit-perspective-origin", "-webkit-transform-style", "-webkit-backface-visibility":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "-moz-tab-size", "-o-tab-size":
		emit("tab-size", val, imp, order, out)
	case "animation-timeline", "animation-range", "animation-range-start", "animation-range-end", "timeline-scope",
		"scroll-timeline", "scroll-timeline-name", "scroll-timeline-axis",
		"view-timeline", "view-timeline-name", "view-timeline-axis", "view-timeline-inset":
		expandTimeline(prop, val, imp, order, out)
	case "font-variation-settings", "font-optical-sizing", "font-stretch", "font-feature-settings", "-webkit-font-feature-settings", "font-variant-numeric", "font-variant-ligatures":
		if parseWide(val) == notWide && !strings.Contains(val, "var(") {
			if _, ok := FontValue(prop, val); !ok {
				return
			}
		}
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "font-variant":
		if parseWide(val) != notWide || strings.Contains(val, "var(") {
			emitWhole(prop, fontVariants, val, imp, order, out)
			return
		}
		caps, numeric, ligatures := fontVariant(val)
		emit("font-variant-caps", caps, imp, order, out)
		emit("font-variant-numeric", numeric, imp, order, out)
		emit("font-variant-ligatures", ligatures, imp, order, out)
	case "page-break-inside", "-webkit-column-break-inside":
		emit("break-inside", val, imp, order, out)
	case "border-image", "-webkit-border-image":
		for i, v := range borderImageParts(val) {
			if strings.Contains(val, "var(") {
				v = val // each takes its own from it
			}
			emit(borderImageNames[i], v, imp, order, out)
		}
	case "-webkit-text-stroke":
		expandTextStroke(val, imp, order, out)
	case "text-emphasis":
		expandEmphasis(val, imp, order, out)
	case "column-rule":
		names := restLines[prop]
		for i, v := range lineParts(val) {
			if strings.Contains(val, "var(") {
				v = val // each takes its own from it
			}
			emit(names[i], v, imp, order, out)
		}
	case "columns", "-webkit-columns":
		val, _, _ = strings.Cut(val, "/")          // after it is column-height
		emit("column-count", val, imp, order, out) // each takes its own from it
		emit("column-width", val, imp, order, out)
	case "list-style":
		emit("list-style-type", val, imp, order, out) // each takes its own from it
		where := "outside"
		for _, w := range tokenize(val) {
			if isKeyword(propListStylePosition, w) {
				where = strings.ToLower(w)
			}
		}
		if strings.Contains(val, "var(") || parseWide(val) != notWide {
			where = val
		}
		emit("list-style-position", where, imp, order, out)
	case "outline":
		expandOutline(val, imp, order, out)
	case "text-decoration", "-webkit-text-decoration":
		expandDecoration(val, imp, order, out)
	case "-webkit-text-decoration-line", "-webkit-text-decoration-style", "-webkit-text-decoration-color", "-webkit-clip-path":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "-webkit-filter", "-webkit-backdrop-filter", "-webkit-user-select":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "flex-flow":
		for _, tok := range strings.Fields(strings.ToLower(val)) {
			switch tok {
			case "row", "column", "row-reverse", "column-reverse":
				emit("flex-direction", tok, imp, order, out)
			case "nowrap", "wrap", "wrap-reverse":
				emit("flex-wrap", tok, imp, order, out)
			}
		}
	case "inset":
		sides := varSides(val)
		if sides != nil {
			names := [4]string{"top", "right", "bottom", "left"}
			for i, name := range names {
				emit(name, sides[i], imp, order, out)
			}
		}
	case "font":
		expandFont(val, imp, order, out)
	case "background":
		expandBackground(val, imp, order, out)
	case "mask", "-webkit-mask":
		expandMask(val, imp, order, out)
	case "-webkit-mask-image", "-webkit-mask-size", "-webkit-mask-repeat", "-webkit-mask-origin", "-webkit-mask-clip", "-webkit-mask-composite", "-webkit-background-clip", "-webkit-background-origin", "-webkit-background-size":
		emit(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "-webkit-mask-position-x", "-webkit-mask-position-y":
		expand(strings.TrimPrefix(prop, "-webkit-"), val, imp, order, out)
	case "background-position", "mask-position", "-webkit-mask-position":
		of := strings.TrimPrefix(prop, "-webkit-")
		emit(of+"-x", val, imp, order, out)
		if l, ok := parseLen(val); ok && l.Unit != UnitAuto {
			val = "50%" // one length is for the other axis
		}
		emit(of+"-y", val, imp, order, out)
	case "border":
		expandBorder(val, imp, order, out)
	case "border-top", "border-right", "border-bottom", "border-left":
		expandSideBorder(prop, val, imp, order, out)
	case "border-width":
		sides := varSides(val)
		if sides == nil {
			return
		}
		names := [4]string{"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"}
		for i, name := range names {
			emit(name, sides[i], imp, order, out)
		}
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width":
		emit(prop, val, imp, order, out)
	case "border-inline-width", "border-block-width":
		expandBorderPair(prop, val, imp, order, out)
	case "border-inline-start-width":
		emit("border-left-width", val, imp, order, out)
	case "border-inline-end-width":
		emit("border-right-width", val, imp, order, out)
	case "border-block-start-width":
		emit("border-top-width", val, imp, order, out)
	case "border-block-end-width":
		emit("border-bottom-width", val, imp, order, out)
	case "border-inline-color", "border-block-color", "border-inline-style", "border-block-style":
		expandBorderPair(prop, val, imp, order, out)
	case "border-inline-start-color":
		emit("border-left-color", val, imp, order, out)
	case "border-inline-end-color":
		emit("border-right-color", val, imp, order, out)
	case "border-block-start-color":
		emit("border-top-color", val, imp, order, out)
	case "border-block-end-color":
		emit("border-bottom-color", val, imp, order, out)
	case "border-inline-start":
		expandSideBorder("border-left", val, imp, order, out)
	case "border-inline-end":
		expandSideBorder("border-right", val, imp, order, out)
	case "border-block-start":
		expandSideBorder("border-top", val, imp, order, out)
	case "border-block-end":
		expandSideBorder("border-bottom", val, imp, order, out)
	case "border-inline":
		expandSideBorder("border-left", val, imp, order, out)
		expandSideBorder("border-right", val, imp, order, out)
	case "border-block":
		expandSideBorder("border-top", val, imp, order, out)
		expandSideBorder("border-bottom", val, imp, order, out)
	case "place-content":
		parts := alignments(val)
		if len(parts) == 0 {
			return
		}
		emit("align-content", parts[0], imp, order, out)
		emit("justify-content", parts[len(parts)-1], imp, order, out)
	case "place-items":
		parts := alignments(val)
		if len(parts) == 1 {
			emit("align-items", parts[0], imp, order, out)
			emit("justify-items", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit("align-items", parts[0], imp, order, out)
			emit("justify-items", parts[1], imp, order, out)
		}
	case "position-try":
		f := strings.Fields(val)
		if len(f) > 1 && (strings.EqualFold(f[0], "normal") || strings.HasPrefix(strings.ToLower(f[0]), "most-")) {
			f = f[1:]
		}
		emit("position-try-fallbacks", strings.Join(f, " "), imp, order, out)
	case "place-self":
		parts := alignments(val)
		if len(parts) == 1 {
			emit("align-self", parts[0], imp, order, out)
			emit("justify-self", parts[0], imp, order, out)
		} else if len(parts) >= 2 {
			emit("align-self", parts[0], imp, order, out)
			emit("justify-self", parts[1], imp, order, out)
		}
	case "corner-top-left-shape", "corner-top-right-shape", "corner-bottom-right-shape", "corner-bottom-left-shape":
		if _, ok := cornerShape(val); ok || strings.Contains(val, "var(") || parseWide(val) != notWide {
			emit(prop, val, imp, order, out)
		}
	case "border-radius":
		each := cornersOf(val)
		whole := strings.Contains(val, "var(") // split once it is known
		if each == nil && !whole {
			return
		}
		for i, name := range [4]string{"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"} {
			switch {
			case whole:
				emit(name, val, imp, order, out)
			case each[i][0] == each[i][1]:
				emit(name, each[i][0], imp, order, out)
			default:
				emit(name, each[i][0]+" "+each[i][1], imp, order, out)
			}
		}
	case "border-top-left-radius", "border-top-right-radius", "border-bottom-left-radius", "border-bottom-right-radius":
		emit(prop, val, imp, order, out)
	case "border-start-start-radius":
		emit("border-top-left-radius", val, imp, order, out)
	case "border-start-end-radius":
		emit("border-top-right-radius", val, imp, order, out)
	case "border-end-start-radius":
		emit("border-bottom-left-radius", val, imp, order, out)
	case "border-end-end-radius":
		emit("border-bottom-right-radius", val, imp, order, out)
	case "border-style", "border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
		"border-inline-start-style", "border-inline-end-style", "border-block-start-style", "border-block-end-style":
		expandBorderStyle(prop, val, imp, order, out)
	}
}

// fromSides are places on one axis as bgPosition reads them, which takes a side
// and a length for one of two axes only if the other is said, too.
func fromSides(val string, x bool) string {
	if !strings.Contains(val, " ") || strings.Contains(val, "var(") {
		return val
	}
	layers := splitTopCommas(val)
	for i, l := range layers {
		if f := tokenize(l); len(f) == 2 {
			if x {
				layers[i] = l + " top"
			} else {
				layers[i] = l + " left"
			}
		}
	}
	return strings.Join(layers, ", ")
}

func parseBorderShorthand(val string) (width, col, style string) {
	for _, tok := range tokenize(val) {
		low := strings.ToLower(tok)
		switch {
		case isBorderStyle(low):
			style = low
		case isBorderWidth(low):
			width = low
		default:
			if strings.Contains(tok, "var(") {
				if width == "" && isVarBorderWidth(tok) {
					width = tok
				} else {
					col = tok
				}
			} else if _, _, ok := ParseColor(tok); ok {
				col = tok
			}
		}
	}
	if style == "" {
		style = "none"
	}
	if width == "" {
		width = "medium"
	}
	if col == "" {
		col = "currentcolor"
	}
	return width, col, style
}

func expandBorder(val string, imp bool, order *int, out *[]Decl) {
	width, col, style := parseBorderShorthand(val)
	for _, name := range []string{"border-top-width", "border-right-width", "border-bottom-width", "border-left-width"} {
		emit(name, width, imp, order, out)
	}
	for _, name := range []string{"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"} {
		emit(name, col, imp, order, out)
	}
	for _, name := range borderStyles {
		emit(name, style, imp, order, out)
	}
}

func expandSideBorder(side, val string, imp bool, order *int, out *[]Decl) {
	width, col, style := parseBorderShorthand(val)
	emit(side+"-width", width, imp, order, out)
	emit(side+"-color", col, imp, order, out)
	emit(side+"-style", style, imp, order, out)
}

// expandFont expands the CSS Fonts 4 `font` shorthand:
//
//	font: [ <font-style> || <font-variant> || <font-weight> || <font-stretch> ]?
//	      <font-size> [ / <line-height> ]? <font-family>
//
// Per CSS spec, omitted sub-properties reset to their initial values.
func expandFont(val string, imp bool, order *int, out *[]Decl) {
	raw := strings.TrimSpace(val)
	if raw == "" {
		return
	}
	// System font keywords (caption, icon, menu, message-box, small-caption, status-bar).
	switch strings.ToLower(raw) {
	case "caption", "icon", "menu", "message-box", "small-caption", "status-bar":
		family, size := "sans-serif", "16px"
		if s := strings.ToLower(raw); s == "menu" || s == "small-caption" || s == "status-bar" {
			family, size = "system-ui", "12px"
		}
		emit("font-style", "normal", imp, order, out)
		emit("font-weight", "400", imp, order, out)
		emit("font-size", size, imp, order, out)
		emit("line-height", "normal", imp, order, out)
		emit("font-family", family, imp, order, out)
		plainFont("normal", "normal", imp, order, out)
		return
	}
	// Split tokens while keeping quoted font family names intact.
	toks := tokenize(raw)
	if len(toks) < 2 {
		return
	}
	styleVal := "normal"
	weightVal := "normal"
	sizeIdx := -1
	sizeVal := ""
	lhVal := "normal"
	caps, wide := "normal", "normal"

	for i, tok := range toks {
		low := strings.ToLower(tok)
		// Check for <font-size>/<line-height> combined token (e.g., "16px/1.6").
		if slash := strings.IndexByte(tok, '/'); slash > 0 && slash < len(tok)-1 {
			left := tok[:slash]
			right := tok[slash+1:]
			if isFontSizeToken(left) {
				sizeVal = left
				lhVal = right
				sizeIdx = i
				break
			}
		}
		if isFontSizeToken(tok) {
			sizeVal = tok
			sizeIdx = i
			// Handle spaced slash: "16px / 1.6" or "16px /1.6".
			if i+1 < len(toks) && toks[i+1] == "/" && i+2 < len(toks) {
				lhVal = toks[i+2]
				sizeIdx = i + 2
			} else if i+1 < len(toks) && strings.HasPrefix(toks[i+1], "/") && len(toks[i+1]) > 1 {
				lhVal = toks[i+1][1:]
				sizeIdx = i + 1
			}
			break
		}
		switch low {
		case "italic", "oblique":
			styleVal = low
		case "bold", "bolder", "lighter", "100", "200", "300", "400", "500", "600", "700", "800", "900":
			weightVal = low
		case "small-caps":
			caps = low
		case "normal":
		case "ultra-condensed", "extra-condensed", "condensed",
			"semi-condensed", "semi-expanded", "expanded", "extra-expanded", "ultra-expanded":
			wide = low
		}
	}
	if sizeIdx < 0 || sizeIdx+1 >= len(toks) {
		return
	}
	familyVal := strings.Join(toks[sizeIdx+1:], " ")
	emit("font-style", styleVal, imp, order, out)
	emit("font-weight", weightVal, imp, order, out)
	emit("font-size", sizeVal, imp, order, out)
	emit("line-height", lhVal, imp, order, out)
	emit("font-family", familyVal, imp, order, out)
	plainFont(caps, wide, imp, order, out)
}

func isFontSizeToken(tok string) bool {
	low := strings.ToLower(strings.TrimSpace(tok))
	switch low {
	case "xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large", "smaller", "larger":
		return true
	}
	if isMathFunc(low) {
		return true
	}
	if l, ok := parseLen(low); ok && l.Unit != UnitAuto && l.Unit != UnitNumber {
		return true
	}
	return false
}

func isBorderWidth(s string) bool {
	switch s {
	case "thin", "medium", "thick":
		return true
	}
	_, ok := parseLen(s)
	return ok
}

func isVarBorderWidth(tok string) bool {
	low := strings.ToLower(tok)
	start := strings.Index(low, "var(")
	if start < 0 || !strings.HasSuffix(low, ")") {
		return false
	}
	inner := strings.TrimSpace(low[start+4 : len(low)-1])
	name, fb, hasFB := strings.Cut(inner, ",")
	if hasFB && isBorderWidth(strings.TrimSpace(fb)) {
		return true
	}
	return strings.Contains(name, "width") || strings.Contains(name, "size")
}

func boxSides(val string) []string {
	parts := tokenize(val)
	switch len(parts) {
	case 1:
		return []string{parts[0], parts[0], parts[0], parts[0]}
	case 2:
		return []string{parts[0], parts[1], parts[0], parts[1]}
	case 3:
		return []string{parts[0], parts[1], parts[2], parts[1]}
	case 4:
		return []string{parts[0], parts[1], parts[2], parts[3]}
	default:
		return nil
	}
}

// varSides is boxSides, but every side gets the whole value if it has a
// variable, which may be several of them. sideOf splits it once it is known.
func varSides(val string) []string {
	if strings.Contains(val, "var(") {
		return []string{val, val, val, val}
	}
	return boxSides(val)
}

// sideOf is a side's part of a value that varSides left whole.
func sideOf(id propID, val string) string {
	side := 0
	switch id {
	case propMarginTop, propPaddingTop, propTop, propBorderTopWidth, propBorderTopStyle:
	case propMarginRight, propPaddingRight, propRight, propBorderRightWidth, propBorderRightStyle:
		side = 1
	case propMarginBottom, propPaddingBottom, propBottom, propBorderBottomWidth, propBorderBottomStyle:
		side = 2
	case propMarginLeft, propPaddingLeft, propLeft, propBorderLeftWidth, propBorderLeftStyle:
		side = 3
	default:
		return val
	}
	if sides := boxSides(val); sides != nil {
		return sides[side]
	}
	return val
}

func emit(prop, val string, imp bool, order *int, out *[]Decl) {
	dp := preparseDecl(prop, val)
	if dp.wrong(val) {
		return // the one before it stays, as pages count on
	}
	*order++
	*out = append(*out, Decl{
		Prop:      prop,
		Value:     val,
		Important: imp,
		Order:     *order,
		parsed:    dp,
	})
}

// wrong reports whether a declaration has a value that its property can't have.
// Only some properties are looked at: those whose values are known in full.
func (dp *declParsed) wrong(val string) bool {
	if dp.hasVar || dp.wide != 0 {
		return false
	}
	if keywords[dp.id] != "" {
		return !isKeyword(dp.id, val)
	}
	switch dp.id {
	case propCursor:
		return cursorWord(val) == ""
	case propPositionArea:
		return !IsArea(val)
	case propPosition, propFlexDirection, propFlexWrap, propJustifyContent, propAlignContent,
		propAlignItems, propAlignSelf, propJustifyItems, propJustifySelf, propGridAutoFlow:
		return dp.strVal == ""
	case propDisplay:
		return strings.HasPrefix(val, "-ms-") || strings.HasPrefix(val, "-moz-")
	case propColor, propBackgroundColor:
		return !dp.colOK && !dp.colCurrent
	}
	return false
}

func tokenize(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		if isSpace(s[i]) {
			i++
			continue
		}
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			j := i + 1
			for j < len(s) && s[j] != q {
				j++
			}
			if j < len(s) {
				j++
			}
			out = append(out, s[i:j])
			i = j
			continue
		}
		j := i
		depth := 0
		for j < len(s) {
			if s[j] == '(' {
				depth++
			} else if s[j] == ')' && depth > 0 {
				depth--
			} else if depth == 0 && isSpace(s[j]) {
				break
			}
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

func splitSemi(s string) []string {
	var out []string
	start := 0
	depth := 0
	inStr := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if inStr != 0 {
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func ident(s string) (string, int) {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 {
			i++
			continue
		}
		break
	}
	return s[:i], i
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// Inline returns the declarations of a style attribute, expanded to longhands.
func Inline(style string) []Decl {
	n := 0
	return parseDecls(style, &n)
}

// SplitDecls splits a declaration list on top-level semicolons.
func SplitDecls(s string) []string { return splitSemi(s) }

// alignments splits the value of place-items and the like, where one alignment
// may be two words: safe center, last baseline.
func alignments(val string) (out []string) {
	first := ""
	for _, w := range tokenize(val) {
		switch strings.ToLower(w) {
		case "safe", "unsafe", "first", "last":
			first = w + " "
			continue
		}
		out, first = append(out, first+w), ""
	}
	return out
}

// gridRowSizes are the rows in the part of grid-template before the slash. A
// row of areas without a size is auto.
func gridRowSizes(s string) string {
	var out []string
	sized := true // the row of areas before
	between := func(part string) {
		for _, w := range tokenize(part) {
			if strings.HasPrefix(w, "[") && sized && len(out) > 0 && strings.HasPrefix(out[len(out)-1], "[") {
				out[len(out)-1] = strings.TrimSuffix(out[len(out)-1], "]") + " " + w[1:] // one line has all its names together
				continue
			}
			if !sized && !strings.HasPrefix(w, "[") {
				sized = true
			} else if !sized { // the names of the line after it
				out, sized = append(out, "auto"), true
			}
			out = append(out, w)
		}
	}
	for {
		at := strings.IndexAny(s, "\"'")
		if at < 0 {
			break
		}
		between(s[:at])
		if !sized {
			out = append(out, "auto")
		}
		end := strings.IndexByte(s[at+1:], s[at])
		if end < 0 {
			return strings.Join(out, " ")
		}
		sized, s = false, s[at+end+2:]
	}
	between(s)
	if !sized {
		out = append(out, "auto")
	}
	return strings.Join(out, " ")
}

func extractQuotedGridAreas(s string) string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			j := i + 1
			for j < len(s) && s[j] != q {
				j++
			}
			if j < len(s) {
				out = append(out, `"`+s[i+1:j]+`"`)
				i = j
			}
		}
	}
	return strings.Join(out, " ")
}
