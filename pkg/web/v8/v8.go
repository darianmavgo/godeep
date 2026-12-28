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
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"godeep/board/clock"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/collate"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/native"
	"godeep/pkg/web/v8/value"
)

type (
	// V is a JavaScript value.
	V = value.Value
	// Ctx is the context of a running script.
	Ctx = context.Context
)

// Isolate is an isolated pure-Go V8 JavaScript execution instance with its own
// Hidden Class (Shape) tree, global object, prototypes, call stack, and 4-tier pipeline.
type Isolate struct {
	*realmState // of the realm that runs

	// OnBreakIterator, if set, is told of each Intl.v8BreakIterator that is made.
	OnBreakIterator func()
	// OnSharedMemory, if set, is told of each SharedArrayBuffer of a WebAssembly.Memory that is made.
	OnSharedMemory func()

	// OnChains, if set, is told when somebody wants to know what led to a function that the
	// browser calls (Schedule), and when nobody does any more.
	// Debugger is the id of the tools' debugger, while there is one.
	Debugger string
	OnChains func(on bool)
	chained  bool

	frames  ignition.FramePool
	started []started // scripts whose unused syntax trees are still there
	shapes  *value.ShapeTree
	guarded guarded
	shown   map[*value.Function]string // names that MarkBuiltin gave to functions without one
	buffers atomic.Int64               // the last value.JSArrayBuffer.Number

	collation *collate.Order // of localeCompare without a language
	place     *place         // nil: this computer's

	symFor    map[string]*value.Symbol
	symbolID  uint64
	intlWho   string // the function that makes an Intl object, for messages
	templates map[string]V
	// Busy, if set, is told when the host calls a script while none runs, and the
	// function that it returns when that is over.
	Busy func() func()
	// Compiled, if set, is told of each script of the page once it is compiled.
	Compiled func(s *Script, began time.Time)
	// Adopted, if set, is told of each script of the page before it runs, one that was
	// compiled earlier too.
	Adopted func(s *Script)

	ctx          Ctx // of the latest call, for promises settled by the host
	microtasks   []func(Ctx)
	kept         map[V]struct{} // what WeakRefs have shown in this job
	collected    *collected     // apart: a cleanup that points into the Isolate would keep it
	tasks        uint64
	wasm         *wasmStore
	wasmURL      string       // of the next module, if it is loaded
	calls        uint64       // direct calls, to look at the context now and then
	given        *Allocations // while they are sampled
	waiters      []waiter
	re           regExpState
	checks       *checks // while nothing may have a side effect, or nil
	ending       func()  // of Terminate, until a script has ended for it
	entered      bool    // whether hears wants to know of calls
	draining     bool
	jobBase      *ignition.CallInfo     // top of the stack when the current job began
	passing      bool                   // the next reaction hands a rejection on (finally)
	jobPromise   *value.JSPromise       // settled by the current job, unless its function has one
	rejected     []*value.JSPromise     // rejected before a handler was attached
	Owner        any                    // whoever runs the scripts, for ForHome
	LateHandler  func(*value.JSPromise) // hears of a handler that came after the host was told
	trackRejects bool
	thrownFrom   int // see KeepThrown

	cfg TierConfig
	// privateOnNonExtensible is V8's --js-nonextensible-applies-to-private,
	// shipped on: a private member cannot be added to a non-extensible object.
	privateOnNonExtensible bool
	disallowCodegen        bool
	codegenError           string
	CodegenRefused         func() // if set, is told when that has made something throw
	// CodeFilter, if it is a function, says what eval runs of a value that is no
	// string: a text, or undefined to give the value back. With FilterCode it is
	// asked for strings and for what the Function constructors make too, and null
	// refuses one.
	CodeFilter         V
	FilterCode         bool
	unsafeFunctionCtor bool
	experimentalRegexp bool
	hiddenFns          map[*value.Function]bool
	randSeed           uint64
	randS0, randS1     uint64
	bufferLimit        int
	bufCharges         []bufCharge
	top                *ignition.CallInfo
	asPage             *ignition.CallInfo // see AsPage
	freeInfo           *ignition.CallInfo
	depth              int
	slots              int // registers and arguments of the frames now running
	maxDepth           int
	stackSlots         int
	smallFrame         int // minFrame, once known
	parseDepth         int
	noBlock            bool // Atomics.wait throws
	realms             []jsRealm
	realmOf            map[*value.Object]realmMark
	nextToken          int
	visits             int    // the calls from other pages' scripts that run now
	came               *entry // the latest of them, or nil
	internal           bool   // the script that is being compiled is the host's
	regs               []V
	regTop             int
	fullRegs           []usedRegs
	spareRegs          []V
	joining            []any // arrays being joined, to stop cycles
	typedReaders       bool  // a %TypedArray%.prototype reader is running
	preparing          bool  // Error.prepareStackTrace is running

	// Start runs fn on a new goroutine. Worker uses it. The host may replace
	// it so the goroutine is accounted to a Proc.
	Start func(func())
	// ScriptCache, if set, caches compiled Ignition bytecode across isolates
	// (reloads, tabs, frames, workers) so repeat loads skip parsing and top-level
	// compilation.
	ScriptCache *ScriptCache
	// ReadFile loads a script for Worker and importScripts.
	ReadFile func(name string) (string, error)
	// PrepareWorker, if set, runs on each new worker isolate before its script.
	PrepareWorker func(*Isolate)
	// Clock, if set, is what the date is instead of the computer's.
	Clock func() time.Time
	// Round, if set, changes when scripts are to look at their context at the
	// next call of a built-in: one can take much memory.
	Round    *atomic.Uint32
	round    uint32
	wake     chan struct{}
	pendMu   sync.Mutex
	pending  []waiter
	kids     []*d8Worker
	nextWait uint64

	// ModuleHost loads modules; without it every import fails.
	ModuleHost   ModuleHost
	modules      map[string]*module // by URL, and type if not JavaScript
	asyncModules int                // counts modules as they become async
	metas        map[*ignition.Source]*value.Object
	sources      []weak.Pointer[ignition.Source] // see Scripts
	ran          []*ignition.Source              // see hold
	ranSize      int                             // about the bytes of ran
	numbers      *Numbers
	lastHidden   int
	asks         atomic.Uint32 // see Ask
	dbg          *Debugger     // nil unless somebody debugs
	chains       *chains       // nil unless somebody wants them
	onAsk        map[Ask]func(Ctx) error
	Console      []string
	OSRCount     int
	LoopEntries  int // how often a running loop went on in Turboshaft code
	native       *native.Engine
}

