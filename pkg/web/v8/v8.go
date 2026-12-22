// Package v8 implements a pure-Go, zero-unsafe, 4-tier JavaScript execution
// pipeline modeled on Chromium V8:
//
//	Tier 0: Ignition   (accumulator+register bytecode compiler & profiling interpreter)
//	Tier 1: Sparkplug  (single-pass non-optimizing baseline compiler + OSR entry)
//	Tier 2: Maglev     (feedback-guided CFG/SSA optimizing compiler + exact deopt)
//	Tier 3: Turboshaft (CFG-SSA optimizer: Loop Phi unboxing, constant folding,
//	                    GVN, LICM, Escape Analysis/scalar replacement, DCE,
//	                    unboxed execution + ARM64/AMD64 machine code lowering)
package v8

import (
	"context"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/codegen"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/sparkplug"
	"godeep/pkg/web/v8/turboshaft"
	"godeep/pkg/web/v8/value"
)

// TierConfig controls invocation and loop-tick thresholds for tier-up.
type TierConfig struct {
	SparkplugThreshold  int
	MaglevThreshold     int
	TurboshaftThreshold int
	OSRLoopThreshold    int
	MaxDeoptsBeforePin  int
}

// DefaultTierConfig returns V8-style tier-up thresholds tuned for responsive
// promotion across Ignition -> Sparkplug -> Maglev -> Turboshaft.
func DefaultTierConfig() TierConfig {
	return TierConfig{
		SparkplugThreshold:  8,
		MaglevThreshold:     32,
		TurboshaftThreshold: 128,
		OSRLoopThreshold:    256,
		MaxDeoptsBeforePin:  3,
	}
}

// Isolate is an isolated pure-Go V8 JavaScript execution instance with its own
// Hidden Class (Shape) tree, global object, prototypes, call stack, and 4-tier pipeline.
type Isolate struct {
	shapes       *value.ShapeTree
	global       *value.Object
	objProto     *value.Object
	arrProto     *value.Object
	strProto     *value.Object
	numProto     *value.Object
	boolProto    *value.Object
	bigIntProto  *value.Object
	funcProto    *value.Object
	errProto     *value.Object
	errProtos    map[string]*value.Object
	mapProto     *value.Object
	setProto     *value.Object
	weakMapProto *value.Object
	weakSetProto *value.Object
	regExpProto  *value.Object
	promiseProto *value.Object
	dateProto    *value.Object
	abProto      *value.Object
	dvProto      *value.Object
	taProto      *value.Object
	taProtos     map[string]*value.Object
	symProto     *value.Object
	nextSymID    uint64
	wellKnownSym map[string]*value.Symbol
	globalSymFor map[string]*value.Symbol
	microtasks   []func(context.Context)
	cfg          TierConfig
	callStack    []string
	Console      []string
	OSRCount     int
}

// NewIsolate creates a fresh V8 Isolate with standard ECMAScript builtins registered.
func NewIsolate(cfg TierConfig) *Isolate {
	if cfg.SparkplugThreshold <= 0 {
		cfg = DefaultTierConfig()
	}
	shapes := value.NewShapeTree()
	objProto := value.NewObject(shapes, nil)
	arrProto := value.NewObject(shapes, objProto)
	strProto := value.NewObject(shapes, objProto)
	numProto := value.NewObject(shapes, objProto)
	boolProto := value.NewObject(shapes, objProto)
	bigIntProto := value.NewObject(shapes, objProto)
	funcProto := value.NewObject(shapes, objProto)
	errProto := value.NewObject(shapes, objProto)
	mapProto := value.NewObject(shapes, objProto)
	setProto := value.NewObject(shapes, objProto)
	weakMapProto := value.NewObject(shapes, objProto)
	weakSetProto := value.NewObject(shapes, objProto)
	regExpProto := value.NewObject(shapes, objProto)
	promiseProto := value.NewObject(shapes, objProto)
	dateProto := value.NewObject(shapes, objProto)
	abProto := value.NewObject(shapes, objProto)
	dvProto := value.NewObject(shapes, objProto)
	taProto := value.NewObject(shapes, objProto)
	symProto := value.NewObject(shapes, objProto)
	global := value.NewObject(shapes, objProto)

	iso := &Isolate{
		shapes:       shapes,
		global:       global,
		objProto:     objProto,
		arrProto:     arrProto,
		strProto:     strProto,
		numProto:     numProto,
		boolProto:    boolProto,
		bigIntProto:  bigIntProto,
		funcProto:    funcProto,
		errProto:     errProto,
		errProtos:    make(map[string]*value.Object),
		mapProto:     mapProto,
		setProto:     setProto,
		weakMapProto: weakMapProto,
		weakSetProto: weakSetProto,
		regExpProto:  regExpProto,
		promiseProto: promiseProto,
		dateProto:    dateProto,
		abProto:      abProto,
		dvProto:      dvProto,
		taProto:      taProto,
		taProtos:     make(map[string]*value.Object),
		symProto:     symProto,
		wellKnownSym: make(map[string]*value.Symbol),
		globalSymFor: make(map[string]*value.Symbol),
		cfg:          cfg,
	}
	iso.installBuiltins()
	return iso
}

