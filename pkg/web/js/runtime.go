// Package js runs page JavaScript on the pure-Go 4-tier V8 engine (pkg/web/v8)
// and binds it to the document: Chromium's V8 bindings, much smaller.
//
// The document stays in Go (blink/dom). Scripts see wrapper objects made by
// the prelude (prelude/*.js) that call into Go through one host function per
// area (__dom, __host). Go never holds a JS function: timers, fetches and
// animation frames cross the boundary as integer ids, and Go calls back with
// the id.
//
// A Runtime is owned by one goroutine. Work finished on other goroutines
// (network) comes back through Post and runs on the owner in Run or Settle.
package js

import (
	"container/heap"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/share"
	"godeep/pkg/web/trace"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

//go:embed prelude/*.js
var prelude embed.FS

// Clock is the page's time source. Headless runs use a virtual clock that
// jumps to the next timer; interactive runs use the wall clock.
type Clock interface {
	Now() time.Duration // since the page started
}

type wallClock struct{ start time.Time }

func (c wallClock) Now() time.Duration { return time.Since(c.start) }

// tick is how fine the clock is that a page sees, of a page that isn't alone in
// its process (time_clamper.h).
const tick = 100 * time.Microsecond

// uptime is what the clock of the machine shows when a page starts. As in
// Chromium a page's times are differences of two such, in milliseconds, which
// aren't round; the pages only see that, so any uptime of a few days does.
var uptime = float64(24*3600*1000 + rand.IntN(5*24*3600*1000))

// shownMS is d as performance.now() gives it.
func (c wallClock) shownMS(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return (uptime + float64(d/tick)/10) - uptime
}

// VirtualClock advances only when Settle skips ahead to the next timer.
type VirtualClock struct{ t time.Duration }

func (c *VirtualClock) Now() time.Duration { return c.t }

// Console receives console output and uncaught errors.
// text is what the developer tools show, "" for what they don't; log is what
// Chromium has of it in its log.
type Console func(level, text, log string)

// Runtime is one page's JavaScript world, backed solely by the pure-Go V8 Isolate.
type Runtime struct {
	ctx       context.Context
	cancel    context.CancelFunc
	behind    *Runtime // see Behind
	scripts   scripts
	facts     []errorFacts  // see FactsOf
	stills    value.Value   // see Still
	share     *share.Runner // it takes breaks for the tabs that are seen, and has a limit
	dom       *DOM          // nil in a worker
	clock     Clock
	virtual   *VirtualClock
	steer     *Steering // whose time it is, if the tools steer that
	lastSeq   int       // see RunDue
	console   Console
	said      []*Message // see Watch
	saidSize  int
	stackSize int
	watchers  []*Watcher
	mute      int
	insecure  bool
	shares    *Shares

	// Notice, if set, is told instead of Console of what the browser itself says.
	Notice    func(level, text string)
	lastFault int

	// Deprecated, if set, is told that a script uses something it should not any more.
	Deprecated func(name string)
	// Warned, if set, is told of what the developer tools warn of, once __warns has said
	// what they want to know.
	Warned     func(Warning)
	afterFrame []func()
	framing    bool // the callbacks of a frame run
	// Happened is when what the user does now has happened, if a client says so.
	Happened time.Time
	// OnSharing, if set, is told that a script of a page that isn't isolated makes memory to be shared, or (sent)
	// would send it to another place.
	OnSharing func(sent bool)

	// Trace is what the Performance panel records of the page; nil: nothing.
	Trace       *trace.Page
	recorded    bool // the prelude was told of a recording
	marks       []mark
	measures    int
	interaction float64 // the id of the first that a recording was told of

	// Threw, if set, is told of each error that nothing has caught.
	Threw func(Thrown)

	// Near, if set, is the engine of the page in the window of the tab with that
	// number, if that page is of the same origin and runs on the same goroutine.
	Near func(id int) *Runtime

	// MayGoTo, if set, is what the rules of this page make of the script in a
	// javascript: address that a script of it gives, and whether they let it run.
	MayGoTo func(code string) (string, bool)

	met map[*Runtime]met

	// Idle, if set, is called when Settle on a virtual clock has nothing due,
	// where a window would draw. It reports whether it changed anything.
	Idle func() bool

	timers     timerHeap
	timerDepth int // that of the timer that runs
	timerSeq   int
	rafs       []raf
	frames     int // how many have come
	posted     chan func()
	over       overflow // of Post
	onPost     func()
	pending    int // goroutine work in flight (fetches)

	// Script run limit per task, to stop runaway loops where nobody can; 0:
	// none. The page is not told of it.
	TaskTimeout time.Duration

	hostFns  map[string]func(args []any) (any, error)
	errs     []error
	canvases *canvasHost
	zone     *time.Location // see SetPlace
	v8iso    *v8.Isolate
	Slower   *Slower // may be nil
	trust    bool    // NeedTrust
	first    firstFunctions
	builtins int // properties of the global object that are not the page's

	internalVal value.Value
	hasInternal bool
	modules     int // how many module scripts are at work
	closed      bool

	modLoader    func(url, kind string) (string, error)
	modNormalize func(baseName, moduleName string) (string, error)
	// OnLong is told of the tasks that take 50 ms or more, in performance.now()'s ms.
	OnLong func(begun, took float64)
	tasks  int           // that task is in
	taskAt time.Duration // when the outermost of them began
	// DocumentURL is the address of the page or worker.
	DocumentURL string
	// InlineBase gives import.meta.url of inline modules; DocumentURL if nil.
	InlineBase func() string
	// Muted has the names of scripts from other origins that did not allow
	// this page to read them: errors in them are only "Script error.".
	Muted map[string]bool
	// PrepareModule, if set, gets a module and all it imports for the module
	// loader, and calls ready then, on any goroutine.
	PrepareModule func(referrer, url, kind string, ready func())

	inOrder []*orderedTask // HTML "scripts that execute in order as soon as possible"
}

// Options configure a Runtime.
type Options struct {
	Context context.Context // ends the scripts for good; nil: Close alone does
	// OnPost, when it is set, is called after each Post, from its goroutine:
	// the owner has a task to run.
	OnPost      func()
	Virtual     bool            // virtual time (headless); wall clock otherwise
	Start       time.Time       // when the page was asked for, by the wall clock; zero: now
	Console     Console         // nil: discard
	Engine      *v8.Settings    // nil: the engine's defaults
	ScriptCache *v8.ScriptCache // optional shared compiled script cache
	Insecure    bool            // not a secure context, which lacks much
	Trace       *trace.Page     // see Runtime.Trace
	Shares      *Shares         // what scripts share memory with; nil: self.crossOriginIsolated is false
}

// New starts a runtime backed by a fresh pure-Go V8 Isolate.
func New(opt Options) (*Runtime, error) {
	ctx := opt.Context
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Runtime{
		ctx:         ctx,
		cancel:      cancel,
		console:     opt.Console,
		insecure:    opt.Insecure,
		shares:      opt.Shares,
		Trace:       opt.Trace,
		posted:      make(chan func(), 256),
		onPost:      opt.OnPost,
		TaskTimeout: 20 * time.Second,
		share:       share.From(ctx).Runner(),
		hostFns:     map[string]func([]any) (any, error){},
	}
	if opt.Virtual {
		r.virtual = &VirtualClock{}
		r.clock = r.virtual
	} else {
		if opt.Start.IsZero() {
			opt.Start = time.Now()
		}
		r.clock = wallClock{opt.Start}
	}
	if r.console == nil {
		r.console = func(string, string, string) {}
	}
	cfg := v8.DefaultTierConfig()
	if opt.Engine != nil {
		cfg = opt.Engine.Apply(cfg)
	}
	r.initV8Host(cfg)
	r.v8iso.ScriptCache = opt.ScriptCache
	if r.share != nil {
		r.v8iso.Round = r.share.Round()
		r.share.Size = r.size
	}
	r.registerCore()
	r.v8iso.Global().Set("__isolated", value.FromBool(opt.Shares != nil)) // for the prelude, which takes it away
	r.initCryptoHost()
	r.initCSSOMHost()
	r.initCanvasHost()
	r.initWebAPIHost()
	r.initTextHost()
	r.initWorkerHost()
	return r, nil
}

// Leave is for when the page is gone, though a script of it may still run: its
// timers never fire and the browser does nothing for it any more.
func (r *Runtime) Leave() {
	r.closed = true
	r.timers, r.rafs = nil, nil
}

// Close cancels the runtime context, clears timers, and frees any WebAssembly runtime.
func (r *Runtime) Close() error {
	r.Leave()
	r.part()
	r.v8iso.CloseWasm(context.Background())
	if r.cancel != nil {
		r.cancel()
	}
	r.timers = nil
	r.rafs = nil
	r.internalVal = value.Undefined()
	r.hasInternal = false
	return nil
}

// scripts is the context of the scripts that run, which StopScript ends.
type scripts struct {
	mu   sync.Mutex
	ctx  context.Context
	stop context.CancelFunc
}

// context is called by the owner goroutine only.
func (s *scripts) context(r *Runtime) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil && (r.v8iso == nil || !r.v8iso.Running()) {
		if s.stop != nil {
			s.stop()
		}
		base := r.ctx
		if base == nil {
			base = context.Background()
		}
		s.ctx, s.stop = context.WithCancel(base)
	}
	return s.ctx
}