const (
	maxDepth   = 7000
	regBlock   = 1 << 14
	maxFrames  = 200
	maxArgs    = 125000 // about as many as fit on V8's stack
	stackLimit = 125000 // registers and arguments of every frame together
)

// NewIsolate creates a fresh V8 Isolate with standard ECMAScript builtins registered.
func NewIsolate(cfg TierConfig) *Isolate {
	if cfg.SparkplugThreshold <= 0 {
		cfg = DefaultTierConfig()
	}
	iso := &Isolate{numbers: &Numbers{}, collected: &collected{},
		shapes: value.NewShapeTree(), cfg: cfg,
		wake:   make(chan struct{}, 1),
		Start:  func(fn func()) { go fn() },
		symFor: map[string]*value.Symbol{},
		regs:   make([]V, regBlock), privateOnNonExtensible: true,
		maxDepth: maxDepth, stackSlots: stackLimit, parseDepth: 3000,
	}
	iso.useState(newRealmState(iso.shapes.Main))
	iso.installBuiltins()
	iso.ensureRealms()
	return iso
}

func (iso *Isolate) Shapes() *value.ShapeTree             { return iso.shapes }
func (iso *Isolate) Global() *value.Object                { return iso.global }
func (iso *Isolate) Cells() map[string]*value.Cell        { return iso.cells }
func (iso *Isolate) ArrayProto() *value.Object            { return iso.arrProto }
func (iso *Isolate) ObjectProto() *value.Object           { return iso.objProto }
func (iso *Isolate) StringProto() *value.Object           { return iso.strProto }
func (iso *Isolate) NumberProto() *value.Object           { return iso.numProto }
func (iso *Isolate) BoolProto() *value.Object             { return iso.boolProto }
func (iso *Isolate) BigIntProto() *value.Object           { return iso.bigIntProto }
func (iso *Isolate) SymbolProto() *value.Object           { return iso.symProto }
func (iso *Isolate) FuncProto() *value.Object             { return iso.funcProto }
func (iso *Isolate) EvalFn() *value.Function              { return iso.evalFn }
func (iso *Isolate) OrdinaryHasInstance() *value.Function { return iso.hasInstance }
func (iso *Isolate) PrivateOnNonExtensible() bool         { return iso.privateOnNonExtensible }

// SetPrivateOnNonExtensible turns V8's --js-nonextensible-applies-to-private
// on or off. Tests that pass --no-js-nonextensible-applies-to-private need it off.
func (iso *Isolate) SetPrivateOnNonExtensible(on bool) { iso.privateOnNonExtensible = on }

// SetIteratorChunking adds Iterator.prototype.chunks and windows.
func (iso *Isolate) SetIteratorChunking() {
	if iso.installChunking != nil {
		iso.installChunking()
		iso.installChunking = nil
	}
}

// SetStackKB sets the stack V8's --stack-size names, in kilobytes. The
// default limits are those of a 984 KB stack.
func (iso *Isolate) SetStackKB(kb int) {
	if kb <= 0 {
		return
	}
	const def = 984
	iso.maxDepth = max(64, maxDepth*kb/def)
	iso.stackSlots = max(2048, stackLimit*kb/def)
	iso.smallFrame = 0
	iso.parseDepth = max(64, 3000*kb/def)
}

func (iso *Isolate) parseOptions() ast.Options {
	return ast.Options{ExperimentalRegexp: iso.experimentalRegexp, NestLimit: iso.parseDepth, Blocks: iso.cfg.cover != nil && iso.cfg.cover.blocks}
}

func (iso *Isolate) minFrame() int {
	if iso.smallFrame == 0 {
		iso.smallFrame = iso.countFrame()
	}
	return iso.smallFrame
}

