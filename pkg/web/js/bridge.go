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
		v, f := r.v8iso.NewFront(arg(a, 0), over)
		f.Tag = int(arg(a, 2).ToInt32())
		return v, nil
	})
	r.v8iso.RegisterHostFunc("__aim", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if f := v8.FrontOf(arg(a, 0)); f != nil {
			f.Aim(arg(a, 1))
		}
		return value.Undefined(), nil
	})
	// __rest(front, at, wake) has it stand for at until a script wants what at
	// doesn't have: then wake is called, which aims it. __resting(front) reports
	// whether that is yet to come.
	r.v8iso.RegisterHostFunc("__rest", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if f := v8.FrontOf(arg(a, 0)); f != nil && arg(a, 1).Kind() == value.KindObject {
			f.Rest(arg(a, 1), arg(a, 2))
		}
		return value.Undefined(), nil
	})
	r.v8iso.RegisterHostFunc("__resting", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		f := v8.FrontOf(arg(a, 0))
		return value.FromBool(f != nil && f.Rests()), nil
	})
	// __near(id) is the window with that number in the tab, if its scripts and
	// those of this page can use each other; see Runtime.Near.
	r.v8iso.RegisterHostFunc("__near", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if r.Near == nil {
			return value.Undefined(), nil
		}
		return r.meet(r.Near(int(arg(a, 0).ToInt32()))), nil
	})
	r.v8iso.RegisterHostFunc("__isFar", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		return value.FromBool(v8.IsFar(arg(a, 0))), nil
	})
	r.v8iso.RegisterHostFunc("__isNop", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		return value.FromBool(r.v8iso.IsNop(a[0])), nil
	})
	r.v8iso.RegisterHostFunc("__inModule", func(context.Context, value.Value, []value.Value) (value.Value, error) {
		return value.FromBool(r.modules > 0), nil
	})
	// __packFar(x, what, stored) has the page that x belongs to pack it, as only
	// that one can read its dates, maps and the like; see __packOwn.
	r.v8iso.RegisterHostFunc("__packFar", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		home, x := r.v8iso.ForHome(arg(a, 0), arg(a, 0))
		if home == nil {
			return value.Undefined(), nil
		}
		other, ok := home.Owner.(*Runtime)
		if !ok {
			return value.Undefined(), nil
		}
		packed, err := other.internal(ctx, "__packOwn", x, arg(a, 1), arg(a, 2))
		if err != nil || packed.Kind() != value.KindString {
			return value.Undefined(), nil
		}
		return packed, nil
	})
}

// Asks is the Runtime of the page whose script has called the host: r, or that
// of a page which has set or called something of the browser's own in this one.
func (r *Runtime) Asks() *Runtime {
	if o, ok := r.v8iso.Asks().Owner.(*Runtime); ok {
		return o
	}
	return r
}

