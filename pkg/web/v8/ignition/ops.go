package ignition

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/value"
)

// The abstract operations of ECMAScript: type conversions, and the internal
// methods of every kind of object.

type (
	V    = value.Value
	Ctx  = context.Context
	Desc = value.PropDesc
)

// JSException is a JavaScript value travelling as a Go error.
type JSException struct {
	Val V
	// Code and PC say where it was thrown, once it has left an instruction.
	Code *BytecodeArray
	PC   int
	// At is where the error is instead, for one in a script that never ran.
	At *Place
	// Told: the debugger has been told of it.
	Told bool
	// Promised: a built-in function threw it that makes the exceptions of others rejections.
	Promised bool
	// Again: it is thrown again for an await, which leaves nothing to say of where.
	Again bool
	// Stack is where a value that is no error was thrown, if somebody wants to know.
	Stack any
}

// Place is a position in a script. Lines and columns count from 1.
type Place struct {
	Script    string
	Line, Col int
	Source    *Source // of a script that couldn't be compiled, if somebody debugs
}

// Locate notes that e came out of the instruction at pc of fn, if it is not
// known where it is from. The host's own scripts are no answer.
func (e *JSException) Locate(ba *BytecodeArray, pc int) {
	if e.Code == nil || e.Code.src != nil && e.Code.src.Internal {
		e.Code, e.PC = ba, pc
	}
}

// ThrowOf is what the OpThrow at pc of ba throws. The end of a finally block
// and the like throw something again.
func ThrowOf(h Host, ba *BytecodeArray, pc int, v V) *JSException {
	if ba.Code[pc].A == 1 {
		return h.Frames().Caught(v)
	}
	return &JSException{Val: v}
}

func (e *JSException) Error() string {
	if e.Val.Kind() == value.KindObject && e.Val.Obj().IsError {
		return "Uncaught " + e.Val.ToString()
	}
	return "Uncaught " + Describe(e.Val)
}

// Throw makes an exception of the named error type.
func Throw(h Host, kind, format string, a ...any) error {
	msg := format
	if len(a) > 0 {
		msg = fmt.Sprintf(format, a...)
	}
	return &JSException{Val: h.MakeError(kind, msg)}
}

// Describe renders a value for an error message, without running any script.
func Describe(v V) string {
	switch v.Kind() {
	case value.KindString:
		s := v.Str()
		if len(s) > 100 {
			s = value.UTF16Slice(s, 0, 60) + "...<omitted>..."
		}
		return `"` + s + `"`
	case value.KindSymbol:
		return v.Sym().String()
	case value.KindFunction:
		s := v.Fn().Source()
		if s == "" {
			s = "function " + v.Fn().Name + "() { [native code] }"
		}
		// V8 shortens a long function in an error message.
		if n := value.UTF16Len(s); n > 128 {
			s = value.UTF16Slice(s, 0, 111) + "...<omitted>..." + value.UTF16Slice(s, n-2, n)
		}
		return s
	case value.KindArray:
		n := v.Arr().Len()
		if n > 20 {
			return "[object Array]"
		}
		parts := make([]string, n)
		for i := range parts {
			if x := v.Arr().GetIndex(i); !x.IsNullish() {
				if x.Kind() == value.KindString {
					parts[i] = x.Str()
				} else if x.IsObject() {
					parts[i] = "#<Object>"
				} else {
					parts[i] = x.ToString()
				}
			}
		}
		return strings.Join(parts, ",")
	case value.KindObject:
		if v.Obj().IsError {
			return v.ToString()
		}
		return describeObj(v.Obj())
	}
	return v.ToString()
}

// describeObj is Object::NoSideEffectsToString: "#<Map>" for what has the
// toString of Object.prototype, and "[object Date]" for what has another.
func describeObj(o *value.Object) string {
	for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
		d := p.GetOwnDescriptor("toString")
		if d == nil {
			continue
		}
		if p.Proto == nil && p.ImmutableProto {
			if n := CtorName(o); n != "Object" || !tagged(o) {
				return "#<" + n + ">"
			}
			break
		}
		if n := p.GetOwnDescriptor("name"); n != nil && n.Value.Kind() == value.KindString && n.Value.Str() == "Error" {
			return "" // as of a DOMException, whose name and message are getters
		}
		break
	}
	if o.ProxyData() != nil {
		return "#<Object>"
	}
	return "[object " + objectTag(o) + "]"
}

// tagged is for what has a tag and no function as its constructor, as a generator.
func tagged(o *value.Object) bool {
	for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
		if d := p.GetOwnDescriptor("constructor"); d != nil {
			return d.Value.Kind() == value.KindObject
		}
	}
	return false
}

// objectTag is the Symbol.toStringTag of o if no script has to run for it, and
// otherwise the class of a built-in.
func objectTag(o *value.Object) string {
	for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
		if d := p.GetOwnDescriptor(value.SymToStringTag.Key); d != nil {
			if d.Value.Kind() == value.KindString {
				return d.Value.Str()
			}
			break
		}
	}
	switch {
	case o.RegExpData() != nil:
		return "RegExp"
	case o.TypedArrayData() != nil:
		return CtorName(o)
	}
	switch n := CtorName(o); n { // which have no tag
	case "Date", "Number", "String", "Boolean":
		if o.Data != nil {
			return n
		}
	}
	return "Object"
}

// CtorName is the class name V8 prints for an object.
func CtorName(o *value.Object) string {
	if o.ProxyData() != nil {
		return "Object"
	}
	for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
		if d := p.GetOwnDescriptor("constructor"); d != nil && d.Value.Kind() == value.KindFunction {
			if n := d.Value.Fn().Name; n != "" {
				return n
			}
		}
	}
	return "Object"
}

// KeyName renders a property key for an error message.
func KeyName(h Host, key string) string {
	if s, ok := strings.CutPrefix(key, value.HiddenPrefix); ok {
		return s
	}
	if value.IsSymbolKey(key) {
		return KeyValue(h, key).ToString()
	}
	return key
}

// --- Conversions ---

// ToPrimitive converts an object to a primitive; hint is "default", "number"
// or "string".
func ToPrimitive(ctx Ctx, h Host, v V, hint string) (V, error) {
	if !v.IsObject() {
		return v, nil
	}
	f, err := Get(ctx, h, v, value.SymToPrimitive.Key, v)
	if err != nil {
		return V{}, err
	}
	if !f.IsNullish() {
		if !f.IsCallable() {
			return V{}, Throw(h, "TypeError", "%s is not a function", Describe(f))
		}
		r, err := h.Call(ctx, f, v, []V{value.FromString(hint)})
		if err != nil || !r.IsObject() {
			return r, err
		}
		return V{}, Throw(h, "TypeError", "Cannot convert object to primitive value")
	}
	names := [2]string{"valueOf", "toString"}
	if hint == "string" {
		names = [2]string{"toString", "valueOf"}
	}
	for _, n := range names {
		f, err := Get(ctx, h, v, n, v)
		if err != nil {
			return V{}, err
		}
		if f.IsCallable() {
			r, err := h.Call(ctx, f, v, nil)
			if err != nil || !r.IsObject() {
				return r, err
			}
		}
	}
	return V{}, Throw(h, "TypeError", "Cannot convert object to primitive value")
}

// ToNumeric returns a Smi, Number or BigInt.
func ToNumeric(ctx Ctx, h Host, v V) (V, error) {
	switch v.Kind() {
	case value.KindSmi, value.KindNumber, value.KindBigInt:
		return v, nil
	case value.KindSymbol:
		return V{}, Throw(h, "TypeError", "Cannot convert a Symbol value to a number")
	case value.KindObject, value.KindArray, value.KindFunction:
		p, err := ToPrimitive(ctx, h, v, "number")
		if err != nil {
			return V{}, err
		}
		return ToNumeric(ctx, h, p)
	}
	return value.NumberValue(v.ToNumber()), nil
}

// ToNumber implements ToNumber.
func ToNumber(ctx Ctx, h Host, v V) (float64, error) {
	if v.Kind() == value.KindSmi {
		return float64(v.Int()), nil
	}
	n, err := ToNumeric(ctx, h, v)
	if err != nil {
		return 0, err
	}
	if n.Kind() == value.KindBigInt {
		return 0, Throw(h, "TypeError", "Cannot convert a BigInt value to a number")
	}
	return n.ToNumber(), nil
}

// ToStr implements ToString.
func ToStr(ctx Ctx, h Host, v V) (string, error) {
	switch v.Kind() {
	case value.KindString:
		return v.Str(), nil
	case value.KindSymbol:
		return "", Throw(h, "TypeError", "Cannot convert a Symbol value to a string")
	case value.KindObject, value.KindArray, value.KindFunction:
		p, err := ToPrimitive(ctx, h, v, "string")
		if err != nil {
			return "", err
		}
		return ToStr(ctx, h, p)
	}
	return v.ToString(), nil
}

// ToStrV is ToStr for callers that go on with a value. A string stays the value
// it is, which knows whether it is ASCII: to find out takes a look at all of it.
func ToStrV(ctx Ctx, h Host, v V) (V, error) {
	if v.Kind() == value.KindString {
		return v, nil
	}
	s, err := ToStr(ctx, h, v)
	if err != nil {
		return V{}, err
	}
	return value.FromString(s), nil
}

// ToKey implements ToPropertyKey.
func ToKey(ctx Ctx, h Host, v V) (string, error) {
	switch v.Kind() {
	case value.KindString:
		return v.Str(), nil
	case value.KindSmi:
		return h.Shapes().IndexKey(int(v.Int())), nil
	case value.KindSymbol:
		s := v.Sym()
		if m := h.Shapes().Symbols; m[s.Key] != s {
			m[s.Key] = s
		}
		return s.Key, nil
	case value.KindObject, value.KindArray, value.KindFunction:
		p, err := ToPrimitive(ctx, h, v, "string")
		if err != nil {
			return "", err
		}
		return ToKey(ctx, h, p)
	}
	return v.ToString(), nil
}

// KeyValue is the string or symbol that a property key stands for.
func KeyValue(h Host, key string) V {
	if value.IsSymbolKey(key) {
		if s := h.Shapes().Symbols[key]; s != nil {
			return value.FromSymbol(s)
		}
	}
	return value.FromString(key)
}

// ToInt implements ToIntegerOrInfinity.
func ToInt(ctx Ctx, h Host, v V) (float64, error) {
	if v.Kind() == value.KindSmi {
		return float64(v.Int()), nil
	}
	f, err := ToNumber(ctx, h, v)
	if err != nil || f != f {
		return 0, err
	}
	return math.Trunc(f) + 0, nil
}

