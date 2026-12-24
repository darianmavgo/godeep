package js

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// initBridge gives the prelude what the windows of frames are made of:
// __front(at, over) is an object that stands for at, but for the properties
// of over; __aim(front, at) makes it stand for another one; __isFar(v) reports
// whether v is of another page's scripts.
func (r *Runtime) initBridge() {
	arg := func(a []value.Value, i int) value.Value {
		if i < len(a) {
			return a[i]
		}
		return value.Undefined()
	}
	r.v8iso.RegisterHostFunc("__front", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		var over *value.Object
		if o := arg(a, 1); o.Kind() == value.KindObject {
			over = o.Obj()
		}
		v, _ := r.v8iso.NewFront(arg(a, 0), over)
		return v, nil
	})
	r.v8iso.RegisterHostFunc("__aim", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if f := v8.FrontOf(arg(a, 0)); f != nil {
			f.Aim(arg(a, 1))
		}
		return value.Undefined(), nil
	})
	r.v8iso.RegisterHostFunc("__isFar", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		return value.FromBool(v8.IsFar(arg(a, 0))), nil
	})
}

// initBuiltins gives the prelude __markBuiltin(f, key) and
// __markBuiltins(depth, ...roots), for "[native code]", and
// __listMembers(...interfaces), which makes what they have enumerable.
func (r *Runtime) initBuiltins() {
	r.v8iso.RegisterHostFunc("__markBuiltin", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 2 && a[0].Kind() == value.KindFunction && a[1].Kind() == value.KindString {
			r.v8iso.MarkBuiltin(a[0].Fn(), a[1].Str())
		}
		return value.Undefined(), nil
	})
	r.v8iso.RegisterHostFunc("__markBuiltins", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 && a[0].Kind() == value.KindSmi {
			r.v8iso.MarkBuiltins(ctx, int(a[0].Int()), a[1:]...)
		}
		return value.Undefined(), nil
	})
	r.v8iso.RegisterHostFunc("__listMembers", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		for _, v := range a {
			if v.Kind() != value.KindFunction {
				v.Object(nil).List(unlisted)
			} else if f := v.Fn(); f.Props != nil { // else it has nothing but what isn't listed
				f.Props.List(unlisted)
			}
		}
		return value.Undefined(), nil
	})
}

// unlisted says whether key is no member of an interface: it is the
// language's, or of the prelude's own.
func unlisted(key string) bool {
	switch key {
	case "constructor", "prototype", "name", "length", "arguments", "caller":
		return true
	}
	return strings.HasPrefix(key, "_")
}

// internal calls a function of the prelude.
func (r *Runtime) internal(ctx context.Context, name string, args ...value.Value) (value.Value, error) {
	if !r.hasInternal {
		return value.Undefined(), fmt.Errorf("js: no prelude")
	}
	f, _ := r.internalVal.Obj().Get(name)
	return r.v8iso.Call(ctx, f, value.Undefined(), args)
}

// farNode is a node of a frame as the scripts of the outer page see it, or
// undefined if n isn't in a frame.
func (d *DOM) farNode(ctx context.Context, n *dom.Node) (value.Value, error) {
	b := d.frameWith(n)
	if b == nil {
		return value.Undefined(), nil
	}
	w, err := b.inner.r.internal(ctx, "__wrap", value.FromInt64(int64(b.inner.ID(n))))
	return b.Into(0, w), err
}

// Bridge lets the scripts of a page and those of a frame in it, which is of
// the same origin, use each other's windows and documents.
type Bridge struct {
	*v8.Bridge
	outer, inner *DOM
	el           *dom.Node
	puts         map[value.Value]bool           // the inner functions that put a node somewhere
	lent         [2]map[value.Value]value.Value // what does the same in the one page as in the other
	passes       [2][]value.Value               // those of them that call the function they are called on
}

