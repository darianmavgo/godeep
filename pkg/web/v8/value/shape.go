package value

// Shape is a V8-style Hidden Class (Map) describing the property layout of a
// JavaScript Object. Objects sharing the same Shape store properties at
// identical integer offsets in their flat Slots slice, enabling O(1) inline
// cache (IC) loads/stores and speculative CheckMaps guards in Maglev/Turboshaft.
type Shape struct {
	ID          uint32
	Parent      *Shape
	Key         string
	Slot        int
	Count       int
	Transitions map[string]*Shape
	Descriptors map[string]int
}

// ShapeTree owns the hidden-class transition graph for one Isolate.
type ShapeTree struct {
	Root    *Shape
	nextID  uint32
	Symbols map[string]*Symbol // Symbol.Key -> *Symbol
}

// NewShapeTree creates an isolated Hidden Class tree.
func NewShapeTree() *ShapeTree {
	root := &Shape{
		ID:          1,
		Slot:        -1,
		Count:       0,
		Transitions: make(map[string]*Shape),
		Descriptors: make(map[string]int),
	}
	return &ShapeTree{Root: root, nextID: 2, Symbols: make(map[string]*Symbol)}
}

// Transition returns (or creates) the child Shape adding property key.
func (st *ShapeTree) Transition(parent *Shape, key string) *Shape {
	if child, ok := parent.Transitions[key]; ok {
		return child
	}
	desc := make(map[string]int, len(parent.Descriptors)+1)
	for k, v := range parent.Descriptors {
		desc[k] = v
	}
	slot := parent.Count
	desc[key] = slot
	child := &Shape{
		ID:          st.nextID,
		Parent:      parent,
		Key:         key,
		Slot:        slot,
		Count:       parent.Count + 1,
		Transitions: make(map[string]*Shape),
		Descriptors: desc,
	}
	st.nextID++
	parent.Transitions[key] = child
	return child
}

// Lookup returns the slot index for key in s, or -1 if absent.
func (s *Shape) Lookup(key string) int {
	if s == nil {
		return -1
	}
	if idx, ok := s.Descriptors[key]; ok {
		return idx
	}
	return -1
}

// PropDesc represents an ECMAScript Property Descriptor (data or accessor).
type PropDesc struct {
	HasValue     bool
	Value        Value
	HasGet       bool
	Get          Value
	HasSet       bool
	Set          Value
	Writable     bool
	Enumerable   bool
	Configurable bool
}

// IsAccessor reports whether this descriptor defines a getter or setter.
func (d *PropDesc) IsAccessor() bool {
	return d != nil && (d.HasGet || d.HasSet)
}

// JSMapEntry is one key-value pair in an ordered JS Map.
type JSMapEntry struct {
	Key   Value
	Value Value
}

// JSMap is the internal backing store for an ECMAScript Map.
type JSMap struct {
	Entries []JSMapEntry
}

// SameValueZero implements ECMAScript SameValueZero equality (used by Map/Set).
func SameValueZero(a, b Value) bool {
	if a.IsNumeric() && b.IsNumeric() {
		af, bf := a.ToNumber(), b.ToNumber()
		if af != af && bf != bf { // NaN === NaN under SameValueZero
			return true
		}
		return af == bf
	}
	return StrictEqual(a, b)
}

func (m *JSMap) find(key Value) int {
	for i, e := range m.Entries {
		if SameValueZero(e.Key, key) {
			return i
		}
	}
	return -1
}

func (m *JSMap) Get(key Value) (Value, bool) {
	if idx := m.find(key); idx >= 0 {
		return m.Entries[idx].Value, true
	}
	return Undefined(), false
}

func (m *JSMap) Set(key, val Value) {
	if idx := m.find(key); idx >= 0 {
		m.Entries[idx].Value = val
		return
	}
	m.Entries = append(m.Entries, JSMapEntry{Key: key, Value: val})
}

func (m *JSMap) Has(key Value) bool {
	return m.find(key) >= 0
}

