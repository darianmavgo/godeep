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
	Kind   ScopeKind
	Of     string // the name of the function it is in, for tools
	Typed  bool   // made for code typed while a function has stopped (IsDebugEvaluateScope)
	Gone   bool   // has the names that such code can't reach: nothing kept their values
}

// ScopeKind is what makes a scope, for tools.
type ScopeKind uint8

const (
	BlockScope ScopeKind = iota
	FunctionScope
	CatchScope
	ModuleScope
	EvalScope
)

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
	e := makeEnv(len(info.Names))
	e.Parent, e.Info = parent, info
	for i, h := range info.Holes {
		if h {
			e.Slots[i] = Hole()
		}
	}
	return e
}

// makeEnv makes an Env with n slots, in one piece if there are few.
func makeEnv(n int) *Env {
	switch n {
	case 1:
		e := &struct {
			Env
			s [1]Value
		}{}
		e.Slots = e.s[:]
		return &e.Env
	case 2:
		e := &struct {
			Env
			s [2]Value
		}{}
		e.Slots = e.s[:]
		return &e.Env
	case 3, 4:
		e := &struct {
			Env
			s [4]Value
		}{}
		e.Slots = e.s[:n:n]
		return &e.Env
	}
	return &Env{Slots: make([]Value, n)}
}

// Copy returns a copy of e with slots of its own.
func (e *Env) Copy() *Env {
	c := makeEnv(len(e.Slots))
	s := c.Slots
	copy(s, e.Slots)
	*c = *e
	c.Slots = s
	return c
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
	Repl  bool // of a script typed at a console: the next one may declare it again
	Order int32
}

// Ref returns the value that stands for the variable at p of another module.
func Ref(p *Value) Value { return Value{FromObject(&Object{Data: p}).p, tag(KindRef)} }

// Deref returns the value of a variable whose slot holds v.
func (v Value) Deref() Value {
	if v.Kind() == KindRef {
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
	// Deferred is set on the namespace of import defer. "then" is not an
	// export of that namespace, even after the module has run.
	Deferred bool
}

// Named is the Data of an Exotic object some of whose properties are found by
// name when they are asked for, such as the elements of a page that are
// properties of its window.
type Named struct {
	Get func(ctx context.Context, name string) (v Value, ok bool, err error)
}

// LegacyKey is the property of an Exotic object that holds an object whose
// Data is its Legacy. Scripts can't see it.
const LegacyKey = privatePrefix + "legacy"

// Legacy finds the elements that a form or a select has as its properties,
// before those it has as any object does.
type Legacy struct {
	Iface string
	Off   func() bool // who asks sees only the ordinary properties
	Len   func(ctx context.Context, o *Object) (int, error)
	At    func(ctx context.Context, o *Object, i int) (Value, error)
	Set   func(ctx context.Context, o *Object, i int, v Value) error             // may be nil
	Get   func(ctx context.Context, o *Object, name string) (Value, bool, error) // may be nil
}