// StopScript ends the script that is running, if one is, and all that called
// it. The page lives on, and its next task runs. It is safe from any goroutine.
func (r *Runtime) StopScript() {
	r.scripts.mu.Lock()
	defer r.scripts.mu.Unlock()
	if r.scripts.stop != nil {
		r.scripts.stop()
	}
}

func (r *Runtime) taskCtx() (context.Context, context.CancelFunc) {
	base := r.scripts.context(r)
	if r.TaskTimeout > 0 {
		ctx, cancel := context.WithTimeout(base, r.TaskTimeout)
		ctx, end := r.share.Context(ctx)
		return ctx, func() { end(); cancel() }
	}
	return r.share.Context(base)
}

// EvalAny evaluates src in global scope and returns its Go-exported result.
func (r *Runtime) EvalAny(src string) (any, error) {
	ctx, cancel := r.taskCtx()
	defer cancel()
	v, err := r.v8iso.Eval(ctx, src)
	r.microtasks()
	if err != nil {
		return nil, err
	}
	return v8ValueToGo(v), nil
}

// Now is the page clock.
func (r *Runtime) Now() time.Duration { return r.clock.Now() }

// TaskNow is when the task under way began, or Now between tasks. Transitions
// and animations go by it: they stand still while a script runs.
func (r *Runtime) TaskNow() time.Duration {
	if r.tasks > 0 {
		return r.taskAt
	}
	return r.clock.Now()
}

