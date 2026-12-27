package value

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// PropFlags are the attributes of one property. They are part of the Shape, so
// two objects with the same Shape agree on every property's attributes and an
// inline cache only has to compare Shape IDs.
type PropFlags uint8

const (
	Writable PropFlags = 1 << iota
	Enumerable
	Configurable
	AccessorProp // the slot holds a KindAccessor value
	deletedProp  // tombstone in a dictionary Shape
)

const (
	// DefaultFlags are the attributes of a property made by assignment.
	DefaultFlags = Writable | Enumerable | Configurable
	// HiddenFlags are the attributes of built-in methods and class methods.
	HiddenFlags = Writable | Configurable
)

type propEntry struct {
	key   string
	flags PropFlags
}

type propTable struct{ m map[string]int32 }

// Shape is a V8-style Hidden Class (Map) describing the property layout of a
// JavaScript Object: which slot holds which key, and with which attributes.
// Objects that gained the same properties in the same order share one Shape.
//
// A Shape and its first child share the entries slice and the lookup table
// (the child only appends), so a chain of n transitions costs O(n) memory.
// Objects with many properties, deletions or changed attributes get a
// dictionary Shape of their own, which is edited in place.
type Shape struct {
	ID        uint32
	entries   []propEntry
	table     *propTable
	children  map[propEntry]*Shape
	first     *Shape // the child sharing entries
	dict      bool
	indexKeys bool     // some key is an array index, so key order needs sorting
	dead      int      // tombstones, dictionary only
	enum      []string // what EnumKeys returned, not for dictionaries
	enumNames []Value  // and EnumNames
	args      int      // for that of arguments objects: their number and 1

	// What PlainKeys returned, and whether one of these has a getter or setter.
	names   []Value
	slots   []int32
	getters bool
}

const (
	linearLimit = 8   // up to here a scan beats a map
	dictLimit   = 128 // beyond here objects are used as maps, not records
)

// ShapeTree owns the hidden-class transition graph of one Isolate, and the
// prototypes that functions and arrays need when their property object is
// created on demand.
type ShapeTree struct {
	Root    *Shape
	nextID  uint32
	Symbols map[string]*Symbol // Symbol.Key -> *Symbol

	*Intrinsics             // of the realm that runs
	Main        *Intrinsics // of the first realm

	found *[lookupCount]lookup
	epoch uint32 // goes up when an object that the lookup cache depends on changes

	bySymbol [256]symbolSlot
	args     [maxArgsShape + 1][2]*Shape
}

// symbolSlot says in which slot objects of a shape have the property of a symbol.
type symbolSlot struct {
	id    uint64
	shape uint32
	slot  int32
}

// BySymbol returns o's own property s, if it has that and it has no getter.
func (t *ShapeTree) BySymbol(o *Object, s *Symbol) (Value, bool) {
	shape := o.Shape
	c := &t.bySymbol[(uint64(shape.ID)*31+s.ID)&255]
	if o.Exotic {
		return Value{}, false
	}
	if c.id != s.ID || c.shape != shape.ID || s.ID == 0 {
		if shape.dict {
			return Value{}, false
		}
		i := shape.Lookup(s.Key)
		if i < 0 {
			return Value{}, false
		}
		*c = symbolSlot{s.ID, shape.ID, int32(i)}
	}
	v := o.Slots[c.slot]
	return v, v.Kind() != KindAccessor
}

// Intrinsics are the objects that a realm makes others from.
type Intrinsics struct {
	ObjProto, FuncProto, ArrayProto           *Object
	GenFuncProto, GenProto                    *Object
	AsyncFuncProto                            *Object
	AsyncGenFuncProto, AsyncGenProto          *Object
	IterProto, AsyncIterProto, ArrayIterProto *Object
	ThrowTypeError                            Value
	CallFn, ApplyFn                           *Function // of Function.prototype
	indexKeys                                 *[256]indexKey

	State any // the rest of the realm, which is the host's

	// The prototypes that constructors give, by constructor, and back.
	defaults map[string]*Object
	names    map[*Object]string
}

// Realm returns the realm that runs, as functions have it: nil for the first.
func (st *ShapeTree) Realm() *Intrinsics {
	if st.Intrinsics == st.Main {
		return nil
	}
	return st.Intrinsics
}

