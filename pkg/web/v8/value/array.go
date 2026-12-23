package value

import "strconv"

// Array is a JavaScript array. Elements holds the dense part; positions with
// no property hold KindHole. When Elements is shorter than the array's
// length, the rest are holes and Extra is the length.
//
// An array that is very sparse, or has an element with unusual attributes, is
// in slow mode: Elements is empty and the elements are properties of Props
// under their decimal keys.
type Array struct {
	head     head
	Elements []Value
	Extra    int     // logical length when larger than len(Elements)
	front    []Value // free space in front of Elements, see Unshift
	Tree     *ShapeTree
	Proto    *Object
	Props    *Object // lazy: named own properties; in slow mode also the elements
	Slow     bool
	Frozen   bool
	Sealed   bool
	NoExt    bool
	LenRO    bool // length is not writable
	weak     *weakTable
}

const maxGap = 1 << 16

// Hole is the marker for a missing element. It never leaves an Array.
func Hole() Value { return Value{bits: tag(KindHole)} }

// NewArray creates a dense JSArray owning elems.
func NewArray(elems []Value, proto *Object) *Array {
	a := &Array{Elements: elems, Proto: proto}
	if proto != nil {
		a.Tree = proto.Tree
	}
	return a
}

// NewArrayLen creates an array of n holes.
func NewArrayLen(n int, proto *Object) *Array {
	a := NewArray(nil, proto)
	a.Extra = n
	return a
}

// Unshift puts l in front of Elements, leaving room so that a script that does
// so in a loop does not copy the array each time. The array must be plain.
func (a *Array) Unshift(l []Value) {
	f, n := len(a.front), len(a.Elements)
	if f < len(l) || n == 0 || f+n > cap(a.front) || &a.front[:f+1][f] != &a.Elements[0] {
		f = len(l) + 4
		if a.front != nil {
			f += n / 2
		}
		b := make([]Value, f+n, f+n+4)
		copy(b[f:], a.Elements)
		a.front = b[:f]
	}
	a.Elements = a.front[f-len(l) : f+n]
	copy(a.Elements, l)
	a.front = a.front[:f-len(l)]
}

// Len is the array's length property.
func (a *Array) Len() int {
	if a.Extra > len(a.Elements) {
		return a.Extra
	}
	return len(a.Elements)
}

// Plain reports whether a has only ordinary elements that may be read and
// written directly in Elements, apart from holes.
func (a *Array) Plain() bool { return !a.Slow && !a.Frozen && !a.Sealed && !a.NoExt && !a.LenRO }

// Dense reports whether a is plain and has no holes at all.
func (a *Array) Dense() bool {
	if !a.Plain() || a.Extra > len(a.Elements) {
		return false
	}
	for i := range a.Elements {
		if a.Elements[i].Kind() == KindHole {
			return false
		}
	}
	a.Extra = 0 // callers go on to change Elements directly
	return true
}

// Own returns the array's property object, creating it if needed.
func (a *Array) Own() *Object {
	if a.Props == nil {
		a.Props = &Object{Tree: a.Tree, Shape: a.Tree.Root, Proto: a.Proto, ArrOwner: a, Exotic: true}
	}
	return a.Props
}

// SetProto changes the array's prototype.
func (a *Array) SetProto(p *Object) {
	a.Proto = p
	if a.Props != nil {
		a.Props.Proto = p
	}
}

// GetOwn returns own data element i and whether it exists. An accessor
// element is returned as its KindAccessor value.
func (a *Array) GetOwn(i int) (Value, bool) {
	if i >= 0 && i < len(a.Elements) {
		v := a.Elements[i]
		return v, v.Kind() != KindHole
	}
	if a.Slow && i >= 0 {
		if s := a.Props.Shape.Lookup(strconv.Itoa(i)); s >= 0 {
			return a.Props.Slots[s], true
		}
	}
	return Value{}, false
}

// GetIndex reads own data element i, or Undefined if there is none.
func (a *Array) GetIndex(i int) Value {
	if v, ok := a.GetOwn(i); ok && v.Kind() != KindAccessor {
		return v
	}
	return Undefined()
}

