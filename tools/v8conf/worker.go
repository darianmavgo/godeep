package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// watchMemory ends the worker when one test's heap runs away, before it can
// slow the machine down. The parent records the test as a crash.
func watchMemory() {
	var ms runtime.MemStats
	for {
		time.Sleep(100 * time.Millisecond)
		runtime.ReadMemStats(&ms)
		if ms.HeapAlloc > 900<<20 {
			fmt.Fprintf(os.Stderr, "out of memory: %d MB heap\n", ms.HeapAlloc>>20)
			os.Exit(3)
		}
	}
}

// natives gives the %Functions of --allow-natives-syntax that only steer
// V8's optimizer or heap a meaning here (none), and implements the few that
// return language-level answers.
const natives = `
function __noop(x) { return undefined; }
function __true() { return true; }
`

var nativeBodies = map[string]string{
	"PrepareFunctionForOptimization": "__noop", "OptimizeFunctionOnNextCall": "__noop",
	"OptimizeMaglevOnNextCall": "__noop", "OptimizeOsr": "__noop", "DeoptimizeFunction": "__noop",
	"NeverOptimizeFunction": "__noop", "ClearFunctionFeedback": "__noop", "CompileBaseline": "__noop",
	"DeoptimizeNow": "__noop", "ToFastProperties": "__noop", "OptimizeObjectForAddingMultipleProperties": "__noop",
	"EnsureFeedbackVectorForFunction": "__noop", "FinalizeOptimization": "__noop",
	"DisableOptimizationFinalization": "__noop", "WaitForBackgroundOptimization": "__noop",
	"SimulateNewspaceFull": "__noop", "DebugPrint": "__noop", "FlattenString": "(x=>x)",
	"PerformMicrotaskCheckpoint": "__microtasks", "ArrayBufferDetach": "__detach",
	"ConstructConsString": "((a,b)=>a+b)", "ConstructSlicedString": "((s,i)=>s.substring(i))",
	"ConstructInternalizedString": "(x=>x)", "InternalizeString": "(x=>x)",
	"SetAllocationTimeout": "__noop", "PretenureAllocationSite": "__noop", "ForceFlush": "__noop",
	"TurbofanStaticAssert": "__noop", "HeapObjectVerify": "__true", "UnblockConcurrentRecompilation": "__noop",
}

func runTest(root, harness, name string, limit time.Duration) (r result) {
	r = result{Test: name, Status: "fail"}
	defer func() {
		if p := recover(); p != nil {
			stack := make([]byte, 4096)
			stack = stack[:runtime.Stack(stack, false)]
			where := ""
			for _, l := range strings.Split(string(stack), "\n") {
				l = strings.TrimSpace(l)
				if strings.Contains(l, "/pkg/web/v8/") && strings.Contains(l, ".go:") {
					where = filepath.Base(strings.Fields(l)[0])
					break
				}
			}
			r.Msg = fmt.Sprintf("go panic: %v at %s", p, where)
		}
	}()
	b, err := os.ReadFile(filepath.Join(root, "test", filepath.FromSlash(name)+".js"))
	if err != nil {
		r.Msg = err.Error()
		return r
	}
	src := string(b)
	for _, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(line, "// Flags:") {
			if f := skipFlags.FindString(line); f != "" {
				return result{Test: name, Status: "skip", Msg: f}
			}
		}
		if strings.HasPrefix(line, "// Environment Variables:") || strings.HasPrefix(line, "// MODULE") {
			return result{Test: name, Status: "skip", Msg: line}
		}
	}
	if u := skipUses.FindString(src); u != "" {
		return result{Test: name, Status: "skip", Msg: u}
	}
	src, missing := expand(root, src, 0)
	if missing != "" {
		return result{Test: name, Status: "skip", Msg: missing}
	}

	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	type timer struct {
		fn   value.Value
		args []value.Value
	}
	var timers []timer
	none := func(context.Context, value.Value, []value.Value) (value.Value, error) { return value.Undefined(), nil }
	iso.RegisterHostFunc("print", none)
	iso.RegisterHostFunc("gc", none)
	iso.RegisterHostFunc("setTimeout", func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) > 0 {
			timers = append(timers, timer{fn: args[0]})
		}
		return value.Smi(int32(len(timers))), nil
	})
	iso.RegisterHostFunc("__microtasks", func(ctx context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.Undefined(), iso.DrainMicrotasks(ctx)
	})
	iso.RegisterHostFunc("__detach", func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) > 0 && args[0].Obj != nil && args[0].Obj.ArrayBufferData != nil {
			args[0].Obj.ArrayBufferData.Data = nil
			args[0].Obj.ArrayBufferData.Detached = true
		}
		return value.Undefined(), nil
	})
	if _, err := iso.Eval(ctx, harness+natives); err != nil {
		r.Msg = "harness: " + firstLines(err.Error())
		return r
	}
	_, err = iso.Eval(ctx, src)
	if err == nil {
		err = iso.DrainMicrotasks(ctx)
	}
	for n := 0; err == nil && len(timers) > 0 && n < 10000; n++ {
		t := timers[0]
		timers = timers[1:]
		if _, err = iso.Call(ctx, t.fn, value.Undefined(), t.args); err == nil {
			err = iso.DrainMicrotasks(ctx)
		}
	}
	if ctx.Err() != nil {
		r.Status = "timeout"
		return r
	}
	if err != nil {
		r.Msg = firstLines(describe(ctx, iso, err))
		return r
	}
	r.Status = "pass"
	return r
}

// describe asks the thrown value itself for its message, since assertion
// errors build theirs in a toString of their own.
func describe(ctx context.Context, iso *v8.Isolate, err error) string {
	je, ok := err.(*ignition.JSException)
	if !ok {
		return err.Error()
	}
	iso.SetGlobal("__exc", je.Val)
	v, err2 := iso.Eval(ctx, `(function(e){ try { return (typeof e == "object" && e !== null && e.constructor ? e.constructor.name + ": " + e.message : "threw " + String(e)) + "" } catch (_) { return "unprintable exception" } })(__exc)`)
	if err2 != nil || v.Kind != value.KindString {
		return err.Error()
	}
	return v.Str
}

// expand inlines d8.file.execute and rewrites %Natives; it returns the name
// of a native it has no meaning for.
func expand(root, src string, depth int) (string, string) {
	src = loads.ReplaceAllStringFunc(src, func(m string) string {
		p := loads.FindStringSubmatch(m)[1]
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil || depth > 3 || strings.HasSuffix(p, "mjsunit.js") {
			return ""
		}
		inner, _ := expand(root, string(b), depth+1)
		return inner
	})
	missing := ""
	src = native.ReplaceAllStringFunc(src, func(m string) string {
		n := m[1 : len(m)-1]
		if b, ok := nativeBodies[n]; ok {
			return " " + b + "("
		}
		missing = "%" + n
		return m
	})
	if strings.Contains(src, "d8.") {
		missing = "d8."
	}
	return src, missing
}

func firstLines(s string) string {
	parts := strings.SplitN(s, "\n", 6)
	if len(parts) > 5 {
		parts = parts[:5]
	}
	s = strings.Join(parts, " | ")
	if len(s) > 400 {
		s = s[:400]
	}
	return s
}
