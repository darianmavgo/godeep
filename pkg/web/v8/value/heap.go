package value

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
	"weak"
)

// A Heap is a picture of what the scripts hold, in the form of V8's heap snapshots
// (src/profiler/heap-snapshot-generator.cc), which the Memory panel reads. Its sizes are
// those that a Sizer adds up.
type Heap struct {
	Host HeapHost // for the objects that stand for something of the host; may be nil
	// Class, if set, gives an object a name of its own.
	Class func(o *Object) string
	// Numbers has the numbers of properties in it, too.
	Numbers bool
	// Functions, if set, is told of each function there is.
	Functions func(*Function)
	// Place, if set, says where the function is in its script, from 0. For an object it is
	// asked for the function that made it: MadeBy, or else its class.
	Place  func(*Function) (script, line, column int, ok bool)
	MadeBy func(*Object) *Function
	// Named, if set, is the name that the source gives a function.
	Named func(*Function) (string, bool)
	Tree  *ShapeTree
	// Samples are the times in microseconds since the first, each with the highest id then.
	Samples [][2]uint64

	ids     *HeapIDs
	next    *HeapIDs
	nodes   []heapNode
	things  []any // what each node is; nil when it was made whole
	at      map[any]int32
	numbers map[uint64]int32
	edges   []heapEdge
	strings map[string]int32
	list    []string
	sizer   Sizer
	weaks   []weakLink
	places  [][4]uint64
}

type weakLink struct {
	from int32
	to   Value
}

// HeapHost tells of the things of the host in a heap, by pointers to them.
type HeapHost interface {
	// Of is the thing that o is for, or nil.
	Of(o *Object) any
	// Describe says what a thing is. detached is 1 if it's in the page, 2 if it was taken
	// out, 0 if neither can be said. o is the object that stands for it, or nil. links calls
	// yield for each thing that it keeps.
	// Key is the same for a thing in each picture, and doesn't keep it.
	Key(thing any) any
	Describe(thing any) (name string, size uint64, detached uint8, o *Object, links func(yield func(thing any)))
}

// HeapIDs are the numbers that things keep from one picture to the next.
type HeapIDs struct {
	last uint32
	objs map[weak.Pointer[Object]]uint32
	arrs map[weak.Pointer[Array]]uint32
	fns  map[weak.Pointer[Function]]uint32
	strs map[weak.Pointer[strBox]]uint32
	envs map[weak.Pointer[Env]]uint32
	syms map[weak.Pointer[Symbol]]uint32
	accs map[weak.Pointer[Accessor]]uint32
	tabs map[weak.Pointer[JSWeakMap]]uint32
	nums map[uint64]uint32
	host map[any]uint32 // by HeapHost.Key
}

func newHeapIDs(last uint32) *HeapIDs {
	return &HeapIDs{last, map[weak.Pointer[Object]]uint32{}, map[weak.Pointer[Array]]uint32{}, map[weak.Pointer[Function]]uint32{},
		map[weak.Pointer[strBox]]uint32{}, map[weak.Pointer[Env]]uint32{},
		map[weak.Pointer[Symbol]]uint32{}, map[weak.Pointer[Accessor]]uint32{}, map[weak.Pointer[JSWeakMap]]uint32{}, map[uint64]uint32{}, map[any]uint32{}}
}

// Find is the value with an id, if it is still there.
func (h *HeapIDs) Find(id uint32) (Value, bool) {
	if h == nil {
		return Value{}, false
	}
	for p, n := range h.objs {
		if n == id {
			o := p.Value()
			if o == nil {
				return Value{}, false
			}
			return FromObject(o), true
		}
	}
	for p, n := range h.arrs {
		if n == id {
			a := p.Value()
			if a == nil {
				return Value{}, false
			}
			return FromArray(a), true
		}
	}
	for p, n := range h.fns {
		if n == id {
			f := p.Value()
			if f == nil {
				return Value{}, false
			}
			return FromFunc(f), true
		}
	}
	return Value{}, false
}

// ID is the id of v, which it gets if it has none yet; 0 for what isn't an object.
func (h *HeapIDs) ID(v Value) uint32 {
	switch v.Kind() {
	case KindObject:
		return keep(h, h, h.objs, h.objs, v.Obj())
	case KindArray:
		return keep(h, h, h.arrs, h.arrs, v.Arr())
	case KindFunction:
		return keep(h, h, h.fns, h.fns, v.Fn())
	}
	return 0
}