// SetDefault says that p is the prototype for the constructor called name.
func (in *Intrinsics) SetDefault(name string, p *Object) {
	if in.defaults == nil {
		in.defaults, in.names = map[string]*Object{}, map[*Object]string{}
	}
	in.defaults[name], in.names[p] = p, name
}

// Counterpart returns what p, a constructor's prototype in realm from, is in
// this one.
func (in *Intrinsics) Counterpart(from *Intrinsics, p *Object) *Object {
	if q := in.defaults[from.names[p]]; q != nil {
		return q
	}
	return p
}

// NewShapeTree creates an isolated Hidden Class tree.
func NewShapeTree() *ShapeTree {
	in := &Intrinsics{}
	return &ShapeTree{Intrinsics: in, Main: in, Root: &Shape{ID: 1}, nextID: 2, Symbols: make(map[string]*Symbol)}
}

func (st *ShapeTree) newID() uint32 {
	id := st.nextID
	st.nextID++
	return id
}

// Transition returns (or creates) the child Shape adding key with default
// attributes.
func (st *ShapeTree) Transition(parent *Shape, key string) *Shape {
	return st.transition(parent, key, DefaultFlags)
}

func (st *ShapeTree) transition(p *Shape, key string, flags PropFlags) *Shape {
	pe := propEntry{key, flags}
	n := len(p.entries)
	if p.first != nil && p.first.entries[n] == pe {
		return p.first
	}
	if c, ok := p.children[pe]; ok {
		return c
	}
	c := &Shape{ID: st.newID(), indexKeys: p.indexKeys || isIndexKey(key)}
	if p.first == nil {
		c.entries = append(p.entries, pe)
		if p.table != nil {
			c.table = p.table
			c.table.m[key] = int32(n)
		}
		p.first = c
		return c
	}
	c.entries = append(p.entries[:n:n], pe)
	if p.children == nil {
		p.children = make(map[propEntry]*Shape)
	}
	p.children[pe] = c
	return c
}

func isIndexKey(k string) bool {
	_, ok := ParseIndex(k)
	return ok
}

// ParseIndex reports whether k is the canonical decimal form of an array
// index, an integer in [0, 2^32-2].
func ParseIndex(k string) (int, bool) {
	if len(k) == 0 || len(k) > 10 || k[0] < '0' || k[0] > '9' || (k[0] == '0' && len(k) > 1) {
		return 0, false
	}
	n := 0
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, n < math.MaxUint32
}

// Lookup returns the slot index for key in s, or -1 if absent.
func (s *Shape) Lookup(key string) int {
	if s == nil {
		return -1
	}
	n := len(s.entries)
	if n <= linearLimit {
		for i := range s.entries {
			if e := &s.entries[i]; e.key == key && e.flags&deletedProp == 0 {
				return i
			}
		}
		return -1
	}
	if s.table == nil {
		s.table = &propTable{m: make(map[string]int32, n+n/2)}
		for i := range s.entries {
			if s.entries[i].flags&deletedProp == 0 {
				s.table.m[s.entries[i].key] = int32(i)
			}
		}
	}
	// The table may be shared with a longer child.
	if i, ok := s.table.m[key]; ok && int(i) < n {
		return int(i)
	}
	return -1
}

// Flags returns the attributes of the property in slot i.
func (s *Shape) Flags(i int) PropFlags { return s.entries[i].flags }

// Dict reports whether the shape belongs to one object and changes in place.
func (s *Shape) Dict() bool { return s.dict }

// MakeDict gives o a shape of its own.
func (o *Object) MakeDict() { o.toDict() }

// Touch invalidates every inline cache that relies on the layout of o.
func (o *Object) Touch() {
	o.toDict()
	o.Shape.ID = o.Tree.newID()
	o.Moved()
}

// Count is the number of properties.
func (s *Shape) Count() int { return len(s.entries) - s.dead }

// Accessor is the getter/setter pair of an accessor property.
type Accessor struct {
	head     head
	Get, Set Value // KindUndefined when absent
	// Own, if set, is the hidden key under which an object has the value. The
	// browser's own scripts can set it so where a page can't.
	Own string
	// Unavailable is for a variable that a debugger shows before it has a value.
	Unavailable bool
}

