package template

import (
	"encoding/json"
	"fmt"
	"strings"

	"godeep/pkg/uitree"
)

// ParseDoc reads rendered QML as a component tree: imports, then one
// object, whose members are properties ("name: value") and child objects
// ("Type { ... }"). A component's id is its objectName (QML's own id is
// private to the document, so a UI can't look it up). A property is a
// literal when its value is JSON (what this package writes for data:
// quoted strings, numbers, true/false, lists); a binding, handler or
// declaration isn't, so a change to it replaces the component.
func ParseDoc(src string) (*uitree.Node, error) {
	p := &qparser{src: src}
	p.skip()
	for p.word("import") || p.word("pragma") {
		for p.i < len(p.src) && p.src[p.i] != '\n' {
			p.i++
		}
		p.skip()
	}
	root, err := p.object()
	if err != nil {
		return nil, err
	}
	p.skip()
	if p.i != len(p.src) {
		return nil, p.errorf("text after the root object")
	}
	return root, nil
}

type qparser struct {
	src string
	i   int
}

func (p *qparser) errorf(format string, args ...any) error {
	line := 1 + strings.Count(p.src[:min(p.i, len(p.src))], "\n")
	return fmt.Errorf("qml:%d: %s", line, fmt.Sprintf(format, args...))
}

// skip passes spaces, newlines, semicolons and comments.
func (p *qparser) skip() {
	for p.i < len(p.src) {
		switch c := p.src[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';':
			p.i++
		case strings.HasPrefix(p.src[p.i:], "//"):
			for p.i < len(p.src) && p.src[p.i] != '\n' {
				p.i++
			}
		case strings.HasPrefix(p.src[p.i:], "/*"):
			if e := strings.Index(p.src[p.i+2:], "*/"); e >= 0 {
				p.i += e + 4
			} else {
				p.i = len(p.src)
			}
		default:
			return
		}
	}
}

func (p *qparser) spaces() {
	for p.i < len(p.src) && (p.src[p.i] == ' ' || p.src[p.i] == '\t') {
		p.i++
	}
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// ident reads a dotted name.
func (p *qparser) ident() string {
	s := p.i
	for p.i < len(p.src) && (isIdent(p.src[p.i]) || p.src[p.i] == '.') {
		p.i++
	}
	return p.src[s:p.i]
}

// word consumes w if it is the next whole word.
func (p *qparser) word(w string) bool {
	if strings.HasPrefix(p.src[p.i:], w) && (p.i+len(w) == len(p.src) || !isIdent(p.src[p.i+len(w)])) {
		p.i += len(w)
		return true
	}
	return false
}

// object parses "Type { members }" from p.i.
func (p *qparser) object() (*uitree.Node, error) {
	start := p.i
	kind := p.ident()
	if kind == "" {
		return nil, p.errorf("expected a type name")
	}
	p.spaces()
	// "Behavior on opacity {": a type with an "on" target.
	for p.i < len(p.src) && p.src[p.i] != '{' && p.src[p.i] != '\n' {
		w := p.ident()
		if w == "" {
			break
		}
		kind += " " + w
		p.spaces()
	}
	if p.i >= len(p.src) || p.src[p.i] != '{' {
		return nil, p.errorf("expected { after %s", kind)
	}
	p.i++
	n := &uitree.Node{Kind: kind, Start: start}
	for {
		p.skip()
		if p.i >= len(p.src) {
			return nil, p.errorf("%s is not closed", kind)
		}
		if p.src[p.i] == '}' {
			p.i++
			n.End = p.i
			return n, nil
		}
		if err := p.member(n); err != nil {
			return nil, err
		}
	}
}

var declWords = map[string]bool{"property": true, "readonly": true, "default": true, "required": true,
	"signal": true, "function": true, "enum": true, "component": true}

func (p *qparser) member(n *uitree.Node) error {
	start := p.i
	w := p.ident()
	if w == "" {
		return p.errorf("unexpected %q in %s", p.src[p.i], n.Kind)
	}
	if declWords[w] {
		v := p.value()
		stmt := strings.TrimSpace(p.src[start:p.i])
		head := stmt
		if k := strings.IndexAny(head, ":({"); k > 0 {
			head = strings.TrimSpace(head[:k])
		}
		_ = v
		n.Props = append(n.Props, uitree.Prop{Name: head, Value: stmt})
		return nil
	}
	p.spaces()
	switch {
	case p.i < len(p.src) && p.src[p.i] == ':':
		p.i++
		p.spaces()
		// "background: Rectangle { ... }": an object as a property's value.
		save := p.i
		if t := p.ident(); t != "" && t[0] >= 'A' && t[0] <= 'Z' {
			p.spaces()
			if p.i < len(p.src) && p.src[p.i] == '{' {
				p.i = save
				c, err := p.object()
				if err != nil {
					return err
				}
				c.Props = append([]uitree.Prop{{Name: "#property", Value: w, Literal: false}}, c.Props...)
				n.Children = append(n.Children, c)
				return nil
			}
		}
		p.i = save
		v := strings.TrimSpace(p.value())
		literal := w != "id" && json.Valid([]byte(v))
		if w == "objectName" {
			var id string
			if json.Unmarshal([]byte(v), &id) == nil {
				n.ID = id
				return nil
			}
		}
		n.Props = append(n.Props, uitree.Prop{Name: w, Value: v, Literal: literal})
		return nil
	default:
		p.i = start
		c, err := p.object()
		if err != nil {
			return err
		}
		n.Children = append(n.Children, c)
		return nil
	}
}

// value reads an expression up to the end of its line or a ';' (or the
// object's closing brace), across brackets, strings and comments.
func (p *qparser) value() string {
	start := p.i
	depth := 0
	for p.i < len(p.src) {
		c := p.src[p.i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			p.i++
			for p.i < len(p.src) && p.src[p.i] != c {
				if p.src[p.i] == '\\' {
					p.i++
				}
				p.i++
			}
		case strings.HasPrefix(p.src[p.i:], "//"):
			for p.i < len(p.src) && p.src[p.i] != '\n' {
				p.i++
			}
			continue
		case strings.HasPrefix(p.src[p.i:], "/*"):
			if e := strings.Index(p.src[p.i+2:], "*/"); e >= 0 {
				p.i += e + 3
			} else {
				p.i = len(p.src)
			}
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == '}':
			if depth == 0 {
				return p.src[start:p.i]
			}
			depth--
			if depth == 0 && p.declEndsHere() {
				p.i++
				return p.src[start:p.i]
			}
		case (c == '\n' || c == ';') && depth == 0:
			return p.src[start:p.i]
		}
		p.i++
	}
	return p.src[start:p.i]
}

// declEndsHere: after a function body's closing brace, the member ends.
func (p *qparser) declEndsHere() bool {
	j := p.i + 1
	for j < len(p.src) && (p.src[j] == ' ' || p.src[j] == '\t') {
		j++
	}
	return j >= len(p.src) || p.src[j] == '\n' || p.src[j] == ';' || p.src[j] == '}'
}