// TaskMS is TaskNow as a time for scripts: that of document.timeline, which
// stands still while a task runs.
func (r *Runtime) TaskMS() float64 { return r.ms(r.TaskNow()) }

// NowMS is performance.now().
func (r *Runtime) NowMS() float64 { return r.ms(r.clock.Now()) }

func (r *Runtime) ms(d time.Duration) float64 {
	switch c := r.clock.(type) {
	case wallClock:
		return c.shownMS(d)
	case steered:
		return wallClock{c.start}.shownMS(d)
	}
	return float64(d) / float64(time.Millisecond)
}

// At is what performance.now() was at t, for any goroutine. ok is false if the
// page has no clock of the wall.
func (r *Runtime) At(t time.Time) (ms float64, ok bool) {
	c, ok := r.clock.(wallClock)
	if v, steers := r.clock.(steered); steers { // which has nothing to do with t
		return wallClock{v.start}.shownMS(v.Now()), true
	}
	if !ok {
		return 0, false
	}
	return c.shownMS(t.Sub(c.start)), true
}

// Errors are the uncaught exceptions so far.
func (r *Runtime) Errors() []error { return r.errs }

// Register exposes fn to the prelude as a global host function on the V8 Isolate.
func (r *Runtime) Register(name string, fn func(args []any) (any, error)) error {
	r.hostFns[name] = fn
	if r.v8iso != nil && fn != nil {
		r.registerV8HostFunc(name, fn)
	}
	return nil
}

// RunPrelude evaluates the embedded prelude files in name order. Bindings
// must be registered first.
func (r *Runtime) RunPrelude() error {
	ctx, cancel := r.taskCtx()
	defer cancel()
	return r.RunPreludeV8(ctx)
}

// EvalText is Eval, and gives what src comes to if that is a string.
func (r *Runtime) EvalText(src, name string) (text string, ok bool, err error) {
	ctx, cancel := r.taskCtx()
	defer cancel()
	r.task(func() {
		var v value.Value
		if v, err = r.v8iso.EvalNamed(ctx, src, name); err != nil {
			r.report(err)
		} else if v.Kind() == value.KindString {
			text, ok = v.Str(), true
		}
		r.microtasks()
	})
	return text, ok, err
}

// Eval runs a classic script as one task (then its microtasks). An
// exception is reported to the console and window.onerror, and returned.
func (r *Runtime) Eval(src, name string) error { return r.EvalAt(src, name, 0, 0) }

// EvalAt is Eval for a script in a document, before which there are line lines
// and, in the line it begins in, col UTF-16 units.
func (r *Runtime) EvalAt(src, name string, line, col int) error {
	ctx, cancel := r.taskCtx()
	defer cancel()
	var err error
	r.task(func() {
		run := func() { _, err = r.v8iso.EvalAt(ctx, src, name, line, col) }
		if r.recorded {
			r.during("EvaluateScript", trace.Args{"url": r.scriptAddress(name), "lineNumber": line + 1, "columnNumber": col + 1}, run)
		} else {
			run()
		}
		if err != nil {
			r.report(err)
		}
		r.microtasks()
	})
	return err
}

