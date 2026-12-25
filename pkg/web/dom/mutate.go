package dom

import (
	"maps"
	"sort"
	"strings"
)

// Error is a DOMException: Name is the exception name scripts see.
type Error struct{ Name, Message string }

func (e *Error) Error() string { return e.Name + ": " + e.Message }

func hierarchy(msg string) error { return &Error{"HierarchyRequestError", msg} }

// NewElement returns a detached HTML element owned by doc.
func NewElement(doc *Node, tag string) *Node {
	n := &Node{Type: TypeElement, Tag: tag, Attr: map[string]string{}, Owner: doc}
	if tag == "template" {
		n.Content = &Node{Type: TypeFragment, Owner: doc.inert()}
	}
	return n
}

// inert is the document that owns what is in the templates of doc. It has no
// window, so nothing in it runs or loads. It is kept in doc.Content.
func (doc *Node) inert() *Node {
	if doc == nil || doc.Type != TypeDocument {
		return doc
	}
	if doc.Content == nil {
		doc.Content = &Node{Type: TypeDocument, NoScripts: true}
		doc.Content.Content = doc.Content
	}
	return doc.Content
}

// Document returns the owner document, or n itself when n is one.
func (n *Node) Document() *Node {
	if n == nil {
		return nil
	}
	if n.Type == TypeDocument {
		return n
	}
	return n.Owner
}

// Root returns the topmost ancestor, which is n when it is detached.
func (n *Node) Root() *Node {
	for n != nil && n.Parent != nil {
		n = n.Parent
	}
	return n
}

// Contains reports whether other is n or a descendant of n.
func (n *Node) Contains(other *Node) bool {
	for ; other != nil; other = other.Parent {
		if other == n {
			return true
		}
	}
	return false
}

// Index is n's position in its parent, or -1.
func (n *Node) Index() int {
	if n == nil || n.Parent == nil {
		return -1
	}
	for i, c := range n.Parent.Children {
		if c == n {
			return i
		}
	}
	return -1
}

// Sibling returns the node delta positions away under the same parent.
func (n *Node) Sibling(delta int) *Node {
	i := n.Index()
	if i < 0 {
		return nil
	}
	if j := i + delta; j >= 0 && j < len(n.Parent.Children) {
		return n.Parent.Children[j]
	}
	return nil
}

// HasAttr reports whether the attribute is present.
func (n *Node) HasAttr(key string) bool {
	if n == nil || n.Attr == nil {
		return false
	}
	if _, ok := n.Attr[key]; ok {
		return true
	}
	if hasUpperASCII(key) {
		if _, ok := n.Attr[strings.ToLower(key)]; ok {
			return true
		}
	}
	if n.NS == "svg" {
		for k := range n.Attr {
			if strings.EqualFold(k, key) {
				return true
			}
		}
	}
	return false
}

// An attribute is kept under its name. One that this isn't possible for, as an
// attribute of another namespace has that name already or an HTML element would
// have no capitals in it, is kept under its name, a NUL and its namespace. Only
// what goes by the namespace, or over all attributes, finds it.

// AttrName is the name of the attribute that is kept under key.
func AttrName(key string) string {
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[:i]
	}
	return key
}

// OddAttr is the key for an attribute that can't be kept under its name.
func OddAttr(name, uri string) string { return name + "\x00" + uri }

// attrName is the name an attribute is kept under: only those of HTML elements
// have no capitals.
func (n *Node) attrName(key string) string {
	if n.NS == "" && hasUpperASCII(key) && strings.IndexByte(key, 0) < 0 {
		return lowerASCII(key)
	}
	return key
}

// SetAttr sets an attribute, keeping first-set order for AttrNames.
func (n *Node) SetAttr(key, val string) {
	key = n.attrName(key)
	if n.Attr == nil {
		n.Attr = map[string]string{}
	}
	old, ok := n.Attr[key]
	if !ok {
		n.attrOrder = append(n.attrOrder, key)
	}
	n.Attr[key] = val
	if !ok || old != val {
		n.MarkStyle(StyleAttr)
	}
}