// PropDesc represents an ECMAScript Property Descriptor (data or accessor).
// The Has* fields say which fields a partial descriptor gives; a descriptor
// read from an object has them all.
type PropDesc struct {
	HasValue        bool
	Value           Value
	HasGet          bool
	Get             Value
	HasSet          bool
	Set             Value
	Writable        bool
	Enumerable      bool
	Configurable    bool
	HasWritable     bool
	HasEnumerable   bool
	HasConfigurable bool
}

// IsAccessor reports whether this descriptor defines a getter or setter.
func (d *PropDesc) IsAccessor() bool {
	return d != nil && (d.HasGet || d.HasSet)
}

// Object is a V8-style JSObject backed by a Hidden Class (Shape) and flat Slots.
type Object struct {
	head  head
	Tree  *ShapeTree
	Shape *Shape
	Slots []Value
	Proto *Object

	// FnOwner / ArrOwner are set on the property object of a function or
	// array: the object stands for that value in prototype chains.
	FnOwner  *Function
	ArrOwner *Array

	Data           any  // state of a built-in: see MapData to Boxed; iterators, generators and others have their own types
	IsError        bool // true for Error / TypeError / etc. instances
	IsArguments    bool
	Exotic         bool // has its own rules for getting or defining properties
	NoExt          bool // not extensible
	ImmutableProto bool // Object.prototype, and what the host says (Fix)
	KeepsExt       bool // preventExtensions fails, as for a window
	watched        bool // the lookup cache depends on it; see Moved
	weak           *weakTable
}

// NewObject allocates an empty JSObject with the Isolate's root Shape.
func NewObject(tree *ShapeTree, proto *Object) *Object {
	return &Object{Tree: tree, Shape: tree.Root, Proto: proto}
}

// NewObjectFor is NewObject with room for n properties.
func NewObjectFor(n int32, tree *ShapeTree, proto *Object) *Object {
	// A few are in one piece of memory with the object.
	switch {
	case n <= 0:
		return NewObject(tree, proto)
	case n <= 2:
		o := &struct {
			Object
			room [2]Value
		}{Object: Object{Tree: tree, Shape: tree.Root, Proto: proto}}
		o.Slots = o.room[:0]
		return &o.Object
	case n <= 4:
		o := &struct {
			Object
			room [4]Value
		}{Object: Object{Tree: tree, Shape: tree.Root, Proto: proto}}
		o.Slots = o.room[:0]
		return &o.Object
	case n <= 8:
		o := &struct {
			Object
			room [8]Value
		}{Object: Object{Tree: tree, Shape: tree.Root, Proto: proto}}
		o.Slots = o.room[:0]
		return &o.Object
	}
	o := NewObject(tree, proto)
	o.Slots = make([]Value, 0, n)
	return o
}

// Become makes o, which scripts may hold, what w is, which none does.
func (o *Object) Become(w *Object) {
	o.Moved()
	head, weak := o.head, o.weak // what collections know it by
	*o = *w
	o.head, o.weak = head, weak
}

// Self returns the JavaScript value o stands for: the function or array that
// owns it, or the object itself.
func (o *Object) Self() Value {
	switch {
	case o == nil:
		return Null()
	case o.FnOwner != nil:
		return FromFunc(o.FnOwner)
	case o.ArrOwner != nil:
		return FromArray(o.ArrOwner)
	}
	return FromObject(o)
}

func (o *Object) toDict() {
	if o.Shape.dict {
		return
	}
	d := &Shape{ID: o.Tree.newID(), dict: true, indexKeys: o.Shape.indexKeys}
	d.entries = append(make([]propEntry, 0, len(o.Shape.entries)+8), o.Shape.entries...)
	o.Shape = d
}

func (o *Object) add(key string, v Value, flags PropFlags) int {
	o.Moved()
	s := o.Shape
	if !s.dict {
		if len(s.entries) < dictLimit {
			o.Shape = o.Tree.transition(s, key, flags)

			o.Slots = append(o.Slots, v)
			return len(o.Slots) - 1
		}
		o.toDict()
		s = o.Shape
	}
	i := len(s.entries)
	s.entries = append(s.entries, propEntry{key, flags})
	s.ID = o.Tree.newID() // inline caches may rely on the key being absent
	if s.table != nil {
		s.table.m[key] = int32(i)
	}
	if !s.indexKeys && isIndexKey(key) {
		s.indexKeys = true
	}
	o.Slots = append(o.Slots, v)
	return i
}

