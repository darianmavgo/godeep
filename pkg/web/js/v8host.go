package js

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"sort"
	"strings"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/turboshaft"
	"godeep/pkg/web/v8/value"
)

// V8FuncStats summarizes the tiering and optimization state of one function in
// the page's pure-Go V8 Isolate.
type V8FuncStats struct {
	Name        string
	Tier        value.Tier
	Invocations int
	LoopTicks   int
	Deopts      int
	DeoptReason string
	Turboshaft  turboshaft.Stats
	ARM64Bytes  int
	AMD64Bytes  int
}

// V8Summary summarizes the page's pure-Go V8 4-tier pipeline state.
type V8Summary struct {
	OSRCount int
	Funcs    []V8FuncStats
}

// Format returns a concise multi-line summary suitable for GoFar DevTools.
func (s V8Summary) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "V8 4-tier pipeline (Ignition -> Sparkplug -> Maglev -> Turboshaft): %d functions, %d OSR\n",
		len(s.Funcs), s.OSRCount)
	for _, f := range s.Funcs {
		fmt.Fprintf(&b, "  %s: tier=%s calls=%d loops=%d deopts=%d",
			f.Name, f.Tier, f.Invocations, f.LoopTicks, f.Deopts)
		if f.Tier == value.TierTurboshaft {
			fmt.Fprintf(&b, " [unboxedPhis=%d folds=%d scalarRepl=%d arm64=%dB amd64=%dB]",
				f.Turboshaft.LoopPhisUnboxed, f.Turboshaft.ConstantFolds,
				f.Turboshaft.ScalarReplacedAllocs, f.ARM64Bytes, f.AMD64Bytes)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func (r *Runtime) initV8Host() {
	r.v8iso = v8.NewIsolate(v8.DefaultTierConfig())
	r.v8Funcs = make(map[string]struct{})
	r.bindV8Console()
	r.syncV8HostFuncs()
	_ = r.Register("__v8", func(args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		op, _ := args[0].(string)
		switch op {
		case "eval":
			if len(args) < 2 {
				return nil, nil
			}
			src, _ := args[1].(string)
			ctx, cancel := context.WithTimeout(context.Background(), r.TaskTimeout)
			defer cancel()
			val, err := r.EvalV8(ctx, src)
			if err != nil {
				return nil, err
			}
			return v8ValueToGo(val), nil
		case "stats":
			return r.V8Stats().Format(), nil
		}
		return nil, nil
	})
}

func (r *Runtime) bindV8Console() {
	if r.v8iso == nil {
		return
	}
	consoleObj := value.NewObject(r.v8iso.Shapes(), r.v8iso.ObjectProto())
	for _, lvl := range []string{"log", "info", "warn", "error", "debug"} {
		level := lvl
		consoleObj.Set(level, value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = a.ToString()
			}
			msg := strings.Join(parts, " ")
			r.v8iso.Console = append(r.v8iso.Console, msg)
			r.console(level, msg)
			return value.Undefined(), nil
		}))
	}
	r.v8iso.SetGlobal("console", value.FromObject(consoleObj))
}

// syncV8HostFuncs exposes all Runtime Go host bindings (__dom, __host, __now,
// __console, __timer, __webapi, etc.) directly onto the V8 Isolate's global
// object so EvalV8 and CallV8 can call real DOM and page host hooks.
func (r *Runtime) syncV8HostFuncs() {
	if r.v8iso == nil {
		return
	}
	for name, fn := range r.hostFns {
		if name == "__v8" || fn == nil {
			continue
		}
		hostFn := fn
		r.v8iso.RegisterHostFunc(name, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			goArgs := make([]any, len(args))
			for i, a := range args {
				goArgs[i] = v8ValueToGo(a)
			}
			res, err := hostFn(goArgs)
			if err != nil {
				return value.Undefined(), &ignition.JSException{
					Val: r.v8iso.MakeError("Error", err.Error()),
				}
			}
			return goToV8Value(r.v8iso, res), nil
		})
	}
}

// V8 returns the Runtime's embedded pure-Go 4-tier V8 Isolate.
func (r *Runtime) V8() *v8.Isolate { return r.v8iso }

