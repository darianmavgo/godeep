package v8

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installES2026Builtins() {
	iso.installSharedArrayBufferAndAtomics()
	iso.installWeakRefAndFinalizationRegistry()
	iso.installES2026Errors()
	iso.installES2026ObjectAndMapGroupBy()
	iso.installES2026ArrayMethods()
	iso.installES2026SetMethods()
	iso.installES2026PromiseAndRegExp()
	iso.installES2026StringAndIteratorHelpers()
}

// --- SharedArrayBuffer & Atomics ---

func (iso *Isolate) installSharedArrayBufferAndAtomics() {
	sabProto := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		sabProto.Set(symTag.Key, value.FromString("SharedArrayBuffer"))
	}
	sabProto.DefineProperty("byteLength", value.PropDesc{
		HasGet: true,
		Get: value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil || !this.Obj.ArrayBufferData.Shared {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer.prototype.byteLength called on incompatible receiver")}
			}
			ab := this.Obj.ArrayBufferData
			ab.Mu.Lock()
			n := len(ab.Data)
			ab.Mu.Unlock()
			return value.Smi(int32(n)), nil
		}),
		Enumerable: false, Configurable: true,
	})
	sabProto.DefineProperty("maxByteLength", value.PropDesc{
		HasGet: true,
		Get: value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil || !this.Obj.ArrayBufferData.Shared {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer.prototype.maxByteLength called on incompatible receiver")}
			}
			return value.Smi(int32(this.Obj.ArrayBufferData.MaxByteLength)), nil
		}),
		Enumerable: false, Configurable: true,
	})
	sabProto.DefineProperty("growable", value.PropDesc{
		HasGet: true,
		Get: value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil || !this.Obj.ArrayBufferData.Shared {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer.prototype.growable called on incompatible receiver")}
			}
			return value.FromBool(this.Obj.ArrayBufferData.Growable), nil
		}),
		Enumerable: false, Configurable: true,
	})
	sabProto.Set("slice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil || !this.Obj.ArrayBufferData.Shared {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer.prototype.slice called on incompatible receiver")}
		}
		ab := this.Obj.ArrayBufferData
		ab.Mu.Lock()
		n := len(ab.Data)
		start, end := 0, n
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			start = clampIdx(int(args[0].ToInt32()), n)
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = clampIdx(int(args[1].ToInt32()), n)
		}
		if end < start {
			end = start
		}
		cp := make([]byte, end-start)
		copy(cp, ab.Data[start:end])
		ab.Mu.Unlock()
		out := value.NewObject(iso.shapes, sabProto)
		out.ArrayBufferData = &value.JSArrayBuffer{Data: cp, Shared: true, MaxByteLength: len(cp)}
		return value.FromObject(out), nil
	}))
	sabProto.Set("grow", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil || !this.Obj.ArrayBufferData.Shared {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer.prototype.grow called on incompatible receiver")}
		}
		ab := this.Obj.ArrayBufferData
		if !ab.Growable {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "SharedArrayBuffer is not growable")}
		}
		newLen := 0
		if len(args) > 0 {
			newLen = int(args[0].ToInt32())
		}
		ab.Mu.Lock()
		defer ab.Mu.Unlock()
		if newLen < len(ab.Data) || newLen > ab.MaxByteLength {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid SharedArrayBuffer grow length")}
		}
		if newLen > len(ab.Data) {
			grown := make([]byte, newLen)
			copy(grown, ab.Data)
			ab.Data = grown
		}
		return value.Undefined(), nil
	}))

	sabCtor := iso.newNativeCtor("SharedArrayBuffer", sabProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		n := 0
		if len(args) > 0 {
			n = int(args[0].ToInt32())
			if n < 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid SharedArrayBuffer length")}
			}
		}
		maxLen := n
		growable := false
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			if mv, ok := args[1].Obj.Get("maxByteLength"); ok && mv.Kind != value.KindUndefined {
				maxLen = int(mv.ToInt32())
				if maxLen < n {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "maxByteLength is smaller than byteLength")}
				}
				growable = true
			}
		}
		obj := value.NewObject(iso.shapes, sabProto)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.ArrayBufferData = &value.JSArrayBuffer{
			Data:          make([]byte, n),
			Shared:        true,
			Growable:      growable,
			MaxByteLength: maxLen,
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("SharedArrayBuffer", value.FromFunc(sabCtor))

	// Atomics object
	atomics := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		atomics.Set(symTag.Key, value.FromString("Atomics"))
	}

	validateAtomicTA := func(args []value.Value, minArgs int) (*value.JSTypedArray, int, error) {
		if len(args) < minArgs || args[0].Kind != value.KindObject || args[0].Obj == nil || args[0].Obj.TypedArrayData == nil {
			return nil, 0, &ignition.JSException{Val: iso.MakeError("TypeError", "First argument to Atomics operation must be an integer TypedArray")}
		}
		ta := args[0].Obj.TypedArrayData
		switch ta.Kind {
		case "Int8Array", "Uint8Array", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "BigInt64Array", "BigUint64Array":
		default:
			return nil, 0, &ignition.JSException{Val: iso.MakeError("TypeError", ta.Kind+" is not an integer TypedArray")}
		}
		idx := int(args[1].ToInt32())
		if idx < 0 || idx >= ta.Length {
			return nil, 0, &ignition.JSException{Val: iso.MakeError("RangeError", "Index out of bounds in Atomics operation")}
		}
		return ta, idx, nil
	}

	readInt64Elem := func(ta *value.JSTypedArray, idx int) int64 {
		off := ta.ByteOffset + idx*ta.BytesPerElement
		b := ta.Buffer.Data[off : off+ta.BytesPerElement]
		switch ta.Kind {
		case "Int8Array":
			return int64(int8(b[0]))
		case "Uint8Array":
			return int64(b[0])
		case "Int16Array":
			return int64(int16(binary.LittleEndian.Uint16(b)))
		case "Uint16Array":
			return int64(binary.LittleEndian.Uint16(b))
		case "Int32Array":
			return int64(int32(binary.LittleEndian.Uint32(b)))
		case "Uint32Array":
			return int64(binary.LittleEndian.Uint32(b))
		default:
			return int64(binary.LittleEndian.Uint64(b))
		}
	}

	toElemVal := func(ta *value.JSTypedArray, raw int64) value.Value {
		switch ta.Kind {
		case "BigInt64Array":
			return value.FromBigInt(big.NewInt(raw))
		case "BigUint64Array":
			return value.FromBigInt(new(big.Int).SetUint64(uint64(raw)))
		case "Uint32Array":
			return value.FromInt64(int64(uint32(raw)))
		case "Int8Array":
			return value.Smi(int32(int8(raw)))
		case "Uint8Array":
			return value.Smi(int32(uint8(raw)))
		case "Int16Array":
			return value.Smi(int32(int16(raw)))
		case "Uint16Array":
			return value.Smi(int32(uint16(raw)))
		default:
			return value.Smi(int32(raw))
		}
	}

	argToInt64 := func(ta *value.JSTypedArray, v value.Value) (int64, error) {
		if ta.Kind == "BigInt64Array" || ta.Kind == "BigUint64Array" {
			bi, err := iso.toBigInt(v)
			if err != nil {
				return 0, err
			}
			mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
			return int64(new(big.Int).And(bi, mask).Uint64()), nil
		}
		return int64(v.ToInt32()), nil
	}

	writeInt64Elem := func(ta *value.JSTypedArray, idx int, raw int64) {
		off := ta.ByteOffset + idx*ta.BytesPerElement
		b := ta.Buffer.Data[off : off+ta.BytesPerElement]
		switch ta.BytesPerElement {
		case 1:
			b[0] = byte(raw)
		case 2:
			binary.LittleEndian.PutUint16(b, uint16(raw))
		case 4:
			binary.LittleEndian.PutUint32(b, uint32(raw))
		case 8:
			binary.LittleEndian.PutUint64(b, uint64(raw))
		}
	}

	atomics.Set("load", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		ta, idx, err := validateAtomicTA(args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		ta.Buffer.Mu.Lock()
		old := readInt64Elem(ta, idx)
		ta.Buffer.Mu.Unlock()
		return toElemVal(ta, old), nil
	}))

	atomics.Set("store", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		ta, idx, err := validateAtomicTA(args, 3)
		if err != nil {
			return value.Undefined(), err
		}
		nv, err := argToInt64(ta, args[2])
		if err != nil {
			return value.Undefined(), err
		}
		ta.Buffer.Mu.Lock()
		writeInt64Elem(ta, idx, nv)
		ta.Buffer.Mu.Unlock()
		if ta.Kind == "BigInt64Array" || ta.Kind == "BigUint64Array" {
			bi, _ := iso.toBigInt(args[2])
			return value.FromBigInt(bi), nil
		}
		return value.FromInt64(nv), nil
	}))

	makeRMW := func(op func(a, b int64) int64) value.NativeFunc {
		return func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			ta, idx, err := validateAtomicTA(args, 3)
			if err != nil {
				return value.Undefined(), err
			}
			nv, err := argToInt64(ta, args[2])
			if err != nil {
				return value.Undefined(), err
			}
			ta.Buffer.Mu.Lock()
			old := readInt64Elem(ta, idx)
			writeInt64Elem(ta, idx, op(old, nv))
			ta.Buffer.Mu.Unlock()
			return toElemVal(ta, old), nil
		}
	}
	atomics.Set("add", value.FromNative(makeRMW(func(a, b int64) int64 { return a + b })))
	atomics.Set("sub", value.FromNative(makeRMW(func(a, b int64) int64 { return a - b })))
	atomics.Set("and", value.FromNative(makeRMW(func(a, b int64) int64 { return a & b })))
	atomics.Set("or", value.FromNative(makeRMW(func(a, b int64) int64 { return a | b })))
	atomics.Set("xor", value.FromNative(makeRMW(func(a, b int64) int64 { return a ^ b })))
	atomics.Set("exchange", value.FromNative(makeRMW(func(_, b int64) int64 { return b })))

	atomics.Set("compareExchange", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		ta, idx, err := validateAtomicTA(args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		exp, err := argToInt64(ta, args[2])
		if err != nil {
			return value.Undefined(), err
		}
		rep, err := argToInt64(ta, args[3])
		if err != nil {
			return value.Undefined(), err
		}
		ta.Buffer.Mu.Lock()
		old := readInt64Elem(ta, idx)
		if value.StrictEqual(toElemVal(ta, old), toElemVal(ta, exp)) {
			writeInt64Elem(ta, idx, rep)
		}
		ta.Buffer.Mu.Unlock()
		return toElemVal(ta, old), nil
	}))

	atomics.Set("isLockFree", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		sz := args[0].ToInt32()
		return value.FromBool(sz == 1 || sz == 2 || sz == 4 || sz == 8), nil
	}))

	atomics.Set("pause", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		runtime.Gosched()
		return value.Undefined(), nil
	}))

	atomics.Set("notify", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if _, _, err := validateAtomicTA(args, 2); err != nil {
			return value.Undefined(), err
		}
		return value.Smi(0), nil
	}))

	atomics.Set("waitAsync", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		ta, idx, err := validateAtomicTA(args, 3)
		if err != nil {
			return value.Undefined(), err
		}
		exp, err := argToInt64(ta, args[2])
		if err != nil {
			return value.Undefined(), err
		}
		ta.Buffer.Mu.Lock()
		cur := readInt64Elem(ta, idx)
		ta.Buffer.Mu.Unlock()
		out := value.NewObject(iso.shapes, iso.objProto)
		if !value.StrictEqual(toElemVal(ta, cur), toElemVal(ta, exp)) {
			out.Set("async", value.FromBool(false))
			out.Set("value", value.FromString("not-equal"))
			return value.FromObject(out), nil
		}
		out.Set("async", value.FromBool(false))
		out.Set("value", value.FromString("timed-out"))
		return value.FromObject(out), nil
	}))

	iso.global.Set("Atomics", value.FromObject(atomics))
}