func (iso *Isolate) Shapes() *value.ShapeTree  { return iso.shapes }
func (iso *Isolate) Global() *value.Object     { return iso.global }
func (iso *Isolate) ArrayProto() *value.Object { return iso.arrProto }
func (iso *Isolate) ObjectProto() *value.Object { return iso.objProto }
func (iso *Isolate) StringProto() *value.Object { return iso.strProto }
func (iso *Isolate) NumberProto() *value.Object { return iso.numProto }
func (iso *Isolate) BoolProto() *value.Object   { return iso.boolProto }
func (iso *Isolate) BigIntProto() *value.Object { return iso.bigIntProto }
func (iso *Isolate) FuncProto() *value.Object   { return iso.funcProto }

// RegisterHostFunc binds a Go host function directly onto the Isolate's global object,
// callable from Ignition, Sparkplug, Maglev, and Turboshaft.
func (iso *Isolate) RegisterHostFunc(name string, fn value.NativeFunc) {
	iso.global.Set(name, value.FromNative(fn))
}

// SetGlobal sets a property on the Isolate's global object.
func (iso *Isolate) SetGlobal(name string, v value.Value) {
	iso.global.Set(name, v)
}

// GetGlobal retrieves a property from the Isolate's global object.
func (iso *Isolate) GetGlobal(name string) (value.Value, bool) {
	return iso.global.Get(name)
}

// FormatStack builds a V8-formatted stack trace string from the active call stack.
func (iso *Isolate) FormatStack(name, msg string) string {
	var b strings.Builder
	if name != "" && msg != "" {
		fmt.Fprintf(&b, "%s: %s", name, msg)
	} else if name != "" {
		b.WriteString(name)
	} else {
		b.WriteString(msg)
	}
	for i := len(iso.callStack) - 1; i >= 0; i-- {
		frame := iso.callStack[i]
		if frame == "" || frame == "<script>" {
			b.WriteString("\n    at <script>")
		} else {
			fmt.Fprintf(&b, "\n    at %s (<script>)", frame)
		}
	}
	return b.String()
}

// MakeError constructs a JS Error (or TypeError/ReferenceError/RangeError/SyntaxError)
// object with a V8-formatted `.stack` trace.
func (iso *Isolate) MakeError(name, msg string) value.Value {
	if name == "" {
		name = "Error"
	}
	proto := iso.errProtos[name]
	if proto == nil {
		proto = iso.errProto
	}
	obj := value.NewObject(iso.shapes, proto)
	obj.IsError = true
	obj.Set("name", value.FromString(name))
	obj.Set("message", value.FromString(msg))
	obj.DefineProperty("stack", value.PropDesc{
		HasValue:     true,
		Value:        value.FromString(iso.FormatStack(name, msg)),
		Writable:     true,
		Enumerable:   false,
		Configurable: true,
	})
	return value.FromObject(obj)
}