// SetIndex writes element i, growing the array if needed. The caller has
// checked that the array may be written.
func (a *Array) SetIndex(i int, v Value) {
	n := len(a.Elements)
	switch {
	case i < 0:
	case a.Slow:
		a.Props.Set(strconv.Itoa(i), v)
		if i >= a.Extra {
			a.Extra = i + 1
		}
	case i < n:
		a.Elements[i] = v
	case i == n:
		a.Elements = append(a.Elements, v)
	case i-n > maxGap && i > 4*n && a.Tree != nil:
		a.MakeSlow()
		a.SetIndex(i, v)
	case i >= sparseFrom && i-n > maxGap && i >= cap(a.Elements) && a.Tree != nil && a.used() < i/16:
		a.MakeSlow()
		a.SetIndex(i, v)
	default:
		a.grow(i)
		a.Elements = append(a.Elements, v)
	}
}

// sparseFrom is the length from which an array that is mostly holes gives up
// its element storage.
const sparseFrom = 1 << 16

// used counts the elements that are not holes.
func (a *Array) used() int {
	n := 0
	for i := range a.Elements {
		if a.Elements[i].Kind() != KindHole {
			n++
		}
	}
	return n
}

func (a *Array) grow(n int) {
	for len(a.Elements) < n {
		a.Elements = append(a.Elements, Hole())
	}
}

// MakeSlow moves the elements into Props.
func (a *Array) MakeSlow() {
	if a.Slow {
		return
	}
	p := a.Own()
	n := a.Len()
	f := DefaultFlags
	if a.Frozen {
		f = Enumerable
	} else if a.Sealed {
		f = Enumerable | Writable
	}
	for i, v := range a.Elements {
		if v.Kind() != KindHole {
			p.Define(strconv.Itoa(i), v, f)
		}
	}
	p.NoExt = p.NoExt || a.NoExt
	a.Elements, a.Extra, a.Slow = nil, n, true
}

// SetLen sets the length, removing elements past it. In slow mode it stops at
// an element that cannot be deleted and reports false.
func (a *Array) SetLen(n int) bool {
	if a.Slow {
		if n < a.Extra {
			keys := a.Props.OwnKeys(true)
			for i := len(keys) - 1; i >= 0; i-- {
				if k, ok := ParseIndex(keys[i]); ok && k >= n {
					if !a.Props.Delete(keys[i]) {
						a.Extra = k + 1
						return false
					}
				}
			}
		}
		a.Extra = n
		return true
	}
	if n < len(a.Elements) {
		clear(a.Elements[n:])
		a.Elements = a.Elements[:n]
		a.Extra = 0
	} else if n > len(a.Elements) {
		a.Extra = n
	} else {
		a.Extra = 0
	}
	return true
}

// DeleteIndex removes element i and reports whether that was allowed.
func (a *Array) DeleteIndex(i int) bool {
	if a.Slow {
		return a.Props.Delete(strconv.Itoa(i))
	}
	if i < len(a.Elements) && a.Elements[i].Kind() != KindHole {
		if a.Sealed || a.Frozen {
			return false
		}
		a.Elements[i] = Hole()
	}
	return true
}

// Snapshot returns the elements as values, with Undefined for holes. The
// prototype is not consulted and accessors read as Undefined.
func (a *Array) Snapshot() []Value {
	n := a.Len()
	if a.Slow && n > 1<<24 {
		n = 1 << 24
	}
	out := make([]Value, n)
	if a.Slow {
		for _, k := range a.Props.OwnKeys(true) {
			if i, ok := ParseIndex(k); ok && i < n {
				out[i] = a.GetIndex(i)
			}
		}
		return out
	}
	for i, v := range a.Elements {
		if v.Kind() != KindHole {
			out[i] = v
		}
	}
	return out
}

// Freeze implements Object.freeze and Object.seal for the array.
func (a *Array) Freeze(frozen bool) {
	a.NoExt = true
	a.Sealed = true
	if frozen {
		a.Frozen, a.LenRO = true, true
	}
	if a.Props != nil {
		a.Props.Freeze(frozen)
	}
}

// Integrity reports whether the array is sealed and frozen.
func (a *Array) Integrity() (sealed, frozen bool) {
	if !a.NoExt {
		return false, false
	}
	sealed, frozen = true, true
	if a.Props != nil {
		a.Props.NoExt = true
		sealed, frozen = a.Props.Integrity()
	}
	if !a.Slow {
		has := false
		for i := range a.Elements {
			if a.Elements[i].Kind() != KindHole {
				has = true
				break
			}
		}
		if has {
			sealed, frozen = sealed && a.Sealed, frozen && a.Frozen
		}
	}
	return sealed, frozen && a.LenRO
}
