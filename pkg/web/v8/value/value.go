// Package value implements V8-style tagged JavaScript values, Hidden Classes
// (Maps/Shapes with transition trees), Inline Caches, and FeedbackVectors.
package value

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Kind identifies the runtime tag of a JavaScript Value.
type Kind uint8

const (
	KindUndefined Kind = iota
	KindNull
	KindBool
	KindSmi    // 32-bit signed small integer (stored in Int)
	KindNumber // IEEE-754 float64 (stored in Num)
	KindString
	KindObject
	KindArray
	KindFunction
	KindSymbol
	KindBigInt
	KindHole     // missing array element or uninitialized binding; internal
	KindAccessor // accessor property in an object slot; internal
	KindRef      // in an Env: the variable of another module at Obj.Boxed; internal
)

// NativeFunc is a host-implemented Go function callable from JS.
type NativeFunc func(ctx context.Context, this Value, args []Value) (Value, error)

// QuickFunc does what a built-in does if that takes neither a script's code nor
// an exception, and otherwise reports false, having done nothing.
type QuickFunc func(this Value, args []Value) (Value, bool)

// Value is a JavaScript value in two words, as a large page holds millions and
// the engine copies them all the time. The top 16 bits of bits are the Kind,
// and what is below them depends on it: a Smi, a bool, or what is known about a
// string. A Number has the bits of its float64 plus numberBase there, which
// puts it above every Kind. Whatever has a pointer is reached through p.
//
// The zero Value is undefined.
type Value struct {
	p    *head
	bits uint64
}

// head starts everything that a Value can point to. self is the pointer to the
// whole, set when the first Value is made of it.
type head struct{ self any }

// strBox is the string of a Value.
type strBox struct {
	head head
	s    string
}

type bigBox struct {
	head head
	n    big.Int
}

const (
	kindShift  = 48
	numberTag  = 15
	numberBase = numberTag << kindShift
)

// Kinds have to fit below the numbers.
const _ = uint(numberTag - 1 - KindRef)

func tag(k Kind) uint64 { return uint64(k) << kindShift }

// Kind returns what v is.
func (v Value) Kind() Kind {
	if t := v.bits >> kindShift; t < numberTag {
		return Kind(t)
	}
	return KindNumber
}

// Bool returns whether v is true itself.
func (v Value) Bool() bool { return v.bits == uint64(KindBool)<<kindShift|1 }

// Int returns the number that a KindSmi holds.
func (v Value) Int() int32 { return int32(uint32(v.bits)) }

// Num returns the number that a KindNumber holds.
func (v Value) Num() float64 { return math.Float64frombits(v.bits - numberBase) }

// Str returns the string that a KindString holds, and "" for others.
func (v Value) Str() string {
	if v.p != nil {
		if b, ok := v.p.self.(*strBox); ok {
			return b.s
		}
	}
	return ""
}

// Obj returns the object that v holds, or nil if it holds something else. Arr,
// Fn, Acc, Sym and Big are the same for the other kinds with a pointer.
func (v Value) Obj() *Object {
	if v.p == nil {
		return nil
	}
	p, _ := v.p.self.(*Object)
	return p
}

func (v Value) Arr() *Array {
	if v.p == nil {
		return nil
	}
	p, _ := v.p.self.(*Array)
	return p
}

func (v Value) Fn() *Function {
	if v.p == nil {
		return nil
	}
	p, _ := v.p.self.(*Function)
	return p
}

func (v Value) Acc() *Accessor {
	if v.p == nil {
		return nil
	}
	p, _ := v.p.self.(*Accessor)
	return p
}

func (v Value) Sym() *Symbol {
	if v.p == nil {
		return nil
	}
	p, _ := v.p.self.(*Symbol)
	return p
}

func (v Value) Big() *big.Int {
	if v.p == nil {
		return nil
	}
	if b, ok := v.p.self.(*bigBox); ok {
		return &b.n
	}
	return nil
}

func Undefined() Value { return Value{} }
func Null() Value      { return Value{bits: tag(KindNull)} }

func FromBool(b bool) Value {
	if b {
		return Value{bits: tag(KindBool) | 1}
	}
	return Value{bits: tag(KindBool)}
}

func Smi(n int32) Value { return Value{bits: tag(KindSmi) | uint64(uint32(n))} }

func FromNumber(f float64) Value {
	if f != f {
		return Value{bits: numberBase + 0x7ff8<<kindShift} // other NaNs could leave no room for numberBase
	}
	return Value{bits: numberBase + math.Float64bits(f)}
}

