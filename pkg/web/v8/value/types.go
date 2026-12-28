package value

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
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
	head       head
	ID         uint64
	Desc       string
	NoDesc     bool   // Symbol() has description undefined
	Brand      string // for a private method: what its receiver must be
	Registered bool   // made by Symbol.for
	Key        string // unique internal key: SymbolKeyPrefix + ID
	weak       *weakTable
	Loose      bool // see LoosePrivate
}

// PropKey converts a Value to its internal property-key string (Symbol key for
// Symbols, ToString for all other values).
func PropKey(v Value) string {
	if v.Kind() == KindSymbol && v.Sym() != nil {
		return v.Sym().Key
	}
	return v.ToString()
}

// JSProxy is the internal backing store for an ECMAScript Proxy.
type JSProxy struct {
	Target         Value
	Handler        Value
	Revoked        bool
	Callable, Ctor bool
	Masked         bool // passes for undefined in typeof, == and conditions: document.all
	Host           bool // made by a host script: tools take it for a plain object
	// Far, if set, does what is done to the object instead: it stands for one
	// of another Isolate (ignition.Far).
	Far any
}

// JSRegExp is the internal backing store for an ECMAScript RegExp. LastIndex
// lives in slot 0 of the object.
type JSRegExp struct {
	Pattern string
	Flags   string
	Prog    any // *regexp.Prog
}

// PromiseState tracks the settlement state of a Promise.
type PromiseState uint8

const (
	PromisePending PromiseState = iota
	PromiseFulfilled
	PromiseRejected
)

// PromiseReaction runs, as a microtask, when its promise settles.
type PromiseReaction func(ctx context.Context, state PromiseState, result Value)

// JSPromise is the internal backing store for an ECMAScript Promise.
type JSPromise struct {
	// Waiter says who waits for the promise, for stack traces.
	Waiter    any
	State     PromiseState
	Result    Value
	Reactions []PromiseReaction
	Handled   bool
	Told      bool    // the host knows that it was rejected and not handled
	Self      *Object // the promise
}

// JSArrayBuffer is the internal backing store for an ECMAScript ArrayBuffer or SharedArrayBuffer.
type JSArrayBuffer struct {
	Detached      bool
	Immutable     bool
	Data          []byte
	Shared        bool
	Growable      bool
	MaxByteLength int
	Resize        func(n int) error // of one that a WebAssembly memory has, which can't be detached
	Block         *Block            // the memory of a shared one that others are a view of too
	number        int64
	mu            sync.Mutex        // held while a shared buffer's bytes are read or written
}

// Number tells the buffer apart from others for the console. last is the last one given.
func (b *JSArrayBuffer) Number(last *atomic.Int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.number == 0 {
		b.number = last.Add(1)
	}
	return b.number
}

// Block is a shared WebAssembly memory, which each thread has buffers of its own for.
type Block struct {
	mu sync.Mutex
	// Load and Swap are atomic to WebAssembly. They are for the size bytes at an
	// address. Swap changes them if they are old, and returns what they were.
	Load func(at, size int) uint64
	Swap func(at, size int, old, new uint64) uint64
}

func (b *Block) Lock()   { b.mu.Lock() }
func (b *Block) Unlock() { b.mu.Unlock() }

// Lock holds a shared buffer still for one access. Other buffers need no lock.
func (b *JSArrayBuffer) Lock() {
	if b != nil && b.Shared {
		if b.Block != nil {
			b.Block.mu.Lock()
		} else {
			b.mu.Lock()
		}
	}
}

// Unlock releases a lock taken by Lock.
func (b *JSArrayBuffer) Unlock() {
	if b != nil && b.Shared {
		if b.Block != nil {
			b.Block.mu.Unlock()
		} else {
			b.mu.Unlock()
		}
	}
}

// JSTypedArray is the internal backing store for ECMAScript TypedArray views.
type JSTypedArray struct {
	Kind            string // "Uint8Array", "Uint8ClampedArray", "Int8Array", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array"
	Buffer          *JSArrayBuffer
	BufferObj       *Object
	ByteOffset      int
	Length          int
	BytesPerElement int
	Track           bool // length follows a resizable buffer
}

