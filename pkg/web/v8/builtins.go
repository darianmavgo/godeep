package v8

import (
	"context"
	"encoding/json"
	"math"
	"math/bits"
	"math/rand"
	"sort"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) newNativeCtor(name string, proto *value.Object, nat value.NativeFunc) *value.Function {
	if proto == nil {
		proto = value.NewObject(iso.shapes, iso.objProto)
	}
	fn := &value.Function{
		Name:   name,
		Proto:  proto,
		Props:  value.NewObject(iso.shapes, iso.funcProto),
		Native: nat,
	}
	proto.DefineProperty("constructor", value.PropDesc{
		HasValue: true, Value: value.FromFunc(fn),
		Writable: true, Enumerable: false, Configurable: true,
	})
	return fn
}

func (iso *Isolate) installBuiltins() {
	iso.global.Set("globalThis", value.FromObject(iso.global))
	iso.global.Set("undefined", value.Undefined())
	iso.global.Set("NaN", value.FromNumber(math.NaN()))
	iso.global.Set("Infinity", value.FromNumber(math.Inf(1)))

	iso.installConsole()
	iso.installSymbol()
	iso.installFunctionProto()
	iso.installObject()
	iso.installErrors()
	iso.installArray()
	iso.installString()
	iso.installMath()
	iso.installJSON()
	iso.installMap()
	iso.installSet()
	iso.installWeakCollections()
	iso.installProxyAndReflect()
	iso.installRegExp()
	iso.installPromise()
	iso.installTypedArrays()
	iso.installDate()
	iso.installPrimitives()
	iso.installBigInt()
	iso.installES2026Builtins()
	iso.installIntl()
	iso.installIterators()
}

func (iso *Isolate) installConsole() {
	consoleObj := value.NewObject(iso.shapes, iso.objProto)
	logFn := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = a.ToString()
		}
		iso.Console = append(iso.Console, strings.Join(parts, " "))
		return value.Undefined(), nil
	})
	for _, m := range []string{"log", "info", "warn", "error", "debug"} {
		consoleObj.Set(m, logFn)
	}
	iso.global.Set("console", value.FromObject(consoleObj))
}

func (iso *Isolate) installFunctionProto() {
	iso.funcProto.Set("call", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var recv value.Value = value.Undefined()
		var callArgs []value.Value
		if len(args) > 0 {
			recv = args[0]
			callArgs = args[1:]
		}
		return iso.Call(ctx, this, recv, callArgs)
	}))
	iso.funcProto.Set("apply", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var recv value.Value = value.Undefined()
		var callArgs []value.Value
		if len(args) > 0 {
			recv = args[0]
		}
		if len(args) > 1 && args[1].Kind == value.KindArray && args[1].Arr != nil {
			callArgs = args[1].Arr.Elements
		} else if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			if lv, ok := args[1].Obj.Get("length"); ok {
				n := int(lv.ToInt32())
				callArgs = make([]value.Value, n)
				for i := 0; i < n; i++ {
					v, _ := args[1].Obj.Get(strconv.Itoa(i))
					callArgs[i] = v
				}
			}
		}
		return iso.Call(ctx, this, recv, callArgs)
	}))
	iso.funcProto.Set("bind", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		target := this
		var boundThis value.Value = value.Undefined()
		var boundArgs []value.Value
		if len(args) > 0 {
			boundThis = args[0]
			boundArgs = append(boundArgs, args[1:]...)
		}
		return value.FromNative(func(ctx context.Context, _ value.Value, callArgs []value.Value) (value.Value, error) {
			all := make([]value.Value, 0, len(boundArgs)+len(callArgs))
			all = append(all, boundArgs...)
			all = append(all, callArgs...)
			return iso.Call(ctx, target, boundThis, all)
		}), nil
	}))
	iso.funcProto.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindFunction && this.Kind != value.KindNative {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Function.prototype.toString requires that 'this' be a Function")}
		}
		return value.FromString(this.ToString()), nil
	}))

	fnCtor := iso.newNativeCtor("Function", iso.funcProto, func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		var params []string
		body := ""
		if len(args) > 0 {
			body = args[len(args)-1].ToString()
			for i := 0; i < len(args)-1; i++ {
				params = append(params, args[i].ToString())
			}
		}
		src := "(function anonymous(" + strings.Join(params, ",") + ") {\n" + body + "\n})"
		return iso.Eval(ctx, src)
	})
	iso.global.Set("Function", value.FromFunc(fnCtor))
}

func (iso *Isolate) targetObject(v value.Value) *value.Object {
	switch v.Kind {
	case value.KindObject:
		if v.Obj != nil && v.Obj.ProxyData != nil {
			return iso.targetObject(v.Obj.ProxyData.Target)
		}
		return v.Obj
	case value.KindFunction:
		if v.Fn != nil {
			if v.Fn.Props == nil {
				v.Fn.Props = value.NewObject(iso.shapes, iso.funcProto)
			}
			return v.Fn.Props
		}
	case value.KindArray:
		// Arrays keep named own properties (and accessors) in Props;
		// getNamedProperty consults it before the prototype.
		if v.Arr != nil {
			if v.Arr.Props == nil {
				v.Arr.Props = value.NewObject(iso.shapes, v.Arr.Proto)
			}
			return v.Arr.Props
		}
	}
	return nil
}

func (iso *Isolate) parsePropDesc(o *value.Object) value.PropDesc {
	var d value.PropDesc
	if o == nil {
		return d
	}
	if v, ok := o.Get("value"); ok {
		d.HasValue = true
		d.Value = v
	}
	if v, ok := o.Get("get"); ok {
		d.HasGet = true
		d.Get = v
	}
	if v, ok := o.Get("set"); ok {
		d.HasSet = true
		d.Set = v
	}
	if v, ok := o.Get("writable"); ok {
		d.Writable = v.Truthy()
	}
	if v, ok := o.Get("enumerable"); ok {
		d.Enumerable = v.Truthy()
	}
	if v, ok := o.Get("configurable"); ok {
		d.Configurable = v.Truthy()
	}
	return d
}

