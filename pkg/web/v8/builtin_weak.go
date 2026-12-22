package v8

import (
	"context"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installWeakCollections() {
	// --- WeakMap ---
	wmProto := iso.weakMapProto
	wmProto.Set("get", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakMapData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		v, _ := this.Obj.WeakMapData.Get(args[0])
		return v, nil
	}))
	wmProto.Set("set", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakMapData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Method WeakMap.prototype.set called on incompatible receiver")}
		}
		var k, v value.Value
		if len(args) > 0 {
			k = args[0]
		}
		if len(args) > 1 {
			v = args[1]
		}
		if !this.Obj.WeakMapData.Set(k, v) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid value used as weak map key")}
		}
		return this, nil
	}))
	wmProto.Set("has", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakMapData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.WeakMapData.Has(args[0])), nil
	}))
	wmProto.Set("delete", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakMapData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.WeakMapData.Delete(args[0])), nil
	}))

	wmCtor := iso.newNativeCtor("WeakMap", wmProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		obj := value.NewObject(iso.shapes, wmProto)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.WeakMapData = value.NewJSWeakMap()
		if len(args) > 0 && args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, pair := range args[0].Arr.Elements {
				if pair.Kind == value.KindArray && pair.Arr != nil && len(pair.Arr.Elements) >= 2 {
					obj.WeakMapData.Set(pair.Arr.Elements[0], pair.Arr.Elements[1])
				}
			}
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("WeakMap", value.FromFunc(wmCtor))

	// --- WeakSet ---
	wsProto := iso.weakSetProto
	wsProto.Set("add", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakSetData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Method WeakSet.prototype.add called on incompatible receiver")}
		}
		var k value.Value
		if len(args) > 0 {
			k = args[0]
		}
		if !this.Obj.WeakSetData.Add(k) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Invalid value used in weak set")}
		}
		return this, nil
	}))
	wsProto.Set("has", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakSetData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.WeakSetData.Has(args[0])), nil
	}))
	wsProto.Set("delete", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.WeakSetData == nil || len(args) == 0 {
			return value.FromBool(false), nil
		}
		return value.FromBool(this.Obj.WeakSetData.Delete(args[0])), nil
	}))

	wsCtor := iso.newNativeCtor("WeakSet", wsProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		obj := value.NewObject(iso.shapes, wsProto)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.WeakSetData = value.NewJSWeakSet()
		if len(args) > 0 && args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, el := range args[0].Arr.Elements {
				obj.WeakSetData.Add(el)
			}
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("WeakSet", value.FromFunc(wsCtor))
}