// Last is the highest id that was given.
func (h *HeapIDs) Last() uint32 { return h.last }

func NewHeapIDs() *HeapIDs { return newHeapIDs(100) }

func keep[T any](h, next *HeapIDs, old, now map[weak.Pointer[T]]uint32, p *T) uint32 {
	w := weak.Make(p)
	id := old[w]
	if id == 0 {
		next.last += 2
		id = next.last
	}
	now[w] = id
	return id
}

type heapNode struct {
	kind, detached uint8
	name           int32
	id             uint32
	size           uint64
}

type heapEdge struct {
	from, to int32
	kind     uint8
	name     int32 // or the index
}

// The kinds of nodes and of edges, as the head of a picture lists them.
const (
	hiddenNode = iota
	arrayNode
	stringNode
	objectNode
	codeNode
	closureNode
	regexpNode
	numberNode
	nativeNode
	syntheticNode
	_ // concatenated string
	_ // sliced string
	symbolNode
	bigintNode

	contextEdge = iota - 14
	elementEdge
	propertyEdge
	internalEdge
	hiddenEdge
	shortcutEdge
	weakEdge
)

type tableOf struct{ p any }

// HeapRoot is one of the ways into the heap.
type HeapRoot struct {
	Name   string // such as (Global handles)
	Values []HeapValue
	Envs   []*Env
	Things []any // of the host
}

// Weakly is the state of a built-in that leads to a value without keeping it.
type Weakly interface{ Weakly() Value }

// HeapValue is a value that something has under a name.
type HeapValue struct {
	Name string
	V    Value
}

// NewHeap begins a picture. ids are those of the one before, or nil.
func NewHeap(ids *HeapIDs) *Heap {
	if ids == nil {
		ids = NewHeapIDs()
	}
	return &Heap{ids: ids, next: newHeapIDs(ids.last), at: map[any]int32{}, numbers: map[uint64]int32{}, strings: map[string]int32{}}
}

