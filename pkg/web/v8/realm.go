package v8

import (
	"math"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

type nativeFn = func(ctx Ctx, this V, a []V) (V, error)

const kindUndef = value.KindUndefined

func arg(a []V, i int) V {
	if i < len(a) {
		return a[i]
	}
	return V{}
}

func num(f float64) V { return value.NumberValue(f) }
func intv(n int) V    { return value.NumberValue(float64(n)) }
func str(s string) V  { return value.FromString(s) }
func boolv(b bool) V  { return value.FromBool(b) }

func (iso *Isolate) array(l []V) V { return value.FromArray(value.NewArray(l, iso.arrProto)) }

func (iso *Isolate) newObj(proto *value.Object) *value.Object {
	return value.NewObject(iso.shapes, proto)
}

func (iso *Isolate) throw(kind, format string, a ...any) error {
	return ignition.Throw(iso, kind, format, a...)
}

func (iso *Isolate) typeError(format string, a ...any) error {
	return ignition.Throw(iso, "TypeError", format, a...)
}

func (iso *Isolate) incompatible(name string, this V) error {
	return iso.typeError("Method %s called on incompatible receiver %s", name, ignition.Describe2(this))
}

// fn makes a built-in function.
func (iso *Isolate) fn(name string, n int, f nativeFn) V {
	return value.FromFunc(&value.Function{Name: name, NParams: n, Native: f, Strict: true, Realm: iso.realm()})
}

// method defines a built-in method on o.
func (iso *Isolate) method(o *value.Object, name string, n int, f nativeFn) V {
	v := iso.fn(name, n, f)
	o.Define(name, v, value.HiddenFlags)
	return v
}

func (iso *Isolate) symMethod(o *value.Object, sym *value.Symbol, name string, n int, f nativeFn) V {
	v := iso.fn(name, n, f)
	o.Define(sym.Key, v, value.HiddenFlags)
	return v
}

// getter defines an accessor without a setter; name may be a symbol's key.
func (iso *Isolate) getter(o *value.Object, key, name string, f nativeFn) {
	iso.accessor(o, key, name, f, nil)
}

func (iso *Isolate) accessor(o *value.Object, key, name string, get, set nativeFn) {
	a := &value.Accessor{Get: iso.fn("get "+name, 0, get)}
	if set != nil {
		a.Set = iso.fn("set "+name, 1, set)
	}
	o.Define(key, value.FromAccessor(a), value.Configurable|value.AccessorProp)
}

func (iso *Isolate) tag(o *value.Object, name string) {
	o.Define(value.SymToStringTag.Key, str(name), value.Configurable)
}

// ctor defines a global constructor with its prototype. Without call the
// function can only be used with new.
func (iso *Isolate) ctor(name string, n int, proto *value.Object, call nativeFn, new value.NativeNew) *value.Function {
	f := &value.Function{Name: name, NParams: n, Native: call, New: new, Strict: true, Realm: iso.realm()}
	if call == nil {
		f.Native = func(Ctx, V, []V) (V, error) {
			return V{}, iso.typeError("Constructor %s requires 'new'", name)
		}
	}
	p := f.Own(iso.shapes)
	if proto != nil {
		p.Define("prototype", proto.Self(), 0)
		iso.in.SetDefault(name, proto)
		proto.Define("constructor", value.FromFunc(f), value.HiddenFlags)
	}
	iso.global.Define(name, value.FromFunc(f), value.HiddenFlags)
	return f
}

func (iso *Isolate) species(f *value.Function) {
	iso.getter(f.Own(iso.shapes), value.SymSpecies.Key, "[Symbol.species]", func(_ Ctx, this V, _ []V) (V, error) { return this, nil })
}

// constants defines read-only properties.
func constants(o *value.Object, m map[string]float64, order ...string) {
	for _, k := range order {
		o.Define(k, num(m[k]), 0)
	}
}

// newFrom allocates an object for a constructor called with newTarget.
func (iso *Isolate) newFrom(ctx Ctx, newTarget V, def *value.Object) (*value.Object, error) {
	p, err := ignition.ProtoFromCtor(ctx, iso, newTarget, def)
	if err != nil {
		return nil, err
	}
	return iso.newObj(p), nil
}

// speciesCtor implements SpeciesConstructor; it returns Undefined for the default.
func (iso *Isolate) speciesCtor(ctx Ctx, o V) (V, error) {
	c, err := ignition.GetV(ctx, iso, o, "constructor")
	if err != nil || c.Kind() == kindUndef {
		return V{}, err
	}
	if !c.IsObject() {
		return V{}, iso.typeError("The .constructor property is not an object")
	}
	s, err := ignition.GetV(ctx, iso, c, value.SymSpecies.Key)
	if err != nil || s.IsNullish() {
		return V{}, err
	}
	if !s.IsConstructor() {
		return V{}, iso.typeError("object.constructor[Symbol.species] is not a constructor")
	}
	return s, nil
}

func (iso *Isolate) callable(v V) error {
	if !v.IsCallable() {
		return iso.typeError("%s is not a function", typedName(v))
	}
	return nil
}

// relIndex resolves a relative index argument against length n.
func (iso *Isolate) relIndex(ctx Ctx, v V, n, def int) (int, error) {
	if v.Kind() == value.KindSmi {
		i := int(v.Int())
		if i < 0 {
			return max(n+i, 0), nil
		}
		return min(i, n), nil
	}
	if v.Kind() == kindUndef {
		return def, nil
	}
	f, err := ignition.ToInt(ctx, iso, v)
	if err != nil {
		return 0, err
	}
	if f < 0 {
		return int(math.Max(float64(n)+f, 0)), nil
	}
	return int(math.Min(f, float64(n))), nil
}

func (iso *Isolate) installBuiltins() {
	t := iso.shapes
	for _, s := range value.WellKnownSymbols {
		t.Symbols[s.Key] = s
	}
	o := func(p *value.Object) *value.Object { return iso.newObj(p) }
	iso.objProto = o(nil)
	iso.objProto.ImmutableProto = true
	t.ObjProto = iso.objProto
	fp := &value.Function{Native: func(Ctx, V, []V) (V, error) { return V{}, nil }, Strict: true, Realm: iso.realm()}
	iso.funcProto = fp.Own(t)
	iso.funcProto.Proto = iso.objProto
	t.FuncProto = iso.funcProto
	iso.arrProto = o(iso.objProto)
	t.ArrayProto = iso.arrProto
	ap := value.NewArray(nil, iso.objProto)
	ap.Tree, ap.Props = iso.arrProto.Tree, iso.arrProto
	iso.arrProto.ArrOwner, iso.arrProto.Exotic = ap, true
	for _, p := range []**value.Object{
		&iso.strProto, &iso.numProto, &iso.boolProto, &iso.bigIntProto, &iso.symProto, &iso.errProto,
		&iso.mapProto, &iso.setProto, &iso.weakMapProto, &iso.weakSetProto, &iso.regExpProto, &iso.promiseProto,
		&iso.dateProto, &iso.abProto, &iso.sabProto, &iso.dvProto, &iso.taProto, &t.IterProto, &t.AsyncIterProto,
	} {
		*p = o(iso.objProto)
	}
	t.GenFuncProto, t.AsyncFuncProto, t.AsyncGenFuncProto = o(iso.funcProto), o(iso.funcProto), o(iso.funcProto)
	t.ArrayIterProto, t.GenProto, t.AsyncGenProto = o(t.IterProto), o(t.IterProto), o(t.AsyncIterProto)
	// V8 puts an anonymous global prototype between the global object and
	// Object.prototype. Its constructor returns the global object.
	gp := o(iso.objProto)
	iso.global = o(gp)
	iso.global.MakeDict()
	gc := &value.Function{Strict: true, Realm: iso.realm()}
	gc.Native = func(Ctx, V, []V) (V, error) { return iso.global.Self(), nil }
	gc.New = func(Ctx, V, []V) (V, error) { return iso.global.Self(), nil }
	gc.Own(t).Define("prototype", gp.Self(), 0)
	gp.Define("constructor", value.FromFunc(gc), value.HiddenFlags)
	t.ThrowTypeError = iso.fn("", 0, func(Ctx, V, []V) (V, error) {
		return V{}, iso.typeError("'caller', 'callee', and 'arguments' properties may not be accessed on strict mode functions or the arguments objects for calls to them")
	})
	te := t.ThrowTypeError.Fn().Own(t)
	te.Define("name", str(""), 0)
	te.Define("length", value.Smi(0), 0)
	te.NoExt = true

	g := iso.global
	g.Define("globalThis", g.Self(), value.HiddenFlags)
	g.Define("undefined", V{}, 0)
	g.Define("NaN", value.FromNumber(math.NaN()), 0)
	g.Define("Infinity", value.FromNumber(math.Inf(1)), 0)
	iso.evalFn = iso.method(g, "eval", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		return iso.DirectEval(ctx, arg(a, 0), nil, ast.Options{Eval: true})
	}).Fn()

	iso.installObject()
	iso.installFunction()
	iso.installErrors()
	iso.installArray()
	iso.installString()
	iso.installNumber()
	iso.installSymbol()
	iso.installIterators()
	iso.installCollections()
	iso.installPromise()
	iso.installProxy()
	iso.installJSON()
	iso.installTyped()
	iso.installRegExp()
	iso.installDate()
	iso.installIntl()
	iso.installTemporal()
	iso.installMisc()
	iso.installWorker()
	iso.installWasm()
}