// Eval parses, compiles to Ignition bytecode, and executes JavaScript source.
func (iso *Isolate) Eval(ctx context.Context, src string) (value.Value, error) {
	prog, err := ast.Parse(src)
	if err != nil {
		return value.Undefined(), fmt.Errorf("parse: %w", err)
	}
	ba, err := ignition.CompileProgram(prog)
	if err != nil {
		return value.Undefined(), fmt.Errorf("compile: %w", err)
	}
	scriptFn := &value.Function{
		Name:     "<script>",
		Bytecode: ba,
		Feedback: value.NewFeedbackVector(ba.NumBinaryFB, ba.NumCompareFB, ba.NumPropFB, ba.NumCallFB),
	}
	iso.callStack = append(iso.callStack, "<script>")
	defer func() {
		if len(iso.callStack) > 0 {
			iso.callStack = iso.callStack[:len(iso.callStack)-1]
		}
	}()
	return ignition.Run(ctx, iso, scriptFn, value.FromObject(iso.global), nil)
}

// EvalInScope evaluates JavaScript source inside an explicit `this` and lexical/with Env
// (used for direct eval() inside `with (realmScope)`).
func (iso *Isolate) EvalInScope(ctx context.Context, src string, this value.Value, env *value.Env) (value.Value, error) {
	prog, err := ast.Parse(src)
	if err != nil {
		return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", err.Error())}
	}
	ba, err := ignition.CompileProgram(prog)
	if err != nil {
		return value.Undefined(), &ignition.JSException{Val: iso.MakeError("SyntaxError", err.Error())}
	}
	scriptFn := &value.Function{
		Name:       "<eval>",
		Bytecode:   ba,
		ClosureEnv: env,
		Feedback:   value.NewFeedbackVector(ba.NumBinaryFB, ba.NumCompareFB, ba.NumPropFB, ba.NumCallFB),
	}
	iso.callStack = append(iso.callStack, "<eval>")
	defer func() {
		if len(iso.callStack) > 0 {
			iso.callStack = iso.callStack[:len(iso.callStack)-1]
		}
	}()
	return ignition.Run(ctx, iso, scriptFn, this, nil)
}

// LookupFunction looks up a top-level global JS function by name.
func (iso *Isolate) LookupFunction(name string) (*value.Function, bool) {
	v, ok := iso.global.Get(name)
	if !ok || v.Kind != value.KindFunction || v.Fn == nil {
		return nil, false
	}
	return v.Fn, true
}

// EmitMachineCode lowers a Turboshaft-compiled function to native ARM64 or
// AMD64 machine code bytes and disassembly.
func (iso *Isolate) EmitMachineCode(fn *value.Function, arch string) (*codegen.MachineCode, error) {
	if fn == nil {
		return nil, fmt.Errorf("v8: nil function")
	}
	ts, ok := fn.Turboshaft.(*turboshaft.Code)
	if !ok || ts == nil {
		ba, ok := fn.Bytecode.(*ignition.BytecodeArray)
		if !ok || ba == nil {
			return nil, fmt.Errorf("v8: function has no bytecode")
		}
		var err error
		ts, err = turboshaft.Compile(ba, fn.Feedback)
		if err != nil {
			return nil, err
		}
		fn.Turboshaft = ts
	}
	switch strings.ToLower(arch) {
	case "arm64", "aarch64":
		return codegen.LowerTurboshaftARM64(ts.Graph), nil
	case "amd64", "x86_64", "x64":
		return codegen.LowerTurboshaftAMD64(ts.Graph), nil
	default:
		return nil, fmt.Errorf("v8: unsupported arch %q", arch)
	}
}