func (iso *Isolate) installObject() {
	iso.objProto.DefineProperty("hasOwnProperty", value.PropDesc{
		HasValue: true,
		Value: value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 {
				return value.FromBool(false), nil
			}
			key := value.PropKey(args[0])
			if o := iso.targetObject(this); o != nil {
				return value.FromBool(o.HasOwn(key)), nil
			}
			if this.Kind == value.KindArray && this.Arr != nil {
				if key == "length" {
					return value.FromBool(true), nil
				}
				idx, err := strconv.Atoi(key)
				return value.FromBool(err == nil && idx >= 0 && idx < len(this.Arr.Elements)), nil
			}
			return value.FromBool(false), nil
		}),
		Writable: true, Enumerable: false, Configurable: true,
	})
	iso.objProto.DefineProperty("toString", value.PropDesc{
		HasValue: true,
		Value: value.FromNative(func(ctx context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			switch this.Kind {
			case value.KindUndefined:
				return value.FromString("[object Undefined]"), nil
			case value.KindNull:
				return value.FromString("[object Null]"), nil
			case value.KindBool:
				return value.FromString("[object Boolean]"), nil
			case value.KindSmi, value.KindNumber:
				return value.FromString("[object Number]"), nil
			case value.KindString:
				return value.FromString("[object String]"), nil
			case value.KindSymbol:
				return value.FromString("[object Symbol]"), nil
			case value.KindBigInt:
				return value.FromString("[object BigInt]"), nil
			case value.KindArray:
				return value.FromString("[object Array]"), nil
			case value.KindFunction, value.KindNative:
				return value.FromString("[object Function]"), nil
			case value.KindObject:
				if this.Obj != nil {
					if sym := iso.WellKnownSymbol("toStringTag"); sym != nil {
						if this.Obj.ProxyData != nil {
							px := this.Obj.ProxyData
							if px.Handler != nil {
								if trap, ok := px.Handler.Get("get"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
									tag, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, value.FromSymbol(sym), this})
									if err != nil {
										return value.Undefined(), err
									}
									if tag.Kind == value.KindString {
										return value.FromString("[object " + tag.Str + "]"), nil
									}
								} else if px.Target.Kind == value.KindObject && px.Target.Obj != nil {
									if _, d := px.Target.Obj.LookupDescriptor(sym.Key); d != nil {
										tag := d.Value
										if d.IsAccessor() && d.HasGet {
											var err error
											tag, err = iso.Call(ctx, d.Get, this, nil)
											if err != nil {
												return value.Undefined(), err
											}
										}
										if tag.Kind == value.KindString {
											return value.FromString("[object " + tag.Str + "]"), nil
										}
									}
								}
							}
						} else if _, d := this.Obj.LookupDescriptor(sym.Key); d != nil {
							var tag value.Value
							if d.IsAccessor() && d.HasGet {
								var err error
								tag, err = iso.Call(ctx, d.Get, this, nil)
								if err != nil {
									return value.Undefined(), err
								}
							} else {
								tag = d.Value
							}
							if tag.Kind == value.KindString {
								return value.FromString("[object " + tag.Str + "]"), nil
							}
						}
					}
					switch {
					case this.Obj.IsError:
						return value.FromString("[object Error]"), nil
					case this.Obj.RegExpData != nil:
						return value.FromString("[object RegExp]"), nil
					case this.Obj.DateData != nil:
						return value.FromString("[object Date]"), nil
					case this.Obj.PromiseData != nil:
						return value.FromString("[object Promise]"), nil
					case this.Obj.MapData != nil:
						return value.FromString("[object Map]"), nil
					case this.Obj.SetData != nil:
						return value.FromString("[object Set]"), nil
					case this.Obj.WeakMapData != nil:
						return value.FromString("[object WeakMap]"), nil
					case this.Obj.WeakSetData != nil:
						return value.FromString("[object WeakSet]"), nil
					case this.Obj.ArrayBufferData != nil:
						return value.FromString("[object ArrayBuffer]"), nil
					case this.Obj.DataViewData != nil:
						return value.FromString("[object DataView]"), nil
					case this.Obj.TypedArrayData != nil:
						return value.FromString("[object " + this.Obj.TypedArrayData.Kind + "]"), nil
					}
				}
				return value.FromString("[object Object]"), nil
			default:
				return value.FromString("[object Object]"), nil
			}
		}),
		Writable: true, Enumerable: false, Configurable: true,
	})

	objectCtor := iso.newNativeCtor("Object", iso.objProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) > 0 && (args[0].Kind == value.KindObject || args[0].Kind == value.KindArray || args[0].Kind == value.KindFunction) {
			return args[0], nil
		}
		return value.FromObject(value.NewObject(iso.shapes, iso.objProto)), nil
	})

	objectCtor.Props.Set("keys", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.ProxyData != nil {
			px := args[0].Obj.ProxyData
			if px.Revoked {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot perform 'ownKeys' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("ownKeys"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target})
					if err != nil {
						return value.Undefined(), err
					}
					if res.Kind == value.KindArray && res.Arr != nil {
						var elems []value.Value
						for _, kv := range res.Arr.Elements {
							if kv.Kind == value.KindSymbol {
								continue
							}
							elems = append(elems, value.FromString(kv.ToString()))
						}
						return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
					}
				}
			}
		}
		if args[0].Kind == value.KindArray && args[0].Arr != nil {
			elems := make([]value.Value, len(args[0].Arr.Elements))
			for i := range args[0].Arr.Elements {
				elems[i] = value.FromString(strconv.Itoa(i))
			}
			return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		ks := o.Keys()
		elems := make([]value.Value, len(ks))
		for i, k := range ks {
			elems[i] = value.FromString(k)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	objectCtor.Props.Set("getOwnPropertyNames", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.ProxyData != nil {
			px := args[0].Obj.ProxyData
			if px.Revoked {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot perform 'ownKeys' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("ownKeys"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target})
					if err != nil {
						return value.Undefined(), err
					}
					if res.Kind == value.KindArray && res.Arr != nil {
						var elems []value.Value
						for _, kv := range res.Arr.Elements {
							if kv.Kind == value.KindSymbol {
								continue
							}
							elems = append(elems, value.FromString(kv.ToString()))
						}
						return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
					}
				}
			}
		}
		if args[0].Kind == value.KindArray && args[0].Arr != nil {
			elems := make([]value.Value, len(args[0].Arr.Elements)+1)
			for i := range args[0].Arr.Elements {
				elems[i] = value.FromString(strconv.Itoa(i))
			}
			elems[len(args[0].Arr.Elements)] = value.FromString("length")
			return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		ks := o.OwnKeys(true)
		elems := make([]value.Value, len(ks))
		for i, k := range ks {
			elems[i] = value.FromString(k)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	objectCtor.Props.Set("getOwnPropertySymbols", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		syms := o.OwnSymbols()
		elems := make([]value.Value, len(syms))
		for i, s := range syms {
			elems[i] = value.FromSymbol(s)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	objectCtor.Props.Set("values", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		ks := o.Keys()
		elems := make([]value.Value, len(ks))
		for i, k := range ks {
			v, _ := o.Get(k)
			elems[i] = v
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	objectCtor.Props.Set("entries", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		ks := o.Keys()
		elems := make([]value.Value, len(ks))
		for i, k := range ks {
			v, _ := o.Get(k)
			elems[i] = value.FromArray(value.NewArray([]value.Value{value.FromString(k), v}, iso.arrProto))
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	objectCtor.Props.Set("fromEntries", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		out := value.NewObject(iso.shapes, iso.objProto)
		if len(args) > 0 && args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, pair := range args[0].Arr.Elements {
				if pair.Kind == value.KindArray && pair.Arr != nil && len(pair.Arr.Elements) >= 2 {
					out.Set(pair.Arr.Elements[0].ToString(), pair.Arr.Elements[1])
				}
			}
		}
		return value.FromObject(out), nil
	}))

	objectCtor.Props.Set("create", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		var proto *value.Object
		if len(args) > 0 && args[0].Kind == value.KindObject {
			proto = args[0].Obj
		}
		obj := value.NewObject(iso.shapes, proto)
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			for _, k := range args[1].Obj.Keys() {
				dv, _ := args[1].Obj.Get(k)
				if dv.Kind == value.KindObject && dv.Obj != nil {
					obj.DefineProperty(k, iso.parsePropDesc(dv.Obj))
				}
			}
		}
		return value.FromObject(obj), nil
	}))

	objectCtor.Props.Set("getPrototypeOf", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Null(), nil
		}
		switch args[0].Kind {
		case value.KindObject:
			if args[0].Obj == nil || args[0].Obj.Proto == nil {
				return value.Null(), nil
			}
			return value.FromObject(args[0].Obj.Proto), nil
		case value.KindArray:
			if args[0].Arr == nil || args[0].Arr.Proto == nil {
				return value.Null(), nil
			}
			return value.FromObject(args[0].Arr.Proto), nil
		case value.KindFunction:
			if args[0].Fn != nil && args[0].Fn.Props != nil && args[0].Fn.Props.Proto != nil {
				return value.FromObject(args[0].Fn.Props.Proto), nil
			}
			return value.FromObject(iso.funcProto), nil
		default:
			return value.Null(), nil
		}
	}))

	objectCtor.Props.Set("setPrototypeOf", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), nil
		}
		var newProto *value.Object
		if args[1].Kind == value.KindObject {
			newProto = args[1].Obj
		}
		switch args[0].Kind {
		case value.KindObject:
			if args[0].Obj != nil {
				args[0].Obj.Proto = newProto
			}
		case value.KindArray:
			if args[0].Arr != nil {
				args[0].Arr.Proto = newProto
			}
		case value.KindFunction:
			if args[0].Fn != nil {
				if args[0].Fn.Props == nil {
					args[0].Fn.Props = value.NewObject(iso.shapes, newProto)
				} else {
					args[0].Fn.Props.Proto = newProto
				}
			}
		}
		return args[0], nil
	}))

	objectCtor.Props.Set("defineProperty", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 3 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Object.defineProperty requires 3 arguments")}
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Object.defineProperty called on non-object")}
		}
		if args[2].Kind != value.KindObject || args[2].Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Property description must be an object")}
		}
		key := value.PropKey(args[1])
		desc := iso.parsePropDesc(args[2].Obj)
		if args[0].Kind == value.KindArray && args[0].Arr != nil && desc.HasValue {
			if idx, ok := ignition.ArrayIndexKey(args[1]); ok {
				args[0].Arr.SetIndex(idx, desc.Value)
				return args[0], nil
			}
		}
		if args[0].Kind == value.KindFunction && args[0].Fn != nil && key == "prototype" && desc.HasValue && desc.Value.Kind == value.KindObject {
			args[0].Fn.Proto = desc.Value.Obj
		}
		o.DefineProperty(key, desc)
		return args[0], nil
	}))

	objectCtor.Props.Set("defineProperties", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Object.defineProperties requires 2 arguments")}
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Object.defineProperties called on non-object")}
		}
		if args[1].Kind == value.KindObject && args[1].Obj != nil {
			for _, k := range args[1].Obj.Keys() {
				dv, _ := args[1].Obj.Get(k)
				if dv.Kind == value.KindObject && dv.Obj != nil {
					o.DefineProperty(k, iso.parsePropDesc(dv.Obj))
				}
			}
			for _, sym := range args[1].Obj.OwnSymbols() {
				dv, _ := args[1].Obj.Get(sym.Key)
				if dv.Kind == value.KindObject && dv.Obj != nil {
					o.DefineProperty(sym.Key, iso.parsePropDesc(dv.Obj))
				}
			}
		}
		return args[0], nil
	}))

	descToObj := func(d *value.PropDesc) value.Value {
		res := value.NewObject(iso.shapes, iso.objProto)
		if d.IsAccessor() {
			if d.HasGet {
				res.Set("get", d.Get)
			} else {
				res.Set("get", value.Undefined())
			}
			if d.HasSet {
				res.Set("set", d.Set)
			} else {
				res.Set("set", value.Undefined())
			}
		} else {
			res.Set("value", d.Value)
			res.Set("writable", value.FromBool(d.Writable))
		}
		res.Set("enumerable", value.FromBool(d.Enumerable))
		res.Set("configurable", value.FromBool(d.Configurable))
		return value.FromObject(res)
	}

	objectCtor.Props.Set("getOwnPropertyDescriptor", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.Undefined(), nil
		}
		d := o.GetOwnDescriptor(value.PropKey(args[1]))
		if d == nil {
			return value.Undefined(), nil
		}
		return descToObj(d), nil
	}))

	objectCtor.Props.Set("getOwnPropertyDescriptors", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		out := value.NewObject(iso.shapes, iso.objProto)
		if len(args) == 0 {
			return value.FromObject(out), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromObject(out), nil
		}
		for _, k := range o.OwnKeys(true) {
			if d := o.GetOwnDescriptor(k); d != nil {
				out.Set(k, descToObj(d))
			}
		}
		for _, sym := range o.OwnSymbols() {
			if d := o.GetOwnDescriptor(sym.Key); d != nil {
				out.Set(sym.Key, descToObj(d))
			}
		}
		return value.FromObject(out), nil
	}))

	objectCtor.Props.Set("assign", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot convert undefined or null to object")}
		}
		dst := iso.targetObject(args[0])
		if dst == nil {
			return args[0], nil
		}
		for _, srcVal := range args[1:] {
			src := iso.targetObject(srcVal)
			if src == nil {
				continue
			}
			for _, k := range src.Keys() {
				v, _ := src.Get(k)
				dst.Set(k, v)
			}
		}
		return args[0], nil
	}))

	objectCtor.Props.Set("hasOwn", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromBool(false), nil
		}
		o := iso.targetObject(args[0])
		if o == nil {
			return value.FromBool(false), nil
		}
		return value.FromBool(o.HasOwn(args[1].ToString())), nil
	}))

	objectCtor.Props.Set("is", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromBool(true), nil
		}
		return value.FromBool(value.SameValueZero(args[0], args[1])), nil
	}))

	objectCtor.Props.Set("freeze", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if args[0].Kind == value.KindObject && args[0].Obj != nil {
			args[0].Obj.Frozen = true
			args[0].Obj.Sealed = true
		} else if args[0].Kind == value.KindArray && args[0].Arr != nil {
			args[0].Arr.Frozen = true
			args[0].Arr.Sealed = true
		}
		return args[0], nil
	}))
	objectCtor.Props.Set("isFrozen", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(true), nil
		}
		switch args[0].Kind {
		case value.KindObject:
			if args[0].Obj == nil {
				return value.FromBool(true), nil
			}
			return value.FromBool(args[0].Obj.Frozen), nil
		case value.KindArray:
			if args[0].Arr == nil {
				return value.FromBool(true), nil
			}
			return value.FromBool(args[0].Arr.Frozen), nil
		case value.KindFunction:
			if args[0].Fn != nil && args[0].Fn.Props != nil {
				return value.FromBool(args[0].Fn.Props.Frozen), nil
			}
			return value.FromBool(false), nil
		default:
			return value.FromBool(true), nil
		}
	}))
	objectCtor.Props.Set("seal", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if args[0].Kind == value.KindObject && args[0].Obj != nil {
			args[0].Obj.Sealed = true
		} else if args[0].Kind == value.KindArray && args[0].Arr != nil {
			args[0].Arr.Sealed = true
		}
		return args[0], nil
	}))
	objectCtor.Props.Set("isSealed", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(true), nil
		}
		switch args[0].Kind {
		case value.KindObject:
			return value.FromBool(args[0].Obj == nil || args[0].Obj.Sealed || args[0].Obj.Frozen), nil
		case value.KindArray:
			return value.FromBool(args[0].Arr == nil || args[0].Arr.Sealed || args[0].Arr.Frozen), nil
		default:
			return value.FromBool(true), nil
		}
	}))
	objectCtor.Props.Set("isExtensible", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		switch args[0].Kind {
		case value.KindObject:
			return value.FromBool(args[0].Obj != nil && !args[0].Obj.Frozen && !args[0].Obj.Sealed), nil
		case value.KindArray:
			return value.FromBool(args[0].Arr != nil && !args[0].Arr.Frozen && !args[0].Arr.Sealed), nil
		default:
			return value.FromBool(false), nil
		}
	}))
	objectCtor.Props.Set("preventExtensions", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if args[0].Kind == value.KindObject && args[0].Obj != nil {
			args[0].Obj.Sealed = true
		} else if args[0].Kind == value.KindArray && args[0].Arr != nil {
			args[0].Arr.Sealed = true
		}
		return args[0], nil
	}))

	iso.global.Set("Object", value.FromFunc(objectCtor))
}

