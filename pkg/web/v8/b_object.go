package v8

import (
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// keysOf returns the own string keys of v, all or only the enumerable ones.
func (iso *Isolate) keysOf(ctx Ctx, v V, enumerable bool) ([]string, error) {
	keys, err := ignition.OwnKeys(ctx, iso, v)
	if err != nil {
		return nil, err
	}
	out := keys[:0:0]
	for _, k := range keys {
		if value.IsSymbolKey(k) {
			continue
		}
		if enumerable {
			d, err := ignition.GetOwn(ctx, iso, v, k)
			if err != nil {
				return nil, err
			}
			if d == nil || !d.Enumerable {
				continue
			}
		}
		out = append(out, k)
	}
	return out, nil
}

func (iso *Isolate) strings(l []string) V {
	out := make([]V, len(l))
	for i, s := range l {
		out[i] = str(s)
	}
	return iso.array(out)
}

func (iso *Isolate) definePropertyOrThrow(ctx Ctx, o V, key string, d value.PropDesc) error {
	ok, err := ignition.DefineOwn(ctx, iso, o, key, d)
	if err != nil || ok {
		return err
	}
	if o.Kind() == value.KindObject && o.Obj().ProxyData() != nil {
		return iso.typeError("'defineProperty' on proxy: trap returned falsish for property '%s'", ignition.KeyName(iso, key))
	}
	if own, _ := ignition.HasOwn(ctx, iso, o, key); !own {
		return iso.typeError("Cannot define property %s, object is not extensible", ignition.KeyName(iso, key))
	}
	return iso.typeError("Cannot redefine property: %s", ignition.KeyName(iso, key))
}

func (iso *Isolate) defineProperties(ctx Ctx, o, props V) error {
	p, err := ignition.ToObj(iso, props)
	if err != nil {
		return err
	}
	keys, err := ignition.OwnKeys(ctx, iso, p)
	if err != nil {
		return err
	}
	var ds []value.PropDesc
	var ks []string
	for _, k := range keys {
		own, err := ignition.GetOwn(ctx, iso, p, k)
		if err != nil {
			return err
		}
		if own == nil || !own.Enumerable {
			continue
		}
		v, err := ignition.GetV(ctx, iso, p, k)
		if err != nil {
			return err
		}
		d, err := ignition.ToDesc(ctx, iso, v)
		if err != nil {
			return err
		}
		ks, ds = append(ks, k), append(ds, d)
	}
	for i, k := range ks {
		if err := iso.definePropertyOrThrow(ctx, o, k, ds[i]); err != nil {
			return err
		}
	}
	return nil
}

// setIntegrity freezes or seals v.
func (iso *Isolate) setIntegrity(ctx Ctx, v V, frozen bool) (bool, error) {
	switch {
	case v.Kind() == value.KindArray:
		v.Arr().Freeze(frozen)
		return true, nil
	case v.Kind() == value.KindFunction || !v.Obj().Exotic:
		v.Object(iso.shapes).Freeze(frozen)
		return true, nil
	}
	ok, err := ignition.PreventExtensions(ctx, iso, v)
	if err != nil || !ok {
		return false, err
	}
	keys, err := ignition.OwnKeys(ctx, iso, v)
	if err != nil {
		return false, err
	}
	for _, k := range keys {
		d := value.PropDesc{HasConfigurable: true}
		if frozen {
			cur, err := ignition.GetOwn(ctx, iso, v, k)
			if err != nil {
				return false, err
			}
			if cur == nil {
				continue
			}
			if !cur.IsAccessor() {
				d.HasWritable = true
			}
		}
		if err := iso.definePropertyOrThrow(ctx, v, k, d); err != nil {
			if v.Obj().TypedArrayData() != nil && frozen {
				return false, iso.typeError("Cannot freeze array buffer views with elements")
			}
			return false, err
		}
	}
	return true, nil
}

func (iso *Isolate) testIntegrity(ctx Ctx, v V, frozen bool) (bool, error) {
	ext, err := ignition.IsExtensible(ctx, iso, v)
	if err != nil || ext {
		return false, err
	}
	keys, err := ignition.OwnKeys(ctx, iso, v)
	if err != nil {
		return false, err
	}
	for _, k := range keys {
		d, err := ignition.GetOwn(ctx, iso, v, k)
		if err != nil {
			return false, err
		}
		if d != nil && (d.Configurable || frozen && !d.IsAccessor() && d.Writable) {
			return false, nil
		}
	}
	return true, nil
}

// objectToString implements Object.prototype.toString.
func (iso *Isolate) objectToString(ctx Ctx, this V, _ []V) (V, error) {
	switch this.Kind() {
	case value.KindUndefined:
		return str("[object Undefined]"), nil
	case value.KindNull:
		return str("[object Null]"), nil
	}
	o, _ := ignition.ToObj(iso, this)
	arr, err := iso.isArrayOp(o, "Object.prototype.toString")
	if err != nil {
		return V{}, err
	}
	tag := "Object"
	x, _ := iso.realOf(o) // which may be of another page
	switch {
	case arr:
		tag = "Array"
	case o.IsCallable():
		tag = "Function"
	case x.Kind() != value.KindObject:
	case x.Obj().IsArguments:
		tag = "Arguments"
	case x.Obj().IsError:
		tag = "Error"
	case x.Obj().DateData() != nil:
		tag = "Date"
	case x.Obj().RegExpData() != nil:
		tag = "RegExp"
	case x.Obj().Boxed() != nil:
		switch x.Obj().Boxed().Kind() {
		case value.KindString:
			tag = "String"
		case value.KindSmi, value.KindNumber:
			tag = "Number"
		case value.KindBool:
			tag = "Boolean"
		}
	}
	t, err := ignition.GetV(ctx, iso, o, value.SymToStringTag.Key)
	if err != nil {
		return V{}, err
	}
	if t.Kind() == value.KindString {
		tag = t.Str()
	}
	return str("[object " + tag + "]"), nil
}

func (iso *Isolate) isArray(v V) (bool, error) {
	return iso.isArrayOp(v, "IsArray")
}

func (iso *Isolate) isArrayOp(v V, op string) (bool, error) {
	for n := 0; v.Kind() == value.KindObject && v.Obj().ProxyData() != nil; n++ {
		if n > maxDepth {
			return false, iso.tooDeep()
		}
		if v.Obj().ProxyData().Revoked {
			return false, iso.typeError("Cannot perform '%s' on a proxy that has been revoked", op)
		}
		v = v.Obj().ProxyData().Target
	}
	return v.Kind() == value.KindArray || v.Kind() == value.KindObject && v.Obj() == iso.arrProto, nil
}

func (iso *Isolate) groupBy(ctx Ctx, items, fn V, key func(V) (V, error), add func(k, v V)) error {
	if items.IsNullish() {
		return iso.typeError("%s is not iterable", items.ToString())
	}
	if err := iso.callable(fn); err != nil {
		return err
	}
	i := 0
	return ignition.Iterate(ctx, iso, items, func(v V) error {
		k, err := iso.Call(ctx, fn, V{}, []V{v, intv(i)})
		if err != nil {
			return err
		}
		i++
		if k, err = key(k); err == nil {
			add(k, v)
		}
		return err
	})
}

// ShowGetter lets the global object describe its property k, which is a value so
// that its use is fast, as an accessor with get and set, which may be nil. A page may take the getter from
// there and call it on the windows of its frames.
func (iso *Isolate) ShowGetter(k string, get, set *value.Function) {
	if iso.getterOf == nil {
		iso.getterOf = map[string][2]*value.Function{}
	}
	iso.getterOf[k] = [2]*value.Function{get, set}
}

// asShown is d, the property k of o, as scripts see it described.
func (iso *Isolate) asShown(o V, k string, d *ignition.Desc) *ignition.Desc {
	if d == nil || !d.HasValue || iso.getterOf == nil || o.Kind() != value.KindObject || o.Obj() != iso.global {
		return d
	}
	f, ok := iso.getterOf[k]
	if !ok || d.Writable != (f[1] != nil) { // or a script has replaced it
		return d
	}
	var set V
	if f[1] != nil {
		set = value.FromFunc(f[1])
	}
	return &ignition.Desc{Get: value.FromFunc(f[0]), Set: set, HasGet: true, HasSet: true, Enumerable: d.Enumerable, HasEnumerable: true, Configurable: d.Configurable, HasConfigurable: true}
}

func (iso *Isolate) installObject() {
	p := iso.objProto
	call := func(ctx Ctx, _ V, a []V) (V, error) {
		if v := arg(a, 0); !v.IsNullish() {
			return ignition.ToObj(iso, v)
		}
		return value.FromObject(iso.newObj(p)), nil
	}
	var self *value.Function
	self = iso.ctor("Object", 1, p, call, func(ctx Ctx, nt V, a []V) (V, error) {
		if nt.Kind() == value.KindFunction && nt.Fn() == self {
			return call(ctx, V{}, a)
		}
		o, err := iso.newFrom(ctx, nt, p)
		return value.FromObject(o), err
	})
	c := self.Own(iso.shapes)

	iso.method(c, "assign", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		to, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		for i := 1; i < len(a); i++ {
			if a[i].IsNullish() {
				continue
			}
			from, _ := ignition.ToObj(iso, a[i])
			keys, err := ignition.OwnKeys(ctx, iso, from)
			if err != nil {
				return V{}, err
			}
			for _, k := range keys {
				d, err := ignition.GetOwn(ctx, iso, from, k)
				if err != nil {
					return V{}, err
				}
				if d == nil || !d.Enumerable {
					continue
				}
				v, err := ignition.GetV(ctx, iso, from, k)
				if err != nil {
					return V{}, err
				}
				if err = ignition.Put(ctx, iso, to, k, v); err != nil {
					return V{}, err
				}
			}
		}
		return to, nil
	})
	iso.method(c, "getOwnPropertyDescriptor", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		k, err := ignition.ToKey(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		d, err := ignition.GetOwn(ctx, iso, o, k)
		if err != nil || d == nil {
			return V{}, err
		}
		return ignition.FromDesc(iso, iso.asShown(o, k, d)), nil
	})
	iso.method(c, "getOwnPropertyDescriptors", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		keys, err := ignition.OwnKeys(ctx, iso, o)
		if err != nil {
			return V{}, err
		}
		r := iso.newObj(p)
		for _, k := range keys {
			d, err := ignition.GetOwn(ctx, iso, o, k)
			if err != nil {
				return V{}, err
			}
			if d != nil {
				r.Define(k, ignition.FromDesc(iso, iso.asShown(o, k, d)), value.DefaultFlags)
			}
		}
		return value.FromObject(r), nil
	})
	iso.method(c, "getOwnPropertyNames", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		k, err := iso.keysOf(ctx, o, false)
		return iso.strings(k), err
	})
	iso.method(c, "getOwnPropertySymbols", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		keys, err := ignition.OwnKeys(ctx, iso, o)
		var l []V
		for _, k := range keys {
			if value.IsSymbolKey(k) {
				l = append(l, ignition.KeyValue(iso, k))
			}
		}
		return iso.array(l), err
	})
	iso.method(c, "hasOwn", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		k, err := ignition.ToKey(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		b, err := ignition.HasOwn(ctx, iso, o, k)
		return boolv(b), err
	})
	iso.method(c, "is", 2, func(_ Ctx, _ V, a []V) (V, error) {
		return boolv(value.SameValue(arg(a, 0), arg(a, 1))), nil
	})
	iso.method(c, "preventExtensions", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o := arg(a, 0)
		if !o.IsObject() {
			return o, nil
		}
		ok, err := ignition.PreventExtensions(ctx, iso, o)
		if err == nil && !ok {
			o := behind(o)
			err = iso.typeError("Cannot prevent extensions")
			if o.Kind() == value.KindObject && o.Obj().ProxyData() != nil {
				err = iso.typeError("'preventExtensions' on proxy: trap returned falsish")
			}
		}
		return o, err
	})
	for _, x := range []struct {
		name, verb string
		frozen     bool
	}{{"seal", "seal", false}, {"freeze", "freeze", true}} {
		iso.method(c, x.name, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			o := arg(a, 0)
			if !o.IsObject() {
				return o, nil
			}
			ok, err := iso.setIntegrity(ctx, o, x.frozen)
			if err == nil && !ok {
				err = iso.typeError("Cannot %s", x.verb)
				if o.Kind() == value.KindObject && o.Obj().ProxyData() != nil {
					err = iso.typeError("'preventExtensions' on proxy: trap returned falsish")
				}
			}
			return o, err
		})
	}
	iso.method(c, "create", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		x := arg(a, 0)
		if !x.IsObject() && x.Kind() != value.KindNull {
			return V{}, iso.typeError("Object prototype may only be an Object or null: %s", ignition.Describe2(x))
		}
		o := value.FromObject(iso.newObj(x.Object(iso.shapes)))
		if pr := arg(a, 1); pr.Kind() != kindUndef {
			return o, iso.defineProperties(ctx, o, pr)
		}
		return o, nil
	})
	iso.method(c, "defineProperties", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o := arg(a, 0)
		if !o.IsObject() {
			return V{}, iso.typeError("Object.defineProperties called on non-object")
		}
		return o, iso.defineProperties(ctx, o, arg(a, 1))
	})
	iso.method(c, "defineProperty", 3, func(ctx Ctx, _ V, a []V) (V, error) {
		o := arg(a, 0)
		if !o.IsObject() {
			return V{}, iso.typeError("Object.defineProperty called on non-object")
		}
		k, err := ignition.ToKey(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		d, err := ignition.ToDesc(ctx, iso, arg(a, 2))
		if err != nil {
			return V{}, err
		}
		return o, iso.definePropertyOrThrow(ctx, o, k, d)
	})
	iso.method(c, "getPrototypeOf", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return ignition.GetProto(ctx, iso, o)
	})
	setProto := func(ctx Ctx, o, x V) error {
		ok, err := ignition.SetProto(ctx, iso, o, x)
		if err != nil || ok {
			return err
		}
		o = behind(o)
		if o.Kind() == value.KindObject && o.Obj().ProxyData() != nil {
			return iso.typeError("'setPrototypeOf' on proxy: trap returned falsish for property 'undefined'")
		}
		if o.Kind() == value.KindObject && o.Obj().ImmutableProto {
			what := "Object.prototype"
			if o.Obj() != iso.objProto {
				what = ignition.Describe(o)
			}
			return iso.typeError("Immutable prototype object '%s' cannot have their prototype set", what)
		}
		if ext, _ := ignition.IsExtensible(ctx, iso, o); !ext {
			return iso.typeError("%s is not extensible", ignition.Describe(o))
		}
		return iso.typeError("Cyclic __proto__ value")
	}
	iso.method(c, "setPrototypeOf", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o, x := arg(a, 0), arg(a, 1)
		if o.IsNullish() {
			return V{}, iso.typeError("Object.setPrototypeOf called on null or undefined")
		}
		if !x.IsObject() && x.Kind() != value.KindNull {
			return V{}, iso.typeError("Object prototype may only be an Object or null: %s", ignition.Describe2(x))
		}
		if !o.IsObject() {
			return o, nil
		}
		return o, setProto(ctx, o, x)
	})
	iso.method(c, "isExtensible", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o := arg(a, 0)
		if !o.IsObject() {
			return boolv(false), nil
		}
		b, err := ignition.IsExtensible(ctx, iso, o)
		return boolv(b), err
	})
	for _, x := range []struct {
		name   string
		frozen bool
	}{{"isFrozen", true}, {"isSealed", false}} {
		iso.method(c, x.name, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			o := arg(a, 0)
			if !o.IsObject() {
				return boolv(true), nil
			}
			b, err := iso.testIntegrity(ctx, o, x.frozen)
			return boolv(b), err
		})
	}
	iso.method(c, "keys", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if o.Kind() == value.KindObject {
			if names, _, ok := o.Obj().PlainKeys(); ok {
				return iso.array(append([]V(nil), names...)), nil
			}
		}
		k, err := iso.keysOf(ctx, o, true)
		return iso.strings(k), err
	})
	entries := func(name string, pick func(k, v V) V) {
		iso.method(c, name, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			o, err := ignition.ToObj(iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			if o.Kind() == value.KindObject {
				if names, slots, ok := o.Obj().PlainEntries(); ok {
					out := make([]V, len(names))
					for i, k := range names {
						out[i] = pick(k, o.Obj().Slots[slots[i]])
					}
					return iso.array(out), nil
				}
			}
			keys, err := ignition.OwnKeys(ctx, iso, o)
			if err != nil {
				return V{}, err
			}
			var out []V
			for _, k := range keys {
				if value.IsSymbolKey(k) {
					continue
				}
				d, err := ignition.GetOwn(ctx, iso, o, k)
				if err != nil {
					return V{}, err
				}
				if d == nil || !d.Enumerable {
					continue
				}
				v, err := ignition.GetV(ctx, iso, o, k)
				if err != nil {
					return V{}, err
				}
				out = append(out, pick(str(k), v))
			}
			return iso.array(out), nil
		})
	}
	entries("entries", func(k, v V) V { return iso.array([]V{k, v}) })
	entries("values", func(_, v V) V { return v })
	iso.method(c, "fromEntries", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		it := arg(a, 0)
		if it.IsNullish() {
			return V{}, iso.typeError("%s is not iterable", it.ToString())
		}
		o := iso.newObj(p)
		err := ignition.Iterate(ctx, iso, it, func(e V) error {
			k, v, err := iso.entry(ctx, e)
			if err != nil {
				return err
			}
			key, err := ignition.ToKey(ctx, iso, k)
			if err == nil {
				o.Define(key, v, value.DefaultFlags)
			}
			return err
		})
		return value.FromObject(o), err
	})
	iso.method(c, "groupBy", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o := iso.newObj(nil)
		err := iso.groupBy(ctx, arg(a, 0), arg(a, 1), func(k V) (V, error) {
			s, err := ignition.ToKey(ctx, iso, k)
			return str(s), err
		}, func(k, v V) {
			if l, ok := o.Get(k.Str()); ok {
				l.Arr().Elements = append(l.Arr().Elements, v)
			} else {
				o.Define(k.Str(), iso.array([]V{v}), value.DefaultFlags)
			}
		})
		return value.FromObject(o), err
	})

	// Object.prototype
	legacy := func(name string, set bool) {
		iso.method(p, name, 2, func(ctx Ctx, this V, a []V) (V, error) {
			o, err := ignition.ToObj(iso, this)
			if err != nil {
				return V{}, err
			}
			f := arg(a, 1)
			if !f.IsCallable() {
				return V{}, iso.typeError("Object.prototype.%s: Expecting function", name)
			}
			k, err := ignition.ToKey(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			d := value.PropDesc{HasEnumerable: true, Enumerable: true, HasConfigurable: true, Configurable: true}
			if set {
				d.HasSet, d.Set = true, f
			} else {
				d.HasGet, d.Get = true, f
			}
			return V{}, iso.definePropertyOrThrow(ctx, o, k, d)
		})
	}
	legacyLookup := func(name string, set bool) {
		iso.method(p, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			o, err := ignition.ToObj(iso, this)
			if err != nil {
				return V{}, err
			}
			k, err := ignition.ToKey(ctx, iso, arg(a, 0))
			for err == nil && o.IsObject() {
				var d *value.PropDesc
				if d, err = ignition.GetOwn(ctx, iso, o, k); err != nil {
					break
				}
				if d != nil {
					if !d.IsAccessor() {
						return V{}, nil
					}
					if set {
						return d.Set, nil
					}
					return d.Get, nil
				}
				o, err = ignition.GetProto(ctx, iso, o)
			}
			return V{}, err
		})
	}
	legacy("__defineGetter__", false)
	legacy("__defineSetter__", true)
	iso.method(p, "hasOwnProperty", 1, func(ctx Ctx, this V, a []V) (V, error) {
		k, err := ignition.ToKey(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		o, err := ignition.ToObj(iso, this)
		if err != nil {
			return V{}, err
		}
		b, err := ignition.HasOwn(ctx, iso, o, k)
		return boolv(b), err
	}).Fn().Quick = func(this V, a []V) (V, bool) {
		if this.Kind() != value.KindObject || len(a) == 0 || a[0].Kind() != value.KindString {
			return V{}, false
		}
		o := this.Obj()
		return boolv(!o.Exotic && o.Shape.Lookup(a[0].Str()) >= 0), !o.Exotic
	}
	legacyLookup("__lookupGetter__", false)
	legacyLookup("__lookupSetter__", true)
	iso.method(p, "isPrototypeOf", 1, func(ctx Ctx, this V, a []V) (V, error) {
		v := arg(a, 0)
		if !v.IsObject() {
			return boolv(false), nil
		}
		o, err := ignition.ToObj(iso, this)
		if err != nil {
			return V{}, err
		}
		ok, err := ignition.InProtoChain(ctx, iso, v, o)
		return boolv(ok), err
	})
	iso.method(p, "propertyIsEnumerable", 1, func(ctx Ctx, this V, a []V) (V, error) {
		k, err := ignition.ToKey(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		o, err := ignition.ToObj(iso, this)
		if err != nil {
			return V{}, err
		}
		d, err := ignition.GetOwn(ctx, iso, o, k)
		return boolv(d != nil && d.Enumerable), err
	})
	iso.intr["ObjectToString"] = iso.method(p, "toString", 0, iso.objectToString)
	iso.method(p, "valueOf", 0, func(_ Ctx, this V, _ []V) (V, error) { return ignition.ToObj(iso, this) })
	iso.accessor(p, "__proto__", "__proto__", func(ctx Ctx, this V, _ []V) (V, error) {
		o, err := ignition.ToObj(iso, this)
		if err != nil {
			return V{}, err
		}
		return ignition.GetProto(ctx, iso, o)
	}, func(ctx Ctx, this V, a []V) (V, error) {
		if this.IsNullish() {
			return V{}, iso.typeError("Object.prototype.__proto__ called on null or undefined")
		}
		x := arg(a, 0)
		if !this.IsObject() || !x.IsObject() && x.Kind() != value.KindNull {
			return V{}, nil
		}
		return V{}, setProto(ctx, this, x)
	})
	iso.method(p, "toLocaleString", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if this.IsNullish() {
			return V{}, iso.typeError("Object.prototype.toLocaleString called on null or undefined")
		}
		return iso.invoke(ctx, this, "toString")
	})
}

