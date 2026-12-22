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
	"math"
	"strconv"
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
// Hidden Class (Shape) tree, global object, prototypes, and 4-tier pipeline.
type Isolate struct {
	shapes   *value.ShapeTree
	global   *value.Object
	objProto *value.Object
	arrProto *value.Object
	cfg      TierConfig
	Console  []string
	OSRCount int
}

// NewIsolate creates a fresh V8 Isolate with standard builtins registered.
func NewIsolate(cfg TierConfig) *Isolate {
	if cfg.SparkplugThreshold <= 0 {
		cfg = DefaultTierConfig()
	}
	shapes := value.NewShapeTree()
	objProto := value.NewObject(shapes, nil)
	arrProto := value.NewObject(shapes, objProto)
	global := value.NewObject(shapes, objProto)

	iso := &Isolate{
		shapes:   shapes,
		global:   global,
		objProto: objProto,
		arrProto: arrProto,
		cfg:      cfg,
	}
	iso.installBuiltins()
	return iso
}

func (iso *Isolate) Shapes() *value.ShapeTree { return iso.shapes }
func (iso *Isolate) Global() *value.Object    { return iso.global }
func (iso *Isolate) ArrayProto() *value.Object { return iso.arrProto }
func (iso *Isolate) ObjectProto() *value.Object { return iso.objProto }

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
	return ignition.Run(ctx, iso, scriptFn, value.FromObject(iso.global), nil)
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
			return value.Undefined(), fmt.Errorf("TypeError: callee is nil")
		}
		return iso.callJS(ctx, fn, this, args)
	default:
		return value.Undefined(), fmt.Errorf("TypeError: %s is not a function", callee.ToString())
	}
}

func (iso *Isolate) callJS(ctx context.Context, fn *value.Function, this value.Value, args []value.Value) (value.Value, error) {
	fb := fn.Feedback
	ba := fn.Bytecode.(*ignition.BytecodeArray)
	if fb != nil {
		fb.InvocationCount++
	}

	// Tier-up state machine: Ignition -> Sparkplug -> Maglev -> Turboshaft
	if fb != nil && fb.DeoptCount < iso.cfg.MaxDeoptsBeforePin {
		score := fb.InvocationCount + fb.LoopTicks/16
		switch fn.CurrentTier {
		case value.TierIgnition:
			if score >= iso.cfg.SparkplugThreshold {
				if fn.Sparkplug == nil {
					fn.Sparkplug = sparkplug.Compile(ba)
				}
				fn.CurrentTier = value.TierSparkplug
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
	return ignition.Run(ctx, iso, fn, this, args)
}

// OnLoopBackEdge implements OSR (On-Stack Replacement) from Ignition into
// Sparkplug when a single loop becomes hot without returning from the function.
func (iso *Isolate) OnLoopBackEdge(ctx context.Context, fn *value.Function, pc int, regs []value.Value, acc value.Value) (value.Value, bool, error) {
	if fn == nil || fn.Feedback == nil {
		return value.Undefined(), false, nil
	}
	if fn.CurrentTier == value.TierIgnition && fn.Feedback.LoopTicks >= iso.cfg.OSRLoopThreshold {
		ba := fn.Bytecode.(*ignition.BytecodeArray)
		if fn.Sparkplug == nil {
			fn.Sparkplug = sparkplug.Compile(ba)
		}
		fn.CurrentTier = value.TierSparkplug
		iso.OSRCount++
		res, err := sparkplug.RunFromPC(ctx, iso, fn, fn.Sparkplug.(*sparkplug.Code), value.Undefined(), pc, regs, acc)
		return res, true, err
	}
	return value.Undefined(), false, nil
}

func (iso *Isolate) installBuiltins() {
	// console.log
	consoleObj := value.NewObject(iso.shapes, iso.objProto)
	consoleObj.Set("log", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = a.ToString()
		}
		iso.Console = append(iso.Console, strings.Join(parts, " "))
		return value.Undefined(), nil
	}))
	iso.global.Set("console", value.FromObject(consoleObj))

	// Math
	mathObj := value.NewObject(iso.shapes, iso.objProto)
	mathObj.Set("PI", value.FromNumber(math.Pi))
	mathObj.Set("abs", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(math.Abs(args[0].ToNumber())), nil
	}))
	mathObj.Set("floor", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromInt64(int64(math.Floor(args[0].ToNumber()))), nil
	}))
	mathObj.Set("ceil", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromInt64(int64(math.Ceil(args[0].ToNumber()))), nil
	}))
	mathObj.Set("sqrt", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(math.Sqrt(args[0].ToNumber())), nil
	}))
	mathObj.Set("min", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.Inf(1)), nil
		}
		m := args[0].ToNumber()
		for _, a := range args[1:] {
			if v := a.ToNumber(); v < m {
				m = v
			}
		}
		return value.FromNumber(m), nil
	}))
	mathObj.Set("max", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.Inf(-1)), nil
		}
		m := args[0].ToNumber()
		for _, a := range args[1:] {
			if v := a.ToNumber(); v > m {
				m = v
			}
		}
		return value.FromNumber(m), nil
	}))
	iso.global.Set("Math", value.FromObject(mathObj))

	// Array.prototype.push / pop / join
	iso.arrProto.Set("push", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.Smi(0), nil
		}
		this.Arr.Elements = append(this.Arr.Elements, args...)
		return value.Smi(int32(len(this.Arr.Elements))), nil
	}))
	iso.arrProto.Set("pop", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil || len(this.Arr.Elements) == 0 {
			return value.Undefined(), nil
		}
		last := this.Arr.Elements[len(this.Arr.Elements)-1]
		this.Arr.Elements = this.Arr.Elements[:len(this.Arr.Elements)-1]
		return last, nil
	}))
	iso.arrProto.Set("join", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindArray || this.Arr == nil {
			return value.FromString(""), nil
		}
		sep := ","
		if len(args) > 0 {
			sep = args[0].ToString()
		}
		parts := make([]string, len(this.Arr.Elements))
		for i, el := range this.Arr.Elements {
			parts[i] = el.ToString()
		}
		return value.FromString(strings.Join(parts, sep)), nil
	}))

	// Object.keys
	objectObj := value.NewObject(iso.shapes, iso.objProto)
	objectObj.Set("keys", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || args[0].Kind != value.KindObject || args[0].Obj == nil {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		ks := args[0].Obj.Keys()
		elems := make([]value.Value, len(ks))
		for i, k := range ks {
			elems[i] = value.FromString(k)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))
	iso.global.Set("Object", value.FromObject(objectObj))

	// parseInt / isNaN
	iso.global.Set("parseInt", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(args[0].ToString()), 10, 64)
		if err != nil {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromInt64(n), nil
	}))
	iso.global.Set("isNaN", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromBool(true), nil
		}
		return value.FromBool(math.IsNaN(args[0].ToNumber())), nil
	}))
}
