package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// TestV8Suite runs V8's own tests of its inspector (test/inspector in V8's sources,
// which GODEEP_V8_INSPECTOR names) and compares what they print with what V8 prints.
// GODEEP_V8_FILTER is a pattern for the names. The lines that differ go in the folder
// GODEEP_V8_OUT. A page stands where V8's tester has a bare context, so what is told
// of the global object differs.
func TestV8Suite(t *testing.T) {
	root := filepath.Clean(os.Getenv("GODEEP_V8_INSPECTOR"))
	if root == "." {
		t.Skip("GODEEP_V8_INSPECTOR is not set")
	}
	filter := regexp.MustCompile(os.Getenv("GODEEP_V8_FILTER"))
	out := os.Getenv("GODEEP_V8_OUT")
	address := site(t, map[string]string{"/": ""}) + "/"
	total, passed := map[string]int{}, map[string]int{}
	var failed []string
	slow := ""
	var differ strings.Builder
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		name, ok := strings.CutSuffix(filepath.ToSlash(strings.TrimPrefix(path, root)), "-expected.txt")
		if name = strings.TrimPrefix(name, "/"); err != nil || !ok || !filter.MatchString(name) {
			return nil
		}
		dir, _, _ := strings.Cut(name, "/")
		total[dir]++
		want, _ := os.ReadFile(path)
		began := time.Now()
		got := runV8Test(t, address, root, name)
		if d := time.Since(began); d > 2*time.Second {
			slow += fmt.Sprintf("\n%s %v", name, d.Round(time.Millisecond))
		}
		a, b := v8Lines(string(want)), v8Lines(got)
		if slices.Equal(a, b) {
			passed[dir]++
			return nil
		}
		failed = append(failed, name)
		if out != "" {
			d := firstDifference(a, b)
			differ.WriteString("=== " + name + "\n" + d + "\n")
			_ = os.WriteFile(filepath.Join(out, strings.ReplaceAll(name, "/", "_")+".txt"), []byte(d+"\n---- all\n"+got), 0o644)
		}
		return nil
	})
	t.Log("slow:", slow)
	for dir, n := range total {
		t.Logf("%s: %d of %d", dir, passed[dir], n)
	}
	if out != "" {
		_ = os.WriteFile(filepath.Join(out, "differ.txt"), []byte(differ.String()), 0o644)
		_ = os.WriteFile(filepath.Join(out, "failed.txt"), []byte(strings.Join(failed, "\n")), 0o644)
	}
}

func v8Lines(s string) (l []string) {
	for _, x := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if x = strings.TrimRight(x, " "); x != "" {
			l = append(l, x)
		}
	}
	return l
}

func firstDifference(want, got []string) string {
	i := 0
	for i < len(want) && i < len(got) && want[i] == got[i] {
		i++
	}
	part := func(l []string) string { return strings.Join(l[max(0, min(i-3, len(l))):min(i+8, len(l))], "\n") }
	return fmt.Sprintf("line %d\n---- V8\n%s\n---- here\n%s", i, part(want), part(got))
}

// v8Tester is the program inspector-test: the test in an engine of its own, and the
// page that it inspects.
type v8Tester struct {
	b        *tab
	front    *v8.Isolate
	out      strings.Builder
	over     bool
	sessions map[int]*Session
	tasks    []func() // of the test
	last     int
}