// ToLength implements ToLength.
func ToLength(ctx Ctx, h Host, v V) (int, error) {
	f, err := ToInt(ctx, h, v)
	if err != nil || f <= 0 {
		return 0, err
	}
	return int(min(f, 1<<53-1)), nil
}

// ToIndex implements ToIndex; msg is the RangeError's text.
func ToIndex(ctx Ctx, h Host, v V, msg string) (int, error) {
	f, err := ToInt(ctx, h, v)
	if err != nil {
		return 0, err
	}
	if f < 0 || f > 1<<53-1 {
		return 0, Throw(h, "RangeError", "%s", msg)
	}
	return int(f), nil
}

// ToBig implements ToBigInt.
func ToBig(ctx Ctx, h Host, v V) (*big.Int, error) {
	p, err := ToPrimitive(ctx, h, v, "number")
	if err != nil {
		return nil, err
	}
	switch p.Kind() {
	case value.KindBigInt:
		return p.Big(), nil
	case value.KindBool:
		if p.Bool() {
			return big.NewInt(1), nil
		}
		return new(big.Int), nil
	case value.KindString:
		if b, ok := value.ParseBigIntString(p.Str()); ok {
			return b, nil
		}
		return nil, Throw(h, "SyntaxError", "Cannot convert %s to a BigInt", p.Str())
	}
	return nil, Throw(h, "TypeError", "Cannot convert %s to a BigInt", p.ToString())
}

// ToObj implements ToObject.
func ToObj(h Host, v V) (V, error) {
	switch v.Kind() {
	case value.KindUndefined, value.KindNull:
		return V{}, Throw(h, "TypeError", "Cannot convert undefined or null to object")
	case value.KindObject, value.KindArray, value.KindFunction:
		return v, nil
	}
	o := value.NewObject(h.Shapes(), protoOfPrim(h, v))
	b := v
	o.Data = &b
	o.Exotic = v.Kind() == value.KindString
	return value.FromObject(o), nil
}

func protoOfPrim(h Host, v V) *value.Object {
	switch v.Kind() {
	case value.KindString:
		return h.StringProto()
	case value.KindSmi, value.KindNumber:
		return h.NumberProto()
	case value.KindBool:
		return h.BoolProto()
	case value.KindSymbol:
		return h.SymbolProto()
	case value.KindBigInt:
		return h.BigIntProto()
	}
	return nil
}

// --- Internal methods ---

func data(v V, f value.PropFlags) *Desc {
	return &Desc{HasValue: true, Value: v, HasWritable: true, Writable: f&value.Writable != 0,
		HasEnumerable: true, Enumerable: f&value.Enumerable != 0, HasConfigurable: true, Configurable: f&value.Configurable != 0}
}

func arrayFlags(a *value.Array) value.PropFlags {
	switch {
	case a.Frozen:
		return value.Enumerable
	case a.Sealed:
		return value.Enumerable | value.Writable
	}
	return value.DefaultFlags
}

// numericKey reports whether key is a canonical numeric string, as integer
// index i (-1 if it is numeric but no valid index).
func numericKey(key string) (i int, ok bool) {
	if n, ok := value.ParseIndex(key); ok {
		return n, true
	}
	if key == "" || value.IsSymbolKey(key) {
		return 0, false
	}
	if c := key[0]; c != '-' && c != 'I' && c != 'N' && (c < '0' || c > '9') {
		return 0, false
	}
	if key == "-0" {
		return -1, true
	}
	f := value.StringToNumber(key)
	if value.NumberToString(f) != key {
		return 0, false
	}
	if f >= 0 && f < 1<<53 && f == math.Trunc(f) {
		return int(f), true
	}
	return -1, true
}

// exoticOwn handles getOwnProperty for exotic objects. handled means that
// ordinary properties need not be looked at.
func exoticOwn(ctx Ctx, h Host, o *value.Object, key string) (d *Desc, handled bool, err error) {
	switch {
	case o.ProxyData() != nil:
		d, err = proxyGetOwn(ctx, h, o, key)
		return d, true, err
	case o.ArrOwner != nil:
		a := o.ArrOwner
		if key == "length" {
			f := value.Writable
			if a.LenRO {
				f = 0
			}
			return data(value.NumberValue(float64(a.Len())), f), true, nil
		}
		if i, ok := value.ParseIndex(key); ok && !a.Slow {
			if v, ok := a.GetOwn(i); ok {
				return data(v, arrayFlags(a)), true, nil
			}
			return nil, true, nil
		}
	case o.TypedArrayData() != nil:
		if i, ok := numericKey(key); ok {
			if i < 0 || i >= o.TypedArrayData().Len() {
				return nil, true, nil
			}
			f := value.DefaultFlags
			if o.TypedArrayData().Buffer.Immutable {
				f = value.Enumerable
			}
			return data(o.TypedArrayData().GetElement(i), f), true, nil
		}
	case o.Boxed() != nil && o.Boxed().Kind() == value.KindString:
		if key == "length" {
			return data(value.Smi(int32(o.Boxed().StrLen())), 0), true, nil
		}
		if i, ok := value.ParseIndex(key); ok {
			if c, ok := o.Boxed().StrUnit(i); ok {
				return data(value.FromString(value.UnitString(c)), value.Enumerable), true, nil
			}
		}
	default:
		if l := legacyOf(o); l != nil {
			return legacyOwn(ctx, l, o, key)
		}
		switch m := o.Data.(type) {
		case *MappedArgs:
			if v, ok := m.get(key); ok {
				if d := o.GetOwnDescriptor(key); d != nil {
					d.Value = v
					return d, true, nil
				}
			}
		case *value.Namespace:
			p, handled, err := nsVar(m, key)
			if p == nil {
				return nil, handled, err
			}
			v := p.Deref()
			if v.Kind() == value.KindHole {
				return nil, true, throwName(h, key)
			}
			return data(v, value.Writable|value.Enumerable), true, nil
		case *value.Named:
			if value.IsSymbolKey(key) || o.Shape.Lookup(key) >= 0 {
				return nil, false, nil
			}
			if v, ok, err := m.Get(ctx, key); ok || err != nil {
				return data(v, value.Writable|value.Configurable), true, err
			}
		}
	}
	return nil, false, nil
}

// nsVar finds the variable behind a property of a module namespace, running
// the module first if it is deferred. Only symbols are not handled.
func nsVar(n *value.Namespace, key string) (p *V, handled bool, err error) {
	if value.IsSymbolKey(key) {
		return nil, false, nil
	}
	// A deferred namespace is not a thenable: "then" is an ordinary absent
	// property and does not run the module.
	if n.Deferred && key == "then" {
		return nil, false, nil
	}
	if n.Ready != nil {
		if err := n.Ready(); err != nil {
			return nil, true, err
		}
	}
	return n.Vars[key], true, nil
}

// MappedArgs connects an arguments object to the parameters it aliases.
type MappedArgs struct {
	Env   *value.Env
	Slots []int // Env slot of argument i, -1 when not aliased
}

func (m *MappedArgs) slot(key string) int {
	if i, ok := value.ParseIndex(key); ok && i < len(m.Slots) {
		return m.Slots[i]
	}
	return -1
}

func (m *MappedArgs) get(key string) (V, bool) {
	if s := m.slot(key); s >= 0 {
		return m.Env.Slots[s], true
	}
	return V{}, false
}

func (m *MappedArgs) unmap(key string) {
	if i, ok := value.ParseIndex(key); ok && i < len(m.Slots) {
		m.Slots[i] = -1
	}
}

// GetOwn implements [[GetOwnProperty]].
func GetOwn(ctx Ctx, h Host, v V, key string) (*Desc, error) {
	o := v.Object(h.Shapes())
	if o == nil {
		return nil, nil
	}
	if o.Exotic {
		if d, ok, err := exoticOwn(ctx, h, o, key); ok || err != nil {
			return d, err
		}
	}
	return o.GetOwnDescriptor(key), nil
}

// HasOwn implements HasOwnProperty.
func HasOwn(ctx Ctx, h Host, v V, key string) (bool, error) {
	d, err := GetOwn(ctx, h, v, key)
	return d != nil, err
}

func callGetter(ctx Ctx, h Host, a *value.Accessor, recv V) (V, error) {
	if a.Get.Kind() == value.KindUndefined {
		return V{}, nil
	}
	if f := a.Get.Fn(); f != nil && f.Quick != nil {
		if v, ok := f.Quick(recv, nil); ok {
			return v, nil
		}
	}
	return h.Call(ctx, a.Get, recv, nil)
}

// Get implements [[Get]] on an object, or on the prototype of a primitive.
func Get(ctx Ctx, h Host, v V, key string, recv V) (V, error) {
	var o *value.Object
	switch v.Kind() {
	case value.KindObject:
		o = v.Obj()
	case value.KindArray:
		a := v.Arr()
		if key == "length" {
			return value.NumberValue(float64(a.Len())), nil
		}
		if c := key[:min(1, len(key))]; c >= "0" && c <= "9" && !a.Slow {
			if i, ok := value.ParseIndex(key); ok {
				if x, ok := a.GetOwn(i); ok {
					return x, nil
				}
				o = a.Proto
				break
			}
		}
		if o = a.Props; o == nil {
			o = a.Proto
		}
	case value.KindFunction:
		o = v.Fn().Own(h.Shapes())
	case value.KindString:
		if key == "length" {
			return value.Smi(int32(v.StrLen())), nil
		}
		if i, ok := value.ParseIndex(key); ok {
			if c, ok := v.StrUnit(i); ok {
				return value.FromString(value.UnitString(c)), nil
			}
		}
		o = h.StringProto()
	case value.KindUndefined, value.KindNull:
		return V{}, Throw(h, "TypeError", "Cannot read properties of %s (reading '%s')", v.ToString(), KeyName(h, key))
	default:
		o = protoOfPrim(h, v)
	}
	if o != nil {
		if p, i, ok := o.Find(key); ok {
			if p == nil {
				return V{}, nil
			}
			x := p.Slots[i]
			if x.Kind() == value.KindAccessor {
				return callGetter(ctx, h, x.Acc(), recv)
			}
			return x, nil
		}
	}
	for ; o != nil; o = o.Proto {
		if o.Exotic {
			if o.ProxyData() != nil {
				return proxyGet(ctx, h, o, key, recv)
			}
			if n, ok := o.Data.(*value.Namespace); ok {
				if p, handled, err := nsVar(n, key); err != nil {
					return V{}, err
				} else if p != nil {
					if v := p.Deref(); v.Kind() != value.KindHole {
						return v, nil
					}
					return V{}, throwName(h, key)
				} else if handled {
					return V{}, nil
				}
			}
			d, ok, err := exoticOwn(ctx, h, o, key)
			if err != nil {
				return V{}, err
			}
			if d != nil {
				return d.Value, nil
			}
			if ok {
				if o.TypedArrayData() != nil {
					return V{}, nil
				}
				continue
			}
		}
		if i := o.Shape.Lookup(key); i >= 0 {
			x := o.Slots[i]
			if x.Kind() == value.KindAccessor {
				return callGetter(ctx, h, x.Acc(), recv)
			}
			return x, nil
		}
	}
	return V{}, nil
}

