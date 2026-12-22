package value

// ScopeInfo describes the variables of an Env, for the code that has to find
// them by name: direct eval and with.
type ScopeInfo struct {
	Names  []string
	Consts []uint8 // 0 assignable, 1 const, 2 silently immutable (function's own name)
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
	With   Value            // object of a with statement, or Undefined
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
