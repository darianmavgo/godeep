package engine

import (
	"strings"

	"golang.org/x/net/html"
)

type simpleKind uint8

const (
	sTag simpleKind = iota
	sUniversal
	sID
	sClass
	sAttr
	sPseudo
	sNot
)

type simpleSel struct {
	kind  simpleKind
	name  string // tag/id/class/attribute/pseudo-class name
	op    string // attribute operator: "", "=", "~=", "|=", "^=", "$=", "*="
	value string
	ci    bool // attribute value case-insensitive ([a=b i])
	a, b  int  // an+b for nth-*
	not   []*complexSel
}

type compound struct {
	simples []simpleSel
}

// complexSel is a complex selector: compounds joined by combinators, stored
// left to right. comb[i] joins parts[i] and parts[i+1]: ' ', '>', '+', '~'.
type complexSel struct {
	parts  []compound
	comb   []byte
	pseudo string // pseudo-element: before, after, first-line, first-letter
	spec   int    // specificity a<<20 | b<<10 | c
}

// parseSelectorList parses a selector group. ok is false if any selector in
// the list is invalid (the whole rule is then dropped, CSS2.1 §4.1.7).
func parseSelectorList(vals []cv) ([]*complexSel, bool) {
	var out []*complexSel
	start := 0
	for i := 0; i <= len(vals); i++ {
		if i == len(vals) || vals[i].Kind == tComma && !vals[i].Block {
			s, ok := parseComplex(trimWS(vals[start:i]), true)
			if !ok {
				return nil, false
			}
			out = append(out, s)
			start = i + 1
		}
	}
	return out, len(out) > 0
}

func parseComplex(vals []cv, allowPseudoElement bool) (*complexSel, bool) {
	if len(vals) == 0 {
		return nil, false
	}
	s := &complexSel{}
	i := 0
	for {
		c, n, pe, ok := parseCompound(vals[i:])
		if !ok {
			return nil, false
		}
		i += n
		s.parts = append(s.parts, c)
		if pe != "" {
			if !allowPseudoElement {
				return nil, false
			}
			s.pseudo = pe
			// A pseudo-element must end the selector.
			if len(trimWS(vals[i:])) != 0 {
				return nil, false
			}
			break
		}
		// Combinator.
		ws := false
		for i < len(vals) && vals[i].Kind == tWhitespace && !vals[i].Block {
			ws = true
			i++
		}
		if i >= len(vals) {
			break
		}
		comb := byte(' ')
		if v := vals[i]; !v.Block && v.Kind == tDelim && (v.Value == ">" || v.Value == "+" || v.Value == "~") {
			comb = v.Value[0]
			i++
			for i < len(vals) && vals[i].Kind == tWhitespace && !vals[i].Block {
				i++
			}
		} else if !ws {
			return nil, false
		}
		if i >= len(vals) {
			return nil, false
		}
		s.comb = append(s.comb, comb)
	}
	s.spec = specificity(s)
	return s, true
}