// GetV reads v[key] for any v.
func GetV(ctx Ctx, h Host, v V, key string) (V, error) { return Get(ctx, h, v, key, v) }

// Has implements [[HasProperty]].
func Has(ctx Ctx, h Host, v V, key string) (bool, error) {
	o := v.Object(h.Shapes())
	if o != nil {
		if p, _, ok := o.Find(key); ok {
			return p != nil, nil
		}
	}
	for ; o != nil; o = o.Proto {
		if o.Exotic {
			if o.ProxyData() != nil {
				return proxyHas(ctx, h, o, key)
			}
			if n, ok := o.Data.(*value.Namespace); ok {
				if p, handled, err := nsVar(n, key); handled {
					return p != nil, err
				}
			}
			d, ok, err := exoticOwn(ctx, h, o, key)
			if d != nil || err != nil {
				return d != nil, err
			}
			if ok {
				if o.TypedArrayData() != nil {
					return false, nil
				}
				continue
			}
		}
		if o.Shape.Lookup(key) >= 0 {
			return true, nil
		}
	}
	return false, nil
}

// Set implements [[Set]]. The result is false when the property may not be
// written, which strict code turns into a TypeError.
func Set(ctx Ctx, h Host, v V, key string, val V, recv V) (bool, error) {
	var start *value.Object
	if v.IsObject() {
		start = v.Object(h.Shapes())
	} else {
		if v.IsNullish() {
			return false, Throw(h, "TypeError", "Cannot set properties of %s (setting '%s')", v.ToString(), KeyName(h, key))
		}
		if v.Kind() == value.KindString {
			if d, _, _ := exoticOwn(ctx, h, &value.Object{Data: &v}, key); d != nil {
				return false, nil
			}
		}
		start = protoOfPrim(h, v)
	}
	same := v.IsObject() && value.StrictEqual(v, recv)
	o := start
	if o != nil {
		if p, i, ok := o.Find(key); ok {
			if p != nil {
				f := p.Shape.Flags(i)
				if f&value.AccessorProp != 0 {
					set := p.Slots[i].Acc().Set
					if set.Kind() == value.KindUndefined {
						if own := p.Slots[i].Acc().Own; own != "" && recv.Kind() == value.KindObject && h.FromHost() {
							recv.Obj().Define(own, val, value.HiddenFlags)
							return true, nil
						}
						return false, nil
					}
					_, err := h.Call(ctx, set, recv, []V{val})
					return true, err
				}
				if f&value.Writable == 0 {
					return false, nil
				}
				if p == o && same {
					o.Slots[i] = val
					return true, nil
				}
			}
			o = nil
		}
	}
	for ; o != nil; o = o.Proto {
		var d *Desc
		if o.Exotic {
			if o.ProxyData() != nil {
				return proxySet(ctx, h, o, key, val, recv)
			}
			if _, ok := o.Data.(*value.Namespace); ok {
				return false, nil
			}
			if l := legacyOf(o); l != nil && o == start && same {
				if done, ok, err := legacySet(ctx, h, l, o, key, val); done {
					return ok, err
				}
				if o.Shape.Lookup(key) < 0 {
					continue
				}
			}
			if ta := o.TypedArrayData(); ta != nil {
				if i, ok := numericKey(key); ok {
					if recv.Kind() == value.KindObject && recv.Obj() == o {
						return true, SetTyped(ctx, h, ta, i, val)
					}
					if i < 0 || i >= ta.Len() {
						return true, nil
					}
				}
			}
			var ok bool
			var err error
			if d, ok, err = exoticOwn(ctx, h, o, key); err != nil {
				return false, err
			}
			if d != nil && o == start && same && d.Writable && d.HasWritable {
				if a := o.ArrOwner; a != nil {
					if key == "length" {
						return setArrayLength(ctx, h, a, val)
					}
					i, _ := value.ParseIndex(key)
					a.SetIndex(i, val)
					return true, nil
				}
			}
			if ok && d == nil {
				continue
			}
		}
		if d == nil {
			i := o.Shape.Lookup(key)
			if i < 0 {
				continue
			}
			f := o.Shape.Flags(i)
			if o == start && same && f&value.Writable != 0 {
				o.Slots[i] = val
				return true, nil
			}
			d = o.GetOwnDescriptor(key)
		}
		if d.IsAccessor() {
			if d.Set.Kind() == value.KindUndefined {
				return false, nil
			}
			_, err := h.Call(ctx, d.Set, recv, []V{val})
			return true, err
		}
		if !d.Writable {
			return false, nil
		}
		break
	}
	if !recv.IsObject() {
		return false, nil
	}
	ro := recv.Object(h.Shapes())
	if !ro.Exotic {
		if i := ro.Shape.Lookup(key); i >= 0 {
			f := ro.Shape.Flags(i)
			if f&value.AccessorProp != 0 || f&value.Writable == 0 {
				return false, nil
			}
			ro.Slots[i] = val
			return true, nil
		}
		return ro.Set(key, val) >= 0, nil
	}
	if a := ro.ArrOwner; a != nil && a.Plain() && !a.NoExt {
		if i, ok := value.ParseIndex(key); ok {
			a.SetIndex(i, val)
			return true, nil
		}
	}
	d, err := GetOwn(ctx, h, recv, key)
	if err != nil {
		return false, err
	}
	if d != nil {
		if d.IsAccessor() || !d.Writable {
			return false, nil
		}
		return DefineOwn(ctx, h, recv, key, Desc{HasValue: true, Value: val})
	}
	return DefineOwn(ctx, h, recv, key, *data(val, value.DefaultFlags))
}

// Put is Set for code that throws when the property cannot be written.
func Put(ctx Ctx, h Host, v V, key string, val V) error {
	ok, err := Set(ctx, h, v, key, val, v)
	if err == nil && !ok {
		return setError(ctx, h, v, key)
	}
	return err
}

func setError(ctx Ctx, h Host, v V, key string) error {
	if !v.IsObject() {
		if v.Kind() == value.KindString && key == "length" {
			return Throw(h, "TypeError", "Cannot assign to read only property 'length' of string '%s'", v.ToString())
		}
		return Throw(h, "TypeError", "Cannot create property '%s' on %s '%s'", KeyName(h, key), v.Typeof(), v.ToString())
	}
	if v.Kind() == value.KindObject && v.Obj().Exotic {
		if l := legacyOf(v.Obj()); l != nil {
			if err := legacyRefuses(ctx, h, l, v.Obj(), key); err != nil {
				return err
			}
		}
	}
	for p := v; p.IsObject(); {
		if p.Kind() == value.KindObject {
			if n, ok := p.Obj().Data.(*value.Namespace); ok && !value.IsSymbolKey(key) {
				if n.Vars[key] == nil {
					break
				}
				return Throw(h, "TypeError", "Cannot assign to read only property '%s' of object '[object Module]'", key)
			}
		}
		d, err := GetOwn(ctx, h, p, key)
		if err != nil {
			return err
		}
		if d != nil {
			if d.IsAccessor() {
				return Throw(h, "TypeError", "Cannot set property %s of %s which has only a getter", KeyName(h, key), Describe(p))
			}
			if !d.Writable {
				if p.Kind() == value.KindObject && p.Obj() == h.Global() {
					// In Chromium window, document and top have getters.
					return Throw(h, "TypeError", "Cannot set property %s of #<Window> which has only a getter", KeyName(h, key))
				}
				kind := "object"
				if v.Kind() == value.KindArray {
					kind = "object"
					return Throw(h, "TypeError", "Cannot assign to read only property '%s' of object '[object Array]'", KeyName(h, key))
				}
				if v.Kind() == value.KindFunction {
					kind = "function"
				}
				return Throw(h, "TypeError", "Cannot assign to read only property '%s' of %s '%s'", KeyName(h, key), kind, Describe(v))
			}
			break
		}
		if v.Kind() == value.KindObject && v.Obj().ProxyData() != nil {
			return Throw(h, "TypeError", "'set' on proxy: trap returned falsish for property '%s'", KeyName(h, key))
		}
		if p, err = GetProto(ctx, h, p); err != nil {
			return err
		}
	}
	if v.Kind() == value.KindObject && v.Obj().ProxyData() != nil {
		return Throw(h, "TypeError", "'set' on proxy: trap returned falsish for property '%s'", KeyName(h, key))
	}
	return Throw(h, "TypeError", "Cannot add property %s, object is not extensible", KeyName(h, key))
}

// SetTyped writes a typed array element, converting the value first.
func SetTyped(ctx Ctx, h Host, ta *value.JSTypedArray, i int, val V) error {
	if ta.IsBig() {
		b, err := ToBig(ctx, h, val)
		if err != nil {
			return err
		}
		val = value.FromBigInt(b)
	} else if !val.IsNumeric() {
		f, err := ToNumber(ctx, h, val)
		if err != nil {
			return err
		}
		val = value.FromNumber(f)
	}
	if !ta.Buffer.Immutable {
		ta.SetElement(i, val)
	}
	return nil
}

func setArrayLength(ctx Ctx, h Host, a *value.Array, val V) (bool, error) {
	n := 0
	if val.Kind() == value.KindSmi && val.Int() >= 0 {
		n = int(val.Int())
	} else {
		u, err := ToNumber(ctx, h, val)
		if err != nil {
			return false, err
		}
		n64 := uint32(value.ToInt32(u))
		f, err := ToNumber(ctx, h, val)
		if err != nil {
			return false, err
		}
		if float64(n64) != f {
			return false, Throw(h, "RangeError", "Invalid array length")
		}
		n = int(n64)
	}
	if a.LenRO {
		return n == a.Len(), nil
	}
	if a.Sealed && n < a.Len() {
		a.MakeSlow()
	}
	return a.SetLen(n), nil
}

