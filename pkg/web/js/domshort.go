package js

import (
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
		if c.Type != dom.TypeFragment {
			if !still(c, custom) {
				return false
			}
		} else {
			if c.ShadowHost != nil {
				return false
			}
			for _, k := range c.Children {
				if !still(k, custom) {
					return false
				}
			}
		}
		_, _, err := d.insert(n, c, ref)
		return err == nil
	case op == "takePlain" && len(a) == 2: // c
		c := node(0)
		if c == nil || c.Parent != n || !plainParent(n) || !still(c, custom) || d.watcher(n, n, 7) != nil {
			return false
		}
		d.remove(c)
		return true
	case op == "setPlain" && len(a) == 3: // name, value, and in place of custom whether the page itself does it
		if a[0].Kind() != value.KindString || a[1].Kind() != value.KindString || n.Type != dom.TypeElement {
			return false
		}
		k := attrKey(n, a[0].Str())
		switch k {
		case "is", "form", "disabled", "id", "loading", "open":
			return false
		}
		if strings.HasPrefix(k, "on") || d.watcher(n, n, 2) != nil {
			return false
		}
		switch n.Tag {
		case "link", "base", "iframe", "frame", "image", "img", "source", "details", "body", "frameset", "video", "audio", "track", "input", "script":
			return false
		}
		d.setAttr(n, k, a[1].Str(), custom)
		return true
	}
	return false
}