// parseCompound parses one compound selector from the start of vals and
// returns how many values it used and any trailing pseudo-element.
func parseCompound(vals []cv) (compound, int, string, bool) {
	var c compound
	i := 0
	first := true
	pe := ""
	for i < len(vals) {
		v := vals[i]
		if pe != "" {
			// Nothing may follow a pseudo-element (other than whitespace / end).
			if v.Kind == tWhitespace && !v.Block {
				break
			}
			return c, 0, "", false
		}
		switch {
		case v.Block && v.Kind == tLBracket:
			a, ok := parseAttrSel(v.Children)
			if !ok {
				return c, 0, "", false
			}
			c.simples = append(c.simples, a)
			i++
		case v.Block:
			return c, 0, "", false
		case v.Kind == tIdent && first:
			c.simples = append(c.simples, simpleSel{kind: sTag, name: v.Value})
			i++
		case v.isDelim("*") && first:
			c.simples = append(c.simples, simpleSel{kind: sUniversal})
			i++
			// Namespace prefix "*|" — accept and ignore.
			if i+1 < len(vals) && vals[i].isDelim("|") {
				i++
				if vals[i].Kind == tIdent {
					c.simples[len(c.simples)-1] = simpleSel{kind: sTag, name: vals[i].Value}
					i++
				} else if vals[i].isDelim("*") {
					i++
				}
			}
		case v.Kind == tHash:
			if !v.HashID {
				return c, 0, "", false
			}
			c.simples = append(c.simples, simpleSel{kind: sID, name: v.Value})
			i++
		case v.isDelim("."):
			if i+1 >= len(vals) || vals[i+1].Kind != tIdent || vals[i+1].Block {
				return c, 0, "", false
			}
			c.simples = append(c.simples, simpleSel{kind: sClass, name: vals[i+1].Value})
			i += 2
		case v.Kind == tColon:
			i++
			double := false
			if i < len(vals) && vals[i].Kind == tColon && !vals[i].Block {
				double = true
				i++
			}
			if i >= len(vals) {
				return c, 0, "", false
			}
			n := vals[i]
			i++
			switch {
			case n.Kind == tIdent && !n.Block:
				name := strings.ToLower(n.Value)
				switch name {
				case "before", "after", "first-line", "first-letter":
					pe = name
					continue
				}
				if double {
					return c, 0, "", false
				}
				if !knownPseudoClass[name] {
					return c, 0, "", false
				}
				c.simples = append(c.simples, simpleSel{kind: sPseudo, name: name})
			case n.Kind == tFunction && !n.Block && !double:
				name := strings.ToLower(n.Value)
				ss, ok := parsePseudoFunc(name, n.Children)
				if !ok {
					return c, 0, "", false
				}
				c.simples = append(c.simples, ss)
			default:
				return c, 0, "", false
			}
		case v.Kind == tWhitespace, v.Kind == tComma, v.Kind == tDelim && (v.Value == ">" || v.Value == "+" || v.Value == "~"):
			if len(c.simples) == 0 && pe == "" {
				return c, 0, "", false
			}
			return c, i, pe, true
		default:
			return c, 0, "", false
		}
		first = false
	}
	if len(c.simples) == 0 && pe == "" {
		return c, 0, "", false
	}
	return c, i, pe, true
}

var knownPseudoClass = map[string]bool{
	"first-child": true, "last-child": true, "only-child": true,
	"first-of-type": true, "last-of-type": true, "only-of-type": true,
	"root": true, "empty": true, "link": true, "visited": true, "any-link": true,
	"hover": true, "active": true, "focus": true, "target": true,
	"enabled": true, "disabled": true, "checked": true, "focus-within": true, "focus-visible": true,
}

func parseAttrSel(vals []cv) (simpleSel, bool) {
	vals = trimWS(vals)
	s := simpleSel{kind: sAttr}
	i := 0
	if i < len(vals) && vals[i].isDelim("*") || i < len(vals) && vals[i].isDelim("|") {
		// namespace prefix
		if vals[i].isDelim("*") {
			i++
		}
		if i < len(vals) && vals[i].isDelim("|") {
			i++
		} else {
			return s, false
		}
	}
	if i >= len(vals) || vals[i].Kind != tIdent || vals[i].Block {
		return s, false
	}
	s.name = vals[i].Value
	i++
	if i+1 < len(vals) && vals[i].isDelim("|") && vals[i+1].Kind == tIdent {
		s.name = vals[i+1].Value
		i += 2
	}
	for i < len(vals) && vals[i].Kind == tWhitespace {
		i++
	}
	if i == len(vals) {
		return s, true
	}
	v := vals[i]
	switch {
	case v.isDelim("="):
		s.op = "="
		i++
	case v.Kind == tDelim && strings.Contains("~|^$*", v.Value) && i+1 < len(vals) && vals[i+1].isDelim("="):
		s.op = v.Value + "="
		i += 2
	default:
		return s, false
	}
	for i < len(vals) && vals[i].Kind == tWhitespace {
		i++
	}
	if i >= len(vals) || (vals[i].Kind != tIdent && vals[i].Kind != tString) || vals[i].Block {
		return s, false
	}
	s.value = vals[i].Value
	i++
	for i < len(vals) && vals[i].Kind == tWhitespace {
		i++
	}
	if i < len(vals) && vals[i].isIdent("i") {
		s.ci = true
		i++
	} else if i < len(vals) && vals[i].isIdent("s") {
		i++
	}
	for i < len(vals) && vals[i].Kind == tWhitespace {
		i++
	}
	return s, i == len(vals)
}

func parsePseudoFunc(name string, args []cv) (simpleSel, bool) {
	args = trimWS(args)
	switch name {
	case "lang":
		if len(args) != 1 || (args[0].Kind != tIdent && args[0].Kind != tString) {
			return simpleSel{}, false
		}
		return simpleSel{kind: sPseudo, name: "lang", value: args[0].Value}, true
	case "not":
		list, ok := parseSelectorListNoPE(args)
		if !ok {
			return simpleSel{}, false
		}
		return simpleSel{kind: sNot, not: list}, true
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		a, b, ok := parseNth(args)
		if !ok {
			return simpleSel{}, false
		}
		return simpleSel{kind: sPseudo, name: name, a: a, b: b}, true
	}
	return simpleSel{}, false
}

