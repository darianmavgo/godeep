package css

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Media queries ("Media Queries Level 4") as Chromium reads them: a query that can't be
// read is "not all", and what is in parentheses and not understood is unknown, which
// neither holds nor does its "not".

type truth int8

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

type mediaQuery struct {
	word string // not or only
	kind string // all, screen, ...
	cond *mediaCond
	bad  bool
}

// mediaCond is a condition: 'a'nd, 'o'r, '!' (not), '(' (another one in parentheses),
// 'f' (a feature) or '?' (something unknown).
type mediaCond struct {
	op   byte
	kids []*mediaCond
	text string // of a feature or what is unknown
	name string
	low  mediaBound // of value op feature
	high mediaBound // of feature op value; op is ":" for (feature: value)
}

type mediaBound struct {
	op, val string
}

// MediaText is the text of a list of media queries as scripts get it.
func MediaText(s string) string {
	var out []string
	for _, q := range parseMedia(s) {
		out = append(out, q.String())
	}
	return strings.Join(out, ", ")
}

var (
	mediaRead  sync.Map // text -> []mediaQuery
	mediaCount atomic.Int32
)

// parseMedia reads a list of queries. Pages ask about the same few again and again.
func parseMedia(s string) []mediaQuery {
	if l, ok := mediaRead.Load(s); ok {
		return l.([]mediaQuery)
	}
	var out []mediaQuery
	if text := trimCSS(stripComments(s)); text != "" {
		for _, part := range mediaParts(text) {
			out = append(out, parseMediaQuery(trimCSS(part)))
		}
	}
	if len(s) < 1000 && mediaCount.Add(1) < 5000 {
		mediaRead.Store(s, out)
	}
	return out
}

// mediaParts cuts s at the commas outside parentheses.
func mediaParts(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth = max(depth-1, 0)
		case ',':
			if depth == 0 {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[min(from, len(s)):])
}

type mediaReader struct {
	s      string
	depth  int
	within bool // of a container, which has style()
	style  bool // in style()
}

func (r *mediaReader) skip() { r.s = strings.TrimLeft(r.s, " \t\n\r\f") }

// word takes the identifier that comes next, unless a function starts with it.
func (r *mediaReader) word() string {
	w, n := ident(r.s)
	if n == 0 || n < len(r.s) && r.s[n] == '(' || r.s[0] >= '0' && r.s[0] <= '9' {
		return ""
	}
	return strings.ToLower(w)
}

func (r *mediaReader) take(word string) bool {
	if r.word() != word {
		return false
	}
	_, n := ident(r.s)
	r.s = r.s[n:]
	r.skip()
	return true
}

func parseMediaQuery(s string) mediaQuery {
	bad := mediaQuery{bad: true}
	r := &mediaReader{s: s}
	if c := r.condition(true); c != nil && r.s == "" {
		return mediaQuery{kind: "all", cond: c}
	}
	r = &mediaReader{s: s}
	q := mediaQuery{}
	if r.take("not") {
		q.word = "not"
	} else if r.take("only") {
		q.word = "only"
	}
	switch q.kind = r.word(); q.kind {
	case "", "not", "and", "or", "only", "layer":
		return bad
	}
	r.take(q.kind)
	if r.s == "" {
		return q
	}
	if !r.take("and") {
		return bad
	}
	if q.cond = r.condition(false); q.cond == nil || r.s != "" {
		return bad
	}
	return q
}

// condition reads a condition, with "or" in it only if that is allowed.
func (r *mediaReader) condition(or bool) *mediaCond {
	if r.take("not") {
		if c := r.group(); c != nil {
			return &mediaCond{op: '!', kids: []*mediaCond{c}}
		}
		return nil
	}
	first := r.group()
	if first == nil {
		return nil
	}
	for _, by := range []string{"and", "or"} {
		if r.word() != by || by == "or" && !or {
			continue
		}
		c := &mediaCond{op: by[0], kids: []*mediaCond{first}}
		for r.take(by) {
			k := r.group()
			if k == nil {
				return nil
			}
			c.kids = append(c.kids, k)
		}
		return c
	}
	return first
}

