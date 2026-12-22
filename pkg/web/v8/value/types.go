package value

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// SymbolKeyPrefix marks internal property keys representing ECMAScript Symbols.
// Regular string enumeration (Object.keys, Object.getOwnPropertyNames, for..in)
// skips keys with this prefix; Object.getOwnPropertySymbols and Reflect.ownKeys
// surface them as KindSymbol values.
const SymbolKeyPrefix = "\x00sym:"

// IsSymbolKey reports whether an internal object property key represents a Symbol.
func IsSymbolKey(k string) bool {
	return strings.HasPrefix(k, SymbolKeyPrefix)
}

// Symbol is an ECMAScript Symbol value.
type Symbol struct {
	ID   uint64
	Desc string
	Key  string // unique internal key: SymbolKeyPrefix + ID
}

// PropKey converts a Value to its internal property-key string (Symbol key for
// Symbols, ToString for all other values).
func PropKey(v Value) string {
	if v.Kind == KindSymbol && v.Sym != nil {
		return v.Sym.Key
	}
	return v.ToString()
}

// WeakKey extracts an identity pointer key for WeakMap / WeakSet.
func WeakKey(v Value) (any, bool) {
	switch v.Kind {
	case KindObject:
		if v.Obj != nil {
			return v.Obj, true
		}
	case KindArray:
		if v.Arr != nil {
			return v.Arr, true
		}
	case KindFunction:
		if v.Fn != nil {
			return v.Fn, true
		}
	case KindNative:
		if v.Nat != nil {
			return fmt.Sprintf("nat:%p", v.Nat), true
		}
	}
	return nil, false
}

// JSWeakMap is the internal backing store for an ECMAScript WeakMap.
type JSWeakMap struct {
	Entries map[any]Value
}

func NewJSWeakMap() *JSWeakMap {
	return &JSWeakMap{Entries: make(map[any]Value)}
}

func (m *JSWeakMap) Get(k Value) (Value, bool) {
	id, ok := WeakKey(k)
	if !ok {
		return Undefined(), false
	}
	v, exists := m.Entries[id]
	return v, exists
}

func (m *JSWeakMap) Set(k, v Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	m.Entries[id] = v
	return true
}

func (m *JSWeakMap) Has(k Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	_, exists := m.Entries[id]
	return exists
}

func (m *JSWeakMap) Delete(k Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	_, exists := m.Entries[id]
	delete(m.Entries, id)
	return exists
}

// JSWeakSet is the internal backing store for an ECMAScript WeakSet.
type JSWeakSet struct {
	Items map[any]bool
}

func NewJSWeakSet() *JSWeakSet {
	return &JSWeakSet{Items: make(map[any]bool)}
}

func (s *JSWeakSet) Add(k Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	s.Items[id] = true
	return true
}

func (s *JSWeakSet) Has(k Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	return s.Items[id]
}

func (s *JSWeakSet) Delete(k Value) bool {
	id, ok := WeakKey(k)
	if !ok {
		return false
	}
	exists := s.Items[id]
	delete(s.Items, id)
	return exists
}

// JSProxy is the internal backing store for an ECMAScript Proxy.
type JSProxy struct {
	Target  Value
	Handler *Object
	Revoked bool
}

// JSRegExp is the internal backing store for an ECMAScript RegExp.
type JSRegExp struct {
	Pattern    string
	Flags      string
	Global     bool
	IgnoreCase bool
	Multiline  bool
	DotAll     bool
	Unicode    bool
	Sticky     bool
	LastIndex    int
	Re           *regexp.Regexp
	FindIndex    func(s string) []int
	FindAllIndex func(s string) [][]int
	CompileErr   string
}

// PromiseState tracks the settlement state of a Promise.
type PromiseState uint8

const (
	PromisePending PromiseState = iota
	PromiseFulfilled
	PromiseRejected
)

// PromiseReaction is one .then/.catch/.finally continuation attached to a Promise.
type PromiseReaction struct {
	OnFulfilled Value
	OnRejected  Value
	Resolve     func(Value)
	Reject      func(Value)
}

