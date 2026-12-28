package v8

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"runtime"
	"strconv"
	"strings"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	wtable "github.com/tetratelabs/wazero/experimental/table"
	"github.com/tetratelabs/wazero/sys"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// WebAssembly: wazero compiles and runs the modules, and this file is what is
// between them and scripts. Nothing is copied: the buffer of a memory is the
// bytes that the module works on.
//
// wazero links a module by the names of its imports, while a script gives it
// objects. So all imports of a module come from one other module, the linker,
// which is written for each instance: it imports each object under the name it
// has where it comes from, and exports it under its number. Functions of
// scripts are wrapped there too, because wazero can't look up a function of Go
// in a table.

const (
	wasmPage      = 1 << 16
	wasmMaxPages  = 1 << 16
	wasmMaxTable  = 10_000_000
	wasmMaxModule = 1 << 30
	wasmFeatures  = api.CoreFeaturesV2 | experimental.CoreFeaturesThreads | experimental.CoreFeaturesTailCall |
		experimental.CoreFeaturesExtendedConst | experimental.CoreFeaturesExceptionHandling | experimental.CoreFeaturesTypedFunctionReferences
)

// wasmStore is the WebAssembly of an isolate.
type wasmStore struct {
	rt    wazero.Runtime
	names int

	types   []wasmbin.FuncType // all that a function in a table may have
	scratch *wasmTableOps      // a table of one element
	byRef   map[uint64]*wasmFunc
	byName  map[wasmFuncID]*wasmFunc
	byFn    map[*value.Function]*wasmFunc
	mems    []*wasmMemory // that have a buffer
	tables  []*wasmTable  // of externref
	globals []api.Global  // likewise

	// Values that modules hold as externref: a reference is an index, and 0 is
	// null.
	refs  []V
	free  []uint64
	refOf map[V]uint64
	limit int

	threads  bool // there is a shared memory
	blocks   map[*value.Block]*SharedMemory
	runs     []wasmRun
	lives    map[string]*wasmLive // by the names that Relink gives
	debug    *wasmDebug
	depth    int   // calls of modules that are going on
	pending  error // what a script threw, on its way through a module
	panicked any
}

// wasmAt is an export of a module that runs.
type wasmAt struct {
	mod  api.Module
	name string
}

type wasmFuncID struct {
	module string
	index  uint32
}

type wasmModule struct {
	m        *wasmbin.Module
	compiled wazero.CompiledModule
	name     string
	script   *Script
	used     bool // the name is that of an instance
	stops    *wasmbin.Stops
}

type wasmInstance struct {
	exports V
	live    *wasmLive
}

type wasmFunc struct {
	wasmAt
	id   wasmFuncID
	t    wasmbin.FuncType
	fn   *value.Function
	user *wasmLive // the instance that a function of a script was made for, and which it is there
	nth  uint32
	ref  uint64
	call api.Function
	busy bool
	v128 bool
	buf  []uint64
}

type wasmMemory struct {
	wasmAt
	mem    api.Memory
	limits wasmbin.Limits
	self   *value.Object
	buf    *value.Object // the current buffer, or nil
	shared *SharedMemory // of limits.Shared
}

type wasmTable struct {
	wasmAt
	elem   wasmbin.ValType
	limits wasmbin.Limits
	self   *value.Object
	ops    *wasmTableOps
}

type wasmTableOps struct {
	mod                  api.Module
	get, set, grow, size api.Function
	stack                [2]uint64
}

type wasmGlobal struct {
	wasmAt
	g       api.Global
	t       wasmbin.ValType
	mutable bool
	fixed   *V // the value of an immutable one that a script made of a reference
	self    *value.Object
}

type wasmTag struct {
	wasmAt
	t    wasmbin.FuncType
	self *value.Object
}

type wasmException struct {
	tag   *wasmTag
	args  []V
	stack V
}

var errWasmThrow = errors.New("thrown by a script")

func (iso *Isolate) wasmStore() *wasmStore {
	if iso.wasm == nil {
		config := wazero.NewRuntimeConfig()
		if iso.cfg.WasmInterpreted {
			config = wazero.NewRuntimeConfigInterpreter()
		}
		iso.wasm = &wasmStore{
			rt:     wazero.NewRuntimeWithConfig(context.Background(), config.WithCoreFeatures(wasmFeatures).WithCloseOnContextDone(!iso.cfg.WasmUnchecked)),
			byRef:  map[uint64]*wasmFunc{},
			byName: map[wasmFuncID]*wasmFunc{},
			byFn:   map[*value.Function]*wasmFunc{},
			lives:  map[string]*wasmLive{},
			refs:   make([]V, 1),
			refOf:  map[V]uint64{},
			limit:  1 << 12,
		}
	}
	return iso.wasm
}

// CloseWasm frees the machine code of WebAssembly, unless some of it runs.
func (iso *Isolate) CloseWasm(ctx Ctx) {
	if iso.wasm != nil && iso.wasm.depth == 0 {
		iso.wasm.rt.Close(ctx)
	}
}

func (w *wasmStore) name() string {
	w.names++
	return "m" + strconv.Itoa(w.names)
}

// load compiles and starts a module of the engine's own. from resolves the
// modules it imports.
func (w *wasmStore) load(ctx Ctx, b *wasmbin.Builder, name string, from map[string]api.Module) (api.Module, error) {
	c, err := w.rt.CompileModule(ctx, b.Bytes(name))
	if err != nil {
		return nil, err
	}
	return w.start(ctx, c, from)
}

func (w *wasmStore) start(ctx Ctx, c wazero.CompiledModule, from map[string]api.Module) (api.Module, error) {
	ctx = experimental.WithImportResolver(ctx, func(name string) api.Module {
		if m := from[name]; m != nil {
			return m
		}
		return nil
	})
	return w.rt.InstantiateModule(ctx, c, wazero.NewModuleConfig().WithName("").WithStartFunctions())
}

func (w *wasmStore) learn(l []wasmbin.FuncType) {
next:
	for _, t := range l {
		for _, u := range w.types {
			if t.Equal(u) {
				continue next
			}
		}
		w.types = append(w.types, t)
	}
}

func apiTypes(l []wasmbin.ValType) []api.ValueType {
	out := make([]api.ValueType, len(l))
	for i, t := range l {
		out[i] = t[0]
	}
	return out
}