// compatible is ValidateAndApplyPropertyDescriptor without the applying.
func compatible(ext bool, d *Desc, cur *Desc) bool {
	if cur == nil {
		return ext
	}
	if !cur.Configurable {
		if d.HasConfigurable && d.Configurable || d.HasEnumerable && d.Enumerable != cur.Enumerable {
			return false
		}
		data := d.HasValue || d.HasWritable
		if (d.IsAccessor() || data) && d.IsAccessor() != cur.IsAccessor() {
			return false
		}
		if cur.IsAccessor() {
			if d.HasGet && !value.SameValue(d.Get, cur.Get) || d.HasSet && !value.SameValue(d.Set, cur.Set) {
				return false
			}
		} else if !cur.Writable {
			if d.HasWritable && d.Writable || d.HasValue && !value.SameValue(d.Value, cur.Value) {
				return false
			}
		}
	}
	return true
}

// complete fills in what d leaves out, from cur or the defaults.
func complete(d Desc, cur *Desc) Desc {
	if cur == nil {
		cur = &Desc{}
	}
	if !d.HasEnumerable {
		d.Enumerable = cur.Enumerable
	}
	if !d.HasConfigurable {
		d.Configurable = cur.Configurable
	}
	if !d.IsAccessor() && (d.HasValue || d.HasWritable || !cur.IsAccessor()) {
		if cur.IsAccessor() {
			cur = &Desc{}
		}
		if !d.HasValue {
			d.Value, d.HasValue = cur.Value, true
		}
		if !d.HasWritable {
			d.Writable = cur.Writable
		}
	} else if !d.IsAccessor() {
		d.HasGet, d.Get, d.HasSet, d.Set = true, cur.Get, true, cur.Set
	}
	return d
}

// DefineOwn implements [[DefineOwnProperty]].
func DefineOwn(ctx Ctx, h Host, v V, key string, d Desc) (bool, error) {
	o := v.Object(h.Shapes())
	if o.Exotic {
		switch {
		case o.ProxyData() != nil:
			return proxyDefine(ctx, h, o, key, d)
		case o.ArrOwner != nil:
			return defineArray(ctx, h, o.ArrOwner, key, d)
		case o.TypedArrayData() != nil:
			if i, ok := numericKey(key); ok {
				ta := o.TypedArrayData()
				if i < 0 || i >= ta.Len() || d.HasConfigurable && !d.Configurable != ta.Buffer.Immutable || d.HasEnumerable && !d.Enumerable ||
					d.IsAccessor() || d.HasWritable && !d.Writable != ta.Buffer.Immutable {
					return false, nil
				}
				if d.HasValue {
					if ta.Buffer.Immutable {
						return value.SameValue(d.Value, ta.GetElement(i)), nil
					}
					return true, SetTyped(ctx, h, ta, i, d.Value)
				}
				return true, nil
			}
		case o.Boxed() != nil:
			if cur, ok, _ := exoticOwn(ctx, h, o, key); ok {
				return compatible(!o.NoExt, &d, cur), nil
			}
		default:
			if l := legacyOf(o); l != nil {
				if err := legacyRefuses(ctx, h, l, o, key); err != nil {
					return false, err
				}
				if i, ok := value.ParseIndex(key); ok {
					return true, l.Set(ctx, o, i, d.Value)
				}
			}
			if _, ok := o.Data.(*value.Namespace); ok {
				cur, handled, err := exoticOwn(ctx, h, o, key)
				if err != nil {
					return false, err
				}
				if handled {
					return cur != nil && !d.IsAccessor() && !(d.HasConfigurable && d.Configurable) && !(d.HasEnumerable && !d.Enumerable) &&
						!(d.HasWritable && !d.Writable) && !(d.HasValue && !value.SameValue(d.Value, cur.Value)), nil
				}
			}
			if m, ok := o.Data.(*MappedArgs); ok {
				if s := m.slot(key); s >= 0 {
					cur, _, _ := exoticOwn(ctx, h, o, key)
					if !compatible(!o.NoExt, &d, cur) {
						return false, nil
					}
					full := complete(d, cur)
					o.DefineProperty(key, full)
					if d.IsAccessor() {
						m.unmap(key)
					} else {
						if d.HasValue {
							m.Env.Slots[s] = d.Value
						}
						if d.HasWritable && !d.Writable {
							m.unmap(key)
						}
					}
					return true, nil
				}
			}
		}
	}
	cur := o.GetOwnDescriptor(key)
	if !compatible(!o.NoExt, &d, cur) {
		return false, nil
	}
	o.DefineProperty(key, complete(d, cur))
	return true, nil
}

func defineArray(ctx Ctx, h Host, a *value.Array, key string, d Desc) (bool, error) {
	if key == "length" {
		if d.HasValue {
			// The value is converted before anything is checked.
			tmp := value.NewArrayLen(a.Len(), nil)
			if _, err := setArrayLength(ctx, h, tmp, d.Value); err != nil {
				return false, err
			}
			d.Value = value.NumberValue(float64(tmp.Len()))
			f := value.Writable
			if a.LenRO {
				f = 0
			}
			if !compatible(true, &d, data(value.NumberValue(float64(a.Len())), f)) {
				return false, nil
			}
			ok := true
			if tmp.Len() != a.Len() {
				if a.Sealed && tmp.Len() < a.Len() {
					a.MakeSlow()
				}
				ok = a.SetLen(tmp.Len())
			}
			if d.HasWritable && !d.Writable {
				a.LenRO = true
			}
			return ok, nil
		}
		f := value.Writable
		if a.LenRO {
			f = 0
		}
		if !compatible(true, &d, data(value.NumberValue(float64(a.Len())), f)) {
			return false, nil
		}
		if d.HasWritable && !d.Writable {
			a.LenRO = true
		}
		return true, nil
	}
	i, isIndex := value.ParseIndex(key)
	if !isIndex {
		o := a.Own()
		cur := o.GetOwnDescriptor(key)
		if !compatible(!a.NoExt, &d, cur) {
			return false, nil
		}
		o.DefineProperty(key, complete(d, cur))
		return true, nil
	}
	if i >= a.Len() && a.LenRO {
		return false, nil
	}
	var cur *Desc
	if a.Slow {
		cur = a.Props.GetOwnDescriptor(key)
	} else if v, ok := a.GetOwn(i); ok {
		cur = data(v, arrayFlags(a))
	}
	if !compatible(!a.NoExt, &d, cur) {
		return false, nil
	}
	full := complete(d, cur)
	if !a.Slow && !full.IsAccessor() && !a.Frozen && !a.Sealed && full.Writable && full.Enumerable && full.Configurable {
		a.SetIndex(i, full.Value)
		return true, nil
	}
	a.MakeSlow()
	a.Props.DefineProperty(key, full)
	if i >= a.Extra {
		a.Extra = i + 1
	}
	return true, nil
}

// CreateData implements CreateDataPropertyOrThrow.
func CreateData(ctx Ctx, h Host, v V, key string, val V) error {
	if v.Kind() == value.KindObject && !v.Obj().Exotic && !v.Obj().NoExt && v.Obj().Shape.Lookup(key) < 0 {
		v.Obj().Set(key, val)
		return nil
	}
	ok, err := DefineOwn(ctx, h, v, key, *data(val, value.DefaultFlags))
	if err == nil && !ok {
		err = Throw(h, "TypeError", "Cannot redefine property: %s", KeyName(h, key))
		if d, _ := GetOwn(ctx, h, v, key); d == nil {
			err = Throw(h, "TypeError", "Cannot add property %s, object is not extensible", KeyName(h, key))
		}
	}
	return err
}

// Delete implements [[Delete]].
func Delete(ctx Ctx, h Host, v V, key string) (bool, error) {
	o := v.Object(h.Shapes())
	if o == nil {
		return true, nil
	}
	if o.Exotic {
		switch {
		case o.ProxyData() != nil:
			return proxyDelete(ctx, h, o, key)
		case o.ArrOwner != nil:
			if key == "length" {
				return false, nil
			}
			if i, ok := value.ParseIndex(key); ok {
				return o.ArrOwner.DeleteIndex(i), nil
			}
		case o.TypedArrayData() != nil:
			if i, ok := numericKey(key); ok {
				return i < 0 || i >= o.TypedArrayData().Len(), nil
			}
		case o.Boxed() != nil:
			if d, _, _ := exoticOwn(ctx, h, o, key); d != nil {
				return false, nil
			}
		default:
			if l := legacyOf(o); l != nil {
				// Elements stay under their names all the same, as in Chromium.
				if d, _, err := legacyOwn(ctx, l, o, key); d != nil || err != nil {
					_, index := value.ParseIndex(key)
					return !index, err
				}
			}
			if n, ok := o.Data.(*value.Namespace); ok {
				if p, handled, err := nsVar(n, key); handled {
					return p == nil, err
				}
			}
			if m, ok := o.Data.(*MappedArgs); ok {
				if !o.Delete(key) {
					return false, nil
				}
				m.unmap(key)
				return true, nil
			}
		}
	}
	return o.Delete(key), nil
}

// OwnKeys implements [[OwnPropertyKeys]]: indices, strings, then symbols.
func OwnKeys(ctx Ctx, h Host, v V) ([]string, error) { return FirstKeys(ctx, h, v, math.MaxInt) }

// FirstKeys is OwnKeys with only the first most elements of an array or a typed array:
// the names of all can take many times the memory that it has.
func FirstKeys(ctx Ctx, h Host, v V, most int) ([]string, error) {
	o := v.Object(h.Shapes())
	var pre []string
	if o.Exotic {
		n := 0
		switch {
		case o.ProxyData() != nil:
			return proxyOwnKeys(ctx, h, o)
		case o.ArrOwner != nil:
			a := o.ArrOwner
			for i := range a.Elements {
				if len(pre) >= most {
					break
				}
				if a.Elements[i].Kind() != value.KindHole {
					pre = append(pre, strconv.Itoa(i))
				}
			}
			keys := o.OwnKeys(true)
			k := 0
			for k < len(keys) {
				if _, ok := value.ParseIndex(keys[k]); !ok {
					break
				}
				k++
			}
			pre = append(pre, keys[:k]...)
			pre = append(pre, "length")
			pre = append(pre, keys[k:]...)
			for _, s := range o.OwnSymbols() {
				pre = append(pre, s.Key)
			}
			return pre, nil
		case o.TypedArrayData() != nil:
			n = min(o.TypedArrayData().Len(), most)
		case o.Boxed() != nil && o.Boxed().Kind() == value.KindString:
			n = o.Boxed().StrLen()
		default:
			if l := legacyOf(o); l != nil {
				var err error
				if pre, err = legacyKeys(ctx, l, o); err != nil {
					return nil, err
				}
			}
			if n, ok := o.Data.(*value.Namespace); ok {
				if n.Ready != nil {
					if err := n.Ready(); err != nil {
						return nil, err
					}
				}
				if n.Deferred {
					for _, name := range n.Names {
						if name != "then" {
							pre = append(pre, name)
						}
					}
				} else {
					pre = append(pre, n.Names...)
				}
			}
		}
		for i := 0; i < n; i++ {
			pre = append(pre, strconv.Itoa(i))
		}
	}
	keys := o.OwnKeys(true)
	if pre != nil {
		keys = append(pre, keys...)
	}
	if o.Boxed() != nil && o.Boxed().Kind() == value.KindString {
		k := 0
		for k < len(keys) {
			if _, ok := value.ParseIndex(keys[k]); !ok {
				break
			}
			k++
		}
		keys = append(keys[:k:k], append([]string{"length"}, keys[k:]...)...)
	}
	for _, s := range o.OwnSymbols() {
		keys = append(keys, s.Key)
	}
	return keys, nil
}

