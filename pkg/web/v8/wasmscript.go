package v8

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// wasmScript gives m its script, which the tools know it by. The same module at the same
// address has one script. later is for a module that has no script waiting for it when it is
// done.
func (iso *Isolate) wasmScript(m *wasmModule, url string, later bool) {
	for _, p := range iso.sources {
		if s := p.Value(); s != nil && s.Wasm != nil && s.From == url && bytes.Equal(s.Wasm.Raw, m.m.Raw) {
			m.script = s
			break
		}
	}
	if m.script == nil {
		m.script = &Script{Name: url, From: url, Wasm: m.m, Realm: iso.realm()}
		iso.numbered(m.script)
	}
	if iso.dbg == nil {
		return
	}
	nameWasm(m.script)
	if !later {
		iso.dbg.compiled(m.script)
		return
	}
	iso.microtasks = append(iso.microtasks, func(Ctx) {
		if iso.dbg != nil {
			iso.dbg.compiled(m.script)
		}
	})
}

// nameWasm names a module that has no address. That reads all of it, so it is done when
// somebody asks.
func nameWasm(s *Script) {
	if s.Wasm == nil || s.Name != "" {
		return
	}
	x := s.Wasm.Inspect()
	if s.Name = "wasm://wasm/"; x.Name != "" {
		s.Name += x.Name + "-"
	}
	s.Name += fmt.Sprintf("%08x", x.Hash())
}

// WasmFrom tells where the module that is compiled next comes from.
func (iso *Isolate) WasmFrom(url string) { iso.wasmURL = url }

// breakableWasm is WasmScript::GetPossibleBreakpoints.
func breakableWasm(m *wasmbin.Module, from Spot, to *Spot) (l []BreakAt, ok bool) {
	if from.Line != 0 || to != nil && (to.Line != 0 || to.Column < from.Column) {
		return nil, false
	}
	x := m.Inspect()
	if len(x.Bodies) == 0 {
		return nil, false
	}
	end := x.Bodies[len(x.Bodies)-1].To
	if from.Column > end {
		return nil, false
	}
	if to != nil {
		end = to.Column
	}
	for i, b := range x.Bodies {
		if b.To <= from.Column || b.From >= end {
			continue
		}
		for _, at := range x.Breakable(i) {
			if at >= from.Column && at < end {
				l = append(l, BreakAt{Spot{Column: at}, ignition.BreakStatement})
			}
		}
	}
	return l, true
}

// wasmRun is a call of a module's function. A trap has already unwound its frames when the
// error is made.
type wasmRun struct {
	c    *ignition.CallInfo
	call api.Function
	over bool
}

// wasmPlace is what a function of a module is at.
type wasmPlace struct {
	in  *wasmLive
	src *Script
	fn  uint32
	at  int
}

// start is where the function begins.
func (p *wasmPlace) start() int {
	m := p.src.Wasm
	return m.Inspect().Bodies[int(p.fn)-m.Imported(wasmbin.Func)].From
}

// wasmSites are the functions of modules that run in the call c of one that a script has
// called. ok is false if c is something else.
func (iso *Isolate) wasmSites(c *ignition.CallInfo) (l []callSite, ok bool) {
	w := iso.wasm
	if w == nil || c.Fn == nil || c.Fn.Bytecode != nil || w.byFn[c.Fn] == nil {
		return nil, false
	}
	for i := len(w.runs) - 1; i >= 0; i-- {
		r := &w.runs[i]
		if r.c != c {
			continue
		}
		k, _ := r.call.(experimental.Walker)
		if k == nil {
			break
		}
		frames := k.Trapped
		if !r.over {
			frames = k.Frames
		}
		for _, f := range frames() {
			live := w.lives[f.Module]
			if live == nil { // it is made by the engine
				continue
			}
			s := live.src
			nameWasm(s)
			b := s.Wasm.Inspect().Bodies
			if int(f.Index) >= len(b) {
				continue
			}
			at := b[f.Index].From
			if f.Offset != experimental.Entry {
				at = s.Wasm.Inspect().First(int(f.Index)) + int(f.Offset)
			}
			l = append(l, callSite{fn: c.Fn, index: -1, hidden: true, wasm: &wasmPlace{live, s, f.Index + uint32(s.Wasm.Imported(wasmbin.Func)), at}})
		}
		break
	}
	return l, true
}