// entry splits an iterated [key, value] pair.
func (iso *Isolate) entry(ctx Ctx, e V) (k, v V, err error) {
	if !e.IsObject() {
		return V{}, V{}, iso.typeError("Iterator value %s is not an entry object", ignition.Describe2(e))
	}
	if k, err = ignition.GetIdx(ctx, iso, e, 0); err == nil {
		v, err = ignition.GetIdx(ctx, iso, e, 1)
	}
	return k, v, err
}

// typedName describes a value that is not a function as V8 does when no
// source text names it: with its type.
func typedName(v V) string {
	switch v.Kind() {
	case value.KindString, value.KindSmi, value.KindNumber, value.KindBool, value.KindNull:
		return v.Typeof() + " " + ignition.Describe(v)
	}
	return v.Typeof()
}

// invoke calls method name of v.
func (iso *Isolate) invoke(ctx Ctx, v V, name string, a ...V) (V, error) {
	f, err := ignition.GetV(ctx, iso, v, name)
	if err != nil {
		return V{}, err
	}
	if !f.IsCallable() {
		return V{}, iso.typeError("%s is not a function", typedName(f))
	}
	return iso.Call(ctx, f, v, a)
}

// --- Function ---

// createFunction implements the Function, GeneratorFunction, ... constructors.
func (iso *Isolate) createFunction(async, gen bool, def *value.Object) value.NativeNew {
	return func(ctx Ctx, nt V, a []V) (V, error) {
		if err := iso.dynamicFunctionAllowed(); err != nil {
			return V{}, err
		}
		var parts []string
		trusted := 0 // how many are trusted texts
		for _, x := range a {
			if iso.FilterCode && x.Kind() == value.KindObject { // a trusted text has no say in what it is
				if text, err := iso.codeOf(ctx, x); err == nil && text.Kind() == value.KindString {
					x = text
					trusted++
				}
			}
			s, err := ignition.ToStr(ctx, iso, x)
			if err != nil {
				return V{}, err
			}
			parts = append(parts, s)
		}
		body := ""
		if n := len(parts); n > 0 {
			body, parts = parts[n-1], parts[:n-1]
		}
		if iso.FilterCode && trusted < len(a) {
			kind := "function"
			if async {
				kind = "async function"
			}
			if gen {
				kind += "*"
			}
			if _, err := iso.codeOf(ctx, value.FromString("("+kind+" anonymous("+strings.Join(parts, ",")+"\n) {\n"+body+"\n})")); err != nil {
				return V{}, err
			}
		}
		if err := iso.codegenAllowed(); err != nil {
			return V{}, err
		}
		prog, err := ast.ParseFunctionWith(strings.Join(parts, ","), body, async, gen, iso.parseOptions())
		if err != nil {
			src := iso.mistaken("(function anonymous("+strings.Join(parts, ",")+"\n) {\n"+body+"\n})", "", 0, 0, false)
			return V{}, iso.syntaxErrorIn(err, "", src)
		}
		ba := ignition.CompileFunction(prog)
		opts := iso.parseOptions()
		if ba.Src().Internal = iso.internal; !iso.internal && ba.Src().Name == "" {
			ba.Src().EvalOrigin = iso.evalOrigin()
		}
		ba.Src().Of = func() *ignition.BytecodeArray {
			prog, err := ast.ParseFunctionWith(strings.Join(parts, ","), body, async, gen, opts)
			if err != nil {
				return nil
			}
			return ignition.CompileFunction(prog)
		}
		iso.adopt(ba)
		ba.Source = dynamicFunctionSource(ba.Source)
		f := ignition.NewClosure(ba, nil)
		p, err := ignition.ProtoFromCtor(ctx, iso, nt, def)
		if err != nil {
			return V{}, err
		}
		if p != def {
			f.Own(iso.shapes).Proto = p
		}
		return value.FromFunc(f), nil
	}
}