func (o *Object) setFlags(i int, flags PropFlags) {
	if o.Shape.entries[i].flags == flags {
		return
	}
	o.Moved()
	o.toDict()
	o.Shape.entries[i].flags = flags
	o.Shape.ID = o.Tree.newID() // cached slots of the old layout are stale
}

// HasOwn reports whether o has an own property named key.
func (o *Object) HasOwn(key string) bool {
	return o != nil && o.Shape.Lookup(key) >= 0
}

func (o *Object) descAt(i int) *PropDesc {
	f := o.Shape.entries[i].flags
	d := &PropDesc{
		Enumerable: f&Enumerable != 0, Configurable: f&Configurable != 0,
		HasEnumerable: true, HasConfigurable: true,
	}
	if f&AccessorProp != 0 {
		a := o.Slots[i].Acc()
		d.HasGet, d.Get, d.HasSet, d.Set = true, a.Get, true, a.Set
		return d
	}
	d.HasValue, d.Value = true, o.Slots[i]
	d.HasWritable, d.Writable = true, f&Writable != 0
	return d
}

// LookupDescriptor walks o and its prototype chain to find a PropDesc for key.
func (o *Object) LookupDescriptor(key string) (*Object, *PropDesc) {
	for cur := o; cur != nil; cur = cur.Proto {
		if i := cur.Shape.Lookup(key); i >= 0 {
			return cur, cur.descAt(i)
		}
	}
	return nil, nil
}

// GetOwnDescriptor returns the own property descriptor for key, or nil if absent.
func (o *Object) GetOwnDescriptor(key string) *PropDesc {
	if o == nil {
		return nil
	}
	if i := o.Shape.Lookup(key); i >= 0 {
		return o.descAt(i)
	}
	return nil
}

// Peek is GetOwnDescriptor without making a descriptor: the value of a data
// property, or the pair of an accessor.
func (o *Object) Peek(key string) (v Value, a *Accessor) {
	i := o.Shape.Lookup(key)
	if i < 0 {
		return Value{}, nil
	}
	if o.Shape.entries[i].flags&AccessorProp != 0 {
		return Value{}, o.Slots[i].Acc()
	}
	return o.Slots[i], nil
}

// Define creates or replaces an own property with exactly these attributes,
// without any of the checks of Object.defineProperty.
func (o *Object) Define(key string, v Value, flags PropFlags) {
	if i := o.Shape.Lookup(key); i >= 0 {
		o.setFlags(i, flags)
		o.Slots[i] = v
		return
	}
	o.add(key, v, flags)
}

// List makes the own configurable properties of o enumerable, other than
// symbols and those that skip reports.
func (o *Object) List(skip func(key string) bool) {
	if o == nil {
		return
	}
	for i := 0; i < len(o.Shape.entries); i++ {
		e := o.Shape.entries[i]
		if e.flags&(deletedProp|Enumerable|Configurable) == Configurable && !IsSymbolKey(e.key) && !skip(e.key) {
			o.setFlags(i, e.flags|Enumerable)
		}
	}
}

// CopyHidden gives o the hidden properties of from.
func (o *Object) CopyHidden(from *Object) {
	for i := range from.Shape.entries {
		if e := &from.Shape.entries[i]; e.flags&deletedProp == 0 && strings.HasPrefix(e.key, HiddenPrefix) {
			o.Define(e.key, from.Slots[i], e.flags)
		}
	}
}

// AddHidden gives o the hidden properties of from that it doesn't have.
func (o *Object) AddHidden(from *Object) {
	for i := range from.Shape.entries {
		if e := &from.Shape.entries[i]; e.flags&deletedProp == 0 && strings.HasPrefix(e.key, HiddenPrefix) && !o.HasOwn(e.key) {
			o.Define(e.key, from.Slots[i], e.flags)
		}
	}
}

