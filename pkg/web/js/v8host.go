package js

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"sort"
	"strings"
	"sync"

	"godeep/pkg/web/v8"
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

// Format returns a concise multi-line summary suitable for Gomium DevTools.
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

// AllowEval says whether scripts may make code of strings.
func (r *Runtime) AllowEval(on bool) { r.v8iso.SetDisallowCodegenFromStrings(!on) }

// EvalError is what a script that may not make code of strings is told.
func (r *Runtime) EvalError(message string) { r.v8iso.SetCodegenError(message) }

// NeedTrust says whether texts must be trusted objects where the page's scripts
// use them as markup or code (prelude/15_trusted.js). atConsole leaves out what
// the person at the console has eval run.
func (r *Runtime) NeedTrust(on, atConsole bool) {
	if r.v8iso.FilterCode = on && !atConsole; on != r.trust {
		r.trust = on
		_, _ = r.call("__needTrust", on)
	}
}

// OnEvalRefused has told called whenever a script couldn't.
func (r *Runtime) OnEvalRefused(told func()) { r.v8iso.CodegenRefused = told }

// Where is the place in the page's scripts that runs now, from 1. ok is false if
// none does. Only the page's goroutine may ask.
func (r *Runtime) Where() (file string, line, col int, ok bool) { return r.v8iso.ScriptPlace() }

// ScriptAt is Where as the developer tools say it: with the script's address, empty for
// one without any, and its number. script is 0 if none runs.
func (r *Runtime) ScriptAt() (address string, script, line, col int) {
	s, line, col := r.v8iso.ScriptAt()
	if s == nil {
		return "", 0, 0, 0
	}
	return r.URLOf(s), s.ID, line, col
}

func (r *Runtime) initV8Host(cfg v8.TierConfig) {
	r.v8iso = v8.NewIsolate(cfg)
	r.v8iso.SetCanBlock(false)
	r.bindV8Console()
	r.initBridge()
	r.initBuiltins()
	r.initFields()
	r.initUncaught()
	r.initTrace()
	r.initBase64()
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
			ctx, cancel := r.taskCtx()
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
			r.console(level, msg, msg)
			return value.Undefined(), nil
		}))
	}
	r.v8iso.SetGlobal("console", value.FromObject(consoleObj))
}

