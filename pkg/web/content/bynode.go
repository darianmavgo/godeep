package content

import (
	"weak"

	"github.com/darianmavgo/gomium/web/dom"
)

// byNode is what a page remembers of some nodes. It doesn't keep them: a node
// that nothing else has is let go, with all that a script has hung on it. The
// zero table is empty.
type byNode[V any] struct {
	m     map[weak.Pointer[dom.Node]]V
	sweep int // the length at which to look for nodes that are gone
}

func (t *byNode[V]) get(n *dom.Node) V { return t.m[weak.Make(n)] }

func (t *byNode[V]) find(n *dom.Node) (V, bool) {
	v, ok := t.m[weak.Make(n)]
	return v, ok
}

func (t *byNode[V]) put(n *dom.Node, v V) {
	if t.m == nil {
		t.m = map[weak.Pointer[dom.Node]]V{}
	}
	t.m[weak.Make(n)] = v
	if len(t.m) < max(t.sweep, 64) {
		return
	}
	none := weak.Pointer[dom.Node]{} // what is there for no node
	for w := range t.m {
		if w != none && w.Value() == nil {
			delete(t.m, w)
		}
	}
	t.sweep = 2 * len(t.m)
}

func (t *byNode[V]) drop(n *dom.Node) { delete(t.m, weak.Make(n)) }

func nodeKey(n *dom.Node) weak.Pointer[dom.Node] { return weak.Make(n) }