// DefineProperty is Define taking a descriptor. An accessor keeps the half of
// an existing pair that desc does not give.
func (o *Object) DefineProperty(key string, desc PropDesc) {
	var f PropFlags
	if desc.Enumerable {
		f |= Enumerable
	}
	if desc.Configurable {
		f |= Configurable
	}
	i := o.Shape.Lookup(key)
	if desc.IsAccessor() {
		a := &Accessor{Get: desc.Get, Set: desc.Set}
		if i >= 0 && o.Shape.entries[i].flags&AccessorProp != 0 {
			if !desc.HasGet {
				a.Get = o.Slots[i].Acc().Get
			}
			if !desc.HasSet {
				a.Set = o.Slots[i].Acc().Set
			}
		}
		o.Define(key, FromAccessor(a), f|AccessorProp)
		return
	}
	if desc.Writable {
		f |= Writable
	}
	v := desc.Value
	if !desc.HasValue && i >= 0 && o.Shape.entries[i].flags&AccessorProp == 0 {
		v = o.Slots[i]
	}
	o.Define(key, v, f)
}

// Delete removes an own configurable property from o.
func (o *Object) Delete(key string) bool {
	if o == nil {
		return true
	}
	i := o.Shape.Lookup(key)
	if i < 0 {
		return true
	}
	if o.Shape.entries[i].flags&Configurable == 0 {
		return false
	}
	o.remove(i)
	return true
}

func (o *Object) remove(i int) {
	o.Moved()
	o.toDict()
	s := o.Shape
	if s.table != nil {
		delete(s.table.m, s.entries[i].key)
	}
	s.ID = o.Tree.newID()
	if i == len(s.entries)-1 {
		s.entries = s.entries[:i]
		o.Slots[i] = Value{}
		o.Slots = o.Slots[:i]
		return
	}
	s.entries[i].flags = deletedProp
	s.entries[i].key = ""
	o.Slots[i] = Value{}
	s.dead++
	if s.dead > 16 && s.dead > len(s.entries)/2 {
		j := 0
		for k, e := range s.entries {
			if e.flags&deletedProp == 0 {
				s.entries[j], o.Slots[j] = e, o.Slots[k]
				j++
			}
		}
		clear(o.Slots[j:])
		s.entries, o.Slots = s.entries[:j], o.Slots[:j]
		s.dead, s.table = 0, nil
	}
}

// Get looks up property key on o or its prototype chain (data properties only;
// accessor invocation happens in the VM/Isolate).
func (o *Object) Get(key string) (Value, bool) {
	for cur := o; cur != nil; cur = cur.Proto {
		if i := cur.Shape.Lookup(key); i >= 0 {
			if v := cur.Slots[i]; v.Kind() != KindAccessor {
				return v, true
			}
			return Undefined(), true
		}
	}
	return Undefined(), false
}

// Set assigns own property key on o, transitioning its Hidden Class if needed.
// Returns the slot index where the value was stored (-1 if it was not).
func (o *Object) Set(key string, val Value) int {
	if i := o.Shape.Lookup(key); i >= 0 {
		if o.Shape.entries[i].flags&Writable == 0 {
			return -1
		}
		o.Slots[i] = val
		return i
	}
	if o.NoExt {
		return -1
	}
	return o.add(key, val, DefaultFlags)
}

// GetSlot performs an O(1) inline-cached property load after a Shape check.
func (o *Object) GetSlot(slot int) Value { return o.Slots[slot] }

// SetSlot performs an O(1) inline-cached property store after a Shape check.
func (o *Object) SetSlot(slot int, val Value) { o.Slots[slot] = val }

// Keys returns all own enumerable string keys in property order.
func (o *Object) Keys() []string { return o.OwnKeys(false) }

// OwnKeys returns the own string keys in ECMAScript order: array indices
// ascending, then the others as they were added.
func (o *Object) OwnKeys(includeNonEnumerable bool) []string {
	if o == nil {
		return nil
	}
	s := o.Shape
	out := make([]string, 0, len(s.entries))
	for i := range s.entries {
		e := &s.entries[i]
		if e.flags&deletedProp != 0 || (!includeNonEnumerable && e.flags&Enumerable == 0) || IsSymbolKey(e.key) {
			continue
		}
		out = append(out, e.key)
	}
	if s.indexKeys {
		sortIndexKeys(out)
	}
	return out
}

