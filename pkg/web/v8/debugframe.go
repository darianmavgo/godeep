package v8

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// DebugFrame is a function that runs while the script has stopped (V8's
// src/debug/debug-scopes.cc and debug-evaluate.cc).
type DebugFrame struct {
	Frame
	Call *ignition.CallInfo
	d    *Debugger
	info *ignition.DebugInfo
	wasm *wasmPlace // for a function of a module

	fixed bool // it can't begin again
}

// Frames are the functions of the page that run, and those of other frames that have led to
// them, the innermost first.
func (d *Debugger) Frames() (l []*DebugFrame) {
	resumes := false
	w := walk{d.iso, d.at, d.iso.came}
	for w.cross(); w.c != nil; w.up() {
		c, of := w.c, d
		if w.iso != d.iso { // of another frame, whose scripts have called this one's
			if of = w.iso.dbg; of == nil { // it has gone, and runs to its end
				of = &Debugger{iso: w.iso, scripts: map[*Script]*debugScript{}}
			}
		}
		if in, _ := w.iso.wasmSites(c); len(in) > 0 {
			for i, x := range w.iso.framesOf(in) {
				l = append(l, &DebugFrame{Frame: x, Call: c, d: of, wasm: in[i].wasm, fixed: true})
			}
		}
		if ba := codeOf(c); ba != nil && !ba.Internal() {
			resumes = resumes || ba.IsAsync || ba.IsGenerator
			f := of.frame(c)
			f.fixed = resumes || c.Ctor || ba.IsClass || of != d
			l = append(l, f)
		}
	}
	return l
}

func (d *Debugger) frame(c *ignition.CallInfo) *DebugFrame {
	f := &DebugFrame{Call: c, d: d, info: d.info(codeOf(c))}
	sites := []callSite{{fn: c.Fn, pc: c.PC, this: c.This, ctor: c.Ctor, index: -1}}
	if l := d.iso.framesOf(sites); len(l) > 0 {
		f.Frame = l[0]
	}
	if f.Name() == "" || codeOf(c).Name == "<script>" || codeOf(c).Name == "eval" {
		f.Function = ""
	}
	switch ba := codeOf(c); {
	case ba.Part:
		f.Function = "<static_initializer>"
	case ba.Name == "anonymous" && ba.Src() != nil && ba.Src().Of != nil && ba.Start() <= 1:
		f.Function = "" // what new Function made
	}
	if f.info != nil {
		// Where a statement begins, not what in it an error would name.
		if b := breakAt(f.info, c.PC); b != nil && c == d.at {
			p := placeAt(f.Script, b.At)
			f.Line, f.Column = p.Line, p.Column
		}
	}
	return f
}

// Name is the function's.
func (f *DebugFrame) Name() string { return f.Function }

// Start is where the function begins, at its parameters.
func (f *DebugFrame) Start() Spot {
	if f.wasm != nil {
		return Spot{Column: f.wasm.start()}
	}
	if f.info == nil {
		return Spot{f.Line, f.Column}
	}
	return placeAt(f.Script, f.info.From)
}

// Realm is the one of the function.
func (f *DebugFrame) Realm() *value.Intrinsics { return f.Script.Realm }

// This is what the function was called on. It is undefined for an arrow function that
// doesn't use it.
func (f *DebugFrame) This() V {
	if f.wasm != nil {
		return value.Undefined()
	}
	if ba := codeOf(f.Call); ba.IsArrow {
		if f.info != nil && f.info.Bindless() {
			return value.Undefined()
		}
		_, env, _ := f.Call.Frame()
		if env == nil {
			env = f.Call.Fn.ClosureEnv
		}
		for ; env != nil; env = env.Parent {
			if env.Info != nil {
				if i := slices.Index(env.Info.Names, ".this"); i >= 0 {
					return shown(env.Slots[i].Deref())
				}
			}
		}
		return value.Undefined()
	}
	if v := f.Call.This; v.Kind() != value.KindHole && !codeOf(f.Call).Strict {
		f.Call.This = ignition.CoerceThis(f.d.iso, v) // once: a string gets one object for the whole call
		return f.Call.This
	}
	return shown(f.bound())
}

