package v8

import (
	"context"
	"fmt"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installProxyAndReflect() {
	proxyCtor := iso.newNativeCtor("Proxy", nil, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot create proxy with a non-object as target or handler")}
		}
		target := args[0]
		handler := args[1]
		if (target.Kind != value.KindObject && target.Kind != value.KindArray && target.Kind != value.KindFunction && target.Kind != value.KindNative) ||
			handler.Kind != value.KindObject || handler.Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot create proxy with a non-object as target or handler")}
		}
		obj := value.NewObject(iso.shapes, iso.objProto)
		obj.ProxyData = &value.JSProxy{Target: target, Handler: handler.Obj}
		return value.FromObject(obj), nil
	})
	proxyCtor.Props.Set("revocable", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 || args[1].Kind != value.KindObject || args[1].Obj == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot create proxy with a non-object as target or handler")}
		}
		px := &value.JSProxy{Target: args[0], Handler: args[1].Obj}
		pObj := value.NewObject(iso.shapes, iso.objProto)
		pObj.ProxyData = px
		res := value.NewObject(iso.shapes, iso.objProto)
		res.Set("proxy", value.FromObject(pObj))
		res.Set("revoke", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			px.Revoked = true
			px.Handler = nil
			return value.Undefined(), nil
		}))
		return value.FromObject(res), nil
	}))
	iso.global.Set("Proxy", value.FromFunc(proxyCtor))

	// --- Reflect ---
	reflectObj := value.NewObject(iso.shapes, iso.objProto)

	reflectObj.Set("apply", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 3 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reflect.apply requires 3 arguments")}
		}
		var callArgs []value.Value
		if args[2].Kind == value.KindArray && args[2].Arr != nil {
			callArgs = args[2].Arr.Elements
		}
		return iso.Call(ctx, args[0], args[1], callArgs)
	}))

	reflectObj.Set("construct", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reflect.construct requires at least 2 arguments")}
		}
		var callArgs []value.Value
		if args[1].Kind == value.KindArray && args[1].Arr != nil {
			callArgs = args[1].Arr.Elements
		}
		nt := args[0]
		if len(args) >= 3 && args[2].Kind != value.KindUndefined {
			nt = args[2]
		}
		return iso.Construct(ctx, args[0], callArgs, nt)
	}))

	reflectObj.Set("get", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), nil
		}
		target := args[0]
		key := value.PropKey(args[1])
		recv := target
		if len(args) >= 3 {
			recv = args[2]
		}
		if target.Kind == value.KindObject && target.Obj != nil && target.Obj.ProxyData != nil {
			px := target.Obj.ProxyData
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("get"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					return iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, args[1], recv})
				}
			}
			target = px.Target
		}
		if target.Kind == value.KindArray && target.Arr != nil {
			if key == "length" {
				return value.Smi(int32(len(target.Arr.Elements))), nil
			}
			idx := int(args[1].ToInt32())
			if args[1].Kind == value.KindSmi || fmt.Sprintf("%d", idx) == key {
				return target.Arr.GetIndex(idx), nil
			}
		}
		obj := iso.targetObject(target)
		if obj == nil {
			return value.Undefined(), nil
		}
		_, desc := obj.LookupDescriptor(key)
		if desc == nil {
			return value.Undefined(), nil
		}
		if desc.IsAccessor() {
			if desc.HasGet && (desc.Get.Kind == value.KindFunction || desc.Get.Kind == value.KindNative) {
				return iso.Call(ctx, desc.Get, recv, nil)
			}
			return value.Undefined(), nil
		}
		return desc.Value, nil
	}))

	reflectObj.Set("set", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 3 {
			return value.FromBool(false), nil
		}
		target := args[0]
		key := value.PropKey(args[1])
		val := args[2]
		recv := target
		if len(args) >= 4 {
			recv = args[3]
		}
		if target.Kind == value.KindObject && target.Obj != nil && target.Obj.ProxyData != nil {
			px := target.Obj.ProxyData
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("set"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, args[1], val, recv})
					if err != nil {
						return value.Undefined(), err
					}
					return value.FromBool(res.Truthy()), nil
				}
			}
			target = px.Target
		}
		if target.Kind == value.KindArray && target.Arr != nil {
			idx := int(args[1].ToInt32())
			if args[1].Kind == value.KindSmi || fmt.Sprintf("%d", idx) == key {
				target.Arr.SetIndex(idx, val)
				return value.FromBool(true), nil
			}
		}
		obj := iso.targetObject(target)
		if obj == nil {
			return value.FromBool(false), nil
		}
		if _, desc := obj.LookupDescriptor(key); desc != nil && desc.IsAccessor() {
			if desc.HasSet && (desc.Set.Kind == value.KindFunction || desc.Set.Kind == value.KindNative) {
				_, err := iso.Call(ctx, desc.Set, recv, []value.Value{val})
				return value.FromBool(err == nil), err
			}
			return value.FromBool(false), nil
		}
		return value.FromBool(obj.Set(key, val) >= 0), nil
	}))

	reflectObj.Set("has", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromBool(false), nil
		}
		target := args[0]
		if target.Kind == value.KindObject && target.Obj != nil && target.Obj.ProxyData != nil {
			px := target.Obj.ProxyData
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("has"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, args[1]})
					if err != nil {
						return value.Undefined(), err
					}
					return value.FromBool(res.Truthy()), nil
				}
			}
			target = px.Target
		}
		obj := iso.targetObject(target)
		if obj == nil {
			return value.FromBool(false), nil
		}
		_, desc := obj.LookupDescriptor(value.PropKey(args[1]))
		return value.FromBool(desc != nil), nil
	}))

	reflectObj.Set("deleteProperty", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromBool(false), nil
		}
		target := args[0]
		if target.Kind == value.KindObject && target.Obj != nil && target.Obj.ProxyData != nil {
			px := target.Obj.ProxyData
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("deleteProperty"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, args[1]})
					if err != nil {
						return value.Undefined(), err
					}
					return value.FromBool(res.Truthy()), nil
				}
			}
			target = px.Target
		}
		obj := iso.targetObject(target)
		if obj == nil {
			return value.FromBool(false), nil
		}
		return value.FromBool(obj.Delete(value.PropKey(args[1]))), nil
	}))

	reflectObj.Set("ownKeys", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Reflect.ownKeys called on non-object")}
		}
		target := args[0]
		if target.Kind == value.KindObject && target.Obj != nil && target.Obj.ProxyData != nil {
			px := target.Obj.ProxyData
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("ownKeys"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					return iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target})
				}
			}
			target = px.Target
		}
		var out []value.Value
		if target.Kind == value.KindArray && target.Arr != nil {
			for i := range target.Arr.Elements {
				out = append(out, value.FromString(fmt.Sprintf("%d", i)))
			}
			out = append(out, value.FromString("length"))
			return value.FromArray(value.NewArray(out, iso.arrProto)), nil
		}
		obj := iso.targetObject(target)
		if obj != nil {
			for _, k := range obj.OwnKeys(true) {
				out = append(out, value.FromString(k))
			}
			for _, sym := range obj.OwnSymbols() {
				out = append(out, value.FromSymbol(sym))
			}
		}
		return value.FromArray(value.NewArray(out, iso.arrProto)), nil
	}))

	reflectObj.Set("getOwnPropertyDescriptor", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), nil
		}
		objFn, _ := iso.global.Get("Object")
		if objFn.Kind == value.KindFunction && objFn.Fn != nil && objFn.Fn.Props != nil {
			if fn, ok := objFn.Fn.Props.Get("getOwnPropertyDescriptor"); ok {
				return iso.Call(ctx, fn, objFn, args[:2])
			}
		}
		return value.Undefined(), nil
	}))

	reflectObj.Set("defineProperty", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 3 {
			return value.FromBool(false), nil
		}
		objFn, _ := iso.global.Get("Object")
		if objFn.Kind == value.KindFunction && objFn.Fn != nil && objFn.Fn.Props != nil {
			if fn, ok := objFn.Fn.Props.Get("defineProperty"); ok {
				if _, err := iso.Call(ctx, fn, objFn, args[:3]); err != nil {
					return value.FromBool(false), nil
				}
				return value.FromBool(true), nil
			}
		}
		return value.FromBool(false), nil
	}))

	reflectObj.Set("getPrototypeOf", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Null(), nil
		}
		objFn, _ := iso.global.Get("Object")
		if objFn.Kind == value.KindFunction && objFn.Fn != nil && objFn.Fn.Props != nil {
			if fn, ok := objFn.Fn.Props.Get("getPrototypeOf"); ok {
				return iso.Call(ctx, fn, objFn, args[:1])
			}
		}
		return value.Null(), nil
	}))

	reflectObj.Set("setPrototypeOf", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.FromBool(false), nil
		}
		objFn, _ := iso.global.Get("Object")
		if objFn.Kind == value.KindFunction && objFn.Fn != nil && objFn.Fn.Props != nil {
			if fn, ok := objFn.Fn.Props.Get("setPrototypeOf"); ok {
				if _, err := iso.Call(ctx, fn, objFn, args[:2]); err != nil {
					return value.FromBool(false), nil
				}
				return value.FromBool(true), nil
			}
		}
		return value.FromBool(false), nil
	}))

	reflectObj.Set("isExtensible", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.FromBool(true), nil
	}))
	reflectObj.Set("preventExtensions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.FromBool(true), nil
	}))

	iso.global.Set("Reflect", value.FromObject(reflectObj))
}
