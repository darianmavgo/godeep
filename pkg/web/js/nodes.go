package js

import (
	"context"
	"weak"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

// A node and its wrapper object keep each other, and nothing here keeps
// either: once the node is out of the tree and no script can reach it, both
// are collected. A script holds only the id of a node between asking for it
// and making the wrapper, so nodes whose ids went out are also kept until the
// task after next.

// nodeRef is what dom.Node.Script holds: the node's id and wrapper in d.
type nodeRef struct {
	d     *DOM
	id    int
	task  uint64 // when the id last went out
	w     *value.Object
	other *nodeRef // for another DOM
	// Kinds of changes that mutation observers of the node want to hear of,
	// to the node itself and to those in it.
	own, below uint8
}

// nodeTable finds nodes by id.
type nodeTable struct {
	chunks       []*nodeChunk // nil when all in it are gone
	n            int          // ids in use; id 0 is null
	made, live   int          // chunks since, and left by, the last sweep
	task         uint64
	recent, last []*dom.Node // ids that went out in this task and the one before
}

const nodeChunkLen = 256

type nodeChunk [nodeChunkLen]weak.Pointer[dom.Node]

func (t *nodeTable) get(id int) *dom.Node {
	if id <= 0 || id > t.n || t.chunks[id/nodeChunkLen] == nil {
		return nil
	}
	return t.chunks[id/nodeChunkLen][id%nodeChunkLen].Value()
}

func (t *nodeTable) add(n *dom.Node) int {
	t.n++
	id := t.n
	if id/nodeChunkLen == len(t.chunks) {
		if t.made > t.live+16 {
			t.sweep()
		}
		t.chunks = append(t.chunks, &nodeChunk{})
		t.made++
	}
	t.chunks[id/nodeChunkLen][id%nodeChunkLen] = weak.Make(n)
	return id
}

// sweep forgets the nodes that have been collected.
func (t *nodeTable) sweep() {
	t.made, t.live = 0, 0
	for i, c := range t.chunks {
		if c == nil {
			continue
		}
		left := false
		for j := range c {
			if c[j].Value() == nil {
				c[j] = weak.Pointer[dom.Node]{}
			} else {
				left = true
			}
		}
		if left {
			t.live++
		} else {
			t.chunks[i] = nil
		}
	}
}

// known returns n's entry, or nil if it has none.
func (d *DOM) known(n *dom.Node) *nodeRef {
	r, _ := n.Script.(*nodeRef)
	for r != nil && r.d != d {
		r = r.other
	}
	return r
}

// ref returns n's entry, making one if needed, and keeps n for a while.
func (d *DOM) ref(n *dom.Node) *nodeRef {
	r := d.known(n)
	t := &d.nodes
	if r == nil {
		first, _ := n.Script.(*nodeRef)
		r = &nodeRef{d: d, id: t.add(n), other: first}
		n.Script = r
	}
	if d.r.v8iso != nil {
		if task := d.r.v8iso.Tasks() + 1; task != t.task {
			clear(t.last)
			t.recent, t.last, t.task = t.last[:0], t.recent, task
		}
	}
	if r.task != t.task || t.task == 0 {
		r.task = t.task
		t.recent = append(t.recent, n)
	}
	return r
}

// registerWrappers adds the functions with which the prelude finds, sets and
// keeps wrappers.
func (d *DOM) registerWrappers() {
	iso := d.r.v8iso
	if iso == nil {
		return
	}
	id := func(a []value.Value) *dom.Node {
		if len(a) == 0 {
			return nil
		}
		return d.Node(int(a[0].ToNumber()))
	}
	iso.RegisterHostFunc("__wrapper", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if n := id(a); n != nil {
			if r := d.ref(n); r.w != nil {
				return value.FromObject(r.w), nil
			}
		}
		return value.Value{}, nil
	})
	iso.RegisterHostFunc("__setWrapper", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if n := id(a); n != nil && len(a) > 1 && a[1].Kind() == value.KindObject {
			d.ref(n).w = a[1].Obj()
			a[1].Obj().Data = n
			d.learnMold(n, a[1].Obj())
		}
		return value.Value{}, nil
	})
	// __farNode returns the node with the given id if it is in a frame.
	iso.RegisterHostFunc("__farNode", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if n := id(a); n != nil && len(d.bridges) > 0 {
			return d.farNode(ctx, n)
		}
		return value.Value{}, nil
	})
	// __farID returns an id here for a node of another page, or 0.
	iso.RegisterHostFunc("__farID", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		id := 0
		if len(a) > 0 {
			id = d.ID(d.behind(ctx, a[0]))
		}
		return value.FromInt64(int64(id)), nil
	})
	// __take makes a node of a frame one of this page.
	iso.RegisterHostFunc("__take", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 && len(d.bridges) > 0 {
			d.take(ctx, a[0])
		}
		return value.Value{}, nil
	})
	// __handler makes the function of an event attribute: of its name, its text,
	// the page's address, the names of its parameters, the objects whose
	// properties it can use as variables, and the element.
	iso.RegisterHostFunc("__handler", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 5 || a[4].Kind() != value.KindArray {
			return value.Value{}, nil
		}
		line, col := 0, 0
		if n := id(a[5:]); n != nil {
			line, col = int(n.Line), int(n.Col)
		}
		return iso.Handler(ctx, a[0].Str(), a[3].Str(), a[1].Str(), a[2].Str(), line, col, a[4].Arr().Elements)
	})
	// __weak returns a reference to an object, and __there the object, or
	// undefined once nothing else refers to it. Asking doesn't keep it for the
	// rest of the job, as WeakRef.deref does.
	iso.RegisterHostFunc("__weak", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 || !value.CanBeWeak(a[0]) {
			return value.Value{}, nil
		}
		return value.FromObject(&value.Object{Tree: iso.Shapes(), Shape: iso.Shapes().Root, Data: value.MakeWeak(a[0])}), nil
	})
	iso.RegisterHostFunc("__there", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 && a[0].Kind() == value.KindObject {
			if w, ok := a[0].Obj().Data.(value.Weak); ok {
				return w.Value(), nil
			}
		}
		return value.Value{}, nil
	})
	// __holdNodes returns an object that keeps the nodes with the given ids.
	iso.RegisterHostFunc("__holdNodes", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		var l []*dom.Node
		if len(a) > 0 && a[0].Kind() == value.KindArray {
			for _, v := range a[0].Arr().Elements {
				if n := d.Node(int(v.ToNumber())); n != nil {
					l = append(l, n)
				}
			}
		}
		return value.FromObject(&value.Object{Tree: iso.Shapes(), Shape: iso.Shapes().Root, Data: l}), nil
	})
}