// bound is the function's this, a hole before super() has given it one.
func (f *DebugFrame) bound() V {
	v := f.Call.This
	if v.Kind() != value.KindHole {
		return v
	}
	levels, _, regs := f.levels()
	for _, x := range levels {
		for _, s := range x.Slots {
			if s.Name == ".this" {
				return s.Get(regs)
			}
		}
	}
	return v
}

func shown(v V) V {
	if v.Kind() == value.KindHole {
		return value.Undefined()
	}
	return v
}

// Returns is what the function returns, if it has stopped where it does.
func (f *DebugFrame) Returns() (V, bool) {
	if !f.AtReturn() {
		return V{}, false
	}
	return f.Call.Result(), true
}

// AtReturn reports whether the function is about to return.
func (f *DebugFrame) AtReturn() bool {
	if f.info == nil {
		return false
	}
	b := breakAt(f.info, f.Call.PC)
	return b != nil && b.Kind == ignition.BreakReturn
}

// SetReturn has it return v.
func (f *DebugFrame) SetReturn(v V) bool {
	if !f.AtReturn() {
		return false
	}
	f.Call.SetResult(v)
	return true
}

// CanRestart reports whether the function can begin again.
func (f *DebugFrame) CanRestart() bool {
	_, _, ok := f.Call.Frame()
	return ok && !f.fixed && f.wasm == nil && f.info != nil
}

// FrameScope is a scope that the function sees.
type FrameScope struct {
	Scope
	Script   *Script
	From, To Spot // of a scope of a script that is known
	Placed   bool
	Empty    bool // it has no variables
	Gone     bool // none of them has a value that can be had

	level *ignition.Level
	f     *DebugFrame
}

func visible(name string) bool {
	return name != "" && name[0] != '.' && name[0] != '*' && name[0] != '#'
}

func (f *DebugFrame) levels() ([]ignition.Level, *value.Env, []V) {
	regs, env, ok := f.Call.Frame()
	if !ok || f.info == nil {
		return nil, f.Call.Fn.ClosureEnv, nil
	}
	l, outer := f.info.Levels(f.Call.PC, env, true)
	return l, outer, regs
}

// Scopes are those that the function sees, the innermost first (ScopeIterator).
func (f *DebugFrame) Scopes(in *Inspector) (l []FrameScope) {
	if f.wasm != nil {
		l = []FrameScope{{Scope: in.wasmScope(f.wasm.in), f: f}}
		if locals, stack, ok := f.wasm.own(in); ok {
			o := value.NewObject(in.shapes, nil)
			o.Define("stack", stack, value.Enumerable)
			l = append([]FrameScope{{Scope: Scope{Type: "wasm-expression-stack", Object: value.FromObject(o)}, f: f}, {Scope: Scope{Type: "local", Object: locals}, f: f}}, l...)
		}
		return l
	}
	regs, env, ok := f.Call.Frame()
	if !ok || f.info == nil {
		env = f.Call.Fn.ClosureEnv
		ok = f.Call.PC < 0 // a constructor whose fields are made has not begun
	}
	i, src, pc := f.info, f.Script, f.Call.PC
	for own := true; i != nil && ok; own = false {
		var levels []ignition.Level
		levels, env = i.Levels(pc, env, false)
		if own {
			if levels = f.left(levels); codeOf(f.Call).Part {
				levels = inPart(levels)
			}
		}
		for n := range levels {
			x := &levels[n]
			x.Outer = x.Outer || !own
			if s, ok := f.scopeOf(in, src, x, regs); ok {
				l = append(l, s)
			}
		}
		if src.Caller == nil {
			break
		}
		i, pc, src = f.d.info(src.Caller), src.CallerPC, src.Caller.Src()
	}
	for _, s := range in.ScopesOf(env) {
		l = append(l, FrameScope{Scope: s, f: f})
	}
	return l
}

