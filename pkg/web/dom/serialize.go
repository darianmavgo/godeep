package dom

import "strings"

var (
	textEscaper = strings.NewReplacer("&", "&amp;", " ", "&nbsp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", " ", "&nbsp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")
)

// InnerHTML serializes n's children with the HTML fragment algorithm.
func (n *Node) InnerHTML() string {
	var b strings.Builder
	n.writeChildren(&b, false)
	return b.String()
}

// OuterHTML serializes n itself.
func (n *Node) OuterHTML() string {
	var b strings.Builder
	n.write(&b, false)
	return b.String()
}

// StartTag is that of the element n alone.
func (n *Node) StartTag() string {
	var b strings.Builder
	n.writeStart(&b)
	return b.String()
}

// ShadowHTML is OuterHTML with the shadow roots in it, as the templates that would make them.
func (n *Node) ShadowHTML() string {
	var b strings.Builder
	n.write(&b, true)
	return b.String()
}

// writeShadow writes the shadow root of n.
func (n *Node) writeShadow(b *strings.Builder) {
	r := n.ShadowRoot
	mode := r.Attr["is"]
	if mode == "" {
		mode = r.Attr["mode"]
	}
	b.WriteString(`<template shadowrootmode="` + mode + `"`)
	if r.HasAttr("delegates") {
		b.WriteString(` shadowrootdelegatesfocus=""`)
	}
	if r.HasAttr("serializable") {
		b.WriteString(` shadowrootserializable=""`)
	}
	if r.HasAttr("clonable") {
		b.WriteString(` shadowrootclonable=""`)
	}
	b.WriteString(">")
	r.writeChildren(b, true)
	b.WriteString("</template>")
}

func (n *Node) writeChildren(b *strings.Builder, shadows bool) {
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
		c.write(b, shadows)
	}
}

func (n *Node) write(b *strings.Builder, shadows bool) {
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
		if shadows && n.ShadowRoot != nil {
			n.writeShadow(b)
		}
		n.writeChildren(b, shadows)
		b.WriteString("</" + n.Tag + ">")
	default:
		n.writeChildren(b, shadows)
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