// ---- Values ---------------------------------------------------------------

// externRef returns the reference that stands for v.
func (w *wasmStore) externRef(v V) uint64 {
	if v.Kind() == value.KindNull {
		return 0
	}
	if r, ok := w.refOf[v]; ok {
		return r
	}
	var r uint64
	if n := len(w.free); n > 0 {
		r, w.free = w.free[n-1], w.free[:n-1]
		w.refs[r] = v
	} else {
		r = uint64(len(w.refs))
		w.refs = append(w.refs, v)
	}
	w.refOf[v] = r
	return r
}

func (w *wasmStore) externVal(r uint64) V {
	if r == 0 || r >= uint64(len(w.refs)) {
		return value.Null()
	}
	return w.refs[r]
}

// sweep forgets the references that no table and no global has. No module may
// be running.
func (w *wasmStore) sweep() {
	live := map[uint64]bool{}
	for _, t := range w.tables {
		n := t.len()
		for i := range n {
			live[t.get(i)] = true
		}
	}
	for _, g := range w.globals {
		live[g.Get()] = true
	}
	for v, r := range w.refOf {
		if !live[r] {
			delete(w.refOf, v)
			w.refs[r] = V{}
			w.free = append(w.free, r)
		}
	}
	w.limit = max(1<<12, 2*len(w.refOf))
}

const wasmNotFunc = "function-typed object must be null (if nullable) or a Wasm function object"

// refTo returns the reference that v is as type t, or why it is none.
func (iso *Isolate) refTo(ctx Ctx, t wasmbin.ValType, v V) (uint64, string, error) {
	w := iso.wasmStore()
	switch t {
	case wasmbin.ExternRef:
		return w.externRef(v), "", nil
	case wasmbin.FuncRef:
		if v.Kind() == value.KindNull {
			return 0, "", nil
		}
		if v.Kind() == value.KindFunction {
			if f := w.byFn[v.Fn()]; f != nil {
				r, err := w.refOfFunc(ctx, f)
				return r, "", err
			}
		}
		return 0, wasmNotFunc, nil
	}
	return 0, "type " + t.String() + " has no JS representation", nil
}

// refOfFunc returns a reference to f. A module that imports it makes one.
func (w *wasmStore) refOfFunc(ctx Ctx, f *wasmFunc) (uint64, error) {
	if f.ref != 0 {
		return f.ref, nil
	}
	b := &wasmbin.Builder{}
	i := b.Import("f", f.name, wasmbin.Desc{Kind: wasmbin.Func, Type: b.Type(f.t)})
	b.Export("r", wasmbin.Global, b.Define(wasmbin.Desc{Kind: wasmbin.Global, Elem: wasmbin.FuncRef}, wasmbin.Op(0xd2, i)))
	m, err := w.load(ctx, b, w.name(), map[string]api.Module{"f": f.mod})
	if err != nil {
		return 0, err
	}
	f.ref = m.ExportedGlobal("r").Get()
	w.byRef[f.ref] = f
	return f.ref, nil
}

// toWasm converts v as a module's parameter or a function's result.
func (iso *Isolate) toWasm(ctx Ctx, t wasmbin.ValType, v V) (uint64, error) {
	switch t {
	case wasmbin.I32:
		if v.Kind() == value.KindSmi {
			return uint64(uint32(v.Int())), nil
		}
		f, err := ignition.ToNumber(ctx, iso, v)
		return uint64(uint32(value.ToInt32(f))), err
	case wasmbin.I64:
		b, err := ignition.ToBig(ctx, iso, v)
		if err != nil {
			return 0, err
		}
		return bigBits(b), nil
	case wasmbin.F32:
		f, err := ignition.ToNumber(ctx, iso, v)
		return api.EncodeF32(float32(f)), err
	case wasmbin.F64:
		f, err := ignition.ToNumber(ctx, iso, v)
		return math.Float64bits(f), err
	}
	r, why, err := iso.refTo(ctx, t, v)
	if why != "" {
		err = iso.typeError("type incompatibility when transforming from/to JS")
	}
	return r, err
}

func bigBits(b *big.Int) uint64 {
	if b.IsInt64() {
		return uint64(b.Int64())
	}
	return new(big.Int).And(b, new(big.Int).SetUint64(math.MaxUint64)).Uint64()
}

func (iso *Isolate) fromWasm(ctx Ctx, t wasmbin.ValType, x uint64) (V, error) {
	switch t {
	case wasmbin.I32:
		return value.Smi(int32(uint32(x))), nil
	case wasmbin.I64:
		return value.FromBigInt(big.NewInt(int64(x))), nil
	case wasmbin.F32:
		return value.FromNumber(float64(api.DecodeF32(x))), nil
	case wasmbin.F64:
		return value.FromNumber(math.Float64frombits(x)), nil
	case wasmbin.ExternRef:
		return iso.wasm.externVal(x), nil
	case wasmbin.FuncRef:
		return iso.funcOfRef(ctx, x)
	}
	return V{}, iso.typeError("type incompatibility when transforming from/to JS")
}

// funcOfRef returns the function that a reference is to.
func (iso *Isolate) funcOfRef(ctx Ctx, r uint64) (V, error) {
	w := iso.wasm
	if r == 0 {
		return value.Null(), nil
	}
	f := w.byRef[r]
	if f == nil {
		if w.scratch == nil {
			t, err := w.newTable(ctx, wasmbin.FuncRef, wasmbin.Limits{Min: 1, Max: 1, HasMax: true})
			if err != nil {
				return V{}, err
			}
			w.scratch = t.ops
		}
		w.scratch.put(0, r)
		for _, t := range w.types {
			call := w.lookUp(t)
			if call == nil {
				continue
			}
			id := wasmFuncID{call.Definition().ModuleName(), call.Definition().Index()}
			if f = w.byName[id]; f == nil {
				f = iso.newWasmFunc(wasmAt{}, t, id)
				f.call = call
			}
			break
		}
		if f == nil {
			return V{}, iso.typeError("type incompatibility when transforming from/to JS")
		}
		w.byRef[r] = f
		if f.ref == 0 {
			f.ref = r
		}
	}
	return value.FromFunc(f.fn), nil
}