func (iso *Isolate) countFrame() int {
	d, lim := iso.maxDepth, iso.stackSlots
	if d < 1 {
		d = maxDepth
	}
	if lim < 1 {
		lim = stackLimit
	}
	return (lim + d - 1) / d
}

// SetExperimentalRegexp enables V8's experimental regexp engine l flag.
func (iso *Isolate) SetExperimentalRegexp(on bool) {
	if on && !iso.experimentalRegexp && iso.regExpProto != nil {
		iso.getter(iso.regExpProto, "linear", "linear", func(_ Ctx, this V, _ []V) (V, error) {
			if this.Kind() == value.KindObject {
				if d := this.Obj().RegExpData(); d != nil {
					return boolv(strings.IndexByte(d.Flags, 'l') >= 0), nil
				}
				if this.Obj() == iso.regExpProto {
					return V{}, nil
				}
			}
			return V{}, iso.typeError("RegExp.prototype.linear getter called on non-RegExp object")
		})
	}
	iso.experimentalRegexp = on
}

// SetCanBlock says whether Atomics.wait may block. It may not in a window.
func (iso *Isolate) SetCanBlock(on bool) { iso.noBlock = !on }

// SetDisallowCodegenFromStrings makes eval and the Function constructors throw.
func (iso *Isolate) SetDisallowCodegenFromStrings(on bool) { iso.disallowCodegen = on }

// SetCodegenError is what those throw then, "" for V8's own message.
func (iso *Isolate) SetCodegenError(message string) { iso.codegenError = cmp.Or(message, noCodegen) }

// SetAllowUnsafeFunctionConstructor lets a script call the Function constructor
// of a realm whose global object it has no access to, as V8's flag of that name.
func (iso *Isolate) SetAllowUnsafeFunctionConstructor(on bool) { iso.unsafeFunctionCtor = on }

func (iso *Isolate) codegenAllowed() error {
	if iso.disallowCodegen {
		if iso.CodegenRefused != nil {
			iso.CodegenRefused()
		}
		return iso.throw("EvalError", "%s", cmp.Or(iso.codegenError, noCodegen))
	}
	return nil
}

const noCodegen = "Code generation from strings disallowed for this context"

// codeOf is the string to run for src, undefined if src is to be given back.
func (iso *Isolate) codeOf(ctx Ctx, src V) (V, error) {
	if src.Kind() == value.KindString && !iso.FilterCode {
		return src, nil
	}
	if src.Kind() != value.KindString && src.Kind() != value.KindObject || iso.CodeFilter.Kind() != value.KindFunction {
		return V{}, nil
	}
	v, err := iso.Call(ctx, iso.CodeFilter, V{}, []V{src})
	if err == nil && v.Kind() == value.KindNull {
		return V{}, iso.throw("EvalError", noCodegen)
	}
	return v, err
}

// RegisterHostFunc binds a Go host function directly onto the Isolate's global object,
// callable from Ignition, Sparkplug, Maglev, and Turboshaft.
// MakeHostConstructor lets a host function be called with new, as d8's version is.
func (iso *Isolate) MakeHostConstructor(name string) {
	v, ok := iso.global.Get(name)
	if !ok || v.Kind() != value.KindFunction {
		return
	}
	f := v.Fn()
	f.New = func(ctx context.Context, nt value.Value, _ []value.Value) (value.Value, error) {
		o, err := iso.newFrom(ctx, nt, iso.objProto)
		return value.FromObject(o), err
	}
}

func (iso *Isolate) RegisterHostFunc(name string, fn value.NativeFunc) {
	iso.global.Set(name, value.FromFunc(&value.Function{Name: name, Native: fn, Realm: iso.realm()}))
}

// SetGlobal sets a property on the Isolate's global object.
func (iso *Isolate) SetGlobal(name string, v V) { iso.global.Set(name, v) }

// GetGlobal retrieves a global variable, whichever way a script declared it.
func (iso *Isolate) GetGlobal(name string) (V, bool) {
	if c := iso.cells[name]; c != nil {
		return c.V, c.V.Kind() != value.KindHole
	}
	return iso.global.Get(name)
}

// LookupFunction looks up a top-level global JS function by name.
func (iso *Isolate) LookupFunction(name string) (*value.Function, bool) {
	v, ok := iso.GetGlobal(name)
	if !ok || v.Kind() != value.KindFunction {
		return nil, false
	}
	return v.Fn(), true
}

// --- Call stack and registers ---

func (iso *Isolate) tooDeep() error {
	return ignition.Throw(iso, "RangeError", "Maximum call stack size exceeded")
}

// frameCost is the stack a call of fn with args needs: its registers and
// arguments, and at least iso.minFrame() so that maxDepth small frames fill the stack.
func (iso *Isolate) frameCost(fn *value.Function, args []V) int {
	cost := 1 + len(args)
	if fn != nil {
		if ba, ok := fn.Bytecode.(*ignition.BytecodeArray); ok {
			cost += ba.NumRegs
		}
	}
	if min := iso.minFrame(); cost < min {
		return min
	}
	return cost
}

