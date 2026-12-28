package dom

import "strings"

var (
	textEscaper = strings.NewReplacer("&", "&amp;", " ", "&nbsp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", " ", "&nbsp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")
)

// InnerHTML serializes n's children with the HTML fragment algorithm.
func (n *Node) InnerHTML() string {
	var b strings.Builder
	n.writeChildren(&b)
	return b.String()
}

// OuterHTML serializes n itself.
func (n *Node) OuterHTML() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

// StartTag is that of the element n alone.
func (n *Node) StartTag() string {
	var b strings.Builder
	n.writeStart(&b)
	return b.String()
}

func (n *Node) writeChildren(b *strings.Builder) {
	if n == nil {
		return
	}
	if n.Type == TypeElement && n.Content != nil {
		n = n.Content
	}
	if n.Type == TypeElement && n.NS == "" && isVoid(n.Tag) {
		return
	}
	for _, c := range n.Children {
		c.write(b)
	}
}

func (n *Node) write(b *strings.Builder) {
	if n == nil {
		return
	}
	switch n.Type {
	case TypeText:
		if p := n.Parent; p != nil && p.NS == "" && isRawText(p.Tag) && (p.Tag != "noscript" || !p.noScripts()) {
			b.WriteString(n.Text)
			return
		}
		b.WriteString(textEscaper.Replace(n.Text))
	case TypeComment:
		if n.Tag != "" {
			b.WriteString("<?" + n.Tag + " " + n.Text + "?>")
			return
		}
		b.WriteString("<!--" + n.Text + "-->")
	case TypeDoctype:
		b.WriteString("<!DOCTYPE " + n.Tag + ">")
	case TypeElement:
		n.writeStart(b)
		if n.NS == "" && isVoid(n.Tag) {
			return
		}
		n.writeChildren(b)
		b.WriteString("</" + n.Tag + ">")
	default:
		n.writeChildren(b)
	}
}

func (n *Node) writeStart(b *strings.Builder) {
	b.WriteString("<" + n.Tag)
	if n.Is != nil && n.Is != NoIs && !n.HasAttr("is") {
		b.WriteString(` is="` + attrEscaper.Replace(*n.Is) + `"`)
	}
	for _, k := range n.MarkedNames() {
		v, _ := n.Marked(k)
		if i := strings.IndexByte(k, ':'); i > 0 {
			// The prefix is the usual one, whatever a script had given.
			switch n.AttrSpace(k) {
			case xmlNS:
				k = "xml" + k[i:]
			case xmlnsURI:
				k = "xmlns" + k[i:]
			case xlinkNS:
				k = "xlink" + k[i:]
			}
		}
		b.WriteString(" " + AttrName(k) + `="` + attrEscaper.Replace(v) + `"`)
	}
	b.WriteString(">")
}

func isRawText(tag string) bool {
	switch tag {
	case "style", "script", "xmp", "iframe", "noembed", "noframes", "plaintext", "noscript":
		return true
	}
	return false
}

func isVoid(tag string) bool {
	switch tag {
	case "area", "base", "basefont", "bgsound", "br", "col", "embed", "frame", "hr", "img",
		"input", "keygen", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}