func (iso *Isolate) installErrors() {
	iso.errProto.Set("name", value.FromString("Error"))
	iso.errProto.Set("message", value.FromString(""))
	iso.errProto.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(this.ToString()), nil
	}))

	makeErrCtor := func(name string, proto *value.Object) *value.Function {
		iso.errProtos[name] = proto
		proto.Set("name", value.FromString(name))
		proto.Set("message", value.FromString(""))
		return iso.newNativeCtor(name, proto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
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
	}

	errCtor := makeErrCtor("Error", iso.errProto)
	errCtor.Props.Set("captureStackTrace", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if o := iso.targetObject(args[0]); o != nil {
			name := "Error"
			if nv, ok := o.Get("name"); ok && nv.Kind != value.KindUndefined {
				name = nv.ToString()
			}
			msg := ""
			if mv, ok := o.Get("message"); ok && mv.Kind != value.KindUndefined {
				msg = mv.ToString()
			}
			o.DefineProperty("stack", value.PropDesc{
				HasValue:     true,
				Value:        value.FromString(iso.FormatStack(name, msg)),
				Writable:     true,
				Enumerable:   false,
				Configurable: true,
			})
		}
		return value.Undefined(), nil
	}))
	iso.global.Set("Error", value.FromFunc(errCtor))

	for _, name := range []string{"TypeError", "ReferenceError", "RangeError", "SyntaxError"} {
		subProto := value.NewObject(iso.shapes, iso.errProto)
		ctor := makeErrCtor(name, subProto)
		iso.global.Set(name, value.FromFunc(ctor))
	}
}

