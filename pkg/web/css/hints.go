package css

import (
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// hintAttrs are the attributes that hints reads: what old pages, mails and
// editors say how a page looks with. Elements that have none can share a style.
var hintAttrs = [...]string{"align", "color", "face", "size", "type", "text", "background", "clear", "nowrap", "width", "valign", "rules", "frame", "topmargin", "leftmargin", "marginwidth", "marginheight", "wrap"}

// hinted reports whether an attribute may say how n looks.
func hinted(n *dom.Node) bool {
	switch n.Tag {
	case "a":
		b := bodyOf(n)
		return b != nil && b.Get("link") != ""
	case "font", "body", "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "br", "ul", "ol", "li", "caption", "col", "colgroup", "thead", "tbody", "tfoot", "legend", "pre", "marquee":
	default:
		return false
	}
	for _, a := range hintAttrs {
		if n.HasAttr(a) {
			return true
		}
	}
	return false
}

func bodyOf(n *dom.Node) *dom.Node {
	for ; n != nil; n = n.Parent {
		if n.Tag == "body" {
			return n
		}
	}
	return nil
}

// hints says what the attributes of n that are not CSS make of it, as Blink's
// CollectStyleForPresentationAttribute does. Pictures, frames, rules and
// what tables had already are in computeStyle.
func hints(n *dom.Node, hint func(prop, val string)) {
	get := func(name string) string { return strings.TrimSpace(n.Get(name)) }
	colored := func(prop, name string) {
		if c, ok := legacyColor(n.Get(name)); ok {
			hint(prop, c)
		}
	}
	picture := func() {
		if u := get("background"); u != "" && !strings.ContainsAny(u, "\"\\\n") {
			hint("background-image", `url("`+u+`")`)
		}
	}
	align := func() {
		switch at := strings.ToLower(get("align")); at {
		case "middle", "center":
			hint("text-align", "-webkit-center")
		case "left", "right":
			hint("text-align", "-webkit-"+at)
		case "justify", "start", "end":
			hint("text-align", at)
		}
	}
	switch n.Tag {
	case "a":
		if b := bodyOf(n); b != nil && n.HasAttr("href") {
			if c, ok := legacyColor(b.Get("link")); ok {
				hint("color", c)
			}
		}
	case "font":
		colored("color", "color")
		if f := get("face"); f != "" {
			hint("font-family", f)
		}
		if s := fontSize(n.Get("size")); s != "" {
			hint("font-size", s)
		}
	case "body":
		colored("color", "text")
		picture()
		for _, a := range [4][3]string{{"marginwidth", "margin-left", "margin-right"}, {"leftmargin", "margin-left", "margin-right"}, {"marginheight", "margin-top", "margin-bottom"}, {"topmargin", "margin-top", "margin-bottom"}} {
			if l := htmlLength(n.Get(a[0]), true); l != "" {
				hint(a[1], l)
				hint(a[2], l)
			}
		}
	case "p", "div", "thead", "tbody", "tfoot", "tr", "td", "th", "col", "colgroup":
		align()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		switch at := strings.ToLower(get("align")); at {
		case "middle":
			hint("text-align", "center")
		case "left", "right", "center", "justify", "start", "end":
			hint("text-align", at)
		}
	case "br":
		switch c := strings.ToLower(get("clear")); c {
		case "all":
			hint("clear", "both")
		case "left", "right", "both":
			hint("clear", c)
		}
	case "ul", "ol", "li":
		listHint(n, hint)
	case "caption":
		if strings.EqualFold(get("align"), "bottom") {
			hint("caption-side", "bottom")
		}
	case "pre":
		if n.HasAttr("wrap") {
			hint("white-space", "pre-wrap")
		}
	case "table":
		switch at := strings.ToLower(get("align")); at {
		case "left", "right":
			hint("float", at)
		}
		tableRules(n, hint)
	}
	switch n.Tag {
	case "table", "thead", "tbody", "tfoot", "tr", "td", "th":
		picture()
	}
	switch n.Tag {
	case "td", "th":
		if n.HasAttr("nowrap") {
			hint("white-space", "nowrap")
		}
		cellRules(n, hint)
	case "col", "colgroup":
		if l := htmlLength(n.Get("width"), true); l != "" {
			hint("width", l)
		}
	case "thead", "tbody", "tfoot":
		switch v := strings.ToLower(get("valign")); v {
		case "top", "middle", "bottom", "baseline":
			hint("vertical-align", v)
		}
	}
}

func listHint(n *dom.Node, hint func(prop, val string)) {
	kind := strings.TrimSpace(n.Get("type"))
	if kind == "" {
		return
	}
	if n.Tag != "ul" {
		if name := map[string]string{"a": "lower-alpha", "A": "upper-alpha", "i": "lower-roman", "I": "upper-roman", "1": "decimal"}[kind]; name != "" {
			hint("list-style-type", name)
			return
		}
	}
	if n.Tag != "ol" {
		switch kind = strings.ToLower(kind); kind {
		case "disc", "circle", "square", "none":
			hint("list-style-type", kind)
		}
	}
}

// asciiLower is s with small letters for A to Z only, as HTML compares its keywords.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			r += 32
		}
		return r
	}, s)
}

