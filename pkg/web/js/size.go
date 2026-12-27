package js

import (
	"reflect"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

var nodeSize = uint64(reflect.TypeFor[dom.Node]().Size())

// size is about how many bytes the scripts hold, and the document with what
// they have put on its nodes.
func (r *Runtime) size() uint64 {
	held := []value.Value{r.internalVal}
	var n uint64
	if d := r.dom; d != nil {
		add := func(at *dom.Node, ref *nodeRef) {
			n += nodeSize + uint64(cap(at.Children))*8 + uint64(len(at.Text))
			if len(at.Attr) > 0 {
				n += 48
			}
			for k, v := range at.Attr {
				n += uint64(len(k)+len(v)) + 40
			}
			if ref != nil {
				if ref.w != nil {
					held = append(held, value.FromObject(ref.w))
				}
			}
		}
		// Those that scripts know may be out of the tree, and the others are in it.
		for _, c := range d.nodes.chunks {
			if c == nil {
				continue
			}
			for i := range c {
				if at := c[i].Value(); at != nil {
					add(at, d.known(at))
				}
			}
		}
		var walk func(at *dom.Node)
		walk = func(at *dom.Node) {
			if d.known(at) == nil {
				add(at, nil)
			}
			for _, c := range at.Children {
				walk(c)
			}
			for _, c := range []*dom.Node{at.Content, at.ShadowRoot} {
				if c != nil && c.Parent == nil && at.Type != dom.TypeDocument {
					walk(c)
				}
			}
		}
		if d.doc != nil {
			walk(d.doc)
		}
	}
	return n + r.v8iso.HeapSize(held...)
}

// Size is about how many bytes the page's scripts hold.
func (r *Runtime) Size() uint64 { return r.size() }