// lookUp returns the function in the scratch table if its type is t.
func (w *wasmStore) lookUp(t wasmbin.FuncType) (f api.Function) {
	defer func() {
		if recover() != nil {
			f = nil // of another type
		}
	}()
	return wtable.LookupFunction(w.scratch.mod, 0, 0, apiTypes(t.Params), apiTypes(t.Results))
}

// at makes sure that f can be imported, also if it was only found in a table.
func (w *wasmStore) at(ctx Ctx, f *wasmFunc) error {
	if f.mod != nil {
		return nil
	}
	b := &wasmbin.Builder{}
	t := b.Type(f.t)
	b.Export("t", wasmbin.Table, b.Define(wasmbin.Desc{Kind: wasmbin.Table, Elem: wasmbin.FuncRef, Limits: wasmbin.Limits{Min: 1}}, nil))
	put := b.Func(b.Type(wasmbin.FuncType{Params: []wasmbin.ValType{wasmbin.FuncRef}}), []byte{0x41, 0, 0x20, 0, 0x26, 0})
	b.Export("set", wasmbin.Func, put)
	var body []byte
	for i := range f.t.Params {
		body = append(body, wasmbin.Op(0x20, uint32(i))...)
	}
	body = append(append(append(body, 0x41, 0), wasmbin.Op(0x11, t)...), 0)
	b.Export("f", wasmbin.Func, b.Func(t, body))
	name := w.name()
	m, err := w.load(ctx, b, name, nil)
	if err != nil {
		return err
	}
	if _, err := m.ExportedFunction("set").Call(ctx, f.ref); err != nil {
		return err
	}
	f.wasmAt = wasmAt{m, "f"}
	w.byName[wasmFuncID{name, 1}] = f
	return nil
}

// ---- Functions --------------------------------------------------------------

// newWasmFunc makes the JavaScript function of one of a module.
func (iso *Isolate) newWasmFunc(at wasmAt, t wasmbin.FuncType, id wasmFuncID) *wasmFunc {
	w := iso.wasm
	f := &wasmFunc{wasmAt: at, id: id, t: t, buf: make([]uint64, max(len(t.Params), len(t.Results)))}
	for _, l := range [][]wasmbin.ValType{t.Params, t.Results} {
		for _, t := range l {
			f.v128 = f.v128 || t == wasmbin.V128 || t == wasmbin.ExnRef
		}
	}
	f.fn = iso.fn(strconv.Itoa(int(id.index)), len(t.Params), func(ctx Ctx, _ V, a []V) (V, error) { return iso.callWasm(ctx, f, a) }).Fn()
	w.byName[id] = f
	w.byFn[f.fn] = f
	return f
}

func (iso *Isolate) callWasm(ctx Ctx, f *wasmFunc, a []V) (V, error) {
	if f.v128 {
		return V{}, iso.typeError("type incompatibility when transforming from/to JS")
	}
	w := iso.wasm
	if w.depth == 0 && len(w.refOf) > w.limit {
		w.sweep()
	}
	w.depth++
	defer func() { w.depth-- }()
	call, stack := f.call, f.buf
	if call == nil {
		call = f.mod.ExportedFunction(f.name)
		f.call = call
	}
	if f.busy { // it called itself through a script
		if f.mod == nil {
			if err := w.at(ctx, f); err != nil {
				return V{}, err
			}
		}
		call, stack = f.mod.ExportedFunction(f.name), make([]uint64, len(f.buf))
	} else {
		f.busy = true
		defer func() { f.busy = false }()
	}
	for i, t := range f.t.Params {
		x, err := iso.toWasm(ctx, t, arg(a, i))
		if err != nil {
			return V{}, err
		}
		stack[i] = x
	}
	run := len(w.runs)
	w.runs = append(w.runs, wasmRun{c: iso.top, call: call})
	defer func() {
		clear(w.runs[run:])
		w.runs = w.runs[:run]
	}()
	if w.debug != nil && iso.dbg != nil && iso.dbg.at != nil {
		defer w.aside()()
	}
	if err := iso.enterWasm(ctx, func(ctx Ctx) error {
		err := call.CallWithStack(ctx, stack)
		w.runs[run].over = true
		return err
	}); err != nil {
		if w.debug != nil {
			w.settle(w.runs[:run])
		}
		return V{}, err
	}
	switch len(f.t.Results) {
	case 0:
		return V{}, nil
	case 1:
		return iso.fromWasm(ctx, f.t.Results[0], stack[0])
	}
	l := make([]V, len(f.t.Results))
	for i, t := range f.t.Results {
		var err error
		if l[i], err = iso.fromWasm(ctx, t, stack[i]); err != nil {
			return V{}, err
		}
	}
	return iso.array(l), nil
}

// enterWasm has a module run in f, and turns its error into JavaScript's.
func (iso *Isolate) enterWasm(ctx Ctx, f func(Ctx) error) error {
	if iso.wasm.threads {
		ctx = context.WithValue(ctx, waiting{}, iso)
	}
	w := iso.wasm
	w.depth++
	err := f(ctx)
	w.depth--
	w.fresh()
	if err == nil {
		return nil
	}
	if p := w.panicked; p != nil {
		w.panicked, w.pending = nil, nil
		panic(p)
	}
	if err := w.pending; err != nil {
		w.pending = nil
		return err
	}
	return iso.trapped(ctx, iso.wasmTrap(ctx, err))
}

// wasmTrap is the error that a trap is for scripts.
func (iso *Isolate) wasmTrap(ctx Ctx, err error) error {
	var exit *sys.ExitError
	if errors.As(err, &exit) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return iso.throw("RuntimeError", "the module was closed")
	}
	msg, _, _ := strings.Cut(err.Error(), "\n")
	msg = strings.TrimPrefix(msg, "wasm error: ")
	if i := strings.LastIndex(msg, "wasm error: "); i >= 0 {
		msg = msg[i+len("wasm error: "):]
	}
	switch msg {
	case "stack overflow":
		return iso.throw("RangeError", "Maximum call stack size exceeded")
	case "out of bounds memory access":
		msg = "memory access out of bounds"
	case "integer divide by zero":
		msg = "divide by zero"
	case "integer overflow", "invalid conversion to integer":
		msg = "float unrepresentable in integer range"
	case "invalid table access": // or an index out of bounds
		msg = "null function"
	case "indirect call type mismatch":
		msg = "function signature mismatch"
	case "unaligned atomic":
		msg = "operation does not support unaligned accesses"
	case "null reference":
		msg = "dereferencing a null pointer"
	case "uncaught exception":
		o := iso.newObj(iso.wasmProtos["Exception"])
		o.Data = &wasmException{}
		return &ignition.JSException{Val: value.FromObject(o)}
	}
	return iso.throw("RuntimeError", "%s", msg)
}

