package value

import "context"

// NativeNew implements a native constructor. newTarget is Undefined when the
// function is called without new.
type NativeNew func(ctx context.Context, newTarget Value, args []Value) (Value, error)

// Function represents a compiled JavaScript closure or a built-in function,
// with its multi-tier code slots.
type Function struct {
	Name       string
	NParams    int // the length property
	Source     string
	Bytecode   any // *ignition.BytecodeArray
	Sparkplug  any // *sparkplug.Code
	Maglev     any // *maglev.Code
	Turboshaft any // *turboshaft.Code
	Feedback   *FeedbackVector
	ClosureEnv *Env
	// Props holds the function's own properties and prototype. It is created
	// by Own the first time anyone looks: most closures are only called.
	Props       *Object
	Native      NativeFunc // non-nil for built-in functions
	New         NativeNew  // non-nil for built-in constructors
	Bound       *Bound     // non-nil for bound functions
	HomeObj     *Object    // object owning this method (for super.method)
	Fields      Value      // class constructor: function that defines instance fields, or Undefined
	LexicalThis Value

	IsArrow     bool
	IsAsync     bool
	IsGenerator bool
	IsMethod    bool // no prototype property, not a constructor
	IsClass     bool
	IsDerived   bool
	Strict      bool

	CurrentTier Tier
	DeoptReason string
}

// Bound is the state of a bound function.
type Bound struct {
	Target Value
	This   Value
	Args   []Value
}

// IsCtor reports whether the function can be used with new.
func (f *Function) IsCtor() bool {
	switch {
	case f == nil:
		return false
	case f.Bound != nil:
		return f.Bound.Target.IsConstructor()
	case f.Native != nil || f.New != nil:
		return f.New != nil
	}
	return !f.IsArrow && !f.IsMethod && !f.IsAsync && !f.IsGenerator
}

// Own returns the function's property object, creating it with length, name
// and prototype on first use.
func (f *Function) Own(tree *ShapeTree) *Object {
	if f.Props != nil {
		return f.Props
	}
	p := &Object{Tree: tree, Shape: tree.Root, Proto: tree.FuncProto, FnOwner: f}
	f.Props = p
	switch {
	case f.IsAsync && f.IsGenerator:
		p.Proto = tree.AsyncGenFuncProto
	case f.IsAsync:
		p.Proto = tree.AsyncFuncProto
	case f.IsGenerator:
		p.Proto = tree.GenFuncProto
	}
	p.Define("length", Smi(int32(f.NParams)), Configurable)
	p.Define("name", FromString(f.Name), Configurable)
	switch {
	case f.Native != nil || f.New != nil || f.Bound != nil:
	case f.IsGenerator:
		proto := tree.GenProto
		if f.IsAsync {
			proto = tree.AsyncGenProto
		}
		p.Define("prototype", FromObject(NewObject(tree, proto)), Writable)
	case f.IsCtor():
		proto := NewObject(tree, tree.ObjProto)
		proto.Define("constructor", FromFunc(f), HiddenFlags)
		fl := Writable
		if f.IsClass {
			fl = 0
		}
		p.Define("prototype", FromObject(proto), fl)
	}
	return p
}

// Object returns the object that holds v's own properties and prototype, or
// nil if v is a primitive.
func (v Value) Object(tree *ShapeTree) *Object {
	switch v.Kind {
	case KindObject:
		return v.Obj
	case KindArray:
		return v.Arr.Own()
	case KindFunction:
		return v.Fn.Own(tree)
	}
	return nil
}