// SetModuleLoader registers callbacks for ES module resolution and loading.
func (r *Runtime) SetModuleLoader(loader func(url, kind string) (string, error), normalize func(baseName, moduleName string) (string, error)) {
	r.modLoader = loader
	r.modNormalize = normalize
	r.v8iso.ModuleHost = moduleHost{r}
}

// EvalModule runs an ES module in the runtime's pure-Go V8 Isolate.
func (r *Runtime) EvalModule(src, name string) error { return r.EvalModuleAt(src, name, 0, 0) }

// EvalModuleAt is EvalModule for a module in the document: see EvalAt.
func (r *Runtime) EvalModuleAt(src, name string, line, col int) error {
	ctx, cancel := r.taskCtx()
	defer cancel()
	var err error
	r.task(func() {
		if err = r.evalModule(ctx, src, name, line, col); err != nil {
			r.report(err)
		}
		r.microtasks()
	})
	return err
}

// EvalValue runs src in the global scope (like the DevTools JS console) and
// returns a human-readable string representation of the completion value.
// Formatting runs inside V8 with circular-reference protection so returning
// window, document, or DOM nodes never triggers a Go conversion error.
func (r *Runtime) EvalValue(src, name string) (string, error) {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return "undefined", nil
	}
	encodedSrc, err := json.Marshal(trimmed)
	if err != nil {
		return "", err
	}
	const wrapper = `(function(__code){
		const __fmt = (v, depth, seen) => {
			if (v === undefined) return "undefined";
			if (v === null) return "null";
			const t = typeof v;
			if (t === "string") return JSON.stringify(v);
			if (t === "number" || t === "boolean" || t === "bigint" || t === "symbol") return String(v);
			if (t === "function") return "[Function" + (v.name ? ": " + v.name : "") + "]";
			if (v instanceof Error) return (v.stack || (v.name + ": " + v.message));
			if (v && typeof v === "object" && typeof v.nodeType === "number") {
				if (v.nodeType === 9) return "#document (" + (v.title || "") + ")";
				if (v.nodeType === 3) return "#text " + JSON.stringify((v.nodeValue || "").slice(0, 60));
				if (v.nodeType === 1) {
					let s = "<" + String(v.tagName || "").toLowerCase();
					if (v.id) s += "#" + v.id;
					if (v.className && typeof v.className === "string") {
						const cls = v.className.trim().split(/\s+/).filter(Boolean);
						if (cls.length) s += "." + cls.slice(0, 4).join(".");
					}
					return s + ">";
				}
			}
			if (seen.has(v)) return "[Circular]";
			if (depth >= 2) return Array.isArray(v) ? "[Array(" + v.length + ")]" : "[Object]";
			seen.add(v);
			try {
				if (Array.isArray(v)) {
					const items = [];
					const lim = Math.min(v.length, 30);
					for (let i = 0; i < lim; i++) items.push(__fmt(v[i], depth + 1, seen));
					if (v.length > lim) items.push("... " + (v.length - lim) + " more");
					return "[" + items.join(", ") + "]";
				}
				const keys = Object.keys(v);
				const lim = Math.min(keys.length, 25);
				const parts = [];
				for (let i = 0; i < lim; i++) {
					let valStr;
					try { valStr = __fmt(v[keys[i]], depth + 1, seen); } catch (e) { valStr = "[Throws]"; }
					parts.push(keys[i] + ": " + valStr);
				}
				if (keys.length > lim) parts.push("... +" + (keys.length - lim));
				const tag = v.constructor && v.constructor.name && v.constructor.name !== "Object" ? v.constructor.name + " " : "";
				return tag + "{" + parts.join(", ") + "}";
			} finally {
				seen.delete(v);
			}
		};
		let __res;
		if (/^\{[\s\S]*\}$/.test(__code)) {
			try { __res = (0, eval)("(" + __code + ")"); }
			catch (_) { __res = (0, eval)(__code); }
		} else {
			__res = (0, eval)(__code);
		}
		return __fmt(__res, 0, new Set());
	})(`
	evalCode := wrapper + string(encodedSrc) + ")"
	ctx, cancel := r.taskCtx()
	defer cancel()
	val, err := r.v8iso.Eval(ctx, evalCode)
	if err != nil {
		r.report(err)
		r.microtasks()
		return "", err
	}
	r.microtasks()
	if val.Kind() == value.KindUndefined {
		return "undefined", nil
	}
	return val.ToString(), nil
}

