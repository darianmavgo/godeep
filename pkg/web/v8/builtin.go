package v8

import (
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// MarkBuiltin makes Function.prototype.toString show f, which the host wrote
// in JavaScript, as native code. key is the property it was found under: the
// name to show if f has none.
func (iso *Isolate) MarkBuiltin(f *value.Function, key string) {
	if f.Builtin {
		return
	}
	f.Builtin = true
	name := iso.ownName(f)
	if (strings.HasPrefix(key, "get ") || strings.HasPrefix(key, "set ")) && (name == "" || name == "get" || name == "set") {
		f.Own(iso.shapes).Define("name", str(key), value.Configurable)
	} else if name == "" && key != "prototype" { // Function.prototype has none
		if iso.shown == nil {
			iso.shown = map[*value.Function]string{}
		}
		iso.shown[f] = key
	}
}

// ownName is f's name property if that is a string.
func (iso *Isolate) ownName(f *value.Function) string {
	if f.Props == nil {
		return f.Name
	}
	if v, _ := f.Props.Peek("name"); v.Kind() == value.KindString {
		return v.Str()
	}
	return ""
}

// builtinSource is what toString shows for a function that MarkBuiltin had.
func (iso *Isolate) builtinSource(f *value.Function) string {
	name := iso.ownName(f)
	if name == "" {
		name = iso.shown[f]
	}
	return "function " + name + "() { [native code] }"
}

// MarkBuiltins calls MarkBuiltin for every function that a property or
// accessor of the roots holds, and of what those hold, depth levels down. It
// calls no getters.
func (iso *Isolate) MarkBuiltins(ctx Ctx, depth int, roots ...V) {
	m := marker{iso: iso, seen: map[*value.Object]bool{}, fns: map[*value.Function]bool{}}
	for _, v := range roots {
		m.mark(ctx, v, depth)
	}
}

type marker struct {
	iso  *Isolate
	seen map[*value.Object]bool
	fns  map[*value.Function]bool
}

func (m *marker) mark(ctx Ctx, v V, depth int) {
	if v.Kind() == value.KindFunction {
		f := v.Fn()
		if m.fns[f] {
			return
		}
		m.fns[f] = true
		if f.Props == nil {
			return // nobody has looked yet, so it has nothing but length, name and prototype
		}
	}
	o := v.Object(m.iso.shapes)
	if o == nil || m.seen[o] {
		return
	}
	m.seen[o] = true
	keys, err := ignition.OwnKeys(ctx, m.iso, v)
	if err != nil {
		return
	}
	for _, k := range keys {
		var held V
		var acc *value.Accessor
		if !o.Exotic {
			held, acc = o.Peek(k)
		} else if d, err := ignition.GetOwn(ctx, m.iso, v, k); err != nil {
			return
		} else if d != nil {
			held, acc = d.Value, &value.Accessor{Get: d.Get, Set: d.Set}
		}
		if acc != nil && acc.Get.Kind() == value.KindFunction {
			m.iso.MarkBuiltin(acc.Get.Fn(), "get "+m.keyName(k))
		}
		if acc != nil && acc.Set.Kind() == value.KindFunction {
			m.iso.MarkBuiltin(acc.Set.Fn(), "set "+m.keyName(k))
		}
		if held.Kind() == value.KindFunction {
			f := held.Fn()
			m.iso.MarkBuiltin(f, m.keyName(k))
			if depth > 0 {
				m.mark(ctx, held, depth-1)
				if f.Props != nil {
					if p, _ := f.Props.Peek("prototype"); p.Kind() != value.KindFunction {
						m.mark(ctx, p, depth-1)
					}
				}
			}
		} else if depth > 0 && held.IsObject() {
			m.mark(ctx, held, depth-1)
		}
	}
}

func (m *marker) keyName(k string) string {
	if value.IsSymbolKey(k) {
		if s := m.iso.shapes.Symbols[k]; s != nil {
			return "[" + s.Desc + "]"
		}
		return "[]"
	}
	return k
}