// foreignAttrs are the attributes that the HTML parser gives a namespace, in
// SVG and MathML.
var foreignAttrs = map[string]string{
	"xlink:actuate": xlinkNS, "xlink:arcrole": xlinkNS, "xlink:href": xlinkNS, "xlink:role": xlinkNS,
	"xlink:show": xlinkNS, "xlink:title": xlinkNS, "xlink:type": xlinkNS,
	"xml:lang": xmlNS, "xml:space": xmlNS, "xmlns": xmlnsURI, "xmlns:xlink": xmlnsURI,
}

const xlinkNS = "http://www.w3.org/1999/xlink"

// AttrSpace is the URI of the namespace of the attribute key, or "".
func (n *Node) AttrSpace(key string) string {
	if uri, ok := n.attrNS[key]; ok {
		return uri
	}
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[i+1:]
	}
	i := strings.IndexByte(key, ':')
	switch {
	case i <= 0 && key != "xmlns":
		return ""
	case !n.IsXML():
		if n.NS == "" {
			return ""
		}
		return foreignAttrs[key]
	case i <= 0:
		return xmlnsURI
	}
	uri, ok := n.Namespace(key[:i])
	if !ok && key[:i] == "xlink" {
		return xlinkNS
	}
	return uri
}

// SetAttrSpace says which namespace the attribute key is of.
func (n *Node) SetAttrSpace(key, uri string) {
	if n.AttrSpace(key) == uri {
		return
	}
	if n.attrNS == nil {
		n.attrNS = map[string]string{}
	}
	n.attrNS[key] = uri
}

// RemoveAttr deletes an attribute.
func (n *Node) RemoveAttr(key string) {
	key = n.attrName(key)
	if _, ok := n.Attr[key]; ok {
		delete(n.Attr, key)
		delete(n.attrNS, key)
		n.MarkStyle(StyleAttr)
	}
	for i, k := range n.attrOrder {
		if k == key {
			n.attrOrder = append(n.attrOrder[:i:i], n.attrOrder[i+1:]...)
			break
		}
	}
	// The next one of that name can be kept under it now.
	for i, k := range n.attrOrder {
		if len(k) > len(key) && k[len(key)] == 0 && k[:len(key)] == key {
			uri := n.AttrSpace(k)
			n.Attr[key] = n.Attr[k]
			delete(n.Attr, k)
			delete(n.attrNS, k)
			n.attrOrder[i] = key
			n.SetAttrSpace(key, uri)
			return
		}
	}
}

