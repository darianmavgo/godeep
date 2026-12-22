package v8

import (
	"context"
	"unicode/utf8"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// installIterators exposes the built-in @@iterator methods as real
// properties (Array.prototype[Symbol.iterator], String, Map, Set, typed
// arrays, arguments), so `obj[Symbol.iterator]` is a function as in V8 and
// polyfills such as webcomponents-sd's iterator helpers work.
func (iso *Isolate) installIterators() {
	sym := iso.wellKnownSym["iterator"]
	if sym == nil {
		return
	}
	listProto := value.NewObject(iso.shapes, iso.objProto)
	listProto.Set(sym.Key, value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return this, nil
	}))
	if tag := iso.wellKnownSym["toStringTag"]; tag != nil {
		listProto.Set(tag.Key, value.FromString("Array Iterator"))
	}
	listIter := func(next func() (value.Value, bool)) value.Value {
		it := value.NewObject(iso.shapes, listProto)
		done := false
		it.Set("next", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			res := value.NewObject(iso.shapes, iso.objProto)
			var v value.Value
			ok := false
			if !done {
				v, ok = next()
				done = !ok
			}
			if ok {
				res.Set("value", v)
				res.Set("done", value.FromBool(false))
			} else {
				res.Set("value", value.Undefined())
				res.Set("done", value.FromBool(true))
			}
			return value.FromObject(res), nil
		}))
		return value.FromObject(it)
	}
	// indexed iterates this.length / this[i] live, as %ArrayIteratorPrototype% does.
	indexed := func(ctx context.Context, this value.Value) value.Value {
		i := 0
		return listIter(func() (value.Value, bool) {
			switch this.Kind {
			case value.KindArray:
				if this.Arr == nil || i >= len(this.Arr.Elements) {
					return value.Value{}, false
				}
				v := this.Arr.GetIndex(i)
				i++
				return v, true
			case value.KindObject:
				if this.Obj != nil && this.Obj.TypedArrayData != nil {
					if i >= this.Obj.TypedArrayData.Length {
						return value.Value{}, false
					}
					v := this.Obj.TypedArrayData.GetElement(i)
					i++
					return v, true
				}
			}
			n, err := ignition.EvalGetKeyedSlow(ctx, iso, this, value.FromString("length"))
			if err != nil || float64(i) >= n.ToNumber() {
				return value.Value{}, false
			}
			v, err := ignition.EvalGetKeyedSlow(ctx, iso, this, value.Smi(int32(i)))
			if err != nil {
				return value.Value{}, false
			}
			i++
			return v, true
		})
	}
	values := value.FromNative(func(ctx context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return indexed(ctx, this), nil
	})
	iso.arrProto.Set(sym.Key, values)
	if _, ok := iso.arrProto.Get("values"); !ok {
		iso.arrProto.Set("values", values)
	}
	if iso.taProto != nil {
		iso.taProto.Set(sym.Key, values)
	}
	for _, p := range iso.taProtos {
		p.Set(sym.Key, values)
	}

	iso.strProto.Set(sym.Key, value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		s := this.ToString()
		pos := 0
		return listIter(func() (value.Value, bool) {
			if pos >= len(s) {
				return value.Value{}, false
			}
			_, n := utf8.DecodeRuneInString(s[pos:])
			ch := s[pos : pos+n]
			pos += n
			return value.FromString(ch), true
		}), nil
	}))

	// Map/Set: iterate a snapshot of the entries returned by the existing
	// entries()/values() methods.
	fromMethod := func(proto *value.Object, method string) {
		if proto == nil {
			return
		}
		m, ok := proto.Get(method)
		if !ok {
			return
		}
		proto.Set(sym.Key, value.FromNative(func(ctx context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			v, err := iso.Call(ctx, m, this, nil)
			if err != nil {
				return value.Undefined(), err
			}
			return indexed(ctx, v), nil
		}))
	}
	fromMethod(iso.mapProto, "entries")
	fromMethod(iso.setProto, "values")
}