func (m *JSMap) Delete(key Value) bool {
	idx := m.find(key)
	if idx < 0 {
		return false
	}
	m.Entries = append(m.Entries[:idx], m.Entries[idx+1:]...)
	return true
}

func (m *JSMap) Clear() {
	m.Entries = m.Entries[:0]
}

// JSSet is the internal backing store for an ECMAScript Set.
type JSSet struct {
	Items []Value
}

func (s *JSSet) find(val Value) int {
	for i, v := range s.Items {
		if SameValueZero(v, val) {
			return i
		}
	}
	return -1
}

func (s *JSSet) Add(val Value) {
	if s.find(val) >= 0 {
		return
	}
	s.Items = append(s.Items, val)
}

func (s *JSSet) Has(val Value) bool {
	return s.find(val) >= 0
}

func (s *JSSet) Delete(val Value) bool {
	idx := s.find(val)
	if idx < 0 {
		return false
	}
	s.Items = append(s.Items[:idx], s.Items[idx+1:]...)
	return true
}

func (s *JSSet) Clear() {
	s.Items = s.Items[:0]
}

// Object is a V8-style JSObject backed by a Hidden Class (Shape) and flat Slots.
type Object struct {
	Tree         *ShapeTree
	Shape        *Shape
	Slots        []Value
	Proto        *Object
	Descs        map[string]*PropDesc // lazy: non-default descriptors & accessors
	Deleted      map[string]bool      // lazy: tombstones for deleted shape slots
	HasAccessors bool                 // true if any own property is an accessor
	MapData         *JSMap         // non-nil for Map instances
	SetData         *JSSet         // non-nil for Set instances
	WeakMapData     *JSWeakMap     // non-nil for WeakMap instances
	WeakSetData     *JSWeakSet     // non-nil for WeakSet instances
	ProxyData       *JSProxy       // non-nil for Proxy instances
	RegExpData      *JSRegExp      // non-nil for RegExp instances
	PromiseData     *JSPromise     // non-nil for Promise instances
	ArrayBufferData *JSArrayBuffer // non-nil for ArrayBuffer instances
	TypedArrayData  *JSTypedArray  // non-nil for TypedArray instances
	DataViewData    *JSDataView    // non-nil for DataView instances
	DateData        *JSDate        // non-nil for Date instances
	IsError         bool           // true for Error / TypeError / etc. instances
	Frozen          bool
	Sealed          bool
}

// NewObject allocates an empty JSObject with the Isolate's root Shape.
func NewObject(tree *ShapeTree, proto *Object) *Object {
	return &Object{
		Tree:  tree,
		Shape: tree.Root,
		Proto: proto,
	}
}

// HasOwn reports whether o has an own property named key.
func (o *Object) HasOwn(key string) bool {
	if o == nil {
		return false
	}
	if o.Deleted != nil && o.Deleted[key] {
		return false
	}
	if o.Descs != nil {
		if _, ok := o.Descs[key]; ok {
			return true
		}
	}
	idx := o.Shape.Lookup(key)
	return idx >= 0 && idx < len(o.Slots)
}

// LookupDescriptor walks o and its prototype chain to find a PropDesc for key.
func (o *Object) LookupDescriptor(key string) (*Object, *PropDesc) {
	for cur := o; cur != nil; cur = cur.Proto {
		if cur.Deleted != nil && cur.Deleted[key] {
			continue
		}
		if cur.Descs != nil {
			if d, ok := cur.Descs[key]; ok {
				return cur, d
			}
		}
		if idx := cur.Shape.Lookup(key); idx >= 0 && idx < len(cur.Slots) {
			return cur, &PropDesc{
				HasValue:     true,
				Value:        cur.Slots[idx],
				Writable:     true,
				Enumerable:   true,
				Configurable: true,
			}
		}
	}
	return nil, nil
}