// fresh detaches the buffers of memories that have grown.
func (w *wasmStore) fresh() {
	for i := 0; i < len(w.mems); i++ {
		m := w.mems[i]
		b := m.buf.ArrayBufferData()
		if uint32(len(b.Data)) == m.mem.Size() {
			continue
		}
		if b.Growable {
			b.Data, _ = m.mem.Read(0, m.mem.Size())
			continue
		}
		if !b.Shared {
			b.Data, b.Detached = nil, true
		}
		m.buf = nil
		w.mems = append(w.mems[:i], w.mems[i+1:]...)
		i--
	}
}

// hostFunc is the function of Go through which a module calls fn.
func (iso *Isolate) hostFunc(fn V, t wasmbin.FuncType) api.GoModuleFunc {
	w := iso.wasm
	odd := false
	for _, l := range [][]wasmbin.ValType{t.Params, t.Results} {
		for _, t := range l {
			odd = odd || t == wasmbin.V128 || t == wasmbin.ExnRef
		}
	}
	return func(ctx context.Context, _ api.Module, stack []uint64) {
		fail := func(err error) {
			w.pending = err
			panic(errWasmThrow)
		}
		defer func() {
			if r := recover(); r != nil {
				if r != errWasmThrow {
					w.panicked = r
				}
				panic(errWasmThrow)
			}
		}()
		if odd {
			fail(iso.typeError("type incompatibility when transforming from/to JS"))
		}
		w.fresh()
		args := make([]V, len(t.Params))
		var err error
		for i, t := range t.Params {
			if args[i], err = iso.fromWasm(ctx, t, stack[i]); err != nil {
				fail(err)
			}
		}
		v, err := iso.Call(ctx, fn, V{}, args)
		if err != nil {
			fail(err)
		}
		if w.debug != nil && iso.dbg != nil && iso.asks.Load()&uint32(AskPause) != 0 { // as at V8's next stack check
			iso.Unask(AskPause)
			iso.dbg.guarded = true
			iso.dbg.PauseNext(true)
		}
		switch len(t.Results) {
		case 0:
		case 1:
			if stack[0], err = iso.toWasm(ctx, t.Results[0], v); err != nil {
				fail(err)
			}
		default:
			if !v.IsObject() {
				fail(iso.typeError("multi-return value must be iterable"))
			}
			l, err := ignition.List(ctx, iso, v)
			if err != nil {
				fail(err)
			}
			if len(l) != len(t.Results) {
				fail(iso.typeError("multi-return length mismatch"))
			}
			out := make([]uint64, len(l))
			for i, v := range l {
				if out[i], err = iso.toWasm(ctx, t.Results[i], v); err != nil {
					fail(err)
				}
			}
			copy(stack, out)
		}
	}
}

// ---- Tables, memories and globals ---------------------------------------------

// tableOps makes the module that reaches into a table; at is where it is, or
// nil to make a new one.
func (w *wasmStore) tableOps(ctx Ctx, at *wasmAt, elem wasmbin.ValType, l wasmbin.Limits) (*wasmTableOps, error) {
	b := &wasmbin.Builder{}
	d := wasmbin.Desc{Kind: wasmbin.Table, Elem: elem, Limits: l}
	from := map[string]api.Module{}
	if at != nil {
		d.Limits = wasmbin.Limits{}
		b.Import("t", at.name, d)
		from["t"] = at.mod
	} else {
		b.Define(d, nil)
	}
	i32, ref := []wasmbin.ValType{wasmbin.I32}, []wasmbin.ValType{elem}
	b.Export("t", wasmbin.Table, 0)
	b.Export("get", wasmbin.Func, b.Func(b.Type(wasmbin.FuncType{Params: i32, Results: ref}), []byte{0x20, 0, 0x25, 0}))
	b.Export("set", wasmbin.Func, b.Func(b.Type(wasmbin.FuncType{Params: []wasmbin.ValType{wasmbin.I32, elem}}), []byte{0x20, 0, 0x20, 1, 0x26, 0}))
	b.Export("grow", wasmbin.Func, b.Func(b.Type(wasmbin.FuncType{Params: []wasmbin.ValType{elem, wasmbin.I32}, Results: i32}), []byte{0x20, 0, 0x20, 1, 0xfc, 15, 0}))
	b.Export("size", wasmbin.Func, b.Func(b.Type(wasmbin.FuncType{Results: i32}), []byte{0xfc, 16, 0}))
	m, err := w.load(ctx, b, w.name(), from)
	if err != nil {
		return nil, err
	}
	return &wasmTableOps{mod: m, get: m.ExportedFunction("get"), set: m.ExportedFunction("set"), grow: m.ExportedFunction("grow"), size: m.ExportedFunction("size")}, nil
}

func (o *wasmTableOps) put(i uint32, r uint64) {
	o.stack = [2]uint64{uint64(i), r}
	_ = o.set.CallWithStack(context.Background(), o.stack[:])
}

func (w *wasmStore) newTable(ctx Ctx, elem wasmbin.ValType, l wasmbin.Limits) (*wasmTable, error) {
	ops, err := w.tableOps(ctx, nil, elem, l)
	if err != nil {
		return nil, err
	}
	t := &wasmTable{wasmAt: wasmAt{ops.mod, "t"}, elem: elem, limits: l, ops: ops}
	if elem == wasmbin.ExternRef {
		w.tables = append(w.tables, t)
	}
	return t, nil
}

// open makes sure that t has its functions.
func (w *wasmStore) open(ctx Ctx, t *wasmTable) (err error) {
	if t.ops == nil {
		t.ops, err = w.tableOps(ctx, &t.wasmAt, t.elem, t.limits)
	}
	return err
}