func (iso *Isolate) room(cost int) error {
	depth, limit := iso.maxDepth, iso.stackSlots
	if depth < 1 {
		depth = maxDepth
	}
	if limit < 1 {
		limit = stackLimit
	}
	if iso.depth > depth || iso.slots+cost > limit {
		return iso.tooDeep()
	}
	return nil
}

// CheckDepth fails when calls nest too deep.
func (iso *Isolate) CheckDepth() error {
	return iso.room(iso.minFrame())
}

// Enter puts a function on the call stack.
func (iso *Isolate) Enter(c *ignition.CallInfo) error {
	cost := iso.frameCost(c.Fn, c.Args)
	if err := iso.room(cost); err != nil {
		return err
	}
	c.Up, c.Depth, c.Slots = iso.top, iso.depth, iso.slots
	iso.top = c
	iso.depth++
	iso.slots += cost
	if iso.entered {
		return iso.hears(c)
	}
	return nil
}

// Descend counts an operation that may nest without calling a function.
func (iso *Isolate) Descend() error {
	cost := iso.minFrame()
	if err := iso.room(cost); err != nil {
		return err
	}
	iso.depth++
	iso.slots += cost
	return nil
}

// Ascend ends what Descend began.
func (iso *Isolate) Ascend() {
	iso.depth--
	iso.slots -= iso.minFrame()
}

// Leave takes it off again.
func (iso *Isolate) Leave(c *ignition.CallInfo) {
	iso.top, iso.depth, iso.slots = c.Up, c.Depth, c.Slots
	c.Up = nil
}

// EnterCall puts a call of fn on the call stack.
func (iso *Isolate) EnterCall(fn *value.Function, this V, args []V) (*ignition.CallInfo, error) {
	cost := iso.frameCost(fn, args)
	if err := iso.room(cost); err != nil {
		return nil, err
	}
	c := iso.freeInfo
	if c == nil {
		c = &ignition.CallInfo{}
	} else {
		iso.freeInfo = c.Up
	}
	c.Fn, c.This, c.Args, c.Up, c.Depth, c.Slots = fn, this, args, iso.top, iso.depth, iso.slots
	iso.top = c
	iso.depth++
	iso.slots += cost
	if iso.calls++; iso.calls&0xff == 0 {
		iso.settleShared(iso.ctx)
		if err := iso.Check(iso.ctx); err != nil {
			iso.LeaveCall(c)
			return nil, err
		}
	}
	return c, nil
}

// LeaveCall takes it off again.
func (iso *Isolate) LeaveCall(c *ignition.CallInfo) {
	iso.top, iso.depth, iso.slots = c.Up, c.Depth, c.Slots
	iso.freeCallInfo(c)
}

// Regs returns n zeroed registers.
func (iso *Isolate) Regs(n int) []V {
	if iso.regTop+n > len(iso.regs) {
		iso.moreRegs(n)
	}
	r := iso.regs[iso.regTop : iso.regTop+n : iso.regTop+n]
	iso.regTop += n
	return r
}

// usedRegs is a block of registers that is full: the calls in it go on in the next.
type usedRegs struct {
	regs []V
	top  int
}

func (iso *Isolate) moreRegs(n int) {
	iso.fullRegs = append(iso.fullRegs, usedRegs{iso.regs, iso.regTop})
	next := iso.spareRegs
	if iso.spareRegs = nil; len(next) < n {
		next = make([]V, max(n, 2*len(iso.regs)))
	}
	iso.regs, iso.regTop = next, 0
}

// lessRegs goes back to the block before, and keeps this one for the next time.
func (iso *Isolate) lessRegs() {
	last := len(iso.fullRegs) - 1
	b := iso.fullRegs[last]
	iso.fullRegs[last] = usedRegs{}
	iso.fullRegs, iso.spareRegs = iso.fullRegs[:last], iso.regs
	iso.regs, iso.regTop = b.regs, b.top
}

// Frames is where the frames of calls in Ignition come from.
func (iso *Isolate) Frames() *ignition.FramePool { return &iso.frames }

// FreeRegs takes registers back.
func (iso *Isolate) FreeRegs(r []V) {
	n := len(r)
	if n > 0 && iso.regTop >= n && &iso.regs[iso.regTop-n] == &r[0] {
		clear(r)
		if iso.regTop -= n; iso.regTop == 0 && len(iso.fullRegs) > 0 {
			iso.lessRegs()
		}
	}
}

// --- Running code ---

func (iso *Isolate) syntaxError(err error, script string) error {
	return iso.syntaxErrorIn(err, script, nil)
}

// syntaxErrorIn is syntaxError for src, if that isn't nil.
func (iso *Isolate) syntaxErrorIn(err error, script string, src *Script) error {
	kind := "SyntaxError"
	if se, ok := err.(*ast.SyntaxError); ok {
		if se.Kind != "" {
			kind = se.Kind
		}
		ex := ignition.Throw(iso, kind, "%s", se.Msg)
		if js, ok := ex.(*ignition.JSException); ok {
			js.At = &ignition.Place{Script: script, Line: se.Line, Col: se.Col, Source: src}
		}
		return ex
	}
	return ignition.Throw(iso, kind, "%s", err.Error())
}