// Call invokes a JS or native function, automatically managing tier-up across
// Ignition -> Sparkplug -> Maglev -> Turboshaft based on FeedbackVector counts.
func (iso *Isolate) Call(ctx context.Context, callee, this value.Value, args []value.Value) (value.Value, error) {
	if err := ctx.Err(); err != nil {
		return value.Undefined(), err
	}
	switch callee.Kind {
	case value.KindNative:
		return callee.Nat(ctx, this, args)
	case value.KindFunction:
		fn := callee.Fn
		if fn == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "callee is nil")}
		}
		if fn.Native != nil {
			return fn.Native(ctx, this, args)
		}
		return iso.callJS(ctx, fn, this, args)
	case value.KindObject:
		if callee.Obj != nil && callee.Obj.ProxyData != nil {
			px := callee.Obj.ProxyData
			if px.Revoked {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot perform 'apply' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("apply"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					argsArr := value.FromArray(value.NewArray(append([]value.Value(nil), args...), iso.arrProto))
					return iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, this, argsArr})
				}
			}
			return iso.Call(ctx, px.Target, this, args)
		}
		return value.Undefined(), &ignition.JSException{
			Val: iso.MakeError("TypeError", fmt.Sprintf("%s is not a function", callee.ToString())),
		}
	default:
		return value.Undefined(), &ignition.JSException{
			Val: iso.MakeError("TypeError", fmt.Sprintf("%s is not a function", callee.ToString())),
		}
	}
}

// Construct implements `new callee(...args)` and `Reflect.construct(callee, args, newTarget)`.
func (iso *Isolate) Construct(ctx context.Context, callee value.Value, args []value.Value, newTarget value.Value) (value.Value, error) {
	if err := ctx.Err(); err != nil {
		return value.Undefined(), err
	}
	if newTarget.Kind == value.KindUndefined {
		newTarget = callee
	}
	// Proxy construct trap
	if callee.Kind == value.KindObject && callee.Obj != nil && callee.Obj.ProxyData != nil {
		px := callee.Obj.ProxyData
		if px.Revoked {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot perform 'construct' on a proxy that has been revoked")}
		}
		if px.Handler != nil {
			if trap, ok := px.Handler.Get("construct"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
				argsArr := value.FromArray(value.NewArray(append([]value.Value(nil), args...), iso.arrProto))
				return iso.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, argsArr, newTarget})
			}
		}
		return iso.Construct(ctx, px.Target, args, newTarget)
	}
	if callee.Kind != value.KindFunction && callee.Kind != value.KindNative {
		return value.Undefined(), &ignition.JSException{
			Val: iso.MakeError("TypeError", callee.ToString()+" is not a constructor"),
		}
	}
	var proto *value.Object
	ntTarget := newTarget
	if ntTarget.Kind == value.KindObject && ntTarget.Obj != nil && ntTarget.Obj.ProxyData != nil {
		ntTarget = ntTarget.Obj.ProxyData.Target
	}
	if ntTarget.Kind == value.KindFunction && ntTarget.Fn != nil {
		proto = ntTarget.Fn.Proto
	}
	if proto == nil && callee.Kind == value.KindFunction && callee.Fn != nil {
		proto = callee.Fn.Proto
	}
	if proto == nil {
		proto = iso.objProto
	}
	inst := value.FromObject(value.NewObject(iso.shapes, proto))
	var res value.Value
	var err error
	if callee.Kind == value.KindFunction && callee.Fn != nil && callee.Fn.Native == nil {
		res, err = iso.callJSWithTarget(ctx, callee.Fn, inst, args, newTarget)
	} else {
		res, err = iso.Call(ctx, callee, inst, args)
	}
	if err != nil {
		return value.Undefined(), err
	}
	if res.Kind == value.KindObject || res.Kind == value.KindArray || res.Kind == value.KindFunction {
		if proto != nil && res.Kind == value.KindObject && res.Obj != nil && newTarget.Kind != value.KindUndefined && !value.StrictEqual(newTarget, callee) {
			res.Obj.Proto = proto
		}
		return res, nil
	}
	return inst, nil
}

func (iso *Isolate) callJS(ctx context.Context, fn *value.Function, this value.Value, args []value.Value) (value.Value, error) {
	return iso.callJSWithTarget(ctx, fn, this, args, value.Undefined())
}

