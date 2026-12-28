package js

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// The short way of the changes that scripts make most. The prelude's methods see to all that
// may follow from a change: custom elements, observers, scripts, media, forms. Each of these
// functions looks whether anything of that can follow, and only makes the change if not. Else
// it says no, and the method goes the whole way. The page is told of the change in the same
// way by both.

// quiet reports whether nobody but the page hears of changes.
func (d *DOM) quiet() bool { return d.Before == nil && d.Made == nil && !d.filled.any }

// still reports whether nothing begins or ends in n and what is in it when it comes into a
// page or leaves one. custom is whether there are custom elements.
func still(n *dom.Node, custom bool) bool {
	if n.Type == dom.TypeText || n.Type == dom.TypeComment {
		return true
	}
	if n.Type != dom.TypeElement || n.ShadowRoot != nil {
		return false
	}
	switch n.Tag {
	case "script", "link", "img", "image", "iframe", "frame", "style", "base", "meta", "source", "track", "video", "audio", "input",
		"object", "embed", "option", "selectedcontent", "fieldset", "legend":
		return false
	}
	if custom && (strings.IndexByte(n.Tag, '-') >= 0 || n.IsValue() != "") || n.HasAttr("autofocus") {
		return false
	}
	for _, c := range n.Children {
		if !still(c, custom) {
			return false
		}
	}
	return true
}

// apart reports whether nothing happens when c comes into n, which is in no document, though
// it may when n comes into one. Nothing runs, loads or connects there. But a custom element
// may get a form or be disabled, or move to another document, and a list may choose anew.
func (d *DOM) apart(n, c *dom.Node, custom bool) bool {
	if n.ShadowRootNode().Type == dom.TypeDocument {
		return false
	}
	if custom {
		if d.owner(n.Document()) != d.owner(c.Document()) {
			return false
		}
		for up := n; up != nil; up = up.Parent {
			if up.Tag == "form" || up.Tag == "fieldset" {
				return false
			}
		}
	}
	var free func(n *dom.Node) bool
	free = func(n *dom.Node) bool {
		switch n.Type {
		case dom.TypeText, dom.TypeComment:
			return true
		case dom.TypeElement:
			switch n.Tag {
			case "script", "source", "track", "option", "selectedcontent", "fieldset", "legend":
				return false
			}
		default:
			return false
		}
		return !slices.ContainsFunc(n.Children, func(c *dom.Node) bool { return !free(c) })
	}
	if c.Type == dom.TypeFragment {
		return !slices.ContainsFunc(c.Children, func(c *dom.Node) bool { return !free(c) })
	}
	return free(c)
}

// plainParent reports whether n does nothing about what comes into it or leaves it.
func plainParent(n *dom.Node) bool {
	switch n.Type {
	case dom.TypeFragment:
		return true
	case dom.TypeElement:
		switch n.Tag {
		case "script", "picture", "video", "audio", "fieldset":
			return false
		}
		return true
	}
	return false
}

// short does op on n in the short way: [other nodes or strings..., whether there are custom elements].
func (d *DOM) short(op string, n *dom.Node, a []value.Value) bool {
	if !d.quiet() || len(a) == 0 {
		return false
	}
	node := func(i int) *dom.Node {
		if a[i].Kind() != value.KindSmi {
			return nil
		}
		return d.Node(int(a[i].Int()))
	}
	custom := a[len(a)-1].Truthy()
	switch {
	case op == "putPlain" && len(a) == 3: // c, before what or 0
		c, ref := node(0), node(1)
		if c == nil || c.Parent != nil || !plainParent(n) || ref == nil && (a[1].Kind() != value.KindSmi || a[1].Int() != 0) || ref != nil && ref.Parent != n {
			return false
		}
		if d.watcher(n, n, 1) != nil || d.watcher(c, c, 7) != nil {
			return false
		}
		if c.Type == dom.TypeFragment && c.ShadowHost != nil {
			return false
		}
		if !d.apart(n, c, custom) {
			if c.Type != dom.TypeFragment && !still(c, custom) {
				return false
			}
			if c.Type == dom.TypeFragment {
				for _, k := range c.Children {
					if !still(k, custom) {
						return false
					}
				}
			}
		}
		_, _, err := d.insert(n, c, ref)
		return err == nil
	case op == "textPlain" && len(a) == 2: // the text that is to be all in n
		if a[0].Kind() != value.KindString || !plainParent(n) || d.watcher(n, n, 7) != nil {
			return false
		}
		for _, c := range n.Children {
			if !still(c, custom) {
				return false
			}
		}
		d.setText(n, a[0].Str())
		return true
	case op == "takePlain" && len(a) == 2: // c
		c := node(0)
		if c == nil || c.Parent != n || !plainParent(n) || !still(c, custom) || d.watcher(n, n, 7) != nil {
			return false
		}
		d.remove(c)
		return true
	}
	return false
}

// shortAttr gives an element an attribute, or takes one away, in the short way: [name, value,
// whether the page itself does it] or [name, whether there are nodes of attributes]. It says
// false if it has done nothing, null if there is no such attribute, true, or what heard says.
// With nodes of attributes, those that observe nothing get the old value alone.
func (d *DOM) shortAttr(op string, n *dom.Node, a []value.Value) value.Value {
	set := op == "setPlain"
	if !d.quiet() || n.Type != dom.TypeElement || len(a) < 2 || a[0].Kind() != value.KindString || set && (len(a) != 3 || a[1].Kind() != value.KindString) {
		return value.FromBool(false)
	}
	k := attrKey(n, a[0].Str())
	switch k {
	case "is", "form", "disabled", "id", "loading", "open":
		return value.FromBool(false)
	}
	if strings.HasPrefix(k, "on") {
		return value.FromBool(false)
	}
	switch n.Tag {
	case "link", "base", "iframe", "frame", "image", "img", "source", "details", "body", "frameset", "video", "audio", "track", "input", "script":
		return value.FromBool(false)
	}
	l := d.heard(n, k)
	if set {
		d.setAttr(n, k, a[1].Str(), a[2].Truthy())
	} else {
		old, has := n.Marked(k)
		if !has {
			return value.Null()
		}
		if l == nil && a[1].Truthy() {
			l = []value.Value{value.FromString(old), value.FromString(k)}
		}
		d.dropAttr(n, k)
	}
	if l == nil {
		return value.FromBool(true)
	}
	return value.FromArray(value.NewArray(l, nil))
}

// heard is what those are told who observe attribute k of n, before it changes: its value or
// null, its name and the nodes that they observe. It is nil if there are none.
func (d *DOM) heard(n *dom.Node, k string) []value.Value {
	w := d.watcher(n, n, 2)
	if w == nil {
		return nil
	}
	l := make([]value.Value, 0, 4)
	if old, has := n.Marked(k); has {
		l = append(l, value.FromString(old), value.FromString(k))
	} else {
		l = append(l, value.Null(), value.FromString(k))
	}
	for ; w != nil; w = d.watcher(n, w.Parent, 2) {
		l = append(l, d.wrapper(w))
	}
	return l
}