func (iso *Isolate) installArray() {
	ap := iso.arrProto

	ap.Set("push", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Smi(0), nil
		}
		this.Arr.Elements = append(this.Arr.Elements, args...)
		return value.Smi(int32(len(this.Arr.Elements))), nil
	}))
	ap.Set("pop", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(this.Arr.Elements) == 0 {
			return value.Undefined(), nil
		}
		last := this.Arr.Elements[len(this.Arr.Elements)-1]
		this.Arr.Elements = this.Arr.Elements[:len(this.Arr.Elements)-1]
		return last, nil
	}))
	ap.Set("shift", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(this.Arr.Elements) == 0 {
			return value.Undefined(), nil
		}
		first := this.Arr.Elements[0]
		this.Arr.Elements = this.Arr.Elements[1:]
		return first, nil
	}))
	ap.Set("unshift", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Smi(0), nil
		}
		if len(args) > 0 {
			this.Arr.Elements = append(append([]value.Value(nil), args...), this.Arr.Elements...)
		}
		return value.Smi(int32(len(this.Arr.Elements))), nil
	}))
	ap.Set("fill", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return this, nil
		}
		n := len(this.Arr.Elements)
		val := value.Undefined()
		if len(args) > 0 {
			val = args[0]
		}
		start, end := 0, n
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			start = clampIdx(int(args[1].ToInt32()), n)
		}
		if len(args) > 2 && args[2].Kind != value.KindUndefined {
			end = clampIdx(int(args[2].ToInt32()), n)
		}
		for i := start; i < end; i++ {
			this.Arr.Elements[i] = val
		}
		return this, nil
	}))
	ap.Set("slice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var src []value.Value
		if this.Kind == value.KindArray && this.Arr != nil {
			src = this.Arr.Elements
		} else if this.Kind == value.KindObject && this.Obj != nil && this.Obj.TypedArrayData != nil {
			ta := this.Obj.TypedArrayData
			n := ta.Length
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
			cp := make([]value.Value, end-start)
			for i := start; i < end; i++ {
				cp[i-start] = ta.GetElement(i)
			}
			return value.FromArray(value.NewArray(cp, iso.arrProto)), nil
		} else if this.Kind == value.KindObject && this.Obj != nil {
			if lv, ok := this.Obj.Get("length"); ok {
				n := int(lv.ToInt32())
				if n > 0 {
					src = make([]value.Value, n)
					for i := 0; i < n; i++ {
						v, _ := this.Obj.Get(strconv.Itoa(i))
						src[i] = v
					}
				}
			}
		} else {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		n := len(src)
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
		cp := make([]value.Value, end-start)
		copy(cp, src[start:end])
		return value.FromArray(value.NewArray(cp, iso.arrProto)), nil
	}))
	ap.Set("splice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		n := len(this.Arr.Elements)
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		start := clampIdx(int(args[0].ToInt32()), n)
		delCount := n - start
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			delCount = int(args[1].ToInt32())
			if delCount < 0 {
				delCount = 0
			}
			if delCount > n-start {
				delCount = n - start
			}
		}
		var insert []value.Value
		if len(args) > 2 {
			insert = args[2:]
		}
		removed := make([]value.Value, delCount)
		copy(removed, this.Arr.Elements[start:start+delCount])
		next := make([]value.Value, 0, n-delCount+len(insert))
		next = append(next, this.Arr.Elements[:start]...)
		next = append(next, insert...)
		next = append(next, this.Arr.Elements[start+delCount:]...)
		this.Arr.Elements = next
		return value.FromArray(value.NewArray(removed, iso.arrProto)), nil
	}))
	ap.Set("map", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		cb := args[0]
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		out := make([]value.Value, len(this.Arr.Elements))
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, thisArg, []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			out[i] = v
		}
		return value.FromArray(value.NewArray(out, iso.arrProto)), nil
	}))
	ap.Set("filter", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		cb := args[0]
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		var out []value.Value
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, thisArg, []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if v.Truthy() {
				out = append(out, el)
			}
		}
		return value.FromArray(value.NewArray(out, iso.arrProto)), nil
	}))
	ap.Set("forEach", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		cb := args[0]
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for i, el := range this.Arr.Elements {
			if _, err := iso.Call(ctx, cb, thisArg, []value.Value{el, value.Smi(int32(i)), this}); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	}))
	ap.Set("reduce", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		cb := args[0]
		elems := this.Arr.Elements
		start := 0
		var acc value.Value
		if len(args) > 1 {
			acc = args[1]
		} else {
			if len(elems) == 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reduce of empty array with no initial value")}
			}
			acc = elems[0]
			start = 1
		}
		for i := start; i < len(elems); i++ {
			var err error
			acc, err = iso.Call(ctx, cb, value.Undefined(), []value.Value{acc, elems[i], value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
		}
		return acc, nil
	}))
	ap.Set("indexOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Smi(-1), nil
		}
		from := 0
		if len(args) > 1 {
			from = int(args[1].ToInt32())
			if from < 0 {
				from = len(this.Arr.Elements) + from
				if from < 0 {
					from = 0
				}
			}
		}
		for i := from; i < len(this.Arr.Elements); i++ {
			if value.StrictEqual(this.Arr.Elements[i], args[0]) {
				return value.Smi(int32(i)), nil
			}
		}
		return value.Smi(-1), nil
	}))
	ap.Set("lastIndexOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Smi(-1), nil
		}
		for i := len(this.Arr.Elements) - 1; i >= 0; i-- {
			if value.StrictEqual(this.Arr.Elements[i], args[0]) {
				return value.Smi(int32(i)), nil
			}
		}
		return value.Smi(-1), nil
	}))
	ap.Set("includes", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		for _, el := range this.Arr.Elements {
			if value.SameValueZero(el, args[0]) {
				return value.FromBool(true), nil
			}
		}
		return value.FromBool(false), nil
	}))
	ap.Set("join", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromString(""), nil
		}
		sep := ","
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			sep = args[0].ToString()
		}
		parts := make([]string, len(this.Arr.Elements))
		for i, el := range this.Arr.Elements {
			if el.Kind == value.KindUndefined || el.Kind == value.KindNull {
				parts[i] = ""
			} else {
				parts[i] = el.ToString()
			}
		}
		return value.FromString(strings.Join(parts, sep)), nil
	}))
	ap.Set("find", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		cb := args[0]
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, value.Undefined(), []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if v.Truthy() {
				return el, nil
			}
		}
		return value.Undefined(), nil
	}))
	ap.Set("findIndex", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.Smi(-1), nil
		}
		cb := args[0]
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, value.Undefined(), []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if v.Truthy() {
				return value.Smi(int32(i)), nil
			}
		}
		return value.Smi(-1), nil
	}))
	ap.Set("some", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		cb := args[0]
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, value.Undefined(), []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if v.Truthy() {
				return value.FromBool(true), nil
			}
		}
		return value.FromBool(false), nil
	}))
	ap.Set("every", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(args) == 0 {
			return value.FromBool(true), nil
		}
		cb := args[0]
		for i, el := range this.Arr.Elements {
			v, err := iso.Call(ctx, cb, value.Undefined(), []value.Value{el, value.Smi(int32(i)), this})
			if err != nil {
				return value.Undefined(), err
			}
			if !v.Truthy() {
				return value.FromBool(false), nil
			}
		}
		return value.FromBool(true), nil
	}))
	ap.Set("concat", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var out []value.Value
		if this.Kind == value.KindArray && this.Arr != nil {
			out = append(out, this.Arr.Elements...)
		}
		for _, a := range args {
			if a.Kind == value.KindArray && a.Arr != nil {
				out = append(out, a.Arr.Elements...)
			} else {
				out = append(out, a)
			}
		}
		return value.FromArray(value.NewArray(out, iso.arrProto)), nil
	}))
	ap.Set("reverse", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindArray && this.Arr != nil {
			es := this.Arr.Elements
			for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
				es[i], es[j] = es[j], es[i]
			}
		}
		return this, nil
	}))
	ap.Set("sort", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return this, nil
		}
		var sortErr error
		if len(args) > 0 && (args[0].Kind == value.KindFunction || args[0].Kind == value.KindNative) {
			cmp := args[0]
			sort.SliceStable(this.Arr.Elements, func(i, j int) bool {
				if sortErr != nil {
					return false
				}
				r, err := iso.Call(ctx, cmp, value.Undefined(), []value.Value{this.Arr.Elements[i], this.Arr.Elements[j]})
				if err != nil {
					sortErr = err
					return false
				}
				return r.ToNumber() < 0
			})
		} else {
			sort.SliceStable(this.Arr.Elements, func(i, j int) bool {
				return this.Arr.Elements[i].ToString() < this.Arr.Elements[j].ToString()
			})
		}
		if sortErr != nil {
			return value.Undefined(), sortErr
		}
		return this, nil
	}))
	ap.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(this.ToString()), nil
	}))

	arrCtor := iso.newNativeCtor("Array", iso.arrProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 1 && args[0].IsNumeric() {
			n := int(args[0].ToInt32())
			if n < 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid array length")}
			}
			return value.FromArray(value.NewArray(make([]value.Value, n), iso.arrProto)), nil
		}
		cp := make([]value.Value, len(args))
		copy(cp, args)
		return value.FromArray(value.NewArray(cp, iso.arrProto)), nil
	})
	arrCtor.Props.Set("isArray", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return value.FromBool(len(args) > 0 && args[0].Kind == value.KindArray), nil
	}))
	arrCtor.Props.Set("from", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		var elems []value.Value
		switch args[0].Kind {
		case value.KindArray:
			if args[0].Arr != nil {
				elems = append(elems, args[0].Arr.Elements...)
			}
		case value.KindString:
			for _, r := range args[0].Str {
				elems = append(elems, value.FromString(string(r)))
			}
		case value.KindObject:
			if args[0].Obj != nil && args[0].Obj.TypedArrayData != nil {
				ta := args[0].Obj.TypedArrayData
				elems = make([]value.Value, ta.Length)
				for i := 0; i < ta.Length; i++ {
					elems[i] = ta.GetElement(i)
				}
			} else if args[0].Obj != nil && args[0].Obj.SetData != nil {
				elems = append(elems, args[0].Obj.SetData.Items...)
			} else if args[0].Obj != nil && args[0].Obj.MapData != nil {
				for _, e := range args[0].Obj.MapData.Entries {
					elems = append(elems, value.FromArray(value.NewArray([]value.Value{e.Key, e.Value}, iso.arrProto)))
				}
			} else if args[0].Obj != nil {
				// Check Symbol.iterator first, then array-like .length.
				iterated := false
				if sym := iso.WellKnownSymbol("iterator"); sym != nil {
					if iterFn, ok := args[0].Obj.Get(sym.Key); ok && (iterFn.Kind == value.KindFunction || iterFn.Kind == value.KindNative) {
						iterObj, err := iso.Call(ctx, iterFn, args[0], nil)
						if err != nil {
							return value.Undefined(), err
						}
						if iterObj.Kind == value.KindObject && iterObj.Obj != nil {
							if nextFn, ok := iterObj.Obj.Get("next"); ok && (nextFn.Kind == value.KindFunction || nextFn.Kind == value.KindNative) {
								iterated = true
								for step := 0; step < 1000000; step++ {
									res, err := iso.Call(ctx, nextFn, iterObj, nil)
									if err != nil {
										return value.Undefined(), err
									}
									if res.Kind != value.KindObject || res.Obj == nil {
										break
									}
									if done, ok := res.Obj.Get("done"); ok && done.Truthy() {
										break
									}
									val, _ := res.Obj.Get("value")
									elems = append(elems, val)
								}
							}
						}
					}
				}
				if !iterated {
					if lv, ok := args[0].Obj.Get("length"); ok {
						n := int(lv.ToInt32())
						if n > 0 {
							elems = make([]value.Value, n)
							for i := 0; i < n; i++ {
								v, _ := args[0].Obj.Get(strconv.Itoa(i))
								elems[i] = v
							}
						}
					}
				}
			}
		}
		if len(args) > 1 && (args[1].Kind == value.KindFunction || args[1].Kind == value.KindNative) {
			for i, el := range elems {
				v, err := iso.Call(ctx, args[1], value.Undefined(), []value.Value{el, value.Smi(int32(i))})
				if err != nil {
					return value.Undefined(), err
				}
				elems[i] = v
			}
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))
	arrCtor.Props.Set("of", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		cp := make([]value.Value, len(args))
		copy(cp, args)
		return value.FromArray(value.NewArray(cp, iso.arrProto)), nil
	}))
	iso.global.Set("Array", value.FromFunc(arrCtor))
}