func FromString(s string) Value {
	if IsASCII(s) {
		return fromStr(s, strASCII)
	}
	return fromStr(s, strWide)
}

// FromASCII is FromString for a string that is known to be ASCII.
func FromASCII(s string) Value { return fromStr(s, strASCII) }

// charBoxes has the strings of one ASCII character, which scripts make by the
// thousand.
var charBoxes = func() (l [128]strBox) {
	for i := range l {
		l[i].s = asciiChars[i : i+1]
	}
	return l
}()

func init() {
	for i := range charBoxes {
		charBoxes[i].head.self = &charBoxes[i]
	}
}

func fromStr(s string, info uint64) Value {
	if len(s) <= 1 {
		if s == "" {
			return Value{bits: tag(KindString) | strASCII}
		}
		if s[0] < 0x80 {
			return Value{&charBoxes[s[0]].head, tag(KindString) | strASCII}
		}
	}
	b := &strBox{s: s}
	b.head.self = b
	return Value{&b.head, tag(KindString) | info}
}

func FromObject(o *Object) Value {
	if o == nil {
		return Value{bits: tag(KindObject)}
	}
	if o.head.self == nil {
		o.head.self = o
	}
	return Value{&o.head, tag(KindObject)}
}

func FromArray(a *Array) Value {
	if a == nil {
		return Value{bits: tag(KindArray)}
	}
	if a.head.self == nil {
		a.head.self = a
	}
	return Value{&a.head, tag(KindArray)}
}

func FromFunc(f *Function) Value {
	if f == nil {
		return Value{bits: tag(KindFunction)}
	}
	if f.head.self == nil {
		f.head.self = f
	}
	return Value{&f.head, tag(KindFunction)}
}

func FromSymbol(s *Symbol) Value {
	if s == nil {
		return Value{bits: tag(KindSymbol)}
	}
	if s.head.self == nil {
		s.head.self = s
	}
	return Value{&s.head, tag(KindSymbol)}
}

func FromAccessor(a *Accessor) Value {
	if a == nil {
		return Value{bits: tag(KindAccessor)}
	}
	if a.head.self == nil {
		a.head.self = a
	}
	return Value{&a.head, tag(KindAccessor)}
}

func FromBigInt(n *big.Int) Value {
	b := &bigBox{}
	b.head.self = b
	if n != nil {
		b.n.Set(n)
	}
	return Value{&b.head, tag(KindBigInt)}
}

// ParseBigIntString parses an ECMAScript BigInt string ("", decimal, 0x, 0b, 0o).
func ParseBigIntString(raw string) (*big.Int, bool) {
	s := TrimSpace(raw, true, true)
	if s == "" {
		return new(big.Int), true
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		return new(big.Int).SetString(s[2:], 16)
	}
	if strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") {
		return new(big.Int).SetString(s[2:], 2)
	}
	if strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") {
		return new(big.Int).SetString(s[2:], 8)
	}
	return new(big.Int).SetString(s, 10)
}
func FromNative(fn NativeFunc) Value {
	return FromFunc(&Function{Native: fn})
}

// FromInt64 returns a Smi if n fits in int32, otherwise a Number.
func FromInt64(n int64) Value {
	if n >= math.MinInt32 && n <= math.MaxInt32 {
		return Smi(int32(n))
	}
	return FromNumber(float64(n))
}

// IsNumeric reports whether v is a Smi or Float64 Number.
func (v Value) IsNumeric() bool {
	return v.Kind() == KindSmi || v.Kind() == KindNumber
}

// Truthy implements ECMAScript ToBoolean.
func (v Value) Truthy() bool {
	switch v.Kind() {
	case KindUndefined, KindNull:
		return false
	case KindBool:
		return v.Bool()
	case KindSmi:
		return v.Int() != 0
	case KindNumber:
		return v.Num() != 0 && !math.IsNaN(v.Num())
	case KindString:
		return len(v.Str()) != 0
	case KindBigInt:
		return v.Big() != nil && v.Big().Sign() != 0
	case KindObject:
		return !v.Obj().masked()
	default:
		return true
	}
}

// ToNumber implements ECMAScript ToNumber.
func (v Value) ToNumber() float64 {
	switch v.Kind() {
	case KindUndefined:
		return math.NaN()
	case KindNull:
		return 0
	case KindBool:
		if v.Bool() {
			return 1
		}
		return 0
	case KindSmi:
		return float64(v.Int())
	case KindNumber:
		return v.Num()
	case KindString:
		return StringToNumber(v.Str())
	default:
		return math.NaN()
	}
}