func (iso *Isolate) callJSWithTarget(ctx context.Context, fn *value.Function, this value.Value, args []value.Value, newTarget value.Value) (value.Value, error) {
	frameName := fn.Name
	if frameName == "" {
		frameName = "<anonymous>"
	}
	iso.callStack = append(iso.callStack, frameName)
	defer func() {
		if len(iso.callStack) > 0 {
			iso.callStack = iso.callStack[:len(iso.callStack)-1]
		}
	}()

	fb := fn.Feedback
	ba := fn.Bytecode.(*ignition.BytecodeArray)
	if fb != nil {
		fb.InvocationCount++
	}

	// Tier-up state machine: Ignition -> Sparkplug -> Maglev -> Turboshaft
	if fb != nil && fb.DeoptCount < iso.cfg.MaxDeoptsBeforePin && !ba.HasExceptions && !ba.NeedsEnv && !ba.IgnitionOnly && newTarget.Kind == value.KindUndefined {
		score := fb.InvocationCount + fb.LoopTicks/16
		switch fn.CurrentTier {
		case value.TierIgnition:
			if score >= iso.cfg.SparkplugThreshold && !ba.RestParam {
				if fn.Sparkplug == nil {
					fn.Sparkplug = sparkplug.Compile(ba)
				}
				fn.CurrentTier = value.TierSparkplug
			} else if score >= iso.cfg.MaglevThreshold && ba.RestParam && maglev.CanCompile(ba) {
				if mc, err := maglev.Compile(ba, fb); err == nil {
					fn.Maglev = mc
					fn.CurrentTier = value.TierMaglev
				}
			}
		case value.TierSparkplug:
			if score >= iso.cfg.MaglevThreshold && maglev.CanCompile(ba) {
				if mc, err := maglev.Compile(ba, fb); err == nil {
					fn.Maglev = mc
					fn.CurrentTier = value.TierMaglev
				}
			}
		case value.TierMaglev:
			if score >= iso.cfg.TurboshaftThreshold && maglev.CanCompile(ba) {
				if tc, err := turboshaft.Compile(ba, fb); err == nil {
					fn.Turboshaft = tc
					fn.CurrentTier = value.TierTurboshaft
				}
			}
		}
	}

	switch fn.CurrentTier {
	case value.TierTurboshaft:
		if tc, ok := fn.Turboshaft.(*turboshaft.Code); ok && tc != nil {
			return turboshaft.Run(ctx, iso, fn, tc, this, args)
		}
	case value.TierMaglev:
		if mc, ok := fn.Maglev.(*maglev.Code); ok && mc != nil {
			return maglev.Run(ctx, iso, fn, mc, this, args)
		}
	case value.TierSparkplug:
		if sc, ok := fn.Sparkplug.(*sparkplug.Code); ok && sc != nil {
			return sparkplug.Run(ctx, iso, fn, sc, this, args)
		}
	}
	return ignition.RunWithTarget(ctx, iso, fn, this, args, newTarget)
}

// OnLoopBackEdge implements OSR (On-Stack Replacement) from Ignition into
// Sparkplug when a single loop becomes hot without returning from the function.
func (iso *Isolate) OnLoopBackEdge(ctx context.Context, fn *value.Function, this value.Value, pc int, regs []value.Value, acc value.Value) (value.Value, bool, error) {
	if fn == nil || fn.Feedback == nil {
		return value.Undefined(), false, nil
	}
	ba := fn.Bytecode.(*ignition.BytecodeArray)
	if ba.HasExceptions || ba.NeedsEnv || ba.RestParam || ba.IgnitionOnly {
		return value.Undefined(), false, nil
	}
	if fn.CurrentTier == value.TierIgnition && fn.Feedback.LoopTicks >= iso.cfg.OSRLoopThreshold {
		if fn.Sparkplug == nil {
			fn.Sparkplug = sparkplug.Compile(ba)
		}
		fn.CurrentTier = value.TierSparkplug
		iso.OSRCount++
		res, err := sparkplug.RunFromPC(ctx, iso, fn, fn.Sparkplug.(*sparkplug.Code), this, pc, regs, acc)
		return res, true, err
	}
	return value.Undefined(), false, nil
}