func parseSelectorListNoPE(vals []cv) ([]*complexSel, bool) {
	var out []*complexSel
	start := 0
	for i := 0; i <= len(vals); i++ {
		if i == len(vals) || vals[i].Kind == tComma && !vals[i].Block {
			s, ok := parseComplex(trimWS(vals[start:i]), false)
			if !ok {
				return nil, false
			}
			out = append(out, s)
			start = i + 1
		}
	}
	return out, len(out) > 0
}

// parseNth parses an+b from its serialized form.
func parseNth(args []cv) (int, int, bool) {
	s := strings.ToLower(strings.ReplaceAll(cvString(args), " ", ""))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	n := strings.Index(s, "n")
	if n < 0 {
		b, ok := atoi(s)
		return 0, b, ok
	}
	var a int
	switch as := s[:n]; as {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		v, ok := atoi(as)
		if !ok {
			return 0, 0, false
		}
		a = v
	}
	bs := s[n+1:]
	if bs == "" {
		return a, 0, true
	}
	if bs[0] != '+' && bs[0] != '-' {
		return 0, 0, false
	}
	b, ok := atoi(bs)
	return a, b, ok
}

func atoi(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

func specificity(s *complexSel) int {
	var a, b, c int
	var count func(cs []compound)
	count = func(cs []compound) {
		for _, p := range cs {
			for _, ss := range p.simples {
				switch ss.kind {
				case sID:
					a++
				case sClass, sAttr, sPseudo:
					b++
				case sTag:
					c++
				case sNot:
					// :not() takes the specificity of its most specific argument.
					best := 0
					for _, n := range ss.not {
						best = max(best, n.spec)
					}
					a += best >> 20
					b += (best >> 10) & 1023
					c += best & 1023
				}
			}
		}
	}
	count(s.parts)
	if s.pseudo != "" {
		c++
	}
	return a<<20 | min(b, 1023)<<10 | min(c, 1023)
}

// --- matching ---

// matcher holds document-wide matching context.
type matcher struct {
	xml bool // XHTML: element and attribute names are case-sensitive
}

func (m *matcher) matches(s *complexSel, n *html.Node) bool {
	return m.matchFrom(s, len(s.parts)-1, n)
}

func (m *matcher) matchFrom(s *complexSel, i int, n *html.Node) bool {
	if !m.matchCompound(&s.parts[i], n) {
		return false
	}
	if i == 0 {
		return true
	}
	switch s.comb[i-1] {
	case ' ':
		for p := parentElement(n); p != nil; p = parentElement(p) {
			if m.matchFrom(s, i-1, p) {
				return true
			}
		}
	case '>':
		if p := parentElement(n); p != nil {
			return m.matchFrom(s, i-1, p)
		}
	case '+':
		if p := prevElement(n); p != nil {
			return m.matchFrom(s, i-1, p)
		}
	case '~':
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if m.matchFrom(s, i-1, p) {
				return true
			}
		}
	}
	return false
}

func (m *matcher) matchCompound(c *compound, n *html.Node) bool {
	for i := range c.simples {
		if !m.matchSimple(&c.simples[i], n) {
			return false
		}
	}
	return true
}

func (m *matcher) eqName(a, b string) bool {
	if m.xml {
		return a == b
	}
	return strings.EqualFold(a, b)
}

func (m *matcher) matchSimple(s *simpleSel, n *html.Node) bool {
	switch s.kind {
	case sUniversal:
		return true
	case sTag:
		return m.eqName(n.Data, s.name)
	case sID:
		v, ok := attr(n, "id")
		return ok && v == s.name
	case sClass:
		v, ok := attr(n, "class")
		if !ok {
			return false
		}
		for _, f := range strings.FieldsFunc(v, isHTMLSpace) {
			if f == s.name {
				return true
			}
		}
		return false
	case sAttr:
		var v string
		found := false
		for _, a := range n.Attr {
			if m.eqName(a.Key, s.name) {
				v, found = a.Val, true
				break
			}
		}
		if !found {
			return false
		}
		want := s.value
		if s.ci || (!m.xml && caseInsensitiveAttr[strings.ToLower(s.name)]) {
			v, want = strings.ToLower(v), strings.ToLower(want)
		}
		switch s.op {
		case "":
			return true
		case "=":
			return v == want
		case "~=":
			if want == "" || strings.ContainsFunc(want, isHTMLSpace) {
				return false
			}
			for _, f := range strings.FieldsFunc(v, isHTMLSpace) {
				if f == want {
					return true
				}
			}
			return false
		case "|=":
			return v == want || strings.HasPrefix(v, want+"-")
		case "^=":
			return want != "" && strings.HasPrefix(v, want)
		case "$=":
			return want != "" && strings.HasSuffix(v, want)
		case "*=":
			return want != "" && strings.Contains(v, want)
		}
		return false
	case sNot:
		for _, x := range s.not {
			if m.matches(x, n) {
				return false
			}
		}
		return true
	case sPseudo:
		return m.matchPseudo(s, n)
	}
	return false
}