// ToInt32 implements ECMAScript ToInt32.
func (v Value) ToInt32() int32 {
	if v.Kind() == KindSmi {
		return v.Int()
	}
	return ToInt32(v.ToNumber())
}

// ToUint32 implements ECMAScript ToUint32.
func (v Value) ToUint32() uint32 {
	return uint32(v.ToInt32())
}

// ToString implements ECMAScript ToString.
func (v Value) ToString() string {
	switch v.Kind() {
	case KindUndefined:
		return "undefined"
	case KindNull:
		return "null"
	case KindBool:
		if v.Bool() {
			return "true"
		}
		return "false"
	case KindSmi:
		return strconv.FormatInt(int64(v.Int()), 10)
	case KindNumber:
		return NumberToString(v.Num())
	case KindString:
		return v.Str()
	case KindArray:
		if v.Arr() == nil {
			return ""
		}
		els := v.Arr().Snapshot()
		parts := make([]string, len(els))
		for i, el := range els {
			if el.Kind() == KindUndefined || el.Kind() == KindNull {
				parts[i] = ""
			} else {
				parts[i] = el.ToString()
			}
		}
		return strings.Join(parts, ",")
	case KindFunction:
		if v.Fn() != nil {
			if v.Fn().Source() != "" {
				return v.Fn().Source()
			}
			if v.Fn().Name != "" {
				return fmt.Sprintf("function %s() { [bytecode] }", v.Fn().Name)
			}
		}
		return "function () { [bytecode] }"
	case KindSymbol:
		return v.Sym().String()
	case KindBigInt:
		if v.Big() == nil {
			return "0"
		}
		return v.Big().String()
	case KindObject:
		if v.Obj() != nil {
			if v.Obj().RegExpData() != nil {
				pat := v.Obj().RegExpData().Pattern
				if pat == "" {
					pat = "(?:)"
				}
				return "/" + pat + "/" + v.Obj().RegExpData().Flags
			}
			if v.Obj().IsError {
				name := "Error"
				if nv, ok := v.Obj().Get("name"); ok && nv.Kind() == KindObject && nv.Obj().IsError {
					name = "" // it may be the error itself
				} else if ok && nv.Kind() != KindUndefined {
					name = nv.ToString()
				}
				msg := ""
				if mv, ok := v.Obj().Get("message"); ok && mv.Kind() != KindUndefined && !(mv.Kind() == KindObject && mv.Obj().IsError) {
					msg = mv.ToString()
				}
				if name == "" {
					return msg
				}
				if msg == "" {
					return name
				}
				return name + ": " + msg
			}
		}
		return "[object Object]"
	default:
		return "[object Object]"
	}
}

// Typeof implements the JavaScript typeof operator.
func (v Value) Typeof() string {
	switch v.Kind() {
	case KindUndefined:
		return "undefined"
	case KindNull:
		return "object"
	case KindBool:
		return "boolean"
	case KindSmi, KindNumber:
		return "number"
	case KindString:
		return "string"
	case KindFunction:
		return "function"
	case KindSymbol:
		return "symbol"
	case KindBigInt:
		return "bigint"
	case KindObject:
		if v.Obj() != nil && v.Obj().ProxyData() != nil {
			if v.Obj().ProxyData().Masked {
				return "undefined"
			}
			if v.Obj().ProxyData().Callable {
				return "function"
			}
			return "object"
		}
		return "object"
	default:
		return "object"
	}
}

// StrictEqual implements JavaScript ===.
func StrictEqual(a, b Value) bool {
	if a.IsNumeric() && b.IsNumeric() {
		return a.ToNumber() == b.ToNumber()
	}
	if a.Kind() != b.Kind() {
		return false
	}
	switch a.Kind() {
	case KindUndefined, KindNull:
		return true
	case KindBool:
		return a.Bool() == b.Bool()
	case KindString:
		return a.Str() == b.Str()
	case KindObject:
		return a.Obj() == b.Obj()
	case KindArray:
		return a.Arr() == b.Arr()
	case KindFunction:
		return a.Fn() == b.Fn()
	case KindSymbol:
		return a.Sym() == b.Sym()
	case KindBigInt:
		if a.Big() == nil || b.Big() == nil {
			return a.Big() == b.Big()
		}
		return a.Big().Cmp(b.Big()) == 0
	default:
		return false
	}
}

