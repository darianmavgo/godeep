package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// watchMemory ends the worker when one test's heap runs away, before it can
// slow the machine down. The parent records the test as a crash.
func watchMemory(max uint64) {
	var ms runtime.MemStats
	for {
		time.Sleep(100 * time.Millisecond)
		runtime.ReadMemStats(&ms)
		if ms.HeapAlloc > max {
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
function gc(o) { if (o && (typeof o == "object" || typeof o == "function") && o.execution === "async") return Promise.resolve(); }
Object.defineProperty(globalThis, Symbol.toStringTag, {value: "global", configurable: true});
for (let m of ["assert", "count", "countReset", "dir", "group", "groupEnd", "profile", "profileEnd", "time", "timeEnd", "timeLog", "timeStamp", "trace", "context"]) {
  if (!console[m]) console[m] = {[m]() {}}[m];
}
`

var nativeBodies = map[string]string{
	"PrepareFunctionForOptimization": "__noop", "OptimizeFunctionOnNextCall": "__noop",
	"OptimizeMaglevOnNextCall": "__noop", "OptimizeOsr": "__noop", "DeoptimizeFunction": "__noop",
	"NeverOptimizeFunction": "__noop", "ClearFunctionFeedback": "__noop", "CompileBaseline": "__noop",
	"DeoptimizeNow": "__noop", "ToFastProperties": "(x=>x)", "OptimizeObjectForAddingMultipleProperties": "(x=>x)",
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
	isModule := strings.HasSuffix(name, ".mjs")
	file := filepath.Join(root, "test", filepath.FromSlash(name))
	if !isModule {
		file += ".js"
	}
	b, err := os.ReadFile(file)
	if err != nil {
		r.Msg = err.Error()
		return r
	}
	// Tests named *-noi18n assert the engine without Unicode case folding.
	// This engine folds /ui with Unicode simple case folding, the i18n path.
	if strings.HasSuffix(name, "-noi18n") {
		return result{Test: name, Status: "skip", Msg: "noi18n"}
	}
	if strings.HasPrefix(name, "intl/") {
		for _, f := range []string{"assert.js", "utils.js"} {
			h, err := os.ReadFile(filepath.Join(root, "test", "intl", f))
			if err != nil {
				r.Msg = err.Error()
				return r
			}
			harness += "\n" + string(h)
		}
	}
	src := string(b)
	throws := false
	privateOnNonExtensible := true
	disallowCodegen := false
	unsafeFunctionCtor := false
	bufferLimit := 0
	chunking := false
	experimentalRegexp := false
	var randomSeed uint64
	stackKB := 0
	for _, line := range strings.Split(src, "\n") {
		if l, ok := strings.CutPrefix(line, "// Files:"); ok {
			for _, f := range strings.Fields(l) {
				h, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
				if err != nil {
					r.Msg = err.Error()
					return r
				}
				text, missing := expand(root, string(h), 0)
				if missing != "" {
					return result{Test: name, Status: "skip", Msg: missing}
				}
				harness += "\n" + text
			}
		}
		if strings.HasPrefix(line, "// Flags:") && strings.Contains(line, "--throws") {
			throws = true
		}
		if strings.HasPrefix(line, "// Flags:") {
			if strings.Contains(line, "--no-js-nonextensible-applies-to-private") {
				privateOnNonExtensible = false
			} else if strings.Contains(line, "--js-nonextensible-applies-to-private") {
				privateOnNonExtensible = true
			}
			if strings.Contains(line, "--js-iterator-chunking") {
				chunking = true
			}
			for _, f := range strings.Fields(line) {
				if f == "--enable-experimental-regexp-engine" {
					experimentalRegexp = true
				}
			}
			if strings.Contains(line, "--disallow-code-generation-from-strings") {
				disallowCodegen = true
			}
			if strings.Contains(line, "--allow-unsafe-function-constructor") {
				unsafeFunctionCtor = true
			}
			if _, rest, ok := strings.Cut(line, "--random-seed="); ok {
				if n, err := strconv.ParseUint(strings.Fields(rest)[0], 10, 64); err == nil {
					randomSeed = n
				}
			}
			if _, rest, ok := strings.Cut(line, "--stack-size="); ok {
				if n, err := strconv.Atoi(strings.Fields(rest)[0]); err == nil {
					stackKB = n
				}
			}
			if _, rest, ok := strings.Cut(line, "--mock-arraybuffer-allocator-limit="); ok {
				if n, err := strconv.Atoi(strings.Fields(rest)[0]); err == nil {
					bufferLimit = n
				}
			}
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
	iso := v8.NewIsolate(tiers())
	read := func(name string) (string, error) {
		b, err := os.ReadFile(name)
		if err != nil {
			b, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		}
		return string(b), err
	}
	iso.ReadFile = read
	started := time.Now()
	perf := func(iso *v8.Isolate) {
		iso.RegisterHostFunc("__perfNow", func(context.Context, value.Value, []value.Value) (value.Value, error) {
			return value.FromNumber(float64(time.Since(started).Microseconds()) / 1000), nil
		})
		_, _ = iso.Eval(ctx, "globalThis.performance = {now: function() { return __perfNow(); }}")
	}
	iso.PrepareWorker = func(w *v8.Isolate) {
		w.ReadFile = read
		w.RegisterHostFunc("print", func(context.Context, value.Value, []value.Value) (value.Value, error) {
			return value.Undefined(), nil
		})
		w.InstallD8Realm()
		_, _ = w.EvalNamed(ctx, harness+natives, fileURL(filepath.Join(root, "test", "mjsunit", "mjsunit.js")))
		perf(w)
	}
	perf(iso)
	iso.SetPrivateOnNonExtensible(privateOnNonExtensible)
	if chunking {
		iso.SetIteratorChunking()
	}
	iso.SetExperimentalRegexp(experimentalRegexp)
	iso.SetStackKB(stackKB)
	iso.InstallD8Realm()
	parts := []part{{file, isModule, src}}
	var modules map[string]string
	if strings.Contains(src, "// JS_BUNDLE_") {
		parts, modules = bundle(src)
	}
	iso.ModuleHost = files{root, modules}
	type timer struct {
		fn   value.Value
		args []value.Value
	}
	var timers []timer
	none := func(context.Context, value.Value, []value.Value) (value.Value, error) { return value.Undefined(), nil }
	iso.RegisterHostFunc("print", func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		for _, a := range args {
			if _, err := ignition.ToStr(ctx, iso, a); err != nil && a.Kind() != value.KindSymbol {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	})
	iso.RegisterHostFunc("load", func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		for _, a := range args {
			p := a.ToString()
			if strings.HasSuffix(p, "mjsunit.js") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
			if err != nil {
				return value.Undefined(), ignition.Throw(iso, "Error", "Error loading file: %s", p)
			}
			s, _ := expand(root, string(b), 3)
			if _, err := iso.EvalNamed(ctx, s, fileURL(filepath.Join(root, filepath.FromSlash(p)))); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	})
	iso.RegisterHostFunc("printErr", none)
	iso.RegisterHostFunc("version", func(context.Context, value.Value, []value.Value) (value.Value, error) {
		return value.FromString("15.0"), nil
	})
	iso.MakeHostConstructor("version")
	iso.RegisterHostFunc("readbuffer", func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), ignition.Throw(iso, "Error", "Error loading file")
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(args[0].ToString())))
		if err != nil {
			return value.Undefined(), ignition.Throw(iso, "Error", "Error loading file")
		}
		return iso.NewArrayBuffer(b), nil
	})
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
		if len(args) > 0 && args[0].Obj() != nil && args[0].Obj().ArrayBufferData() != nil {
			args[0].Obj().ArrayBufferData().Data = nil
			args[0].Obj().ArrayBufferData().Detached = true
		}
		return value.Undefined(), nil
	})
	if _, err := iso.EvalNamed(ctx, harness+natives, fileURL(filepath.Join(root, "test", "mjsunit", "mjsunit.js"))); err != nil {
		r.Msg = "harness: " + firstLines(err.Error())
		return r
	}
	if throws || strings.HasPrefix(name, "message/") {
		iso.TrackRejections()
	}
	iso.SetDisallowCodegenFromStrings(disallowCodegen)
	iso.SetAllowUnsafeFunctionConstructor(unsafeFunctionCtor)
	iso.SetArrayBufferLimit(bufferLimit)
	if randomSeed != 0 {
		iso.SetRandomSeed(randomSeed)
	}
	var done []value.Value // the promises of modules
	for _, p := range parts {
		if err != nil {
			break
		}
		name := fileURL(file)
		if p.name != file {
			name = fileURL(filepath.Join(filepath.Dir(file), p.name))
		}
		if p.module {
			var v value.Value
			if v, err = iso.EvalModule(ctx, p.src, name); err == nil {
				done = append(done, v)
			}
		} else {
			_, err = iso.EvalNamed(ctx, p.src, name)
		}
		if err == nil {
			err = iso.DrainMicrotasks(ctx)
		}
	}
	for n := 0; err == nil && n < 10000; n++ {
		if iso.DeliverWorkerMessages(ctx) > 0 {
			err = iso.DrainMicrotasks(ctx)
			continue
		}
		if !iso.WorkersWaiting() {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(time.Millisecond):
		}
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
	for _, d := range done {
		if err != nil {
			break
		}
		switch s, v := v8.PromiseResult(d); s {
		case value.PromiseRejected:
			err = &ignition.JSException{Val: v}
		case value.PromisePending:
			r.Msg = "the module never finished"
			return r
		}
	}
	if strings.HasPrefix(name, "message/") {
		if v, ok := iso.UnhandledRejection(); ok && err == nil {
			err = iso.Caught(v)
		}
		out, e := os.ReadFile(strings.TrimSuffix(file, filepath.Ext(file)) + ".out")
		if e != nil {
			return result{Test: name, Status: "skip", Msg: "no .out"}
		}
		want, ok := expectedMessage(string(out))
		if !ok {
			return result{Test: name, Status: "skip", Msg: "prints something else"}
		}
		got := message(ctx, iso, err)
		if r.Status = "pass"; got != want {
			r.Status, r.Msg = "fail", fmt.Sprintf("%s | not %s", got, want)
		}
		return r
	}
	if throws {
		if v, ok := iso.UnhandledRejection(); ok && err == nil {
			err = &ignition.JSException{Val: v}
		}
		if err == nil {
			r.Msg = "did not throw"
		} else {
			r.Status = "pass"
		}
		return r
	}
	if err != nil {
		r.Msg = firstLines(describe(ctx, iso, err))
		return r
	}
	r.Status = "pass"
	return r
}

// files loads modules from the V8 checkout, as d8 does.
type files struct {
	root    string
	modules map[string]string // of a bundle, by file name
}

func fileURL(path string) string { return "file:///" + strings.TrimPrefix(filepath.ToSlash(path), "/") }

func (files) ResolveModule(referrer, spec string) (string, error) {
	if strings.Contains(spec, "://") || strings.HasPrefix(spec, "data:") {
		return spec, nil
	}
	dir := strings.TrimPrefix(referrer, "file:///")
	return fileURL(filepath.Join(filepath.Dir(filepath.FromSlash(dir)), filepath.FromSlash(spec))), nil
}

func (f files) LoadModule(_ context.Context, url, _ string) (string, error) {
	// d8 treats a specifier that ends in .wasm as WebAssembly, including a
	// data URL whose payload is only a comment.
	if strings.HasSuffix(url, ".wasm") {
		return "", fmt.Errorf("WebAssembly module '%s' is not supported", url)
	}
	if s, ok := strings.CutPrefix(url, "data:text/javascript,"); ok {
		return s, nil
	}
	path := strings.TrimPrefix(url, "file:///")
	if strings.Contains(path, "://") {
		return "", fmt.Errorf("d8: Reading module from %s is not supported.", path)
	}
	if filepath.VolumeName(path) == "" {
		path = "/" + path
	}
	if s, ok := f.modules[filepath.Base(path)]; ok {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("d8: Error reading module from %s", path)
	}
	src, _ := expand(f.root, string(b), 0)
	return src, nil
}

func (files) InitImportMeta(url string, m *value.Object) { m.Set("url", value.FromString(url)) }

func (files) CheckAttribute(key, value string) error {
	if key == "type" && value != "json" && value != "text" {
		return errors.New("Invalid module type was asserted")
	}
	return nil
}

// part is a script or module of a test. A test with --bundle has several.
type part struct {
	name   string
	module bool
	src    string
}

// bundle splits src into the parts to run and the modules that they import.
func bundle(src string) (run []part, modules map[string]string) {
	modules = map[string]string{}
	loc := marker.FindAllStringSubmatchIndex(src, -1)
	for i, l := range loc {
		end := len(src)
		if i+1 < len(loc) {
			end = loc[i+1][0]
		}
		kind, name, text := src[l[2]:l[3]], "", strings.TrimPrefix(strings.TrimPrefix(src[l[1]:end], "\r"), "\n")
		if l[4] >= 0 {
			name = src[l[4]:l[5]]
		}
		if kind == "MODULE" {
			modules[name] = text
		} else {
			run = append(run, part{name, kind != "SCRIPT", text})
		}
	}
	return run, modules
}

var outHead = regexp.MustCompile(`(?m)^\*%\(basename\)s:(\d+): (.*)\r?\n(?:(.*)\r?\n( *)\^)?`)

// expectedMessage reads what V8 prints about an uncaught exception as
// "line:column: message".
func expectedMessage(out string) (string, bool) {
	m := outHead.FindStringSubmatch(out)
	if m == nil {
		return "", false
	}
	return fmt.Sprintf("%s:%d: %s", m[1], len(m[4])+1, strings.ReplaceAll(strings.TrimSpace(m[2]), "%%", "%")), true
}

// message says the same of err.
func message(ctx context.Context, iso *v8.Isolate, err error) string {
	_, line, col := iso.Where(err)
	var se *ast.SyntaxError
	if errors.As(err, &se) {
		kind := se.Kind
		if kind == "" {
			kind = "SyntaxError"
		}
		return fmt.Sprintf("%d:%d: %s: %s", line, col, kind, se.Msg)
	}
	je, ok := err.(*ignition.JSException)
	if !ok {
		return fmt.Sprint(err)
	}
	iso.SetGlobal("__exc", je.Val)
	v, err := iso.Eval(ctx, `(function(e){ try { return String(e) } catch (_) { return "exception" } })(__exc)`)
	if err != nil {
		return err.Error()
	}
	msg, _, _ := strings.Cut(v.ToString(), "\n")
	return fmt.Sprintf("%d:%d: %s", line, col, msg)
}

// describe asks the thrown value itself for its message, since assertion
// errors build theirs in a toString of their own.
func describe(ctx context.Context, iso *v8.Isolate, err error) string {
	je, ok := err.(*ignition.JSException)
	if !ok {
		return err.Error()
	}
	iso.SetGlobal("__exc", je.Val)
	v, err2 := iso.Eval(ctx, `(function(e){ function where(e) { Error.prepareStackTrace = undefined; let m = /(?:Error|\n).*mjsunit\/(?!mjsunit\.js)([\w\/.-]+:\d+)/.exec(String(e.stack)); return m ? " @" + m[1].replace(/.*:/, "") : "" } try { return (typeof e == "object" && e !== null && e.constructor ? e.constructor.name + ": " + e.message + where(e) : "threw " + String(e)) + "" } catch (_) { return "unprintable exception" } })(__exc)`)
	if err2 != nil || v.Kind() != value.KindString {
		return err.Error()
	}
	return v.Str()
}

// expand inlines d8.file.execute and rewrites %Natives; it returns the name
// of a native it has no meaning for.
func expand(root, src string, depth int) (string, string) {
	src = strings.ReplaceAll(src, "d8.file.execute(", "load(")
	missing := ""
	for _, m := range loads.FindAllStringSubmatch(src, -1) {
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(m[1]))); err == nil && depth < 3 && !strings.HasSuffix(m[1], "mjsunit.js") {
			if _, miss := expand(root, string(b), depth+1); miss != "" {
				missing = miss
			}
		}
	}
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
