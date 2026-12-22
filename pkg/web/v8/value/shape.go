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
	Root   *Shape
	nextID uint32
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
	return &ShapeTree{Root: root, nextID: 2}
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

// Object is a V8-style JSObject backed by a Hidden Class (Shape) and flat Slots.
type Object struct {
	Tree  *ShapeTree
	Shape *Shape
	Slots []Value
	Proto *Object
}

// NewObject allocates an empty JSObject with the Isolate's root Shape.
func NewObject(tree *ShapeTree, proto *Object) *Object {
	return &Object{
		Tree:  tree,
		Shape: tree.Root,
		Proto: proto,
	}
}

// Get looks up property key on o or its prototype chain.
func (o *Object) Get(key string) (Value, bool) {
	for cur := o; cur != nil; cur = cur.Proto {
		if idx := cur.Shape.Lookup(key); idx >= 0 && idx < len(cur.Slots) {
			return cur.Slots[idx], true
		}
	}
	return Undefined(), false
}

// Set assigns property key on o, transitioning its Hidden Class if needed.
// Returns the slot index where the value was stored.
func (o *Object) Set(key string, val Value) int {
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
	keys := make([]string, o.Shape.Count)
	for cur := o.Shape; cur != nil && cur.Slot >= 0; cur = cur.Parent {
		keys[cur.Slot] = cur.Key
	}
	return keys
}

// Array is a dense JavaScript array.
type Array struct {
	Elements []Value
	Proto    *Object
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