func runV8Test(t *testing.T, address, root, name string) (text string) {
	x := &v8Tester{b: &tab{t: t, fetcher: newTab(t, address).fetcher, ctx: t.Context()}, front: v8.NewIsolate(v8.TierConfig{}), sessions: map[int]*Session{}}
	defer func() {
		if e := recover(); e != nil {
			text = x.out.String() + fmt.Sprint("PANIC ", e, "\n", string(debug.Stack()))
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	x.b.ctx = ctx
	x.b.Navigate(address)
	last := time.Now()
	x.b.idle = func() {
		if x.front1(ctx) {
			last = time.Now()
		}
		if x.over || time.Since(last) > 5*time.Second {
			cancel()
		}
	}
	defer func() { _ = x.b.page.Close() }()
	x.b.shown = func() {
		for _, s := range x.sessions {
			s.Shows()
		}
	}
	x.utils(ctx, root)
	x.helpers()
	x.b.page.Runtime.TaskTimeout = 15 * time.Second
	for _, f := range []string{"protocol-test.js", name + ".js"} {
		src, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return err.Error()
		}
		if _, err = x.front.EvalNamed(ctx, string(src), "test/inspector/"+f); err != nil {
			return x.out.String() + "FRONT " + err.Error()
		}
		_ = x.front.Checkpoint(ctx)
	}
	idle := time.Now()
	for !x.over && ctx.Err() == nil && time.Since(idle) < 700*time.Millisecond {
		if x.step(ctx) {
			idle = time.Now()
		}
	}
	if !x.over {
		x.out.WriteString("NOT COMPLETE\n")
	}
	for _, s := range x.sessions {
		s.Close()
	}
	return x.out.String()
}

// front1 does what waits on the side of the test.
func (x *v8Tester) front1(ctx context.Context) (did bool) {
	for len(x.tasks) > 0 && !x.over {
		fn := x.tasks[0]
		x.tasks = x.tasks[1:]
		fn()
		_ = x.front.Checkpoint(ctx)
		did = true
	}
	return did
}

// step does what waits, on either side.
func (x *v8Tester) step(ctx context.Context) (did bool) {
	did = x.front1(ctx)
	x.b.mu.Lock()
	did = did || len(x.b.queue) > 0
	x.b.mu.Unlock()
	if !x.over {
		x.b.tick()
		if !did {
			time.Sleep(200 * time.Microsecond)
		}
	}
	return did
}

func (x *v8Tester) utils(ctx context.Context, root string) {
	iso := x.front
	u := value.NewObject(iso.Shapes(), nil)
	set := func(name string, fn func(a []value.Value) (value.Value, error)) {
		u.Set(name, iso.NewFunction(name, 0, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			a = slices.Clone(a) // some of it is used later
			for len(a) < 7 {
				a = append(a, value.Undefined())
			}
			return fn(a)
		}))
	}
	none := func([]value.Value) (value.Value, error) { return value.Undefined(), nil }
	modules := map[string]string{}
	page := func(fn func(r *js.Runtime)) {
		var run func(p2 *content.Page)
		run = func(p2 *content.Page) {
			for _, s := range x.sessions {
				if h := s.shared.Load(); h != nil && h.paused { // only commands are done then
					x.b.Do(run)
					return
				}
			}
			_ = p2.EnsureJS()
			fn(p2.Runtime)
		}
		for _, id := range slices.Sorted(maps.Keys(x.sessions)) {
			x.sessions[id].give(run, false) // in line with the commands
			return
		}
		x.b.Do(run)
	}
	u.Set("print", iso.NewFunction("print", 0, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if !x.over {
			for _, v := range a[:min(1, len(a))] {
				x.out.WriteString(v.ToString())
			}
			x.out.WriteString("\n")
		}
		return value.Undefined(), nil
	}))
	set("quit", func([]value.Value) (value.Value, error) { x.over = true; return value.Undefined(), nil })
	for _, name := range []string{"setlocale", "setMemoryInfoForTest", "setLogConsoleApiMessageCalls", "setAdditionalConsoleApi", "setLogMaxAsyncCallStackDepthChanged",
		"interruptForMessages", "setCurrentTimeMSForTest", "createContext"} {
		set(name, none)
	}
	each := func(fn func(*Session)) {
		x.b.Do(func(*content.Page) {
			for _, id := range slices.Sorted(maps.Keys(x.sessions)) {
				fn(x.sessions[id])
			}
		})
	}
	set("schedulePauseOnNextStatement", func(a []value.Value) (value.Value, error) {
		why, data := a[1].ToString(), dataOf(a[2])
		each(func(s *Session) { s.SchedulePause(why, data) })
		return value.Undefined(), nil
	})
	set("cancelPauseOnNextStatement", func([]value.Value) (value.Value, error) {
		each((*Session).CancelPause)
		return value.Undefined(), nil
	})
	read := func(a []value.Value) (value.Value, error) {
		b, err := os.ReadFile(filepath.Join(root, "..", "..", a[0].Str()))
		if err != nil {
			return value.Undefined(), iso.ThrowError("Error", "Error reading file")
		}
		return value.FromString(string(b)), nil
	}
	set("read", read)
	set("load", func(a []value.Value) (value.Value, error) {
		s, err := read(a)
		if err == nil {
			_, err = iso.EvalNamed(ctx, s.Str(), a[0].Str())
		}
		return value.Undefined(), err
	})
	set("compileAndRunWithOrigin", func(a []value.Value) (value.Value, error) {
		a[1] = value.FromString(natives.ReplaceAllString(a[1].Str(), "_$1("))
		page(func(r *js.Runtime) {
			if a[5].Truthy() {
				modules[a[2].Str()] = a[1].Str()
				r.SetModuleLoader(func(url, _ string) (string, error) {
					if s, ok := modules[url]; ok {
						return s, nil
					}
					return "", errors.New("no such module")
				}, func(_, name string) (string, error) { return name, nil })
				if err := r.EvalModule(a[1].Str(), a[2].Str()); err != nil && os.Getenv("GODEEP_V8_ERRORS") != "" {
					x.out.WriteString("MODULE " + err.Error() + "\n")
				}
				return
			}
			if err := r.EvalAt(a[1].Str(), a[2].Str(), int(a[3].ToNumber()), int(a[4].ToNumber())); err != nil && os.Getenv("GODEEP_V8_ERRORS") != "" {
				x.out.WriteString("SCRIPT " + err.Error() + "\n")
			}
		})
		return value.Undefined(), nil
	})
	set("compileAndRunWrapped", func(a []value.Value) (value.Value, error) {
		page(func(r *js.Runtime) { _ = r.EvalAt("(function () {"+a[1].Str()+"\n})()", a[2].Str(), 0, 0) })
		return value.Undefined(), nil
	})
	set("createContextGroup", func([]value.Value) (value.Value, error) { x.last++; return value.Smi(int32(x.last)), nil })
	set("resetContextGroup", func([]value.Value) (value.Value, error) { x.b.Reload(false); return value.Undefined(), nil })
	set("connectSession", func(a []value.Value) (value.Value, error) {
		x.last++
		f := a[2]
		x.sessions[x.last] = NewSession(x.b, func(m []byte) {
			x.tasks = append(x.tasks, func() {
				if _, err := iso.Call(ctx, f, value.Undefined(), []value.Value{value.FromString(plainMessage(string(m)))}); err != nil {
					x.out.WriteString("FRONT " + err.Error() + "\n")
				}
			})
		})
		return value.Smi(int32(x.last)), nil
	})
	set("disconnectSession", func(a []value.Value) (value.Value, error) {
		id := int(a[0].ToNumber())
		if s := x.sessions[id]; s != nil {
			s.Close()
			delete(x.sessions, id)
		}
		return value.FromString(""), nil
	})
	set("sendMessageToBackend", func(a []value.Value) (value.Value, error) {
		if s := x.sessions[int(a[0].ToNumber())]; s != nil {
			s.Receive([]byte(natives.ReplaceAllString(a[1].Str(), "_$1(")))
		}
		return value.Undefined(), nil
	})
	set("stop", none)
	set("waitForDebugger", none)
	iso.SetGlobal("utils", value.FromObject(u))
	iso.SetGlobal("quit", iso.NewFunction("quit", 0, func(context.Context, value.Value, []value.Value) (value.Value, error) {
		x.over = true
		return value.Undefined(), nil
	}))
}