func clampIdx(idx, n int) int {
	if idx < 0 {
		idx = n + idx
		if idx < 0 {
			return 0
		}
	}
	if idx > n {
		return n
	}
	return idx
}

func (iso *Isolate) installString() {
	sp := iso.strProto

	sp.Set("slice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		n := value.UTF16Len(s)
		start, end := 0, n
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			start = clampIdx(int(args[0].ToInt32()), n)
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = clampIdx(int(args[1].ToInt32()), n)
		}
		if end < start {
			return value.FromString(""), nil
		}
		return value.FromString(value.UTF16Slice(s, start, end)), nil
	}))
	sp.Set("substring", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		n := value.UTF16Len(s)
		start, end := 0, n
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			start = int(args[0].ToInt32())
			if start < 0 {
				start = 0
			}
			if start > n {
				start = n
			}
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = int(args[1].ToInt32())
			if end < 0 {
				end = 0
			}
			if end > n {
				end = n
			}
		}
		if start > end {
			start, end = end, start
		}
		return value.FromString(value.UTF16Slice(s, start, end)), nil
	}))
	sp.Set("indexOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) == 0 {
			return value.Smi(-1), nil
		}
		sub := args[0].ToString()
		from := 0
		if len(args) > 1 {
			from = int(args[1].ToInt32())
			if from < 0 {
				from = 0
			}
			if from > len(s) {
				from = len(s)
			}
		}
		idx := strings.Index(s[from:], sub)
		if idx < 0 {
			return value.Smi(-1), nil
		}
		return value.Smi(int32(from + idx)), nil
	}))
	sp.Set("lastIndexOf", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) == 0 {
			return value.Smi(-1), nil
		}
		return value.Smi(int32(strings.LastIndex(s, args[0].ToString()))), nil
	}))
	sp.Set("includes", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(strings.Contains(this.ToString(), args[0].ToString())), nil
	}))
	sp.Set("startsWith", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		s := this.ToString()
		if len(args) > 1 {
			pos := int(args[1].ToInt32())
			if pos < 0 {
				pos = 0
			}
			if pos > len(s) {
				pos = len(s)
			}
			s = s[pos:]
		}
		return value.FromBool(strings.HasPrefix(s, args[0].ToString())), nil
	}))
	sp.Set("endsWith", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		s := this.ToString()
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end := int(args[1].ToInt32())
			if end < 0 {
				end = 0
			}
			if end < len(s) {
				s = s[:end]
			}
		}
		return value.FromBool(strings.HasSuffix(s, args[0].ToString())), nil
	}))
	sp.Set("split", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) == 0 {
			return value.FromArray(value.NewArray([]value.Value{value.FromString(s)}, iso.arrProto)), nil
		}
		lim := -1
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			lim = int(args[1].ToInt32())
			if lim < 0 {
				lim = 0
			}
		}
		return iso.stringSplit(s, args[0], lim), nil
	}))
	sp.Set("match", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var arg value.Value
		if len(args) > 0 {
			arg = args[0]
		}
		return iso.stringMatch(this.ToString(), arg), nil
	}))
	sp.Set("matchAll", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var arg value.Value
		if len(args) > 0 {
			arg = args[0]
		}
		return iso.stringMatchAll(this.ToString(), arg)
	}))
	sp.Set("search", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var arg value.Value
		if len(args) > 0 {
			arg = args[0]
		}
		return iso.stringSearch(this.ToString(), arg), nil
	}))
	sp.Set("trim", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(strings.TrimSpace(this.ToString())), nil
	}))
	sp.Set("trimStart", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(strings.TrimLeft(this.ToString(), " \t\n\r\f\v")), nil
	}))
	sp.Set("trimEnd", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(strings.TrimRight(this.ToString(), " \t\n\r\f\v")), nil
	}))
	sp.Set("toLowerCase", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(strings.ToLower(this.ToString())), nil
	}))
	sp.Set("toUpperCase", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(strings.ToUpper(this.ToString())), nil
	}))
	sp.Set("replace", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) < 2 {
			return value.FromString(s), nil
		}
		return iso.stringReplace(ctx, s, args[0], args[1], false)
	}))
	sp.Set("replaceAll", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) < 2 {
			return value.FromString(s), nil
		}
		return iso.stringReplace(ctx, s, args[0], args[1], true)
	}))
	sp.Set("codePointAt", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		runes := []rune(this.ToString())
		idx := 0
		if len(args) > 0 {
			idx = int(args[0].ToInt32())
		}
		if idx < 0 || idx >= len(runes) {
			return value.Undefined(), nil
		}
		return value.Smi(int32(runes[idx])), nil
	}))
	sp.Set("charAt", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		idx := 0
		if len(args) > 0 {
			idx = int(args[0].ToInt32())
		}
		ch, ok := value.UTF16CharAt(s, idx)
		if !ok {
			return value.FromString(""), nil
		}
		return value.FromString(ch), nil
	}))
	sp.Set("charCodeAt", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		idx := 0
		if len(args) > 0 {
			idx = int(args[0].ToInt32())
		}
		cu, ok := value.UTF16CharCodeAt(s, idx)
		if !ok {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(cu)), nil
	}))
	sp.Set("repeat", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString(""), nil
		}
		n := int(args[0].ToInt32())
		if n < 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid count value")}
		}
		return value.FromString(strings.Repeat(this.ToString(), n)), nil
	}))
	sp.Set("padStart", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) == 0 {
			return value.FromString(s), nil
		}
		targetLen := int(args[0].ToInt32())
		sLen := value.UTF16Len(s)
		if targetLen <= sLen {
			return value.FromString(s), nil
		}
		pad := " "
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			pad = args[1].ToString()
		}
		padLen := value.UTF16Len(pad)
		if padLen == 0 {
			return value.FromString(s), nil
		}
		need := targetLen - sLen
		reps := (need + padLen - 1) / padLen
		prefix := value.UTF16Slice(strings.Repeat(pad, reps), 0, need)
		return value.FromString(prefix + s), nil
	}))
	sp.Set("padEnd", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		s := this.ToString()
		if len(args) == 0 {
			return value.FromString(s), nil
		}
		targetLen := int(args[0].ToInt32())
		sLen := value.UTF16Len(s)
		if targetLen <= sLen {
			return value.FromString(s), nil
		}
		pad := " "
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			pad = args[1].ToString()
		}
		padLen := value.UTF16Len(pad)
		if padLen == 0 {
			return value.FromString(s), nil
		}
		need := targetLen - sLen
		reps := (need + padLen - 1) / padLen
		suffix := value.UTF16Slice(strings.Repeat(pad, reps), 0, need)
		return value.FromString(s + suffix), nil
	}))
	sp.Set("concat", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var b strings.Builder
		b.WriteString(this.ToString())
		for _, a := range args {
			b.WriteString(a.ToString())
		}
		return value.FromString(b.String()), nil
	}))
	sp.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(this.ToString()), nil
	}))

	strCtor := iso.newNativeCtor("String", iso.strProto, func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString(""), nil
		}
		a := args[0]
		switch a.Kind {
		case value.KindFunction, value.KindNative:
			if ts, ok := iso.funcProto.Get("toString"); ok && (ts.Kind == value.KindFunction || ts.Kind == value.KindNative) {
				res, err := iso.Call(ctx, ts, a, nil)
				if err != nil {
					return value.Undefined(), err
				}
				return value.FromString(res.ToString()), nil
			}
		case value.KindObject:
			if a.Obj != nil {
				if ts, ok := a.Obj.Get("toString"); ok && (ts.Kind == value.KindFunction || ts.Kind == value.KindNative) {
					res, err := iso.Call(ctx, ts, a, nil)
					if err != nil {
						return value.Undefined(), err
					}
					return value.FromString(res.ToString()), nil
				}
			}
		}
		return value.FromString(a.ToString()), nil
	})
	strCtor.Props.Set("fromCharCode", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		runes := make([]rune, len(args))
		for i, a := range args {
			runes[i] = rune(a.ToUint32() & 0xffff)
		}
		return value.FromString(string(runes)), nil
	}))
	strCtor.Props.Set("fromCodePoint", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		runes := make([]rune, len(args))
		for i, a := range args {
			runes[i] = rune(a.ToInt32())
		}
		return value.FromString(string(runes)), nil
	}))
	iso.global.Set("String", value.FromFunc(strCtor))
}