// EvalV8 executes JavaScript directly on the Runtime's 4-tier V8 pipeline
// (Ignition -> Sparkplug -> Maglev -> Turboshaft) with full access to Runtime
// host bindings (console, __now, __dom, __host, __timer, __webapi, etc.).
func (r *Runtime) EvalV8(ctx context.Context, src string) (value.Value, error) {
	if r.v8iso == nil {
		r.initV8Host()
	} else {
		r.syncV8HostFuncs()
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), r.TaskTimeout)
		defer cancel()
	}
	// Track any top-level function declarations compiled into the isolate.
	if prog, err := ast.Parse(src); err == nil {
		for _, s := range prog.Body {
			if fd, ok := s.(*ast.FuncDecl); ok && fd.Name != "" {
				r.v8Funcs[fd.Name] = struct{}{}
			}
		}
	}
	return r.v8iso.Eval(ctx, src)
}

// RunPreludeV8 binds all Runtime host functions into the pure-Go V8 Isolate and
// executes every embedded prelude script (00_base, 10_events, 20_dom, 30_bom,
// 90_browser) in order directly on r.v8iso.
func (r *Runtime) RunPreludeV8(ctx context.Context) error {
	if r.v8iso == nil {
		r.initV8Host()
	} else {
		r.syncV8HostFuncs()
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), r.TaskTimeout)
		defer cancel()
	}
	names, err := fs.Glob(prelude, "prelude/*.js")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, n := range names {
		b, err := prelude.ReadFile(n)
		if err != nil {
			return fmt.Errorf("v8 prelude read %s: %w", n, err)
		}
		if _, err := r.v8iso.Eval(ctx, string(b)); err != nil {
			return fmt.Errorf("v8 prelude %s: %w", n, err)
		}
	}
	if err := r.v8iso.DrainMicrotasks(ctx); err != nil {
		return fmt.Errorf("v8 prelude microtasks: %w", err)
	}
	return nil
}

// CallV8 invokes a compiled function by name inside the Runtime's 4-tier V8
// Isolate, triggering automatic tier-up across Ignition -> Sparkplug -> Maglev
// -> Turboshaft.
func (r *Runtime) CallV8(ctx context.Context, name string, args ...value.Value) (value.Value, error) {
	if r.v8iso == nil {
		return value.Undefined(), fmt.Errorf("v8: isolate not initialized")
	}
	r.syncV8HostFuncs()
	fn, ok := r.v8iso.LookupFunction(name)
	if !ok {
		return value.Undefined(), fmt.Errorf("v8: function %q not found", name)
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), r.TaskTimeout)
		defer cancel()
	}
	return r.v8iso.Call(ctx, value.FromFunc(fn), value.Undefined(), args)
}

// TryMirrorV8 best-effort compiles top-level function declarations from a page
// script into the Runtime's pure-Go V8 Isolate without executing top-level side
// effects. Scripts using syntax not yet supported by pkg/web/v8/ast are skipped
// silently while QuickJS continues to execute them with full WebIDL fidelity.
func (r *Runtime) TryMirrorV8(src string) int {
	if r.v8iso == nil || len(src) == 0 || len(src) > 64*1024 {
		return 0
	}
	prog, err := ast.Parse(src)
	if err != nil {
		return 0
	}
	mirrored := 0
	for _, st := range prog.Body {
		fd, ok := st.(*ast.FuncDecl)
		if !ok || fd.Name == "" {
			continue
		}
		ba, err := ignition.CompileFunctionFull(fd.Name, fd.Params, fd.Defaults, fd.RestParam, false, fd.Body)
		if err != nil {
			continue
		}
		fn := &value.Function{
			Name:     fd.Name,
			Params:   fd.Params,
			Bytecode: ba,
			Feedback: value.NewFeedbackVector(ba.NumBinaryFB, ba.NumCompareFB, ba.NumPropFB, ba.NumCallFB),
			Proto:    value.NewObject(r.v8iso.Shapes(), r.v8iso.ObjectProto()),
			Props:    value.NewObject(r.v8iso.Shapes(), r.v8iso.FuncProto()),
		}
		r.v8iso.Global().Set(fd.Name, value.FromFunc(fn))
		r.v8Funcs[fd.Name] = struct{}{}
		mirrored++
	}
	return mirrored
}