func (t *wasmTable) len() uint32 {
	if t.ops == nil {
		return 0
	}
	t.ops.stack[0] = 0
	_ = t.ops.size.CallWithStack(context.Background(), t.ops.stack[:1])
	return uint32(t.ops.stack[0])
}

func (t *wasmTable) get(i uint32) uint64 {
	t.ops.stack[0] = uint64(i)
	_ = t.ops.get.CallWithStack(context.Background(), t.ops.stack[:1])
	return t.ops.stack[0]
}

func (t *wasmTable) grow(n uint32, r uint64) (old uint32, ok bool) {
	size := t.len()
	limit := uint64(wasmMaxTable)
	if t.limits.HasMax {
		limit = min(limit, t.limits.Max)
	}
	if uint64(size)+uint64(n) > limit {
		return 0, false
	}
	t.ops.stack = [2]uint64{r, uint64(n)}
	_ = t.ops.grow.CallWithStack(context.Background(), t.ops.stack[:])
	return uint32(t.ops.stack[0]), uint32(t.ops.stack[0]) != math.MaxUint32
}

func (w *wasmStore) newMemory(ctx Ctx, l wasmbin.Limits) (m *wasmMemory, err error) {
	defer func() {
		if recover() != nil { // no room for so much
			err = errors.New("could not allocate memory")
		}
	}()
	b := &wasmbin.Builder{}
	b.Export("m", wasmbin.Memory, b.Define(wasmbin.Desc{Kind: wasmbin.Memory, Limits: l}, nil))
	mod, err := w.load(ctx, b, w.name(), nil)
	if err != nil {
		return nil, err
	}
	return w.memory(wasmAt{mod, "m"}, l), nil
}

// buffer returns the ArrayBuffer of m, which is the module's own memory.
func (iso *Isolate) wasmBuffer(m *wasmMemory, resizable bool) *value.Object {
	if m.buf != nil {
		b := m.buf.ArrayBufferData()
		if b.Growable == resizable && (!b.Shared || len(b.Data) == int(m.mem.Size())) { // another thread may have made it grow
			return m.buf
		}
		if !b.Shared {
			b.Data, b.Detached = nil, true
		}
		iso.wasm.drop(m)
	}
	data, _ := m.mem.Read(0, m.mem.Size())
	if data == nil {
		data = []byte{}
	}
	o := iso.newObj(iso.abProto)
	b := &value.JSArrayBuffer{Data: data, MaxByteLength: len(data), Shared: m.limits.Shared, Growable: resizable}
	if resizable {
		b.MaxByteLength = int(m.maxPages()) * wasmPage
	}
	b.Resize = func(n int) error { return iso.resizeWasm(m, n) }
	o.Data = b
	if b.Shared {
		if iso.OnSharedMemory != nil {
			iso.OnSharedMemory()
		}
		b.Block = &m.shared.block
		o.Proto = iso.sabProto
		o.NoExt = !resizable
	}
	m.buf = o
	iso.wasm.mems = append(iso.wasm.mems, m)
	return o
}

func (m *wasmMemory) maxPages() uint64 {
	if m.limits.HasMax {
		return min(m.limits.Max, wasmMaxPages)
	}
	return wasmMaxPages
}

func (w *wasmStore) drop(m *wasmMemory) {
	m.buf = nil
	for i, x := range w.mems {
		if x == m {
			w.mems = append(w.mems[:i], w.mems[i+1:]...)
			return
		}
	}
}

// resizeWasm is resize() of a memory's buffer.
func (iso *Isolate) resizeWasm(m *wasmMemory, n int) error {
	who := "ArrayBuffer.prototype.resize"
	if m.limits.Shared {
		who = "SharedArrayBuffer.prototype.grow"
	}
	old := int(m.mem.Size())
	if n%wasmPage != 0 || n < old {
		return iso.throw("RangeError", "%s: Invalid length parameter", who)
	}
	if _, ok := m.grow(uint64(n-old) / wasmPage); !ok {
		return iso.throw("RangeError", "%s: Invalid length parameter", who)
	}
	iso.wasm.fresh()
	return nil
}

func (m *wasmMemory) grow(pages uint64) (old uint32, ok bool) {
	size := uint64(m.mem.Size() / wasmPage)
	if size+pages > m.maxPages() || size+pages >= wasmMaxPages { // Size counts in 32 bits
		return 0, false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return m.mem.Grow(uint32(pages))
}

// newGlobal makes a global with the value that the bits x are.
func (w *wasmStore) newGlobal(ctx Ctx, t wasmbin.ValType, mutable bool, x uint64) (*wasmGlobal, error) {
	b := &wasmbin.Builder{}
	b.Export("g", wasmbin.Global, b.Define(wasmbin.Desc{Kind: wasmbin.Global, Elem: t, Mutable: mutable}, constExpr(t, x)))
	m, err := w.load(ctx, b, w.name(), nil)
	if err != nil {
		return nil, err
	}
	g := &wasmGlobal{wasmAt: wasmAt{m, "g"}, g: m.ExportedGlobal("g"), t: t, mutable: mutable}
	if mutable && t.IsRef() {
		g.g.(api.MutableGlobal).Set(x)
		if t == wasmbin.ExternRef {
			w.globals = append(w.globals, g.g)
		}
	}
	return g, nil
}

// constExpr is the expression for bits x; a reference begins as null.
func constExpr(t wasmbin.ValType, x uint64) []byte {
	leb := func(op byte, v int64) []byte {
		b := []byte{op}
		for {
			c := byte(v & 0x7f)
			v >>= 7
			if v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
				return append(b, c)
			}
			b = append(b, c|0x80)
		}
	}
	bytes := func(op byte, n int) []byte {
		b := []byte{op}
		for i := range n {
			b = append(b, byte(x>>(8*i)))
		}
		return b
	}
	switch t {
	case wasmbin.I32:
		return leb(0x41, int64(int32(uint32(x))))
	case wasmbin.I64:
		return leb(0x42, int64(x))
	case wasmbin.F32:
		return bytes(0x43, 4)
	case wasmbin.F64:
		return bytes(0x44, 8)
	}
	return []byte{0xd0, t[0]}
}

func (g *wasmGlobal) set(x uint64) { g.g.(api.MutableGlobal).Set(x) }