// GetOwnDescriptor returns the own property descriptor for key, or nil if absent.
func (o *Object) GetOwnDescriptor(key string) *PropDesc {
	if o == nil || (o.Deleted != nil && o.Deleted[key]) {
		return nil
	}
	if o.Descs != nil {
		if d, ok := o.Descs[key]; ok {
			cp := *d
			if cp.HasValue {
				if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
					cp.Value = o.Slots[idx]
				}
			}
			return &cp
		}
	}
	if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
		return &PropDesc{
			HasValue:     true,
			Value:        o.Slots[idx],
			Writable:     true,
			Enumerable:   true,
			Configurable: true,
		}
	}
	return nil
}

// DefineProperty implements Object.defineProperty semantics on o.
func (o *Object) DefineProperty(key string, desc PropDesc) {
	if o.Deleted != nil {
		delete(o.Deleted, key)
	}
	if desc.IsAccessor() {
		o.HasAccessors = true
		if o.Descs == nil {
			o.Descs = make(map[string]*PropDesc)
		}
		d := desc
		o.Descs[key] = &d
		return
	}
	// Data property
	val := desc.Value
	if !desc.HasValue {
		if existing := o.GetOwnDescriptor(key); existing != nil && existing.HasValue {
			val = existing.Value
		} else {
			val = Undefined()
		}
		desc.HasValue = true
		desc.Value = val
	}
	// Store value in shape slot if not default-only or always keep slot in sync
	if idx := o.Shape.Lookup(key); idx >= 0 {
		if idx < len(o.Slots) {
			o.Slots[idx] = val
		}
	} else {
		o.Shape = o.Tree.Transition(o.Shape, key)
		o.Slots = append(o.Slots, val)
	}
	if !desc.Writable || !desc.Enumerable || !desc.Configurable || (o.Descs != nil && o.Descs[key] != nil) {
		if o.Descs == nil {
			o.Descs = make(map[string]*PropDesc)
		}
		d := desc
		o.Descs[key] = &d
	}
}

// Delete removes an own configurable property from o.
func (o *Object) Delete(key string) bool {
	if o == nil || !o.HasOwn(key) {
		return true
	}
	if o.Descs != nil {
		if d, ok := o.Descs[key]; ok {
			if !d.Configurable {
				return false
			}
			delete(o.Descs, key)
		}
	}
	if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
		o.Slots[idx] = Undefined()
		if o.Deleted == nil {
			o.Deleted = make(map[string]bool)
		}
		o.Deleted[key] = true
	}
	return true
}

// Get looks up property key on o or its prototype chain (data properties only;
// accessor invocation happens in the VM/Isolate).
func (o *Object) Get(key string) (Value, bool) {
	for cur := o; cur != nil; cur = cur.Proto {
		if cur.Deleted != nil && cur.Deleted[key] {
			continue
		}
		if cur.Descs != nil {
			if d, ok := cur.Descs[key]; ok {
				if d.HasValue {
					if idx := cur.Shape.Lookup(key); idx >= 0 && idx < len(cur.Slots) {
						return cur.Slots[idx], true
					}
					return d.Value, true
				}
				return Undefined(), true
			}
		}
		if idx := cur.Shape.Lookup(key); idx >= 0 && idx < len(cur.Slots) {
			return cur.Slots[idx], true
		}
	}
	return Undefined(), false
}

// Set assigns property key on o, transitioning its Hidden Class if needed.
// Returns the slot index where the value was stored (-1 if non-writable).
func (o *Object) Set(key string, val Value) int {
	if o.Deleted != nil {
		delete(o.Deleted, key)
	}
	if o.Descs != nil {
		if d, ok := o.Descs[key]; ok {
			if d.HasValue && !d.Writable {
				return -1
			}
			if d.HasValue {
				d.Value = val
			}
		}
	}
	if idx := o.Shape.Lookup(key); idx >= 0 {
		if idx < len(o.Slots) {
			o.Slots[idx] = val
		}
		return idx
	}
	o.Shape = o.Tree.Transition(o.Shape, key)
	o.Slots = append(o.Slots, val)
	return o.Shape.Slot
}