// initBuiltins gives the prelude __markBuiltin(f, key) and
// __markBuiltins(depth, ...roots), for "[native code]", and
// __finishClasses(engine), which gives interfaces their names and makes what they have enumerable.
func (r *Runtime) initBuiltins() {
	// __secret makes a symbol for properties that pages don't see.
	r.v8iso.RegisterHostFunc("__secret", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 {
			return value.Undefined(), nil
		}
		return value.FromSymbol(r.v8iso.Shapes().NewHidden(a[0].Str())), nil
	})
	// __copyHidden gives an object the hidden properties of another, and returns
	// it: nothing lists those.
	r.v8iso.RegisterHostFunc("__copyHidden", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 {
			return value.Undefined(), nil
		}
		to, from := a[0].Object(r.v8iso.Shapes()), a[1].Object(r.v8iso.Shapes())
		if to != nil && from != nil {
			to.CopyHidden(from)
		}
		return a[0], nil
	})
	// __showGetter: Chromium has window.document and the like as accessors.
	r.v8iso.RegisterHostFunc("__showGetter", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 1 && a[0].Kind() == value.KindString && a[1].Kind() == value.KindFunction {
			var set *value.Function
			if len(a) > 2 && a[2].Kind() == value.KindFunction {
				set = a[2].Fn()
				r.v8iso.MarkBuiltin(set, "set "+a[0].Str())
			}
			r.v8iso.MarkBuiltin(a[1].Fn(), "get "+a[0].Str())
			r.v8iso.ShowGetter(a[0].Str(), a[1].Fn(), set)
		}
		return value.Undefined(), nil
	})
	// __fixProto has the object keep its prototype for good. With true, it stays
	// extensible too.
	r.v8iso.RegisterHostFunc("__fixProto", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 && a[0].Kind() == value.KindObject {
			o := a[0].Obj()
			o.ImmutableProto = true
			o.KeepsExt = len(a) > 1 && a[1].Kind() == value.KindBool && a[1].Bool()
		}
		return value.Undefined(), nil
	})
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
	// __finishClasses gives every interface that the prelude wrote its name as
	// Symbol.toStringTag; engine is a Set of those of the language. Web IDL: the
	// members of an interface are enumerable, and so are its static ones.
	r.v8iso.RegisterHostFunc("__finishClasses", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		var engine *value.JSMap
		if len(a) > 0 && a[0].Kind() == value.KindObject {
			engine = a[0].Obj().SetData()
		}
		g := r.v8iso.Global()
		for _, name := range g.OwnKeys(true) {
			if name == "" || name[0] < 'A' || name[0] > 'Z' || engine != nil && engine.Has(value.FromString(name)) {
				continue
			}
			v, get := g.Peek(name)
			if get != nil || v.Kind() != value.KindFunction {
				continue
			}
			p, get := r.v8iso.Own(v.Fn()).Peek("prototype")
			if get != nil || p.Kind() != value.KindObject {
				continue
			}
			if tag := value.SymToStringTag.Key; !p.Obj().HasOwn(tag) {
				p.Obj().Define(tag, value.FromString(name), value.Configurable)
			}
			p.Obj().List(func(key string) bool { return key == "constructor" || strings.HasPrefix(key, "_") })
			v.Fn().Props.List(unlisted)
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

// met is the bridge to the page of another frame. side is what this page is there.
type met struct {
	*v8.Bridge
	side int
}

// meet returns the window of other as the scripts of r see it, or undefined if
// other is nil. Both run on this goroutine from now on.
func (r *Runtime) meet(other *Runtime) value.Value {
	if other == nil || other == r || !other.hasInternal {
		return value.Undefined()
	}
	m, ok := r.met[other]
	if !ok {
		br := v8.NewBridge(r.v8iso, other.v8iso)
		m = met{br, 0}
		for _, x := range []struct {
			at, to *Runtime
			side   int
		}{{r, other, 0}, {other, r, 1}} {
			if x.at.met == nil {
				x.at.met = map[*Runtime]met{}
			}
			x.at.met[x.to] = met{br, x.side}
		}
	}
	return m.Into(m.side, value.FromObject(other.v8iso.Global()))
}

// part forgets the pages that r has met.
func (r *Runtime) part() {
	for other := range r.met {
		delete(other.met, r)
	}
	r.met = nil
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
	general      [2]map[value.Value]bool        // those of lent that work on objects of either page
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
	br.Arg, br.Lend, br.Same = br.adopt, br.lend, br.same
	br.Window = func(to, tag int, v value.Value) value.Value {
		r := a
		if to == 1 {
			r = b
		}
		ctx, cancel := r.taskCtx()
		defer cancel()
		if w, err := r.internal(ctx, "__windowNo", value.Smi(int32(tag)), v); err == nil && w.IsObject() {
			return w
		}
		return v
	}
	outer.bridges = append(outer.bridges, br)
	inner.above = br
	return br, nil
}

// Close is for when the frame's page goes. The iframe has an empty window then.
// What scripts have taken from the old one still works, as in Chromium: its
// functions and objects, and a document that is shown nowhere. The browser does
// nothing for it any more; see Runtime.Close.
func (b *Bridge) Close() {
	b.Arg = nil
	b.outer.bridges = slices.DeleteFunc(b.outer.bridges, func(x *Bridge) bool { return x == b })
	ctx, cancel := b.outer.r.taskCtx()
	defer cancel()
	_, _ = b.inner.r.internal(ctx, "__detached")
	b.inner.host = nowhere{}
	_, _ = b.outer.r.internal(ctx, "__loseWindow", value.FromInt64(int64(b.outer.ID(b.el))))
}

// Kept is what scripts have put on the window of the empty page that a frame
// begins with, for Keep of the bridge to the page after it.
func (b *Bridge) Kept() value.Value {
	ctx, cancel := b.outer.r.taskCtx()
	defer cancel()
	v, err := b.inner.r.internal(ctx, "__windowKept")
	if err != nil || !v.IsObject() {
		return value.Undefined()
	}
	return b.Into(0, v)
}

// Keep gives the window of the frame's page that.
func (b *Bridge) Keep(kept value.Value) {
	ctx, cancel := b.outer.r.taskCtx()
	defer cancel()
	_, _ = b.inner.r.internal(ctx, "__keepWindow", b.Into(1, kept))
}

// adopt gives a node of the outer page that a script puts into the frame to
// the frame's scripts as one of their own, with its listeners.
func (b *Bridge) adopt(ctx context.Context, to int, f, v value.Value) (value.Value, bool) {
	if to != 1 || !b.puts[f] {
		return v, false
	}
	if _, own := b.Real(0, v); own {
		return v, false
	}
	if w, ok := b.moved(ctx, v); ok {
		return w, true
	}
	b.outer.take(ctx, v) // it may be of another frame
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
	b.Pair(1, w, v)
	b.went(ctx, 1, v, w)
	return w, true
}

// went says that a node has gone to the page to, 1 being that in the frame:
// what is left of it where it was, from, has the listeners of the one there.
func (b *Bridge) went(ctx context.Context, to int, from, there value.Value) {
	was, is := b.outer.r, b.inner.r
	if to == 0 {
		was, is = is, was
	}
	_, _ = is.internal(ctx, "__moved", there)
	_, _ = was.internal(ctx, "__moved", from, b.StandIn(1-to, there))
}

// behind is the node of another page that v stands for, or nil.
func (d *DOM) behind(ctx context.Context, v value.Value) *dom.Node {
	in := func(o *DOM, w value.Value) *dom.Node {
		if v8.IsFar(w) {
			return o.behind(ctx, w)
		}
		if id, err := o.r.internal(ctx, "__idOf", w); err == nil && id.IsNumeric() {
			return o.Node(int(id.ToInt32()))
		}
		return nil
	}
	for _, b := range d.bridges {
		if w, ok := b.Real(0, v); ok {
			return in(b.inner, w)
		}
	}
	if b := d.above; b != nil {
		if w, ok := b.Real(1, v); ok {
			return in(b.outer, w)
		}
	}
	return nil
}

// take makes v, if it stands for a node of a frame, a node of this page: a script
// puts it here. It is taken out of the frame with all that is in it.
func (d *DOM) take(ctx context.Context, v value.Value) {
	for _, b := range d.bridges {
		w, ok := b.Real(0, v)
		if !ok {
			b.back(ctx, v)
			continue
		}
		idv, err := b.inner.r.internal(ctx, "__leave", w)
		if err != nil || !idv.IsNumeric() {
			return
		}
		if n := b.inner.Node(int(idv.ToInt32())); n != nil {
			n.Adopt(d.doc)
			b.come(ctx, n)
		}
		return
	}
}

// back is for a node that adopt has given to the frame and that is to be of the
// outer page again.
func (b *Bridge) back(ctx context.Context, v value.Value) {
	if w := b.Into(1, v); !v8.IsFar(w) {
		b.went(ctx, 0, w, v)
	}
}

// come gives what scripts of the outer page hold for the nodes from n down the
// place of the page's own wrappers. The frame's scripts see those then where
// they had their own.
func (b *Bridge) come(ctx context.Context, n *dom.Node) {
	if r := b.inner.known(n); r != nil && r.w != nil {
		w := value.FromObject(r.w)
		held := b.Into(0, w)
		if _, far := b.Real(0, held); far {
			own, err := b.outer.r.internal(ctx, "__wrap", value.FromInt64(int64(b.outer.ID(n))))
			if err == nil && own.Kind() == value.KindObject {
				held.Obj().Become(own.Obj())
				b.outer.ref(n).w = held.Obj()
				b.Pair(0, held, w)
				b.went(ctx, 0, w, held)
			}
		}
	}
	for _, c := range n.Children {
		b.come(ctx, c)
	}
	if n.ShadowRoot != nil {
		b.come(ctx, n.ShadowRoot)
	}
}

// moved returns what a node that adopt has given to the frame, by itself or with
// the one that it is in, is there, if the
// outer page hasn't taken it back. It keeps its place, as it may be the one
// that another is put before.
func (b *Bridge) moved(ctx context.Context, v value.Value) (value.Value, bool) {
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

// frameWith is the bridge to the frame that n is in or was made in, or nil.
func (d *DOM) frameWith(n *dom.Node) *Bridge {
	for _, b := range d.bridges {
		if n.Document() == b.inner.doc || b.inner.shown(n) {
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

// nowhere is the Host of a document that is shown no longer.
type nowhere struct{}

func (nowhere) Rect(*dom.Node) (x, y, w, h float64, ok bool)  { return }
func (nowhere) ElementAt(x, y float64) *dom.Node              { return nil }
func (nowhere) TextRects(*dom.Node, int, int) []float64       { return nil }
func (nowhere) ComputedStyle(*dom.Node, string) string        { return "" }
func (nowhere) ComputedValue(*dom.Node, string) string        { return "" }
func (nowhere) ComputedPart(*dom.Node, string, string) string { return "" }
func (nowhere) Viewport() (w, h, scrollX, scrollY float64)    { return }
func (nowhere) ScrollTo(x, y float64)                         {}
func (nowhere) Changed()                                      {}