// --- WeakRef & FinalizationRegistry ---

func (iso *Isolate) installWeakRefAndFinalizationRegistry() {
	wrProto := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		wrProto.Set(symTag.Key, value.FromString("WeakRef"))
	}
	wrProto.Set("deref", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "WeakRef.prototype.deref called on incompatible receiver")}
		}
		v, ok := this.Obj.Get("\x00weakTarget")
		if !ok {
			return value.Undefined(), nil
		}
		return v, nil
	}))
	wrCtor := iso.newNativeCtor("WeakRef", wrProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid value used as weak ref target")}
		}
		if _, ok := value.WeakKey(args[0]); !ok && args[0].Kind != value.KindSymbol {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid value used as weak ref target")}
		}
		obj := value.NewObject(iso.shapes, wrProto)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.DefineProperty("\x00weakTarget", value.PropDesc{
			HasValue: true, Value: args[0], Writable: false, Enumerable: false, Configurable: false,
		})
		return value.FromObject(obj), nil
	})
	iso.global.Set("WeakRef", value.FromFunc(wrCtor))

	frTokens := make(map[*value.Object]map[any]bool)
	weakOrSymKey := func(v value.Value) (any, bool) {
		if k, ok := value.WeakKey(v); ok {
			return k, true
		}
		if v.Kind == value.KindSymbol && v.Sym != nil {
			return v.Sym.Key, true
		}
		return nil, false
	}

	frProto := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		frProto.Set(symTag.Key, value.FromString("FinalizationRegistry"))
	}
	frProto.Set("register", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "FinalizationRegistry.prototype.register called on incompatible receiver")}
		}
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid target for FinalizationRegistry.prototype.register")}
		}
		if _, ok := weakOrSymKey(args[0]); !ok {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid target for FinalizationRegistry.prototype.register")}
		}
		if len(args) >= 3 && args[2].Kind != value.KindUndefined {
			tk, ok := weakOrSymKey(args[2])
			if !ok {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid unregisterToken for FinalizationRegistry.prototype.register")}
			}
			m := frTokens[this.Obj]
			if m == nil {
				m = make(map[any]bool)
				frTokens[this.Obj] = m
			}
			m[tk] = true
		}
		return value.Undefined(), nil
	}))
	frProto.Set("unregister", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "FinalizationRegistry.prototype.unregister called on incompatible receiver")}
		}
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid unregisterToken")}
		}
		tk, ok := weakOrSymKey(args[0])
		if !ok {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid unregisterToken")}
		}
		if m := frTokens[this.Obj]; m != nil && m[tk] {
			delete(m, tk)
			return value.FromBool(true), nil
		}
		return value.FromBool(false), nil
	}))
	frCtor := iso.newNativeCtor("FinalizationRegistry", frProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "FinalizationRegistry: cleanup must be callable")}
		}
		obj := value.NewObject(iso.shapes, frProto)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("FinalizationRegistry", value.FromFunc(frCtor))
}

