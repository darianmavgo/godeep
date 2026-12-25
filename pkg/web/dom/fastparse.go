package dom

import (
	"strings"

	"godeep/pkg/web/html"
)

type nodeArena struct {
	chunk []Node
	pos   int
}

func (a *nodeArena) alloc() *Node {
	if a.pos >= len(a.chunk) {
		a.chunk = make([]Node, 256)
		a.pos = 0
	}
	n := &a.chunk[a.pos]
	a.pos++
	return n
}

func isVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

func isFallbackTag(tag string) bool {
	switch tag {
	case "script", "style", "svg", "math", "template", "table", "thead", "tbody", "tfoot",
		"tr", "td", "th", "colgroup", "caption", "noscript", "textarea", "title",
		"iframe", "xmp", "plaintext", "select", "option", "optgroup":
		return true
	}
	return false
}

func lowerASCII(s string) string {
	if !hasUpperASCII(s) {
		return s
	}
	return strings.ToLower(s)
}

// fastParseHTML parses well-formed HTML directly into a slab-allocated *Node
// tree without building an intermediate golang.org/x/net/html.Node tree.
// On any HTML5 adoption-agency, foreign-content, rawtext, or mismatched-tag
// construct it returns (nil, false) so the caller falls back to html.Parse.
func fastParseHTML(s string) (*Node, bool) {
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	var arena nodeArena
	doc := arena.alloc()
	doc.Type = TypeDocument

	stack := make([]*Node, 1, 32)
	stack[0] = doc
	sawHTML := false
	sawHead := false
	sawBody := false

	n := len(s)
	i := 0
	for i < n {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			text := s[i:]
			if len(text) > 0 {
				if len(stack) == 1 {
					// Trailing text outside <html> -> let html.Parse handle it.
					if strings.TrimSpace(text) != "" {
						return nil, false
					}
					break
				}
				if strings.IndexByte(text, '&') >= 0 {
					text = html.UnescapeString(text)
				}
				t := arena.alloc()
				t.Type = TypeText
				t.Text = text
				t.Parent = stack[len(stack)-1]
				t.Owner = doc
				stack[len(stack)-1].Children = append(stack[len(stack)-1].Children, t)
			}
			break
		}
		if lt > 0 {
			text := s[i : i+lt]
			cur := stack[len(stack)-1]
			if cur == doc {
				if strings.TrimSpace(text) != "" {
					return nil, false
				}
			} else {
				if (cur.Tag == "pre" || cur.Tag == "listing") && len(cur.Children) == 0 {
					text = strings.TrimPrefix(text, "\n") // the first newline isn't part of it
				}
				if strings.IndexByte(text, '&') >= 0 {
					text = html.UnescapeString(text)
				}
				if text != "" {
					t := arena.alloc()
					t.Type = TypeText
					t.Text = text
					t.Parent = cur
					t.Owner = doc
					cur.Children = append(cur.Children, t)
				}
			}
			i += lt
		}

		// s[i] == '<'
		if i+1 >= n {
			return nil, false
		}
		next := s[i+1]
		if next == '!' {
			if i+3 < n && s[i+2] == '-' && s[i+3] == '-' {
				end := strings.Index(s[i+4:], "-->")
				if end < 0 {
					return nil, false
				}
				c := arena.alloc()
				c.Type = TypeComment
				c.Text = s[i+4 : i+4+end]
				c.Parent = stack[len(stack)-1]
				c.Owner = doc
				stack[len(stack)-1].Children = append(stack[len(stack)-1].Children, c)
				i = i + 4 + end + 3
				continue
			}
			// Doctype
			if i+9 <= n && strings.EqualFold(s[i+2:i+9], "doctype") {
				gt := strings.IndexByte(s[i+9:], '>')
				if gt < 0 {
					return nil, false
				}
				dt := arena.alloc()
				dt.Type = TypeDoctype
				if dt.Tag = strings.ToLower(strings.TrimSpace(s[i+9 : i+9+gt])); dt.Tag != "html" || len(stack) > 1 || doc.Mode != 0 || sawHTML {
					return nil, false
				}
				doc.Mode = html.ModeNoQuirks
				dt.Parent = stack[len(stack)-1]
				dt.Owner = doc
				stack[len(stack)-1].Children = append(stack[len(stack)-1].Children, dt)
				i = i + 9 + gt + 1
				continue
			}
			return nil, false
		}
		if next == '?' {
			return nil, false
		}
		if next == '/' {
			// Closing tag
			j := i + 2
			start := j
			for j < n && s[j] != '>' && !isHTMLSpace(s[j]) {
				j++
			}
			if j >= n || j == start {
				return nil, false
			}
			tag := lowerASCII(s[start:j])
			for j < n && isHTMLSpace(s[j]) {
				j++
			}
			if j >= n || s[j] != '>' {
				return nil, false
			}
			if len(stack) <= 1 || stack[len(stack)-1].Tag != tag {
				return nil, false
			}
			stack = stack[:len(stack)-1]
			i = j + 1
			continue
		}

		// Opening tag
		j := i + 1
		start := j
		for j < n {
			c := s[j]
			if c == '>' || c == '/' || isHTMLSpace(c) {
				break
			}
			j++
		}
		if j == start || j >= n {
			return nil, false
		}
		tag := lowerASCII(s[start:j])
		if isFallbackTag(tag) {
			return nil, false
		}
		// Reject implicit auto-closing pairs (e.g. <p> inside <p>).
		if tag == "p" && len(stack) > 1 && stack[len(stack)-1].Tag == "p" {
			return nil, false
		}

		cur := stack[len(stack)-1]
		if tag == "html" {
			if cur != doc {
				return nil, false
			}
			sawHTML = true
		} else if tag == "head" {
			sawHead = true
		} else if tag == "body" {
			if !sawHTML {
				return nil, false
			}
			if !sawHead && cur.Tag == "html" {
				head := arena.alloc()
				head.Type = TypeElement
				head.Tag = "head"
				head.Parent = cur
				head.Owner = doc
				cur.Children = append(cur.Children, head)
				sawHead = true
			}
			sawBody = true
		} else if cur == doc {
			// Document without explicit <html> -> let html.Parse synthesize html/head/body.
			return nil, false
		}

		el := arena.alloc()
		el.Type = TypeElement
		el.Tag = tag
		el.Parent = cur
		el.Owner = doc

		selfClosing := false
		for j < n {
			for j < n && isHTMLSpace(s[j]) {
				j++
			}
			if j >= n {
				return nil, false
			}
			if s[j] == '>' {
				j++
				break
			}
			if s[j] == '/' {
				if j+1 < n && s[j+1] == '>' {
					selfClosing = true
					j += 2
					break
				}
				return nil, false
			}
			// Attribute name
			as := j
			for j < n {
				c := s[j]
				if c == '=' || c == '>' || c == '/' || isHTMLSpace(c) {
					break
				}
				j++
			}
			if j == as {
				return nil, false
			}
			aName := lowerASCII(s[as:j])
			for j < n && isHTMLSpace(s[j]) {
				j++
			}
			aVal := ""
			if j < n && s[j] == '=' {
				j++
				for j < n && isHTMLSpace(s[j]) {
					j++
				}
				if j >= n {
					return nil, false
				}
				q := s[j]
				if q == '"' || q == '\'' {
					j++
					vs := j
					endQ := strings.IndexByte(s[j:], q)
					if endQ < 0 {
						return nil, false
					}
					aVal = s[vs : j+endQ]
					j = j + endQ + 1
				} else {
					vs := j
					for j < n && !isHTMLSpace(s[j]) && s[j] != '>' {
						j++
					}
					aVal = s[vs:j]
				}
				if strings.IndexByte(aVal, '&') >= 0 {
					aVal = html.UnescapeString(aVal)
				}
			}
			if el.Attr == nil {
				el.Attr = make(map[string]string, 2)
			}
			if _, dup := el.Attr[aName]; !dup {
				el.Attr[aName] = aVal
				el.attrOrder = append(el.attrOrder, aName)
			}
		}

		cur.Children = append(cur.Children, el)
		if !selfClosing && !isVoidTag(tag) {
			stack = append(stack, el)
		}
		i = j
	}

	if !sawHTML || !sawBody || len(stack) != 1 {
		return nil, false
	}
	if doc.Mode == 0 {
		doc.Mode = html.ModeQuirks
	}
	return doc, true
}
