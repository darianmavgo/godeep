package value

import (
	"runtime"
	"sync/atomic"
	"weak"
)

// JSWeakMap is an ECMAScript WeakMap, which must not keep its keys, nor a
// value whose key is gone, even if the value leads back to the key. So the
// values are kept by the keys: each has a small table of the weak maps it is
// in. When a map goes first its values stay with the keys until their tables
// next grow.
type JSWeakMap struct {
	id   uint64
	self weak.Pointer[JSWeakMap]
}

var weakMapID atomic.Uint64

func NewJSWeakMap() *JSWeakMap {
	m := &JSWeakMap{id: weakMapID.Add(1)}
	m.self = weak.Make(m)
	return m
}

type weakEntry struct {
	id  uint64
	in  weak.Pointer[JSWeakMap]
	val Value
}

// weakTable is what a key holds for the weak maps it is in.
type weakTable struct {
	list  []weakEntry
	index map[uint64]int // of list, once it is long
}

const weakLinear = 16

func (t *weakTable) find(id uint64) int {
	if t == nil {
		return -1
	}
	if t.index != nil {
		if i, ok := t.index[id]; ok {
			return i
		}
		return -1
	}
	for i := range t.list {
		if t.list[i].id == id {
			return i
		}
	}
	return -1
}

func (t *weakTable) reindex() {
	t.index = nil
	if len(t.list) > weakLinear {
		t.index = make(map[uint64]int, len(t.list))
		for i := range t.list {
			t.index[t.list[i].id] = i
		}
	}
}

func (t *weakTable) add(e weakEntry) {
	if len(t.list) == cap(t.list) && len(t.list) > 0 {
		live := t.list[:0]
		for _, x := range t.list {
			if x.in.Value() != nil {
				live = append(live, x)
			}
		}
		if len(live) < len(t.list) {
			clear(t.list[len(live):])
			t.list = live
			t.reindex()
		}
	}
	t.list = append(t.list, e)
	if t.index != nil {
		t.index[e.id] = len(t.list) - 1
	} else if len(t.list) > weakLinear {
		t.reindex()
	}
}

func (t *weakTable) remove(i int) {
	n := len(t.list) - 1
	if t.index != nil {
		delete(t.index, t.list[i].id)
		if i != n {
			t.index[t.list[n].id] = i
		}
	}
	t.list[i], t.list[n] = t.list[n], weakEntry{}
	t.list = t.list[:n]
}

// weakTableOf returns where the table of a key is. Keys are objects, and
// symbols that are not registered with Symbol.for.
func weakTableOf(v Value) **weakTable {
	switch {
	case v.Kind() == KindObject && v.Obj() != nil:
		return &v.Obj().weak
	case v.Kind() == KindArray && v.Arr() != nil:
		return &v.Arr().weak
	case v.Kind() == KindFunction && v.Fn() != nil:
		return &v.Fn().weak
	case v.Kind() == KindSymbol && v.Sym() != nil && !v.Sym().Registered:
		return &v.Sym().weak
	}
	return nil
}

// CanBeWeak reports whether v can be a key of a WeakMap.
func CanBeWeak(v Value) bool { return weakTableOf(v) != nil }

func (m *JSWeakMap) Get(k Value) (Value, bool) {
	if t := weakTableOf(k); t != nil {
		if i := (*t).find(m.id); i >= 0 {
			return (*t).list[i].val, true
		}
	}
	return Value{}, false
}

func (m *JSWeakMap) Set(k, v Value) bool {
	t := weakTableOf(k)
	if t == nil {
		return false
	}
	if *t == nil {
		*t = &weakTable{}
	}
	if i := (*t).find(m.id); i >= 0 {
		(*t).list[i].val = v
	} else {
		(*t).add(weakEntry{m.id, m.self, v})
	}
	return true
}

func (m *JSWeakMap) Has(k Value) bool {
	_, ok := m.Get(k)
	return ok
}

func (m *JSWeakMap) Delete(k Value) bool {
	t := weakTableOf(k)
	if t == nil {
		return false
	}
	i := (*t).find(m.id)
	if i >= 0 {
		(*t).remove(i)
	}
	return i >= 0
}

// JSWeakSet is the backing store of an ECMAScript WeakSet.
type JSWeakSet struct{ *JSWeakMap }

func NewJSWeakSet() *JSWeakSet { return &JSWeakSet{NewJSWeakMap()} }

// Weak refers to a value that can be a weak key without keeping it.
type Weak struct {
	obj weak.Pointer[Object]
	arr weak.Pointer[Array]
	fn  weak.Pointer[Function]
	sym weak.Pointer[Symbol]
}

// MakeWeak makes a weak reference to v, for which CanBeWeak must hold.
func MakeWeak(v Value) (w Weak) {
	switch v.Kind() {
	case KindObject:
		w.obj = weak.Make(v.Obj())
	case KindArray:
		w.arr = weak.Make(v.Arr())
	case KindFunction:
		w.fn = weak.Make(v.Fn())
	case KindSymbol:
		w.sym = weak.Make(v.Sym())
	}
	return w
}

// Value returns the value, or Undefined if it has been collected.
func (w Weak) Value() Value {
	if o := w.obj.Value(); o != nil {
		return FromObject(o)
	}
	if a := w.arr.Value(); a != nil {
		return FromArray(a)
	}
	if f := w.fn.Value(); f != nil {
		return FromFunc(f)
	}
	if s := w.sym.Value(); s != nil {
		return FromSymbol(s)
	}
	return Value{}
}

// OnCollect has f called, on another goroutine, some time after v has been
// collected. f must not lead to v.
func OnCollect(v Value, f func()) {
	call := func(f func()) { f() }
	switch v.Kind() {
	case KindObject:
		runtime.AddCleanup(v.Obj(), call, f)
	case KindArray:
		runtime.AddCleanup(v.Arr(), call, f)
	case KindFunction:
		runtime.AddCleanup(v.Fn(), call, f)
	case KindSymbol:
		runtime.AddCleanup(v.Sym(), call, f)
	}
}