// --- AggregateError, URIError, EvalError, Error.isError ---

func (iso *Isolate) installES2026Errors() {
	if errVal, ok := iso.global.Get("Error"); ok && errVal.Kind == value.KindFunction && errVal.Fn != nil {
		errVal.Fn.Props.Set("isError", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 || args[0].Kind != value.KindObject || args[0].Obj == nil {
				return value.FromBool(false), nil
			}
			return value.FromBool(args[0].Obj.IsError), nil
		}))
	}

	for _, name := range []string{"URIError", "EvalError"} {
		subProto := value.NewObject(iso.shapes, iso.errProto)
		iso.errProtos[name] = subProto
		subProto.Set("name", value.FromString(name))
		subProto.Set("message", value.FromString(""))
		ctor := iso.newNativeCtor(name, subProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			msg := ""
			if len(args) > 0 && args[0].Kind != value.KindUndefined {
				msg = args[0].ToString()
			}
			e := iso.MakeError(name, msg)
			if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
				if c, has := args[1].Obj.Get("cause"); has {
					e.Obj.DefineProperty("cause", value.PropDesc{
						HasValue: true, Value: c, Writable: true, Enumerable: false, Configurable: true,
					})
				}
			}
			return e, nil
		})
		iso.global.Set(name, value.FromFunc(ctor))
	}

	aggProto := value.NewObject(iso.shapes, iso.errProto)
	iso.errProtos["AggregateError"] = aggProto
	aggProto.Set("name", value.FromString("AggregateError"))
	aggProto.Set("message", value.FromString(""))
	aggCtor := iso.newNativeCtor("AggregateError", aggProto, func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		var errs []value.Value
		if len(args) > 0 {
			switch args[0].Kind {
			case value.KindArray:
				if args[0].Arr != nil {
					errs = append([]value.Value(nil), args[0].Arr.Elements...)
				}
			}
		}
		msg := ""
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			msg = args[1].ToString()
		}
		e := iso.MakeError("AggregateError", msg)
		e.Obj.Set("errors", value.FromArray(value.NewArray(errs, iso.arrProto)))
		if len(args) > 2 && args[2].Kind == value.KindObject && args[2].Obj != nil {
			if c, has := args[2].Obj.Get("cause"); has {
				e.Obj.DefineProperty("cause", value.PropDesc{
					HasValue: true, Value: c, Writable: true, Enumerable: false, Configurable: true,
				})
			}
		}
		_ = ctx
		return e, nil
	})
	iso.global.Set("AggregateError", value.FromFunc(aggCtor))
}

