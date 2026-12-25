package dom

import (
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// A document made from XML has NSXML as its NS and its media type as its Tag.
// Its elements that are in no namespace have NSNone. In an element's Tag and in
// attributes names keep their prefix, but not in the namespaces of a page (HTML,
// SVG, MathML), whose elements can be moved to one.
const (
	NSXML  = "xml"
	NSNone = "none"
)

const (
	htmlNS   = "http://www.w3.org/1999/xhtml"
	svgNS    = "http://www.w3.org/2000/svg"
	mathNS   = "http://www.w3.org/1998/Math/MathML"
	xmlNS    = "http://www.w3.org/XML/1998/namespace"
	xmlnsURI = "http://www.w3.org/2000/xmlns/"
)

// ShortNS is what Node.NS has for a namespace URI.
func ShortNS(uri string) string {
	switch uri {
	case "":
		return NSNone
	case htmlNS:
		return ""
	case svgNS:
		return "svg"
	case mathNS:
		return "math"
	}
	return uri
}

// LongNS is the opposite of ShortNS.
func LongNS(ns string) string {
	switch ns {
	case NSNone:
		return ""
	case "":
		return htmlNS
	case "svg":
		return svgNS
	case "math":
		return mathNS
	}
	return ns
}

// Local is the name of an element or attribute without its prefix.
func Local(name string) string { return name[strings.IndexByte(name, ':')+1:] }

// NewXML makes an empty XML document.
func NewXML(mime string) *Node { return &Node{Type: TypeDocument, NS: NSXML, Tag: mime} }

// IsXML reports whether n is part of a document made from XML.
func (n *Node) IsXML() bool {
	d := n.Document()
	return d != nil && d.NS == NSXML
}

// Namespace is the URI that a prefix ("" for elements without one) stands for
// at n.
func (n *Node) Namespace(prefix string) (string, bool) {
	key := "xmlns"
	switch prefix {
	case "xml":
		return xmlNS, true
	case "xmlns":
		return xmlnsURI, true
	case "":
	default:
		key += ":" + prefix
	}
	for ; n != nil; n = n.Parent {
		if v, ok := n.Attr[key]; ok {
			return v, true
		}
	}
	return "", prefix == ""
}

// ParseXML makes a document from XML. If s has an error, the document has what
// comes before it and a parsererror element that says what is wrong, as in
// Chrome.
func ParseXML(s, mime string) *Node {
	doc := NewXML(mime)
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // s is decoded
	if strings.Contains(s[:min(len(s), 1024)], "DTD XHTML") {
		dec.Entity = xml.HTMLEntity
	}
	at, err := doc, error(nil)
	var names []string // of the open elements, with prefixes
	var root *Node
	for err == nil {
		var tok xml.Token
		from := min(len(s), int(dec.InputOffset()))
		if tok, err = dec.RawToken(); err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if at == doc && root != nil {
				err = fmt.Errorf("Extra content at the end of the document")
				break
			}
			name := xmlName(t.Name)
			e := NewElement(doc, name)
			e.Parent, e.NS = at, NSNone // so that attributes keep their capitals
			for _, a := range t.Attr {
				k := xmlName(a.Name)
				if _, ok := e.Attr[k]; ok {
					err = fmt.Errorf("Attribute %s redefined", k)
				}
				e.SetAttr(k, a.Value)
			}
			uri, ok := e.Namespace(t.Name.Space)
			if !ok {
				err = fmt.Errorf("Namespace prefix %s on %s is not defined", t.Name.Space, t.Name.Local)
			}
			if e.NS = ShortNS(uri); e.NS == "" || e.NS == "svg" || e.NS == "math" {
				e.Tag = t.Name.Local
			}
			if e.NS != "" || e.Tag != "template" {
				e.Content = nil
			}
			at.Children = append(at.Children, e)
			if at == doc {
				root = e
			}
			at, names = e, append(names, name)
		case xml.EndElement:
			name := xmlName(t.Name)
			if len(names) == 0 || names[len(names)-1] != name {
				open := ""
				if len(names) > 0 {
					open = names[len(names)-1]
				}
				err = fmt.Errorf("Opening and ending tag mismatch: %s and %s", open, name)
				break
			}
			at, names = at.Parent, names[:len(names)-1]
		case xml.CharData:
			if at == doc {
				if strings.TrimSpace(string(t)) != "" {
					err = fmt.Errorf("Start tag expected, '<' not found")
					if root != nil {
						err = fmt.Errorf("Extra content at the end of the document")
					}
				}
				break
			}
			if strings.HasPrefix(s[from:], "<![CDATA[") {
				at.Children = append(at.Children, &Node{Type: TypeText, Tag: CDATA, Text: string(t), Parent: at, Owner: doc})
			} else if l := len(at.Children); l > 0 && at.Children[l-1].Type == TypeText && at.Children[l-1].Tag == "" {
				at.Children[l-1].Text += string(t)
			} else {
				at.Children = append(at.Children, &Node{Type: TypeText, Text: string(t), Parent: at, Owner: doc})
			}
		case xml.Comment:
			at.Children = append(at.Children, &Node{Type: TypeComment, Text: string(t), Parent: at, Owner: doc})
		case xml.ProcInst:
			if t.Target == "xml" {
				doc.Text = string(t.Inst)
				break
			}
			at.Children = append(at.Children, &Node{Type: TypeComment, Tag: t.Target, Text: string(t.Inst), Parent: at, Owner: doc})
		case xml.Directive:
			if f := strings.Fields(string(t)); len(f) > 1 && f[0] == "DOCTYPE" && at == doc {
				d := NewDoctype(doc, "", "", "")
				name, public, system := readDoctype(string(t))
				d.Tag, d.Parent = name, doc
				at.Children = append(at.Children, d.doctype(public, system))
			}
		}
	}
	if err == io.EOF {
		switch {
		case root == nil:
			err = fmt.Errorf("Document is empty")
		case at != doc:
			err = fmt.Errorf("Premature end of data in tag %s", names[len(names)-1])
		default:
			return doc
		}
	}
	line, col := dec.InputPos()
	why := err.Error()
	if e, ok := err.(*xml.SyntaxError); ok {
		why = e.Msg
	}
	doc.xmlError(root, fmt.Sprintf("error on line %d at column %d: %s", line, col, why))
	return doc
}