// AbstractEqual implements JavaScript ==.
func AbstractEqual(a, b Value) bool {
	if a.Kind() == b.Kind() || (a.IsNumeric() && b.IsNumeric()) {
		return StrictEqual(a, b)
	}
	if (a.Kind() == KindNull && b.Kind() == KindUndefined) || (a.Kind() == KindUndefined && b.Kind() == KindNull) {
		return true
	}
	if a.IsNullish() && b.Kind() == KindObject {
		return b.Obj().masked()
	}
	if b.IsNullish() && a.Kind() == KindObject {
		return a.Obj().masked()
	}
	if a.IsNumeric() && b.Kind() == KindString {
		return a.ToNumber() == b.ToNumber()
	}
	if a.Kind() == KindString && b.IsNumeric() {
		return a.ToNumber() == b.ToNumber()
	}
	if a.Kind() == KindBool {
		return AbstractEqual(FromNumber(a.ToNumber()), b)
	}
	if b.Kind() == KindBool {
		return AbstractEqual(a, FromNumber(b.ToNumber()))
	}
	if a.Kind() == KindBigInt && b.Kind() == KindString {
		if bi, ok := ParseBigIntString(b.Str()); ok {
			return a.Big() != nil && a.Big().Cmp(bi) == 0
		}
		return false
	}
	if a.Kind() == KindString && b.Kind() == KindBigInt {
		if bi, ok := ParseBigIntString(a.Str()); ok {
			return b.Big() != nil && bi.Cmp(b.Big()) == 0
		}
		return false
	}
	if a.Kind() == KindBigInt && b.IsNumeric() {
		cmp, ok := compareBigIntNumber(a.Big(), b.ToNumber())
		return ok && cmp == 0
	}
	if a.IsNumeric() && b.Kind() == KindBigInt {
		cmp, ok := compareBigIntNumber(b.Big(), a.ToNumber())
		return ok && cmp == 0
	}
	return false
}

func compareBigIntNumber(b *big.Int, f float64) (int, bool) {
	if math.IsNaN(f) {
		return 0, false
	}
	if b == nil {
		b = new(big.Int)
	}
	if math.IsInf(f, 1) {
		return -1, true
	}
	if math.IsInf(f, -1) {
		return 1, true
	}
	return new(big.Float).SetInt(b).Cmp(new(big.Float).SetFloat64(f)), true
}

// Add implements JavaScript + (numeric addition or string concatenation).
func Add(a, b Value) Value {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		s := int64(a.Int()) + int64(b.Int())
		if s >= math.MinInt32 && s <= math.MaxInt32 {
			return Smi(int32(s))
		}
		return FromNumber(float64(s))
	}
	if a.Kind() == KindString || b.Kind() == KindString {
		return concatValues(a, b)
	}
	return FromNumber(a.ToNumber() + b.ToNumber())
}

// Sub implements JavaScript -.
func Sub(a, b Value) Value {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		s := int64(a.Int()) - int64(b.Int())
		if s >= math.MinInt32 && s <= math.MaxInt32 {
			return Smi(int32(s))
		}
		return FromNumber(float64(s))
	}
	return FromNumber(a.ToNumber() - b.ToNumber())
}

// Mul implements JavaScript *.
func Mul(a, b Value) Value {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		s := int64(a.Int()) * int64(b.Int())
		if s == 0 && (a.Int() < 0 || b.Int() < 0) {
			return FromNumber(math.Copysign(0, -1))
		}
		if s >= math.MinInt32 && s <= math.MaxInt32 {
			return Smi(int32(s))
		}
		return FromNumber(float64(s))
	}
	return FromNumber(a.ToNumber() * b.ToNumber())
}

// Div implements JavaScript /.
func Div(a, b Value) Value {
	return FromNumber(a.ToNumber() / b.ToNumber())
}

// Mod implements JavaScript %.
func Mod(a, b Value) Value {
	if a.Kind() == KindSmi && b.Kind() == KindSmi && b.Int() != 0 {
		if r := a.Int() % b.Int(); r != 0 || a.Int() >= 0 {
			return Smi(r)
		}
		return FromNumber(math.Copysign(0, -1))
	}
	return FromNumber(math.Mod(a.ToNumber(), b.ToNumber()))
}

// LessThan implements JavaScript <.
func LessThan(a, b Value) bool {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		return a.Int() < b.Int()
	}
	if a.Kind() == KindBigInt && b.Kind() == KindBigInt && a.Big() != nil && b.Big() != nil {
		return a.Big().Cmp(b.Big()) < 0
	}
	if a.Kind() == KindBigInt && b.IsNumeric() {
		cmp, ok := compareBigIntNumber(a.Big(), b.ToNumber())
		return ok && cmp < 0
	}
	if a.IsNumeric() && b.Kind() == KindBigInt {
		cmp, ok := compareBigIntNumber(b.Big(), a.ToNumber())
		return ok && cmp > 0
	}
	if a.Kind() == KindString && b.Kind() == KindString {
		return CompareStrings(a.Str(), b.Str()) < 0
	}
	return a.ToNumber() < b.ToNumber()
}