// inPart are the levels that a static block sees: its own variables are those of a block in
// the function that makes the static fields.
func inPart(levels []ignition.Level) []ignition.Level {
	i := slices.IndexFunc(levels, func(x ignition.Level) bool { return x.Body })
	if i < 0 {
		return levels
	}
	if j := slices.IndexFunc(levels[i+1:], func(x ignition.Level) bool { return x.Body }); j >= 0 {
		levels[i+1+j].Local = true
	}
	if levels[i].Leaks = true; !slices.ContainsFunc(levels[i].Slots, func(s ignition.Slot) bool { return visible(s.Name) }) {
		levels = slices.Delete(levels, i, i+1)
	}
	return levels
}

// left are the levels without the blocks that a function has left which returns.
func (f *DebugFrame) left(levels []ignition.Level) []ignition.Level {
	if f.AtReturn() {
		for len(levels) > 1 && !levels[0].Body {
			levels = levels[1:]
		}
	}
	return levels
}

// privateNames are the names that begin with # in the classes that the function is in, or
// nil if it isn't in one.
func (f *DebugFrame) privateNames() (names []string) {
	_, env, ok := f.Call.Frame()
	i, src, pc := f.info, f.Script, f.Call.PC
	for i != nil && ok {
		var levels []ignition.Level
		levels, env = i.Levels(pc, env, false)
		for _, x := range levels {
			if x.Kind == ast.ScopeClass && names == nil {
				names = []string{}
			}
			for _, v := range x.Slots {
				if v.Name != "" && v.Name[0] == '#' {
					names = append(names, v.Name)
				}
			}
		}
		if src.Caller == nil {
			break
		}
		i, pc, src = f.d.info(src.Caller), src.CallerPC, src.Caller.Src()
	}
	return names
}

func (f *DebugFrame) scopeOf(in *Inspector, src *Script, x *ignition.Level, regs []V) (s FrameScope, ok bool) {
	s = FrameScope{level: x, f: f, Script: src, Placed: true}
	s.From, s.To = placeAt(src, x.From), placeAt(src, x.To)
	if !x.Outer || x.Local {
		s.Name = f.Name()
	} else if x.Named {
		s.Name = x.Of
	}
	if x.Kind == ast.ScopeWith {
		if x.Env == nil {
			s.Type, s.Object, s.Gone = "with", value.FromObject(value.NewObject(in.shapes, nil)), true
			return s, true
		}
		s.Type, s.Object, s.env = "with", *x.Env.With, x.Env
		return s, true
	}
	switch {
	case x.Top:
		if s.From, s.To = placeAt(src, 0), placeAt(src, len(src.Text)); src.Module {
			s.Type, s.Name = "module", ""
		} else if !src.FromEval {
			return s, false
		} else if s.Type = "eval"; x.Outer {
			s.Type = "closure"
		}
	case x.Leaks:
		s.Type = "block"
	case x.Local:
		s.Type = "local"
	case x.Body && x.Outer:
		s.Type = "closure"
	case x.Body:
		s.Type = "local"
	case x.Kind == ast.ScopeCatch:
		s.Type = "catch"
	default:
		s.Type = "block"
	}
	o := value.NewObject(in.shapes, nil)
	n, there := 0, false
	put := func(name string, v V) {
		if !visible(name) {
			return
		}
		if n++; v.Kind() != value.KindHole {
			there = true
			o.Set(name, v)
			return
		}
		in.lacks(o, name)
	}
	for i := range x.Slots {
		put(x.Slots[i].Name, x.Slots[i].Get(regs))
	}
	if x.Env != nil {
		for _, name := range slices.Sorted(maps.Keys(x.Env.Dyn)) {
			put(name, x.Env.Dyn[name].Deref())
		}
	}
	if n == 0 && x.Top && !src.Module {
		return s, false
	}
	s.Empty, s.Gone = n == 0, n > 0 && !there
	s.Object = value.FromObject(o)
	return s, true
}