// Eval parses, compiles to Ignition bytecode, and executes JavaScript source.
func (iso *Isolate) Eval(ctx context.Context, src string) (V, error) {
	return iso.EvalNamed(ctx, src, "")
}

// EvalInternal runs a script of the host, whose functions are not shown in
// stack traces.
func (iso *Isolate) EvalInternal(ctx context.Context, src, name string) (V, error) {
	type key struct{ src, name string }
	c, ok := internalCode.Load(key{src, name})
	if !ok {
		s, err := CompileInternal(src, name)
		if err != nil {
			return V{}, err
		}
		c, _ = internalCode.LoadOrStore(key{src, name}, s)
	}
	return iso.RunInternal(ctx, c.(*ignition.Shared))
}

// internalCode has the scripts of EvalInternal, which are a few of the program's
// own, compiled: every page and every frame runs them.
var internalCode sync.Map

// CompileInternal parses a script of the host for RunInternal, which many
// isolates may do with it at once.
func CompileInternal(src, name string) (*ignition.Shared, error) {
	prog, err := ast.ParseWith(src, ast.Options{Hide: true})
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	ba := ignition.CompileScript(prog, name, ast.Options{})
	ba.Src().Internal = true
	return ignition.Share(ba), nil
}

// RunInternal is EvalInternal for a script that is compiled already.
func (iso *Isolate) RunInternal(ctx context.Context, s *ignition.Shared) (v V, err error) {
	iso.internal = true
	defer func() { iso.internal = false }()
	defer iso.contain(iso.depth, &err)
	defer iso.use(ctx)()
	ba := s.Copy()
	iso.adopt(ba)
	iso.remember(len(ba.Src().Text), ba)
	return ignition.Run(ctx, iso, ignition.NewClosure(ba, nil), iso.global.Self(), nil)
}

// EvalNamed is Eval for a script with a name, which stack traces show.
func (iso *Isolate) EvalNamed(ctx context.Context, src, name string) (v V, err error) {
	return iso.EvalAt(ctx, src, name, 0, 0)
}

// EvalAt is EvalNamed for a script in a document, before which there are line
// lines and, in the line it begins in, col UTF-16 units.
func (iso *Isolate) EvalAt(ctx context.Context, src, name string, line, col int) (v V, err error) {
	defer iso.contain(iso.depth, &err)
	defer iso.use(ctx)()
	cache := iso.ScriptCache
	var cacheKey scriptCacheKey
	useCache := cache != nil && !iso.internal && cache.eligible(len(src)) && iso.cfg.cover == nil
	if useCache {
		cacheKey = makeScriptCacheKey(src, name, line, col, iso.experimentalRegexp, iso.internal)
		if s, ok := cache.get(cacheKey); ok {
			ba := s.Copy()
			iso.adopt(ba)
			iso.remember(len(src), ba)
			fn := ignition.NewClosure(ba, nil)
			return ignition.Run(ctx, iso, fn, iso.global.Self(), nil)
		}
	}
	var began time.Time
	if iso.Compiled != nil {
		began = clock.Now()
	}
	opts := iso.parseOptions()
	opts.Hide = iso.internal
	prog, err := ast.ParseWith(src, opts)
	if err != nil {
		if se, ok := err.(*ast.SyntaxError); ok {
			se.File = name
			if se.Line == 1 {
				se.Col += col
			}
			se.Line += line
		}
		iso.mistaken(src, name, line, col, false)
		return V{}, fmt.Errorf("parse: %w", err)
	}
	ba := ignition.CompileScript(prog, name, ast.Options{})
	s := ba.Src()
	s.Internal, s.AtLine, s.AtCol, s.Opts = iso.internal, line, col, opts
	if s.Name != name {
		s.From = name
	}
	if useCache {
		s := ignition.Share(ba)
		cache.put(cacheKey, s, int64(len(src)))
		ba = s.Copy()
	}
	iso.adopt(ba)
	iso.remember(len(src), ba)
	if iso.Compiled != nil && !iso.internal {
		iso.Compiled(ba.Src(), began)
	}
	fn := ignition.NewClosure(ba, nil)
	return ignition.Run(ctx, iso, fn, iso.global.Self(), nil)
}

var evalThis = &value.ScopeInfo{Names: []string{".this"}, Consts: []uint8{1}, Holes: []bool{false}, Lex: []bool{false}}

// DirectEval implements eval with access to the variables in env.
func (iso *Isolate) DirectEval(ctx Ctx, src V, env *value.Env, opts ast.Options) (V, error) {
	code, err := iso.codeOf(ctx, src)
	if err != nil {
		return V{}, err
	}
	if code.Kind() != value.KindString {
		return src, nil
	}
	src = code
	if err := iso.codegenAllowed(); err != nil {
		return V{}, err
	}
	if err := iso.CheckDepth(); err != nil {
		return V{}, err
	}
	opts.ExperimentalRegexp = iso.experimentalRegexp
	opts.NestLimit = iso.parseDepth
	prog, err := ast.ParseWith(src.Str(), opts)
	if err != nil {
		return V{}, iso.syntaxErrorIn(err, "", iso.mistaken(src.Str(), "", 0, 0, false))
	}
	if !opts.Function {
		env = value.NewEnv(env, evalThis)
		env.Slots[0] = iso.global.Self()
	}
	ba := ignition.CompileScript(prog, "", opts)
	ba.Name = "eval"
	if src := ba.Src(); src != nil {
		if src.FromEval, src.Opts = true, opts; opts.Eval && src.Name == "" {
			src.EvalOrigin = iso.evalOrigin()
			if c := iso.top; opts.Function || env != nil && c != nil {
				for c != nil && codeOf(c) == nil {
					c = c.Up
				}
				if c != nil {
					src.Caller, src.CallerPC = codeOf(c), c.PC
				}
			}
		}
	}
	iso.adopt(ba)
	return ignition.Run(ctx, iso, ignition.NewClosure(ba, env), iso.global.Self(), nil)
}