func sortIndexKeys(keys []string) {
	var idx []int
	var rest []string
	for _, k := range keys {
		if n, ok := ParseIndex(k); ok {
			idx = append(idx, n)
		} else {
			rest = append(rest, k)
		}
	}
	sort.Ints(idx)
	for i, n := range idx {
		keys[i] = strconv.Itoa(n)
	}
	copy(keys[len(idx):], rest)
}

// OwnSymbols returns own Symbol keys on o in insertion order. Private names
// use symbol keys too but are never listed.
func (o *Object) OwnSymbols() []*Symbol {
	if o == nil || o.Tree == nil {
		return nil
	}
	var out []*Symbol
	for i := range o.Shape.entries {
		e := &o.Shape.entries[i]
		if e.flags&deletedProp == 0 && IsSymbolKey(e.key) && !kept(e.key) {
			if sym, ok := o.Tree.Symbols[e.key]; ok {
				out = append(out, sym)
			}
		}
	}
	return out
}

// Freeze makes every own property non-configurable and, if frozen, every data
// property non-writable, and the object non-extensible.
func (o *Object) Freeze(frozen bool) {
	o.NoExt = true
	for i := range o.Shape.entries {
		f := o.Shape.entries[i].flags
		if f&deletedProp != 0 || kept(o.Shape.entries[i].key) {
			continue
		}
		f &^= Configurable
		if frozen && f&AccessorProp == 0 {
			f &^= Writable
		}
		o.setFlags(i, f)
	}
}

// Integrity reports whether the object is sealed and frozen.
func (o *Object) Integrity() (sealed, frozen bool) {
	if !o.NoExt {
		return false, false
	}
	sealed, frozen = true, true
	for i := range o.Shape.entries {
		f := o.Shape.entries[i].flags
		if f&deletedProp != 0 || kept(o.Shape.entries[i].key) {
			continue
		}
		if f&Configurable != 0 {
			return false, false
		}
		if f&Writable != 0 {
			frozen = false
		}
	}
	return sealed, frozen
}

// HasIndex reports whether a property's name is an array index.
func (s *Shape) HasIndex() bool {
	if !s.indexKeys {
		return false
	}
	for i := range s.entries {
		if e := &s.entries[i]; e.flags&deletedProp == 0 {
			if _, ok := ParseIndex(e.key); ok {
				return true
			}
		}
	}
	return false
}

// EnumKeys returns the names of the enumerable properties in order, which the
// caller must not modify. It reports false if their order needs sorting or the
// shape belongs to one object.
func (s *Shape) EnumKeys() ([]string, bool) {
	if s.dict || s.indexKeys {
		return nil, false
	}
	if s.enum == nil {
		s.enum = make([]string, 0, len(s.entries))
		for i := range s.entries {
			if e := &s.entries[i]; e.flags&Enumerable != 0 && !IsSymbolKey(e.key) {
				s.enum = append(s.enum, e.key)
			}
		}
	}
	return s.enum, true
}

// EnumNames is EnumKeys as strings of scripts, for loops over many objects of one shape.
func (s *Shape) EnumNames() ([]Value, bool) {
	keys, ok := s.EnumKeys()
	if !ok {
		return nil, false
	}
	if s.enumNames == nil {
		s.enumNames = make([]Value, len(keys))
		for i, k := range keys {
			s.enumNames[i] = FromString(k)
		}
	}
	return s.enumNames, true
}

// HasEnum reports whether some property with a string name is enumerable.
func (s *Shape) HasEnum() bool {
	if k, ok := s.EnumKeys(); ok {
		return len(k) > 0
	}
	for i := range s.entries {
		if e := &s.entries[i]; e.flags&Enumerable != 0 && e.flags&deletedProp == 0 && !IsSymbolKey(e.key) {
			return true
		}
	}
	return false
}

// MayHaveIndex is a quick test: without it, HasIndex is false.
func (s *Shape) MayHaveIndex() bool { return s.indexKeys }

// AllKeys are the keys of all properties, those that scripts don't get to see too.
func (s *Shape) AllKeys() []string {
	l := make([]string, 0, len(s.entries))
	for i := range s.entries {
		if e := &s.entries[i]; e.flags&deletedProp == 0 {
			l = append(l, e.key)
		}
	}
	return l
}
