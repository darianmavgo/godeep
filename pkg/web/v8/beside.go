package v8

import "godeep/pkg/web/v8/value"

// Beside makes a realm that has the built-ins of the one that runs, but g as its global
// object, and variables of its own: an isolated world of the tools.
func (iso *Isolate) Beside(g *value.Object) *value.Intrinsics {
	in, r := *iso.shapes.Intrinsics, *iso.realmState
	r.in, r.global, r.cells = &in, g, map[string]*value.Cell{}
	in.State = &r
	g.MakeDict()
	// These two run or make scripts of the realm that they are of.
	again := func(f *value.Function) *value.Function {
		c := &value.Function{Name: f.Name, NParams: f.NParams, Native: f.Native, New: f.New, Realm: &in}
		g.Define(c.Name, value.FromFunc(c), value.HiddenFlags)
		return c
	}
	r.evalFn = again(iso.evalFn)
	if f, ok := iso.global.Get("Function"); ok && f.Kind() == value.KindFunction && f.Fn().New != nil {
		again(f.Fn()).Own(iso.shapes).Define("prototype", value.FromObject(iso.funcProto), 0)
	}
	return &in
}

// globalOf is the global object of f's realm.
func (iso *Isolate) globalOf(f *value.Function) *value.Object {
	if f == nil {
		return iso.global
	}
	in := f.Realm
	if in == nil {
		in = iso.shapes.Main
	}
	return in.State.(*realmState).global
}