// EvalInScope evaluates JavaScript source inside an explicit `this` and lexical/with Env
// (used for direct eval() inside `with (realmScope)`).
func (iso *Isolate) EvalInScope(ctx context.Context, src string, this V, env *value.Env) (V, error) {
	env = value.NewEnv(env, evalThis)
	env.Slots[0] = this
	return iso.DirectEval(ctx, value.FromString(src), env, ast.Options{Eval: true, Function: true})
}

// Call invokes a JS or native function, automatically managing tier-up across
// Ignition -> Sparkplug -> Maglev -> Turboshaft based on FeedbackVector counts.
func (iso *Isolate) Call(ctx context.Context, callee, this V, args []V) (V, error) {
	if iso.depth == 0 {
		return iso.callOuter(ctx, callee, this, args)
	}
	return iso.call(ctx, callee, this, args)
}

// callOuter is a call that the host makes.
func (iso *Isolate) callOuter(ctx Ctx, callee, this V, args []V) (v V, err error) {
	defer iso.contain(0, &err)
	iso.forgetUnused()
	return iso.call(ctx, callee, this, args)
}

// Running reports whether a script is running: whether the host has been
// called by one.
func (iso *Isolate) Running() bool { return iso.depth > 0 }

// PageRuns reports whether a function of the page, or of another page that has
// called this one, is running now, and not only the host's own.
func (iso *Isolate) PageRuns() bool {
	if iso.visits > 0 {
		return true
	}
	for c := iso.top; c != nil; c = c.Up {
		if b, ok := c.Fn.Bytecode.(*ignition.BytecodeArray); ok && !b.Internal() {
			return true
		}
	}
	return false
}

// Checkpoint runs the queued jobs if a function that the host has called has
// just returned: no function of the page is running.
func (iso *Isolate) Checkpoint(ctx context.Context) error {
	if len(iso.microtasks) == 0 || iso.draining || iso.PageRuns() {
		return nil
	}
	return iso.DrainMicrotasks(ctx)
}

// use makes ctx the context of what runs from now on. The function it returns
// ends that. A script that is running, and has called the host, then goes on
// with its own: ctx may be cancelled by then.
func (iso *Isolate) use(ctx Ctx) func() {
	old := iso.ctx
	iso.ctx = ctx
	if iso.depth == 0 || old == nil {
		if iso.Busy != nil {
			return iso.Busy()
		}
		return func() {}
	}
	return func() { iso.ctx = old }
}

func (iso *Isolate) call(ctx Ctx, callee, this V, args []V) (V, error) {
	if err := ctx.Err(); err != nil {
		return V{}, err
	}
	if iso.ctx != ctx {
		defer iso.use(ctx)()
	} else if iso.depth == 0 && iso.Busy != nil {
		defer iso.Busy()()
	}
	if len(args) > maxArgs {
		return V{}, iso.tooDeep()
	}
	switch callee.Kind() {
	case value.KindFunction:
		fn := callee.Fn()
		if r := iso.realm(); r != fn.Realm {
			defer iso.EnterRealm(r)
			iso.EnterRealm(fn.Realm)
		}
		if fn.Bytecode != nil {
			if fn.IsClass {
				if s := iso.signature(fn, this); s != nil {
					msg, bare := s.withoutNew()
					if !bare {
						msg = s.prefix() + msg
					}
					return V{}, ignition.Throw(iso, "TypeError", "%s", msg)
				}
				return V{}, ignition.Throw(iso, "TypeError", "Class constructor %s cannot be invoked without 'new'", fn.Name)
			}
			return iso.callJS(ctx, fn, this, args, V{})
		}
		return iso.callNative(ctx, fn, this, args, V{})
	case value.KindObject:
		if px := callee.Obj().ProxyData(); px != nil && px.Callable {
			if err := iso.CheckDepth(); err != nil {
				return V{}, err
			}
			if px.Revoked {
				return V{}, ignition.Throw(iso, "TypeError", "Cannot perform 'apply' on a proxy that has been revoked")
			}
			iso.depth++
			iso.slots += iso.minFrame()
			defer func() { iso.depth--; iso.slots -= iso.minFrame() }()
			if far, _ := px.Far.(ignition.Far); far != nil {
				return far.Call(ctx, this, args)
			}
			target, handler := px.Target, px.Handler // looking up the trap can revoke the proxy
			trap, err := ignition.GetMethod(ctx, iso, handler, "apply")
			if err != nil {
				return V{}, err
			}
			if trap.Kind() == value.KindUndefined {
				return iso.Call(ctx, target, this, args)
			}
			return iso.Call(ctx, trap, handler, []V{target, this, iso.array(append([]V(nil), args...))})
		}
	}
	return V{}, ignition.Throw(iso, "TypeError", "%s is not a function", ignition.Describe(callee))
}