// group reads what is in parentheses, or a function, of which none is known.
func (r *mediaReader) group() *mediaCond {
	n := 0
	if r.s != "" && r.s[0] != '(' {
		if _, n = ident(r.s); n == 0 || n >= len(r.s) || r.s[n] != '(' {
			return nil
		}
		switch strings.ToLower(r.s[:n]) {
		case "not", "and", "or", "url":
			return nil
		}
	}
	if r.s == "" || r.depth > 100 {
		return nil
	}
	end, open := len(r.s), 0
	closed := false
scan:
	for i := n; i < len(r.s); i++ {
		switch r.s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(r.s, i) - 1
		case '(':
			open++
		case ')':
			if open--; open == 0 {
				end, closed = i, true
				break scan
			}
		case '{', '}', ';':
			return nil
		}
	}
	in, all := r.s[min(n+1, end):end], r.s[:end]+strings.Repeat(")", max(open, 1))
	if r.s = r.s[end:]; closed {
		r.s = r.s[1:]
	}
	r.skip()
	unread := &mediaCond{op: '?', text: all}
	if n > 0 {
		if r.within && !r.style && strings.EqualFold(all[:n], "style") {
			if c := styleGroup(trimCSS(in), r.depth+1); c != nil {
				return &mediaCond{op: 'S', kids: []*mediaCond{c}}
			}
		}
		return unread
	}
	inner := &mediaReader{s: trimCSS(in), depth: r.depth + 1, within: r.within, style: r.style}
	if c := inner.condition(true); c != nil && inner.s == "" {
		return &mediaCond{op: '(', kids: []*mediaCond{c}}
	}
	if r.style {
		if c := styleFeature(in); c != nil {
			return &mediaCond{op: '(', kids: []*mediaCond{c}}
		}
		return unread
	}
	if c := parseMediaFeature(trimCSS(in)); c != nil {
		return c
	}
	return unread
}

// mediaWords are the values of features that have words for them. The first is that of
// a window on a common screen, if it isn't one of those that change.
var mediaWords = map[string]string{
	"any-hover": "hover none", "hover": "hover none", "any-pointer": "fine coarse none", "pointer": "fine coarse none",
	"color-gamut": "srgb p3 rec2020", "device-posture": "continuous folded", "display-mode": "browser fullscreen standalone minimal-ui window-controls-overlay picture-in-picture tabbed unframed",
	"dynamic-range": "standard high", "forced-colors": "none active", "inverted-colors": "none inverted", "orientation": "landscape portrait",
	"overflow-block": "scroll none paged", "overflow-inline": "scroll none", "prefers-color-scheme": "light dark", "prefers-contrast": "no-preference more less custom",
	"prefers-reduced-motion": "no-preference reduce", "prefers-reduced-transparency": "no-preference reduce",
	"scan": " progressive interlace", "scripting": "enabled initial-only none", "update": "fast slow none",
}

// mediaNumbers are the features with other values: what kind, and + if they can be
// compared and have min- and max-.
var mediaNumbers = map[string]string{
	"width": "length+", "height": "length+", "inline-size": "length+", "block-size": "length+", "device-width": "length+", "device-height": "length+",
	"aspect-ratio": "ratio+", "device-aspect-ratio": "ratio+", "resolution": "resolution+",
	"color": "integer+", "color-index": "integer+", "monochrome": "integer+", "grid": "bit",
	"horizontal-viewport-segments": "integer", "vertical-viewport-segments": "integer",
	"-webkit-device-pixel-ratio": "number*", "-webkit-transform-3d": "number",
}

// mediaFeature finds a feature and its min- or max-.
func mediaFeature(name string) (base, side, kind string) {
	base = name
	if rest, ok := strings.CutPrefix(name, "-webkit-"); ok && len(rest) > 4 && (rest[:4] == "min-" || rest[:4] == "max-") {
		base, side = "-webkit-"+rest[4:], rest[:3]
	} else if len(name) > 4 && (name[:4] == "min-" || name[:4] == "max-") {
		base, side = name[4:], name[:3]
	}
	if mediaWords[base] != "" {
		kind = "word"
	} else {
		kind = mediaNumbers[base]
	}
	if side != "" && !strings.HasSuffix(kind, "+") && !strings.HasSuffix(kind, "*") {
		return "", "", ""
	}
	return base, side, kind
}

