package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// stopped is a function of the engine or of the host that has breakpoints. While it has,
// others stand in its place, so that calls of all the rest cost nothing more.
type stopped struct {
	was    value.Function
	breaks []*Breakpoint
}

// onNative sets a breakpoint on fn, which no script of the page has the code of: the
// script stops where it calls it (Runtime_DebugBreakOnBytecode's kin for builtins,
// Debug::HandleDebugBreak at DebugInfo::DebugBreakTrampoline).
func (d *Debugger) onNative(fn *value.Function, condition string) *Breakpoint {
	if fn.Bound != nil {
		return nil
	}
	d.iso.numbers.breakpoint++
	b := &Breakpoint{ID: d.iso.numbers.breakpoint, Condition: condition}
	if n := d.natives[fn]; n != nil {
		n.breaks = append(n.breaks, b)
		return b
	}
	real := &value.Function{}
	copyCode(real, fn)
	real.HomeObj, real.Fields, real.Realm, real.Name = fn.HomeObj, fn.Fields, fn.Realm, fn.Name
	real.IsArrow, real.IsAsync, real.IsGenerator, real.IsMethod = fn.IsArrow, fn.IsAsync, fn.IsGenerator, fn.IsMethod
	real.IsClass, real.IsDerived, real.Strict, real.Builtin = fn.IsClass, fn.IsDerived, fn.Strict, fn.Builtin
	real.Props = fn.Props
	n := &stopped{breaks: []*Breakpoint{b}}
	copyCode(&n.was, fn)
	native, construct := fn.Native, fn.New
	if real.Bytecode != nil {
		native = func(ctx Ctx, this V, a []V) (V, error) { return d.iso.Call(ctx, value.FromFunc(real), this, a) }
		if fn.IsCtor() {
			construct = func(ctx Ctx, target V, a []V) (V, error) {
				return d.iso.Construct(ctx, value.FromFunc(real), a, target)
			}
		}
	}
	fn.Bytecode, fn.Quick = nil, nil
	if native != nil {
		fn.Native = func(ctx Ctx, this V, a []V) (V, error) {
			if err := d.calls(ctx, n, this, a); err != nil {
				return V{}, err
			}
			return native(ctx, this, a)
		}
	}
	if construct != nil {
		fn.New = func(ctx Ctx, target V, a []V) (V, error) {
			if err := d.calls(ctx, n, V{}, a); err != nil {
				return V{}, err
			}
			return construct(ctx, target, a)
		}
	}
	if d.natives == nil {
		d.natives = map[*value.Function]*stopped{}
	}
	d.natives[fn] = n
	d.Tune()
	return b
}

// copyCode gives to what is run when from is called.
func copyCode(to, from *value.Function) {
	to.Bytecode, to.Feedback, to.ClosureEnv, to.Native, to.New, to.Quick = from.Bytecode, from.Feedback, from.ClosureEnv, from.Native, from.New, from.Quick
}

// calls stops the script that calls the function, if one of its breakpoints holds.
func (d *Debugger) calls(ctx Ctx, n *stopped, this V, args []V) error {
	c := d.top()
	if d.iso.dbg != d || d.inside > 0 || d.Off || c == nil || d.ignored(codeOf(c)) {
		return nil
	}
	var hit []int
	for _, b := range n.breaks {
		if b.Condition == "" || d.holdsFor(ctx, b.Condition, this, args) {
			hit = append(hit, b.ID)
		}
	}
	if len(hit) == 0 || d.iso.dbg != d {
		return nil
	}
	last := d.step
	d.clearStepping()
	return d.pause(ctx, c, &Pause{Hit: hit}, last)
}

// holdsFor evaluates a condition as if it was in the function that is called.
func (d *Debugger) holdsFor(ctx Ctx, condition string, this V, args []V) bool {
	d.inside++
	defer func() { d.inside-- }()
	f, err := d.iso.EvalOnce(ctx, "(function() { return ("+condition+"\n); })")
	if err != nil {
		return false
	}
	v, err := d.iso.Call(ctx, f, this, args)
	return err == nil && v.Truthy()
}

// offNative takes back a breakpoint that onNative set, or all with id 0.
func (d *Debugger) offNative(id int) {
	for fn, n := range d.natives {
		var left []*Breakpoint
		for _, b := range n.breaks {
			if id != 0 && b.ID != id {
				left = append(left, b)
			}
		}
		if n.breaks = left; len(left) == 0 {
			copyCode(fn, &n.was)
			delete(d.natives, fn)
		}
	}
}

// foreign reports whether fn's code is not one of the page's.
func foreign(fn *value.Function) bool {
	ba, _ := fn.Bytecode.(*ignition.BytecodeArray)
	return ba == nil || ba.Internal()
}