// newInfo returns an unused CallInfo.
func (iso *Isolate) newInfo() *ignition.CallInfo {
	c := iso.freeInfo
	if c == nil {
		return &ignition.CallInfo{}
	}
	iso.freeInfo, c.Up = c.Up, nil
	return c
}

func (iso *Isolate) freeCallInfo(c *ignition.CallInfo) {
	*c = ignition.CallInfo{Up: iso.freeInfo}
	iso.freeInfo = c
}

// callNative calls a built-in or bound function. target is new.target.
func (iso *Isolate) callNative(ctx Ctx, fn *value.Function, this V, args []V, target V) (V, error) {
	if b := fn.Bound; b != nil {
		if err := iso.CheckDepth(); err != nil {
			return V{}, err
		}
		iso.depth++
		iso.slots += iso.minFrame()
		defer func() { iso.depth--; iso.slots -= iso.minFrame() }()
		if len(b.Args) > 0 {
			args = append(append(make([]V, 0, len(b.Args)+len(args)), b.Args...), args...)
		}
		if target.Kind() == value.KindUndefined {
			return iso.Call(ctx, b.Target, b.This, args)
		}
		if target.Kind() == value.KindFunction && target.Fn() == fn {
			target = b.Target
		}
		return iso.Construct(ctx, b.Target, args, target)
	}
	if iso.checks != nil {
		if err := iso.checks.native(fn, this); err != nil {
			return V{}, err
		}
	}
	if fn.Quick != nil && target.Kind() == value.KindUndefined {
		if v, ok := fn.Quick(this, args); ok {
			return v, nil
		}
	}
	if iso.Round != nil && iso.Round.Load() != iso.round {
		iso.round = iso.Round.Load()
		if err := ctx.Err(); err != nil {
			return V{}, err
		}
	}
	c := iso.newInfo()
	c.Fn, c.This, c.Ctor = fn, this, target.Kind() != value.KindUndefined
	if err := iso.Enter(c); err != nil {
		return V{}, err
	}
	if len(args) > 0 && !fn.Strict {
		// Host functions may keep their arguments, which are the caller's
		// registers. Built-ins are marked Strict and do not.
		args = append([]V(nil), args...)
	}
	var v V
	var err error
	if fn.New != nil && (c.Ctor || fn.Native == nil) {
		v, err = fn.New(ctx, target, args)
	} else {
		v, err = fn.Native(ctx, this, args)
	}
	if iso.checks != nil && err == nil {
		iso.checks.returned(fn, v, args, c.Ctor)
	}
	iso.Leave(c)
	iso.freeCallInfo(c)
	if err != nil {
		if _, ok := err.(*ignition.JSException); !ok && ctx.Err() == nil {
			if e, ok := ignition.ToException(ctx, iso, err); ok {
				err = &ignition.JSException{Val: e}
			}
		}
		if iso.dbg != nil {
			if e, ok := err.(*ignition.JSException); ok && !e.Told && iso.dbg.promising(fn) == caughtByPromise {
				e.Promised = true
			}
		}
	}
	return v, err
}

// Construct implements `new callee(...args)` and `Reflect.construct(callee, args, newTarget)`.
func (iso *Isolate) Construct(ctx context.Context, callee V, args []V, newTarget V) (v V, err error) {
	if iso.depth == 0 {
		defer iso.contain(0, &err)
	}
	return iso.construct(ctx, callee, args, newTarget)
}

