package template

import (
	"fmt"
	"strconv"
	"strings"

	"godeep/pkg/uitree"
)

// ParseDoc reads rendered view code as a component tree. The grammar is
// the subset this package's templates write, which the app's interpreter
// also reads:
//
//	view  = Name [ "(" args ")" ] [ "{" { view } "}" ] { "." Name [ "(" args ")" ] }
//	args  = [ label ":" ] expr { "," [ label ":" ] expr }
//
// Views are separated by newlines or ";". A view's properties are its
// arguments ("_0", "_1", … for unlabeled ones, else the label) and its
// modifiers (".font", with the argument text as the value). Its id is the
// string in .id("…").
func ParseDoc(src string) (*uitree.Node, error) {
	p := &sparser{src: src}
	p.skip()
	root, err := p.view()
	if err != nil {
		return nil, err
	}
	p.skip()
	if p.i != len(p.src) {
		return nil, p.errorf("text after the root view")
	}
	return root, nil
}

type sparser struct {
	src string
	i   int
}

func (p *sparser) errorf(format string, args ...any) error {
	line := 1 + strings.Count(p.src[:min(p.i, len(p.src))], "\n")
	return fmt.Errorf("swiftui:%d: %s", line, fmt.Sprintf(format, args...))
}

func (p *sparser) skip() {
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

// spaces passes blanks within a line (a modifier may also start on the
// next line, so newlines before a "." are passed too).
func (p *sparser) spacesBeforeDot() {
	j := p.i
	for j < len(p.src) && (p.src[j] == ' ' || p.src[j] == '\t' || p.src[j] == '\n' || p.src[j] == '\r') {
		j++
	}
	if j < len(p.src) && p.src[j] == '.' {
		p.i = j
	}
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func (p *sparser) ident() string {
	s := p.i
	for p.i < len(p.src) && isIdent(p.src[p.i]) {
		p.i++
	}
	return p.src[s:p.i]
}

func (p *sparser) view() (*uitree.Node, error) {
	start := p.i
	name := p.ident()
	if name == "" || !(name[0] >= 'A' && name[0] <= 'Z') {
		return nil, p.errorf("expected a view name")
	}
	n := &uitree.Node{Kind: name, Start: start}
	if p.peek('(') {
		args, err := p.args()
		if err != nil {
			return nil, err
		}
		for i, a := range args {
			label := a[0]
			if label == "" {
				label = "_" + strconv.Itoa(i)
			}
			n.Props = append(n.Props, uitree.Prop{Name: label, Value: a[1], Literal: IsLiteral(a[1])})
		}
	}
	p.blanks()
	if p.peek('{') {
		p.i++
		for {
			p.skip()
			if p.i >= len(p.src) {
				return nil, p.errorf("%s's children are not closed", name)
			}
			if p.src[p.i] == '}' {
				p.i++
				break
			}
			c, err := p.view()
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
		}
	}
	for {
		p.spacesBeforeDot()
		if !p.peek('.') {
			break
		}
		p.i++
		mod := p.ident()
		if mod == "" {
			return nil, p.errorf("expected a modifier after .")
		}
		val := ""
		if p.peek('(') {
			open := p.i
			if err := p.skipBalanced(); err != nil {
				return nil, err
			}
			val = strings.TrimSpace(p.src[open+1 : p.i-1])
		}
		if mod == "id" {
			if id, ok := SwiftUnquote(val); ok {
				n.ID = id
				continue
			}
		}
		n.Props = append(n.Props, uitree.Prop{Name: "." + mod, Value: val, Literal: IsLiteral(val)})
	}
	n.End = p.i
	return n, nil
}

func (p *sparser) blanks() {
	for p.i < len(p.src) && (p.src[p.i] == ' ' || p.src[p.i] == '\t') {
		p.i++
	}
}

func (p *sparser) peek(c byte) bool { return p.i < len(p.src) && p.src[p.i] == c }

// args reads "( a, label: b )" into (label, value text) pairs.
func (p *sparser) args() ([][2]string, error) {
	open := p.i
	if err := p.skipBalanced(); err != nil {
		return nil, err
	}
	inner := p.src[open+1 : p.i-1]
	var out [][2]string
	for _, part := range splitTop(inner) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		label := ""
		if k := topColon(part); k > 0 {
			if l := strings.TrimSpace(part[:k]); isLabel(l) {
				label, part = l, strings.TrimSpace(part[k+1:])
			}
		}
		out = append(out, [2]string{label, part})
	}
	return out, nil
}

func isLabel(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdent(s[i]) {
			return false
		}
	}
	return true
}

// skipBalanced passes a bracketed group from p.i (at its opening bracket),
// across strings.
func (p *sparser) skipBalanced() error {
	depth := 0
	for p.i < len(p.src) {
		switch c := p.src[p.i]; c {
		case '"':
			p.i++
			for p.i < len(p.src) && p.src[p.i] != '"' {
				if p.src[p.i] == '\\' {
					p.i++
				}
				p.i++
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				p.i++
				return nil
			}
		}
		p.i++
	}
	return p.errorf("unclosed bracket")
}

// splitTop splits s at commas outside brackets and strings.
func splitTop(s string) []string {
	var out []string
	depth, last := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[last:i])
				last = i + 1
			}
		}
	}
	return append(out, s[last:])
}

// topColon is the index of the first ':' outside brackets and strings.
func topColon(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return -1 // a label comes before any string
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