// leadingInt is the whole number that s begins with, 0 if with none.
func leadingInt(s string) (v int) {
	s = strings.TrimLeft(s, " \t\n\f\r+-")
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && v < 1e6; i++ {
		v = v*10 + int(s[i]-'0')
	}
	return v
}

// tableRules is what the rules and frame of a table make of its edge.
func tableRules(n *dom.Node, hint func(prop, val string)) {
	rules := false
	switch asciiLower(n.Get("rules")) {
	case "none", "groups", "rows", "cols", "all":
		rules = true
		hint("border-collapse", "collapse")
	}
	sides, ok := map[string]string{"void": "", "above": "t", "below": "b", "hsides": "tb", "vsides": "lr", "lhs": "l", "rhs": "r", "box": "tblr", "border": "tblr"}[strings.ToLower(n.Get("frame"))]
	if !ok {
		if w, _, _ := tableBorder(n); rules && w == "" && !n.HasAttr("bordercolor") {
			for _, side := range [4]string{"top", "right", "bottom", "left"} {
				hint("border-"+side+"-style", "hidden") // it wins over the edges of the cells
			}
		}
		return
	}
	for _, side := range [4]string{"top", "right", "bottom", "left"} {
		hint("border-"+side+"-width", "thin")
		if strings.Contains(sides, side[:1]) {
			hint("border-"+side+"-style", "solid")
		} else {
			hint("border-"+side+"-style", "hidden")
		}
	}
}

// cellRules is what the rules of its table make of the edges of a cell.
func cellRules(n *dom.Node, hint func(prop, val string)) {
	t := n.Parent
	for t != nil && t.Tag != "table" {
		t = t.Parent
	}
	if t == nil || !t.HasAttr("rules") {
		return
	}
	var sides []string
	switch strings.ToLower(t.Get("rules")) {
	case "rows":
		sides = []string{"top", "bottom"}
	case "cols":
		sides = []string{"left", "right"}
	case "all":
		sides = []string{"top", "right", "bottom", "left"}
	case "none", "groups":
		for _, side := range [4]string{"top", "right", "bottom", "left"} {
			hint("border-"+side+"-width", "0")
		}
		return
	}
	for _, side := range sides {
		hint("border-"+side+"-width", "thin")
		hint("border-"+side+"-style", "solid")
		hint("border-"+side+"-color", "inherit")
	}
}

// fontSize is the CSS size for the size of a <font>: 1 to 7, or + and - from 3.
func fontSize(s string) string {
	s = strings.TrimLeft(s, " \t\n\f\r")
	if s == "" {
		return ""
	}
	sign := s[0]
	if sign == '+' || sign == '-' {
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return ""
	}
	v, err := strconv.Atoi(s[:end])
	if err != nil {
		v = 7
	}
	switch sign {
	case '+':
		v += 3
	case '-':
		v = 3 - v
	}
	return [...]string{"x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large"}[max(1, min(v, 7))-1]
}

// htmlLength reads a length as HTML's attributes have it: "10", "10px", "50%".
func htmlLength(s string, zero bool) string {
	s = strings.TrimLeft(s, " \t\n\f\r+")
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.') {
		end++
	}
	f, err := strconv.ParseFloat(s[:end], 64)
	if err != nil || math.IsInf(f, 0) || f == 0 && !zero {
		return ""
	}
	unit := "px"
	if end < len(s) && s[end] == '%' {
		unit = "%"
	}
	return strconv.FormatFloat(f, 'f', -1, 64) + unit
}

// legacyColor reads a color as HTML's attributes have it, where anything is
// one: a name, #rgb, or else hexadecimal digits with noughts for the rest.
func legacyColor(s string) (string, bool) {
	if s = strings.TrimSpace(s); s == "" || strings.EqualFold(s, "transparent") {
		return "", false
	}
	if s[0] != '#' {
		if _, current, ok := ParseColor(s); ok && !current && !strings.ContainsAny(s, "(") {
			return s, true
		}
	}
	hex := func(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f' }
	all := func(s string) bool {
		for i := range len(s) {
			if !hex(s[i]) {
				return false
			}
		}
		return true
	}
	if s[0] == '#' && (len(s) == 4 || len(s) == 7) && all(s[1:]) {
		return s, true
	}
	var d []byte
	for i, r := range s {
		switch {
		case len(d) >= 128:
		case i == 0 && r == '#':
		case r > 0xffff:
			d = append(d, '0', '0')
		case r < 0x80 && hex(byte(r)):
			d = append(d, byte(r))
		default:
			d = append(d, '0')
		}
	}
	for len(d) == 0 || len(d)%3 != 0 {
		d = append(d, '0')
	}
	n := len(d) / 3
	r, g, b := d[:n], d[n:2*n], d[2*n:]
	if n > 8 {
		r, g, b, n = r[n-8:], g[n-8:], b[n-8:], 8
	}
	for n > 2 && r[0] == '0' && g[0] == '0' && b[0] == '0' {
		r, g, b, n = r[1:], g[1:], b[1:], n-1
	}
	two := func(p []byte) string {
		if len(p) == 1 {
			return "0" + string(p)
		}
		return string(p[:2])
	}
	return "#" + two(r) + two(g) + two(b), true
}