func parseMediaFeature(s string) *mediaCond {
	name, n := ident(s)
	name = strings.ToLower(name)
	rest := ""
	if n > 0 {
		rest = trimCSS(s[n:])
		if _, side, kind := mediaFeature(name); kind != "" {
			if rest == "" {
				if side != "" {
					return nil
				}
				return &mediaCond{op: 'f', name: name}
			}
			if rest[0] == ':' {
				if v, ok := mediaValue(name, trimCSS(rest[1:])); ok {
					return &mediaCond{op: 'f', name: name, high: mediaBound{":", v}}
				}
				return nil
			}
		}
	}
	// value op feature op value, or a part of that
	var vals, ops []string
	from := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '<' && s[i] != '>' && s[i] != '=' {
			continue
		}
		op := s[i : i+1]
		if s[i] != '=' && i+1 < len(s) && s[i+1] == '=' {
			op = s[i : i+2]
		}
		vals, ops = append(vals, trimCSS(s[from:i])), append(ops, op)
		i += len(op) - 1
		from = i + 1
	}
	vals = append(vals, trimCSS(s[from:]))
	at := 0
	switch len(ops) {
	case 1:
		if _, _, kind := mediaFeature(strings.ToLower(vals[0])); kind == "" {
			at = 1
		}
	case 2:
		if at = 1; ops[0][0] != ops[1][0] || ops[0] == "=" {
			return nil
		}
	default:
		return nil
	}
	c := &mediaCond{op: 'f', name: strings.ToLower(vals[at])}
	if _, side, kind := mediaFeature(c.name); side != "" || !strings.HasSuffix(kind, "+") {
		return nil
	}
	for i, v := range vals {
		if i == at {
			continue
		}
		v, ok := mediaValue(c.name, v)
		if !ok {
			return nil
		}
		if i < at {
			c.low = mediaBound{ops[0], v}
		} else {
			c.high = mediaBound{ops[at], v}
		}
	}
	return c
}