// Connect makes the page of inner the one in the iframe el of that of outer.
// From then on both run on one goroutine.
func Connect(outer, inner *DOM, el *dom.Node) (*Bridge, error) {
	ctx, cancel := outer.r.taskCtx()
	defer cancel()
	a, b := outer.r, inner.r
	br := &Bridge{Bridge: v8.NewBridge(a.v8iso, b.v8iso), outer: outer, inner: inner, el: el, puts: map[value.Value]bool{}}
	id := value.FromInt64(int64(outer.ID(el)))
	self, err := a.internal(ctx, "__wrap", id)
	if err != nil {
		return nil, err
	}
	win, err := a.internal(ctx, "__windowOf", id)
	if err != nil {
		return nil, err
	}
	top, err := b.internal(ctx, "__parentWindow")
	if err != nil {
		return nil, err
	}
	in, out := value.FromObject(b.v8iso.Global()), value.FromObject(a.v8iso.Global())
	theirs, ours := br.Into(0, in), br.Into(1, out)
	br.Pair(0, win, in)
	if f := v8.FrontOf(win); f != nil {
		f.Aim(theirs)
	}
	if f := v8.FrontOf(top); f != nil {
		f.Aim(ours)
		br.Pair(1, top, out)
	}
	last, err := b.internal(ctx, "__topWindow")
	if err != nil {
		return nil, err
	}
	if f := v8.FrontOf(last); f != nil && last != top { // outer is in a frame too
		if at, _ := a.v8iso.GetGlobal("top"); at.IsObject() {
			f.Aim(br.Into(1, at))
			br.Pair(1, last, at)
		}
	}
	if _, err := b.internal(ctx, "__setFrameElement", br.Into(1, self)); err != nil {
		return nil, err
	}
	puts, err := b.internal(ctx, "__puts")
	if err != nil {
		return nil, err
	}
	if puts.Kind() == value.KindArray {
		for _, f := range puts.Arr().Elements {
			br.puts[f] = true
		}
	}
	br.Arg, br.Lend = br.adopt, br.lend
	outer.bridges = append(outer.bridges, br)
	return br, nil
}

// Close cuts the two off from each other. The iframe has an empty window then.
func (b *Bridge) Close() {
	b.Bridge.Close()
	b.lent, b.passes = [2]map[value.Value]value.Value{}, [2][]value.Value{}
	b.outer.bridges = slices.DeleteFunc(b.outer.bridges, func(x *Bridge) bool { return x == b })
	ctx, cancel := b.outer.r.taskCtx()
	defer cancel()
	_, _ = b.outer.r.internal(ctx, "__loseWindow", value.FromInt64(int64(b.outer.ID(b.el))))
}

// adopt gives a node of the outer page that a script puts into the frame to
// the frame's scripts as one of their own, with its listeners.
func (b *Bridge) adopt(ctx context.Context, to int, f, v value.Value) (value.Value, bool) {
	if to != 1 || !b.puts[f] {
		return v, false
	}
	if w, ok := b.moved(ctx, v); ok {
		return w, true
	}
	idv, err := b.outer.r.internal(ctx, "__leave", v)
	if err != nil || !idv.IsNumeric() {
		return v, false
	}
	n := b.outer.Node(int(idv.ToInt32()))
	if n == nil {
		return v, false
	}
	w, err := b.inner.r.internal(ctx, "__wrap", value.FromInt64(int64(b.inner.ID(n))))
	if err != nil || !w.IsObject() {
		return v, false
	}
	far := b.Into(0, w)
	b.Pair(1, w, v)
	_, _ = b.outer.r.internal(ctx, "__moved", v, far)
	return w, true
}

// moved returns what a node that adopt has given to the frame is there, if the
// outer page hasn't taken it back. It keeps its place, as it may be the one
// that another is put before.
func (b *Bridge) moved(ctx context.Context, v value.Value) (value.Value, bool) {
	there, err := b.outer.r.internal(ctx, "__movedTo", v)
	if err != nil || !there.IsObject() {
		return v, false
	}
	idv, err := b.outer.r.internal(ctx, "__idOf", v)
	if err != nil || !idv.IsNumeric() {
		return v, false
	}
	n := b.outer.Node(int(idv.ToInt32()))
	if n == nil || !b.inner.shown(n) {
		return v, false
	}
	w, err := b.inner.r.internal(ctx, "__wrap", value.FromInt64(int64(b.inner.ID(n))))
	return w, err == nil && w.IsObject()
}

// frameWith is the bridge to the frame that n is in, or nil.
func (d *DOM) frameWith(n *dom.Node) *Bridge {
	for _, b := range d.bridges {
		if b.inner.shown(n) {
			return b
		}
	}
	return nil
}

// elsewhere tells the page of the frame that n is in, if it is in one, that a
// script of this one has changed n.
func (d *DOM) elsewhere(n *dom.Node) {
	b := d.frameWith(n)
	if b == nil {
		return
	}
	b.inner.invalidateIdx()
	ctx, cancel := b.inner.r.taskCtx()
	defer cancel()
	_, _ = b.inner.r.internal(ctx, "__stale", value.FromInt64(int64(b.inner.ID(n))))
	b.inner.changed()
}
