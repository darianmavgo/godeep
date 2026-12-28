package js

import (
	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// The prelude makes the first wrapper of each kind of node (wrapKnown). Those after it are made
// here as copies of what that one was then, which spares a script most of the work for a node.

// A kind is what a wrapper's prototype and properties, but for the id, depend on.
type kind struct {
	is      int // nodeType
	tag, ns string
}

type mold struct {
	shape *value.Shape
	proto *value.Object
	slots [4]value.Value // the id, the type, the tag and the namespace
}

// kindOf is n's kind. ok says that wrappers of it are all alike.
func kindOf(n *dom.Node) (k kind, ok bool) {
	k = kind{nodeType(n), n.Tag, n.NS}
	switch k.is {
	case 1:
		return k, n.Tag != "form" && n.Tag != "select"
	case 3, 8, 11:
		return k, k.tag == "" && k.ns == ""
	}
	return k, false
}

// learnMold keeps what w, n's new wrapper, is like.
func (d *DOM) learnMold(n *dom.Node, w *value.Object) {
	k, ok := kindOf(n)
	if !ok || len(w.Slots) != 4 || len(d.molds) >= 1000 || w.Exotic || w.NoExt || w.Slots[0].Kind() != value.KindSmi {
		return
	}
	if d.molds[k] == nil {
		if d.molds == nil {
			d.molds = map[kind]*mold{}
		}
		d.molds[k] = &mold{w.Shape, w.Proto, [4]value.Value(w.Slots)}
	}
}

// cast makes n's wrapper, or gives nil if the prelude has to.
func (d *DOM) cast(n *dom.Node, r *nodeRef) *value.Object {
	k, ok := kindOf(n)
	if !ok || len(d.bridges) > 0 { // it may be a frame's node
		return nil
	}
	m := d.molds[k]
	if m == nil {
		return nil
	}
	w := value.NewObjectFor(4, d.r.v8iso.Shapes(), m.proto)
	w.Shape = m.shape
	w.Slots = append(w.Slots, m.slots[:]...)
	w.Slots[0] = value.Smi(int32(r.id))
	w.Data = n
	r.w = w
	return w
}