var caseInsensitiveAttr = map[string]bool{
	"type": true, "lang": true, "dir": true, "align": true, "valign": true, "nowrap": true,
	"checked": true, "disabled": true, "rules": true, "frame": true, "method": true, "charset": true,
}

func (m *matcher) matchPseudo(s *simpleSel, n *html.Node) bool {
	switch s.name {
	case "first-child":
		return prevElement(n) == nil && parentElement(n) != nil
	case "last-child":
		return nextElement(n) == nil && parentElement(n) != nil
	case "only-child":
		return prevElement(n) == nil && nextElement(n) == nil && parentElement(n) != nil
	case "first-of-type", "last-of-type", "only-of-type":
		before, after := 0, 0
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if p.Data == n.Data {
				before++
			}
		}
		for p := nextElement(n); p != nil; p = nextElement(p) {
			if p.Data == n.Data {
				after++
			}
		}
		switch s.name {
		case "first-of-type":
			return before == 0
		case "last-of-type":
			return after == 0
		}
		return before == 0 && after == 0
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		idx := 1
		step := prevElement
		if strings.Contains(s.name, "last") {
			step = nextElement
		}
		for p := step(n); p != nil; p = step(p) {
			if !strings.HasSuffix(s.name, "of-type") || p.Data == n.Data {
				idx++
			}
		}
		if s.a == 0 {
			return idx == s.b
		}
		k := idx - s.b
		return k%s.a == 0 && k/s.a >= 0
	case "root":
		return n.Parent != nil && n.Parent.Type == html.DocumentNode
	case "empty":
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode || c.Type == html.TextNode && c.Data != "" {
				return false
			}
		}
		return true
	case "link", "any-link":
		if _, ok := attr(n, "href"); ok {
			switch strings.ToLower(n.Data) {
			case "a", "area", "link":
				return true
			}
		}
		return false
	case "lang":
		for p := n; p != nil; p = parentElement(p) {
			v, ok := attr(p, "lang")
			if !ok {
				v, ok = attr(p, "xml:lang")
			}
			if ok {
				v, w := strings.ToLower(v), strings.ToLower(s.value)
				return v == w || strings.HasPrefix(v, w+"-")
			}
		}
		return false
	case "enabled":
		return isFormControl(n) && !hasAttr(n, "disabled")
	case "disabled":
		return isFormControl(n) && hasAttr(n, "disabled")
	case "checked":
		return strings.EqualFold(n.Data, "input") && hasAttr(n, "checked") || strings.EqualFold(n.Data, "option") && hasAttr(n, "selected")
	}
	// visited, hover, active, focus, target: never match in a static render.
	return false
}

func isFormControl(n *html.Node) bool {
	switch strings.ToLower(n.Data) {
	case "input", "button", "select", "textarea", "option", "optgroup", "fieldset":
		return true
	}
	return false
}

// --- DOM helpers ---

func isHTMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		// A namespaced attribute (svg:id, xml:id) is not the HTML attribute
		// of the same local name. && binds tighter than ||, so the old
		// condition matched any equal-fold key and ignored the namespace.
		if a.Namespace != "" {
			continue
		}
		if a.Key == key || strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func hasAttr(n *html.Node, key string) bool {
	_, ok := attr(n, key)
	return ok
}

func parentElement(n *html.Node) *html.Node {
	if n.Parent != nil && n.Parent.Type == html.ElementNode {
		return n.Parent
	}
	return nil
}

func prevElement(n *html.Node) *html.Node {
	for p := n.PrevSibling; p != nil; p = p.PrevSibling {
		if p.Type == html.ElementNode {
			return p
		}
	}
	return nil
}

func nextElement(n *html.Node) *html.Node {
	for p := n.NextSibling; p != nil; p = p.NextSibling {
		if p.Type == html.ElementNode {
			return p
		}
	}
	return nil
}