// JSPromise is the internal backing store for an ECMAScript Promise.
type JSPromise struct {
	State     PromiseState
	Result    Value
	Reactions []PromiseReaction
	Handled   bool
}

// JSArrayBuffer is the internal backing store for an ECMAScript ArrayBuffer.
type JSArrayBuffer struct {
	Data []byte
}

// JSTypedArray is the internal backing store for ECMAScript TypedArray views.
type JSTypedArray struct {
	Kind            string // "Uint8Array", "Uint8ClampedArray", "Int8Array", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array"
	Buffer          *JSArrayBuffer
	BufferObj       *Object
	ByteOffset      int
	Length          int
	BytesPerElement int
}

// GetElement reads element i of the TypedArray, or Undefined if out of bounds.
func (ta *JSTypedArray) GetElement(i int) Value {
	if ta == nil || ta.Buffer == nil || i < 0 || i >= ta.Length {
		return Undefined()
	}
	off := ta.ByteOffset + i*ta.BytesPerElement
	if off < 0 || off+ta.BytesPerElement > len(ta.Buffer.Data) {
		return Undefined()
	}
	b := ta.Buffer.Data[off : off+ta.BytesPerElement]
	switch ta.Kind {
	case "Uint8Array", "Uint8ClampedArray":
		return Smi(int32(b[0]))
	case "Int8Array":
		return Smi(int32(int8(b[0])))
	case "Uint16Array":
		return Smi(int32(binary.LittleEndian.Uint16(b)))
	case "Int16Array":
		return Smi(int32(int16(binary.LittleEndian.Uint16(b))))
	case "Int32Array":
		return Smi(int32(binary.LittleEndian.Uint32(b)))
	case "Uint32Array":
		return FromInt64(int64(binary.LittleEndian.Uint32(b)))
	case "Float32Array":
		return FromNumber(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))))
	case "Float64Array":
		return FromNumber(math.Float64frombits(binary.LittleEndian.Uint64(b)))
	default:
		return Undefined()
	}
}

// SetElement writes element i of the TypedArray.
func (ta *JSTypedArray) SetElement(i int, v Value) {
	if ta == nil || ta.Buffer == nil || i < 0 || i >= ta.Length {
		return
	}
	off := ta.ByteOffset + i*ta.BytesPerElement
	if off < 0 || off+ta.BytesPerElement > len(ta.Buffer.Data) {
		return
	}
	b := ta.Buffer.Data[off : off+ta.BytesPerElement]
	switch ta.Kind {
	case "Uint8Array":
		b[0] = byte(v.ToUint32())
	case "Uint8ClampedArray":
		f := v.ToNumber()
		if math.IsNaN(f) || f <= 0 {
			b[0] = 0
		} else if f >= 255 {
			b[0] = 255
		} else {
			b[0] = byte(math.RoundToEven(f))
		}
	case "Int8Array":
		b[0] = byte(int8(v.ToInt32()))
	case "Uint16Array":
		binary.LittleEndian.PutUint16(b, uint16(v.ToUint32()))
	case "Int16Array":
		binary.LittleEndian.PutUint16(b, uint16(int16(v.ToInt32())))
	case "Int32Array":
		binary.LittleEndian.PutUint32(b, uint32(v.ToInt32()))
	case "Uint32Array":
		binary.LittleEndian.PutUint32(b, v.ToUint32())
	case "Float32Array":
		binary.LittleEndian.PutUint32(b, math.Float32bits(float32(v.ToNumber())))
	case "Float64Array":
		binary.LittleEndian.PutUint64(b, math.Float64bits(v.ToNumber()))
	}
}

// JSDataView is the internal backing store for an ECMAScript DataView.
type JSDataView struct {
	Buffer     *JSArrayBuffer
	BufferObj  *Object
	ByteOffset int
	ByteLength int
}

// JSDate is the internal backing store for an ECMAScript Date.
type JSDate struct {
	Ms float64 // Unix milliseconds; NaN for Invalid Date
}

// FormatSymbol formats a Symbol for String(sym) / Symbol.prototype.toString().
func (s *Symbol) String() string {
	if s == nil {
		return "Symbol()"
	}
	return fmt.Sprintf("Symbol(%s)", s.Desc)
}