// natives are V8's own functions, which its shell has with a flag. Here they are plain
// ones, whose names are as long.
var natives = regexp.MustCompile(`%([A-Z][A-Za-z]+)\(`)

// auxData is what the context of a page has and one of V8's tester hasn't.
var auxData = regexp.MustCompile(`,?"(executionContextAuxData|auxData)":\{[^{}]*\}`)

// The global object of V8's tester is called global.
var global = strings.NewReplacer(`"className":"Window","description":"Window"`, `"className":"global","description":"global"`)

func plainMessage(m string) string {
	m = global.Replace(m)
	m = strings.ReplaceAll(auxData.ReplaceAllString(m, ""), "{,", "{")
	return renamed.ReplaceAllString(m, "%$1(")
}

var renamed = regexp.MustCompile(`\b_([A-Z][A-Za-z]+)\(`)

// dataOf is what a pause is told with, or nil: a JSON text that has an object.
func dataOf(v value.Value) any {
	var m map[string]any
	if json.Unmarshal([]byte(v.ToString()), &m) != nil || m == nil {
		return nil
	}
	return m
}

// helpers gives the page the object inspector.
func (x *v8Tester) helpers() {
	r := x.b.page
	if err := r.EnsureJS(); err != nil {
		x.out.WriteString(err.Error())
		return
	}
	iso := r.Runtime.V8()
	o := value.NewObject(iso.Shapes(), nil)
	set := func(name string, fn value.NativeFunc) { o.Set(name, iso.NewFunction(name, 0, fn)) }
	for _, name := range []string{"fireContextCreated", "fireContextDestroyed", "freeContext", "addInspectedObject", "dumpAsyncTaskStacksStateForTest",
		"markObjectAsNotInspectable", "storeCurrentStackTrace", "externalAsyncTaskStarted", "externalAsyncTaskFinished", "setAllowCodeGenerationFromStrings",
		"setResourceNamePrefix", "runNestedMessageLoop", "disconnectSession"} {
		set(name, func(context.Context, value.Value, []value.Value) (value.Value, error) { return value.Undefined(), nil })
	}
	call := func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		return iso.Call(ctx, a[0], value.Undefined(), nil)
	}
	for name, fn := range map[string]value.NativeFunc{
		"PerformMicrotaskCheckpoint": func(ctx context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			return value.Undefined(), iso.Checkpoint(ctx)
		},
		"EnqueueMicrotask": func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			f, _ := iso.Global().Get("queueMicrotask")
			return iso.Call(ctx, f, value.Undefined(), a[:1])
		},
		"CollectGarbage": func(context.Context, value.Value, []value.Value) (value.Value, error) {
			runtime.GC()
			return value.Undefined(), nil
		},
		"ScheduleBreak": func(context.Context, value.Value, []value.Value) (value.Value, error) {
			iso.Ask(v8.AskPause)
			return value.Undefined(), nil
		},
	} {
		iso.SetGlobal("_"+name, iso.NewFunction(name, 0, fn))
	}
	for _, name := range []string{"PrepareFunctionForOptimization", "OptimizeFunctionOnNextCall", "NeverOptimizeFunction", "OptimizeOsr", "DeoptimizeFunction",
		"WaitForBackgroundOptimization", "OptimizeMaglevOnNextCall", "FinalizeOptimization", "DisableOptimizationFinalization", "EnsureFeedbackVectorForFunction",
		"CompileBaseline", "ClearStepping"} {
		iso.SetGlobal("_"+name, iso.NewFunction(name, 0, func(context.Context, value.Value, []value.Value) (value.Value, error) { return value.Undefined(), nil }))
	}
	set("callbackForTests", call)
	set("setMaxAsyncTaskStacks", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		iso.LimitChains(int(a[0].ToNumber()), -1)
		return value.Undefined(), nil
	})
	each := func(fn func(*Session)) {
		for _, id := range slices.Sorted(maps.Keys(x.sessions)) {
			fn(x.sessions[id])
		}
	}
	set("breakProgram", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		each(func(s *Session) { s.BreakProgram(a[0].ToString(), dataOf(a[1])) })
		return value.Undefined(), nil
	})
	set("callWithScheduledBreak", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		each(func(s *Session) { s.SchedulePause(a[1].ToString(), dataOf(a[2])) })
		v, err := iso.Call(ctx, a[0], value.Undefined(), nil)
		each((*Session).CancelPause)
		return v, err
	})
	// The test goes on while a script runs, as it does in a thread of its own.
	const pump = v8.Ask(1 << 20)
	iso.OnAsk(pump, func(ctx context.Context) error {
		x.front1(ctx)
		iso.Ask(pump)
		return nil
	})
	iso.Ask(pump)
	set("scheduleWithAsyncStack", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		later, _ := iso.Global().Get("setTimeout")
		return iso.Call(ctx, later, value.Undefined(), a[:1])
	})
	iso.SetGlobal("inspector", value.FromObject(o))
}
