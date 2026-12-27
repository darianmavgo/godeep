package js

import (
	"reflect"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

var nodeSize = uint64(reflect.TypeFor[dom.Node]().Size())

// size is about how many bytes the scripts hold, and the document with what
// they have put on its nodes.
func (r *Runtime) size() uint64 {
	held, n := r.held()
	return n + r.v8iso.HeapSize(held...)
}

// Having returns the objects of the page that have p in their prototype chain. more are values
// that somebody else holds.
func (r *Runtime) Having(in *v8.Inspector, p value.Value, more []value.Value) value.Value {
	held, _ := r.held()
	return in.Having(p, append(held, more...)...)
}

// held is what the host holds for scripts, and about how many bytes the document has.
func (r *Runtime) held() (held []value.Value, n uint64) {
	held = []value.Value{r.internalVal}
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
	return held, n
}

// Size is about how many bytes the page's scripts hold.
func (r *Runtime) Size() uint64 { return r.size() }