func (iso *Isolate) globalValue(ctx Ctx, g *wasmGlobal) (V, error) {
	if g.fixed != nil {
		return *g.fixed, nil
	}
	return iso.fromWasm(ctx, g.t, g.g.Get())
}

// ---- Modules and instances ------------------------------------------------------

// compileWasm makes a module of raw; api is the function a script called.
func (iso *Isolate) compileWasm(ctx Ctx, api string, raw []byte) (*wasmModule, error) {
	w := iso.wasmStore()
	fail := func(msg string) (*wasmModule, error) {
		return nil, iso.throw("CompileError", "%s: %s", api, msg)
	}
	if len(raw) == 0 {
		return fail("BufferSource argument is empty")
	}
	if len(raw) > wasmMaxModule {
		return nil, iso.throw("RangeError", "%s: buffer source exceeds maximum size of %d (is %d)", api, wasmMaxModule, len(raw))
	}
	m, err := wasmbin.Parse(raw)
	bin, name := raw, w.name()
	var stops *wasmbin.Stops
	switch e := (*wasmbin.Error)(nil); {
	case errors.As(err, &e):
		return fail(e.Error())
	case err == nil:
		if bin = nil; iso.dbg != nil {
			bin, stops = m.RelinkStops("L", name)
		} else {
			bin = m.Relink("L", name)
		}
	}
	c, cerr := w.compile(ctx, bin)
	if cerr != nil {
		msg, _, _ := strings.Cut(cerr.Error(), "\n")
		return fail(msg)
	}
	if err != nil {
		c.Close(ctx)
		return fail(err.Error())
	}
	w.learn(m.Types)
	return &wasmModule{m: m, compiled: c, name: name, stops: stops}, nil
}

func (w *wasmStore) compile(ctx Ctx, bin []byte) (c wazero.CompiledModule, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	if len(bin) > 1<<17 {
		ctx = experimental.WithCompilationWorkers(ctx, min(4, runtime.GOMAXPROCS(0)))
	}
	return w.rt.CompileModule(experimental.WithPlaces(ctx), bin)
}