// --- Object.groupBy & Map.groupBy ---

func (iso *Isolate) installES2026ObjectAndMapGroupBy() {
	collectItems := func(v value.Value) []value.Value {
		if v.Kind == value.KindArray && v.Arr != nil {
			return v.Arr.Elements
		}
		if v.Kind == value.KindObject && v.Obj != nil && v.Obj.SetData != nil {
			return v.Obj.SetData.Items
		}
		return nil
	}

	if objVal, ok := iso.global.Get("Object"); ok && objVal.Kind == value.KindFunction && objVal.Fn != nil {
		objVal.Fn.Props.Set("groupBy", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) < 2 || (args[1].Kind != value.KindFunction && args[1].Kind != value.KindNative) {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Object.groupBy callback must be callable")}
			}
			out := value.NewObject(iso.shapes, nil)
			items := collectItems(args[0])
			groups := make(map[string][]value.Value)
			var order []string
			for i, item := range items {
				kv, err := iso.Call(ctx, args[1], value.Undefined(), []value.Value{item, value.Smi(int32(i))})
				if err != nil {
					return value.Undefined(), err
				}
				k := value.PropKey(kv)
				if _, exists := groups[k]; !exists {
					order = append(order, k)
				}
				groups[k] = append(groups[k], item)
			}
			for _, k := range order {
				out.Set(k, value.FromArray(value.NewArray(groups[k], iso.arrProto)))
			}
			return value.FromObject(out), nil
		}))
	}

	if mapVal, ok := iso.global.Get("Map"); ok && mapVal.Kind == value.KindFunction && mapVal.Fn != nil {
		mapVal.Fn.Props.Set("groupBy", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) < 2 || (args[1].Kind != value.KindFunction && args[1].Kind != value.KindNative) {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Map.groupBy callback must be callable")}
			}
			mObj := value.NewObject(iso.shapes, iso.mapProto)
			mObj.MapData = &value.JSMap{}
			items := collectItems(args[0])
			for i, item := range items {
				kv, err := iso.Call(ctx, args[1], value.Undefined(), []value.Value{item, value.Smi(int32(i))})
				if err != nil {
					return value.Undefined(), err
				}
				if cur, exists := mObj.MapData.Get(kv); exists && cur.Kind == value.KindArray && cur.Arr != nil {
					cur.Arr.Elements = append(cur.Arr.Elements, item)
				} else {
					mObj.MapData.Set(kv, value.FromArray(value.NewArray([]value.Value{item}, iso.arrProto)))
				}
			}
			return value.FromObject(mObj), nil
		}))
	}
}

// --- ES2023 Array Non-Mutating Methods ---

func (iso *Isolate) installES2026ArrayMethods() {
	ap := iso.arrProto

	ap.Set("toReversed", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromArray(value.NewArray(nil, ap)), nil
		}
		n := len(this.Arr.Elements)
		out := make([]value.Value, n)
		for i := 0; i < n; i++ {
			out[i] = this.Arr.Elements[n-1-i]
		}
		return value.FromArray(value.NewArray(out, ap)), nil
	}))

	ap.Set("toSorted", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromArray(value.NewArray(nil, ap)), nil
		}
		out := append([]value.Value(nil), this.Arr.Elements...)
		var cmpFn value.Value
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			if args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "The comparison function must be either a function or undefined")}
			}
			cmpFn = args[0]
		}
		var sortErr error
		sort.SliceStable(out, func(i, j int) bool {
			if sortErr != nil {
				return false
			}
			a, b := out[i], out[j]
			if a.Kind == value.KindUndefined && b.Kind == value.KindUndefined {
				return false
			}
			if a.Kind == value.KindUndefined {
				return false
			}
			if b.Kind == value.KindUndefined {
				return true
			}
			if cmpFn.Kind != value.KindUndefined {
				r, err := iso.Call(ctx, cmpFn, value.Undefined(), []value.Value{a, b})
				if err != nil {
					sortErr = err
					return false
				}
				return r.ToNumber() < 0
			}
			return a.ToString() < b.ToString()
		})
		if sortErr != nil {
			return value.Undefined(), sortErr
		}
		return value.FromArray(value.NewArray(out, ap)), nil
	}))

	ap.Set("toSpliced", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromArray(value.NewArray(nil, ap)), nil
		}
		src := this.Arr.Elements
		n := len(src)
		if len(args) == 0 {
			return value.FromArray(value.NewArray(append([]value.Value(nil), src...), ap)), nil
		}
		start := clampIdx(int(args[0].ToInt32()), n)
		delCnt := n - start
		if len(args) > 1 {
			d := int(args[1].ToInt32())
			if d < 0 {
				d = 0
			}
			if start+d > n {
				d = n - start
			}
			delCnt = d
		}
		var ins []value.Value
		if len(args) > 2 {
			ins = args[2:]
		}
		out := make([]value.Value, 0, n-delCnt+len(ins))
		out = append(out, src[:start]...)
		out = append(out, ins...)
		out = append(out, src[start+delCnt:]...)
		return value.FromArray(value.NewArray(out, ap)), nil
	}))

	ap.Set("with", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid index")}
		}
		n := len(this.Arr.Elements)
		idx := 0
		if len(args) > 0 {
			idx = int(args[0].ToInt32())
		}
		if idx < 0 {
			idx += n
		}
		if idx < 0 || idx >= n {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid index")}
		}
		var val value.Value
		if len(args) > 1 {
			val = args[1]
		}
		out := append([]value.Value(nil), this.Arr.Elements...)
		out[idx] = val
		return value.FromArray(value.NewArray(out, ap)), nil
	}))

	ap.Set("findLast", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "findLast callback must be callable")}
		}
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Undefined(), nil
		}
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for i := len(this.Arr.Elements) - 1; i >= 0; i-- {
			el := this.Arr.Elements[i]
			r, err := iso.Call(ctx, args[0], thisArg, []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if r.Truthy() {
				return el, nil
			}
		}
		return value.Undefined(), nil
	}))

	ap.Set("findLastIndex", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "findLastIndex callback must be callable")}
		}
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Smi(-1), nil
		}
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for i := len(this.Arr.Elements) - 1; i >= 0; i-- {
			el := this.Arr.Elements[i]
			r, err := iso.Call(ctx, args[0], thisArg, []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if r.Truthy() {
				return value.Smi(int32(i)), nil
			}
		}
		return value.Smi(-1), nil
	}))
}