func xmlName(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

func (doc *Node) xmlError(root *Node, why string) {
	add := func(p *Node, tag, style, text string) *Node {
		e := NewElement(doc, tag)
		if e.Parent = p; style != "" {
			e.SetAttr("style", style)
		}
		if text != "" {
			e.Children = []*Node{{Type: TypeText, Text: text, Parent: e, Owner: doc}}
		}
		p.Children = append(p.Children, e)
		return e
	}
	if root == nil {
		doc.Children = nil
		root = add(add(doc, "html", "", ""), "body", "", "")
	}
	rest := root.Children
	root.Children = nil
	e := add(root, "parsererror", "display: block; white-space: pre; border: 2px solid #c77; padding: 0 1em 0 1em; margin: 1em; background-color: #fdd; color: black", "")
	add(e, "h3", "", "This page contains the following errors:")
	add(e, "div", "font-family:monospace;font-size:12px", why)
	add(e, "h3", "", "Below is a rendering of the page up to the first error.")
	root.Children = append(root.Children, rest...)
}

var (
	xmlTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	xmlAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\t", "&#9;", "\n", "&#10;", "\r", "&#13;")
)

// XML serializes n itself as XML.
func (n *Node) XML() string {
	var b strings.Builder
	n.writeXML(&b, NSNone, nil)
	return b.String()
}

// InnerXML serializes the children of n as XML.
func (n *Node) InnerXML() string {
	var b strings.Builder
	if n.Type == TypeElement && n.Content != nil {
		n = n.Content
	}
	for _, c := range n.Children {
		c.writeXML(&b, n.NS, nil)
	}
	return b.String()
}

// writeXML writes n to b, in a place where elements without a prefix are in
// namespace ns, and with the prefixes that known has.
func (n *Node) writeXML(b *strings.Builder, ns string, known []string) {
	switch n.Type {
	case TypeText:
		if n.Tag == CDATA {
			b.WriteString("<![CDATA[" + n.Text + "]]>")
		} else {
			b.WriteString(xmlTextEscaper.Replace(n.Text))
		}
	case TypeComment:
		if n.Tag != "" {
			b.WriteString("<?" + n.Tag + " " + n.Text + "?>")
		} else {
			b.WriteString("<!--" + n.Text + "-->")
		}
	case TypeDoctype:
		b.WriteString(n.markup())
	case TypeElement:
		b.WriteString("<" + n.Tag)
		if i := strings.IndexByte(n.Tag, ':'); i < 0 {
			if n.NS != ns && !n.HasAttr("xmlns") {
				b.WriteString(` xmlns="` + xmlAttrEscaper.Replace(LongNS(n.NS)) + `"`)
			}
			ns = n.NS
		} else if p := "xmlns:" + n.Tag[:i]; n.NS != "" && !n.HasAttr(p) && !contains(known, p) {
			b.WriteString(" " + p + `="` + xmlAttrEscaper.Replace(LongNS(n.NS)) + `"`)
			known = append(known[:len(known):len(known)], p)
		}
		spaces := 0
		for _, k := range n.AttrNames() {
			name := AttrName(k)
			if space := n.AttrSpace(k); space != "" && space != xmlnsURI {
				p, _, has := strings.Cut(name, ":")
				switch {
				case space == xmlNS:
					p = "xml"
				case !has: // no name of it says so
					spaces++
					p = "ns" + strconv.Itoa(spaces)
				}
				if d := "xmlns:" + p; p != "xml" && !n.HasAttr(d) && !contains(known, d) {
					b.WriteString(" " + d + `="` + xmlAttrEscaper.Replace(space) + `"`)
					known = append(known[:len(known):len(known)], d)
				}
				name = p + ":" + name[strings.IndexByte(name, ':')+1:]
			}
			b.WriteString(" " + name + `="` + xmlAttrEscaper.Replace(n.Attr[k]) + `"`)
			if strings.HasPrefix(k, "xmlns:") {
				known = append(known[:len(known):len(known)], k)
			} else if k == "xmlns" {
				ns = ShortNS(n.Attr[k])
			}
		}
		kids := n.Children
		if n.Content != nil {
			kids = n.Content.Children
		}
		if len(kids) == 0 && (n.NS != "" || isVoid(n.Tag)) {
			if n.NS == "" {
				b.WriteString(" ")
			}
			b.WriteString("/>")
			return
		}
		b.WriteString(">")
		for _, c := range kids {
			c.writeXML(b, ns, known)
		}
		b.WriteString("</" + n.Tag + ">")
	default:
		if n.Type == TypeDocument && n.Text != "" {
			b.WriteString("<?xml " + n.Text + "?>")
		}
		for _, c := range n.Children {
			c.writeXML(b, ns, known)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
