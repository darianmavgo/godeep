package v8

import (
	"maps"
	"slices"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// TakeHeap makes a picture of what the scripts of iso hold, for the Memory panel. held
// are values that the host holds for them, and things those of its own. Only the goroutine of iso may ask, also while a
// script runs. progress may be nil. h.Tree is set here, and the caller says the rest.
func (iso *Isolate) TakeHeap(h *value.Heap, held []value.HeapValue, things []any, progress func(done, total int)) *value.HeapIDs {
	h.Tree = iso.shapes
	if h.Place == nil {
		h.Place = heapPlace()
	}
	h.Named = func(f *value.Function) (string, bool) { // a computed name isn't in the source
		b, ok := f.Bytecode.(*ignition.BytecodeArray)
		return "", ok && b.Name == "" && b.IsMethod && !b.Internal()
	}
	h.MadeBy = func(o *value.Object) *value.Function {
		if g, ok := o.Data.(*ignition.Generator); ok {
			return g.Function()
		}
		return nil
	}
	states := []*realmState{iso.realmState}
	for _, r := range iso.realms {
		if r.state != nil && r.state != iso.realmState {
			states = append(states, r.state)
		}
	}
	global := value.HeapRoot{Name: "(Global handles)", Things: things}
	for _, r := range states {
		if r.global != nil {
			global.Values = append(global.Values, value.HeapValue{Name: "global_object", V: value.FromObject(r.global)})
		}
		for _, name := range slices.Sorted(maps.Keys(r.cells)) {
			global.Values = append(global.Values, value.HeapValue{Name: name, V: r.cells[name].V})
		}
		if r.hosted != nil {
			global.Envs = append(global.Envs, r.hosted)
		}
	}
	global.Values = append(global.Values, held...)
	plain := func(name string, l []V) value.HeapRoot {
		r := value.HeapRoot{Name: name}
		for _, v := range l {
			r.Values = append(r.Values, value.HeapValue{V: v})
		}
		return r
	}
	// What runs now.
	stack := slices.Clone(iso.regs[:iso.regTop])
	for _, b := range iso.fullRegs {
		stack = append(stack, b.regs[:b.top]...)
	}
	for c := iso.top; c != nil; c = c.Up {
		c.EachValue(func(v V) { stack = append(stack, v) })
	}
	return h.Take([]value.HeapRoot{global, plain("(Stack roots)", stack), plain("(Handle scope)", slices.Collect(maps.Keys(iso.kept)))}, progress)
}

// heapPlace finds the places of functions, each once: a long line takes time.
func heapPlace() func(*value.Function) (script, line, column int, ok bool) {
	known := map[*value.Function]*Location{}
	return func(f *value.Function) (script, line, column int, ok bool) {
		at, has := known[f]
		if !has {
			at = locationOf(f)
			known[f] = at
		}
		if at == nil || at.Script == 0 {
			return 0, 0, 0, false
		}
		return at.Script, at.Line, at.Column, true
	}
}
