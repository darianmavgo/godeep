package value

import (
	"math"
	"math/big"
)

// mapKey is the hashable identity of a Value under SameValueZero.
type mapKey struct {
	kind Kind
	num  float64
	str  string
	ref  any
}

func keyOf(v Value) mapKey {
	switch v.Kind() {
	case KindBool:
		if v.Bool() {
			return mapKey{kind: KindBool, num: 1}
		}
		return mapKey{kind: KindBool}
	case KindSmi:
		return mapKey{kind: KindNumber, num: float64(v.Int())}
	case KindNumber:
		if math.IsNaN(v.Num()) {
			return mapKey{kind: KindNumber, str: "NaN"}
		}
		return mapKey{kind: KindNumber, num: v.Num() + 0} // -0 and 0 are one key
	case KindString:
		return mapKey{kind: KindString, str: v.Str()}
	case KindBigInt:
		b := v.Big()
		if b == nil {
			b = new(big.Int)
		}
		return mapKey{kind: KindBigInt, str: b.String()}
	case KindSymbol:
		return mapKey{kind: KindSymbol, ref: v.Sym()}
	case KindObject:
		return mapKey{kind: KindObject, ref: v.Obj()}
	case KindArray:
		return mapKey{kind: KindArray, ref: v.Arr()}
	case KindFunction:
		return mapKey{kind: KindFunction, ref: v.Fn()}
	}
	return mapKey{kind: v.Kind()}
}

// JSMapEntry is one key-value pair in an ordered JS Map.
type JSMapEntry struct {
	Key   Value
	Value Value
	dead  bool
}

// JSMap is the backing store of Map and Set: a hash index over a table of
// entries in insertion order. Deleted entries stay as tombstones until the
// table is compacted into a new one; the old one then says where each
// position went, so live iterators keep their place.
type JSMap struct {
	t     *mapTable
	index map[mapKey]int32
}

type mapTable struct {
	entries []JSMapEntry
	next    *mapTable // set when this table was replaced
	remap   []int32   // position here -> position in next; nil if cleared
}

// MapIter walks a JSMap while it changes, as ECMAScript iterators must.
type MapIter struct {
	t   *mapTable
	pos int
}

// Len is the number of live entries.
func (m *JSMap) Len() int { return len(m.index) }

func (m *JSMap) table() *mapTable {
	if m.t == nil {
		m.t = &mapTable{}
	}
	return m.t
}

func (m *JSMap) Get(key Value) (Value, bool) {
	if i, ok := m.index[keyOf(key)]; ok {
		return m.t.entries[i].Value, true
	}
	return Undefined(), false
}

func (m *JSMap) Has(key Value) bool {
	_, ok := m.index[keyOf(key)]
	return ok
}

func (m *JSMap) Set(key, val Value) {
	k := keyOf(key)
	if i, ok := m.index[k]; ok {
		m.t.entries[i].Value = val
		return
	}
	if m.index == nil {
		m.index = make(map[mapKey]int32)
	}
	if key.Kind() == KindNumber && key.Num() == 0 {
		key = Smi(0)
	}
	t := m.table()
	m.index[k] = int32(len(t.entries))
	t.entries = append(t.entries, JSMapEntry{Key: key, Value: val})
}

func (m *JSMap) Delete(key Value) bool {
	k := keyOf(key)
	i, ok := m.index[k]
	if !ok {
		return false
	}
	delete(m.index, k)
	m.t.entries[i] = JSMapEntry{dead: true}
	if n := len(m.t.entries); n > 32 && len(m.index) < n/2 {
		m.compact()
	}
	return true
}

func (m *JSMap) compact() {
	old := m.t
	nt := &mapTable{entries: make([]JSMapEntry, 0, len(m.index)+8)}
	old.remap = make([]int32, len(old.entries)+1)
	for i, e := range old.entries {
		old.remap[i] = int32(len(nt.entries))
		if !e.dead {
			m.index[keyOf(e.Key)] = int32(len(nt.entries))
			nt.entries = append(nt.entries, e)
		}
	}
	old.remap[len(old.entries)] = int32(len(nt.entries))
	old.entries, old.next = nil, nt
	m.t = nt
}

func (m *JSMap) Clear() {
	old := m.table()
	m.t, m.index = &mapTable{}, nil
	old.entries, old.next = nil, m.t
}

// Iter starts a live iteration.
func (m *JSMap) Iter() *MapIter { return &MapIter{t: m.table()} }

// Next returns the next live entry.
func (it *MapIter) Next() (k, v Value, ok bool) {
	for it.t != nil && it.t.next != nil {
		if it.t.remap == nil {
			it.pos = 0
		} else {
			it.pos = int(it.t.remap[it.pos])
		}
		it.t = it.t.next
	}
	if it.t == nil {
		return
	}
	for it.pos < len(it.t.entries) {
		e := &it.t.entries[it.pos]
		it.pos++
		if !e.dead {
			return e.Key, e.Value, true
		}
	}
	it.t = nil // an iterator that ended stays ended
	return
}

// Entries returns a copy of the live entries in order.
func (m *JSMap) Entries() []JSMapEntry {
	out := make([]JSMapEntry, 0, len(m.index))
	if m.t != nil {
		for _, e := range m.t.entries {
			if !e.dead {
				out = append(out, e)
			}
		}
	}
	return out
}

// SameValueZero implements ECMAScript SameValueZero equality (used by Map/Set).
func SameValueZero(a, b Value) bool {
	if a.IsNumeric() && b.IsNumeric() {
		af, bf := a.ToNumber(), b.ToNumber()
		return af == bf || (af != af && bf != bf)
	}
	return StrictEqual(a, b)
}

// SameValue implements ECMAScript SameValue (Object.is).
func SameValue(a, b Value) bool {
	if a.IsNumeric() && b.IsNumeric() {
		af, bf := a.ToNumber(), b.ToNumber()
		if af == 0 && bf == 0 {
			return math.Signbit(af) == math.Signbit(bf)
		}
		return af == bf || (af != af && bf != bf)
	}
	return StrictEqual(a, b)
}

// Passed is how many of the entries that there are now the iterator has left behind.
func (it *MapIter) Passed() (n int) {
	if it.t == nil {
		return 0
	}
	for i := range it.t.entries[:min(it.pos, len(it.t.entries))] {
		if !it.t.entries[i].dead {
			n++
		}
	}
	return n
}