// GetSlot performs an O(1) inline-cached property load after a Shape check.
func (o *Object) GetSlot(slot int) Value {
	return o.Slots[slot]
}

// SetSlot performs an O(1) inline-cached property store after a Shape check.
func (o *Object) SetSlot(slot int, val Value) {
	o.Slots[slot] = val
}

// Keys returns all own enumerable property keys in insertion order.
func (o *Object) Keys() []string {
	return o.OwnKeys(false)
}

// OwnKeys returns own property keys in insertion order. If includeNonEnumerable
// is true, non-enumerable own properties (like Object.getOwnPropertyNames) are included.
func (o *Object) OwnKeys(includeNonEnumerable bool) []string {
	if o == nil {
		return nil
	}
	shapeKeys := make([]string, o.Shape.Count)
	for cur := o.Shape; cur != nil && cur.Slot >= 0; cur = cur.Parent {
		shapeKeys[cur.Slot] = cur.Key
	}
	seen := make(map[string]bool, len(shapeKeys))
	out := make([]string, 0, len(shapeKeys))
	for _, k := range shapeKeys {
		if IsSymbolKey(k) || (o.Deleted != nil && o.Deleted[k]) {
			continue
		}
		seen[k] = true
		if !includeNonEnumerable && o.Descs != nil {
			if d, ok := o.Descs[k]; ok && !d.Enumerable {
				continue
			}
		}
		out = append(out, k)
	}
	// Include any accessor-only properties not in Shape
	if o.Descs != nil {
		for k, d := range o.Descs {
			if IsSymbolKey(k) || seen[k] || (o.Deleted != nil && o.Deleted[k]) {
				continue
			}
			if !includeNonEnumerable && !d.Enumerable {
				continue
			}
			out = append(out, k)
		}
	}
	return out
}

// OwnSymbols returns own Symbol keys on o in insertion order.
func (o *Object) OwnSymbols() []*Symbol {
	if o == nil || o.Tree == nil {
		return nil
	}
	shapeKeys := make([]string, o.Shape.Count)
	for cur := o.Shape; cur != nil && cur.Slot >= 0; cur = cur.Parent {
		shapeKeys[cur.Slot] = cur.Key
	}
	seen := make(map[string]bool)
	var out []*Symbol
	for _, k := range shapeKeys {
		if !IsSymbolKey(k) || (o.Deleted != nil && o.Deleted[k]) {
			continue
		}
		seen[k] = true
		if sym, ok := o.Tree.Symbols[k]; ok {
			out = append(out, sym)
		}
	}
	if o.Descs != nil {
		for k := range o.Descs {
			if !IsSymbolKey(k) || seen[k] || (o.Deleted != nil && o.Deleted[k]) {
				continue
			}
			if sym, ok := o.Tree.Symbols[k]; ok {
				out = append(out, sym)
			}
		}
	}
	return out
}

// Array is a dense JavaScript array.
type Array struct {
	Elements []Value
	Proto    *Object
	Props    *Object // lazy: extra own properties (e.g. RegExp match .index/.input)
	Frozen   bool
	Sealed   bool
}

// NewArray creates a dense JSArray.
func NewArray(elems []Value, proto *Object) *Array {
	return &Array{Elements: elems, Proto: proto}
}

// GetIndex reads element i or Undefined if out of bounds.
func (a *Array) GetIndex(i int) Value {
	if i < 0 || i >= len(a.Elements) {
		return Undefined()
	}
	return a.Elements[i]
}

// SetIndex writes element i, growing the backing store if needed.
func (a *Array) SetIndex(i int, v Value) {
	if i < 0 {
		return
	}
	if i >= len(a.Elements) {
		grow := make([]Value, i+1)
		copy(grow, a.Elements)
		a.Elements = grow
	}
	a.Elements[i] = v
}