// AttrNames lists attribute names in the order they were set. Names written
// straight into Attr come last, sorted.
func (n *Node) AttrNames() []string {
	if n == nil {
		return nil
	}
	out := make([]string, 0, len(n.Attr))
	seen := map[string]bool{}
	for _, k := range n.attrOrder {
		if _, ok := n.Attr[k]; ok && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	tail := len(out)
	for k := range n.Attr {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out[tail:])
	return out
}

// Remove detaches n from its parent.
func (n *Node) Remove() {
	i := n.Index()
	if i < 0 {
		return
	}
	defer n.goes()()
	p := n.Parent
	// A fresh slice, so callers ranging over the old one are not disturbed.
	p.Children = append(p.Children[:i:i], p.Children[i+1:]...)
	n.Parent = nil
	p.MarkStyle(StyleKids)
}

// misplaced says that a node of child's type can't be in n.
func misplaced(child, n *Node) string {
	return "Nodes of type '" + child.nodeName() + "' may not be inserted inside nodes of type '" + n.nodeName() + "'."
}

// nodeName is the DOM's name for the node, in messages.
func (n *Node) nodeName() string {
	switch n.Type {
	case TypeElement:
		if n.NS == "" {
			return strings.ToUpper(n.Tag)
		}
		return n.Tag
	case TypeText:
		if n.Tag != "" {
			return n.Tag
		}
		return "#text"
	case TypeComment:
		if n.Tag != "" {
			return n.Tag
		}
		return "#comment"
	case TypeDocument:
		return "#document"
	case TypeFragment:
		return "#document-fragment"
	}
	return n.Tag
}

// CheckInsert says why child can't be put before ref in n, or nil.
func (n *Node) CheckInsert(child, ref *Node) error { return n.checkInsert(child, ref, nil) }

// checkInsert is the DOM standard's "ensure pre-insertion validity", where
// replacing is the child that the insertion will take the place of.
func (n *Node) checkInsert(child, ref, replacing *Node) error {
	switch n.Type {
	case TypeDocument, TypeFragment, TypeElement:
	default:
		return hierarchy("This node type does not support this method.")
	}
	if child.Contains(n) {
		return hierarchy("The new child element contains the parent.")
	}
	if n.Root().Type == TypeFragment { // maybe the content of a template
		inTemplate := false
		child.Walk(func(c *Node) {
			inTemplate = inTemplate || c.Type == TypeElement && c.Content != nil && c.Content.Contains(n)
		})
		if inTemplate {
			return hierarchy("The new child element contains the parent.")
		}
	}
	if ref != nil && ref.Parent != n {
		return &Error{"NotFoundError", "The node before which the new node is to be inserted is not a child of this node."}
	}
	if child.Type == TypeDocument {
		return hierarchy(misplaced(child, n))
	}
	if n.Type != TypeDocument {
		if child.Type == TypeDoctype {
			return hierarchy(misplaced(child, n))
		}
		return nil
	}
	added := []*Node{child}
	if child.Type == TypeFragment {
		added = child.Children
	}
	els, types := 0, 0
	for _, a := range added {
		switch a.Type {
		case TypeText:
			return hierarchy(misplaced(a, n))
		case TypeElement:
			els++
		case TypeDoctype:
			types++
		}
	}
	if els+types == 0 {
		return nil
	}
	pos := len(n.Children)
	if ref != nil {
		pos = ref.Index()
	}
	for i, c := range n.Children {
		if c == replacing {
			continue
		}
		switch c.Type {
		case TypeElement:
			els++
			if types > 0 && i < pos {
				return hierarchy("Can't insert a doctype after the root element.")
			}
		case TypeDoctype:
			if types > 0 {
				return hierarchy("Only one doctype on document allowed.")
			}
			if els > 0 && i >= pos {
				return hierarchy("Can't insert an element before a doctype.")
			}
		}
	}
	if els > 1 {
		return hierarchy("Only one element on document allowed.")
	}
	return nil
}

// InsertBefore inserts child before ref, or at the end when ref is nil. A
// fragment's children are moved and the fragment is left empty.
func (n *Node) InsertBefore(child, ref *Node) error {
	if err := n.checkInsert(child, ref, nil); err != nil {
		return err
	}
	if ref == child {
		ref = child.Sibling(1)
	}
	n.insert(child, ref)
	return nil
}

// ReplaceChild puts child where old is.
func (n *Node) ReplaceChild(child, old *Node) error {
	if old.Parent != n && n.Type != TypeText && n.Type != TypeComment && !child.Contains(n) {
		return &Error{"NotFoundError", "The node to be replaced is not a child of this node."}
	}
	if err := n.checkInsert(child, old, old); err != nil {
		return err
	}
	if child == old {
		return nil
	}
	ref := old.Sibling(1)
	if ref == child {
		ref = child.Sibling(1)
	}
	old.Remove()
	n.insert(child, ref)
	return nil
}

func (n *Node) insert(child, ref *Node) {
	added := []*Node{child}
	if child.Type == TypeFragment {
		added = child.Children
		child.Children = nil
	} else {
		child.Remove()
	}
	at := len(n.Children)
	if ref != nil {
		at = ref.Index()
	}
	if at == len(n.Children) {
		n.Children = append(n.Children, added...)
	} else {
		kids := make([]*Node, 0, len(n.Children)+len(added))
		kids = append(kids, n.Children[:at]...)
		kids = append(kids, added...)
		kids = append(kids, n.Children[at:]...)
		n.Children = kids
	}
	doc := n.Document()
	for _, a := range added {
		a.Parent = n
		a.StyleMarks |= StyleNew
		a.Adopt(doc)
	}
	n.MarkStyle(StyleKids)
	came(added)
}

// Adopt makes doc the owner of n's subtree.
func (n *Node) Adopt(doc *Node) {
	if n.Owner == doc {
		return
	}
	n.Walk(func(c *Node) {
		c.Owner = doc
		if c.Type == TypeElement && c.Content != nil {
			c.Content.Adopt(doc.inert())
		}
		if c.ShadowRoot != nil {
			c.ShadowRoot.Adopt(doc)
		}
	})
}

// ReplaceChildren removes every child and then inserts frag, if not nil.
func (n *Node) ReplaceChildren(frag *Node) {
	for _, c := range n.Children {
		c.Parent = nil
	}
	n.Children = nil
	n.MarkStyle(StyleKids)
	if frag != nil {
		n.insert(frag, nil)
	}
}

// Clone copies n, and its descendants when deep is set. The copy is detached.
func (n *Node) Clone(deep bool) *Node {
	c := &Node{Type: n.Type, Tag: n.Tag, NS: n.NS, Text: n.Text, Owner: n.Owner, Spent: n.Spent, State: n.State & Mixed, Is: n.Is}
	if n.Attr != nil {
		c.Attr = map[string]string{}
		for _, k := range n.AttrNames() {
			c.SetAttr(k, n.Attr[k])
		}
	}
	c.marked = maps.Clone(n.marked)
	c.attrNS = maps.Clone(n.attrNS)
	if n.html("option") { // its choice is not copied
		c.ResetLive()
		c.ruled = false
	}
	if n.Type == TypeElement && n.Content != nil {
		c.Content = &Node{Type: TypeFragment, Owner: n.Owner.inert()}
		if deep {
			c.Content = n.Content.Clone(true)
		}
	}
	if r := n.ShadowRoot; r != nil {
		if _, ok := r.Attr["clonable"]; ok {
			c.ShadowRoot = r.Clone(true)
			c.ShadowRoot.ShadowHost = c
			if mode := r.Attr["made"]; mode != "" {
				c.ShadowRoot.Attr["mode"] = mode
			}
		}
	}
	if deep {
		for _, ch := range n.Children {
			k := ch.Clone(true)
			k.Parent = c
			c.Children = append(c.Children, k)
		}
		if n.Type == TypeDocument {
			for _, k := range c.Children {
				k.Adopt(c)
			}
		}
		if n.html("select") {
			c.settle(false)
		}
	}
	return c
}

// ShadowRootNode is the topmost ancestor of n when a shadow root is taken for
// a child of its host (the DOM standard's shadow-including root).
func (n *Node) ShadowRootNode() *Node {
	for n != nil {
		switch {
		case n.Parent != nil:
			n = n.Parent
		case n.ShadowHost != nil:
			n = n.ShadowHost
		default:
			return n
		}
	}
	return nil
}

// SpendScripts makes the scripts in the tree at n, which came from the markup,
// ones that don't run.
func (n *Node) SpendScripts(markup string) {
	if !strings.Contains(strings.ToLower(markup), "<script") {
		return
	}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		n.Spent = n.Spent || n.Tag == "script"
		if n.Type == TypeElement { // a document has the one that its templates use, and that has itself
			walk(n.Content)
		}
		walk(n.ShadowRoot)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
}
