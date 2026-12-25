package js

import (
	"godeep/pkg/web/v8/value"
)

// classes gives the interfaces of a page the parents and the length that
// Chromium's have. Most of the prelude's classes have them anyway, and those
// that are only names get them here.
func (r *Runtime) classes(only map[string]bool) {
	g := r.v8iso.Global()
	in := r.v8iso.Shapes().Main
	object, function := in.ObjProto, in.FuncProto
	type class struct{ fn, proto *value.Object }
	byName := map[string]class{}
	find := func(name string) (c class) {
		if c, ok := byName[name]; ok {
			return c
		}
		if v, _ := g.Peek(name); v.Kind() == value.KindFunction && v.Fn().Bytecode != nil {
			f := r.v8iso.Own(v.Fn())
			if p, _ := f.Peek("prototype"); p.Kind() == value.KindObject {
				c = class{f, p.Obj()}
			}
		}
		byName[name] = c
		return c
	}
	parents := map[string]string{}
	for _, f := range idl() {
		parents[f.name] = f.parent
	}
	for _, f := range idl() {
		if only != nil && !only[f.name] {
			continue
		}
		c := find(f.name)
		if c.fn == nil {
			continue
		}
		n := 0
		for _, s := range f.sigs {
			if s.Kind == 'c' {
				n = s.Need
			}
		}
		if v, a := c.fn.Peek("length"); a == nil && v.ToNumber() != float64(n) {
			c.fn.Define("length", value.Smi(int32(n)), value.Configurable)
		}
		p := find(f.parent)
		if f.parent != "" && p.fn == nil {
			continue
		}
		if p.proto == nil {
			p.proto = object
			p.fn = function
		}
		if c.proto.Proto == p.proto || c.proto.Proto == nil {
			continue
		}
		chain := map[*value.Object]bool{object: true, p.proto: true}
		for n := f.parent; n != ""; n = parents[n] {
			chain[find(n).proto] = true
		}
		// A class that Chromium doesn't have in between gives what it has to c.
		ok := true
		var between []*value.Object
		for o := c.proto.Proto; o != nil && !chain[o]; o = o.Proto {
			k, _ := o.Peek("constructor")
			ok = ok && k.Kind() == value.KindFunction && k.Fn().Bytecode != nil && o.ArrOwner == nil
			between = append(between, o)
		}
		if !ok {
			continue
		}
		for _, o := range between {
			for _, k := range o.OwnKeys(true) {
				if d := o.GetOwnDescriptor(k); d != nil && !c.proto.HasOwn(k) {
					c.proto.DefineProperty(k, *d)
				}
			}
			c.proto.AddHidden(o)
		}
		r.v8iso.SetProto(c.proto, p.proto)
		if !c.fn.FnOwner.IsDerived { // or super would call another constructor
			r.v8iso.SetProto(c.fn, p.fn)
		}
	}
}