func (iso *Isolate) installMath() {
	m := value.NewObject(iso.shapes, iso.objProto)
	m.Set("PI", value.FromNumber(math.Pi))
	m.Set("E", value.FromNumber(math.E))
	m.Set("LN2", value.FromNumber(math.Ln2))
	m.Set("LN10", value.FromNumber(math.Ln10))
	m.Set("LOG2E", value.FromNumber(math.Log2E))
	m.Set("LOG10E", value.FromNumber(math.Log10E))
	m.Set("SQRT1_2", value.FromNumber(1/math.Sqrt2))
	m.Set("SQRT2", value.FromNumber(math.Sqrt2))

	unary := func(fn func(float64) float64) value.Value {
		return value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 {
				return value.FromNumber(math.NaN()), nil
			}
			return value.FromNumber(fn(args[0].ToNumber())), nil
		})
	}
	m.Set("abs", unary(math.Abs))
	m.Set("sqrt", unary(math.Sqrt))
	m.Set("sin", unary(math.Sin))
	m.Set("cos", unary(math.Cos))
	m.Set("tan", unary(math.Tan))
	m.Set("log", unary(math.Log))
	m.Set("log2", unary(math.Log2))
	m.Set("log10", unary(math.Log10))
	m.Set("log1p", unary(math.Log1p))
	m.Set("exp", unary(math.Exp))
	m.Set("expm1", unary(math.Expm1))
	m.Set("cbrt", unary(math.Cbrt))
	m.Set("cosh", unary(math.Cosh))
	m.Set("sinh", unary(math.Sinh))
	m.Set("tanh", unary(math.Tanh))
	m.Set("acosh", unary(math.Acosh))
	m.Set("asinh", unary(math.Asinh))
	m.Set("atanh", unary(math.Atanh))
	m.Set("fround", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(float64(float32(args[0].ToNumber()))), nil
	}))
	m.Set("f16round", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f := args[0].ToNumber()
		if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
			return value.FromNumber(f), nil
		}
		return value.FromNumber(float64(value.Float16ToFloat32(value.Float32ToFloat16(float32(f))))), nil
	}))
	m.Set("hypot", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Smi(0), nil
		}
		var maxAbs float64
		vals := make([]float64, len(args))
		for i, a := range args {
			v := a.ToNumber()
			if math.IsInf(v, 0) {
				return value.FromNumber(math.Inf(1)), nil
			}
			vals[i] = v
			if math.Abs(v) > maxAbs {
				maxAbs = math.Abs(v)
			}
		}
		var sum float64
		for _, v := range vals {
			if math.IsNaN(v) {
				return value.FromNumber(math.NaN()), nil
			}
			if maxAbs > 0 {
				r := v / maxAbs
				sum += r * r
			}
		}
		if maxAbs == 0 {
			return value.Smi(0), nil
		}
		return value.FromNumber(maxAbs * math.Sqrt(sum)), nil
	}))
	m.Set("trunc", unary(math.Trunc))
	m.Set("floor", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f := math.Floor(args[0].ToNumber())
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return value.FromNumber(f), nil
		}
		return value.FromInt64(int64(f)), nil
	}))
	m.Set("ceil", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f := math.Ceil(args[0].ToNumber())
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return value.FromNumber(f), nil
		}
		return value.FromInt64(int64(f)), nil
	}))
	m.Set("round", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f := math.Floor(args[0].ToNumber() + 0.5)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return value.FromNumber(f), nil
		}
		return value.FromInt64(int64(f)), nil
	}))
	m.Set("pow", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(math.Pow(args[0].ToNumber(), args[1].ToNumber())), nil
	}))
	m.Set("atan2", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(math.Atan2(args[0].ToNumber(), args[1].ToNumber())), nil
	}))
	m.Set("min", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.Inf(1)), nil
		}
		res := args[0].ToNumber()
		for _, a := range args[1:] {
			v := a.ToNumber()
			if math.IsNaN(v) || v < res {
				res = v
			}
		}
		return value.FromNumber(res), nil
	}))
	m.Set("max", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.Inf(-1)), nil
		}
		res := args[0].ToNumber()
		for _, a := range args[1:] {
			v := a.ToNumber()
			if math.IsNaN(v) || v > res {
				res = v
			}
		}
		return value.FromNumber(res), nil
	}))
	m.Set("sign", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f := args[0].ToNumber()
		if math.IsNaN(f) || f == 0 {
			return value.FromNumber(f), nil
		}
		if f > 0 {
			return value.Smi(1), nil
		}
		return value.Smi(-1), nil
	}))
	m.Set("clz32", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Smi(32), nil
		}
		return value.Smi(int32(bits.LeadingZeros32(args[0].ToUint32()))), nil
	}))
	m.Set("imul", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Smi(0), nil
		}
		return value.Smi(args[0].ToInt32() * args[1].ToInt32()), nil
	}))
	m.Set("random", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.FromNumber(rand.Float64()), nil
	}))
	iso.global.Set("Math", value.FromObject(m))
}

func (iso *Isolate) installJSON() {
	jsonObj := value.NewObject(iso.shapes, iso.objProto)
	jsonObj.Set("parse", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", "Unexpected end of JSON input")}
		}
		var raw any
		if err := json.Unmarshal([]byte(args[0].ToString()), &raw); err != nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", err.Error())}
		}
		return iso.fromJSONAny(raw), nil
	}))
	jsonObj.Set("stringify", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if args[0].Kind == value.KindUndefined || args[0].Kind == value.KindFunction || args[0].Kind == value.KindNative {
			return value.Undefined(), nil
		}
		indent := ""
		if len(args) >= 3 {
			switch args[2].Kind {
			case value.KindSmi, value.KindNumber:
				n := int(args[2].ToInt32())
				if n > 10 {
					n = 10
				}
				if n > 0 {
					indent = strings.Repeat(" ", n)
				}
			case value.KindString:
				indent = args[2].Str
				if len(indent) > 10 {
					indent = indent[:10]
				}
			}
		}
		seen := make(map[*value.Object]bool)
		var sb strings.Builder
		ok, err := iso.writeJSONValue(ctx, &sb, args[0], indent, 0, seen)
		if err != nil {
			return value.Undefined(), err
		}
		if !ok {
			return value.Undefined(), nil
		}
		return value.FromString(sb.String()), nil
	}))
	iso.global.Set("JSON", value.FromObject(jsonObj))
}