// Call calls a prelude-internal callback or global function as one task, then runs microtasks.
func (r *Runtime) Call(fn string, args ...any) (v any, err error) {
	r.task(func() { v, err = r.call(fn, args...) })
	return v, err
}

func (r *Runtime) call(fn string, args ...any) (any, error) {
	ctx, cancel := r.taskCtx()
	defer cancel()

	v8Args := make([]value.Value, len(args))
	for i, a := range args {
		v8Args[i] = goToV8Value(r.v8iso, a)
	}

	var callee value.Value
	var found bool
	if r.hasInternal && r.internalVal.Kind() == value.KindObject && r.internalVal.Obj() != nil {
		if fv, ok := r.internalVal.Obj().Get(fn); ok && fv.Kind() != value.KindUndefined {
			callee = fv
			found = true
		}
	}
	if !found {
		if fv, ok := r.v8iso.GetGlobal(fn); ok && fv.Kind() != value.KindUndefined {
			callee = fv
			found = true
		}
	}
	if !found {
		err := fmt.Errorf("js: function %q not found", fn)
		r.report(err)
		r.microtasks()
		return nil, err
	}

	res, callErr := r.v8iso.Call(ctx, callee, value.FromObject(r.v8iso.Global()), v8Args)
	if callErr != nil {
		r.report(callErr)
	}
	r.microtasks()
	if callErr != nil {
		return nil, callErr
	}
	return v8ValueToGo(res), nil
}

// DrainMicrotasks drains all pending microtasks on the runtime's V8 Isolate.
func (r *Runtime) DrainMicrotasks(ctx context.Context) error {
	if r.v8iso == nil {
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = r.taskCtx()
		defer cancel()
	}
	return r.v8iso.DrainMicrotasks(ctx)
}

// Behind has the callbacks of r wait until the script of o that runs now has ended, as
// what a tool does to r while o is paused isn't for them to see in the middle of it.
func (r *Runtime) Behind(o *Runtime) {
	if r != o && o.v8iso.Running() {
		r.behind = o
		o.After(0, func() { r.task(r.microtasks) })
	}
}

// microtasks runs the callbacks that wait, unless a script is running: then
// they have to wait until it has ended.
func (r *Runtime) microtasks() {
	if r.v8iso == nil || r.v8iso.Running() {
		return
	}
	if r.behind != nil {
		if r.behind.v8iso.Running() {
			return
		}
		r.behind = nil
	}
	ctx, cancel := r.taskCtx()
	defer cancel()
	if n := r.v8iso.Waiting(); r.recorded && n > 0 {
		if rec, start := r.Trace.On(), clock.Now(); rec != nil {
			defer r.Trace.Since(rec, "RunMicrotasks", "v8.execute", start, trace.Args{"microtask_count": n})
		}
	}
	if err := r.v8iso.DrainMicrotasks(ctx); err != nil {
		r.report(err)
	}
	r.rejections()
}

func (r *Runtime) notice(level, text string) {
	if r.Notice != nil {
		r.Notice(level, text)
		return
	}
	r.console(level, text, "")
}

func (r *Runtime) report(err error) {
	if r.ctx != nil && r.ctx.Err() != nil {
		return // the page has been left
	}
	r.errs = append(r.errs, err)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.notice("warning", "A script ran for longer than "+r.TaskTimeout.String()+" and was stopped.")
		return
	case errors.Is(err, context.Canceled):
		r.notice("warning", "A script was stopped.")
		return
	}
	r.thrown("error", err)
	defer r.callInternal("__reportNested")
	if r.dispatchUncaught(err) {
		return
	}
	r.sayError(err, nil)
	msg := "Uncaught " + strings.TrimPrefix(err.Error(), "Uncaught ")
	var je *ignition.JSException
	if real, _ := r.v8iso.Thrown(err); errors.As(real, &je) && je.Val.Kind() == value.KindObject && je.Val.Obj() != nil {
		if sv, ok := je.Val.Obj().Get("stack"); ok && sv.Kind() == value.KindString && sv.Str() != "" {
			msg = "Uncaught " + strings.TrimRight(sv.Str(), "\n")
		}
	}
	ctx, cancel := r.taskCtx()
	defer cancel()
	r.console("error", msg, r.errorText(ctx, err))
}

// Post queues fn to run on the owner goroutine as a task. It is safe from
// any goroutine and never waits for a place: the owner may be the one that posts
// (scripts can cause any number of tasks in one go, and a page and its frames
// take turns on one goroutine), and would wait for itself. Pair it with Begin so
// Settle waits for it.
func (r *Runtime) Post(fn func()) {
	if r == nil || fn == nil {
		return
	}
	o := &r.over
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.fns) > 0 || !r.TryPost(fn) {
		o.fns = append(o.fns, fn)
	}
}