// Bounds returns the current length, and false if the view is detached or no
// longer fits its buffer.
func (ta *JSTypedArray) Bounds() (int, bool) {
	n := len(ta.Buffer.Data)
	if ta.Buffer.Detached || ta.ByteOffset > n {
		return 0, false
	}
	if ta.Track {
		return (n - ta.ByteOffset) / ta.BytesPerElement, true
	}
	if ta.ByteOffset+ta.Length*ta.BytesPerElement > n {
		return 0, false
	}
	return ta.Length, true
}

// Len is the current length, 0 when out of bounds.
func (ta *JSTypedArray) Len() int {
	n, _ := ta.Bounds()
	return n
}

// IsBig reports whether the elements are BigInts.
func (ta *JSTypedArray) IsBig() bool {
	return ta.Kind == "BigInt64Array" || ta.Kind == "BigUint64Array"
}

// GetElement reads element i of the TypedArray, or Undefined if out of bounds.
func (ta *JSTypedArray) GetElement(i int) Value {
	if ta == nil || ta.Buffer == nil {
		return Undefined()
	}
	if v, ok := ta.Int(i); ok {
		return v
	}
	ta.Buffer.Lock()
	defer ta.Buffer.Unlock()
	return ta.get(i)
}

// Int is element i of an array of integers that no other thread shares, if there is one.
func (ta *JSTypedArray) Int(i int) (Value, bool) {
	b := ta.Buffer
	if b == nil || b.Shared || b.Detached || ta.Track || uint(i) >= uint(ta.Length) || len(ta.Kind) == 0 {
		return Value{}, false
	}
	n := ta.BytesPerElement
	at := ta.ByteOffset + i*n
	if ta.ByteOffset+ta.Length*n > len(b.Data) {
		return Value{}, false
	}
	switch d := b.Data[at : at+n]; ta.Kind[0] {
	case 'U':
		switch n {
		case 1:
			return Smi(int32(d[0])), true
		case 2:
			return Smi(int32(binary.LittleEndian.Uint16(d))), true
		case 4:
			return FromInt64(int64(binary.LittleEndian.Uint32(d))), true
		}
	case 'I':
		switch n {
		case 1:
			return Smi(int32(int8(d[0]))), true
		case 2:
			return Smi(int32(int16(binary.LittleEndian.Uint16(d)))), true
		case 4:
			return Smi(int32(binary.LittleEndian.Uint32(d))), true
		}
	}
	return Value{}, false
}

// Update replaces element i with what f makes of it, unless that says not to,
// and returns what it was. Nobody else gets at the buffer in between.
func (ta *JSTypedArray) Update(i int, f func(old Value) (v Value, set bool)) Value {
	if ta == nil || ta.Buffer == nil {
		return Undefined()
	}
	ta.Buffer.Lock()
	defer ta.Buffer.Unlock()
	old := ta.get(i)
	if old.Kind() == KindUndefined {
		return old
	}
	if ta.Buffer.Block != nil {
		var bits [8]byte
		one := JSTypedArray{Kind: ta.Kind, Buffer: &JSArrayBuffer{Data: bits[:]}, Length: 1, BytesPerElement: ta.BytesPerElement}
		at, n := ta.ByteOffset+i*ta.BytesPerElement, ta.BytesPerElement
		for was := ta.Buffer.Block.Load(at, n); ; {
			binary.LittleEndian.PutUint64(bits[:], was)
			old = one.get(0)
			v, set := f(old)
			if !set {
				return old
			}
			one.set(0, v)
			now := ta.Buffer.Block.Swap(at, n, was, binary.LittleEndian.Uint64(bits[:]))
			if now == was {
				return old
			}
			was = now
		}
	}
	if v, set := f(old); set {
		ta.set(i, v)
	}
	return old
}

func (ta *JSTypedArray) get(i int) Value {
	if ta == nil || ta.Buffer == nil || i < 0 || i >= ta.Len() {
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
	case "Float16Array":
		return NumberValue(float64(Float16ToFloat32(binary.LittleEndian.Uint16(b))))
	case "Float32Array":
		return NumberValue(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))))
	case "Float64Array":
		return NumberValue(math.Float64frombits(binary.LittleEndian.Uint64(b)))
	case "BigInt64Array":
		return FromBigInt(big.NewInt(int64(binary.LittleEndian.Uint64(b))))
	case "BigUint64Array":
		return FromBigInt(new(big.Int).SetUint64(binary.LittleEndian.Uint64(b)))
	default:
		return Undefined()
	}
}