// GetProto implements [[GetPrototypeOf]]; the result is an object or null.
func GetProto(ctx Ctx, h Host, v V) (V, error) {
	o := v.Object(h.Shapes())
	if o == nil {
		o = protoOfPrim(h, v)
		return o.Self(), nil
	}
	if o.ProxyData() != nil {
		return proxyGetProto(ctx, h, o)
	}
	return o.Proto.Self(), nil
}

// SetProto implements [[SetPrototypeOf]]; p is an object or null.
func SetProto(ctx Ctx, h Host, v, p V) (bool, error) {
	o := v.Object(h.Shapes())
	if o.ProxyData() != nil {
		return proxySetProto(ctx, h, o, p)
	}
	po := p.Object(h.Shapes())
	if o.Proto == po {
		return true, nil
	}
	if o.NoExt || o.ImmutableProto || (o.ArrOwner != nil && o.ArrOwner.NoExt) {
		return false, nil
	}
	for q := po; q != nil && q.ProxyData() == nil; q = q.Proto {
		if q == o {
			return false, nil
		}
	}
	if o.ArrOwner != nil {
		o.ArrOwner.SetProto(po)
	}
	o.Proto = po
	o.Moved()
	return true, nil
}

// IsExtensible implements [[IsExtensible]].
func IsExtensible(ctx Ctx, h Host, v V) (bool, error) {
	o := v.Object(h.Shapes())
	if o.ProxyData() != nil {
		return proxyIsExtensible(ctx, h, o)
	}
	return !o.NoExt && (o.ArrOwner == nil || !o.ArrOwner.NoExt), nil
}

// PreventExtensions implements [[PreventExtensions]].
func PreventExtensions(ctx Ctx, h Host, v V) (bool, error) {
	o := v.Object(h.Shapes())
	if o.ProxyData() != nil {
		return proxyPreventExtensions(ctx, h, o)
	}
	if ta := o.TypedArrayData(); ta != nil && (ta.Track || ta.Buffer.Growable && !ta.Buffer.Shared) {
		return false, nil
	}
	if o.KeepsExt {
		return false, nil
	}
	o.NoExt = true
	if o.ArrOwner != nil {
		o.ArrOwner.NoExt = true
	}
	return true, nil
}

// GetMethod implements GetMethod.
func GetMethod(ctx Ctx, h Host, v V, key string) (V, error) {
	f, err := Get(ctx, h, v, key, v)
	if err != nil || f.IsNullish() {
		return V{}, err
	}
	if !f.IsCallable() {
		return V{}, Throw(h, "TypeError", "%s is not a function", Describe(f))
	}
	return f, nil
}

// IteratorMethod returns v[Symbol.iterator] for the function called name,
// whose first argument v is; undefined if v has none.
func IteratorMethod(ctx Ctx, h Host, v V, name string) (V, error) {
	f, err := Get(ctx, h, v, value.SymIterator.Key, v)
	if err != nil || f.IsNullish() {
		return V{}, err
	}
	if !f.IsCallable() {
		return V{}, Throw(h, "TypeError", "%s requires that the property of the first argument, items[Symbol.iterator], when exists, be a function", name)
	}
	return f, nil
}

// --- Proxies ---

// Far is an object of another Isolate, as an object that stands for it here
// sees it. What goes in and comes out belongs to the Isolate that asks.
type Far interface {
	Get(ctx Ctx, key string, recv V) (V, error)
	Set(ctx Ctx, key string, val, recv V) (bool, error)
	Has(ctx Ctx, key string) (bool, error)
	Delete(ctx Ctx, key string) (bool, error)
	GetOwn(ctx Ctx, key string) (*Desc, error)
	Define(ctx Ctx, key string, d Desc) (bool, error)
	OwnKeys(ctx Ctx) ([]string, error)
	Proto(ctx Ctx) (V, error)
	SetProto(ctx Ctx, p V) (bool, error)
	IsExtensible(ctx Ctx) (bool, error)
	PreventExtensions(ctx Ctx) (bool, error)
	Call(ctx Ctx, this V, args []V) (V, error)
	Construct(ctx Ctx, args []V, newTarget V) (V, error)
}

// proxyTrap looks up a trap. Unless it fails, the caller has to call Ascend:
// proxies can stand behind each other without end.
func proxyTrap(ctx Ctx, h Host, o *value.Object, name string) (trap, target, handler V, err error) {
	p := o.ProxyData()
	if p.Revoked {
		return trap, target, handler, Throw(h, "TypeError", "Cannot perform '%s' on a proxy that has been revoked", name)
	}
	if err := h.Descend(); err != nil {
		return trap, target, handler, err
	}
	// Looking up the trap can revoke the proxy.
	target, handler = p.Target, p.Handler
	if trap, err = GetMethod(ctx, h, handler, name); err != nil {
		h.Ascend()
	}
	return trap, target, handler, err
}

func proxyGet(ctx Ctx, h Host, o *value.Object, key string, recv V) (V, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Get(ctx, key, recv)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "get")
	if err != nil {
		return V{}, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return Get(ctx, h, t, key, recv)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key), recv})
	if err != nil {
		return V{}, err
	}
	d, err := GetOwn(ctx, h, t, key)
	if err != nil {
		return V{}, err
	}
	if d != nil && !d.Configurable {
		if !d.IsAccessor() && !d.Writable && !value.SameValue(d.Value, r) {
			return V{}, Throw(h, "TypeError", "'get' on proxy: property '%s' is a read-only and non-configurable data property on the proxy target but the proxy did not return its actual value (expected '%s' but got '%s')", KeyName(h, key), Describe(d.Value), Describe(r))
		}
		if d.IsAccessor() && d.Get.Kind() == value.KindUndefined && r.Kind() != value.KindUndefined {
			return V{}, Throw(h, "TypeError", "'get' on proxy: property '%s' is a non-configurable accessor property on the proxy target and does not have a getter function, but the trap did not return 'undefined' (got '%s')", KeyName(h, key), Describe(r))
		}
	}
	return r, nil
}

func proxySet(ctx Ctx, h Host, o *value.Object, key string, val, recv V) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Set(ctx, key, val, recv)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "set")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return Set(ctx, h, t, key, val, recv)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key), val, recv})
	if err != nil || !r.Truthy() {
		return false, err
	}
	d, err := GetOwn(ctx, h, t, key)
	if err != nil {
		return false, err
	}
	if d != nil && !d.Configurable {
		if !d.IsAccessor() && !d.Writable && !value.SameValue(d.Value, val) {
			return false, Throw(h, "TypeError", "'set' on proxy: trap returned truish for property '%s' which exists in the proxy target as a non-configurable and non-writable data property with a different value", KeyName(h, key))
		}
		if d.IsAccessor() && d.Set.Kind() == value.KindUndefined {
			return false, Throw(h, "TypeError", "'set' on proxy: trap returned truish for property '%s' which exists in the proxy target as a non-configurable and non-writable accessor property without a setter", KeyName(h, key))
		}
	}
	return true, nil
}

func proxyHas(ctx Ctx, h Host, o *value.Object, key string) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Has(ctx, key)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "has")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return Has(ctx, h, t, key)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key)})
	if err != nil || r.Truthy() {
		return true, err
	}
	d, err := GetOwn(ctx, h, t, key)
	if err != nil || d == nil {
		return false, err
	}
	if !d.Configurable {
		return false, Throw(h, "TypeError", "'has' on proxy: trap returned falsish for property '%s' which exists in the proxy target as non-configurable", KeyName(h, key))
	}
	ext, err := IsExtensible(ctx, h, t)
	if err == nil && !ext {
		err = Throw(h, "TypeError", "'has' on proxy: trap returned falsish for property '%s' but the proxy target is not extensible", KeyName(h, key))
	}
	return false, err
}

func proxyDelete(ctx Ctx, h Host, o *value.Object, key string) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Delete(ctx, key)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "deleteProperty")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return Delete(ctx, h, t, key)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key)})
	if err != nil || !r.Truthy() {
		return false, err
	}
	d, err := GetOwn(ctx, h, t, key)
	if err != nil || d == nil {
		return true, err
	}
	if !d.Configurable {
		return false, Throw(h, "TypeError", "'deleteProperty' on proxy: trap returned truish for property '%s' which is non-configurable in the proxy target", KeyName(h, key))
	}
	ext, err := IsExtensible(ctx, h, t)
	if err == nil && !ext {
		err = Throw(h, "TypeError", "'deleteProperty' on proxy: trap returned truish for property '%s' but the proxy target is non-extensible", KeyName(h, key))
	}
	return true, err
}