func (iso *Isolate) writeJSONValue(ctx context.Context, sb *strings.Builder, v value.Value, indent string, depth int, seen map[*value.Object]bool) (bool, error) {
	if v.Kind == value.KindObject && v.Obj != nil {
		if tj, ok := v.Obj.Get("toJSON"); ok && (tj.Kind == value.KindFunction || tj.Kind == value.KindNative) {
			res, err := iso.Call(ctx, tj, v, []value.Value{value.FromString("")})
			if err != nil {
				return false, err
			}
			v = res
		}
	}
	switch v.Kind {
	case value.KindUndefined, value.KindFunction, value.KindNative, value.KindSymbol:
		return false, nil
	case value.KindNull:
		sb.WriteString("null")
		return true, nil
	case value.KindBool:
		if v.Bool {
			sb.WriteString("true")
		} else {
			sb.WriteString("false")
		}
		return true, nil
	case value.KindSmi:
		sb.WriteString(strconv.FormatInt(int64(v.Int), 10))
		return true, nil
	case value.KindNumber:
		if math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
			sb.WriteString("null")
			return true, nil
		}
		sb.WriteString(strconv.FormatFloat(v.Num, 'g', -1, 64))
		return true, nil
	case value.KindString:
		b, _ := json.Marshal(v.Str)
		// Avoid HTML escaping (\u003c etc.) to match JS JSON.stringify
		s := strings.ReplaceAll(string(b), `\u003c`, "<")
		s = strings.ReplaceAll(s, `\u003e`, ">")
		s = strings.ReplaceAll(s, `\u0026`, "&")
		sb.WriteString(s)
		return true, nil
	case value.KindBigInt:
		if bp := iso.bigIntProto; bp != nil {
			if tj, ok := bp.Get("toJSON"); ok && (tj.Kind == value.KindFunction || tj.Kind == value.KindNative) {
				res, err := iso.Call(ctx, tj, v, []value.Value{value.FromString("")})
				if err != nil {
					return false, err
				}
				return iso.writeJSONValue(ctx, sb, res, indent, depth, seen)
			}
		}
		return false, &ignition.JSException{Val: iso.MakeError("TypeError", "Do not know how to serialize a BigInt")}
	case value.KindArray:
		if v.Arr == nil || len(v.Arr.Elements) == 0 {
			sb.WriteString("[]")
			return true, nil
		}
		sb.WriteByte('[')
		for i, el := range v.Arr.Elements {
			if i > 0 {
				sb.WriteByte(',')
			}
			if indent != "" {
				sb.WriteByte('\n')
				sb.WriteString(strings.Repeat(indent, depth+1))
			}
			var tmp strings.Builder
			ok, err := iso.writeJSONValue(ctx, &tmp, el, indent, depth+1, seen)
			if err != nil {
				return false, err
			}
			if !ok {
				sb.WriteString("null")
			} else {
				sb.WriteString(tmp.String())
			}
		}
		if indent != "" {
			sb.WriteByte('\n')
			sb.WriteString(strings.Repeat(indent, depth))
		}
		sb.WriteByte(']')
		return true, nil
	case value.KindObject:
		if v.Obj == nil {
			sb.WriteString("null")
			return true, nil
		}
		if seen[v.Obj] {
			return false, &ignition.JSException{Val: iso.MakeError("TypeError", "Converting circular structure to JSON")}
		}
		seen[v.Obj] = true
		defer delete(seen, v.Obj)
		keys := v.Obj.Keys()
		sb.WriteByte('{')
		written := 0
		for _, k := range keys {
			pv, _ := v.Obj.Get(k)
			var valBuf strings.Builder
			ok, err := iso.writeJSONValue(ctx, &valBuf, pv, indent, depth+1, seen)
			if err != nil {
				return false, err
			}
			if !ok {
				continue
			}
			if written > 0 {
				sb.WriteByte(',')
			}
			if indent != "" {
				sb.WriteByte('\n')
				sb.WriteString(strings.Repeat(indent, depth+1))
			}
			kb, _ := json.Marshal(k)
			sb.Write(kb)
			sb.WriteByte(':')
			if indent != "" {
				sb.WriteByte(' ')
			}
			sb.WriteString(valBuf.String())
			written++
		}
		if written > 0 && indent != "" {
			sb.WriteByte('\n')
			sb.WriteString(strings.Repeat(indent, depth))
		}
		sb.WriteByte('}')
		return true, nil
	default:
		return false, nil
	}
}

func (iso *Isolate) fromJSONAny(v any) value.Value {
	switch x := v.(type) {
	case nil:
		return value.Null()
	case bool:
		return value.FromBool(x)
	case float64:
		if math.Trunc(x) == x && x >= math.MinInt32 && x <= math.MaxInt32 {
			return value.Smi(int32(x))
		}
		return value.FromNumber(x)
	case string:
		return value.FromString(x)
	case []any:
		elems := make([]value.Value, len(x))
		for i, el := range x {
			elems[i] = iso.fromJSONAny(el)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto))
	case map[string]any:
		obj := value.NewObject(iso.shapes, iso.objProto)
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			obj.Set(k, iso.fromJSONAny(x[k]))
		}
		return value.FromObject(obj)
	default:
		return value.Undefined()
	}
}

func (iso *Isolate) toJSONAny(ctx context.Context, v value.Value, seen map[*value.Object]bool) (any, error) {
	if v.Kind == value.KindObject && v.Obj != nil {
		if tj, ok := v.Obj.Get("toJSON"); ok && (tj.Kind == value.KindFunction || tj.Kind == value.KindNative) {
			res, err := iso.Call(ctx, tj, v, []value.Value{value.FromString("")})
			if err != nil {
				return nil, err
			}
			v = res
		}
	}
	switch v.Kind {
	case value.KindUndefined, value.KindNull:
		return nil, nil
	case value.KindBool:
		return v.Bool, nil
	case value.KindSmi:
		return int64(v.Int), nil
	case value.KindNumber:
		if math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
			return nil, nil
		}
		return v.Num, nil
	case value.KindString:
		return v.Str, nil
	case value.KindBigInt:
		if bp := iso.bigIntProto; bp != nil {
			if tj, ok := bp.Get("toJSON"); ok && (tj.Kind == value.KindFunction || tj.Kind == value.KindNative) {
				res, err := iso.Call(ctx, tj, v, []value.Value{value.FromString("")})
				if err != nil {
					return nil, err
				}
				return iso.toJSONAny(ctx, res, seen)
			}
		}
		return nil, &ignition.JSException{Val: iso.MakeError("TypeError", "Do not know how to serialize a BigInt")}
	case value.KindArray:
		if v.Arr == nil {
			return []any{}, nil
		}
		out := make([]any, len(v.Arr.Elements))
		for i, el := range v.Arr.Elements {
			if el.Kind == value.KindUndefined || el.Kind == value.KindFunction || el.Kind == value.KindNative {
				out[i] = nil
				continue
			}
			gv, err := iso.toJSONAny(ctx, el, seen)
			if err != nil {
				return nil, err
			}
			out[i] = gv
		}
		return out, nil
	case value.KindObject:
		if v.Obj == nil {
			return nil, nil
		}
		if seen[v.Obj] {
			return nil, &ignition.JSException{Val: iso.MakeError("TypeError", "Converting circular structure to JSON")}
		}
		seen[v.Obj] = true
		defer delete(seen, v.Obj)
		out := make(map[string]any)
		for _, k := range v.Obj.Keys() {
			pv, _ := v.Obj.Get(k)
			if pv.Kind == value.KindUndefined || pv.Kind == value.KindFunction || pv.Kind == value.KindNative {
				continue
			}
			gv, err := iso.toJSONAny(ctx, pv, seen)
			if err != nil {
				return nil, err
			}
			out[k] = gv
		}
		return out, nil
	default:
		return nil, nil
	}
}

func (iso *Isolate) installMap() {
	mp := iso.mapProto
	mp.DefineProperty("size", value.PropDesc{
		HasGet: true,
		Get: value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			if this.Kind == value.KindObject && this.Obj != nil && this.Obj.MapData != nil {
				return value.Smi(int32(len(this.Obj.MapData.Entries))), nil
			}
			return value.Smi(0), nil
		}),
		Enumerable: false, Configurable: true,
	})
	mp.Set("get", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		v, _ := this.Obj.MapData.Get(args[0])
		return v, nil
	}))
	mp.Set("set", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil {
			return this, nil
		}
		k := value.Undefined()
		v := value.Undefined()
		if len(args) > 0 {
			k = args[0]
		}
		if len(args) > 1 {
			v = args[1]
		}
		this.Obj.MapData.Set(k, v)
		return this, nil
	}))
	mp.Set("has", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.MapData.Has(args[0])), nil
	}))
	mp.Set("delete", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.MapData.Delete(args[0])), nil
	}))
	mp.Set("clear", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.MapData != nil {
			this.Obj.MapData.Clear()
		}
		return value.Undefined(), nil
	}))
	mp.Set("forEach", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		cb := args[0]
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for _, e := range this.Obj.MapData.Entries {
			if _, err := iso.Call(ctx, cb, thisArg, []value.Value{e.Value, e.Key, this}); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	}))
	mp.Set("keys", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		elems := make([]value.Value, len(this.Obj.MapData.Entries))
		for i, e := range this.Obj.MapData.Entries {
			elems[i] = e.Key
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))
	mp.Set("values", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		elems := make([]value.Value, len(this.Obj.MapData.Entries))
		for i, e := range this.Obj.MapData.Entries {
			elems[i] = e.Value
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))
	mp.Set("entries", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.MapData == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		elems := make([]value.Value, len(this.Obj.MapData.Entries))
		for i, e := range this.Obj.MapData.Entries {
			elems[i] = value.FromArray(value.NewArray([]value.Value{e.Key, e.Value}, iso.arrProto))
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	mapCtor := iso.newNativeCtor("Map", iso.mapProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var obj *value.Object
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		} else {
			obj = value.NewObject(iso.shapes, iso.mapProto)
		}
		obj.MapData = &value.JSMap{}
		if len(args) > 0 && args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, pair := range args[0].Arr.Elements {
				if pair.Kind == value.KindArray && pair.Arr != nil && len(pair.Arr.Elements) >= 2 {
					obj.MapData.Set(pair.Arr.Elements[0], pair.Arr.Elements[1])
				}
			}
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("Map", value.FromFunc(mapCtor))
}

func (iso *Isolate) installSet() {
	sp := iso.setProto
	sp.DefineProperty("size", value.PropDesc{
		HasGet: true,
		Get: value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			if this.Kind == value.KindObject && this.Obj != nil && this.Obj.SetData != nil {
				return value.Smi(int32(len(this.Obj.SetData.Items))), nil
			}
			return value.Smi(0), nil
		}),
		Enumerable: false, Configurable: true,
	})
	sp.Set("add", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.SetData == nil {
			return this, nil
		}
		v := value.Undefined()
		if len(args) > 0 {
			v = args[0]
		}
		this.Obj.SetData.Add(v)
		return this, nil
	}))
	sp.Set("has", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.SetData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.SetData.Has(args[0])), nil
	}))
	sp.Set("delete", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.SetData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.SetData.Delete(args[0])), nil
	}))
	sp.Set("clear", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.SetData != nil {
			this.Obj.SetData.Clear()
		}
		return value.Undefined(), nil
	}))
	sp.Set("forEach", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.SetData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		cb := args[0]
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for _, v := range this.Obj.SetData.Items {
			if _, err := iso.Call(ctx, cb, thisArg, []value.Value{v, v, this}); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	}))
	valuesFn := value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.SetData == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		cp := make([]value.Value, len(this.Obj.SetData.Items))
		copy(cp, this.Obj.SetData.Items)
		return value.FromArray(value.NewArray(cp, iso.arrProto)), nil
	})
	sp.Set("values", valuesFn)
	sp.Set("keys", valuesFn)

	setCtor := iso.newNativeCtor("Set", iso.setProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var obj *value.Object
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		} else {
			obj = value.NewObject(iso.shapes, iso.setProto)
		}
		obj.SetData = &value.JSSet{}
		if len(args) > 0 && args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, el := range args[0].Arr.Elements {
				obj.SetData.Add(el)
			}
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("Set", value.FromFunc(setCtor))
}