// SetElement writes element i of the TypedArray.
func (ta *JSTypedArray) SetElement(i int, v Value) {
	if ta == nil || ta.Buffer == nil {
		return
	}
	ta.Buffer.Lock()
	defer ta.Buffer.Unlock()
	ta.set(i, v)
}

func (ta *JSTypedArray) set(i int, v Value) {
	if ta == nil || ta.Buffer == nil || i < 0 || i >= ta.Len() {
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
	case "Float16Array":
		binary.LittleEndian.PutUint16(b, Float64ToFloat16(v.ToNumber()))
	case "Float32Array":
		binary.LittleEndian.PutUint32(b, math.Float32bits(float32(v.ToNumber())))
	case "Float64Array":
		bits := math.Float64bits(v.ToNumber())
		if bits&0x7ff0000000000000 == 0x7ff0000000000000 && bits&0x000fffffffffffff != 0 {
			bits |= 0x0008000000000000
		}
		binary.LittleEndian.PutUint64(b, bits)
	case "BigInt64Array", "BigUint64Array":
		var u uint64
		if v.Kind() == KindBigInt && v.Big() != nil {
			mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
			u = new(big.Int).And(v.Big(), mask).Uint64()
		} else {
			u = uint64(int64(v.ToNumber()))
		}
		binary.LittleEndian.PutUint64(b, u)
	}
}

// Float16ToFloat32 converts an IEEE-754 binary16 word to float32.
func Float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1f)
	mant := uint32(h & 0x3ff)
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		// Subnormal binary16 -> normalized float32
		e := int32(-14)
		for (mant & 0x400) == 0 {
			mant <<= 1
			e--
		}
		mant &= 0x3ff
		return math.Float32frombits(sign | (uint32(e+127) << 23) | (mant << 13))
	case 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | (mant << 13))
	default:
		return math.Float32frombits(sign | ((exp + 127 - 15) << 23) | (mant << 13))
	}
}

// Float32ToFloat16 converts a float32 to IEEE-754 binary16 (round-to-nearest-even).
func Float32ToFloat16(f float32) uint16 {
	if math.IsNaN(float64(f)) {
		return 0x7e00
	}
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int32((bits>>23)&0xff) - 127 + 15
	mant := bits & 0x7fffff
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant |= 0x800000
		shift := uint32(14 - exp)
		half := uint32(1) << (shift - 1)
		sub := mant >> shift
		rem := mant & ((uint32(1) << shift) - 1)
		if rem > half || (rem == half && (sub&1) != 0) {
			sub++
		}
		return sign | uint16(sub)
	}
	if exp >= 0x1f {
		if exp == 128+15 && mant != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	half := uint32(0x1000)
	m16 := mant >> 13
	rem := mant & 0x1fff
	if rem > half || (rem == half && (m16&1) != 0) {
		m16++
		if m16 >= 0x400 {
			m16 = 0
			exp++
			if exp >= 0x1f {
				return sign | 0x7c00
			}
		}
	}
	return sign | (uint16(exp) << 10) | uint16(m16)
}

// JSDataView is the internal backing store for an ECMAScript DataView.
type JSDataView struct {
	Buffer     *JSArrayBuffer
	BufferObj  *Object
	ByteOffset int
	ByteLength int
	Track      bool
}