func (h *Heap) text(s string) int32 {
	if n := 1024; len(s) > n {
		for !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	n, ok := h.strings[s]
	if !ok {
		n = int32(len(h.list))
		h.strings[s] = n
		h.list = append(h.list, s)
	}
	return n
}

func (h *Heap) node(thing any, kind uint8, name string, id uint32, size uint64) int32 {
	if id == 0 {
		h.next.last += 2
		id = h.next.last
	}
	n := int32(len(h.nodes))
	h.nodes = append(h.nodes, heapNode{kind: kind, name: h.text(name), id: id, size: size})
	h.things = append(h.things, thing)
	if thing != nil {
		h.at[thing] = n
	}
	return n
}

func (h *Heap) named(from int32, kind uint8, name string, to int32) {
	if to >= 0 {
		h.edges = append(h.edges, heapEdge{from, to, kind, h.text(name)})
	}
}

func (h *Heap) indexed(from int32, kind uint8, i int, to int32) {
	if to >= 0 {
		h.edges = append(h.edges, heapEdge{from, to, kind, int32(i)})
	}
}

// Take makes the picture of all that the roots lead to, and returns the ids for the next one.
// progress, if not nil, is told now and then how many nodes are done and known.
func (h *Heap) Take(roots []HeapRoot, progress func(done, total int)) *HeapIDs {
	root := h.node(nil, syntheticNode, "", 1, 0)
	gc := h.node(nil, syntheticNode, "(GC roots)", 3, 0)
	h.indexed(root, elementEdge, 1, gc)
	for i, r := range roots {
		n := h.node(nil, syntheticNode, r.Name, uint32(5+2*i), 0)
		h.indexed(gc, elementEdge, i+1, n)
		k := 0
		for _, v := range r.Values {
			if to := h.value(v.V, false); to >= 0 {
				k++
				name := strconv.Itoa(k)
				if v.Name != "" {
					name += " / " + v.Name
				}
				h.named(n, internalEdge, name, to)
			}
		}
		for _, e := range r.Envs {
			k++
			h.named(n, internalEdge, strconv.Itoa(k), h.env(e))
		}
		for _, t := range r.Things {
			k++
			h.named(n, internalEdge, strconv.Itoa(k), h.thing(t))
		}
	}
	for i := 0; i < len(h.things); i++ {
		if t := h.things[i]; t != nil {
			if f, ok := t.(*Function); ok && h.Functions != nil {
				h.Functions(f)
			}
			if h.Place != nil {
				h.place(i, t)
			}
			h.fill(int32(i), t)
		}
		if progress != nil && i%10000 == 9999 {
			progress(i, len(h.things))
		}
	}
	for _, w := range h.weaks { // to what something else keeps
		if h.known(w.to) {
			h.named(w.from, weakEdge, "target", h.value(w.to, false))
		}
	}
	h.at, h.things, h.weaks = nil, nil, nil
	return h.next
}

// value is the node of v, or -1 if it has none.
func (h *Heap) value(v Value, number bool) int32 {
	if v.p == nil {
		if number && (v.Kind() == KindSmi || v.Kind() == KindNumber) {
			return h.number(v)
		}
		return -1
	}
	switch p := v.p.self.(type) {
	case *strBox:
		if n, ok := h.at[p]; ok {
			return n
		}
		before := h.sizer.Bytes
		if h.sizer.first(reflect.ValueOf(p).Pointer(), 32) {
			h.sizer.String(p.s)
		}
		n := h.node(p, stringNode, p.s, keep(h.ids, h.next, h.ids.strs, h.next.strs, p), h.sizer.Bytes-before)
		h.things[n] = nil // nothing hangs on it
		return n
	case *Object:
		return h.object(p)
	case *Array:
		if n, ok := h.at[p]; ok {
			return n
		}
		return h.node(p, objectNode, "Array", keep(h.ids, h.next, h.ids.arrs, h.next.arrs, p), arraySize)
	case *Function:
		return h.function(p)
	case *Accessor:
		if n, ok := h.at[p]; ok {
			return n
		}
		return h.node(p, nativeNode, "system / AccessorPair", keep(h.ids, h.next, h.ids.accs, h.next.accs, p), 48)
	case *Symbol:
		if n, ok := h.at[p]; ok {
			return n
		}
		return h.node(p, symbolNode, p.Desc, keep(h.ids, h.next, h.ids.syms, h.next.syms, p), 128)
	case *bigBox:
		if n, ok := h.at[p]; ok {
			return n
		}
		n := h.node(p, bigintNode, "bigint", 0, 48+uint64(p.n.BitLen()/8))
		h.things[n] = nil
		return n
	}
	return -1
}

func (h *Heap) number(v Value) int32 {
	f := v.ToNumber()
	bits := math.Float64bits(f)
	if n, ok := h.numbers[bits]; ok {
		return n
	}
	name := "heap number"
	if v.Kind() == KindSmi || f == math.Trunc(f) && math.Abs(f) < 1<<30 {
		name = "smi number"
	}
	id := h.ids.nums[bits]
	n := h.node(nil, numberNode, name, id, 0)
	id = h.nodes[n].id
	h.next.nums[bits], h.numbers[bits] = id, n
	if h.Numbers {
		h.named(n, internalEdge, "value", h.node(nil, stringNode, v.ToString(), id+1, 0))
	}
	return n
}

func (h *Heap) object(o *Object) int32 {
	if o == nil {
		return -1
	}
	// These stand for the function or the array that they belong to.
	if o.FnOwner != nil {
		return h.function(o.FnOwner)
	}
	if o.ArrOwner != nil {
		return h.value(FromArray(o.ArrOwner), false)
	}
	if h.Host != nil {
		if t := h.Host.Of(o); t != nil {
			return h.thing(t)
		}
	}
	if n, ok := h.at[o]; ok {
		return n
	}
	kind, name := uint8(objectNode), h.class(o)
	if r, ok := o.Data.(*JSRegExp); ok {
		kind, name = regexpNode, r.Pattern
	}
	return h.node(o, kind, name, keep(h.ids, h.next, h.ids.objs, h.next.objs, o), objectSize)
}

// thing is the node of something of the host.
func (h *Heap) thing(t any) int32 {
	if n, ok := h.at[t]; ok {
		return n
	}
	name, size, detached, o, _ := h.Host.Describe(t)
	key := h.Host.Key(t)
	id := h.ids.host[key]
	if o != nil {
		w := weak.Make(o)
		if was := h.ids.objs[w]; was != 0 {
			id = was
		}
		if id == 0 {
			h.next.last += 2
			id = h.next.last
		}
		h.next.objs[w] = id
		size += objectSize
	}
	n := h.node(t, nativeNode, name, id, size)
	h.nodes[n].detached = detached
	h.next.host[key] = h.nodes[n].id
	return n
}

// class is the name of o's constructor.
func (h *Heap) class(o *Object) string {
	if h.Class != nil {
		if s := h.Class(o); s != "" {
			return s
		}
	}
	if h.MadeBy != nil {
		if f := h.MadeBy(o); f != nil && f.Name != "" {
			return f.Name
		}
	}
	for p, first := o, true; p != nil; p, first = p.Proto, false {
		i, _, ok := p.own("constructor")
		if !ok || p.Slots[i].Kind() != KindFunction {
			continue
		}
		f := p.Slots[i].Fn()
		if first && f.Props != nil {
			if k, _, ok := f.Props.own("prototype"); ok && f.Props.Slots[k].Kind() == KindObject && f.Props.Slots[k].Obj() == o {
				switch { // the prototype itself
				case f.Native != nil || f.New != nil:
					return f.Name
				case f.Builtin:
					return f.Name + " (prototype)"
				}
				continue
			}
		}
		if f.Name != "" {
			return f.Name
		}
	}
	return "Object"
}

// own finds a property that o has itself, without a getter being run.
func (o *Object) own(key string) (slot int, flags PropFlags, ok bool) {
	if o.Shape == nil {
		return 0, 0, false
	}
	if slot = o.Shape.Lookup(key); slot < 0 || slot >= len(o.Slots) {
		return 0, 0, false
	}
	flags = o.Shape.Flags(slot)
	return slot, flags, flags&AccessorProp == 0
}

// place notes where the node i, which is t, comes from.
func (h *Heap) place(i int, t any) {
	var f *Function
	switch t := t.(type) {
	case *Function:
		f = t
	case *Object:
		if h.MadeBy != nil {
			f = h.MadeBy(t)
		}
		for p := t.Proto; p != nil && f == nil; p = p.Proto {
			if i, _, ok := p.own("constructor"); ok && p.Slots[i].Kind() == KindFunction {
				f = p.Slots[i].Fn()
			}
		}
	}
	if f != nil {
		if script, line, column, ok := h.Place(f); ok {
			h.places = append(h.places, [4]uint64{uint64(i) * 6, uint64(script), uint64(line), uint64(column)})
		}
	}
}

func (h *Heap) function(f *Function) int32 {
	if n, ok := h.at[f]; ok {
		return n
	}
	name := f.Name
	if f.Bound != nil {
		name = "native_bind"
	} else if h.Named != nil {
		if s, ok := h.Named(f); ok {
			name = s
		}
	}
	return h.node(f, closureNode, name, keep(h.ids, h.next, h.ids.fns, h.next.fns, f), functionSize)
}

func (h *Heap) env(e *Env) int32 {
	if e == nil {
		return -1
	}
	if n, ok := h.at[e]; ok {
		return n
	}
	return h.node(e, objectNode, "system / Context", keep(h.ids, h.next, h.ids.envs, h.next.envs, e), envSize+uint64(cap(e.Slots))*valueSize)
}

// fill adds what the thing of node n leads to.
func (h *Heap) fill(n int32, t any) {
	switch t := t.(type) {
	case *Object:
		h.fillObject(n, t, true)
	case *Array:
		h.fillArray(n, t)
	case *Function:
		if t.Props != nil {
			h.nodes[n].size += objectSize
			h.fillObject(n, t.Props, t.Props.Proto != nil)
		}
		h.named(n, internalEdge, "context", h.env(t.ClosureEnv))
		if t.HomeObj != nil {
			h.named(n, internalEdge, "home_object", h.object(t.HomeObj))
		}
		if t.Fields != nil {
			h.named(n, internalEdge, "fields", h.function(t.Fields))
		}
		if b := t.Bound; b != nil {
			h.named(n, internalEdge, "bound_this", h.value(b.This, false))
			h.named(n, internalEdge, "bound_function", h.value(b.Target, false))
			for i, v := range b.Args {
				h.named(n, shortcutEdge, "bound_argument_"+strconv.Itoa(i), h.value(v, false))
			}
		}
		h.pairs(n, t.weak)
	case *Env:
		for i, v := range t.Slots {
			name := ""
			if t.Info != nil && i < len(t.Info.Names) {
				name = t.Info.Names[i]
			}
			h.named(n, contextEdge, name, h.value(v, true))
		}
		for name, v := range t.Dyn {
			h.named(n, contextEdge, name, h.value(v, true))
		}
		if t.With != nil {
			h.named(n, internalEdge, "extension", h.value(*t.With, false))
		}
		h.named(n, internalEdge, "previous", h.env(t.Parent))
	case *Accessor:
	case *Symbol:
		h.pairs(n, t.weak)
	case tableOf:
		if m, ok := t.p.(*JSMap); ok && m.t != nil {
			for i, e := range m.t.entries {
				if !e.dead {
					h.named(n, internalEdge, strconv.Itoa(2*i), h.value(e.Key, false))
					h.named(n, internalEdge, strconv.Itoa(2*i+1), h.value(e.Value, false))
				}
			}
		}
	default:
		if h.Host == nil {
			return
		}
		_, _, _, o, links := h.Host.Describe(t)
		if o != nil {
			h.fillObject(n, o, true)
		}
		k := 0
		links(func(t any) {
			k++
			h.indexed(n, elementEdge, k, h.thing(t))
		})
	}
}

// keyName is the key of a property as the panel shows it.
func (h *Heap) keyName(key string) string {
	switch {
	case strings.HasPrefix(key, privatePrefix):
		return strings.TrimLeft(key[len(privatePrefix):], "0123456789")
	case IsSymbolKey(key):
		if h.Tree != nil {
			if s := h.Tree.Symbols[key]; s != nil && s.Desc != "" {
				return "<symbol " + s.Desc + ">"
			}
		}
		return "<symbol>"
	}
	return key
}

func (h *Heap) fillObject(n int32, o *Object, proto bool) {
	h.nodes[n].size += uint64(cap(o.Slots)) * valueSize
	if s := o.Shape; s != nil {
		if s.dict {
			h.nodes[n].size += sizeOf[Shape]() + uint64(cap(s.entries))*propSize
			for _, e := range s.entries {
				h.nodes[n].size += uint64(len(e.key))
			}
		}
		for i, e := range s.entries {
			if i >= len(o.Slots) || e.flags&deletedProp != 0 {
				continue
			}
			v, name := o.Slots[i], h.keyName(e.key)
			if v.p != nil {
				if a, ok := v.p.self.(*Accessor); ok {
					h.named(n, propertyEdge, name, h.value(v, false))
					h.named(n, propertyEdge, "get "+name, h.value(a.Get, false))
					h.named(n, propertyEdge, "set "+name, h.value(a.Set, false))
					continue
				}
			}
			to := h.value(v, true)
			if k, ok := ParseIndex(e.key); ok {
				h.indexed(n, elementEdge, k, to)
			} else {
				h.named(n, propertyEdge, name, to)
			}
		}
	}
	if proto && o.Proto != nil {
		h.named(n, propertyEdge, "__proto__", h.object(o.Proto))
	}
	h.pairs(n, o.weak)
	switch d := o.Data.(type) {
	case nil:
	case *JSMap:
		h.named(n, internalEdge, "table", h.table(d, n))
	case *JSSet:
		h.named(n, internalEdge, "table", h.table((*JSMap)(d), n))
	case *JSWeakMap:
		h.named(n, internalEdge, "table", h.weakTable(d))
	case *JSWeakSet:
		h.named(n, internalEdge, "table", h.weakTable(d.JSWeakMap))
	case *JSArrayBuffer:
		h.named(n, internalEdge, "backing_store", h.bytes(d, n))
	case *JSTypedArray:
		h.nodes[n].size += sizeOf[JSTypedArray]()
		if d.BufferObj != nil {
			h.named(n, internalEdge, "buffer", h.object(d.BufferObj))
		} else {
			h.named(n, internalEdge, "backing_store", h.bytes(d.Buffer, n))
		}
	case *JSDataView:
		h.named(n, internalEdge, "buffer", h.bytes(d.Buffer, n))
	case *JSPromise:
		h.nodes[n].size += sizeOf[JSPromise]() + uint64(cap(d.Reactions))*64
		h.named(n, internalEdge, "reactions_or_result", h.value(d.Result, false))
		if w, ok := d.Waiter.(Holder); ok {
			h.holder(n, w)
		}
	case *JSProxy:
		h.named(n, internalEdge, "target", h.value(d.Target, false))
		h.named(n, internalEdge, "handler", h.value(d.Handler, false))
	case *Value:
		h.named(n, internalEdge, "value", h.value(*d, false))
	case Holder:
		h.holder(n, d)
	case Weakly:
		h.weaks = append(h.weaks, weakLink{n, d.Weakly()})
	}
}

// known reports whether v has a node.
func (h *Heap) known(v Value) bool {
	if v.p == nil {
		return false
	}
	_, ok := h.at[v.p.self]
	return ok
}

func (h *Heap) holder(n int32, d Holder) {
	k := 0
	d.EachValue(func(v Value) {
		k++
		h.indexed(n, hiddenEdge, k, h.value(v, false))
	})
}

// Ids are even: what belongs to one thing only has the odd one after that thing's.
func (h *Heap) table(m *JSMap, of int32) int32 {
	if m == nil || m.t == nil {
		return -1
	}
	if n, ok := h.at[tableOf{m}]; ok {
		return n
	}
	return h.node(tableOf{m}, arrayNode, "", h.nodes[of].id+1, uint64(cap(m.t.entries))*entrySize)
}

func (h *Heap) weakTable(m *JSWeakMap) int32 {
	if n, ok := h.at[tableOf{m}]; ok {
		return n
	}
	return h.node(tableOf{m}, arrayNode, "", keep(h.ids, h.next, h.ids.tabs, h.next.tabs, m), 0)
}

func (h *Heap) bytes(b *JSArrayBuffer, of int32) int32 {
	if b == nil || cap(b.Data) == 0 {
		return -1
	}
	at := &b.Data[:1][0] // others may have the same
	if n, ok := h.at[at]; ok {
		return n
	}
	n := h.node(at, nativeNode, "system / JSArrayBufferData", h.nodes[of].id+1, uint64(cap(b.Data)))
	h.things[n] = nil
	return n
}

// pairs are the values that weak maps have for the thing of node n: they are kept by both.
func (h *Heap) pairs(n int32, t *weakTable) {
	if t == nil {
		return
	}
	h.nodes[n].size += uint64(cap(t.list)) * sizeOf[weakEntry]()
	for i, e := range t.list {
		m := e.in.Value()
		if m == nil {
			continue
		}
		to, table := h.value(e.val, false), h.weakTable(m)
		if to < 0 {
			continue
		}
		is := func(n int32) string {
			s := h.list[h.nodes[n].name]
			if len(s) > 60 {
				s = s[:60]
			}
			return s + " @" + strconv.Itoa(int(h.nodes[n].id))
		}
		name := " / part of key (" + is(n) + ") -> value (" + is(to) + ") pair in WeakMap (table @" + strconv.Itoa(int(h.nodes[table].id)) + ")"
		h.named(n, internalEdge, strconv.Itoa(i+1)+name, to)
		h.named(table, internalEdge, strconv.Itoa(int(n))+name, to)
	}
}

func (h *Heap) fillArray(n int32, a *Array) {
	for i, v := range a.Elements {
		h.indexed(n, elementEdge, i, h.value(v, true))
	}
	if cap(a.Elements) > 0 {
		h.named(n, internalEdge, "elements", h.node(nil, arrayNode, "(object elements)", h.nodes[n].id+1, uint64(cap(a.Elements))*valueSize))
	}
	if a.Props != nil {
		h.nodes[n].size += objectSize
		h.fillObject(n, a.Props, false)
	}
	if a.Proto != nil {
		h.named(n, propertyEdge, "__proto__", h.object(a.Proto))
	}
	h.pairs(n, a.weak)
}

// Size is how many nodes there are, and their bytes.
func (h *Heap) Size() (nodes int, bytes uint64) {
	for i := range h.nodes {
		bytes += h.nodes[i].size
	}
	return len(h.nodes), bytes
}

const heapHead = `{"snapshot":{"meta":{"node_fields":["type","name","id","self_size","edge_count","detachedness"],` +
	`"node_types":[["hidden","array","string","object","code","closure","regexp","number","native","synthetic","concatenated string","sliced string","symbol","bigint","object shape"],"string","number","number","number","number"],` +
	`"edge_fields":["type","name_or_index","to_node"],"edge_types":[["context","element","property","internal","hidden","shortcut","weak"],"string_or_number","node"],` +
	`"trace_function_info_fields":["function_id","name","script_name","script_id","line","column"],"trace_node_fields":["id","function_info_index","count","size","children"],` +
	`"sample_fields":["timestamp_us","last_assigned_id"],"location_fields":["object_index","script_id","line","column"],` +
	`"scope_fields":["script_node_index","scope_id","depth","scope_context_vars_count","scope_uses_count"],"scope_context_var_fields":["name"],"scope_use_fields":["declaring_scope_id","slot_index"]},`

// Write writes the picture, as JSON.
func (h *Heap) Write(out io.Writer) error {
	w := bufio.NewWriterSize(out, 1<<16)
	var b []byte
	num := func(first bool, l ...uint64) {
		b = b[:0]
		for i, n := range l {
			if i > 0 || !first {
				b = append(b, ',')
			}
			b = strconv.AppendUint(b, n, 10)
		}
		_, _ = w.Write(append(b, '\n'))
	}
	// The edges of a node stand together, in the order of the nodes.
	begin := make([]int32, len(h.nodes)+1)
	for _, e := range h.edges {
		begin[e.from+1]++
	}
	count := make([]int32, len(h.nodes))
	copy(count, begin[1:])
	for i := range h.nodes {
		begin[i+1] += begin[i]
	}
	order := make([]int32, len(h.edges))
	for i, e := range h.edges {
		order[begin[e.from]] = int32(i)
		begin[e.from]++
	}
	_, _ = w.WriteString(heapHead + `"node_count":` + strconv.Itoa(len(h.nodes)) + `,"edge_count":` + strconv.Itoa(len(h.edges)) + `,"trace_function_count":0,"extra_native_bytes":0},` + "\n\"nodes\":[")
	for i, n := range h.nodes {
		num(i == 0, uint64(n.kind), uint64(n.name), uint64(n.id), n.size, uint64(count[i]), uint64(n.detached))
	}
	_, _ = w.WriteString("],\n\"edges\":[")
	for i, k := range order {
		e := h.edges[k]
		num(i == 0, uint64(e.kind), uint64(uint32(e.name)), uint64(e.to)*6)
	}
	_, _ = w.WriteString("],\n\"trace_function_infos\":[],\n\"trace_tree\":[],\n\"samples\":[")
	for i, s := range h.Samples {
		num(i == 0, s[0], s[1])
	}
	_, _ = w.WriteString("],\n\"locations\":[")
	for i, p := range h.places {
		num(i == 0, p[:]...)
	}
	// The scopes of the sources stay out: they would need each script to be parsed again, and
	// nodes for the scripts. No panel reads them.
	_, _ = w.WriteString("],\n\"scopes\":[],\n\"scope_context_vars\":[],\n\"scope_uses\":[],\n\"strings\":[")
	for i, s := range h.list {
		if i > 0 {
			_ = w.WriteByte(',')
		}
		t, _ := json.Marshal(s)
		for i := 0; i < len(t); { // in ASCII, so that it can be cut anywhere
			r, n := utf8.DecodeRune(t[i:])
			switch {
			case r < utf8.RuneSelf:
				_ = w.WriteByte(t[i])
			case r > 0xffff:
				a, b := utf16.EncodeRune(r)
				_, _ = fmt.Fprintf(w, `\u%04x\u%04x`, a, b)
			default:
				_, _ = fmt.Fprintf(w, `\u%04x`, r)
			}
			i += n
		}
		_ = w.WriteByte('\n')
	}
	_, _ = w.WriteString("]}")
	return w.Flush()
}

// Since counts what there is by its age: the ids up to each of last, and the bytes. What
// isn't the engine's has the id after that of its object.
func (h *Heap) Since(last []uint32) (count, bytes []uint64) {
	count, bytes = make([]uint64, len(last)), make([]uint64, len(last))
	for i := range h.nodes {
		k := sort.Search(len(last), func(k int) bool { return h.nodes[i].id <= last[k]+1 })
		if k < len(last) {
			count[k]++
			bytes[k] += h.nodes[i].size
		}
	}
	return count, bytes
}
