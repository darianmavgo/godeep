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

// Value is a compact tagged JavaScript value.
type Value struct {
	kind Kind
	flag bool
	int_ int32
	num  float64
	str  string
	ref  any // what the kind points to: see Obj, Arr, Fn, Acc, Sym and Big
}

// Kind returns what v is.
func (v Value) Kind() Kind { return v.kind }

// Bool, Int, Num and Str return what a value of KindBool, KindSmi, KindNumber
// or KindString holds.
func (v Value) Bool() bool   { return v.flag }
func (v Value) Int() int32   { return v.int_ }
func (v Value) Num() float64 { return v.num }
func (v Value) Str() string  { return v.str }

// Obj returns the object that v holds, or nil if it holds something else. Arr,
// Fn, Acc, Sym and Big are the same for the other kinds with a pointer.
func (v Value) Obj() *Object   { p, _ := v.ref.(*Object); return p }
func (v Value) Arr() *Array    { p, _ := v.ref.(*Array); return p }
func (v Value) Fn() *Function  { p, _ := v.ref.(*Function); return p }
func (v Value) Acc() *Accessor { p, _ := v.ref.(*Accessor); return p }
func (v Value) Sym() *Symbol   { p, _ := v.ref.(*Symbol); return p }
func (v Value) Big() *big.Int  { p, _ := v.ref.(*big.Int); return p }

func Undefined() Value           { return Value{} }
func Null() Value                { return Value{kind: KindNull} }
func FromBool(b bool) Value      { return Value{kind: KindBool, flag: b} }
func Smi(n int32) Value          { return Value{kind: KindSmi, int_: n} }
func FromNumber(f float64) Value { return Value{kind: KindNumber, num: f} }
func FromString(s string) Value {
	if IsASCII(s) {
		return fromStr(s, strASCII)
	}
	return fromStr(s, strWide)
}

func fromStr(s string, info int32) Value { return Value{kind: KindString, str: s, int_: info} }
func FromAccessor(a *Accessor) Value     { return Value{kind: KindAccessor, ref: a} }
func FromObject(o *Object) Value         { return Value{kind: KindObject, ref: o} }
func FromArray(a *Array) Value           { return Value{kind: KindArray, ref: a} }
func FromFunc(f *Function) Value         { return Value{kind: KindFunction, ref: f} }
func FromSymbol(s *Symbol) Value         { return Value{kind: KindSymbol, ref: s} }
func FromBigInt(b *big.Int) Value {
	if b == nil {
		b = new(big.Int)
	}
	return Value{kind: KindBigInt, ref: new(big.Int).Set(b)}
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
			if v.Fn().Source != "" {
				return v.Fn().Source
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
			return v.Obj().ProxyData().Target.Typeof()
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
	bf := new(big.Float).SetPrec(256).SetInt(b)
	ff := new(big.Float).SetPrec(256).SetFloat64(f)
	return bf.Cmp(ff), true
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
