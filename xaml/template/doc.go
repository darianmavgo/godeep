package template

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"godeep/pkg/uitree"
)

// NamespaceX is XAML's own namespace (x:Name, x:Key).
const NamespaceX = "http://schemas.microsoft.com/winfx/2006/xaml"

// ParseDoc reads rendered XAML as a component tree. A component's id is
// its x:Name (or Name). Its properties are its attributes, plus "#text"
// for element text; an attribute holding a markup extension ({Binding},
// {StaticResource}) isn't a literal, so a change to it replaces the
// component.
func ParseDoc(src string) (*uitree.Node, error) {
	d := xml.NewDecoder(strings.NewReader(src))
	d.Strict = true
	var stack []*uitree.Node
	var root *uitree.Node
	for {
		off := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &uitree.Node{Kind: t.Name.Local, Start: off}
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns"):
					continue
				case a.Name.Local == "Name" && (a.Name.Space == NamespaceX || a.Name.Space == ""):
					n.ID = a.Value
					continue
				}
				literal := !strings.HasPrefix(a.Value, "{") || strings.HasPrefix(a.Value, "{}")
				n.Props = append(n.Props, uitree.Prop{Name: a.Name.Local, Value: a.Value, Literal: literal})
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, n)
			} else if root != nil {
				return nil, errors.New("xaml: more than one root element")
			} else {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			n := stack[len(stack)-1]
			n.End = int(d.InputOffset())
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if txt := strings.TrimSpace(string(t)); txt != "" && len(stack) > 0 {
				n := stack[len(stack)-1]
				n.Props = append(n.Props, uitree.Prop{Name: "#text", Value: txt, Literal: true})
			}
		}
	}
	if root == nil {
		return nil, errors.New("xaml: no root element")
	}
	return root, nil
}
