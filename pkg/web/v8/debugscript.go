package v8

import (
	"slices"
	"weak"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// mistaken tells who debugs of a script that couldn't be compiled. It returns that, or nil if
// nobody does.
func (iso *Isolate) mistaken(text, name string, line, col int, module bool) *Script {
	if iso.dbg == nil || iso.dbg.On.Failed == nil || iso.internal {
		return nil
	}
	s := ignition.NewSource(text, name)
	s.AtLine, s.AtCol, s.Module, s.Realm = line, col, module, iso.realm()
	iso.numbered(s)
	iso.dbg.On.Failed(s)
	return s
}

type counted struct {
	fn weak.Pointer[value.Function]
	n  int
}

// Number is a number for fn, by which breakpoints on functions are told apart.
func (d *Debugger) Number(fn *value.Function) int {
	for _, x := range d.functions {
		if x.fn.Value() == fn {
			return x.n
		}
	}
	d.iso.numbers.function++
	d.functions = append(d.functions, counted{weak.Make(fn), d.iso.numbers.function})
	return d.iso.numbers.function
}

// Pure is Inspector.Pure where the function has stopped.
func (f *DebugFrame) Pure(ctx Ctx, in *Inspector, src string) (V, error) {
	x := *in
	x.at = f
	defer in.EnterRealm(in.EnterRealm(f.Realm()))
	return x.Pure(ctx, src, "")
}

// lookup finds a variable that the function sees, other than those of the page. It is a
// hole before it has a value.
func (f *DebugFrame) lookup(ctx Ctx, name string) (v V, ok bool, err error) {
	levels, env, regs := f.levels()
	for i := range levels {
		l := &levels[i]
		if n := slices.IndexFunc(l.Slots, func(s ignition.Slot) bool { return s.Name == name }); n >= 0 {
			return l.Slots[n].Get(regs), true, nil
		}
		if l.Env != nil && l.Env.With != nil {
			if has, err := ignition.Has(ctx, f.d.iso, *l.Env.With, name); err != nil || has {
				if err == nil {
					v, err = ignition.GetV(ctx, f.d.iso, *l.Env.With, name)
				}
				return v, true, err
			}
		}
		if l.Body && name == "arguments" && !codeOf(f.Call).IsArrow && !f.info.Top {
			if v, ok := f.Call.Arguments(f.d.iso); ok {
				return v, true, nil
			}
		}
	}
	for ; env != nil; env = env.Parent {
		if env.With != nil {
			if has, err := ignition.Has(ctx, f.d.iso, *env.With, name); err != nil || has {
				if err == nil {
					v, err = ignition.GetV(ctx, f.d.iso, *env.With, name)
				}
				return v, true, err
			}
			continue
		}
		if env.Info == nil {
			continue
		}
		if i := slices.Index(env.Info.Names, name); i >= 0 && i < len(env.Slots) {
			return env.Slots[i].Deref(), true, nil
		}
		if v, ok := env.Dyn[name]; ok {
			return v.Deref(), true, nil
		}
	}
	return V{}, false, nil
}