// siteString is SerializeWasmStackFrame.
func (p *wasmPlace) siteString() string {
	x := p.src.Wasm.Inspect()
	name, ok := x.FuncName(p.fn)
	if x.Name != "" {
		if name != "" {
			name = "." + name
		}
		name, ok = x.Name+name, true
	}
	loc := fmt.Sprintf("%s:wasm-function[%d]:0x%x", p.src.Name, p.fn, p.at)
	if ok {
		return name + " (" + loc + ")"
	}
	return loc
}

// wasmLive is an instance that tools can look at.
type wasmLive struct {
	src    *Script
	name   string     // that Relink gave
	mod    api.Module // nil until it has started
	self   *value.Object
	module *wasmModule
	objs   *[5][]any // functions, tables and so on, those that a script has had
}

// wasmScope is the scope that the functions of a module see (DebugWasmScopeIterator).
func (in *Inspector) wasmScope(x *wasmLive) Scope {
	o := value.NewObject(in.shapes, nil)
	o.Define("instance", value.FromObject(x.self), value.Enumerable)
	in.wasmParts(x, func(name string, v V) { o.Define(name, v, value.Enumerable) })
	return Scope{Type: "module", Object: value.FromObject(o)}
}

// wasmParts are what an instance is made of, but for the module alone while it starts.
func (in *Inspector) wasmParts(x *wasmLive, add func(name string, v V)) {
	add("module", in.newModule(in.wasmProtos["Module"], x.module))
	t := x.src.Wasm.Inspect()
	for _, k := range []struct {
		name string
		kind wasmbin.Kind
		call func(uint32) string
	}{{"functions", wasmbin.Func, t.Func}, {"globals", wasmbin.Global, t.Global}, {"memories", wasmbin.Memory, t.Memory}, {"tables", wasmbin.Table, t.Table}} {
		l := x.objs[k.kind]
		if len(l) == 0 || x.mod == nil {
			continue
		}
		o := value.NewObject(in.shapes, nil)
		for i := range l {
			v := in.wasmPart(x, k.kind, uint32(i), wasmbin.HiddenName(i))
			if g, ok := l[i].(*wasmGlobal); ok {
				got, err := in.globalValue(in.Context(), g)
				if err != nil {
					continue
				}
				v = in.wasmValue(g.t, got)
			}
			if name := k.call(uint32(i)); !o.HasOwn(name) {
				o.Define(name, v, value.Enumerable)
			}
			o.Define(strconv.Itoa(i), v, 0)
		}
		add(k.name, value.FromObject(o))
	}
}

// wasmValue is a value with its type (WasmValueObject).
func (in *Inspector) wasmValue(t wasmbin.ValType, v V) V {
	o := in.hidden("wasmvalue", (&wasmbin.Info{}).Type(t))
	o.Define("type", value.FromString((&wasmbin.Info{}).Type(t)), value.Enumerable)
	o.Define("value", v, value.Enumerable)
	return value.FromObject(o)
}

// scope is what code typed in f sees: the parts of the module, and what has a name in them.
func (p *wasmPlace) scope(in *Inspector) *value.Env {
	s := in.wasmScope(p.in).Object
	o := s.Obj()
	for _, k := range []string{"memories", "tables", "functions", "globals"} {
		if l, ok := o.Get(k); ok {
			for _, name := range l.Obj().Keys() {
				if v, ok := l.Obj().Get(name); ok && !o.HasOwn(name) {
					o.Define(name, v, 0)
				}
			}
		}
	}
	return ignition.With(nil, s)
}

// described is an object with these strings.
func (iso *Isolate) described(kv ...string) V {
	o := iso.newObj(iso.objProto)
	for i := 0; i < len(kv); i += 2 {
		o.Define(kv[i], str(kv[i+1]), value.DefaultFlags)
	}
	return value.FromObject(o)
}

func (m *wasmModule) importList(iso *Isolate) V {
	l := make([]V, len(m.m.Imports))
	for i, im := range m.m.Imports {
		l[i] = iso.described("module", im.Module, "name", im.Name, "kind", im.Kind.String())
	}
	return iso.array(l)
}

func (m *wasmModule) exportList(iso *Isolate) V {
	l := make([]V, len(m.m.Exports))
	for i, e := range m.m.Exports {
		l[i] = iso.described("name", e.Name, "kind", e.Kind.String())
	}
	return iso.array(l)
}

// ofWasm says whether f is a function of a module.
func (iso *Isolate) ofWasm(f V) bool {
	return iso.wasm != nil && f.Kind() == value.KindFunction && iso.wasm.byFn[f.Fn()] != nil
}