// instantiate starts m with what imports has.
func (iso *Isolate) instantiate(ctx Ctx, name string, inst *value.Object, m *wasmModule, imports V) (V, error) {
	w := iso.wasmStore()
	link := func(i int, format string, a ...any) error {
		im := m.m.Imports[i]
		return iso.throw("LinkError", "%s: Import #%d %q %q: %s", name, i, im.Module, im.Name, fmt.Sprintf(format, a...))
	}
	if len(m.m.Imports) > 0 && !imports.IsObject() {
		return V{}, iso.typeError("%s: Imports argument must be present and must be an object", name)
	}
	vals := make([]V, len(m.m.Imports))
	for i, im := range m.m.Imports {
		from, err := ignition.GetV(ctx, iso, imports, im.Module)
		if err != nil {
			return V{}, err
		}
		if !from.IsObject() {
			return V{}, iso.typeError("%s: Import #%d %q: module is not an object or function", name, i, im.Module)
		}
		if vals[i], err = ignition.GetV(ctx, iso, from, im.Name); err != nil {
			return V{}, err
		}
	}

	b := &wasmbin.Builder{}
	linker, host := w.name(), w.name()
	from := map[string]api.Module{}
	at := func(a wasmAt, d wasmbin.Desc) uint32 { // import it into the linker
		n := "p" + strconv.Itoa(len(from))
		from[n] = a.mod
		return b.Import(n, a.name, d)
	}
	type own struct {
		i int // the import
		t wasmbin.FuncType
	}
	var wraps []own
	type constant struct {
		i int
		t wasmbin.ValType
		x uint64
	}
	var consts []constant
	var objs [5][]any // what each index of a kind is, first the imports
	hb := w.rt.NewHostModuleBuilder(host)
	for i, im := range m.m.Imports {
		v := vals[i]
		var data any
		if v.Kind() == value.KindObject {
			data = v.Obj().Data
		}
		key := strconv.Itoa(i)
		switch im.Kind {
		case wasmbin.Func:
			t := m.m.Types[im.Type]
			if !v.IsCallable() {
				return V{}, link(i, "function import requires a callable")
			}
			if v.Kind() == value.KindFunction && w.byFn[v.Fn()] != nil {
				f := w.byFn[v.Fn()]
				if !f.t.Equal(t) {
					return V{}, link(i, "imported function does not match the expected type")
				}
				if err := w.at(ctx, f); err != nil {
					return V{}, err
				}
				b.Export(key, wasmbin.Func, at(f.wasmAt, wasmbin.Desc{Kind: wasmbin.Func, Type: b.Type(t)}))
				objs[wasmbin.Func] = append(objs[wasmbin.Func], f)
				continue
			}
			hb.NewFunctionBuilder().WithGoModuleFunction(iso.hostFunc(v, t), apiTypes(t.Params), apiTypes(t.Results)).Export(key)
			wraps = append(wraps, own{i, t})
			objs[wasmbin.Func] = append(objs[wasmbin.Func], nil) // known when the linker runs
		case wasmbin.Table:
			t, _ := data.(*wasmTable)
			if t == nil {
				return V{}, link(i, "table import requires a WebAssembly.Table")
			}
			if err := w.open(ctx, t); err != nil {
				return V{}, err
			}
			fail := func(format string, a ...any) error { return iso.throw("LinkError", name+": "+format, a...) }
			switch n := uint64(t.len()); {
			case n < im.Limits.Min:
				return V{}, fail("table import %d is smaller than initial %d, got %d", i, im.Limits.Min, n)
			case im.Limits.HasMax && !t.limits.HasMax:
				return V{}, fail("table import %d has no maximum length; required: %d", i, im.Limits.Max)
			case im.Limits.HasMax && t.limits.Max > im.Limits.Max:
				return V{}, fail("table import %d has a larger maximum size %x than the module's declared maximum %d", i, t.limits.Max, im.Limits.Max)
			case t.elem != im.Elem:
				return V{}, link(i, "imported table does not match the expected type")
			}
			b.Export(key, wasmbin.Table, at(t.wasmAt, im.Desc))
			objs[wasmbin.Table] = append(objs[wasmbin.Table], t)
		case wasmbin.Memory:
			x, _ := data.(*wasmMemory)
			if x == nil {
				return V{}, link(i, "memory import must be a WebAssembly.Memory object")
			}
			switch n := uint64(x.mem.Size() / wasmPage); {
			case n < im.Limits.Min:
				return V{}, link(i, "memory import has %d pages which is smaller than the declared initial of %d", n, im.Limits.Min)
			case im.Limits.HasMax && !x.limits.HasMax:
				return V{}, link(i, "memory import has no maximum limit, expected at most %d", im.Limits.Max)
			case im.Limits.HasMax && x.limits.Max > im.Limits.Max:
				return V{}, link(i, "memory import has a larger maximum size %d than the module's declared maximum %d", x.limits.Max, im.Limits.Max)
			case im.Limits.Shared != x.limits.Shared:
				d := map[bool]int{true: 1}
				return V{}, link(i, "mismatch in shared state of memory, declared = %d, imported = %d", d[im.Limits.Shared], d[x.limits.Shared])
			}
			b.Export(key, wasmbin.Memory, at(x.wasmAt, im.Desc))
			objs[wasmbin.Memory] = append(objs[wasmbin.Memory], x)
		case wasmbin.Global:
			if g, _ := data.(*wasmGlobal); g != nil {
				if g.mutable != im.Mutable {
					return V{}, link(i, "imported global does not match the expected mutability")
				}
				if g.t != im.Elem {
					return V{}, link(i, "imported global does not match the expected type")
				}
				b.Export(key, wasmbin.Global, at(g.wasmAt, im.Desc))
				objs[wasmbin.Global] = append(objs[wasmbin.Global], g)
				continue
			}
			if im.Mutable {
				return V{}, link(i, "imported mutable global must be a WebAssembly.Global object")
			}
			var x uint64
			var fixed *V
			switch {
			case im.Elem.IsRef():
				r, why, err := iso.refTo(ctx, im.Elem, v)
				if err != nil {
					return V{}, err
				}
				if why != "" {
					return V{}, link(i, "%s", why)
				}
				x, fixed = r, &vals[i]
			case im.Elem == wasmbin.I64 && v.Kind() == value.KindBigInt, im.Elem != wasmbin.I64 && im.Elem != wasmbin.V128 && (v.Kind() == value.KindSmi || v.Kind() == value.KindNumber):
				var err error
				if x, err = iso.toWasm(ctx, im.Elem, v); err != nil {
					return V{}, err
				}
			case im.Elem == wasmbin.V128:
				return V{}, link(i, "global import of type v128 must be a WebAssembly.Global")
			default:
				return V{}, link(i, "global import must be a number, valid Wasm reference, or WebAssembly.Global object")
			}
			consts = append(consts, constant{i, im.Elem, x})
			objs[wasmbin.Global] = append(objs[wasmbin.Global], &wasmGlobal{t: im.Elem, fixed: fixed})
		case wasmbin.Tag:
			t, _ := data.(*wasmTag)
			if t == nil {
				return V{}, link(i, "tag import requires a WebAssembly.Tag")
			}
			if !t.t.Equal(m.m.Types[im.Type]) {
				return V{}, link(i, "imported tag does not match the expected type")
			}
			if t.mod == nil { // made by a script
				b := &wasmbin.Builder{}
				b.Export("t", wasmbin.Tag, b.Define(wasmbin.Desc{Kind: wasmbin.Tag, Type: b.Type(t.t)}, nil))
				mod, err := w.load(ctx, b, w.name(), nil)
				if err != nil {
					return V{}, err
				}
				t.wasmAt = wasmAt{mod, "t"}
			}
			b.Export(key, wasmbin.Tag, at(t.wasmAt, wasmbin.Desc{Kind: wasmbin.Tag, Type: b.Type(t.t)}))
			objs[wasmbin.Tag] = append(objs[wasmbin.Tag], t)
		}
	}
	broken := func(err error) (V, error) {
		if w.pending != nil || w.panicked != nil {
			return V{}, iso.enterWasm(ctx, func(Ctx) error { return err })
		}
		msg := err.Error()
		if strings.Contains(msg, "wasm error: ") || errors.As(err, new(*sys.ExitError)) {
			return V{}, iso.wasmTrap(ctx, err)
		}
		msg, _, _ = strings.Cut(msg, "\n")
		return V{}, iso.throw("RuntimeError", "%s: %s", name, msg)
	}
	var lm api.Module
	if len(m.m.Imports) > 0 {
		// The functions of scripts are imported last, as wrappers come after them.
		if len(wraps) > 0 {
			// wazero finds these by name: a host module is none for its resolver.
			if _, err := hb.Instantiate(ctx); err != nil {
				return broken(err)
			}
			first := b.Import(host, strconv.Itoa(wraps[0].i), wasmbin.Desc{Kind: wasmbin.Func, Type: b.Type(wraps[0].t)})
			for _, o := range wraps[1:] {
				b.Import(host, strconv.Itoa(o.i), wasmbin.Desc{Kind: wasmbin.Func, Type: b.Type(o.t)})
			}
			for n, o := range wraps {
				var body []byte
				for i := range o.t.Params {
					body = append(body, wasmbin.Op(0x20, uint32(i))...)
				}
				f := b.Func(b.Type(o.t), append(body, wasmbin.Op(0x10, first+uint32(n))...))
				b.Export(strconv.Itoa(o.i), wasmbin.Func, f)
				wraps[n].i = o.i<<32 | int(f)
			}
		}
		for _, c := range consts {
			b.Export(strconv.Itoa(c.i), wasmbin.Global, b.Define(wasmbin.Desc{Kind: wasmbin.Global, Elem: c.t}, constExpr(c.t, c.x)))
		}
		var err error
		if lm, err = w.load(ctx, b, linker, from); err != nil {
			return broken(err)
		}
		n, fi := 0, 0
		for i, im := range m.m.Imports {
			if im.Kind == wasmbin.Func {
				if objs[wasmbin.Func][fi] == nil {
					objs[wasmbin.Func][fi] = iso.newWasmFunc(wasmAt{lm, strconv.Itoa(i)}, wraps[n].t, wasmFuncID{linker, uint32(wraps[n].i)})
					n++
				}
				fi++
			}
		}
		gi := 0
		for i, im := range m.m.Imports {
			if im.Kind == wasmbin.Global {
				if g := objs[wasmbin.Global][gi].(*wasmGlobal); g.mod == nil {
					g.wasmAt = wasmAt{lm, strconv.Itoa(i)}
					g.g = lm.ExportedGlobal(g.name)
					if g.t == wasmbin.ExternRef {
						w.globals = append(w.globals, g.g)
					}
				}
				gi++
			}
		}
	}

	// Functions are known by their module's name, so each instance needs one.
	compiled, self, stops := m.compiled, m.name, m.stops
	if m.used || stops == nil && iso.dbg != nil {
		self = w.name()
		var bin []byte
		if stops = nil; iso.dbg != nil {
			bin, stops = m.m.RelinkStops("L", self)
		} else {
			bin = m.m.Relink("L", self)
		}
		var err error
		if compiled, err = w.compile(ctx, bin); err != nil {
			return broken(err)
		}
	}
	m.used = true
	live := &wasmLive{src: m.script, name: self, self: inst, module: m, objs: &objs}
	w.lives[self], inst.Data = live, &wasmInstance{live: live}
	for i, f := range objs[wasmbin.Func] {
		if f := f.(*wasmFunc); lm != nil && f.id.module == linker && f.user == nil {
			f.user, f.nth = live, uint32(i)
		}
	}
	mod, err := w.boot(ctx, compiled, map[string]api.Module{"L": lm})
	if err != nil {
		return broken(err)
	}
	if stops != nil {
		if iso.stoppable(ctx, live, mod, stops); stops.Start >= 0 {
			w.depth++
			call := mod.ExportedFunction(wasmbin.HiddenName(stops.Start))
			run := len(w.runs)
			w.runs = append(w.runs, wasmRun{c: iso.top, call: call})
			_, err := call.Call(ctx)
			if w.runs[run].over = true; err != nil && w.pending == nil && w.panicked == nil {
				err = iso.trapped(ctx, iso.wasmTrap(ctx, err))
			}
			clear(w.runs[run:])
			w.runs = w.runs[:run]
			if w.depth--; err != nil {
				w.settle(w.runs)
				if e, ok := err.(*ignition.JSException); ok {
					return V{}, e
				}
				return broken(err)
			}
		}
	}
	w.fresh()

	if m.m.Refs() {
		for i, f := range objs[wasmbin.Func] {
			if g := mod.ExportedGlobal(wasmbin.RefName(i)); g != nil {
				f, r := f.(*wasmFunc), g.Get()
				w.byRef[r] = f
				if f.ref == 0 {
					f.ref = r
				}
			}
		}
	}
	for i := range m.m.Globals {
		if g := mod.ExportedGlobal(wasmbin.GlobalName(i)); g != nil {
			w.globals = append(w.globals, g)
		}
	}
	for k, l := range [][]wasmbin.Desc{m.m.Funcs, m.m.Tables, m.m.Memories, m.m.Globals, m.m.Tags} {
		objs[k] = append(objs[k], make([]any, len(l)-len(objs[k]))...)
	}
	for i, d := range m.m.Tables {
		if objs[wasmbin.Table][i] == nil && d.Elem == wasmbin.ExternRef {
			t := &wasmTable{wasmAt: wasmAt{mod, wasmbin.TableName(i)}, elem: d.Elem, limits: d.Limits}
			if err := w.open(ctx, t); err != nil {
				return broken(err)
			}
			w.tables = append(w.tables, t)
			objs[wasmbin.Table][i] = t
		}
	}
	live.mod = mod
	ex := iso.newObj(nil)
	for _, e := range m.m.Exports {
		ex.Define(e.Name, iso.wasmPart(live, e.Kind, e.Index, e.Name), value.Enumerable)
	}
	ex.NoExt = true
	return value.FromObject(ex), nil
}

