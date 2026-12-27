package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installProxy() {
	mk := func(a []V) (V, error) {
		t, h := arg(a, 0), arg(a, 1)
		if !t.IsObject() || !h.IsObject() {
			return V{}, iso.typeError("Cannot create proxy with a non-object as target or handler")
		}
		o := iso.newObj(nil)
		o.Exotic = true
		o.Data = &value.JSProxy{Target: t, Handler: h, Callable: t.IsCallable(), Ctor: t.IsConstructor(), Host: iso.FromHost()}
		return value.FromObject(o), nil
	}
	c := iso.ctor("Proxy", 2, nil, nil, func(_ Ctx, _ V, a []V) (V, error) { return mk(a) }).Own(iso.shapes)
	iso.method(c, "revocable", 2, func(_ Ctx, _ V, a []V) (V, error) {
		p, err := mk(a)
		if err != nil {
			return V{}, err
		}
		r := iso.newObj(iso.objProto)
		r.Set("proxy", p)
		r.Set("revoke", iso.fn("", 0, func(Ctx, V, []V) (V, error) {
			d := p.Obj().ProxyData()
			d.Revoked, d.Target, d.Handler = true, value.Null(), value.Null()
			return V{}, nil
		}))
		return value.FromObject(r), nil
	})

	r := iso.newObj(iso.objProto)
	iso.global.Define("Reflect", value.FromObject(r), value.HiddenFlags)
	iso.tag(r, "Reflect")
	def := func(name string, n int, f func(ctx Ctx, o V, a []V) (V, error)) {
		iso.method(r, name, n, func(ctx Ctx, _ V, a []V) (V, error) {
			if !arg(a, 0).IsObject() {
				return V{}, iso.typeError("Reflect.%s called on non-object", name)
			}
			return f(ctx, a[0], a)
		})
	}
	keyed := func(name string, n int, f func(ctx Ctx, o V, k string, a []V) (V, error)) {
		def(name, n, func(ctx Ctx, o V, a []V) (V, error) {
			k, err := ignition.ToKey(ctx, iso, arg(a, 1))
			if err != nil {
				return V{}, err
			}
			return f(ctx, o, k, a)
		})
	}
	keyed("defineProperty", 3, func(ctx Ctx, o V, k string, a []V) (V, error) {
		d, err := ignition.ToDesc(ctx, iso, arg(a, 2))
		if err != nil {
			return V{}, err
		}
		ok, err := ignition.DefineOwn(ctx, iso, o, k, d)
		return boolv(ok), err
	})
	keyed("deleteProperty", 2, func(ctx Ctx, o V, k string, _ []V) (V, error) {
		ok, err := ignition.Delete(ctx, iso, o, k)
		return boolv(ok), err
	})
	iso.method(r, "apply", 3, func(ctx Ctx, _ V, a []V) (V, error) {
		if !arg(a, 0).IsCallable() {
			return V{}, iso.typeError("Function.prototype.apply was called on %s, which is %s and not a function", ignition.Describe2(arg(a, 0)), aType(arg(a, 0)))
		}
		if !arg(a, 2).IsObject() {
			return V{}, iso.typeError("CreateListFromArrayLike called on non-object")
		}
		l, err := ignition.ListFromArrayLike(ctx, iso, a[2])
		if err != nil {
			return V{}, err
		}
		return iso.callOn(ctx, a[0], a[1], l)
	})
	iso.method(r, "construct", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		f := arg(a, 0)
		nt := f
		if len(a) > 2 {
			nt = a[2]
		}
		for _, x := range []V{f, nt} {
			if !x.IsConstructor() {
				return V{}, iso.typeError("%s is not a constructor", ignition.Describe(x))
			}
		}
		if !arg(a, 1).IsObject() {
			return V{}, iso.typeError("CreateListFromArrayLike called on non-object")
		}
		l, err := ignition.ListFromArrayLike(ctx, iso, a[1])
		if err != nil {
			return V{}, err
		}
		return iso.Construct(ctx, f, l, nt)
	})
	keyed("get", 2, func(ctx Ctx, o V, k string, a []V) (V, error) {
		recv := o
		if len(a) > 2 {
			recv = a[2]
		}
		return ignition.Get(ctx, iso, o, k, recv)
	})
	keyed("getOwnPropertyDescriptor", 2, func(ctx Ctx, o V, k string, _ []V) (V, error) {
		d, err := ignition.GetOwn(ctx, iso, o, k)
		if err != nil || d == nil {
			return V{}, err
		}
		return ignition.FromDesc(iso, iso.asShown(o, k, d)), nil
	})
	def("getPrototypeOf", 1, func(ctx Ctx, o V, _ []V) (V, error) { return ignition.GetProto(ctx, iso, o) })
	keyed("has", 2, func(ctx Ctx, o V, k string, _ []V) (V, error) {
		ok, err := ignition.Has(ctx, iso, o, k)
		return boolv(ok), err
	})
	def("isExtensible", 1, func(ctx Ctx, o V, _ []V) (V, error) {
		ok, err := ignition.IsExtensible(ctx, iso, o)
		return boolv(ok), err
	})
	def("ownKeys", 1, func(ctx Ctx, o V, _ []V) (V, error) {
		keys, err := ignition.OwnKeys(ctx, iso, o)
		l := make([]V, len(keys))
		for i, k := range keys {
			l[i] = ignition.KeyValue(iso, k)
		}
		return iso.array(l), err
	})
	def("preventExtensions", 1, func(ctx Ctx, o V, _ []V) (V, error) {
		ok, err := ignition.PreventExtensions(ctx, iso, o)
		return boolv(ok), err
	})
	keyed("set", 3, func(ctx Ctx, o V, k string, a []V) (V, error) {
		recv := o
		if len(a) > 3 {
			recv = a[3]
		}
		ok, err := ignition.Set(ctx, iso, o, k, arg(a, 2), recv)
		return boolv(ok), err
	})
	def("setPrototypeOf", 2, func(ctx Ctx, o V, a []V) (V, error) {
		p := arg(a, 1)
		if !p.IsObject() && p.Kind() != value.KindNull {
			return V{}, iso.typeError("Object prototype may only be an Object or null: %s", ignition.Describe2(p))
		}
		ok, err := ignition.SetProto(ctx, iso, o, p)
		return boolv(ok), err
	})
}