func proxyGetOwn(ctx Ctx, h Host, o *value.Object, key string) (*Desc, error) {
	if value.IsPrivateKey(key) {
		return o.GetOwnDescriptor(key), nil
	}
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.GetOwn(ctx, key)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "getOwnPropertyDescriptor")
	if err != nil {
		return nil, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return GetOwn(ctx, h, t, key)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key)})
	if err != nil {
		return nil, err
	}
	name := KeyName(h, key)
	if !r.IsObject() && r.Kind() != value.KindUndefined {
		return nil, Throw(h, "TypeError", "'getOwnPropertyDescriptor' on proxy: trap returned neither object nor undefined for property '%s'", name)
	}
	td, err := GetOwn(ctx, h, t, key)
	if err != nil {
		return nil, err
	}
	if r.Kind() == value.KindUndefined {
		if td == nil {
			return nil, nil
		}
		if !td.Configurable {
			return nil, Throw(h, "TypeError", "'getOwnPropertyDescriptor' on proxy: trap returned undefined for property '%s' which is non-configurable in the proxy target", name)
		}
		ext, err := IsExtensible(ctx, h, t)
		if err == nil && !ext {
			err = Throw(h, "TypeError", "'getOwnPropertyDescriptor' on proxy: trap returned undefined for property '%s' which exists in the non-extensible proxy target", name)
		}
		return nil, err
	}
	ext, err := IsExtensible(ctx, h, t)
	if err != nil {
		return nil, err
	}
	d, err := ToDesc(ctx, h, r)
	if err != nil {
		return nil, err
	}
	d = complete(d, nil)
	if !compatible(ext, &d, td) {
		return nil, Throw(h, "TypeError", "'getOwnPropertyDescriptor' on proxy: trap returned descriptor for property '%s' that is incompatible with the existing property in the proxy target", name)
	}
	if !d.Configurable && (td == nil || td.Configurable || (!d.IsAccessor() && !d.Writable && td.Writable)) {
		return nil, Throw(h, "TypeError", "'getOwnPropertyDescriptor' on proxy: trap reported non-configurability for property '%s' which is either non-existent or configurable in the proxy target", name)
	}
	d.HasEnumerable, d.HasConfigurable, d.HasWritable = true, true, !d.IsAccessor()
	return &d, nil
}

func proxyDefine(ctx Ctx, h Host, o *value.Object, key string, d Desc) (bool, error) {
	if value.IsPrivateKey(key) {
		o.DefineProperty(key, d)
		return true, nil
	}
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Define(ctx, key, d)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "defineProperty")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return DefineOwn(ctx, h, t, key, d)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, KeyValue(h, key), FromDesc(h, &d)})
	if err != nil || !r.Truthy() {
		return false, err
	}
	name := KeyName(h, key)
	td, err := GetOwn(ctx, h, t, key)
	if err != nil {
		return false, err
	}
	ext, err := IsExtensible(ctx, h, t)
	if err != nil {
		return false, err
	}
	nonConf := d.HasConfigurable && !d.Configurable
	switch {
	case td == nil && !ext:
		return false, Throw(h, "TypeError", "'defineProperty' on proxy: trap returned truish for adding property '%s'  to the non-extensible proxy target", name)
	case td == nil && nonConf:
		return false, Throw(h, "TypeError", "'defineProperty' on proxy: trap returned truish for defining non-configurable property '%s' which is either non-existent or configurable in the proxy target", name)
	case td != nil && !compatible(ext, &d, td):
		return false, Throw(h, "TypeError", "'defineProperty' on proxy: trap returned truish for adding property '%s'  that is incompatible with the existing property in the proxy target", name)
	case td != nil && nonConf && td.Configurable, td != nil && !td.IsAccessor() && !td.Configurable && td.Writable && d.HasWritable && !d.Writable:
		return false, Throw(h, "TypeError", "'defineProperty' on proxy: trap returned truish for defining non-configurable property '%s' which is either non-existent or configurable in the proxy target", name)
	}
	return true, nil
}

func proxyOwnKeys(ctx Ctx, h Host, o *value.Object) ([]string, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.OwnKeys(ctx)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "ownKeys")
	if err != nil {
		return nil, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return OwnKeys(ctx, h, t)
	}
	r, err := h.Call(ctx, trap, hd, []V{t})
	if err != nil {
		return nil, err
	}
	list, err := ListFromArrayLike(ctx, h, r)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(list))
	keys := make([]string, len(list))
	for i, k := range list {
		if k.Kind() != value.KindString && k.Kind() != value.KindSymbol {
			return nil, Throw(h, "TypeError", "%s is not a valid property name", Describe(k))
		}
		keys[i], _ = ToKey(ctx, h, k)
		if seen[keys[i]] {
			return nil, Throw(h, "TypeError", "'ownKeys' on proxy: trap returned duplicate entries")
		}
		seen[keys[i]] = true
	}
	ext, err := IsExtensible(ctx, h, t)
	if err != nil {
		return nil, err
	}
	tk, err := OwnKeys(ctx, h, t)
	if err != nil {
		return nil, err
	}
	for _, k := range tk {
		d, err := GetOwn(ctx, h, t, k)
		if err != nil {
			return nil, err
		}
		if (!ext || d != nil && !d.Configurable) && !seen[k] {
			return nil, Throw(h, "TypeError", "'ownKeys' on proxy: trap result did not include '%s'", KeyName(h, k))
		}
	}
	if !ext && len(keys) != len(tk) {
		return nil, Throw(h, "TypeError", "'ownKeys' on proxy: trap returned extra keys but proxy target is non-extensible")
	}
	return keys, nil
}

func proxyGetProto(ctx Ctx, h Host, o *value.Object) (V, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.Proto(ctx)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "getPrototypeOf")
	if err != nil {
		return V{}, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return GetProto(ctx, h, t)
	}
	r, err := h.Call(ctx, trap, hd, []V{t})
	if err != nil {
		return V{}, err
	}
	if !r.IsObject() && r.Kind() != value.KindNull {
		return V{}, Throw(h, "TypeError", "'getPrototypeOf' on proxy: trap returned neither object nor null")
	}
	ext, err := IsExtensible(ctx, h, t)
	if err != nil || ext {
		return r, err
	}
	tp, err := GetProto(ctx, h, t)
	if err == nil && !value.SameValue(tp, r) {
		err = Throw(h, "TypeError", "'getPrototypeOf' on proxy: proxy target is non-extensible but the trap did not return its actual prototype")
	}
	return r, err
}

func proxySetProto(ctx Ctx, h Host, o *value.Object, p V) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.SetProto(ctx, p)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "setPrototypeOf")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return SetProto(ctx, h, t, p)
	}
	r, err := h.Call(ctx, trap, hd, []V{t, p})
	if err != nil || !r.Truthy() {
		return false, err
	}
	ext, err := IsExtensible(ctx, h, t)
	if err != nil || ext {
		return true, err
	}
	tp, err := GetProto(ctx, h, t)
	if err == nil && !value.SameValue(tp, p) {
		err = Throw(h, "TypeError", "'setPrototypeOf' on proxy: trap returned truish for setting a new prototype on the non-extensible proxy target")
	}
	return true, err
}

func proxyIsExtensible(ctx Ctx, h Host, o *value.Object) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.IsExtensible(ctx)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "isExtensible")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return IsExtensible(ctx, h, t)
	}
	r, err := h.Call(ctx, trap, hd, []V{t})
	if err != nil {
		return false, err
	}
	ext, err := IsExtensible(ctx, h, t)
	if err == nil && ext != r.Truthy() {
		err = Throw(h, "TypeError", "'isExtensible' on proxy: trap result does not reflect extensibility of proxy target (which is '%v')", ext)
	}
	return ext, err
}

func proxyPreventExtensions(ctx Ctx, h Host, o *value.Object) (bool, error) {
	if far, _ := o.ProxyData().Far.(Far); far != nil {
		return far.PreventExtensions(ctx)
	}
	trap, t, hd, err := proxyTrap(ctx, h, o, "preventExtensions")
	if err != nil {
		return false, err
	}
	defer h.Ascend()
	if trap.Kind() == value.KindUndefined {
		return PreventExtensions(ctx, h, t)
	}
	r, err := h.Call(ctx, trap, hd, []V{t})
	if err != nil || !r.Truthy() {
		return false, err
	}
	ext, err := IsExtensible(ctx, h, t)
	if err == nil && ext {
		err = Throw(h, "TypeError", "'preventExtensions' on proxy: trap returned truish but the proxy target is extensible")
	}
	return true, err
}

// ToDesc implements ToPropertyDescriptor.
func ToDesc(ctx Ctx, h Host, v V) (Desc, error) { return ToDescOf(ctx, h, v, false) }

// ToDescOf is ToDesc. With own set it leaves out what v inherits: host scripts write these
// objects as literals, and mean nothing that a page adds to Object.prototype.
func ToDescOf(ctx Ctx, h Host, v V, own bool) (Desc, error) {
	var d Desc
	if !v.IsObject() {
		return d, Throw(h, "TypeError", "Property description must be an object: %s", Describe(v))
	}
	get := func(name string) (V, bool, error) {
		if own && v.Kind() == value.KindObject && v.Obj().ProxyData() == nil && v.Obj().GetOwnDescriptor(name) == nil {
			return V{}, false, nil
		}
		ok, err := Has(ctx, h, v, name)
		if err != nil || !ok {
			return V{}, false, err
		}
		x, err := GetV(ctx, h, v, name)
		return x, true, err
	}
	var x V
	var err error
	if x, d.HasEnumerable, err = get("enumerable"); err != nil {
		return d, err
	}
	d.Enumerable = x.Truthy()
	if x, d.HasConfigurable, err = get("configurable"); err != nil {
		return d, err
	}
	d.Configurable = x.Truthy()
	if d.Value, d.HasValue, err = get("value"); err != nil {
		return d, err
	}
	if x, d.HasWritable, err = get("writable"); err != nil {
		return d, err
	}
	d.Writable = x.Truthy()
	if d.Get, d.HasGet, err = get("get"); err != nil {
		return d, err
	}
	if d.HasGet && d.Get.Kind() != value.KindUndefined && !d.Get.IsCallable() {
		return d, Throw(h, "TypeError", "Getter must be a function: %s", Describe(d.Get))
	}
	if d.Set, d.HasSet, err = get("set"); err != nil {
		return d, err
	}
	if d.HasSet && d.Set.Kind() != value.KindUndefined && !d.Set.IsCallable() {
		return d, Throw(h, "TypeError", "Setter must be a function: %s", Describe(d.Set))
	}
	if d.IsAccessor() && (d.HasValue || d.HasWritable) {
		return d, Throw(h, "TypeError", "Invalid property descriptor. Cannot both specify accessors and a value or writable attribute")
	}
	return d, nil
}

// FromDesc implements FromPropertyDescriptor.
func FromDesc(h Host, d *Desc) V {
	if d == nil {
		return V{}
	}
	o := value.NewObject(h.Shapes(), h.ObjectProto())
	if d.HasValue {
		o.Set("value", d.Value)
	}
	if d.HasWritable {
		o.Set("writable", value.FromBool(d.Writable))
	}
	if d.HasGet {
		o.Set("get", d.Get)
	}
	if d.HasSet {
		o.Set("set", d.Set)
	}
	if d.HasEnumerable {
		o.Set("enumerable", value.FromBool(d.Enumerable))
	}
	if d.HasConfigurable {
		o.Set("configurable", value.FromBool(d.Configurable))
	}
	return value.FromObject(o)
}