// lacks has o, the variables of a scope, show that name has no value yet.
func (iso *Isolate) lacks(o *value.Object, name string) {
	no := func(Ctx, V, []V) (V, error) {
		return V{}, iso.ThrowError("ReferenceError", fmt.Sprintf("Cannot access '%s' from debugger", name))
	}
	iso.accessor(o, name, name, no, no)
	a := o.Slots[o.Shape.Lookup(name)]
	a.Acc().Unavailable = true
	o.Define(name, a, value.Configurable|value.Enumerable|value.AccessorProp)
}

// Set gives a variable of the scope another value. It is false if there is none, or if that
// has no value yet.
func (s *FrameScope) Set(ctx Ctx, name string, v V) bool {
	switch s.Type {
	case "with", "global":
		o := s.Object
		if o.Kind() != value.KindObject {
			return false
		}
		if ok, err := ignition.Has(ctx, s.f.d.iso, o, name); err != nil || !ok {
			return false
		}
		return ignition.Put(ctx, s.f.d.iso, o, name, v) == nil
	case "script":
		c := s.f.d.iso.cells[name]
		if c == nil || c.V.Kind() == value.KindHole {
			return false
		}
		c.V = v
		return true
	}
	if s.level != nil {
		regs, _, _ := s.f.Call.Frame()
		for i := range s.level.Slots {
			if x := &s.level.Slots[i]; x.Name == name {
				return x.Get(regs).Kind() != value.KindHole && x.Set(regs, v)
			}
		}
		if e := s.level.Env; e != nil { // what eval has declared
			if _, ok := e.Dyn[name]; ok {
				e.Dyn[name] = v
				return true
			}
		}
		return false
	}
	for e := s.env; e != nil && e.Info != nil; e = e.Parent {
		if i := slices.Index(e.Info.Names, name); i >= 0 {
			x := ignition.Slot{Env: e, Index: i}
			return x.Get(nil).Kind() != value.KindHole && x.Set(nil, v)
		}
		if _, ok := e.Dyn[name]; ok {
			e.Dyn[name] = v
			return true
		}
		if e.Info.Kind != value.ModuleScope { // which has several
			break
		}
	}
	return false
}

// typedThis is evalThis for code typed where a function has stopped.
var typedThis = &value.ScopeInfo{Names: []string{".this"}, Consts: []uint8{1}, Holes: []bool{false}, Lex: []bool{false}, Typed: true}