// --- ES2025 Set Methods ---

func (iso *Isolate) installES2026SetMethods() {
	sp := iso.setProto
	extractSet := func(v value.Value) (*value.JSSet, error) {
		if v.Kind == value.KindObject && v.Obj != nil && v.Obj.SetData != nil {
			return v.Obj.SetData, nil
		}
		return nil, &ignition.JSException{Val: iso.MakeError("TypeError", "Method requires a Set")}
	}
	newSetVal := func(items []value.Value) value.Value {
		o := value.NewObject(iso.shapes, sp)
		o.SetData = &value.JSSet{}
		for _, it := range items {
			o.SetData.Add(it)
		}
		return value.FromObject(o)
	}

	sp.Set("union", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		items := append([]value.Value(nil), a.Items...)
		items = append(items, b.Items...)
		return newSetVal(items), nil
	}))

	sp.Set("intersection", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		var items []value.Value
		for _, it := range a.Items {
			if b.Has(it) {
				items = append(items, it)
			}
		}
		return newSetVal(items), nil
	}))

	sp.Set("difference", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		var items []value.Value
		for _, it := range a.Items {
			if !b.Has(it) {
				items = append(items, it)
			}
		}
		return newSetVal(items), nil
	}))

	sp.Set("symmetricDifference", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		var items []value.Value
		for _, it := range a.Items {
			if !b.Has(it) {
				items = append(items, it)
			}
		}
		for _, it := range b.Items {
			if !a.Has(it) {
				items = append(items, it)
			}
		}
		return newSetVal(items), nil
	}))

	sp.Set("isSubsetOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		for _, it := range a.Items {
			if !b.Has(it) {
				return value.FromBool(false), nil
			}
		}
		return value.FromBool(true), nil
	}))

	sp.Set("isSupersetOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		for _, it := range b.Items {
			if !a.Has(it) {
				return value.FromBool(false), nil
			}
		}
		return value.FromBool(true), nil
	}))

	sp.Set("isDisjointFrom", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		a, err := extractSet(this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		b, err := extractSet(args[0])
		if err != nil {
			return value.Undefined(), err
		}
		for _, it := range a.Items {
			if b.Has(it) {
				return value.FromBool(false), nil
			}
		}
		return value.FromBool(true), nil
	}))
}

// --- Promise.withResolvers, Promise.try, RegExp.escape ---

func (iso *Isolate) installES2026PromiseAndRegExp() {
	if pVal, ok := iso.global.Get("Promise"); ok && pVal.Kind == value.KindFunction && pVal.Fn != nil {
		pVal.Fn.Props.Set("withResolvers", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			p, resolve, reject := iso.NewPendingPromise()
			out := value.NewObject(iso.shapes, iso.objProto)
			out.Set("promise", p)
			out.Set("resolve", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
				var v value.Value
				if len(args) > 0 {
					v = args[0]
				}
				resolve(v)
				return value.Undefined(), nil
			}))
			out.Set("reject", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
				var v value.Value
				if len(args) > 0 {
					v = args[0]
				}
				reject(v)
				return value.Undefined(), nil
			}))
			return value.FromObject(out), nil
		}))

		pVal.Fn.Props.Set("try", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
				return iso.NewRejectedPromise(iso.MakeError("TypeError", "Promise.try requires a callable function")), nil
			}
			res, err := iso.Call(ctx, args[0], value.Undefined(), args[1:])
			if err != nil {
				if je, ok := err.(*ignition.JSException); ok {
					return iso.NewRejectedPromise(je.Val), nil
				}
				return iso.NewRejectedPromise(iso.MakeError("Error", err.Error())), nil
			}
			if res.Kind == value.KindObject && res.Obj != nil && res.Obj.PromiseData != nil {
				return res, nil
			}
			return iso.NewResolvedPromise(res), nil
		}))
	}

	if reVal, ok := iso.global.Get("RegExp"); ok && reVal.Kind == value.KindFunction && reVal.Fn != nil {
		reVal.Fn.Props.Set("escape", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 || args[0].Kind != value.KindString {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "RegExp.escape requires a string argument")}
			}
			var b strings.Builder
			for i, r := range args[0].Str {
				if i == 0 && ((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
					// ES2025 RegExp.escape hex-escapes leading ASCII alphanumeric characters.
					b.WriteString(`\x`)
					const hex = "0123456789abcdef"
					b.WriteByte(hex[(r>>4)&0xf])
					b.WriteByte(hex[r&0xf])
					continue
				}
				switch r {
				case '^', '$', '\\', '.', '*', '+', '?', '(', ')', '[', ']', '{', '}', '|', '/':
					b.WriteByte('\\')
					b.WriteRune(r)
				default:
					b.WriteRune(r)
				}
			}
			return value.FromString(b.String()), nil
		}))
	}
}

