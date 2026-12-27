package js

import (
	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// Scripts ask nodes for their neighbours more often than for anything else. The getters and
// methods for that are the prelude's, and here is what does the same without running them, for
// the usual cases: a node of this page, with the wrapper that scripts have for it.

// quickReads are the getters by class, each with the operation of DOM.fast that it is.
var quickReads = map[string]map[string]string{
	"Node": {
		"parentNode": "parentNode", "firstChild": "firstChild", "lastChild": "lastChild",
		"nextSibling": "nextSibling", "previousSibling": "prevSibling", "isConnected": "isConnected",
	},
	"Element": {
		"firstElementChild": "firstElement", "lastElementChild": "lastElement",
		"nextElementSibling": "nextElement", "previousElementSibling": "prevElement",
	},
	"CharacterData": {"data": "data", "nextElementSibling": "nextElement", "previousElementSibling": "prevElement"},
}

// quicken gives the prelude's getters and methods their quick ways.
func (d *DOM) quicken() {
	getter := func(class, name string, fn func(n *dom.Node) (value.Value, bool)) {
		p := d.r.protoOf(class)
		if p == nil {
			return
		}
		if _, a := p.Peek(name); a != nil && a.Get.Kind() == value.KindFunction {
			a.Get.Fn().Quick = func(this value.Value, _ []value.Value) (value.Value, bool) {
				if n := d.nodeOf(this); n != nil {
					return fn(n)
				}
				return value.Value{}, false
			}
		}
	}
	for class, reads := range quickReads {
		for name, op := range reads {
			getter(class, name, func(n *dom.Node) (value.Value, bool) {
				v, ok := d.fast(op, n, nil)
				return known(v, ok)
			})
		}
	}
	getter("Node", "nodeType", func(n *dom.Node) (value.Value, bool) { return value.Smi(int32(nodeType(n))), true })
	getter("Node", "parentElement", func(n *dom.Node) (value.Value, bool) {
		if p := n.Parent; p != nil && p.Type == dom.TypeElement {
			return known(d.wrapper(p), true)
		}
		return value.Null(), true
	})
	getter("Node", "ownerDocument", func(n *dom.Node) (value.Value, bool) {
		if n.Type == dom.TypeDocument || len(d.bridges) > 0 {
			return value.Value{}, false
		}
		return known(d.wrapper(d.owner(n.Document())), true)
	})
	for name, attr := range map[string]string{"id": "id", "className": "class"} {
		getter("Element", name, func(n *dom.Node) (value.Value, bool) {
			v, _ := n.Marked(attr)
			return value.FromString(v), true
		})
	}

	method := func(class, name string, fn func(n *dom.Node, a []value.Value) (value.Value, bool)) {
		p := d.r.protoOf(class)
		if p == nil {
			return
		}
		if f, _ := p.Peek(name); f.Kind() == value.KindFunction {
			f.Fn().Quick = func(this value.Value, a []value.Value) (value.Value, bool) {
				if n := d.nodeOf(this); n != nil {
					return fn(n, a)
				}
				return value.Value{}, false
			}
		}
	}
	method("Node", "hasChildNodes", func(n *dom.Node, _ []value.Value) (value.Value, bool) {
		return value.FromBool(len(n.Children) > 0), true
	})
	method("Node", "contains", func(n *dom.Node, a []value.Value) (value.Value, bool) {
		if len(a) == 0 {
			return value.Value{}, false
		}
		if a[0].Kind() == value.KindNull {
			return value.FromBool(false), true
		}
		c := d.nodeOf(a[0])
		return value.FromBool(n.Contains(c)), c != nil
	})
	for name, op := range map[string]string{"getAttribute": "getAttr", "hasAttribute": "hasAttr"} {
		method("Element", name, func(n *dom.Node, a []value.Value) (value.Value, bool) {
			if len(a) == 0 || a[0].Kind() != value.KindString || d.odd {
				return value.Value{}, false
			}
			return d.fast(op, n, a[:1])
		})
	}
}

// nodeOf is the node of this page whose wrapper v is, or nil.
func (d *DOM) nodeOf(v value.Value) *dom.Node {
	if v.Kind() != value.KindObject {
		return nil
	}
	o := v.Obj()
	n, _ := o.Data.(*dom.Node)
	if n == nil {
		return nil
	}
	if r := d.known(n); r == nil || r.w != o {
		return nil
	}
	return n
}

// known is what a getter gives for what DOM.fast has: null for no node. The prelude has to
// make a wrapper that isn't there yet.
func known(v value.Value, ok bool) (value.Value, bool) {
	if v.Kind() == value.KindSmi {
		return value.Null(), ok && v.Int() == 0
	}
	return v, ok
}