func (iso *Isolate) construct(ctx Ctx, callee V, args []V, newTarget V) (V, error) {
	if err := ctx.Err(); err != nil {
		return V{}, err
	}
	if newTarget.Kind() == value.KindUndefined {
		newTarget = callee
	}
	if len(args) > maxArgs {
		return V{}, iso.tooDeep()
	}
	if !callee.IsConstructor() {
		return V{}, ignition.Throw(iso, "TypeError", "%s is not a constructor", ignition.Describe(callee))
	}
	if callee.Kind() == value.KindObject {
		px := callee.Obj().ProxyData()
		if err := iso.CheckDepth(); err != nil {
			return V{}, err
		}
		if px.Revoked {
			return V{}, ignition.Throw(iso, "TypeError", "Cannot perform 'construct' on a proxy that has been revoked")
		}
		iso.depth++
		iso.slots += iso.minFrame()
		defer func() { iso.depth--; iso.slots -= iso.minFrame() }()
		if far, _ := px.Far.(ignition.Far); far != nil {
			return far.Construct(ctx, args, newTarget)
		}
		target, handler := px.Target, px.Handler // looking up the trap can revoke the proxy
		trap, err := ignition.GetMethod(ctx, iso, handler, "construct")
		if err != nil {
			return V{}, err
		}
		if trap.Kind() == value.KindUndefined {
			return iso.Construct(ctx, target, args, newTarget)
		}
		v, err := iso.Call(ctx, trap, handler, []V{target, iso.array(append([]V(nil), args...)), newTarget})
		if err == nil && !v.IsObject() {
			err = ignition.Throw(iso, "TypeError", "proxy [[Construct]] must return an object")
		}
		return v, err
	}
	fn := callee.Fn()
	if r := iso.realm(); r != fn.Realm {
		defer iso.EnterRealm(r)
		iso.EnterRealm(fn.Realm)
	}
	if fn.Bytecode == nil {
		return iso.callNative(ctx, fn, V{}, args, newTarget)
	}
	same := newTarget.Fn() == fn
	if fn.IsDerived {
		v, err := iso.callJS(ctx, fn, value.Hole(), args, newTarget)
		if same && err == nil {
			ignition.Constructed(fn, v)
		}
		return v, err
	}
	var obj *value.Object
	if f := newTarget.Fn(); f != nil {
		obj = ignition.NewThis(iso, f)
	}
	if obj == nil {
		proto, err := ignition.ProtoFromCtor(ctx, iso, newTarget, iso.objProto)
		if err != nil {
			return V{}, err
		}
		obj = value.NewObject(iso.shapes, proto)
	}
	this := value.FromObject(obj)
	if iso.checks != nil {
		iso.checks.makes(this)
	}
	if fn.IsClass {
		// The constructor is on the stack while its instance fields run.
		info := iso.newInfo()
		info.Fn, info.This, info.Ctor, info.PC, info.Args, info.Promise = fn, this, true, -1, args, nil
		info.Up, info.Depth = iso.top, iso.depth
		iso.top = info
		err := ignition.InitFields(ctx, iso, fn, this)
		iso.top = info.Up
		iso.freeCallInfo(info)
		if err != nil {
			return V{}, err
		}
	}
	res, err := iso.callJS(ctx, fn, this, args, newTarget)
	if err != nil {
		return V{}, err
	}
	if res.IsObject() {
		return res, nil
	}
	if same {
		ignition.Constructed(fn, this)
	}
	return this, nil
}

// --- Assumptions that fast paths check ---

// guards caches, by shape, facts about the prototypes that fast paths need.
type guards struct {
	arrShape, iterShape uint32
	arrSlot, iterSlot   int
	idxArr, idxObj      uint32
	indexed             bool
	noReturn            [3]uint32       // shapes seen without a "return"
	index               map[uint32]bool // by shape: hasIndex
}

func slotOf(o *value.Object, key string, shape *uint32, slot *int) V {
	if o.Shape.ID != *shape {
		*shape, *slot = o.Shape.ID, o.Shape.Lookup(key)
	}
	if *slot < 0 {
		return V{}
	}
	return o.Slots[*slot]
}

// PlainArrayIteration reports whether iterating a runs only built-in code.
func (iso *Isolate) PlainArrayIteration(a *value.Array) bool {
	if a.Proto != iso.arrProto || a.Props != nil && a.Props.HasOwn(value.SymIterator.Key) {
		return false
	}
	g := &iso.guards
	for i, p := range [...]*value.Object{iso.shapes.ArrayIterProto, iso.shapes.IterProto, iso.objProto} {
		if p.Shape.ID != g.noReturn[i] {
			if p.HasOwn("return") {
				return false
			}
			g.noReturn[i] = p.Shape.ID
		}
	}
	return slotOf(iso.arrProto, value.SymIterator.Key, &g.arrShape, &g.arrSlot).Fn() == iso.arrayValues &&
		slotOf(iso.shapes.ArrayIterProto, "next", &g.iterShape, &g.iterSlot).Fn() == iso.arrayIterNext
}

// IndexedProtos reports whether p, the prototype of an array, or one of its
// own prototypes, has or may have elements.
func (iso *Isolate) IndexedProtos(p *value.Object) bool {
	for ; p != nil; p = p.Proto {
		if p == iso.arrProto && p.Proto == iso.objProto && iso.objProto.Proto == nil {
			g := &iso.guards
			if arr := p.ArrOwner; arr != nil && (arr.Slow || arr.Len() > 0) {
				return true
			}
			if a, o := p.Shape.ID, iso.objProto.Shape.ID; a != g.idxArr || o != g.idxObj {
				g.idxArr, g.idxObj, g.indexed = a, o, iso.hasIndex(p) || iso.hasIndex(iso.objProto)
			}
			return g.indexed
		}
		if p.Exotic {
			if a := p.ArrOwner; a == nil || a.Slow || a.Len() > 0 {
				return true
			}
		}
		if iso.hasIndex(p) {
			return true
		}
	}
	return false
}

// hasIndex reports whether o has a property whose name is an index.
func (iso *Isolate) hasIndex(o *value.Object) bool {
	if !o.Shape.MayHaveIndex() {
		return false
	}
	g := &iso.guards
	id := o.Shape.ID
	v, ok := g.index[id]
	if !ok {
		v = o.Shape.HasIndex()
		if g.index == nil || len(g.index) > 1000 {
			g.index = map[uint32]bool{}
		}
		g.index[id] = v
	}
	return v
}