// LessEqual implements JavaScript <=.
func LessEqual(a, b Value) bool {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		return a.Int() <= b.Int()
	}
	if a.Kind() == KindBigInt && b.Kind() == KindBigInt && a.Big() != nil && b.Big() != nil {
		return a.Big().Cmp(b.Big()) <= 0
	}
	if a.Kind() == KindBigInt && b.IsNumeric() {
		cmp, ok := compareBigIntNumber(a.Big(), b.ToNumber())
		return ok && cmp <= 0
	}
	if a.IsNumeric() && b.Kind() == KindBigInt {
		cmp, ok := compareBigIntNumber(b.Big(), a.ToNumber())
		return ok && cmp >= 0
	}
	if a.Kind() == KindString && b.Kind() == KindString {
		return CompareStrings(a.Str(), b.Str()) <= 0
	}
	return a.ToNumber() <= b.ToNumber()
}

// GreaterThan implements JavaScript >.
func GreaterThan(a, b Value) bool {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		return a.Int() > b.Int()
	}
	if a.Kind() == KindBigInt && b.Kind() == KindBigInt && a.Big() != nil && b.Big() != nil {
		return a.Big().Cmp(b.Big()) > 0
	}
	if a.Kind() == KindBigInt && b.IsNumeric() {
		cmp, ok := compareBigIntNumber(a.Big(), b.ToNumber())
		return ok && cmp > 0
	}
	if a.IsNumeric() && b.Kind() == KindBigInt {
		cmp, ok := compareBigIntNumber(b.Big(), a.ToNumber())
		return ok && cmp < 0
	}
	if a.Kind() == KindString && b.Kind() == KindString {
		return CompareStrings(a.Str(), b.Str()) > 0
	}
	return a.ToNumber() > b.ToNumber()
}

// GreaterEqual implements JavaScript >=.
func GreaterEqual(a, b Value) bool {
	if a.Kind() == KindSmi && b.Kind() == KindSmi {
		return a.Int() >= b.Int()
	}
	if a.Kind() == KindBigInt && b.Kind() == KindBigInt && a.Big() != nil && b.Big() != nil {
		return a.Big().Cmp(b.Big()) >= 0
	}
	if a.Kind() == KindBigInt && b.IsNumeric() {
		cmp, ok := compareBigIntNumber(a.Big(), b.ToNumber())
		return ok && cmp >= 0
	}
	if a.IsNumeric() && b.Kind() == KindBigInt {
		cmp, ok := compareBigIntNumber(b.Big(), a.ToNumber())
		return ok && cmp <= 0
	}
	if a.Kind() == KindString && b.Kind() == KindString {
		return CompareStrings(a.Str(), b.Str()) >= 0
	}
	return a.ToNumber() >= b.ToNumber()
}

func concatValues(a, b Value) Value {
	s := Concat(a.ToString(), b.ToString())
	if (a.Kind() != KindString || a.strInfo() == strASCII) && (b.Kind() != KindString || b.strInfo() == strASCII) && a.Kind() < KindObject && b.Kind() < KindObject {
		return fromStr(s, strASCII)
	}
	if a.strInfo() == strWide || b.strInfo() == strWide {
		return fromStr(s, strWide)
	}
	return FromString(s)
}

// IsNullish reports undefined or null.
func (v Value) IsNullish() bool { return v.Kind() == KindUndefined || v.Kind() == KindNull }

// IsObject reports whether v is an Object in the language's sense.
func (v Value) IsObject() bool {
	return v.Kind() == KindObject || v.Kind() == KindArray || v.Kind() == KindFunction
}

// IsCallable reports whether v can be called.
func (v Value) IsCallable() bool {
	return v.Kind() == KindFunction || (v.Kind() == KindObject && v.Obj().ProxyData() != nil && v.Obj().ProxyData().Callable)
}

// IsConstructor reports whether v can be used with new.
func (v Value) IsConstructor() bool {
	switch v.Kind() {
	case KindFunction:
		return v.Fn().IsCtor()
	case KindObject:
		return v.Obj().ProxyData() != nil && v.Obj().ProxyData().Ctor
	}
	return false
}

// masked reports whether o is document.all, which passes for undefined: the
// standard's [[IsHTMLDDA]].
func (o *Object) masked() bool {
	p, _ := o.Data.(*JSProxy)
	return p != nil && p.Masked
}
