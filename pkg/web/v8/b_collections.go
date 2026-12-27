package v8

import (
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// weakRef is the Data of a WeakRef.
type weakRef struct{ to value.Weak }

type collIter struct {
	it   *value.MapIter
	kind iterKind
	set  bool
}

// setRecord is the argument of the set methods.
type setRecord struct {
	obj, has, keys V
	size           float64
}

func (iso *Isolate) setRecord(ctx Ctx, v V) (r setRecord, err error) {
	if !v.IsObject() {
		return r, iso.typeError("%s is not an object", ignition.Describe(v))
	}
	r.obj = v
	s, err := ignition.GetV(ctx, iso, v, "size")
	if err != nil {
		return r, err
	}
	if r.size, err = ignition.ToNumber(ctx, iso, s); err != nil {
		return r, err
	}
	if math.IsNaN(r.size) {
		return r, iso.typeError("The .size property is NaN")
	}
	if r.size = math.Trunc(r.size); r.size < 0 {
		return r, iso.throw("RangeError", "'%s' is an invalid size", value.NumberToString(r.size))
	}
	if r.has, err = ignition.GetV(ctx, iso, v, "has"); err != nil {
		return r, err
	}
	if !r.has.IsCallable() {
		return r, iso.typeError("string \"has\" is not a function")
	}
	if r.keys, err = ignition.GetV(ctx, iso, v, "keys"); err != nil {
		return r, err
	}
	if !r.keys.IsCallable() {
		return r, iso.typeError("string \"keys\" is not a function")
	}
	return r, nil
}

func (iso *Isolate) installCollections() {
	t := iso.shapes
	// adder fills a new collection through its public add or set method.
	fill := func(ctx Ctx, o V, src V, name string, pairs bool) error {
		if src.IsNullish() {
			return nil
		}
		add, err := ignition.GetV(ctx, iso, o, name)
		if err != nil {
			return err
		}
		if !add.IsCallable() {
			return iso.typeError("'%s' returned for property '%s' of object '%s' is not a function", ignition.Describe2(add), name, ignition.Describe(o))
		}
		if d := iso.dbg; d != nil && len(d.natives) > 0 && add.Kind() == value.KindFunction && add.Fn().Builtin &&
			src.Kind() == value.KindArray && iso.PlainArrayIteration(src.Arr()) {
			d.inside++ // V8 doesn't call the method then
			defer func() { d.inside-- }()
		}
		return ignition.Iterate(ctx, iso, src, func(v V) error {
			if pairs {
				k, x, err := iso.entry(ctx, v)
				if err != nil {
					return err
				}
				_, err = iso.Call(ctx, add, o, []V{k, x})
				return err
			}
			_, err := iso.Call(ctx, add, o, []V{v})
			return err
		})
	}
	coll := func(name string, p *value.Object, adder string, pairs bool, init func(o *value.Object)) *value.Function {
		f := iso.ctor(name, 0, p, nil, func(ctx Ctx, nt V, a []V) (V, error) {
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			init(o)
			if iso.checks != nil {
				iso.checks.makes(value.FromObject(o))
			}
			return value.FromObject(o), fill(ctx, value.FromObject(o), arg(a, 0), adder, pairs)
		})
		iso.tag(p, name)
		return f
	}

	mp, sp := iso.mapProto, iso.setProto
	mapCtor := coll("Map", mp, "set", true, func(o *value.Object) { o.Data = &value.JSMap{} })
	setCtor := coll("Set", sp, "add", false, func(o *value.Object) { o.Data = &value.JSSet{} })
	iso.species(mapCtor)
	iso.species(setCtor)
	thisMap := func(name string, v V) (*value.JSMap, error) {
		if v.Kind() == value.KindObject && v.Obj().MapData() != nil {
			return v.Obj().MapData(), nil
		}
		return nil, iso.incompatible("Map.prototype."+name, v)
	}
	thisSet := func(name string, v V) (*value.JSMap, error) {
		if v.Kind() == value.KindObject && v.Obj().SetData() != nil {
			return v.Obj().SetData(), nil
		}
		return nil, iso.incompatible("Set.prototype."+name, v)
	}
	type getColl = func(name string, v V) (*value.JSMap, error)
	// quick is for what neither fails nor calls a script on a collection.
	quick := func(fn V, sets bool, f func(m *value.JSMap, this V, a []V) V) {
		fn.Fn().Quick = func(this V, a []V) (V, bool) {
			if this.Kind() != value.KindObject {
				return V{}, false
			}
			m := this.Obj().MapData()
			if sets {
				m = this.Obj().SetData()
			}
			if m == nil {
				return V{}, false
			}
			return f(m, this, a), true
		}
	}
	def := func(p *value.Object, get getColl, name string, n int, f func(ctx Ctx, m *value.JSMap, this V, a []V) (V, error)) V {
		return iso.method(p, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			m, err := get(name, this)
			if err != nil {
				return V{}, err
			}
			return f(ctx, m, this, a)
		})
	}
	quick(def(mp, thisMap, "get", 1, func(_ Ctx, m *value.JSMap, _ V, a []V) (V, error) { v, _ := m.Get(arg(a, 0)); return v, nil }),
		false, func(m *value.JSMap, _ V, a []V) V { v, _ := m.Get(arg(a, 0)); return v })
	def(mp, thisMap, "set", 2, func(_ Ctx, m *value.JSMap, this V, a []V) (V, error) {
		m.Set(arg(a, 0), arg(a, 1))
		return this, nil
	})
	for _, x := range []struct {
		p   *value.Object
		get getColl
	}{{mp, thisMap}, {sp, thisSet}} {
		quick(def(x.p, x.get, "has", 1, func(_ Ctx, m *value.JSMap, _ V, a []V) (V, error) { return boolv(m.Has(arg(a, 0))), nil }),
			x.p == sp, func(m *value.JSMap, _ V, a []V) V { return boolv(m.Has(arg(a, 0))) })
		def(x.p, x.get, "delete", 1, func(_ Ctx, m *value.JSMap, _ V, a []V) (V, error) { return boolv(m.Delete(arg(a, 0))), nil })
		def(x.p, x.get, "clear", 0, func(_ Ctx, m *value.JSMap, _ V, _ []V) (V, error) { m.Clear(); return V{}, nil })
		def(x.p, x.get, "forEach", 1, func(ctx Ctx, m *value.JSMap, this V, a []V) (V, error) {
			if err := iso.callable(arg(a, 0)); err != nil {
				return V{}, err
			}
			it := m.Iter()
			for {
				k, v, ok := it.Next()
				if !ok {
					return V{}, nil
				}
				if this.Obj().SetData() != nil {
					v = k
				}
				if _, err := iso.Call(ctx, a[0], arg(a, 1), []V{v, k, this}); err != nil {
					return V{}, err
				}
			}
		})
		iso.getter(x.p, "size", "size", func(_ Ctx, this V, _ []V) (V, error) {
			m, err := x.get("size", this)
			if err != nil {
				return V{}, err
			}
			return intv(m.Len()), nil
		})
		quick(x.p.Slots[x.p.Shape.Lookup("size")].Acc().Get, x.p == sp, func(m *value.JSMap, _ V, _ []V) V { return intv(m.Len()) })
	}
	def(sp, thisSet, "add", 1, func(_ Ctx, m *value.JSMap, this V, a []V) (V, error) {
		m.Set(arg(a, 0), V{})
		return this, nil
	})
	upsert := func(p *value.Object, name string, check func(k V) error, get func(this V) (has func(V) (V, bool), set func(k, v V) error, err error)) {
		iso.method(p, "getOrInsert", 2, func(_ Ctx, this V, a []V) (V, error) {
			has, set, err := get(this)
			if err != nil {
				return V{}, err
			}
			if v, ok := has(arg(a, 0)); ok {
				return v, nil
			}
			return arg(a, 1), set(arg(a, 0), arg(a, 1))
		})
		iso.method(p, "getOrInsertComputed", 2, func(ctx Ctx, this V, a []V) (V, error) {
			has, set, err := get(this)
			if err != nil {
				return V{}, err
			}
			if err := iso.callable(arg(a, 1)); err != nil {
				return V{}, err
			}
			k := a[0]
			if err := check(k); err != nil {
				return V{}, err
			}
			if k.Kind() == value.KindNumber && k.Num() == 0 {
				k = value.Smi(0)
			}
			if v, ok := has(k); ok {
				return v, nil
			}
			v, err := iso.Call(ctx, a[1], V{}, []V{k})
			if err != nil {
				return V{}, err
			}
			return v, set(k, v)
		})
	}
	upsert(mp, "Map", func(V) error { return nil }, func(this V) (func(V) (V, bool), func(k, v V) error, error) {
		m, err := thisMap("getOrInsert", this)
		if err != nil {
			return nil, nil, err
		}
		return m.Get, func(k, v V) error { m.Set(k, v); return nil }, nil
	})

	// Iterators
	mip, sip := iso.newObj(t.IterProto), iso.newObj(t.IterProto)
	iter := func(p *value.Object, get getColl, name string, kind iterKind) V {
		proto, set := mip, false
		if p == sp {
			proto, set = sip, true
		}
		return def(p, get, name, 0, func(_ Ctx, m *value.JSMap, _ V, _ []V) (V, error) {
			o := iso.newObj(proto)
			o.Data = &collIter{it: m.Iter(), kind: kind, set: set}
			return value.FromObject(o), nil
		})
	}
	mp.Define(value.SymIterator.Key, iter(mp, thisMap, "entries", iterEntries), value.HiddenFlags)
	iter(mp, thisMap, "keys", iterKeys)
	iter(mp, thisMap, "values", iterValues)
	iter(sp, thisSet, "entries", iterEntries)
	sv := iter(sp, thisSet, "values", iterValues)
	sp.Define("keys", sv, value.HiddenFlags)
	sp.Define(value.SymIterator.Key, sv, value.HiddenFlags)
	for _, x := range []struct {
		p    *value.Object
		name string
		set  bool
	}{{mip, "Map Iterator", false}, {sip, "Set Iterator", true}} {
		iso.method(x.p, "next", 0, func(_ Ctx, this V, _ []V) (V, error) {
			var it *collIter
			if this.Kind() == value.KindObject {
				it, _ = this.Obj().Data.(*collIter)
			}
			if it == nil || it.set != x.set {
				return V{}, iso.incompatible(x.name+".prototype.next", this)
			}
			k, v, ok := it.it.Next()
			if !ok {
				return ignition.IterResult(iso, V{}, true), nil
			}
			if it.set {
				v = k
			}
			switch it.kind {
			case iterKeys:
				v = k
			case iterEntries:
				v = iso.array([]V{k, v})
			}
			return ignition.IterResult(iso, v, false), nil
		})
		iso.tag(x.p, x.name)
	}
	mc := mapCtor.Own(t)
	iso.method(mc, "groupBy", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o := iso.newObj(mp)
		o.Data = &value.JSMap{}
		err := iso.groupBy(ctx, arg(a, 0), arg(a, 1), func(k V) (V, error) { return k, nil }, func(k, v V) {
			if l, ok := o.MapData().Get(k); ok {
				l.Arr().Elements = append(l.Arr().Elements, v)
			} else {
				o.MapData().Set(k, iso.array([]V{v}))
			}
		})
		return value.FromObject(o), err
	})

	// Set methods
	newSet := func(m *value.JSMap) V {
		o := iso.newObj(sp)
		o.Data = (*value.JSSet)(m)
		return value.FromObject(o)
	}
	clone := func(m *value.JSMap) *value.JSMap {
		r := &value.JSMap{}
		for _, e := range m.Entries() {
			r.Set(e.Key, V{})
		}
		return r
	}
	has := func(ctx Ctx, r setRecord, v V) (bool, error) {
		x, err := iso.Call(ctx, r.has, r.obj, []V{v})
		return x.Truthy(), err
	}
	// keys walks the other set's keys; f returning false closes it early.
	keysFrom := func(ctx Ctx, r setRecord, start func(), f func(v V) bool) error {
		it, err := iso.Call(ctx, r.keys, r.obj, nil)
		if err != nil {
			return err
		}
		if !it.IsObject() {
			return iso.typeError("%s is not an object", ignition.Describe(it))
		}
		next, err := ignition.GetV(ctx, iso, it, "next")
		if err != nil {
			return err
		}
		if start != nil {
			start()
		}
		for {
			v, ok, err := ignition.IterNext(ctx, iso, it, next)
			if !ok || err != nil {
				return err
			}
			if !f(v) {
				return ignition.IterClose(ctx, iso, it)
			}
		}
	}
	keys := func(ctx Ctx, r setRecord, f func(v V) bool) error { return keysFrom(ctx, r, nil, f) }
	setOp := func(name string, f func(ctx Ctx, m *value.JSMap, r setRecord) (V, error)) {
		def(sp, thisSet, name, 1, func(ctx Ctx, m *value.JSMap, _ V, a []V) (V, error) {
			r, err := iso.setRecord(ctx, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			return f(ctx, m, r)
		})
	}
	// each asks the other set about every member of m.
	each := func(ctx Ctx, m *value.JSMap, r setRecord, f func(v V, in bool) bool) error {
		it := m.Iter()
		for {
			k, _, ok := it.Next()
			if !ok {
				return nil
			}
			in, err := has(ctx, r, k)
			if err != nil {
				return err
			}
			if !f(k, in) {
				return nil
			}
		}
	}
	setOp("union", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		var out *value.JSMap
		err := keysFrom(ctx, r, func() { out = clone(m) }, func(v V) bool {
			out.Set(v, V{})
			return true
		})
		return newSet(out), err
	})
	setOp("intersection", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		out := &value.JSMap{}
		if float64(m.Len()) <= r.size {
			return newSet(out), each(ctx, m, r, func(v V, in bool) bool {
				if in {
					out.Set(v, V{})
				}
				return true
			})
		}
		return newSet(out), keys(ctx, r, func(v V) bool {
			if m.Has(v) {
				out.Set(v, V{})
			}
			return true
		})
	})
	setOp("difference", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		out := clone(m)
		if float64(m.Len()) <= r.size {
			return newSet(out), each(ctx, clone(m), r, func(v V, in bool) bool {
				if in {
					out.Delete(v)
				}
				return true
			})
		}
		return newSet(out), keys(ctx, r, func(v V) bool { out.Delete(v); return true })
	})
	setOp("symmetricDifference", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		var out *value.JSMap
		err := keysFrom(ctx, r, func() { out = clone(m) }, func(v V) bool {
			if m.Has(v) {
				out.Delete(v)
			} else {
				out.Set(v, V{})
			}
			return true
		})
		return newSet(out), err
	})
	setOp("isSubsetOf", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		if float64(m.Len()) > r.size {
			return boolv(false), nil
		}
		res := true
		err := each(ctx, m, r, func(_ V, in bool) bool { res = in; return in })
		return boolv(res), err
	})
	setOp("isSupersetOf", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		if float64(m.Len()) < r.size {
			return boolv(false), nil
		}
		res := true
		err := keys(ctx, r, func(v V) bool { res = m.Has(v); return res })
		return boolv(res), err
	})
	setOp("isDisjointFrom", func(ctx Ctx, m *value.JSMap, r setRecord) (V, error) {
		res := true
		if float64(m.Len()) <= r.size {
			err := each(ctx, m, r, func(_ V, in bool) bool { res = !in; return res })
			return boolv(res), err
		}
		err := keys(ctx, r, func(v V) bool { res = !m.Has(v); return res })
		return boolv(res), err
	})

	// Weak collections
	wmp, wsp := iso.weakMapProto, iso.weakSetProto
	coll("WeakMap", wmp, "set", true, func(o *value.Object) { o.Data = value.NewJSWeakMap() })
	coll("WeakSet", wsp, "add", false, func(o *value.Object) { o.Data = value.NewJSWeakSet() })
	thisWM := func(name string, v V) (*value.JSWeakMap, error) {
		if v.Kind() == value.KindObject && v.Obj().WeakMapData() != nil {
			return v.Obj().WeakMapData(), nil
		}
		return nil, iso.incompatible("WeakMap.prototype."+name, v)
	}
	thisWS := func(name string, v V) (*value.JSWeakMap, error) {
		if v.Kind() == value.KindObject && v.Obj().WeakSetData() != nil {
			return v.Obj().WeakSetData().JSWeakMap, nil
		}
		return nil, iso.incompatible("WeakSet.prototype."+name, v)
	}
	for _, x := range []struct {
		p   *value.Object
		get func(string, V) (*value.JSWeakMap, error)
	}{{wmp, thisWM}, {wsp, thisWS}} {
		iso.method(x.p, "delete", 1, func(_ Ctx, this V, a []V) (V, error) {
			m, err := x.get("delete", this)
			if err != nil {
				return V{}, err
			}
			return boolv(m.Delete(arg(a, 0))), nil
		})
		iso.method(x.p, "has", 1, func(_ Ctx, this V, a []V) (V, error) {
			m, err := x.get("has", this)
			if err != nil {
				return V{}, err
			}
			return boolv(m.Has(arg(a, 0))), nil
		})
	}
	iso.method(wmp, "get", 1, func(_ Ctx, this V, a []V) (V, error) {
		m, err := thisWM("get", this)
		if err != nil {
			return V{}, err
		}
		v, _ := m.Get(arg(a, 0))
		return v, nil
	})
	iso.method(wmp, "set", 2, func(_ Ctx, this V, a []V) (V, error) {
		m, err := thisWM("set", this)
		if err == nil && !m.Set(arg(a, 0), arg(a, 1)) {
			err = iso.typeError("Invalid value used as weak map key")
		}
		return this, err
	})
	upsert(wmp, "WeakMap", func(k V) error {
		if !value.CanBeWeak(k) {
			return iso.typeError("Invalid value used as weak map key")
		}
		return nil
	}, func(this V) (func(V) (V, bool), func(k, v V) error, error) {
		m, err := thisWM("getOrInsert", this)
		if err != nil {
			return nil, nil, err
		}
		return m.Get, func(k, v V) error {
			if !m.Set(k, v) {
				return iso.typeError("Invalid value used as weak map key")
			}
			return nil
		}, nil
	})
	iso.method(wsp, "add", 1, func(_ Ctx, this V, a []V) (V, error) {
		m, err := thisWS("add", this)
		if err == nil && !m.Set(arg(a, 0), V{}) {
			err = iso.typeError("Invalid value used in weak set")
		}
		return this, err
	})

	wrp := iso.newObj(iso.objProto)
	iso.ctor("WeakRef", 1, wrp, nil, func(ctx Ctx, nt V, a []V) (V, error) {
		if !value.CanBeWeak(arg(a, 0)) {
			return V{}, iso.typeError("WeakRef: invalid target")
		}
		o, err := iso.newFrom(ctx, nt, wrp)
		if err != nil {
			return V{}, err
		}
		o.Data = &weakRef{value.MakeWeak(a[0])}
		iso.keepDuringJob(a[0])
		return value.FromObject(o), nil
	})
	iso.method(wrp, "deref", 0, func(_ Ctx, this V, _ []V) (V, error) {
		if this.Kind() == value.KindObject {
			if r, ok := this.Obj().Data.(*weakRef); ok {
				v := r.to.Value()
				iso.keepDuringJob(v)
				return v, nil
			}
		}
		return V{}, iso.incompatible("WeakRef.prototype.deref", this)
	})
	iso.tag(wrp, "WeakRef")
	frp := iso.newObj(iso.objProto)
	iso.ctor("FinalizationRegistry", 1, frp, nil, func(ctx Ctx, nt V, a []V) (V, error) {
		if !arg(a, 0).IsCallable() {
			return V{}, iso.typeError("FinalizationRegistry: cleanup must be callable")
		}
		o, err := iso.newFrom(ctx, nt, frp)
		if err != nil {
			return V{}, err
		}
		o.Data = newRegistry(iso, a[0])
		return value.FromObject(o), nil
	})
	reg := func(name string, this V) (*registry, error) {
		if this.Kind() == value.KindObject {
			if r, ok := this.Obj().Data.(*registry); ok {
				return r, nil
			}
		}
		return nil, iso.incompatible("FinalizationRegistry.prototype."+name, this)
	}
	iso.method(frp, "register", 2, func(_ Ctx, this V, a []V) (V, error) {
		r, err := reg("register", this)
		if err != nil {
			return V{}, err
		}
		if !value.CanBeWeak(arg(a, 0)) {
			return V{}, iso.typeError("FinalizationRegistry.prototype.register: invalid target")
		}
		if value.SameValue(arg(a, 0), arg(a, 1)) {
			return V{}, iso.typeError("FinalizationRegistry.prototype.register: target and holdings must not be same")
		}
		t := arg(a, 2)
		if t.Kind() != kindUndef && !value.CanBeWeak(t) {
			return V{}, iso.typeError("Invalid unregisterToken ('%s')", ignition.Describe2(t))
		}
		r.register(a[0], arg(a, 1), t)
		return V{}, nil
	})
	iso.method(frp, "unregister", 1, func(_ Ctx, this V, a []V) (V, error) {
		r, err := reg("unregister", this)
		if err != nil {
			return V{}, err
		}
		if !value.CanBeWeak(arg(a, 0)) {
			return V{}, iso.typeError("Invalid unregisterToken ('%s')", ignition.Describe2(arg(a, 0)))
		}
		return boolv(r.unregister(a[0])), nil
	})
	iso.tag(frp, "FinalizationRegistry")
}

// Weakly is for the Memory panel.
func (r *weakRef) Weakly() V { return r.to.Value() }
