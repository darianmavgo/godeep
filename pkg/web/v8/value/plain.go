package value

import "strconv"

// What a shape tells about its objects, so that common operations on them need
// no look at each property.

const maxArgsShape = 8

// indexKey is a number that was a key, and its string.
type indexKey struct {
	n   int
	key string
}

// IndexKey returns n as a key. Scripts look up the same numbers over and over,
// such as those of a bundle's modules, so the last ones are kept.
func (t *ShapeTree) IndexKey(n int) string {
	if t.indexKeys == nil {
		t.indexKeys = new([256]indexKey)
	}
	e := &t.indexKeys[uint(n)%uint(len(t.indexKeys))]
	if e.n != n || e.key == "" {
		*e = indexKey{n, strconv.Itoa(n)}
	}
	return e.key
}

// ArgsShape is the shape of a new arguments object with n arguments: these,
// length, the iterator and callee, which is an accessor in strict code. It is nil
// if there are too many for one that is kept.
func (st *ShapeTree) ArgsShape(n int, strict bool) *Shape {
	if n > maxArgsShape {
		return nil
	}
	kind, callee := 0, HiddenFlags
	if strict {
		kind, callee = 1, AccessorProp
	}
	s := st.args[n][kind]
	if s == nil {
		s = st.Root
		for i := range n {
			s = st.transition(s, strconv.Itoa(i), DefaultFlags)
		}
		s = st.transition(s, "length", HiddenFlags)
		s = st.transition(s, SymIterator.Key, HiddenFlags)
		s = st.transition(s, "callee", callee)
		s.args = n + 1
		st.args[n][kind] = s
	}
	return s
}

// Arguments returns the elements of an arguments object that has the
// properties it was made with. What parameters are aliased to is not in there.
func (o *Object) Arguments() []Value {
	if !o.IsArguments || o.Shape.args == 0 {
		return nil
	}
	return o.Slots[:o.Shape.args-1]
}

// PlainKeys returns the names of o's enumerable properties in order, and the slot
// that each is in, if no script can have a say in that. The caller must not
// modify them.
func (o *Object) PlainKeys() (names []Value, slots []int32, ok bool) {
	s := o.Shape
	if o.Exotic || s.dict {
		return nil, nil, false
	}
	if s.names == nil {
		keys := o.OwnKeys(false)
		s.names, s.slots = make([]Value, len(keys)), make([]int32, len(keys))
		for i, k := range keys {
			at := s.Lookup(k)
			s.names[i], s.slots[i] = FromString(k), int32(at)
			s.getters = s.getters || s.entries[at].flags&AccessorProp != 0
		}
	}
	return s.names, s.slots, true
}

// PlainEntries is PlainKeys for an object that also has the values at hand:
// without getters.
func (o *Object) PlainEntries() (names []Value, slots []int32, ok bool) {
	names, slots, ok = o.PlainKeys()
	return names, slots, ok && !o.Shape.getters
}