// scope makes the Envs that code sees which runs in place of the function's next
// instruction, or in one of its scopes, and what writes changed variables back.
func (f *DebugFrame) scope(in *FrameScope) (env *value.Env, back func()) {
	if f.wasm != nil {
		return f.wasm.scope(&Inspector{Isolate: f.d.iso}), func() {}
	}
	levels, env, regs := f.levels()
	switch {
	case in == nil:
		levels = f.left(levels)
		if f.info != nil && regs != nil {
			env = f.info.Around(f.Call.PC, env, nil)
		}
	case in.level == nil:
		levels, env = nil, in.env
	case in.level.Outer:
		if levels = nil; in.Script == f.Script && f.info != nil && !in.level.Top {
			env = f.info.Around(f.Call.PC, env, in.level)
		} else {
			env = in.level.Rest
		}
	case f.info != nil && regs != nil:
		env = f.info.Around(f.Call.PC, env, nil)
		if i := slices.IndexFunc(levels, func(x ignition.Level) bool {
			return x.Kind == in.level.Kind && x.From == in.level.From && x.To == in.level.To
		}); i > 0 {
			levels = levels[i:]
		}
	}
	type shadow struct {
		e    *value.Env
		l    *ignition.Level
		slot []int
	}
	var shadows []shadow
	ba := codeOf(f.Call)
	this := f.This()
	if !ba.IsArrow && f.bound().Kind() == value.KindHole {
		this = value.Hole()
	}
	if len(levels) == 0 {
		env = value.NewEnv(env, typedThis)
		env.Slots[0] = this
	}
	hides := slices.ContainsFunc(levels, func(x ignition.Level) bool {
		return x.Body && slices.ContainsFunc(x.Slots, func(s ignition.Slot) bool { return s.Name == "arguments" })
	})
	module := f.Script != nil && f.Script.Module
	for i := len(levels) - 1; i >= 0; i-- {
		x := &levels[i]
		if x.Env != nil {
			c := *x.Env
			if c.Parent = env; c.Info != nil && !(module && x.Top) {
				info := *c.Info
				info.Typed, c.Info = true, &info
			}
			env = &c
		}
		if x.Body {
			has := env != nil && env.Info != nil && slices.Contains(env.Info.Names, ".this")
			if !has {
				env = value.NewEnv(env, typedThis)
				env.Slots[0] = this
			}
		}
		info := &value.ScopeInfo{Typed: true}
		if module && x.Top {
			info.Typed, info.Kind = false, value.ModuleScope
		}
		var vals []V
		var slot []int
		add := func(name string, v V, readonly uint8, from int) {
			info.Names = append(info.Names, name)
			info.Consts = append(info.Consts, readonly)
			info.Holes = append(info.Holes, false)
			info.Lex = append(info.Lex, false)
			vals, slot = append(vals, v), append(slot, from)
		}
		args := hides
		for n := range x.Slots {
			s := &x.Slots[n]
			args = args || s.Name == "arguments"
			if s.Env == nil && s.Name != ".this" {
				ro := uint8(0)
				if s.Const {
					ro = 1
				}
				add(s.Name, s.Get(regs), ro, n)
			}
		}
		if x.Body && !args && !ba.IsArrow && !f.info.Top {
			if v, ok := f.Call.Arguments(f.d.iso); ok {
				add("arguments", v, 0, -1)
			}
		}
		if len(vals) > 0 {
			env = value.NewEnv(env, info)
			copy(env.Slots, vals)
			shadows = append(shadows, shadow{env, x, slot})
		}
	}
	return env, func() {
		for _, s := range shadows {
			for i, n := range s.slot {
				if n >= 0 {
					s.l.Slots[n].Set(regs, s.e.Slots[i].Deref())
				}
			}
		}
	}
}

// Eval runs src as if it stood where the function has stopped. ready, if not nil, is
// called with the script before it runs.
func (f *DebugFrame) Eval(ctx Ctx, src string, ready func(*Script)) (V, error) {
	return f.EvalIn(ctx, src, nil, ready)
}

// EvalIn is Eval in one of the function's scopes, as if src stood there.
func (f *DebugFrame) EvalIn(ctx Ctx, src string, in *FrameScope, ready func(*Script)) (v V, err error) {
	iso := f.d.iso
	defer iso.contain(iso.depth, &err)
	defer iso.use(ctx)()
	defer iso.EnterRealm(iso.EnterRealm(f.Realm()))
	opts := iso.parseOptions()
	opts.Eval, opts.Function, opts.Strict, opts.PrivateEnv = true, true, false, true // sloppy, whatever the function is
	opts.Private, opts.Paused = f.privateNames(), true
	opts.Meta = f.Script != nil && (f.Script.Module || f.Script.MetaOf != nil)
	prog, err := ast.ParseWith(src, opts)
	if err != nil {
		var se *ast.SyntaxError
		if errors.As(err, &se) {
			return V{}, iso.syntaxErrorIn(err, "", iso.mistaken(src, "", 0, 0, false))
		}
		return V{}, err
	}
	code := ignition.CompileScript(prog, "", opts)
	code.Name = "eval"
	s := code.Src()
	s.FromEval, s.Typed, s.Opts, s.EvalOrigin = true, true, opts, iso.evalOrigin()
	if opts.Meta {
		if s.MetaOf = f.Script; f.Script.MetaOf != nil {
			s.MetaOf = f.Script.MetaOf
		}
	}
	iso.adopt(code)
	if ready != nil {
		ready(s)
	}
	env, back := f.scope(in)
	defer back()
	return iso.runTyped(ctx, ignition.NewClosure(code, env), f.This())
}
