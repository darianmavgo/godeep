package webref

import (
	"fmt"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// simpleSelector is one compound selector: tag, #id, .class and [attr] /
// [attr="value"] tests, all of which must match one element.
type simpleSelector struct {
	tag     string
	id      string
	classes []string
	attrs   []attrTest
}

type attrTest struct {
	name  string
	value string
	has   bool // [name] with no value
}

// cssSelector is a descendant chain ("form #identifierNext button") of
// compound selectors, enough to find sign-in form controls without a full
// selector engine.
type cssSelector []simpleSelector

// parseSelector parses a descendant chain of compound selectors. Each part
// may be tag, #id, .class, [attr] or [attr="value"] (quotes optional).
func parseSelector(s string) (cssSelector, error) {
	var out cssSelector
	for _, part := range splitSelectorParts(s) {
		ss, err := parseCompound(part)
		if err != nil {
			return nil, err
		}
		out = append(out, ss)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("selector %q: empty", s)
	}
	return out, nil
}

// splitSelectorParts splits on whitespace outside [...] brackets.
func splitSelectorParts(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	quote := byte(0)
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			if depth > 0 {
				depth--
			}
		case (c == ' ' || c == '\t' || c == '\n') && depth == 0:
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return parts
}

func parseCompound(s string) (simpleSelector, error) {
	var ss simpleSelector
	i := 0
	readIdent := func() string {
		start := i
		for i < len(s) && s[i] != '#' && s[i] != '.' && s[i] != '[' {
			i++
		}
		return s[start:i]
	}
	ss.tag = strings.ToLower(readIdent())
	if ss.tag == "*" {
		ss.tag = ""
	}
	for i < len(s) {
		switch s[i] {
		case '#':
			i++
			ss.id = readIdent()
		case '.':
			i++
			ss.classes = append(ss.classes, readIdent())
		case '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return ss, fmt.Errorf("selector %q: unclosed [", s)
			}
			body := s[i+1 : i+end]
			i += end + 1
			name, val, hasVal := strings.Cut(body, "=")
			at := attrTest{name: strings.ToLower(strings.TrimSpace(name))}
			if hasVal {
				at.value = strings.Trim(strings.TrimSpace(val), `"'`)
			} else {
				at.has = true
			}
			ss.attrs = append(ss.attrs, at)
		default:
			return ss, fmt.Errorf("selector %q: unexpected %q", s, s[i])
		}
	}
	return ss, nil
}

func (ss simpleSelector) matches(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if ss.tag != "" && !strings.EqualFold(n.Tag, ss.tag) {
		return false
	}
	if ss.id != "" && n.Get("id") != ss.id {
		return false
	}
	for _, c := range ss.classes {
		if !n.HasClass(c) {
			return false
		}
	}
	for _, a := range ss.attrs {
		if a.has {
			if !n.HasAttr(a.name) {
				return false
			}
			continue
		}
		got := n.Get(a.name)
		if a.name == "type" {
			if !strings.EqualFold(got, a.value) {
				return false
			}
			continue
		}
		if got != a.value {
			return false
		}
	}
	return true
}

func (sel cssSelector) matches(n *dom.Node) bool {
	if len(sel) == 0 || !sel[len(sel)-1].matches(n) {
		return false
	}
	i := len(sel) - 2
	for cur := n.Parent; cur != nil && i >= 0; cur = cur.Parent {
		if sel[i].matches(cur) {
			i--
		}
	}
	return i < 0
}

// queryAll returns every element under root matching selector, in document
// order. A comma separates alternatives ("input#identifierId, input[type=email]").
func queryAll(root *dom.Node, selector string) ([]*dom.Node, error) {
	var sels []cssSelector
	for _, alt := range strings.Split(selector, ",") {
		if strings.TrimSpace(alt) == "" {
			continue
		}
		sel, err := parseSelector(strings.TrimSpace(alt))
		if err != nil {
			return nil, err
		}
		sels = append(sels, sel)
	}
	var out []*dom.Node
	if root == nil {
		return nil, nil
	}
	root.Walk(func(n *dom.Node) {
		for _, sel := range sels {
			if sel.matches(n) {
				out = append(out, n)
				return
			}
		}
	})
	return out, nil
}

// queryFirst returns the first element under root matching selector, or nil.
func queryFirst(root *dom.Node, selector string) *dom.Node {
	nodes, err := queryAll(root, selector)
	if err != nil || len(nodes) == 0 {
		return nil
	}
	return nodes[0]
}