// mediaValue checks the value of a feature and writes it as scripts get it.
func mediaValue(name, v string) (string, bool) {
	base, _, kind := mediaFeature(name)
	v = strings.ToLower(v)
	number := func(s string) (float64, bool) {
		s = trimCSS(s)
		if n := numberLen(s); n == 0 || n != len(s) {
			if s = plainMath("order", s); numberLen(s) != len(s) || s == "" {
				return 0, false
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	plain := func(f float64) string {
		if f == 0 {
			return "0"
		}
		return strconv.FormatFloat(math.Round(f*1e6)/1e6, 'f', -1, 64)
	}
	switch strings.TrimRight(kind, "+*") {
	case "word":
		return v, slices.Contains(strings.Fields(mediaWords[base]), v)
	case "integer", "bit":
		f, ok := number(v)
		return plain(f), ok && f == math.Trunc(f) && !strings.ContainsAny(v, ".") && (kind != "bit" || f == 0 || f == 1)
	case "number":
		if a, b, two := strings.Cut(v, "/"); two { // read, but never true
			x, ok := number(a)
			y, good := number(b)
			return plain(x) + "/" + plain(y), ok && good && kind == "number*"
		}
		f, ok := number(v)
		return plain(f), ok
	case "ratio":
		a, b, two := strings.Cut(v, "/")
		x, ok := number(a)
		y := 1.0
		if two && ok {
			y, ok = number(b)
		}
		if x == 0 && y == 0 {
			x = 1
		}
		return plain(x) + " / " + plain(y), ok && x >= 0 && y >= 0
	case "resolution":
		if n := numberLen(v); n > 0 {
			f, _ := strconv.ParseFloat(v[:n], 64)
			_, ok := resolution(v)
			return plain(f) + v[n:], ok && f >= 0
		}
		return v, strings.HasSuffix(v, ")") && isResolutionMath(v)
	case "length":
		if f, ok := number(v); ok {
			return plain(f), f == 0
		}
		if n := numberLen(v); n > 0 {
			if f, _ := strconv.ParseFloat(v[:n], 64); v[n:] != "%" && !strings.ContainsAny(v[n:], " \t\n\r\f") {
				if _, ok := (Screen{W: 1, H: 1}).mediaLength(v); ok {
					return plain(f) + v[n:], true
				}
			}
			return "", false
		}
		if strings.HasSuffix(v, ")") && !strings.Contains(v, "%") {
			f, ok := (Screen{W: 1, H: 1}).mediaLength(v)
			if ok && !hasViewUnit(v) && !strings.Contains(v, "em") {
				return "calc(" + plain(f) + "px)", true
			}
			return v, ok
		}
	}
	return "", false
}

// isResolutionMath reports whether v is calculated with one resolution and numbers.
func isResolutionMath(v string) bool {
	_, ok := resolutionMath(v)
	return ok
}

func resolutionMath(v string) (float64, bool) {
	in, ok := strings.CutPrefix(v, "calc(")
	if !ok {
		return 0, false
	}
	f := strings.Fields(strings.TrimSuffix(in, ")"))
	if len(f) != 3 || f[1] != "*" && f[1] != "/" {
		return 0, false
	}
	if f[1] == "*" {
		if _, err := strconv.ParseFloat(f[0], 64); err == nil {
			f[0], f[2] = f[2], f[0]
		}
	}
	r, ok := resolution(f[0])
	by, err := strconv.ParseFloat(f[2], 64)
	if f[1] == "/" {
		by = 1 / by
	}
	return r * by, ok && err == nil
}

func (on Screen) mediaLength(v string) (float64, bool) {
	if v == "0" {
		return 0, true
	}
	if hasFontUnit(v) {
		st := on.initial()
		v = (*fontUnits)(nil).toPx(v, st, st, true)
	}
	if inRoom(v) {
		v = on.roomToPx(v, nil)
	}
	l, ok := parseLen(v)
	if !ok {
		return 0, false
	}
	return ResolveViewport(l, on.medium(), 0, on.W, on.H)
}

func (q mediaQuery) String() string {
	if q.bad {
		return "not all"
	}
	out := q.word
	if out != "" {
		out += " "
	}
	if q.cond == nil {
		return out + q.kind
	}
	if q.kind != "all" || out != "" {
		out += q.kind + " and "
	}
	return out + q.cond.String()
}

func (c *mediaCond) String() string {
	switch c.op {
	case '!':
		return "not " + c.kids[0].String()
	case '(':
		return "(" + c.kids[0].String() + ")"
	case 'a', 'o':
		by := map[byte]string{'a': " and ", 'o': " or "}[c.op]
		var parts []string
		for _, k := range c.kids {
			parts = append(parts, k.String())
		}
		return strings.Join(parts, by)
	case '?':
		return c.text
	case 'S':
		return "style(" + c.kids[0].String() + ")"
	case 's', 'r':
		return c.styleText()
	}
	out := c.name
	if c.low.op != "" {
		out = c.low.val + " " + c.low.op + " " + out
	}
	if c.high.op == ":" {
		out += ": " + c.high.val
	} else if c.high.op != "" {
		out += " " + c.high.op + " " + c.high.val
	}
	return "(" + out + ")"
}

func (q mediaQuery) on(on *Screen) bool {
	if q.bad {
		return false
	}
	kind := "screen"
	if on.As != nil && on.As.Type != "" {
		kind = on.As.Type
	}
	is := truthOf(q.kind == "all" || q.kind == kind)
	if is == yes && q.cond != nil {
		is = q.cond.on(on)
	}
	if q.word == "not" {
		return is == no
	}
	return is == yes
}

func (c *mediaCond) on(on *Screen) truth {
	switch c.op {
	case '?':
		return unknown
	case '(', 'S':
		return c.kids[0].on(on)
	case 's', 'r':
		return on.within.has(c)
	case '!':
		switch c.kids[0].on(on) {
		case yes:
			return no
		case no:
			return yes
		}
		return unknown
	case 'a', 'o':
		stop, out := no, yes
		if c.op == 'o' {
			stop, out = yes, no
		}
		for _, k := range c.kids {
			switch k.on(on) {
			case stop:
				return stop
			case unknown:
				out = unknown
			}
		}
		return out
	}
	base, _, kind := mediaFeature(c.name)
	switch {
	case on.roomless:
		return unknown
	case on.Within: // a container has a size and nothing else
		switch base {
		case "width", "height", "inline-size", "block-size", "aspect-ratio", "orientation":
		default:
			return unknown
		}
	case base == "inverted-colors", base == "inline-size", base == "block-size":
		return unknown // Chromium reads them, but has them switched off
	case kind == "number*" && strings.Contains(c.high.val, "/"):
		return unknown
	}
	return truthOf(on.feature(c))
}

// feature reports whether a feature is there or has the value that a condition says.
func (on *Screen) feature(c *mediaCond) bool {
	base, side, kind := mediaFeature(c.name)
	if kind == "word" {
		is, _, _ := strings.Cut(mediaWords[base], " ")
		switch base {
		case "prefers-reduced-motion":
			if ReducedMotion() {
				is = "reduce"
			}
		case "prefers-color-scheme":
			if on.Dark {
				is = "dark"
			}
		case "orientation":
			if on.H >= on.W {
				is = "portrait"
			}
		}
		if on.As != nil && on.As.Is[base] != "" {
			if is = on.As.Is[base]; base == "color-gamut" && c.high.op != "" { // a wide one has the narrow ones too
				return c.high.val == is || c.high.val == "srgb" || c.high.val == "p3" && is == "rec2020"
			}
		}
		if c.high.op == "" {
			return is != "" && is != "none" && is != "no-preference"
		}
		return c.high.val == is
	}
	var is float64
	switch base {
	case "width", "inline-size":
		is = on.W
	case "height", "block-size":
		is = on.H
	case "aspect-ratio":
		is = on.W / on.H
	case "device-width":
		is, _ = on.whole()
	case "device-height":
		_, is = on.whole()
	case "device-aspect-ratio":
		w, h := on.whole()
		is = w / h
	case "resolution", "-webkit-device-pixel-ratio":
		is = on.ratio()
	case "color":
		is = 8
	case "-webkit-transform-3d", "horizontal-viewport-segments", "vertical-viewport-segments":
		is = 1
		if on != nil && on.As != nil && on.As.Is[base] == "2" {
			is = 2
		}
	}
	if is == NoRoom {
		is = 0
	}
	if c.low.op == "" && c.high.op == "" {
		return is != 0
	}
	near := 0.0
	if on.ratio() == is && strings.HasPrefix(kind, "resolution") {
		near = 1e-4 // 96dpi and 2.54cm are not exact
	}
	holds := func(a float64, op string, b float64) bool {
		switch op {
		case "<":
			return a < b-near
		case "<=":
			return a <= b+near
		case ">":
			return a > b+near
		case ">=":
			return a >= b-near
		}
		return a == b || !math.IsInf(b, 0) && math.Abs(a-b) <= max(near, 1e-9*math.Abs(b))
	}
	if c.low.op != "" && !holds(on.mediaNumber(kind, c.low.val), c.low.op, is) {
		return false
	}
	op := c.high.op
	switch {
	case op == "":
		return true
	case side == "min":
		op = ">="
	case side == "max":
		op = "<="
	}
	return holds(is, op, on.mediaNumber(kind, c.high.val))
}

// mediaNumber is a value that mediaValue wrote.
func (on *Screen) mediaNumber(kind, v string) float64 {
	switch strings.TrimRight(kind, "+*") {
	case "length":
		if on.within != nil && on.within.st != nil {
			v = oneLength.compute(v, on.within.st, on.within.lengths)
		}
		f, _ := on.mediaLength(v)
		return f
	case "ratio":
		a, b, _ := strings.Cut(v, " / ")
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		return x / y
	case "resolution":
		if f, ok := resolution(v); ok {
			return f
		}
		f, _ := resolutionMath(v)
		return f
	}
	f, _ := strconv.ParseFloat(v, 64)
	return f
}

// mediaCondition evaluates a condition without a type, like that of @container.
func mediaCondition(s string, on Screen) bool {
	r := &mediaReader{s: trimCSS(s)}
	c := r.condition(true)
	return c != nil && r.s == "" && c.on(&on) == yes
}

// strange reports whether something in c isn't known. No container is asked such a
// condition in Chromium, whatever else is in it.
func (c *mediaCond) strange(on *Screen) bool {
	if len(c.kids) == 0 {
		return c.op != 's' && c.op != 'r' && c.on(on) == unknown
	}
	return slices.ContainsFunc(c.kids, func(k *mediaCond) bool { return k.strange(on) })
}

// about finds what c asks for: a width or a height, and custom properties.
func (c *mediaCond) about() (sized, tall, styles bool) {
	switch c.op {
	case 'S':
		return false, false, true
	case '?', '!', '(', 'a', 'o':
	default:
		base, _, _ := mediaFeature(c.name)
		return true, base == "height" || base == "block-size" || base == "aspect-ratio" || base == "orientation", false
	}
	for _, k := range c.kids {
		a, b, d := k.about()
		sized, tall, styles = sized || a, tall || b, styles || d
	}
	return sized, tall, styles
}
