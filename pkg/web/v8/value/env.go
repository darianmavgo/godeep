package value

import "context"

// ScopeInfo describes the variables of an Env, for the code that has to find
// them by name: direct eval and with.
type ScopeInfo struct {
	Names  []string
	Consts []uint8 // 0 assignable, 1 const, 2 silently immutable (function's own name), 3 using, 4 await using
	Holes  []bool  // starts uninitialized
	Func   bool    // var declarations of a direct eval go here
	Params bool    // holds parameters, which such a var may not redeclare
	Lex    []bool  // let, const or class: conflicts with a var of an eval
}

// Env is one frame of the scope chain: the variables of a scope that closures
// or eval can reach.
type Env struct {
	Parent *Env
	Slots  []Value
	Info   *ScopeInfo
	Dyn    map[string]Value // variables added by a direct eval
	With   *Value           // object of a with statement, or nil
}

// NewEnv creates an Env for info inside parent.
func NewEnv(parent *Env, info *ScopeInfo) *Env {
	e := &Env{Parent: parent, Info: info, Slots: make([]Value, len(info.Names))}
	for i, h := range info.Holes {
		if h {
			e.Slots[i].Kind = KindHole
		}
	}
	return e
}

// At returns the Env depth levels up.
func (e *Env) At(depth int32) *Env {
	for ; depth > 0; depth-- {
		e = e.Parent
	}
	return e
}

// Cell is a top-level let, const or class binding, shared by all scripts.
type Cell struct {
	V     Value // KindHole before initialization
	Const bool
}

// Ref returns the value that stands for the variable at p of another module.
func Ref(p *Value) Value { return Value{Kind: KindRef, Ref: &Object{Data: p}} }

// Deref returns the value of a variable whose slot holds v.
func (v Value) Deref() Value {
	if v.Kind == KindRef {
		return *v.Obj().Boxed()
	}
	return v
}

// Namespace is the Data of a module namespace object, which is Exotic.
type Namespace struct {
	Names []string // sorted
	Vars  map[string]*Value
	// Ready, if set, runs the module before the first use of a deferred
	// namespace.
	Ready func() error
}

// Named is the Data of an Exotic object some of whose properties are found by
// name when they are asked for, such as the elements of a page that are
// properties of its window.
type Named struct {
	Get func(ctx context.Context, name string) (v Value, ok bool, err error)
}