// Bounds returns the view length in bytes, and false if it is out of bounds.
func (d *JSDataView) Bounds() (int, bool) {
	n := len(d.Buffer.Data)
	if d.Buffer.Detached || d.ByteOffset > n {
		return 0, false
	}
	if d.Track {
		return n - d.ByteOffset, true
	}
	return d.ByteLength, d.ByteOffset+d.ByteLength <= n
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

// privatePrefix marks the keys of private class members. They live on objects
// like symbol properties but no reflection shows them.
const privatePrefix = SymbolKeyPrefix + "#"

// IsPrivateKey reports whether k is the key of a private class member.
func IsPrivateKey(k string) bool { return strings.HasPrefix(k, privatePrefix) }

// HiddenPrefix marks the keys of properties that only host scripts know. Pages
// don't find them: they are listed nowhere, and no name of theirs is the same.
const HiddenPrefix = SymbolKeyPrefix + "~"

// kept reports whether k is a key that a page can't change by what it does to
// the whole object.
func kept(k string) bool { return IsPrivateKey(k) || strings.HasPrefix(k, HiddenPrefix) }

// NewHidden makes a symbol whose properties are hidden like those.
func (st *ShapeTree) NewHidden(desc string) *Symbol {
	return &Symbol{Desc: desc, Key: HiddenPrefix + fmt.Sprint(st.newID()) + desc}
}

// NewPrivateKey makes the symbol for private name desc (with its #) of one
// class evaluation. Tools don't show those of host scripts.
func (st *ShapeTree) NewPrivateKey(desc string, host bool) *Symbol {
	mark := ""
	if host {
		mark = "~"
	}
	return &Symbol{Desc: desc, Key: privatePrefix + fmt.Sprint(st.newID()) + mark + desc}
}

// LoosePrivate stands for whatever private member an object has under the name desc. Code
// that is typed in the tools names them so outside of their class.
func LoosePrivate(desc string) *Symbol {
	return &Symbol{Desc: desc, Key: privatePrefix + "?" + desc, Loose: true}
}

// PrivateName is the name (with its #) that private key k was made for, unless a
// host script did.
func PrivateName(k string) (string, bool) {
	if !IsPrivateKey(k) {
		return "", false
	}
	k = strings.TrimLeft(k[len(privatePrefix):], "0123456789")
	return k, strings.HasPrefix(k, "#")
}

// IsHostKey reports whether k is the key that a class of the host has for its private
// member name (with its #).
func IsHostKey(k, name string) bool {
	return IsPrivateKey(k) && strings.TrimLeft(k[len(privatePrefix):], "0123456789") == "~"+name
}

// Float64ToFloat16 rounds a float64 to the nearest binary16, ties to even.
func Float64ToFloat16(f float64) uint16 {
	if f != f {
		return 0x7e00
	}
	sign := uint16(0)
	if math.Signbit(f) {
		sign, f = 0x8000, -f
	}
	switch {
	case f >= 65520:
		return sign | 0x7c00
	case f < 1.0/(1<<14): // subnormal: units of 2^-24
		return sign | uint16(math.RoundToEven(f*(1<<24)))
	}
	fr, e := math.Frexp(f) // f = fr * 2^e, fr in [0.5, 1)
	m := math.RoundToEven(fr * (1 << 11))
	return sign | (uint16(e+14)<<10 + uint16(m) - 1<<10)
}

func wellKnown(name string) *Symbol {
	return &Symbol{Desc: "Symbol." + name, Key: SymbolKeyPrefix + "." + name}
}

// The well-known symbols, the same in every Isolate.
var (
	SymIterator           = wellKnown("iterator")
	SymAsyncIterator      = wellKnown("asyncIterator")
	SymHasInstance        = wellKnown("hasInstance")
	SymToPrimitive        = wellKnown("toPrimitive")
	SymToStringTag        = wellKnown("toStringTag")
	SymSpecies            = wellKnown("species")
	SymIsConcatSpreadable = wellKnown("isConcatSpreadable")
	SymUnscopables        = wellKnown("unscopables")
	SymMatch              = wellKnown("match")
	SymMatchAll           = wellKnown("matchAll")
	SymReplace            = wellKnown("replace")
	SymSearch             = wellKnown("search")
	SymSplit              = wellKnown("split")
	SymDispose            = wellKnown("dispose")
	SymAsyncDispose       = wellKnown("asyncDispose")

	WellKnownSymbols = []*Symbol{SymIterator, SymAsyncIterator, SymHasInstance, SymToPrimitive, SymToStringTag, SymSpecies,
		SymIsConcatSpreadable, SymUnscopables, SymMatch, SymMatchAll, SymReplace, SymSearch, SymSplit, SymDispose, SymAsyncDispose}
)