// Begin marks work in flight on another goroutine that will Post its
// result; Settle waits for it. The posted function must call Done.
func (r *Runtime) Begin() { r.pending++ }

// Done ends work started by Begin. Call it on the owner goroutine.
func (r *Runtime) Done() { r.pending-- }

// timers

type timer struct {
	id, seq  int
	due      time.Duration
	interval time.Duration
	repeat   bool
	own      bool // it is for something else than setTimeout
	depth    int  // how many timers led to it, each set by the one before
	index    int
	task     *v8.Task
	fn       func() // of the browser itself (After), else the script's with id
}

// raf is a callback of requestAnimationFrame.
type raf struct {
	id   int
	task *v8.Task
}

type timerHeap []*timer

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	if h[i].due != h[j].due {
		return h[i].due < h[j].due
	}
	return h[i].seq < h[j].seq
}
func (h timerHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *timerHeap) Push(x any)   { t := x.(*timer); t.index = len(*h); *h = append(*h, t) }
func (h *timerHeap) Pop() any     { o := *h; t := o[len(o)-1]; *h = o[:len(o)-1]; return t }
func (h timerHeap) find(id int) *timer {
	for _, t := range h {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (r *Runtime) registerCore() {
	r.Register("__timer", func(a []any) (any, error) {
		// __timer(id, ms, repeat) or __timer(id, -1) to clear
		if len(a) < 2 {
			return nil, errors.New("__timer: args")
		}
		id, ms := toInt(a[0]), toFloat(a[1])
		if ms < 0 {
			if t := r.timers.find(id); t != nil {
				heap.Remove(&r.timers, t.index)
				if r.recorded && id > 0 && !t.own {
					r.asked("TimerRemove", trace.Args{"timerId": id})
				}
			}
			return nil, nil
		}
		if ms < 0 || ms != ms {
			ms = 0
		}
		d := time.Duration(ms * float64(time.Millisecond))
		repeat := len(a) > 2 && a[2] == true
		depth := r.timerDepth + 1
		if id < 0 { // __task
			depth = 0
		}
		if depth > deepTimer {
			d = max(d, deepDelay)
		}
		own := len(a) > 3 && a[3] == true
		r.timerSeq++
		heap.Push(&r.timers, &timer{id: id, own: own, seq: r.timerSeq, due: r.clock.Now() + d, interval: d, repeat: repeat, depth: depth,
			task: r.v8iso.ScheduleFor(repeat, "setTimeout", "setInterval", "requestIdleCallback")})
		if r.recorded && id > 0 && !own {
			r.asked("TimerInstall", trace.Args{"timerId": id, "timeout": ms, "singleShot": !repeat})
		}
		return nil, nil
	})
	r.Register("__raf", func(a []any) (any, error) {
		r.rafs = append(r.rafs, raf{toInt(a[0]), r.v8iso.ScheduleFor(false, "requestAnimationFrame")})
		if r.recorded {
			r.asked("RequestAnimationFrame", trace.Args{"id": toInt(a[0])})
		}
		return nil, nil
	})
	r.Register("__now", func(a []any) (any, error) { // with an argument: when what the user does has happened
		if len(a) > 0 && !r.Happened.IsZero() {
			if at, ok := r.At(r.Happened); ok {
				return at, nil
			}
		}
		return r.NowMS(), nil
	})
	r.initSaid()
	r.initChains()
	r.initFacts()
}

// Timers that deepTimer others led to wait at least deepDelay, as in Blink
// (core/scheduler/dom_timer.cc).
const (
	deepTimer = 6
	deepDelay = 4 * time.Millisecond
)

// timerBudget is how long runDue fires timers before it lets the owner loop
// draw and take input. One long callback can still take longer.
const timerBudget = 12 * time.Millisecond

// runDue fires timers due by now, until timerBudget is spent; the rest stay
// due (NextTimer is then 0). It reports whether any ran.
func (r *Runtime) runDue() bool {
	ran := false
	if r.lastSeq == 0 && r.steer.Halted() {
		return false
	}
	now := r.clock.Now()
	start := time.Now()
	for len(r.timers) > 0 && r.timers[0].due <= now && (!ran || time.Since(start) < timerBudget || r.lastSeq > 0) {
		if r.lastSeq > 0 && r.timers[0].seq > r.lastSeq || r.steer.ran() {
			break
		}
		t := heap.Pop(&r.timers).(*timer)
		depth := t.depth
		if t.repeat {
			if t.depth++; t.depth > deepTimer {
				t.interval = max(t.interval, deepDelay)
			}
			r.timerSeq++
			t.seq = r.timerSeq
			t.due = now + t.interval
			heap.Push(&r.timers, t)
		}
		if t.fn != nil {
			t.fn()
		} else {
			r.timerDepth = depth
			fire := func() { r.v8iso.Run(t.task, func() { r.Call("__fireTimer", t.id) }) }
			if r.recorded && t.id > 0 && !t.own {
				r.task(func() { r.during("TimerFire", trace.Args{"timerId": t.id}, fire) })
			} else {
				r.task(fire)
			}
			r.timerDepth = 0
		}
		ran = true
	}
	return ran
}

// Task is the function of the prelude that calls another in a task of its own.
func (r *Runtime) Task() value.Value {
	f, _ := r.internalVal.Obj().Get("__task")
	return f
}

// FetchTrack is __fetchTrack of the prelude, which gets the file of a <track>.
func (r *Runtime) FetchTrack() value.Value {
	f, _ := r.internalVal.Obj().Get("__fetchTrack")
	return f
}

// After calls fn, a task of the browser itself, once d of page time has
// passed. Settle doesn't wait for it by the wall clock. Owner goroutine only.
func (r *Runtime) After(d time.Duration, fn func()) {
	r.timerSeq++
	heap.Push(&r.timers, &timer{id: -1, seq: r.timerSeq, due: r.clock.Now() + max(d, 0), fn: fn})
}

// Frames is how many frames have come.
func (r *Runtime) Frames() int { return r.frames }

// AfterFrame calls fn, a task of the browser itself, after the next frame and what its
// callbacks post without a delay, and reports whether scripts wait for one or are in one
// that a debugger holds; if not, fn is not called. Owner goroutine only.
func (r *Runtime) AfterFrame(fn func()) bool {
	if len(r.rafs) == 0 && !r.framing {
		return false
	}
	r.afterFrame = append(r.afterFrame, fn)
	return true
}

// Frame runs pending animation-frame callbacks.
func (r *Runtime) Frame() bool {
	if len(r.rafs) == 0 {
		return false
	}
	ids, now := r.rafs, r.NowMS()
	r.rafs = nil
	r.frames++
	r.framing = true
	defer func() { r.framing = false }()
	r.task(func() {
		r.call("__startFrames")
		for _, f := range ids {
			fire := func() { r.v8iso.Run(f.task, func() { r.call("__fireFrame", f.id, now) }) }
			if r.recorded {
				r.during("FireAnimationFrame", trace.Args{"id": f.id}, fire)
				continue
			}
			fire()
		}
		r.call("__endFrames")
	})
	l := r.afterFrame
	r.afterFrame = nil
	for _, fn := range l {
		r.After(2*time.Millisecond, fn)
	}
	return true
}

// Settle runs the page until nothing is left to do or until limit of page
// time has passed: posted tasks, due timers, animation frames (every 16 ms
// of page time) and, with a virtual clock, skips ahead to the next timer.
// Network work in flight is waited for in real time, up to wait.
func (r *Runtime) Settle(ctx context.Context, limit, wait time.Duration) error {
	s := r.Settling(limit, wait)
	for {
		done, sleep, err := s.Step(ctx, time.Hour)
		if done || err != nil {
			return err
		}
		select {
		case fn := <-r.posted:
			fn()
			r.microtasks()
		case <-time.After(sleep):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Settling is a Settle that goes step by step.
type Settling struct {
	r                       *Runtime
	limit, start, nextFrame time.Duration
	deadline                time.Time
	Hidden                  bool // nobody sees the page: no animation frames
}

// Settling starts one.
func (r *Runtime) Settling(limit, wait time.Duration) *Settling {
	return &Settling{r: r, limit: limit, start: r.clock.Now(), nextFrame: r.clock.Now() + frameTime, deadline: time.Now().Add(wait)}
}

const frameTime = 16 * time.Millisecond

// Step does what there is to do now, for about budget. Then it says how long to
// wait for more, or that the page has settled. Owner goroutine only.
func (s *Settling) Step(ctx context.Context, budget time.Duration) (done bool, sleep time.Duration, err error) {
	r, start, limit := s.r, s.start, s.limit
	for began := time.Now(); ; {
		if err := ctx.Err(); err != nil {
			return false, 0, err
		}
		if r.ctx != nil {
			if err := r.ctx.Err(); err != nil {
				return false, 0, err
			}
		}
		if time.Since(began) > budget {
			return false, 0, nil
		}
		select {
		case fn := <-r.posted:
			fn()
			r.microtasks()
			continue
		default:
		}
		if r.runDue() {
			continue
		}
		if len(r.rafs) > 0 && !s.Hidden && r.clock.Now() >= s.nextFrame {
			r.Frame()
			s.nextFrame = r.clock.Now() + frameTime
			continue
		}
		if r.clock.Now()-start >= limit {
			return true, 0, nil
		}
		if r.virtual != nil && r.Idle != nil && r.Idle() {
			continue
		}
		// Nothing due now. What is the next thing?
		next := time.Duration(-1)
		if r.virtual != nil && len(r.timers) > 0 {
			next = r.timers[0].due
		} else {
			for _, t := range r.timers {
				if t.fn == nil && (next < 0 || t.due < next) {
					next = t.due
				}
			}
		}
		if len(r.rafs) > 0 && !s.Hidden && (next < 0 || s.nextFrame < next) {
			next = s.nextFrame
		}
		if r.virtual != nil && next >= 0 && r.pending == 0 {
			if next > start+limit {
				next = start + limit
			}
			if next > r.virtual.t {
				r.virtual.t = next
			}
			continue
		}
		if next < 0 && r.pending == 0 {
			return true, 0, nil // idle
		}
		// Wait in real time for network work or (wall clock) the next timer.
		sleep = 50 * time.Millisecond
		if r.virtual == nil && next >= 0 {
			if d := next - r.clock.Now(); d < sleep {
				sleep = max(d, 0)
			}
		}
		return time.Now().After(s.deadline), sleep, nil
	}
}

// Posted is the channel of posted tasks, for an interactive owner loop
// that selects on it together with input; run each with RunPosted.
func (r *Runtime) Posted() <-chan func() { return r.posted }

// RunPosted runs one posted task and its microtasks.
func (r *Runtime) RunPosted(fn func()) { r.task(func() { fn(); r.microtasks() }) }

// longTask is how long a task takes that others are kept waiting by.
const longTask = 50 * time.Millisecond

// task runs fn, which may be a part of another task.
func (r *Runtime) task(fn func()) {
	begun := r.clock.Now()
	if r.tasks == 0 {
		r.taskAt = begun
	}
	r.tasks++
	func() {
		defer func() { r.tasks-- }()
		if r.recorded || r.Trace.Measured() {
			defer r.Trace.Task()()
		}
		fn()
	}()
	if d := r.clock.Now() - begun; r.tasks == 0 && d >= longTask && r.OnLong != nil {
		r.OnLong(r.ms(begun), r.ms(begun+d)-r.ms(begun))
	}
}

// Tick fires due timers and, if frame is true, animation frames. For an
// interactive owner loop; NextTimer says when to call it again.
func (r *Runtime) Tick(frame bool) {
	r.runDue()
	if frame {
		r.Frame()
	}
}

// NextTimer is how long until the next timer is due (ok false if none).
func (r *Runtime) NextTimer() (time.Duration, bool) {
	if len(r.timers) == 0 || r.steer.Halted() {
		return 0, false
	}
	if r.steer.Steers() && r.timers[0].due > r.clock.Now() {
		return 2 * time.Millisecond, true // time may pass at any moment
	}
	return max(r.timers[0].due-r.clock.Now(), 0), true
}

// WantsFrame reports whether animation-frame callbacks are waiting.
func (r *Runtime) WantsFrame() bool { return len(r.rafs) > 0 }

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return 0
}

func toStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// orderedTask is one entry of the in-order list: run is set once its
// resource has arrived.
type orderedTask struct {
	ready bool
	run   func()
}

// ReserveInOrder appends an entry to the page's in-order task list (HTML's
// "list of scripts that will execute in order as soon as possible", used for
// dynamically inserted <script src> with async = false) and returns the
// function that completes it. Completing an entry runs it and every entry
// after it that is already complete, in reservation order; an entry whose
// predecessors are still pending waits for them. Completing an entry again
// does nothing. Both must be called on the goroutine that owns the Runtime
// (the one that runs Posted tasks).
func (r *Runtime) ReserveInOrder() (complete func(run func())) {
	t := &orderedTask{}
	r.inOrder = append(r.inOrder, t)
	return func(run func()) {
		if t.ready {
			return
		}
		t.ready, t.run = true, run
		for len(r.inOrder) > 0 && r.inOrder[0].ready {
			head := r.inOrder[0]
			r.inOrder[0] = nil
			r.inOrder = r.inOrder[1:]
			if head.run != nil {
				fn := head.run
				head.run = nil
				fn()
			}
		}
	}
}

// InOrderPending is the number of in-order entries still waiting to run.
func (r *Runtime) InOrderPending() int { return len(r.inOrder) }