func (iso *Isolate) installPrimitives() {
	iso.numProto.Set("toString", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		radix := 10
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			radix = int(args[0].ToInt32())
			if radix < 2 || radix > 36 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "toString() radix argument must be between 2 and 36")}
			}
		}
		f := this.ToNumber()
		if radix == 10 || math.IsNaN(f) || math.IsInf(f, 0) {
			return value.FromString(this.ToString()), nil
		}
		if math.Trunc(f) == f && f >= math.MinInt64 && f <= math.MaxInt64 {
			return value.FromString(strconv.FormatInt(int64(f), radix)), nil
		}
		return value.FromString(this.ToString()), nil
	}))
	iso.numProto.Set("toFixed", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		digits := 0
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			digits = int(args[0].ToInt32())
			if digits < 0 || digits > 100 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "toFixed() digits argument must be between 0 and 100")}
			}
		}
		f := this.ToNumber()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return value.FromString(this.ToString()), nil
		}
		return value.FromString(strconv.FormatFloat(f, 'f', digits, 64)), nil
	}))
	iso.numProto.Set("toPrecision", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || args[0].Kind == value.KindUndefined {
			return value.FromString(this.ToString()), nil
		}
		p := int(args[0].ToInt32())
		if p < 1 || p > 100 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "toPrecision() argument must be between 1 and 100")}
		}
		return value.FromString(strconv.FormatFloat(this.ToNumber(), 'g', p, 64)), nil
	}))
	iso.numProto.Set("toExponential", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		prec := -1
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			prec = int(args[0].ToInt32())
		}
		return value.FromString(strconv.FormatFloat(this.ToNumber(), 'e', prec, 64)), nil
	}))
	iso.numProto.Set("valueOf", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromNumber(this.ToNumber()), nil
	}))

	numCtor := iso.newNativeCtor("Number", iso.numProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Smi(0), nil
		}
		f := args[0].ToNumber()
		if math.Trunc(f) == f && f >= math.MinInt32 && f <= math.MaxInt32 {
			return value.Smi(int32(f)), nil
		}
		return value.FromNumber(f), nil
	})
	numCtor.Props.Set("isNaN", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return value.FromBool(len(args) > 0 && args[0].Kind == value.KindNumber && math.IsNaN(args[0].Num)), nil
	}))
	numCtor.Props.Set("isFinite", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || !args[0].IsNumeric() {
			return value.FromBool(false), nil
		}
		f := args[0].ToNumber()
		return value.FromBool(!math.IsNaN(f) && !math.IsInf(f, 0)), nil
	}))
	numCtor.Props.Set("isInteger", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || !args[0].IsNumeric() {
			return value.FromBool(false), nil
		}
		if args[0].Kind == value.KindSmi {
			return value.FromBool(true), nil
		}
		f := args[0].Num
		return value.FromBool(!math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f), nil
	}))
	numCtor.Props.Set("isSafeInteger", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || !args[0].IsNumeric() {
			return value.FromBool(false), nil
		}
		if args[0].Kind == value.KindSmi {
			return value.FromBool(true), nil
		}
		f := args[0].Num
		return value.FromBool(!math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && math.Abs(f) <= 9007199254740991), nil
	}))
	numCtor.Props.Set("MAX_SAFE_INTEGER", value.FromNumber(9007199254740991))
	numCtor.Props.Set("MIN_SAFE_INTEGER", value.FromNumber(-9007199254740991))
	numCtor.Props.Set("EPSILON", value.FromNumber(math.Nextafter(1.0, 2.0)-1.0))
	numCtor.Props.Set("MAX_VALUE", value.FromNumber(math.MaxFloat64))
	numCtor.Props.Set("MIN_VALUE", value.FromNumber(math.SmallestNonzeroFloat64))
	numCtor.Props.Set("POSITIVE_INFINITY", value.FromNumber(math.Inf(1)))
	numCtor.Props.Set("NEGATIVE_INFINITY", value.FromNumber(math.Inf(-1)))
	numCtor.Props.Set("NaN", value.FromNumber(math.NaN()))
	iso.global.Set("Number", value.FromFunc(numCtor))

	iso.boolProto.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromString(this.ToString()), nil
	}))
	iso.boolProto.Set("valueOf", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return value.FromBool(this.Truthy()), nil
	}))

	boolCtor := iso.newNativeCtor("Boolean", iso.boolProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(args[0].Truthy()), nil
	})
	iso.global.Set("Boolean", value.FromFunc(boolCtor))

	iso.global.Set("parseInt", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		base := 10
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			base = int(args[1].ToInt32())
			if base == 0 {
				base = 10
			}
		}
		s := strings.TrimSpace(args[0].ToString())
		if base == 10 && (strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X")) {
			base = 16
			s = s[2:]
		}
		n, err := strconv.ParseInt(s, base, 64)
		if err != nil {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromInt64(n), nil
	}))
	iso.global.Set("parseFloat", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(args[0].ToString()), 64)
		if err != nil {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(f), nil
	}))
	iso.global.Set("isNaN", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(true), nil
		}
		return value.FromBool(math.IsNaN(args[0].ToNumber())), nil
	}))
	iso.global.Set("isFinite", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(false), nil
		}
		f := args[0].ToNumber()
		return value.FromBool(!math.IsNaN(f) && !math.IsInf(f, 0)), nil
	}))
	iso.global.Set("encodeURIComponent", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString("undefined"), nil
		}
		return value.FromString(jsEncodeURI(args[0].ToString(), true)), nil
	}))
	iso.global.Set("decodeURIComponent", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString("undefined"), nil
		}
		out, err := jsDecodeURI(args[0].ToString())
		if err != nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("URIError", "URI malformed")}
		}
		return value.FromString(out), nil
	}))
	iso.global.Set("encodeURI", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString("undefined"), nil
		}
		return value.FromString(jsEncodeURI(args[0].ToString(), false)), nil
	}))
	iso.global.Set("decodeURI", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromString("undefined"), nil
		}
		out, err := jsDecodeURI(args[0].ToString())
		if err != nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("URIError", "URI malformed")}
		}
		return value.FromString(out), nil
	}))
	if pf, ok := iso.global.Get("parseInt"); ok {
		numCtor.Props.Set("parseInt", pf)
	}
	if pf, ok := iso.global.Get("parseFloat"); ok {
		numCtor.Props.Set("parseFloat", pf)
	}
	iso.global.Set("eval", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		if args[0].Kind != value.KindString {
			return args[0], nil
		}
		return iso.Eval(ctx, args[0].Str)
	}))
}

func jsEncodeURI(s string, component bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		safe := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '!' || c == '~' || c == '*' || c == '\'' || c == '(' || c == ')'
		if !component && (c == ';' || c == ',' || c == '/' || c == '?' || c == ':' || c == '@' || c == '&' || c == '=' || c == '+' || c == '$' || c == '#') {
			safe = true
		}
		if safe {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}

func jsDecodeURI(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			b.WriteByte(byte(v))
			i += 2
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String(), nil
}