// wasmPart is what an instance has at index, for scripts; wazero finds it by name.
func (iso *Isolate) wasmPart(x *wasmLive, kind wasmbin.Kind, index uint32, name string) V {
	at := wasmAt{x.mod, name}
	p := &x.objs[kind][index]
	d := x.module.m.Of(kind, index)
	switch kind {
	case wasmbin.Func:
		if *p == nil {
			id := wasmFuncID{x.name, index}
			f := iso.wasm.byName[id] // the start function may have shown it already
			if f == nil {
				f = iso.newWasmFunc(at, x.module.m.Types[d.Type], id)
			} else if f.mod == nil {
				f.wasmAt = at
			}
			*p = f
		}
		return value.FromFunc((*p).(*wasmFunc).fn)
	case wasmbin.Table:
		if *p == nil {
			*p = &wasmTable{wasmAt: at, elem: d.Elem, limits: d.Limits}
		}
		return iso.wasmObject("Table", &(*p).(*wasmTable).self, *p)
	case wasmbin.Memory:
		if *p == nil {
			*p = iso.wasm.memory(at, d.Limits)
		}
		return iso.wasmObject("Memory", &(*p).(*wasmMemory).self, *p)
	case wasmbin.Global:
		if *p == nil {
			*p = &wasmGlobal{wasmAt: at, g: x.mod.ExportedGlobal(name), t: d.Elem, mutable: d.Mutable}
		}
		return iso.wasmObject("Global", &(*p).(*wasmGlobal).self, *p)
	}
	if *p == nil {
		*p = &wasmTag{wasmAt: at, t: x.module.m.Types[d.Type]}
	}
	return iso.wasmObject("Tag", &(*p).(*wasmTag).self, *p)
}

// boot starts a module of a page, which may call scripts from its start
// function.
func (w *wasmStore) boot(ctx Ctx, c wazero.CompiledModule, from map[string]api.Module) (m api.Module, err error) {
	w.depth++
	defer func() {
		w.depth--
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
			if e, ok := r.(error); ok {
				err = e
			}
		}
	}()
	return w.start(ctx, c, from)
}

// wasmObject returns the object that shows data to scripts, made at first use.
func (iso *Isolate) wasmObject(class string, self **value.Object, data any) V {
	if *self == nil {
		*self = iso.newObj(iso.wasmProtos[class])
		(*self).Data = data
	}
	return value.FromObject(*self)
}