// V8Stats inspects all functions compiled into the Runtime's 4-tier V8 Isolate.
func (r *Runtime) V8Stats() V8Summary {
	if r.v8iso == nil {
		return V8Summary{}
	}
	names := make([]string, 0, len(r.v8Funcs))
	for name := range r.v8Funcs {
		names = append(names, name)
	}
	sort.Strings(names)

	out := V8Summary{OSRCount: r.v8iso.OSRCount}
	for _, name := range names {
		fn, ok := r.v8iso.LookupFunction(name)
		if !ok {
			continue
		}
		st := V8FuncStats{
			Name:        name,
			Tier:        fn.CurrentTier,
			DeoptReason: fn.DeoptReason,
		}
		if fn.Feedback != nil {
			st.Invocations = fn.Feedback.InvocationCount
			st.LoopTicks = fn.Feedback.LoopTicks
			st.Deopts = fn.Feedback.DeoptCount
		}
		if tc, ok := fn.Turboshaft.(*turboshaft.Code); ok && tc != nil {
			st.Turboshaft = tc.Graph.Stats
			if mc, err := r.v8iso.EmitMachineCode(fn, "arm64"); err == nil {
				st.ARM64Bytes = len(mc.Bytes)
			}
			if mc, err := r.v8iso.EmitMachineCode(fn, "amd64"); err == nil {
				st.AMD64Bytes = len(mc.Bytes)
			}
		}
		out.Funcs = append(out.Funcs, st)
	}
	return out
}

func v8ValueToGo(v value.Value) any {
	return v8ValueToGoSeen(v, make(map[*value.Object]bool))
}

func v8ValueToGoSeen(v value.Value, seen map[*value.Object]bool) any {
	switch v.Kind {
	case value.KindUndefined, value.KindNull:
		return nil
	case value.KindBool:
		return v.Bool
	case value.KindSmi:
		return int64(v.Int)
	case value.KindNumber:
		return v.Num
	case value.KindString:
		return v.Str
	case value.KindArray:
		if v.Arr == nil {
			return []any{}
		}
		out := make([]any, len(v.Arr.Elements))
		for i, el := range v.Arr.Elements {
			out[i] = v8ValueToGoSeen(el, seen)
		}
		return out
	case value.KindObject:
		if v.Obj == nil {
			return nil
		}
		if v.Obj.IsError {
			return v.ToString()
		}
		if seen[v.Obj] {
			return nil
		}
		seen[v.Obj] = true
		defer delete(seen, v.Obj)
		out := make(map[string]any)
		for _, k := range v.Obj.Keys() {
			pv, _ := v.Obj.Get(k)
			out[k] = v8ValueToGoSeen(pv, seen)
		}
		return out
	default:
		return v.ToString()
	}
}

func goToV8Value(iso *v8.Isolate, v any) value.Value {
	switch x := v.(type) {
	case nil:
		return value.Null()
	case value.Value:
		return x
	case bool:
		return value.FromBool(x)
	case int:
		return value.FromInt64(int64(x))
	case int32:
		return value.Smi(x)
	case int64:
		return value.FromInt64(x)
	case uint:
		return value.FromInt64(int64(x))
	case uint32:
		return value.FromInt64(int64(x))
	case uint64:
		if x <= math.MaxInt64 {
			return value.FromInt64(int64(x))
		}
		return value.FromNumber(float64(x))
	case float32:
		return value.FromNumber(float64(x))
	case float64:
		if math.Trunc(x) == x && x >= math.MinInt32 && x <= math.MaxInt32 {
			return value.Smi(int32(x))
		}
		return value.FromNumber(x)
	case string:
		return value.FromString(x)
	case []any:
		elems := make([]value.Value, len(x))
		for i, el := range x {
			elems[i] = goToV8Value(iso, el)
		}
		return value.FromArray(value.NewArray(elems, iso.ArrayProto()))
	case []string:
		elems := make([]value.Value, len(x))
		for i, s := range x {
			elems[i] = value.FromString(s)
		}
		return value.FromArray(value.NewArray(elems, iso.ArrayProto()))
	case []int:
		elems := make([]value.Value, len(x))
		for i, n := range x {
			elems[i] = value.FromInt64(int64(n))
		}
		return value.FromArray(value.NewArray(elems, iso.ArrayProto()))
	case map[string]any:
		obj := value.NewObject(iso.Shapes(), iso.ObjectProto())
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			obj.Set(k, goToV8Value(iso, x[k]))
		}
		return value.FromObject(obj)
	case error:
		return iso.MakeError("Error", x.Error())
	default:
		return value.FromString(fmt.Sprint(x))
	}
}