// dynamicFunctionSource gives a Function-constructor function the
// "anonymous" name in its source text. The name is not a binding in the body.
func dynamicFunctionSource(src string) string {
	for _, prefix := range []string{"async function*", "async function", "function*", "function"} {
		if strings.HasPrefix(src, prefix) {
			return prefix + " anonymous" + strings.TrimPrefix(src[len(prefix):], " ")
		}
	}
	return src
}

// longFunctionTokenOffset reports a gap from the function keyword to '('
// that V8 cannot store, so Function.prototype.toString returns native code.
func longFunctionTokenOffset(src string) bool {
	lp := strings.IndexByte(src, '(')
	fn := strings.Index(src, "function")
	if fn < 0 || lp < 0 || fn > lp {
		return false
	}
	return value.UTF16Len(src[fn+len("function"):lp]) >= 65534
}

func functionSource(f *value.Function) string {
	if f.Source() != "" && !longFunctionTokenOffset(f.Source()) {
		return f.Source()
	}
	if f.Bound != nil {
		return "function () { [native code] }"
	}
	return "function " + f.Name + "() { [native code] }"
}

func (iso *Isolate) installFunction() {
	p := iso.funcProto
	t := iso.shapes
	mk := iso.createFunction(false, false, p)
	fc := iso.ctor("Function", 1, p, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk)
	for _, x := range []struct {
		name       string
		async, gen bool
		proto, obj *value.Object
	}{
		{"GeneratorFunction", false, true, t.GenFuncProto, t.GenProto},
		{"AsyncFunction", true, false, t.AsyncFuncProto, nil},
		{"AsyncGeneratorFunction", true, true, t.AsyncGenFuncProto, t.AsyncGenProto},
	} {
		mk := iso.createFunction(x.async, x.gen, x.proto)
		c := iso.ctor(x.name, 1, x.proto, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk)
		iso.global.Delete(x.name)
		c.Own(t).Proto = fc.Own(t)
		x.proto.Define("constructor", value.FromFunc(c), value.Configurable)
		iso.tag(x.proto, x.name)
		if x.obj != nil {
			x.proto.Define("prototype", value.FromObject(x.obj), value.Configurable)
			x.obj.Define("constructor", value.FromObject(x.proto), value.Configurable)
		}
	}

	// activation finds the latest running call of fn.
	activation := func(fn *value.Function) *ignition.CallInfo {
		c := iso.top
		for c != nil && c.Fn != fn {
			c = c.Up
		}
		return c
	}
	for _, k := range []string{"arguments", "caller"} {
		p.Define(k, value.FromAccessor(&value.Accessor{
			Get: iso.fn("get "+k, 0, func(_ Ctx, this V, _ []V) (V, error) {
				if this.Kind() == value.KindFunction && this.Fn().Bytecode == nil && this.Fn().Native != nil && !this.Fn().Strict {
					return value.Null(), nil
				}
				if this.Kind() == value.KindFunction && this.Fn().Bytecode != nil && !this.Fn().Strict && !this.Fn().IsArrow && !this.Fn().IsMethod && !this.Fn().IsAsync && !this.Fn().IsGenerator {
					c := activation(this.Fn())
					if c == nil {
						return value.Null(), nil
					}
					if k == "arguments" {
						return ignition.CallArguments(iso, c), nil
					}
					// Code of eval counts as part of the function that has it.
					for c = c.Up; c != nil; c = c.Up {
						if ba, ok := c.Fn.Bytecode.(*ignition.BytecodeArray); !ok || !ba.IsEval {
							break
						}
					}
					if c == nil || c.Fn.Bytecode == nil || c.Fn.Strict || c.Fn.Name == "<script>" {
						return value.Null(), nil
					}
					return value.FromFunc(c.Fn), nil
				}
				return t.ThrowTypeError.Fn().Native(nil, V{}, nil)
			}),
			Set: iso.fn("set "+k, 1, func(_ Ctx, this V, _ []V) (V, error) {
				if this.Kind() == value.KindFunction && this.Fn().Bytecode == nil && this.Fn().Native != nil && !this.Fn().Strict {
					return V{}, nil
				}
				if this.Kind() == value.KindFunction && this.Fn().Bytecode != nil && !this.Fn().Strict && !this.Fn().IsArrow && !this.Fn().IsMethod && !this.Fn().IsAsync && !this.Fn().IsGenerator {
					return V{}, nil
				}
				return t.ThrowTypeError.Fn().Native(nil, V{}, nil)
			}),
		}), value.Configurable|value.AccessorProp)
	}
	apply := iso.method(p, "apply", 2, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsCallable() {
			return V{}, iso.typeError("Function.prototype.apply was called on %s, which is %s and not a function", ignition.Describe2(this), aType(this))
		}
		var l []V
		if x := arg(a, 1); !x.IsNullish() {
			var err error
			if !x.IsObject() {
				return V{}, iso.typeError("CreateListFromArrayLike called on non-object")
			}
			if l, err = ignition.ListFromArrayLike(ctx, iso, x); err != nil {
				return V{}, err
			}
		}
		return iso.callOn(ctx, this, arg(a, 0), l)
	})
	t.ApplyFn = apply.Fn()
	iso.method(p, "bind", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsCallable() {
			return V{}, iso.typeError("Bind must be called on a function")
		}
		b := &value.Bound{Target: this, This: arg(a, 0)}
		if len(a) > 1 {
			if len(a)-1 > 65525 {
				return V{}, iso.throw("RangeError", "Too many arguments in function call (only 65525 allowed)")
			}
			b.Args = append(b.Args, a[1:]...)
		}
		pr, err := ignition.GetProto(ctx, iso, this)
		if err != nil {
			return V{}, err
		}
		f := &value.Function{Bound: b, Strict: true, Realm: iso.realm()}
		length := 0.0
		if own, err := ignition.HasOwn(ctx, iso, this, "length"); err != nil {
			return V{}, err
		} else if own {
			l, err := ignition.GetV(ctx, iso, this, "length")
			if err != nil {
				return V{}, err
			}
			if l.Kind() == value.KindSmi || l.Kind() == value.KindNumber {
				n, _ := ignition.ToInt(ctx, iso, l)
				length = max(0, n-float64(len(b.Args)))
			}
		}
		name, err := ignition.GetV(ctx, iso, this, "name")
		if err != nil {
			return V{}, err
		}
		f.Name = "bound "
		if name.Kind() == value.KindString {
			f.Name += name.Str()
		}
		o := f.Own(t)
		o.Define("length", num(length), value.Configurable)
		o.Proto = pr.Object(t)
		return value.FromFunc(f), nil
	})
	call := iso.method(p, "call", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsCallable() {
			return V{}, iso.typeError("Function.prototype.call was called on %s, which is %s and not a function", ignition.Describe2(this), aType(this))
		}
		if len(a) == 0 {
			return iso.Call(ctx, this, V{}, nil)
		}
		return iso.callOn(ctx, this, a[0], a[1:])
	})
	t.CallFn = call.Fn()
	iso.method(p, "toString", 0, func(_ Ctx, this V, _ []V) (V, error) {
		if this.Kind() == value.KindFunction {
			if this.Fn().Builtin {
				return str(iso.builtinSource(this.Fn())), nil
			}
			return str(functionSource(this.Fn())), nil
		}
		if this.IsCallable() {
			return str("function () { [native code] }"), nil
		}
		return V{}, iso.typeError("Function.prototype.toString requires that 'this' be a Function")
	})
	hi := iso.fn("[Symbol.hasInstance]", 1, func(ctx Ctx, this V, a []V) (V, error) {
		b, err := ignition.OrdinaryInstance(ctx, iso, this, arg(a, 0))
		return boolv(b), err
	})
	iso.hasInstance = hi.Fn()
	p.Define(value.SymHasInstance.Key, hi, 0)
}

func aType(v V) string {
	switch t := v.Typeof(); t {
	case "undefined":
		return "undefined"
	case "object":
		return "an object"
	default:
		return "a " + t
	}
}