// --- Array/TypedArray/String modern methods & ES2025 Iterator Helpers ---

func (iso *Isolate) installES2026StringAndIteratorHelpers() {
	ap := iso.arrProto
	if !ap.HasOwn("at") {
		ap.Set("at", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			if this.Kind != value.KindArray || this.Arr == nil {
				return value.Undefined(), nil
			}
			n := len(this.Arr.Elements)
			idx := 0
			if len(args) > 0 {
				idx = int(args[0].ToInt32())
			}
			if idx < 0 {
				idx += n
			}
			if idx < 0 || idx >= n {
				return value.Undefined(), nil
			}
			return this.Arr.Elements[idx], nil
		}))
	}
	if !ap.HasOwn("flat") {
		var flatten func(elems []value.Value, depth int, dst *[]value.Value)
		flatten = func(elems []value.Value, depth int, dst *[]value.Value) {
			for _, el := range elems {
				if depth > 0 && el.Kind == value.KindArray && el.Arr != nil {
					flatten(el.Arr.Elements, depth-1, dst)
				} else {
					*dst = append(*dst, el)
				}
			}
		}
		ap.Set("flat", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			if this.Kind != value.KindArray || this.Arr == nil {
				return value.FromArray(value.NewArray(nil, ap)), nil
			}
			depth := 1
			if len(args) > 0 && args[0].Kind != value.KindUndefined {
				f := args[0].ToNumber()
				if f > 1000 {
					depth = 1000
				} else {
					depth = int(f)
				}
			}
			var out []value.Value
			flatten(this.Arr.Elements, depth, &out)
			return value.FromArray(value.NewArray(out, ap)), nil
		}))
	}
	if !ap.HasOwn("flatMap") {
		ap.Set("flatMap", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
			if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
				return value.FromArray(value.NewArray(nil, ap)), nil
			}
			cb := args[0]
			thisArg := value.Undefined()
			if len(args) > 1 {
				thisArg = args[1]
			}
			var out []value.Value
			for i, el := range this.Arr.Elements {
				r, err := iso.Call(ctx, cb, thisArg, []value.Value{el, value.Smi(int32(i)), this})
				if err != nil {
					return value.Undefined(), err
				}
				if r.Kind == value.KindArray && r.Arr != nil {
					out = append(out, r.Arr.Elements...)
				} else {
					out = append(out, r)
				}
			}
			return value.FromArray(value.NewArray(out, ap)), nil
		}))
	}
	if !ap.HasOwn("reduceRight") {
		ap.Set("reduceRight", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
			if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
				return value.Undefined(), nil
			}
			elems := this.Arr.Elements
			if len(elems) == 0 && len(args) < 2 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reduce of empty array with no initial value")}
			}
			start := len(elems) - 1
			var acc value.Value
			if len(args) >= 2 {
				acc = args[1]
			} else {
				acc = elems[start]
				start--
			}
			for i := start; i >= 0; i-- {
				var err error
				acc, err = iso.Call(ctx, args[0], value.Undefined(), []value.Value{acc, elems[i], value.Smi(int32(i)), this})
				if err != nil {
					return value.Undefined(), err
				}
			}
			return acc, nil
		}))
	}

	// TypedArray.prototype.at & findLast / findLastIndex
	tap := iso.taProto
	if tap != nil {
		if !tap.HasOwn("at") {
			tap.Set("at", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
				if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
					return value.Undefined(), nil
				}
				ta := this.Obj.TypedArrayData
				idx := 0
				if len(args) > 0 {
					idx = int(args[0].ToInt32())
				}
				if idx < 0 {
					idx += ta.Length
				}
				if idx < 0 || idx >= ta.Length {
					return value.Undefined(), nil
				}
				return ta.GetElement(idx), nil
			}))
		}
		if !tap.HasOwn("findLast") {
			tap.Set("findLast", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
				if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil || len(args) == 0 {
					return value.Undefined(), nil
				}
				ta := this.Obj.TypedArrayData
				for i := ta.Length - 1; i >= 0; i-- {
					el := ta.GetElement(i)
					r, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i)), this})
					if err != nil {
						return value.Undefined(), err
					}
					if r.Truthy() {
						return el, nil
					}
				}
				return value.Undefined(), nil
			}))
		}
	}

	// String.prototype.{at, isWellFormed, toWellFormed, localeCompare, normalize, trimLeft, trimRight} + String.raw
	sp := iso.strProto
	if !sp.HasOwn("at") {
		sp.Set("at", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			s := this.ToString()
			n := value.UTF16Len(s)
			idx := 0
			if len(args) > 0 {
				idx = int(args[0].ToInt32())
			}
			if idx < 0 {
				idx += n
			}
			ch, ok := value.UTF16CharAt(s, idx)
			if !ok {
				return value.Undefined(), nil
			}
			return value.FromString(ch), nil
		}))
	}
	if !sp.HasOwn("isWellFormed") {
		sp.Set("isWellFormed", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			return value.FromBool(utf8.ValidString(this.ToString())), nil
		}))
	}
	if !sp.HasOwn("toWellFormed") {
		sp.Set("toWellFormed", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			return value.FromString(strings.ToValidUTF8(this.ToString(), "\uFFFD")), nil
		}))
	}
	if !sp.HasOwn("localeCompare") {
		sp.Set("localeCompare", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			other := ""
			if len(args) > 0 {
				other = args[0].ToString()
			}
			return value.Smi(int32(strings.Compare(this.ToString(), other))), nil
		}))
	}
	if !sp.HasOwn("normalize") {
		sp.Set("normalize", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			return value.FromString(this.ToString()), nil
		}))
	}
	if ts, ok := sp.Get("trimStart"); ok && !sp.HasOwn("trimLeft") {
		sp.Set("trimLeft", ts)
	}
	if te, ok := sp.Get("trimEnd"); ok && !sp.HasOwn("trimRight") {
		sp.Set("trimRight", te)
	}
	if strVal, ok := iso.global.Get("String"); ok && strVal.Kind == value.KindFunction && strVal.Fn != nil && !strVal.Fn.Props.HasOwn("raw") {
		strVal.Fn.Props.Set("raw", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			// args[0] is the template object: an Array carrying .raw for a real
			// tagged template, or any object with a raw array-like.
			if len(args) == 0 || args[0].Kind == value.KindUndefined || args[0].Kind == value.KindNull {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot convert undefined or null to object")}
			}
			rawVal, err := ignition.EvalGetNamed(ctx, iso, args[0], "raw")
			if err != nil {
				return value.Undefined(), err
			}
			lv, err := ignition.EvalGetNamed(ctx, iso, rawVal, "length")
			if err != nil {
				return value.Undefined(), err
			}
			n := int(lv.ToInt32())
			var b strings.Builder
			for i := 0; i < n; i++ {
				part, err := ignition.EvalGetKeyedSlow(ctx, iso, rawVal, value.Smi(int32(i)))
				if err != nil {
					return value.Undefined(), err
				}
				b.WriteString(part.ToString())
				if i+1 < len(args) && i+1 < n {
					b.WriteString(args[i+1].ToString())
				}
			}
			return value.FromString(b.String()), nil
		}))
	}

	// ES2025 Iterator global & Iterator.prototype helpers
	itProto := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		itProto.Set(symTag.Key, value.FromString("Iterator Helper"))
	}
	if symIt := iso.wellKnownSym["iterator"]; symIt != nil {
		itProto.Set(symIt.Key, value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			return this, nil
		}))
	}

	makeSliceIter := func(items []value.Value) value.Value {
		idx := 0
		o := value.NewObject(iso.shapes, itProto)
		o.Set("next", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			res := value.NewObject(iso.shapes, iso.objProto)
			if idx < len(items) {
				res.Set("value", items[idx])
				res.Set("done", value.FromBool(false))
				idx++
			} else {
				res.Set("value", value.Undefined())
				res.Set("done", value.FromBool(true))
			}
			return value.FromObject(res), nil
		}))
		return value.FromObject(o)
	}

	drainIter := func(ctx context.Context, it value.Value) ([]value.Value, error) {
		if it.Kind == value.KindArray && it.Arr != nil {
			return append([]value.Value(nil), it.Arr.Elements...), nil
		}
		if it.Kind == value.KindObject && it.Obj != nil {
			if it.Obj.SetData != nil {
				return append([]value.Value(nil), it.Obj.SetData.Items...), nil
			}
			target := it
			if symIt := iso.wellKnownSym["iterator"]; symIt != nil {
				if fn, ok := it.Obj.Get(symIt.Key); ok && (fn.Kind == value.KindFunction || fn.Kind == value.KindNative) {
					if v, err := iso.Call(ctx, fn, it, nil); err == nil && v.Kind == value.KindObject && v.Obj != nil {
						target = v
					}
				}
			}
			if nextFn, ok := target.Obj.Get("next"); ok && (nextFn.Kind == value.KindFunction || nextFn.Kind == value.KindNative) {
				var out []value.Value
				for step := 0; step < 1000000; step++ {
					stepRes, err := iso.Call(ctx, nextFn, target, nil)
					if err != nil {
						return nil, err
					}
					if stepRes.Kind != value.KindObject || stepRes.Obj == nil {
						break
					}
					if done, ok := stepRes.Obj.Get("done"); ok && done.Truthy() {
						break
					}
					v, _ := stepRes.Obj.Get("value")
					out = append(out, v)
				}
				return out, nil
			}
		}
		return nil, nil
	}

	itProto.Set("toArray", value.FromNative(func(ctx context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		return value.FromArray(value.NewArray(items, ap)), nil
	}))
	itProto.Set("map", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Iterator.prototype.map requires a callback")}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		out := make([]value.Value, len(items))
		for i, el := range items {
			v, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
			out[i] = v
		}
		return makeSliceIter(out), nil
	}))
	itProto.Set("filter", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Iterator.prototype.filter requires a callback")}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		var out []value.Value
		for i, el := range items {
			v, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
			if v.Truthy() {
				out = append(out, el)
			}
		}
		return makeSliceIter(out), nil
	}))
	itProto.Set("take", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		lim := 0
		if len(args) > 0 {
			lim = int(args[0].ToInt32())
			if lim < 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Iterator.prototype.take limit must be non-negative")}
			}
		}
		if this.Kind == value.KindObject && this.Obj != nil {
			if nextFn, ok := this.Obj.Get("next"); ok && (nextFn.Kind == value.KindFunction || nextFn.Kind == value.KindNative) {
				var out []value.Value
				for i := 0; i < lim; i++ {
					stepRes, err := iso.Call(ctx, nextFn, this, nil)
					if err != nil {
						return value.Undefined(), err
					}
					if stepRes.Kind != value.KindObject || stepRes.Obj == nil {
						break
					}
					if done, ok := stepRes.Obj.Get("done"); ok && done.Truthy() {
						break
					}
					v, _ := stepRes.Obj.Get("value")
					out = append(out, v)
				}
				return makeSliceIter(out), nil
			}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		if lim < len(items) {
			items = items[:lim]
		}
		return makeSliceIter(items), nil
	}))
	itProto.Set("drop", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		skip := 0
		if len(args) > 0 {
			skip = int(args[0].ToInt32())
			if skip < 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Iterator.prototype.drop count must be non-negative")}
			}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		if skip >= len(items) {
			items = nil
		} else {
			items = items[skip:]
		}
		return makeSliceIter(items), nil
	}))
	itProto.Set("forEach", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Iterator.prototype.forEach requires a callback")}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		for i, el := range items {
			if _, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))}); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	}))
	itProto.Set("reduce", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Iterator.prototype.reduce requires a callback")}
		}
		items, err := drainIter(ctx, this)
		if err != nil {
			return value.Undefined(), err
		}
		if len(items) == 0 && len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reduce of empty iterator with no initial value")}
		}
		start := 0
		var acc value.Value
		if len(args) >= 2 {
			acc = args[1]
		} else {
			acc = items[0]
			start = 1
		}
		for i := start; i < len(items); i++ {
			acc, err = iso.Call(ctx, args[0], value.Undefined(), []value.Value{acc, items[i], value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
		}
		return acc, nil
	}))
	itProto.Set("some", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		items, err := drainIter(ctx, this)
		if err != nil || len(args) == 0 {
			return value.FromBool(false), err
		}
		for i, el := range items {
			r, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
			if r.Truthy() {
				return value.FromBool(true), nil
			}
		}
		return value.FromBool(false), nil
	}))
	itProto.Set("every", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		items, err := drainIter(ctx, this)
		if err != nil || len(args) == 0 {
			return value.FromBool(true), err
		}
		for i, el := range items {
			r, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
			if !r.Truthy() {
				return value.FromBool(false), nil
			}
		}
		return value.FromBool(true), nil
	}))
	itProto.Set("find", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		items, err := drainIter(ctx, this)
		if err != nil || len(args) == 0 {
			return value.Undefined(), err
		}
		for i, el := range items {
			r, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
			if err != nil {
				return value.Undefined(), err
			}
			if r.Truthy() {
				return el, nil
			}
		}
		return value.Undefined(), nil
	}))

	itCtor := iso.newNativeCtor("Iterator", itProto, func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == itProto {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Abstract class Iterator not directly constructable")}
		}
		return this, nil
	})
	itCtor.Props.Set("from", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Iterator.from requires an argument")}
		}
		items, err := drainIter(ctx, args[0])
		if err != nil {
			return value.Undefined(), err
		}
		return makeSliceIter(items), nil
	}))
	iso.global.Set("Iterator", value.FromFunc(itCtor))

	// ES2025 Uint8Array Base64 & Hex methods (Chrome 140 / V8 14.0)
	if u8Proto := iso.taProtos["Uint8Array"]; u8Proto != nil {
		u8Bytes := func(this value.Value) ([]byte, error) {
			if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil || this.Obj.TypedArrayData.Kind != "Uint8Array" {
				return nil, &ignition.JSException{Val: iso.MakeError("TypeError", "Method requires a Uint8Array receiver")}
			}
			ta := this.Obj.TypedArrayData
			return ta.Buffer.Data[ta.ByteOffset : ta.ByteOffset+ta.Length], nil
		}
		u8Proto.Set("toBase64", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			b, err := u8Bytes(this)
			if err != nil {
				return value.Undefined(), err
			}
			return value.FromString(base64.StdEncoding.EncodeToString(b)), nil
		}))
		u8Proto.Set("toHex", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			b, err := u8Bytes(this)
			if err != nil {
				return value.Undefined(), err
			}
			return value.FromString(hex.EncodeToString(b)), nil
		}))
		if u8Ctor, ok := iso.global.Get("Uint8Array"); ok && u8Ctor.Kind == value.KindFunction && u8Ctor.Fn != nil {
			newU8 := func(raw []byte) value.Value {
				ab := &value.JSArrayBuffer{Data: raw}
				abObj := value.NewObject(iso.shapes, iso.abProto)
				abObj.ArrayBufferData = ab
				obj := value.NewObject(iso.shapes, u8Proto)
				obj.TypedArrayData = &value.JSTypedArray{
					Kind: "Uint8Array", Buffer: ab, BufferObj: abObj,
					ByteOffset: 0, Length: len(raw), BytesPerElement: 1,
				}
				return value.FromObject(obj)
			}
			u8Ctor.Fn.Props.Set("fromBase64", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
				if len(args) == 0 || args[0].Kind != value.KindString {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Uint8Array.fromBase64 requires a string")}
				}
				raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(args[0].Str))
				if err != nil {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", "Invalid base64 string")}
				}
				return newU8(raw), nil
			}))
			u8Ctor.Fn.Props.Set("fromHex", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
				if len(args) == 0 || args[0].Kind != value.KindString {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Uint8Array.fromHex requires a string")}
				}
				raw, err := hex.DecodeString(args[0].Str)
				if err != nil {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", "Invalid hex string")}
				}
				return newU8(raw), nil
			}))
		}
	}
}