// LengthOf implements LengthOfArrayLike.
func LengthOf(ctx Ctx, h Host, v V) (int, error) {
	if v.Kind() == value.KindArray {
		return v.Arr().Len(), nil
	}
	l, err := GetV(ctx, h, v, "length")
	if err != nil {
		return 0, err
	}
	return ToLength(ctx, h, l)
}

// GetIdx reads v[i].
func GetIdx(ctx Ctx, h Host, v V, i int) (V, error) {
	if v.Kind() == value.KindArray {
		if x, ok := v.Arr().GetOwn(i); ok && x.Kind() != value.KindAccessor {
			return x, nil
		}
	}
	return GetV(ctx, h, v, strconv.Itoa(i))
}

// ListFromArrayLike implements CreateListFromArrayLike.
func ListFromArrayLike(ctx Ctx, h Host, v V) ([]V, error) {
	if v.Kind() == value.KindArray && v.Arr().Dense() {
		return append([]V(nil), v.Arr().Elements...), nil
	}
	if !v.IsObject() {
		return nil, Throw(h, "TypeError", "CreateListFromArrayLike called on non-object")
	}
	if v.Kind() == value.KindObject && !v.Obj().Exotic {
		if o := v.Obj(); o.IsArguments {
			if l := o.Arguments(); l != nil && value.SameValue(o.Slots[len(l)], value.Smi(int32(len(l)))) {
				return append([]V(nil), l...), nil
			}
		}
	}
	n, err := LengthOf(ctx, h, v)
	if err != nil {
		return nil, err
	}
	if n > 1<<23 {
		return nil, Throw(h, "RangeError", "Invalid array length")
	}
	out := make([]V, n)
	for i := range out {
		if out[i], err = GetIdx(ctx, h, v, i); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// --- Keyed access ---

// GetKeyed reads obj[key].
func GetKeyed(ctx Ctx, h Host, obj, key V) (V, error) {
	if key.Kind() == value.KindSymbol && obj.Kind() == value.KindObject {
		if v, ok := h.Shapes().BySymbol(obj.Obj(), key.Sym()); ok {
			return v, nil
		}
	}
	if i, ok := indexOf(key); ok {
		if v, ok := Element(&obj, i); ok {
			return v, nil
		}
	}
	if obj.IsNullish() {
		k := ""
		switch {
		case key.IsObject():
			return V{}, Throw(h, "TypeError", "Cannot read properties of %s", obj.ToString())
		case key.Kind() == value.KindSymbol && key.Sym() == value.SymIterator:
			return V{}, notIterable(h, obj, "")
		default:
			k = key.ToString()
		}
		return V{}, Throw(h, "TypeError", "Cannot read properties of %s (reading '%s')", obj.ToString(), k)
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return V{}, err
	}
	return Get(ctx, h, obj, k, obj)
}

// Element is element i of obj, if it has elements and that is one.
func Element(obj *V, i int) (V, bool) {
	if i < 0 {
		return V{}, false
	}
	switch obj.Kind() {
	case value.KindArray:
		if l := obj.Arr().Elements; i < len(l) && l[i].Kind() != value.KindHole {
			return l[i], true
		}
	case value.KindString:
		if c, ok := obj.StrUnit(i); ok {
			return value.FromString(value.UnitString(c)), true
		}
	case value.KindObject:
		o := obj.Obj()
		if l := o.Arguments(); i < len(l) {
			if m, ok := o.Data.(*MappedArgs); ok && i < len(m.Slots) && m.Slots[i] >= 0 {
				return m.Env.Slots[m.Slots[i]], true
			}
			return l[i], true
		}
		if ta := o.TypedArrayData(); ta != nil {
			return ta.GetElement(i), true
		}
	}
	return V{}, false
}

// Passed is what a call of f with this and args comes to if f is
// Function.prototype.call or apply and calls a function with a few arguments that
// are at hand. The list must not be kept or changed. Other calls, and those that
// fail, are for f itself.
func Passed(h Host, f *value.Function, this V, args []V) (fn *value.Function, to V, list []V, ok bool) {
	t := h.Shapes()
	if f != t.CallFn && f != t.ApplyFn {
		return nil, V{}, nil, false
	}
	if fn = this.Fn(); fn == nil {
		return nil, V{}, nil, false
	}
	if len(args) > 0 {
		to = args[0]
		if to.Kind() == value.KindObject && to.Obj().Exotic {
			if p := to.Obj().ProxyData(); p != nil && p.Far != nil {
				return nil, V{}, nil, false // see Isolate.callOn
			}
		}
	}
	if f == t.CallFn {
		if len(args) > 0 {
			list = args[1:]
		}
		return fn, to, list, true
	}
	if len(args) > 1 && !args[1].IsNullish() {
		switch l := args[1]; l.Kind() {
		case value.KindArray:
			if list = l.Arr().Elements; len(list) > 32 || !l.Arr().Dense() {
				return nil, V{}, nil, false
			}
		case value.KindObject:
			o := l.Obj()
			list = o.Arguments()
			if o.Shape == nil || o.Exotic || !o.IsArguments || list == nil {
				return nil, V{}, nil, false
			}
			if n := o.Slots[len(list)]; n.Kind() != value.KindSmi || int(n.Int()) != len(list) {
				return nil, V{}, nil, false
			}
		default:
			return nil, V{}, nil, false
		}
	}
	return fn, to, list, true
}

// BySymbol is GetKeyed for a symbol, if that runs no script and doesn't fail.
func BySymbol(h Host, obj, key *V) (V, bool) {
	if key.Kind() != value.KindSymbol || obj.Kind() != value.KindObject {
		return V{}, false
	}
	o := obj.Obj()
	if v, ok := h.Shapes().BySymbol(o, key.Sym()); ok {
		return v, true
	}
	if o.Exotic {
		return V{}, false
	}
	p, i, ok := o.Find(key.Sym().Key)
	if !ok {
		return V{}, false
	}
	if p == nil {
		return V{}, true
	}
	v := p.Slots[i]
	return v, v.Kind() != value.KindAccessor
}

func indexOf(key V) (int, bool) {
	switch key.Kind() {
	case value.KindSmi:
		return int(key.Int()), key.Int() >= 0
	case value.KindNumber:
		if key.Num() >= 0 && key.Num() < math.MaxUint32 && key.Num() == math.Trunc(key.Num()) {
			return int(key.Num()), true
		}
	}
	return 0, false
}

// SetKeyed writes obj[key] = val.
func SetKeyed(ctx Ctx, h Host, obj, key, val V, strict bool) error {
	if i, ok := indexOf(key); ok {
		switch obj.Kind() {
		case value.KindArray:
			a := obj.Arr()
			if a.Plain() && i < len(a.Elements) && a.Elements[i].Kind() != value.KindHole {
				a.Elements[i] = val
				return nil
			}
			if a.Plain() && !h.IndexedProtos(a.Proto) {
				a.SetIndex(i, val)
				return nil
			}
		case value.KindObject:
			if ta := obj.Obj().TypedArrayData(); ta != nil {
				return SetTyped(ctx, h, ta, i, val)
			}
		}
	}
	if obj.IsNullish() {
		return Throw(h, "TypeError", "Cannot set properties of %s (setting '%s')", obj.ToString(), Describe2(key))
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return err
	}
	return SetNamed(ctx, h, obj, k, val, strict)
}

// Describe2 is Describe without quotes around a string.
func Describe2(v V) string {
	if v.Kind() == value.KindString {
		return v.Str()
	}
	return Describe(v)
}

// SetNamed writes obj.key = val.
func SetNamed(ctx Ctx, h Host, obj V, key string, val V, strict bool) error {
	ok, err := Set(ctx, h, obj, key, val, obj)
	if err == nil && !ok && strict {
		err = setError(ctx, h, obj, key)
	}
	return err
}

// --- Operators ---

// BinaryOp applies an arithmetic or bitwise operator to any two values.
func BinaryOp(ctx Ctx, h Host, op Opcode, a, b V) (V, error) {
	if op == OpAdd {
		if a.IsObject() || b.IsObject() {
			var err error
			if a, err = ToPrimitive(ctx, h, a, "default"); err != nil {
				return V{}, err
			}
			if b, err = ToPrimitive(ctx, h, b, "default"); err != nil {
				return V{}, err
			}
		}
		if a.Kind() == value.KindString || b.Kind() == value.KindString {
			if a.Kind() == value.KindSymbol || b.Kind() == value.KindSymbol {
				return V{}, Throw(h, "TypeError", "Cannot convert a Symbol value to a string")
			}
			if len(a.Str())+len(b.Str()) > maxString {
				return V{}, Throw(h, "RangeError", "Invalid string length")
			}
			return value.Add(a, b), nil
		}
	}
	if !a.IsNumeric() || !b.IsNumeric() {
		var err error
		if a, err = ToNumeric(ctx, h, a); err != nil {
			return V{}, err
		}
		if b, err = ToNumeric(ctx, h, b); err != nil {
			return V{}, err
		}
		if a.Kind() == value.KindBigInt || b.Kind() == value.KindBigInt {
			if a.Kind() != b.Kind() {
				return V{}, Throw(h, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
			}
			return bigOp(h, op, a.Big(), b.Big())
		}
	}
	switch op {
	case OpAdd:
		return value.Add(a, b), nil
	case OpSub:
		return value.Sub(a, b), nil
	case OpMul:
		return value.Mul(a, b), nil
	case OpDiv:
		return value.NumberValue(a.ToNumber() / b.ToNumber()), nil
	case OpMod:
		return value.Mod(a, b), nil
	case OpPow:
		return value.NumberValue(value.Pow(a.ToNumber(), b.ToNumber())), nil
	}
	x, y := a.ToInt32(), b.ToInt32()
	switch op {
	case OpBitwiseAnd:
		return value.Smi(x & y), nil
	case OpBitwiseOr:
		return value.Smi(x | y), nil
	case OpBitwiseXor:
		return value.Smi(x ^ y), nil
	case OpShiftLeft:
		return value.Smi(x << (uint32(y) & 31)), nil
	case OpShiftRight:
		return value.Smi(x >> (uint32(y) & 31)), nil
	}
	return value.NumberValue(float64(uint32(x) >> (uint32(y) & 31))), nil
}

const (
	maxString = 1<<29 - 24
	maxBig    = 1 << 30
)

func bigOp(h Host, op Opcode, a, b *big.Int) (V, error) {
	r := new(big.Int)
	tooBig := func() (V, error) { return V{}, Throw(h, "RangeError", "Maximum BigInt size exceeded") }
	shift := func(b *big.Int, left bool) (V, error) {
		if b.Sign() < 0 {
			left = !left
		}
		n := new(big.Int).Abs(b)
		if left {
			if a.Sign() == 0 {
				return value.FromBigInt(r), nil
			}
			if !n.IsInt64() || n.Int64()+int64(a.BitLen()) > maxBig {
				return tooBig()
			}
			return value.FromBigInt(r.Lsh(a, uint(n.Int64()))), nil
		}
		if !n.IsInt64() || n.Int64() > int64(a.BitLen()) {
			if a.Sign() < 0 {
				return value.FromBigInt(big.NewInt(-1)), nil
			}
			return value.FromBigInt(r), nil
		}
		return value.FromBigInt(r.Rsh(a, uint(n.Int64()))), nil
	}
	switch op {
	case OpAdd:
		r.Add(a, b)
	case OpSub:
		r.Sub(a, b)
	case OpMul:
		if a.BitLen()+b.BitLen() > maxBig+1 {
			return tooBig()
		}
		r.Mul(a, b)
	case OpDiv, OpMod:
		if b.Sign() == 0 {
			return V{}, Throw(h, "RangeError", "Division by zero")
		}
		if op == OpDiv {
			r.Quo(a, b)
		} else {
			r.Rem(a, b)
		}
	case OpPow:
		if b.Sign() < 0 {
			return V{}, Throw(h, "RangeError", "Exponent must be non-negative")
		}
		if a.BitLen() > 1 && (!b.IsInt64() || b.Int64()*int64(a.BitLen()-1) > maxBig) {
			return tooBig()
		}
		if a.BitLen() <= 1 {
			switch {
			case b.Sign() == 0 || a.Cmp(big.NewInt(1)) == 0 || (a.Sign() < 0 && b.Bit(0) == 0):
				r.SetInt64(1)
			default:
				r.Set(a)
			}
		} else {
			r.Exp(a, b, nil)
		}
	case OpBitwiseAnd:
		r.And(a, b)
	case OpBitwiseOr:
		r.Or(a, b)
	case OpBitwiseXor:
		r.Xor(a, b)
	case OpShiftLeft:
		return shift(b, true)
	case OpShiftRight:
		return shift(b, false)
	default:
		return V{}, Throw(h, "TypeError", "BigInts have no unsigned right shift, use >> instead")
	}
	if r.BitLen() > maxBig {
		return tooBig()
	}
	return value.FromBigInt(r), nil
}

// Negate implements unary minus.
func Negate(ctx Ctx, h Host, v V) (V, error) {
	if v.Kind() == value.KindSmi && v.Int() != 0 && v.Int() != math.MinInt32 {
		return value.Smi(-v.Int()), nil
	}
	n, err := ToNumeric(ctx, h, v)
	if err != nil {
		return V{}, err
	}
	if n.Kind() == value.KindBigInt {
		return value.FromBigInt(new(big.Int).Neg(n.Big())), nil
	}
	return value.NumberValue(-n.ToNumber()), nil
}

// Looser implements ==.
func Looser(ctx Ctx, h Host, a, b V) (bool, error) {
	if a.IsObject() != b.IsObject() {
		if a.IsNullish() || b.IsNullish() {
			return value.AbstractEqual(a, b), nil
		}
		var err error
		if a.IsObject() {
			a, err = ToPrimitive(ctx, h, a, "default")
		} else {
			b, err = ToPrimitive(ctx, h, b, "default")
		}
		if err != nil {
			return false, err
		}
	}
	return value.AbstractEqual(a, b), nil
}

// Compare implements the relational operators; op is one of OpTestLessThan
// and its kin.
func Compare(ctx Ctx, h Host, op Opcode, a, b V) (bool, error) {
	if !a.IsNumeric() || !b.IsNumeric() {
		var err error
		if a, err = ToPrimitive(ctx, h, a, "number"); err != nil {
			return false, err
		}
		if b, err = ToPrimitive(ctx, h, b, "number"); err != nil {
			return false, err
		}
		if a.Kind() == value.KindString && b.Kind() == value.KindString {
			c := value.CompareStrings(a.Str(), b.Str())
			switch op {
			case OpTestLessThan:
				return c < 0, nil
			case OpTestLessThanOrEqual:
				return c <= 0, nil
			case OpTestGreaterThan:
				return c > 0, nil
			}
			return c >= 0, nil
		}
		if a.Kind() == value.KindSymbol || b.Kind() == value.KindSymbol {
			return false, Throw(h, "TypeError", "Cannot convert a Symbol value to a number")
		}
		if a.Kind() == value.KindBigInt || b.Kind() == value.KindBigInt {
			// A string that is no BigInt compares false with everything.
			for _, p := range []*V{&a, &b} {
				switch p.Kind() {
				case value.KindBool, value.KindNull, value.KindUndefined:
					*p = value.FromNumber(p.ToNumber())
				}
				if p.Kind() == value.KindString {
					x, ok := value.ParseBigIntString(p.Str())
					if !ok {
						return false, nil
					}
					*p = value.FromBigInt(x)
				}
			}
		}
	}
	switch op {
	case OpTestLessThan:
		return value.LessThan(a, b), nil
	case OpTestLessThanOrEqual:
		return value.LessEqual(a, b), nil
	case OpTestGreaterThan:
		return value.GreaterThan(a, b), nil
	}
	return value.GreaterEqual(a, b), nil
}

// InstanceOf implements the instanceof operator.
func InstanceOf(ctx Ctx, h Host, v, target V) (bool, error) {
	if !target.IsObject() {
		return false, Throw(h, "TypeError", "Right-hand side of 'instanceof' is not an object")
	}
	m, err := GetMethod(ctx, h, target, value.SymHasInstance.Key)
	if err != nil {
		return false, err
	}
	if m.Kind() != value.KindUndefined && !(m.Kind() == value.KindFunction && m.Fn() == h.OrdinaryHasInstance()) {
		r, err := h.Call(ctx, m, target, []V{v})
		return r.Truthy(), err
	}
	if !target.IsCallable() {
		return false, Throw(h, "TypeError", "Right-hand side of 'instanceof' is not callable")
	}
	return OrdinaryInstance(ctx, h, target, v)
}

// OrdinaryInstance implements OrdinaryHasInstance.
func OrdinaryInstance(ctx Ctx, h Host, c, v V) (bool, error) {
	if !c.IsCallable() {
		return false, nil
	}
	if c.Kind() == value.KindFunction && c.Fn().Bound != nil {
		return InstanceOf(ctx, h, v, c.Fn().Bound.Target)
	}
	if !v.IsObject() {
		return false, nil
	}
	p, err := GetV(ctx, h, c, "prototype")
	if err != nil {
		return false, err
	}
	if !p.IsObject() {
		return false, Throw(h, "TypeError", "Function has non-object prototype '%s' in instanceof check", p.ToString())
	}
	return InProtoChain(ctx, h, v, p)
}

// InProtoChain reports whether p is a prototype of v.
func InProtoChain(ctx Ctx, h Host, v, p V) (bool, error) {
	for proxies := 0; ; {
		if v.Kind() == value.KindObject && v.Obj().ProxyData() != nil {
			if proxies++; proxies > 100000 {
				return false, Throw(h, "RangeError", "Maximum call stack size exceeded")
			}
		}
		var err error
		if v, err = GetProto(ctx, h, v); err != nil || v.Kind() == value.KindNull {
			return false, err
		}
		if value.StrictEqual(v, p) {
			return true, nil
		}
	}
}

// ProtoFromCtor implements GetPrototypeFromConstructor.
func ProtoFromCtor(ctx Ctx, h Host, newTarget V, def *value.Object) (*value.Object, error) {
	if !newTarget.IsObject() {
		return def, nil
	}
	p, err := GetV(ctx, h, newTarget, "prototype")
	if err != nil {
		return def, err
	}
	if p.IsObject() {
		return p.Object(h.Shapes()), nil
	}
	r, err := FunctionRealm(h, newTarget)
	if now := h.Shapes().Intrinsics; err == nil && r != now {
		return r.Counterpart(now, def), nil
	}
	return def, err
}

// NewThis returns the object that a constructor which isn't derived starts with, for
// new.target f, if that takes no script. There is room in it for as many
// properties as the ones before it had.
func NewThis(h Host, f *value.Function) *value.Object {
	fb, own := f.Feedback, f.Props
	if fb == nil || own == nil {
		return nil
	}
	if fb.ProtoShape != own.Shape.ID {
		i := own.Shape.Lookup("prototype")
		if i < 0 {
			return nil
		}
		fb.ProtoShape, fb.ProtoSlot = own.Shape.ID, i
	}
	p := &own.Slots[fb.ProtoSlot]
	if !p.IsObject() {
		return nil
	}
	return value.NewObjectFor(fb.Properties, h.Shapes(), p.Object(h.Shapes()))
}

// Constructed notes how many properties v has, which new.target f made.
func Constructed(f *value.Function, v V) {
	if v.Kind() == value.KindObject && f.Feedback != nil {
		if n := int32(len(v.Obj().Slots)); n > f.Feedback.Properties {
			f.Feedback.Properties = min(n, 8)
		}
	}
}

// FunctionRealm implements GetFunctionRealm.
func FunctionRealm(h Host, f V) (*value.Intrinsics, error) {
	for {
		switch {
		case f.Kind() == value.KindObject && f.Obj().ProxyData() != nil:
			if f.Obj().ProxyData().Revoked {
				return nil, Throw(h, "TypeError", "Cannot perform 'get' on a proxy that has been revoked")
			}
			f = f.Obj().ProxyData().Target
		case f.Kind() == value.KindFunction && f.Fn().Bound != nil:
			f = f.Fn().Bound.Target
		case f.Kind() == value.KindFunction && f.Fn().Realm != nil:
			return f.Fn().Realm, nil
		case f.Kind() == value.KindFunction:
			return h.Shapes().Main, nil
		default:
			return h.Shapes().Intrinsics, nil
		}
	}
}

// CopyData implements CopyDataProperties.
func CopyData(ctx Ctx, h Host, dst *value.Object, src V, except map[string]bool) error {
	if src.IsNullish() {
		return nil
	}
	src, _ = ToObj(h, src)
	keys, err := OwnKeys(ctx, h, src)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if except[k] {
			continue
		}
		d, err := GetOwn(ctx, h, src, k)
		if err != nil {
			return err
		}
		if d == nil || !d.Enumerable {
			continue
		}
		v := d.Value
		if d.IsAccessor() || src.Kind() == value.KindObject && src.Obj().ProxyData() != nil {
			if v, err = GetV(ctx, h, src, k); err != nil {
				return err
			}
		}
		dst.Define(k, v, value.DefaultFlags)
	}
	return nil
}
