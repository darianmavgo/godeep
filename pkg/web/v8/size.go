package v8

import (
	"godeep/pkg/web/v8/value"
)

// HeapSize is about how many bytes the scripts of iso hold, extra being values
// that the host holds for them. Only the goroutine of iso may ask, also while a
// script runs. It takes about a second for each few GB.
func (iso *Isolate) HeapSize(extra ...V) uint64 {
	s := &value.Sizer{}
	iso.reach(s, extra)
	return s.Bytes
}

// reach has s look at all that the scripts hold.
func (iso *Isolate) reach(s *value.Sizer, extra []V) {
	s.Values(extra...)
	states := []*realmState{iso.realmState}
	for _, r := range iso.realms {
		if r.state != nil && r.state != iso.realmState {
			states = append(states, r.state)
		}
	}
	for _, r := range states {
		if r.global != nil {
			s.Values(value.FromObject(r.global))
		}
		for _, c := range r.cells {
			s.Values(c.V)
		}
		s.Env(r.hosted)
	}
	// What runs now.
	s.Values(iso.regs[:iso.regTop]...)
	for _, b := range iso.fullRegs {
		s.Values(b.regs[:b.top]...)
	}
	for c := iso.top; c != nil; c = c.Up {
		c.EachValue(func(v V) { s.Values(v) })
	}
	for v := range iso.kept {
		s.Values(v)
	}
	s.Bytes += uint64(len(iso.microtasks)) * 128
}

// Having returns an array of the objects that have p in their prototype chain (V8Debugger::queryObjects).
// Those that only the host's own scripts hold are among them if they can be some class of the
// page's: plain objects and arrays are not, as in a browser there is C++ in their place.
func (in *Inspector) Having(p V, extra ...V) V {
	var l []V
	proto := p.Object(in.shapes)
	has := map[*value.Object]bool{}
	under := func(o *value.Object) bool {
		var way []*value.Object
		yes := false
		for ; o != nil && len(way) < 1<<16; o = o.Proto {
			if o == proto {
				yes = true
				break
			}
			if known, ok := has[o]; ok {
				yes = known
				break
			}
			way = append(way, o)
			if o.ProxyData() != nil {
				break
			}
		}
		for _, x := range way {
			has[x] = yes
		}
		return yes
	}
	plain := map[*value.Object]bool{in.objProto: true, in.arrProto: true}
	inner := func(f *value.Function) bool { return in.hiddenFrame(f) }
	pages := map[any]bool{}
	in.reach(&value.Sizer{Closed: inner, Found: func(v V, at *value.Object) {
		if plain[at] {
			pages[thing(v)] = true
		}
	}}, extra)
	in.reach(&value.Sizer{Found: func(v V, at *value.Object) {
		switch v.Kind() {
		case value.KindFunction:
			f := v.Fn()
			if inner(f) && !f.Builtin {
				return
			}
			if at == nil {
				at = f.Own(in.shapes).Proto
			}
		case value.KindObject:
			switch v.Obj().Data.(type) {
			case *value.JSProxy, *Hidden:
				return
			}
		}
		if (!plain[at] || pages[thing(v)]) && under(at) {
			l = append(l, v)
		}
	}}, extra)
	return in.array(l)
}