func (r *Runtime) registerV8HostFunc(name string, fn func(args []any) (any, error)) {
	if r.v8iso == nil || fn == nil {
		return
	}
	hostFn := fn
	kept := name == "__now" || name == "__v8" || name == "__dom" // these need no page
	r.v8iso.RegisterHostFunc(name, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if r.closed && !kept {
			return value.Undefined(), nil
		}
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

// V8 returns the Runtime's pure-Go 4-tier V8 Isolate.
func (r *Runtime) V8() *v8.Isolate { return r.v8iso }

// EvalV8 executes JavaScript directly on the Runtime's 4-tier V8 pipeline
// (Ignition -> Sparkplug -> Maglev -> Turboshaft) with full access to Runtime
// host bindings (console, __now, __dom, __host, __timer, __webapi, etc.).
func (r *Runtime) EvalV8(ctx context.Context, src string) (value.Value, error) {
	if r.v8iso == nil {
		r.initV8Host(v8.DefaultTierConfig())
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = r.taskCtx()
		defer cancel()
	}
	return r.v8iso.Eval(ctx, src)
}

type preludeFile struct {
	name string
	code *ignition.Shared
}

// preludeCode is the prelude for every runtime: each page, frame and worker
// has one of its own, and only the code is shared.
var preludeCode = sync.OnceValues(func() (files []preludeFile, err error) {
	names, err := fs.Glob(prelude, "prelude/*.js")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	for _, n := range names {
		b, err := prelude.ReadFile(n)
		if err != nil {
			return nil, fmt.Errorf("js: %s: %w", n, err)
		}
		code, err := v8.CompileInternal(string(b), n)
		if err != nil {
			return nil, fmt.Errorf("js: %s: %w", n, err)
		}
		files = append(files, preludeFile{n, code})
	}
	return files, nil
})

// RunPreludeV8 executes every embedded prelude script (00_base, 10_events,
// 20_dom, 30_bom, 90_browser) in order directly on r.v8iso, captures
// globalThis.__internal, and strips all internal __* globals from globalThis.
func (r *Runtime) RunPreludeV8(ctx context.Context) error {
	if r.v8iso == nil {
		r.initV8Host(v8.DefaultTierConfig())
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = r.taskCtx()
		defer cancel()
	}
	files, err := preludeCode()
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, err := r.v8iso.RunInternal(ctx, f.code); err != nil {
			return fmt.Errorf("js: %s: %w", f.name, err)
		}
	}
	r.internalVal = value.Undefined()
	r.hasInternal = false
	if iv, ok := r.v8iso.GetGlobal("__internal"); ok && iv.Kind() != value.KindUndefined && iv.Kind() != value.KindNull {
		r.internalVal = iv
		r.hasInternal = true
	}
	// Remove all internal __* host functions and prelude bindings from globalThis
	// so Object.getOwnPropertyNames(window) matches a real browser's global surface.
	_, _ = r.v8iso.EvalInternal(ctx, `(function(){ for (const k of Object.getOwnPropertyNames(globalThis)) { if (k.startsWith("__")) { try { delete globalThis[k]; } catch (_) {} } } })(); void 0;`, "")
	if err := r.v8iso.DrainMicrotasks(ctx); err != nil {
		return fmt.Errorf("js: prelude microtasks: %w", err)
	}
	r.builtins = len(r.v8iso.Global().OwnKeys(true))
	r.Record(r.Trace.On() != nil)
	r.HideSecure()
	r.guardFunctions(nil)
	r.noteFunctions()
	return nil
}

// CallV8 invokes a compiled function by name inside the Runtime's 4-tier V8
// Isolate, triggering automatic tier-up across Ignition -> Sparkplug -> Maglev
// -> Turboshaft.
func (r *Runtime) CallV8(ctx context.Context, name string, args ...value.Value) (value.Value, error) {
	if r.v8iso == nil {
		return value.Undefined(), fmt.Errorf("v8: isolate not initialized")
	}
	fn, ok := r.v8iso.LookupFunction(name)
	if !ok {
		return value.Undefined(), fmt.Errorf("v8: function %q not found", name)
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = r.taskCtx()
		defer cancel()
	}
	return r.v8iso.Call(ctx, value.FromFunc(fn), value.Undefined(), args)
}

// V8Stats inspects all functions compiled into the Runtime's 4-tier V8 Isolate.
func (r *Runtime) V8Stats() V8Summary {
	if r.v8iso == nil {
		return V8Summary{}
	}
	names := r.v8iso.Global().OwnKeys(true)
	names = append([]string(nil), names[min(r.builtins, len(names)):]...)
	sort.Strings(names)

	out := V8Summary{OSRCount: r.v8iso.OSRCount}
	for _, name := range names {
		fn, ok := r.v8iso.LookupFunction(name)
		if !ok || fn.Bytecode == nil {
			continue
		}
		st := V8FuncStats{
			Name: name,
			Tier: fn.CurrentTier,
		}
		if fn.Feedback != nil {
			st.Invocations = fn.Feedback.InvocationCount
			st.LoopTicks = fn.Feedback.LoopTicks
			st.Deopts = fn.Feedback.DeoptCount
			st.DeoptReason = fn.Feedback.DeoptReason
		}
		if tc, ok := ignition.Prepare(fn).Turboshaft.(*turboshaft.Code); ok && tc != nil {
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
	switch v.Kind() {
	case value.KindUndefined, value.KindNull:
		return nil
	case value.KindBool:
		return v.Bool()
	case value.KindSmi:
		return int64(v.Int())
	case value.KindNumber:
		return v.Num()
	case value.KindString:
		return v.Str()
	case value.KindArray:
		if v.Arr() == nil {
			return []any{}
		}
		out := make([]any, len(v.Arr().Elements))
		for i, el := range v.Arr().Elements {
			out[i] = v8ValueToGoSeen(el, seen)
		}
		return out
	case value.KindObject:
		if v.Obj() == nil {
			return nil
		}
		if v.Obj().IsError {
			return v.ToString()
		}
		if seen[v.Obj()] {
			return nil
		}
		seen[v.Obj()] = true
		defer delete(seen, v.Obj())
		out := make(map[string]any)
		for _, k := range v.Obj().Keys() {
			pv, _ := v.Obj().Get(k)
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
		if math.Trunc(x) == x && (x != 0 || !math.Signbit(x)) && x >= math.MinInt32 && x <= math.MaxInt32 {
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

// NativeLoops returns how many loops of the page's scripts have machine code.
func (r *Runtime) NativeLoops() int {
	if r.v8iso == nil {
		return 0
	}
	return r.v8iso.NativeCount()
}
