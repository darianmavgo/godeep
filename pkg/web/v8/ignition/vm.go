package ignition

import (
	"context"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"weak"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// Host provides runtime hooks from the Isolate: globals, shapes, prototypes,
// error construction, call and construct dispatch, promises and tier-up.
type Host interface {
	Shapes() *value.ShapeTree
	Global() *value.Object
	Cells() map[string]*value.Cell // top-level let, const and class bindings
	ArrayProto() *value.Object
	ObjectProto() *value.Object
	FromHost() bool // what runs now was called by one of the browser's own scripts
	StringProto() *value.Object
	NumberProto() *value.Object
	BoolProto() *value.Object
	BigIntProto() *value.Object
	SymbolProto() *value.Object
	FuncProto() *value.Object
	MakeError(kind, msg string) V
	Call(ctx context.Context, callee, this V, args []V) (V, error)
	Construct(ctx context.Context, callee V, args []V, newTarget V) (V, error)
	// Frames is where the frames of calls come from.
	Frames() *FramePool
	NewRegExp(pattern, flags string) (V, error)
	NewPendingPromise() (V, func(V), func(V))
	// Await calls done in a microtask once v has settled.
	// waiter, if not nil, is the entry of the function that awaits.
	Await(ctx context.Context, v V, waiter *CallInfo, done func(ctx context.Context, v V, rejected bool)) error
	// Import is import(spec, options) in code from src, ImportMeta its import.meta.
	Import(ctx context.Context, spec, options V, deferred bool, src *Source) (V, error)
	ImportMeta(src *Source) V
	// DirectEval runs src with access to env. EvalFn is the function that a
	// call must reach to be a direct eval.
	DirectEval(ctx context.Context, src V, env *value.Env, opts ast.Options) (V, error)
	EvalFn() *value.Function
	// OrdinaryHasInstance is the original Function.prototype[Symbol.hasInstance].
	OrdinaryHasInstance() *value.Function
	// IndexedProtos reports whether p, an array's prototype, or one of its
	// prototypes may have elements.
	IndexedProtos(p *value.Object) bool
	// PlainArrayIteration reports whether iterating a calls nothing but the
	// original Array iterator.
	PlainArrayIteration(a *value.Array) bool
	// Enter and Leave bracket the execution of a function. Enter fails when
	// the calls nest too deep; CheckDepth is Enter without the call.
	Enter(*CallInfo) error
	Leave(*CallInfo)
	// EnterCall is Enter with a new entry for a call of fn, and LeaveCall
	// takes it back.
	EnterCall(fn *value.Function, this V, args []V) (*CallInfo, error)
	LeaveCall(*CallInfo)
	CheckDepth() error
	// The disposal of using declarations: a disposer collects values, and each
	// DisposeStep disposes of some, until there is something to await or all
	// are done, when it returns the error, if any.
	NewDisposer() V
	AddDisposable(ctx context.Context, d, v V, async bool) error
	DisposeFailed(ctx context.Context, d, err V)
	DisposeStep(ctx context.Context, d V) (wait V, done bool, err error)
	// Descend counts a nested operation that is not a call; Ascend ends it.
	Descend() error
	Ascend()
	// Regs returns n zeroed registers, to be returned with FreeRegs in the
	// opposite order.
	Regs(n int) []V
	FreeRegs([]V)
	// OnLoopBackEdge is called on JumpLoop back-edges so the Isolate can trigger
	// OSR (On-Stack Replacement) into Sparkplug. It reports whether the loop
	// has earned Turboshaft too.
	OnLoopBackEdge(fn *value.Function) bool
	// RunLoop goes on from st, at the head of a loop, in Turboshaft code. If that
	// can't finish the function, the error is Moved, and the frame goes on with
	// what is in st then. It reports whether it is done.
	RunLoop(ctx context.Context, info *CallInfo, st *FrameState) (res V, done bool, err error)
	// PrivateOnNonExtensible reports whether adding a private field, method or
	// accessor to a non-extensible object is a TypeError (V8's shipped default).
	PrivateOnNonExtensible() bool
	// CheckRealmAccess fails when v is a d8 Realm global the current realm
	// may not touch: a different security token, or a detached global.
	CheckRealmAccess(v V) error
	// EnterRealm makes r the realm that runs, and returns the one that did.
	EnterRealm(r *value.Intrinsics) *value.Intrinsics
	// Check is asked now and then by code that runs for long. Its error ends that.
	Check(ctx context.Context) error
	// Stopped is asked at an OpDebugBreak and at a debugger statement, and Throws
	// when an exception appears in a function. An error takes the place of what
	// would come next.
	Stopped(ctx context.Context, c *CallInfo, statement bool) error
	Throws(ctx context.Context, c *CallInfo, e *JSException) error
}

// CallInfo is one entry of the call stack.
type CallInfo struct {
	Fn   *value.Function
	PC   int
	Ctor bool
	This V
	Args []V // as passed; the caller's registers
	Kept []V // the registers of a generator or async function, which are its own
	Up   *CallInfo
	// Promise is what a running async function settles.
	Promise *value.JSPromise
	Depth   int
	Slots   int // stack slots in use before this call
	// NewTarget is set for optimized code only; a frame has its own.
	NewTarget V
	// Entry is the state of the frame whose loop runs in optimized code.
	Entry *FrameState
	frame *frame // set for code that isn't optimized
}

// EachValue gives what the call holds (value.Holder).
func (c *CallInfo) EachValue(yield func(V)) {
	yield(c.This)
	if c.Fn != nil {
		yield(value.FromFunc(c.Fn))
	}
	for _, v := range c.Args {
		yield(v)
	}
	for _, v := range c.Kept {
		yield(v)
	}
}

// Moved is the error of code that was entered at a loop, and has put the state
// that the frame is to go on with in the Entry.
var Moved = errors.New("back to the frame")

// FrameState holds an Ignition register frame for deoptimization resumption
// from Maglev or Turboshaft back into Ignition at an exact bytecode PC.
type FrameState struct {
	PC   int
	Acc  V
	Regs []V
	Args []V
	Env  *value.Env

	Handlers []Handler
}

// Handler is an active try: where its handler is and the Env that it runs in.
type Handler struct {
	PC  int32
	Env *value.Env
}

// frame is a running, or suspended, function.
type frame struct {
	info      CallInfo
	ba        *BytecodeArray
	pc        int
	acc       V
	regs      []V
	env       *value.Env
	args      []V
	newTarget V
	handlers  []Handler
	thrown    error // to be thrown when the frame continues
	gen       *Generator
	live      *CallInfo  // stack entry to keep current instead of info
	outer     *value.Env // a program's environment before its own scopes
}

// FramePool keeps the frames of finished calls for the next ones.
type FramePool struct {
	free    []*frame
	scratch []*Scratch
	caught  [4]caught // the last ones that scripts caught in this task
	nCaught int
	// Message is what the promise that is being rejected is rejected for, if that was thrown.
	Message *JSException
}

// caught is an exception that a script caught. It does not keep the value,
// and what that knows of the stack, from being collected.
type caught struct {
	JSException
	obj weak.Pointer[value.Object] // instead of Val
}

// Catch notes that a script catches e, so that it is still known where e is
// from if the script throws it again or reports it.
func (p *FramePool) Catch(e *JSException) {
	c := caught{JSException: *e}
	if e.Val.Kind() == value.KindObject {
		c.obj, c.Val = weak.Make(e.Val.Obj()), V{}
	}
	p.caught[p.nCaught%len(p.caught)] = c
	p.nCaught++
}

// Caught returns v as the exception that a script has caught.
func (p *FramePool) Caught(v V) *JSException {
	for i := range min(p.nCaught, len(p.caught)) {
		c := &p.caught[(p.nCaught-1-i)%len(p.caught)]
		if v.Kind() == value.KindObject && c.obj.Value() == v.Obj() || c.obj == (weak.Pointer[value.Object]{}) && value.SameValue(c.Val, v) {
			e := c.JSException
			e.Val = v
			return &e
		}
	}
	return &JSException{Val: v}
}

// Forget drops the caught exceptions at the end of a task.
func (p *FramePool) Forget() {
	if p.nCaught > 0 {
		clear(p.caught[:])
		p.nCaught = 0
	}
}

// Scratch is what a call in optimized code needs besides its registers for
// tagged values. The numbers are not cleared between calls.
type Scratch struct {
	I32   [32]int32
	F64   [32]float64
	Bool  [32]bool
	Iter  [3]V      // the registers of an iterator, after an operation on it
	Tries []Handler // the active ones

	// For a function that needs more of them.
	MoreI32  []int32
	MoreF64  []float64
	MoreBool []bool
}

// Room is s, longer if need be, for n of what a function needs.
func Room[T any](s *[]T, n int) []T {
	if n > len(*s) {
		*s = make([]T, max(n, 64))
	}
	return *s
}

// Scratch returns an unused Scratch.
func (p *FramePool) Scratch() *Scratch {
	n := len(p.scratch)
	if n == 0 {
		return &Scratch{}
	}
	s := p.scratch[n-1]
	p.scratch = p.scratch[:n-1]
	return s
}

// PutScratch takes s back.
func (p *FramePool) PutScratch(s *Scratch) {
	if len(p.scratch) < 256 {
		if s.Iter[0] != (V{}) || s.Iter[1] != (V{}) {
			s.Iter = [3]V{}
		}
		if cap(s.Tries) > 0 {
			clear(s.Tries[:cap(s.Tries)]) // they would keep what they refer to alive
			s.Tries = s.Tries[:0]
		}
		p.scratch = append(p.scratch, s)
	}
}

func (p *FramePool) get() *frame {
	n := len(p.free)
	if n == 0 {
		return &frame{}
	}
	f := p.free[n-1]
	p.free = p.free[:n-1]
	return f
}

func (p *FramePool) put(f *frame) {
	if len(p.free) < 256 {
		clear(f.handlers[:cap(f.handlers)])
		*f = frame{handlers: f.handlers[:0]}
		p.free = append(p.free, f)
	}
}

type signal uint8

const (
	sigReturn signal = iota
	sigYield
	sigAwait
)

// Prepare returns fn's code, compiling it if this is its first call.
func Prepare(fn *value.Function) *BytecodeArray {
	ba := fn.Bytecode.(*BytecodeArray)
	ba.Prepare()
	if fn.Feedback == nil {
		if ba.Feedback == nil {
			ba.Feedback = value.NewFeedbackVector(ba.NumBinaryFB, ba.NumCompareFB, ba.NumPropFB, ba.NumCallFB)
		}
		fn.Feedback = ba.Feedback
	}
	return ba
}

// LoopGuard is why code is given up on if a loop starts with a value that is
// not the number it was compiled for.
const LoopGuard = "not a number before a loop"

// Why code is given up on that read a property as if it could only be the
// length of an array or a string, or an element.
const (
	LengthGuess  = "not the length of an array or a string"
	ElementGuess = "not an element"
)

// maxShapeMisses is how often a function is optimized anew because of an
// object's shape before it gets code that takes any shape.
const maxShapeMisses = 8

// old reports whether code is no longer what fn is called with, though a frame
// that began before is still in it: a loop that runs for long, for one. What
// such a frame meets says nothing against the newer code.
func (ba *BytecodeArray) old(code any) bool {
	if ba.Maglev != nil || ba.Top == code {
		return false
	}
	for _, c := range ba.Loops {
		if c == code {
			return false
		}
	}
	return true
}

// NoteShapeMiss is NoteDeopt for a property access, with feedback ic, that met v.
// These do not keep the function from being optimized: each site is given up on
// only a few times.
func NoteShapeMiss(fn *value.Function, code any, reason string, ic *value.PropertyIC, v V) {
	ic.Miss(v)
	if !NoteDeopt(fn, code, reason) {
		return
	}
	if fb := fn.Feedback; fb != nil {
		fb.DeoptCount--
		if fb.ShapeMisses++; fb.ShapeMisses == maxShapeMisses {
			for i := range fb.PropertyICs {
				fb.PropertyICs[i].State = value.ICMegamorphic
			}
		}
	}
}

// maxBails is how often a function may do what it can't as a part of its callers.
const maxBails = 20

// NoteBail records that callee did what it can't as a part of fn.
func NoteBail(fn *value.Function, code any, callee *value.Function) {
	c, ok := callee.Bytecode.(*BytecodeArray)
	if !ok {
		return
	}
	if c.Bails++; c.Bails >= maxBails {
		c.NoInline = true
		if ba, ok := fn.Bytecode.(*BytecodeArray); ok && !ba.old(code) {
			ba.Maglev, ba.Turboshaft, ba.Top, ba.Loops = nil, nil, nil, nil
		}
	}
}

// NoteDeopt records that fn's optimized code met something it was not
// compiled for and is to be thrown away. It returns false if it was already.
func NoteDeopt(fn *value.Function, code any, reason string) bool {
	ba, _ := fn.Bytecode.(*BytecodeArray)
	if ba != nil && ba.old(code) {
		return false
	}
	if fn.Feedback != nil {
		// Each guess is made once.
		switch {
		case ba != nil && reason == LengthGuess:
			ba.NoLength = true
		case ba != nil && reason == ElementGuess:
			ba.NoElements = true
		default:
			fn.Feedback.DeoptCount++
		}
		fn.Feedback.InvocationCount, fn.Feedback.LoopTicks = 0, 0 // earn the next tier again
		fn.Feedback.DeoptReason = reason
		if reason == LoopGuard {
			fn.Feedback.NoLoopGuards = true
		}
	}
	fn.CurrentTier = value.TierIgnition
	if ba != nil {
		ba.Maglev, ba.Turboshaft, ba.Top, ba.Loops = nil, nil, nil, nil
	}
	return true
}

// Run executes a function in Ignition.
func Run(ctx Ctx, h Host, fn *value.Function, this V, args []V) (V, error) {
	return RunWithTarget(ctx, h, fn, this, args, V{})
}

// RunWithTarget is Run with a new.target.
func RunWithTarget(ctx Ctx, h Host, fn *value.Function, this V, args []V, newTarget V) (V, error) {
	return RunAs(ctx, h, fn, Prepare(fn), this, args, newTarget)
}

// RunAs is RunWithTarget with ba for the code of fn, which has the same instructions.
func RunAs(ctx Ctx, h Host, fn *value.Function, ba *BytecodeArray, this V, args []V, newTarget V) (V, error) {
	keep := ba.IsAsync || ba.IsGenerator
	var f *frame
	if keep {
		f = &frame{regs: make([]V, ba.NumRegs)}
	} else {
		pool := h.Frames()
		f = pool.get()
		f.regs = h.Regs(ba.NumRegs)
		defer func() {
			h.FreeRegs(f.regs)
			pool.put(f)
		}()
	}
	f.ba, f.env, f.args, f.newTarget = ba, fn.ClosureEnv, args, newTarget
	f.info.Fn, f.info.This, f.info.Ctor, f.info.Args = fn, this, newTarget.Kind() != value.KindUndefined, args
	f.info.frame = f
	SetArgs(h, ba, f.regs, args)
	if keep {
		f.args = append([]V(nil), args...)
		f.info.Args, f.info.Kept = f.args, f.regs
		if !ba.IsGenerator {
			return startAsync(ctx, h, f)
		}
	}
	if err := h.Enter(&f.info); err != nil {
		return V{}, err
	}
	v, _, err := f.run(ctx, h)
	h.Leave(&f.info)
	return v, err
}

// SetArgs puts the arguments of a call into the first registers.
func SetArgs(h Host, ba *BytecodeArray, regs, args []V) {
	n := len(ba.Params)
	copy(regs[:n], args)
	if ba.RestParam {
		var rest []V
		if len(args) >= n {
			rest = append(rest, args[n-1:]...)
		}
		regs[n-1] = value.FromArray(value.NewArray(rest, h.ArrayProto()))
	}
}

// RunFromFrame continues a function whose optimized code gave up at st.
func RunFromFrame(ctx Ctx, h Host, info *CallInfo, st FrameState) (V, error) {
	f := &frame{info: CallInfo{Fn: info.Fn, This: info.This}, ba: info.Fn.Bytecode.(*BytecodeArray), pc: st.PC, acc: st.Acc, regs: st.Regs, args: st.Args, env: st.Env, handlers: st.Handlers, newTarget: info.NewTarget}
	f.info.Up, f.info.Depth, f.info.Slots = info.Up, info.Depth, info.Slots
	// The entry of the optimized frame stays on the stack: keep it current.
	f.live, info.frame = info, f
	v, _, err := f.run(ctx, h)
	info.frame = nil
	return v, err
}

// CoerceThis gives a sloppy function's this its object form.
func CoerceThis(h Host, this V) V {
	switch {
	case this.IsNullish():
		return h.Global().Self()
	case this.IsObject():
		return this
	}
	v, _ := ToObj(h, this)
	return v
}

// ToException turns any error of a host function into a JavaScript value, or
// reports false if script must not see it (the context was cancelled).
func ToException(ctx Ctx, h Host, err error) (V, bool) {
	if e, ok := err.(*JSException); ok {
		return e.Val, true
	}
	if ctx.Err() != nil || uncatchable(err) || err == context.Canceled || err == context.DeadlineExceeded {
		return V{}, false
	}
	return h.MakeError("Error", err.Error()), true
}

// badDerivedReturn is the error for what a derived constructor returned, or
// for a this it never set. It is of the caller's realm, as the constructor has
// returned by then.
func badDerivedReturn(h Host, info *CallInfo, noThis bool) error {
	if info.Up != nil && info.Up.Fn != nil && info.Up.Fn.Realm != info.Fn.Realm {
		defer h.EnterRealm(h.EnterRealm(info.Up.Fn.Realm))
	}
	if noThis {
		return throwName(h, ".this")
	}
	return Throw(h, "TypeError", "Derived constructors may only return object or undefined")
}

func throwName(h Host, name string) error {
	if name == ".this" {
		return Throw(h, "ReferenceError", "Must call super constructor in derived class before accessing 'this' or returning from derived constructor")
	}
	return Throw(h, "ReferenceError", "Cannot access '%s' before initialization", name)
}

func throwConst(h Host) error {
	return Throw(h, "TypeError", "Assignment to constant variable.")
}

func throwUsing(h Host, await bool) error {
	if await {
		return Throw(h, "TypeError", "Assignment to await using variable.")
	}
	return Throw(h, "TypeError", "Assignment to using variable.")
}

// run executes f until it returns, throws or suspends.
func (f *frame) run(ctx Ctx, h Host) (V, signal, error) {
	ba := f.ba
	code := ba.Code
	if ba.Fast != nil {
		code = ba.Fast
	}
	regs := f.regs
	acc := f.acc
	pc := f.pc
	fb := f.info.Fn.Feedback
	err := f.thrown
	f.thrown = nil
	info := &f.info
	if f.live != nil {
		info = f.live
	}
	loops := 0

	for {
		if err != nil {
			je, _ := err.(*JSException)
			if je != nil {
				je.Locate(ba, info.PC)
				if !je.Told {
					je.Told = true
					if e := h.Throws(ctx, info, je); e != nil {
						err = e
						continue
					}
				}
			} else if f.again(h, info, err) {
				acc, pc, err = V{}, 0, nil
				code = ba.Fast
				continue
			}
			n := len(f.handlers)
			if n == 0 {
				return V{}, sigReturn, err
			}
			v, ok := ToException(ctx, h, err)
			if !ok {
				return V{}, sigReturn, err
			}
			if je != nil {
				h.Frames().Catch(je)
			}
			acc, err = v, nil
			pc = int(f.handlers[n-1].PC)
			f.env = f.handlers[n-1].Env
			f.handlers = f.handlers[:n-1]
		}
		if pc >= len(code) {
			return V{}, sigReturn, nil
		}
		ins := &code[pc]
		info.PC = pc
		pc++

	dispatch:
		switch ins.Op {
		case OpNop:
		case OpDebugger:
			f.acc = acc
			err = h.Stopped(ctx, info, true)
		case OpDebugBreak:
			f.acc = acc
			if err = h.Stopped(ctx, info, false); err != nil {
				continue
			}
			acc, ins = f.acc, &ba.Code[pc-1]
			goto dispatch
		case OpCount:
			ba.Blocks[ins.A].Count++
		case OpLdaZero:
			acc = value.Smi(0)
		case OpLdaSmi:
			acc = value.Smi(ins.A)
		case OpLdaConstant:
			acc = ba.Constants[ins.A]
		case OpLdaUndefined:
			acc = V{}
		case OpLdaNull:
			acc = value.Null()
		case OpLdaTrue:
			acc = value.FromBool(true)
		case OpLdaFalse:
			acc = value.FromBool(false)
		case OpLdaHole:
			acc = value.Hole()
		case OpLdaThis:
			if !ba.Strict && !f.info.This.IsObject() {
				f.info.This = CoerceThis(h, f.info.This)
			}
			acc = f.info.This
		case OpLdaNewTarget:
			acc = f.newTarget
		case OpLdaHome:
			acc = V{}
			if o := f.info.Fn.HomeObj; o != nil {
				acc = o.Self()
			}
		case OpLdaSelf:
			acc = value.FromFunc(f.info.Fn)
		case OpLdar:
			acc = regs[ins.A]
		case OpStar:
			regs[ins.A] = acc
		case OpMov:
			regs[ins.B] = regs[ins.A]
		case OpThrowIfHole:
			if acc.Kind() == value.KindHole {
				err = throwName(h, ba.Names[ins.A])
			}
		case OpThrowConst:
			if ins.A != 0 {
				err = throwUsing(h, ins.A == 2)
			} else {
				err = throwConst(h)
			}

		case OpLdaGlobal:
			acc, err = LoadGlobal(ctx, h, ba.Names[ins.A], ins.B == 1, &fb.PropertyICs[ins.FBSlot])
		case OpStaGlobal:
			err = StoreGlobal(ctx, h, ba.Names[ins.A], acc, ins.B == 1, &fb.PropertyICs[ins.FBSlot])
		case OpInitGlobal:
			h.Cells()[ba.Names[ins.A]].V = acc
		case OpDeclareVars:
			err = declareVars(ctx, h, f)
		case OpDeclareFunc:
			err = declareFunc(ctx, h, f, ba.Names[ins.A], acc)
		case OpPushEnv:
			f.env = value.NewEnv(f.env, ba.Scopes[ins.A])
		case OpPushWith:
			var o V
			if o, err = ToObj(h, acc); err == nil {
				f.env = &value.Env{Parent: f.env, Info: withInfo, With: &o}
			}
		case OpPopEnv:
			f.env = f.env.Parent
		case OpCopyEnv:
			f.env = f.env.Copy()
		case OpLdaContext:
			acc = f.env.At(ins.A).Slots[ins.B]
			if ins.C > 0 && acc.Kind() >= value.KindHole {
				if acc = acc.Deref(); acc.Kind() == value.KindHole {
					err = throwName(h, ba.Names[ins.C-1])
				}
			}
		case OpStaContext:
			s := &f.env.At(ins.A).Slots[ins.B]
			if ins.C > 0 && s.Kind() == value.KindHole {
				err = throwName(h, ba.Names[ins.C-1])
				continue
			}
			*s = acc
		case OpLdaLookup:
			acc, _, err = lookup(ctx, h, f.env, ba.Names[ins.A], ins.B)
		case OpLdaLookupCall:
			acc, regs[ins.B], err = lookup(ctx, h, f.env, ba.Names[ins.A], 0)
		case OpStaLookup:
			err = assignLookup(ctx, h, f.env, ba.Names[ins.A], acc, ins.B)
		case OpDeleteLookup:
			var ok bool
			ok, err = deleteLookup(ctx, h, f.env, ba.Names[ins.A])
			acc = value.FromBool(ok)
		case OpCreateArgs:
			acc = f.arguments(h, ins.A)

		case OpAdd:
			l := &regs[ins.A]
			if l.Kind() == value.KindSmi && acc.Kind() == value.KindSmi {
				if s := int64(l.Int()) + int64(acc.Int()); s == int64(int32(s)) {
					acc = value.Smi(int32(s))
					if p := &fb.BinaryOps[ins.FBSlot]; *p == value.BinaryNone {
						*p = value.BinarySignedSmall
					}
					continue
				}
			}
			acc, err = f.binary(ctx, h, ins, *l, acc, fb)
		case OpSub:
			l := &regs[ins.A]
			if l.Kind() == value.KindSmi && acc.Kind() == value.KindSmi {
				if s := int64(l.Int()) - int64(acc.Int()); s == int64(int32(s)) {
					acc = value.Smi(int32(s))
					if p := &fb.BinaryOps[ins.FBSlot]; *p == value.BinaryNone {
						*p = value.BinarySignedSmall
					}
					continue
				}
			}
			acc, err = f.binary(ctx, h, ins, *l, acc, fb)
		case OpMul, OpDiv, OpMod, OpPow, OpBitwiseAnd, OpBitwiseOr, OpBitwiseXor, OpShiftLeft, OpShiftRight, OpShiftRightLogical:
			acc, err = f.binary(ctx, h, ins, regs[ins.A], acc, fb)
		case OpAddSmi, OpSubSmi, OpMulSmi:
			if acc.Kind() == value.KindSmi && ins.Op != OpMulSmi {
				d := int64(ins.A)
				if ins.Op == OpSubSmi {
					d = -d
				}
				if s := int64(acc.Int()) + d; s == int64(int32(s)) {
					acc = value.Smi(int32(s))
					if p := &fb.BinaryOps[ins.FBSlot]; *p == value.BinaryNone {
						*p = value.BinarySignedSmall
					}
					continue
				}
			}
			acc, err = f.binary(ctx, h, ins, acc, value.Smi(ins.A), fb)
		case OpInc, OpDec:
			acc, err = IncDec(ctx, h, acc, ins.Op == OpInc, &fb.BinaryOps[ins.FBSlot])
		case OpNegate:
			l := acc
			if acc, err = Negate(ctx, h, l); err == nil {
				fb.BinaryOps[ins.FBSlot].Record(l, l, acc)
			}
		case OpBitwiseNot:
			l := acc
			if acc, err = BitNot(ctx, h, l); err == nil {
				fb.BinaryOps[ins.FBSlot].Record(l, l, acc)
			}
		case OpLogicalNot:
			acc = value.FromBool(!acc.Truthy())
		case OpTypeOf:
			acc = typeOf(acc)
		case OpToNumber:
			if !acc.IsNumeric() {
				var n float64
				if n, err = ToNumber(ctx, h, acc); err == nil {
					acc = value.NumberValue(n)
				}
			}
		case OpToNumeric:
			if !acc.IsNumeric() {
				acc, err = ToNumeric(ctx, h, acc)
			}
		case OpToString:
			if acc.Kind() != value.KindString {
				var s string
				if s, err = ToStr(ctx, h, acc); err == nil {
					acc = value.FromString(s)
				}
			}
		case OpToKey:
			switch acc.Kind() {
			case value.KindString, value.KindSmi:
			case value.KindSymbol:
				h.Shapes().Symbols[acc.Sym().Key] = acc.Sym()
			default:
				var k string
				if k, err = ToKey(ctx, h, acc); err == nil {
					acc = KeyValue(h, k)
				}
			}

		case OpTestEqual:
			l := regs[ins.A]
			fb.CompareOps[ins.FBSlot].Record(l, acc)
			var b bool
			b, err = Looser(ctx, h, l, acc)
			acc = value.FromBool(b)
		case OpTestEqualStrict:
			l := &regs[ins.A]
			fb.CompareOps[ins.FBSlot].Record(*l, acc)
			acc = value.FromBool(value.StrictEqual(*l, acc))
		case OpTestLessThan, OpTestLessThanOrEqual, OpTestGreaterThan, OpTestGreaterThanOrEqual:
			l := &regs[ins.A]
			fb.CompareOps[ins.FBSlot].Record(*l, acc)
			var b bool
			if l.Kind() == value.KindSmi && acc.Kind() == value.KindSmi {
				switch ins.Op {
				case OpTestLessThan:
					b = l.Int() < acc.Int()
				case OpTestLessThanOrEqual:
					b = l.Int() <= acc.Int()
				case OpTestGreaterThan:
					b = l.Int() > acc.Int()
				default:
					b = l.Int() >= acc.Int()
				}
			} else {
				b, err = Compare(ctx, h, ins.Op, *l, acc)
			}
			acc = value.FromBool(b)
		case OpTestIn:
			acc, err = testIn(ctx, h, regs[ins.A], acc)
		case OpTestInstanceOf:
			var b bool
			b, err = InstanceOf(ctx, h, regs[ins.A], acc)
			acc = value.FromBool(b)

		case OpJump:
			pc = int(ins.A)
		case OpJumpIfTrue:
			if acc.Truthy() {
				pc = int(ins.A)
			}
		case OpJumpIfFalse:
			if !acc.Truthy() {
				pc = int(ins.A)
			}
		case OpJumpIfNullish:
			if acc.IsNullish() {
				pc = int(ins.A)
			}
		case OpJumpIfNotNullish:
			if !acc.IsNullish() {
				pc = int(ins.A)
			}
		case OpJumpIfUndefined:
			if acc.Kind() == value.KindUndefined {
				pc = int(ins.A)
			}
		case OpJumpIfToken:
			if regs[ins.C].Int() == ins.B {
				pc = int(ins.A)
			}
		case OpJumpLoop:
			pc = int(ins.A)
			fb.LoopTicks++
			loops++
			if loops&0x7f == 0 {
				if err = h.Check(ctx); err != nil {
					continue
				}
				if h.OnLoopBackEdge(f.info.Fn) {
					st := &FrameState{PC: pc, Acc: acc, Regs: regs, Args: f.args, Env: f.env, Handlers: f.handlers}
					info.NewTarget, info.Entry = f.newTarget, st
					v, done, e := h.RunLoop(ctx, info, st)
					info.Entry = nil
					if done {
						return v, sigReturn, e
					}
					if e == Moved {
						copy(regs, st.Regs)
						pc, acc, f.env = st.PC, st.Acc, st.Env
						f.handlers = append(f.handlers[:0], st.Handlers...)
						loops = 0x7f // a loop around it is next
					}
				}
				if ba.Fast != nil {
					code = ba.Fast
				}
			}

		case OpGetNamedProperty:
			o := &regs[ins.A]
			ic := &fb.PropertyICs[ins.FBSlot]
			if o.Kind() == value.KindObject && ic.Count > 0 && ic.Entries[0].ShapeID == o.Obj().Shape.ID {
				acc = o.Obj().Slots[ic.Entries[0].Slot]
				continue
			}
			acc, err = LoadNamed(ctx, h, *o, ba.Names[ins.B], ic)
		case OpSetNamedProperty:
			o := &regs[ins.A]
			ic := &fb.PropertyICs[ins.FBSlot]
			if o.Kind() == value.KindObject && ic.Count > 0 && ic.Entries[0].ShapeID == o.Obj().Shape.ID {
				o.Obj().Slots[ic.Entries[0].Slot] = acc
				continue
			}
			err = StoreNamed(ctx, h, *o, ba.Names[ins.B], acc, ins.C == 1, ic)
		case OpDefineNamed:
			DefineNamed(regs[ins.A].Obj(), ba.Names[ins.B], acc, &fb.PropertyICs[ins.FBSlot])
		case OpGetKeyedProperty:
			acc, err = GetKeyed(ctx, h, regs[ins.A], acc)
		case OpSetKeyedProperty:
			err = SetKeyed(ctx, h, regs[ins.A], regs[ins.B], acc, ins.C == 1)
		case OpDefineKeyed:
			var k string
			if k, err = ToKey(ctx, h, regs[ins.B]); err == nil {
				regs[ins.A].Obj().Define(k, acc, value.DefaultFlags)
			}
		case OpDeleteNamedProperty:
			acc, err = deleteProp(ctx, h, regs[ins.A], ba.Names[ins.B], ins.C == 1)
		case OpDeleteKeyedProperty:
			acc, err = deleteKeyed(ctx, h, regs[ins.A], acc, ins.C == 1)
		case OpDefineMethod:
			err = defineMethod(ctx, h, regs[ins.A], regs[ins.B], acc, ins.C)
		case OpSetFuncName:
			setFuncName(h, acc, regs[ins.A], ins.B)
		case OpSetProtoLit:
			if acc.IsObject() || acc.Kind() == value.KindNull {
				regs[ins.A].Obj().Proto = acc.Object(h.Shapes())
			}
		case OpGetSuper:
			acc, err = getSuper(ctx, h, regs[ins.A], acc, regs[ins.B])
		case OpSetSuper:
			err = setSuper(ctx, h, regs[ins.A], regs[ins.C], acc, regs[ins.B], f.ba.Strict)
		case OpGetPrivate:
			acc, err = getPrivate(ctx, h, regs[ins.A], regs[ins.B].Sym())
		case OpSetPrivate:
			if ins.C == 1 {
				acc, err = countLoose(ctx, h, regs[ins.A], regs[ins.B].Sym(), acc)
				continue
			}
			err = setPrivate(ctx, h, regs[ins.A], regs[ins.B].Sym(), acc)
		case OpHasPrivate:
			if !acc.IsObject() {
				err = Throw(h, "TypeError", "Cannot use 'in' operator to search for '%s' in %s", regs[ins.A].Sym().Desc, Describe2(acc))
				continue
			}
			if err = h.CheckRealmAccess(acc); err != nil {
				continue
			}
			var name *value.Symbol
			if name, err = privateOf(h, acc, regs[ins.A].Sym()); err != nil {
				continue
			}
			acc = value.FromBool(acc.Object(h.Shapes()).HasOwn(name.Key))
		case OpNewPrivateName:
			acc = newPrivateName(h, ba, ins)
		case OpDefineField:
			err = defineField(ctx, h, f.info.This, regs[ins.A], acc, ins.B == 1)
		case OpDefinePrivateMethod:
			err = definePrivateMethod(ctx, h, f.info.Fn.HomeObj, f.info.This, regs[ins.A].Sym(), acc, ins.B)
		case OpCopyDataProps:
			err = CopyData(ctx, h, regs[ins.A].Obj(), acc, nil)
		case OpCopyDataPropsExcept:
			acc, err = copyExcept(ctx, h, regs[ins.A:ins.A+ins.B], acc)
		case OpRequireObject:
			if acc.IsNullish() {
				err = f.notDestructurable(h, acc, ins)
			}

		case OpCreateObject:
			acc = value.FromObject(value.NewObjectFor(ins.A, h.Shapes(), h.ObjectProto()))
		case OpCreateArray:
			acc = value.FromArray(value.NewArray(append([]V(nil), regs[ins.A:ins.A+ins.B]...), h.ArrayProto()))
		case OpCloneArray:
			acc = value.FromArray(value.NewArray(append([]V(nil), ba.Constants[ins.A].Arr().Elements...), h.ArrayProto()))
		case OpCreateRegExp:
			acc, err = h.NewRegExp(ba.Names[ins.A], ba.Names[ins.B])
		case OpCreateClosure:
			acc = value.FromFunc(NewClosure(ba.SubFuncs[ins.A], f.env))
		case OpTemplateObject:
			acc = templateObject(h, ba.Templates[ins.A])
		case OpArrayPush:
			a := regs[ins.A].Arr()
			a.Elements = append(a.Elements, acc)
		case OpArraySpread:
			a := regs[ins.A].Arr()
			a.Elements, err = f.spread(ctx, h, a.Elements, acc)

		case OpCreateClass:
			super := value.Hole()
			if ins.B >= 0 {
				super = regs[ins.B]
			}
			regs[ins.C], regs[ins.C+1], err = f.createClass(ctx, h, acc.Fn(), super)
		case OpSetClassFields:
			acc.Fn().HomeObj = regs[ins.A+1].Obj()
			regs[ins.A].Fn().Fields = acc.Fn()
		case OpRunStatics:
			acc.Fn().HomeObj = regs[ins.A].Fn().Own(h.Shapes())
			_, err = h.Call(ctx, acc, regs[ins.A], nil)
		case OpStaticBlock:
			acc.Fn().HomeObj = f.info.Fn.HomeObj
			_, err = h.Call(ctx, acc, f.info.This, nil)
		case OpAutoAccessor:
			err = autoAccessor(ctx, h, regs[ins.A], regs[ins.B], regs[ins.C].Sym())
		case OpDefaultCtor:
			if acc, err = GetProto(ctx, h, value.FromFunc(f.info.Fn)); err == nil {
				if acc, err = superConstruct(ctx, h, acc, f.info.Fn, f.args, f.newTarget); err == nil {
					err = InitFields(ctx, h, f.info.Fn, acc)
				}
			}
		case OpSuperCall:
			args := regs[ins.A+3:]
			if ins.B < 0 {
				args = args[0].Arr().Elements
			} else {
				args = args[:ins.B]
			}
			acc, err = superConstruct(ctx, h, regs[ins.A+1], regs[ins.A].Fn(), args, regs[ins.A+2])
		case OpGetSuperCtor:
			acc, err = GetProto(ctx, h, acc)
		case OpInitFields:
			if ins.C == 1 {
				err = InitFields(ctx, h, regs[ins.A].Fn(), acc)
			} else if acc.Kind() != value.KindHole {
				err = Throw(h, "ReferenceError", "Super constructor may only be called once")
			} else {
				acc = regs[ins.B]
			}
		case OpDerivedReturn:
			switch v := regs[ins.A]; {
			case v.IsObject():
				acc = v
			case v.Kind() != value.KindUndefined:
				err = badDerivedReturn(h, &f.info, false)
			case acc.Kind() == value.KindHole:
				err = badDerivedReturn(h, &f.info, true)
			}

		case OpGetIterator:
			it := regs[ins.A : ins.A+3]
			it[2] = value.FromBool(false)
			if acc.Kind() == value.KindArray && ins.B == 0 && h.PlainArrayIteration(acc.Arr()) {
				it[0], it[1] = acc, value.Smi(0)
				continue
			}
			it[0], it[1], err = f.iterator(ctx, h, acc)
		case OpGetAsyncIterator:
			it := regs[ins.A : ins.A+3]
			it[2] = value.FromBool(false)
			it[0], it[1], err = f.asyncIterator(ctx, h, acc)
		case OpIterStep, OpForOfStep:
			it := regs[ins.A : ins.A+3]
			var ok bool
			if ins.C == 1 && it[1].Kind() != value.KindSmi {
				acc, err = V{}, iterSkip(ctx, h, it)
				break
			}
			acc, ok, err = iterStep(ctx, h, it)
			if !ok && err == nil && ins.Op == OpForOfStep {
				pc = int(ins.B)
			}
		case OpIterCall:
			acc, err = h.Call(ctx, regs[ins.A+1], regs[ins.A], nil)
		case OpIterUnwrap:
			var done bool
			if done, err = iterDone(ctx, h, acc); err != nil {
				continue
			}
			if done {
				acc, pc = V{}, int(ins.B)
			} else {
				acc, err = GetV(ctx, h, acc, "value")
			}
		case OpIterRest:
			acc, err = iterRest(ctx, h, regs[ins.A:ins.A+3])
		case OpIterClose, OpIterCloseQuiet:
			err = iterEnd(ctx, h, regs[ins.A:ins.A+3], ins.Op == OpIterCloseQuiet)
		case OpIterReturn:
			var m V
			if m, err = GetMethod(ctx, h, regs[ins.A], "return"); err != nil {
				continue
			}
			if m.Kind() == value.KindUndefined {
				pc = int(ins.B)
				continue
			}
			acc, err = h.Call(ctx, m, regs[ins.A], nil)
		case OpCheckIterResult:
			if !acc.IsObject() {
				err = notIterResult(h, acc)
			}
		case OpForInPrepare:
			var o *value.Object
			if o, err = forInPrepare(ctx, h, acc); err == nil {
				regs[ins.A] = value.FromObject(o)
			}
		case OpForInNext:
			var ok bool
			if acc, ok, err = forInNext(ctx, h, regs[ins.A].Obj().Data.(*forIn)); !ok && err == nil {
				pc = int(ins.B)
			}

		case OpCallAnyReceiver:
			fn := &regs[ins.A]
			if !fn.IsCallable() {
				err = f.notCallable(h, *fn)
				continue
			}
			fb.CallICs[ins.FBSlot].Record(fn.Fn())
			acc, err = h.Call(ctx, *fn, V{}, regs[ins.B:ins.B+ins.C])
		case OpCallProperty:
			fn := &regs[ins.B]
			if !fn.IsCallable() {
				err = f.notCallable(h, *fn)
				continue
			}
			fb.CallICs[ins.FBSlot].Record(fn.Fn())
			acc, err = h.Call(ctx, *fn, regs[ins.A], regs[ins.B+1:ins.B+1+ins.C])
		case OpCallAnyReceiverSpread, OpCallPropertySpread:
			fn, this, args := regs[ins.A], V{}, regs[ins.B]
			if ins.Op == OpCallPropertySpread {
				fn, this, args = regs[ins.B], regs[ins.A], regs[ins.C]
			}
			if !fn.IsCallable() {
				err = f.notCallable(h, fn)
				continue
			}
			acc, err = h.Call(ctx, fn, this, args.Arr().Elements)
		case OpCallEval:
			fn := regs[ins.A]
			var args []V
			if ins.C < 0 {
				args = regs[ins.B].Arr().Elements
			} else {
				args = regs[ins.B : ins.B+ins.C]
			}
			if fn.Kind() == value.KindFunction && fn.Fn() == h.EvalFn() {
				if acc = (V{}); len(args) > 0 {
					acc, err = h.DirectEval(ctx, args[0], f.env, ba.Evals[ins.FBSlot].Options)
				}
				continue
			}
			if !fn.IsCallable() {
				err = f.notCallable(h, fn)
				continue
			}
			var this V
			if r := ba.Evals[ins.FBSlot].Recv; r >= 0 {
				this = regs[r]
			}
			acc, err = h.Call(ctx, fn, this, args)
		case OpConstruct, OpConstructSpread:
			fn := regs[ins.A]
			var args []V
			if ins.Op == OpConstruct {
				args = regs[ins.B : ins.B+ins.C]
			} else {
				args = regs[ins.B].Arr().Elements
			}
			if !fn.IsConstructor() {
				err = f.notConstructor(h, fn)
				continue
			}
			acc, err = h.Construct(ctx, fn, args, fn)
		case OpImport:
			acc, err = h.Import(ctx, regs[ins.A], acc, ins.B == 1, ba.src)
		case OpImportMeta:
			acc = h.ImportMeta(ba.src)
		case OpStaAnnexB:
			storeAnnexB(ctx, h, f, ba.Names[ins.A], acc)
		case OpNewDisposer:
			regs[ins.A] = h.NewDisposer()
		case OpAddDisposable:
			err = h.AddDisposable(ctx, regs[ins.A], acc, ins.B == 1)
		case OpDispose:
			if ins.B < 0 {
				h.DisposeFailed(ctx, regs[ins.A], acc)
			} else if regs[ins.B].Int() == tokThrow {
				h.DisposeFailed(ctx, regs[ins.A], regs[ins.C])
			}
		case OpDisposeStep:
			var done bool
			if acc, done, err = h.DisposeStep(ctx, regs[ins.A]); done {
				pc = int(ins.B)
			}

		case OpInitialYield:
			f.pc, f.regs = pc, regs
			return newGenerator(ctx, h, f)
		case OpYield:
			f.pc = pc
			return acc, sigYield, nil
		case OpAwait:
			f.pc = pc
			return acc, sigAwait, nil
		case OpDelegateCall:
			acc, err = delegateCall(ctx, h, regs[ins.A:ins.A+5], ins.B == 1)
		case OpDelegateResult:
			var done bool
			if done, err = iterDone(ctx, h, acc); err != nil {
				continue
			}
			if done || ins.C == 1 {
				acc, err = GetV(ctx, h, acc, "value")
			}
			if done {
				pc = int(ins.B)
			}

		case OpEnterTry:
			f.handlers = append(f.handlers, Handler{ins.A, f.env})
		case OpLeaveTry:
			f.handlers = f.handlers[:len(f.handlers)-1]
		case OpThrow:
			if ins.A == 1 {
				err = h.Frames().Caught(acc)
			} else {
				err = &JSException{Val: acc}
			}
		case OpThrowMsg:
			err = Throw(h, [...]string{"TypeError", "ReferenceError", "SyntaxError"}[ins.A], "%s", ba.Names[ins.B])
		case OpReturn:
			return acc, sigReturn, nil

		case OpFusedLoadSmi:
			acc = value.Smi(ins.A)
			regs[ins.C] = acc
			pc++
		case OpFusedMov:
			acc = regs[ins.A]
			regs[ins.B] = acc
			pc++
		case OpFusedReturn:
			return regs[ins.A], sigReturn, nil
		case OpFusedGetNamed:
			o := &regs[ins.A]
			ic := &fb.PropertyICs[ins.FBSlot]
			if o.Kind() == value.KindObject && ic.Count > 0 && ic.Entries[0].ShapeID == o.Obj().Shape.ID {
				acc = o.Obj().Slots[ic.Entries[0].Slot]
				regs[ins.C] = acc
				pc++
				continue
			}
			acc, err = LoadNamed(ctx, h, *o, ba.Names[ins.B], ic)
		case OpFusedGetKeyed:
			acc = regs[ins.B]
			if o := &regs[ins.A]; acc.Kind() == value.KindSmi && o.Kind() == value.KindArray && uint(acc.Int()) < uint(len(o.Arr().Elements)) {
				if e := &o.Arr().Elements[acc.Int()]; e.Kind() != value.KindHole {
					acc = *e
					pc++
				}
			}
		case OpFusedAdd, OpFusedSub, OpFusedMul, OpFusedAddSmi:
			r := &regs[ins.B]
			if r.Kind() == value.KindSmi {
				var s int64
				if ins.Op == OpFusedAddSmi {
					s = int64(r.Int()) + int64(ins.A)
				} else if l := &regs[ins.A]; l.Kind() != value.KindSmi {
					s = math.MaxInt64
				} else if ins.Op == OpFusedAdd {
					s = int64(l.Int()) + int64(r.Int())
				} else if ins.Op == OpFusedSub {
					s = int64(l.Int()) - int64(r.Int())
				} else if s = int64(l.Int()) * int64(r.Int()); s == 0 {
					s = math.MaxInt64 // may be -0
				}
				if s == int64(int32(s)) {
					if p := &fb.BinaryOps[ins.FBSlot]; *p == value.BinaryNone {
						*p = value.BinarySignedSmall
					}
					acc = value.Smi(int32(s))
					regs[ins.C] = acc
					pc += 2
					continue
				}
			}
			acc = *r
		case OpFusedLess, OpFusedLessEqual:
			l, r := &regs[ins.A], &regs[ins.B]
			if l.Kind() != value.KindSmi || r.Kind() != value.KindSmi {
				acc = *r
				continue
			}
			if p := &fb.CompareOps[ins.FBSlot]; *p == value.CompareNone {
				*p = value.CompareSignedSmall
			}
			if l.Int() < r.Int() || l.Int() == r.Int() && ins.Op == OpFusedLessEqual {
				acc = value.FromBool(true)
				pc += 2
			} else {
				acc = value.FromBool(false)
				pc = int(ins.C)
			}

		default:
			err = Throw(h, "SyntaxError", "unknown instruction %s", ins.Op)
		}
	}
}

func (f *frame) binary(ctx Ctx, h Host, ins *Instruction, l, r V, fb *value.FeedbackVector) (V, error) {
	op := ins.Op
	switch op {
	case OpAddSmi:
		op = OpAdd
	case OpSubSmi:
		op = OpSub
	case OpMulSmi:
		op = OpMul
	}
	res, err := BinaryOp(ctx, h, op, l, r)
	if err == nil {
		fb.BinaryOps[ins.FBSlot].Record(l, r, res)
	}
	return res, err
}

// IncDec implements ++ and --.
func IncDec(ctx Ctx, h Host, v V, inc bool, hint *value.BinaryOpHint) (V, error) {
	d := int32(-1)
	if inc {
		d = 1
	}
	n, err := ToNumeric(ctx, h, v)
	if err != nil {
		return V{}, err
	}
	one := value.Smi(d)
	var r V
	if n.Kind() == value.KindBigInt {
		r, err = bigOp(h, OpAdd, n.Big(), value.FromBigInt(bigSmall(d)).Big())
	} else {
		r = value.Add(n, one)
	}
	if hint != nil && err == nil {
		hint.Record(v, one, r)
	}
	return r, err
}

// BitNot implements ~.
func BitNot(ctx Ctx, h Host, v V) (V, error) {
	n, err := ToNumeric(ctx, h, v)
	if err != nil {
		return V{}, err
	}
	if n.Kind() == value.KindBigInt {
		return value.FromBigInt(new(big.Int).Not(n.Big())), nil
	}
	return value.Smi(^n.ToInt32()), nil
}

var typeNames = func() map[string]V {
	m := map[string]V{}
	for _, s := range []string{"undefined", "object", "boolean", "number", "string", "function", "symbol", "bigint"} {
		m[s] = value.FromString(s)
	}
	return m
}()

func typeOf(v V) V { return typeNames[v.Typeof()] }

func testIn(ctx Ctx, h Host, key, o V) (V, error) {
	if !o.IsObject() {
		return V{}, Throw(h, "TypeError", "Cannot use 'in' operator to search for '%s' in %s", Describe2(key), Describe2(o))
	}
	if i, ok := indexOf(key); ok && o.Kind() == value.KindArray && i < len(o.Arr().Elements) && o.Arr().Elements[i].Kind() != value.KindHole {
		return value.FromBool(true), nil
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return V{}, err
	}
	b, err := Has(ctx, h, o, k)
	return value.FromBool(b), err
}

// NewClosure makes a function from its code and the scope it is created in.
func NewClosure(ba *BytecodeArray, env *value.Env) *value.Function {
	var realm *value.Intrinsics
	if ba.src != nil {
		realm = ba.src.Realm
	}
	return &value.Function{
		Realm: realm,
		Name:  ba.Name, NParams: ba.Length, Bytecode: ba, ClosureEnv: env, Feedback: ba.Feedback,
		IsArrow: ba.IsArrow, IsAsync: ba.IsAsync, IsGenerator: ba.IsGenerator, IsMethod: ba.IsMethod,
		IsClass: ba.IsClass, IsDerived: ba.IsDerived, Strict: ba.Strict,
	}
}

// arguments makes the arguments object: 0 sloppy, 1 mapped to the parameters,
// 2 strict.
func (f *frame) arguments(h Host, mode int32) V {
	t := h.Shapes()
	n := len(f.args)
	o := value.NewObjectFor(int32(n)+3, t, h.ObjectProto())
	o.IsArguments = true
	callee, flags := value.FromFunc(f.info.Fn), value.HiddenFlags
	if mode == 2 {
		callee, flags = value.FromAccessor(&value.Accessor{Get: t.ThrowTypeError, Set: t.ThrowTypeError}), value.AccessorProp
	}
	values, iterable := h.ArrayProto().Get("values")
	if s := t.ArgsShape(n, mode == 2); s != nil && iterable {
		o.Slots = append(append(o.Slots, f.args...), value.Smi(int32(n)), values, callee)
		o.Shape = s
	} else {
		for i, a := range f.args {
			o.Set(strconv.Itoa(i), a)
		}
		o.Define("length", value.Smi(int32(n)), value.HiddenFlags)
		if iterable {
			o.Define(value.SymIterator.Key, values, value.HiddenFlags)
		}
		o.Define("callee", callee, flags)
	}
	if mode == 1 && min(n, len(f.ba.MappedSlots)) > 0 {
		m := &MappedArgs{Env: f.env, Slots: append([]int(nil), f.ba.MappedSlots[:min(len(f.args), len(f.ba.MappedSlots))]...)}
		// The parameters have not been stored yet.
		for i, s := range m.Slots {
			if s >= 0 {
				m.Env.Slots[s] = f.args[i]
			}
		}
		o.Data, o.Exotic = m, true
	}
	return value.FromObject(o)
}

// CallArguments makes an arguments object for a call that is running.
func CallArguments(h Host, c *CallInfo) V {
	f := &frame{args: c.Args}
	f.info.Fn = c.Fn
	return f.arguments(h, 0)
}

func templateObject(h Host, t *Template) V {
	if t.obj == nil {
		raw := make([]V, len(t.Raw))
		cooked := make([]V, len(t.Raw))
		for i := range raw {
			raw[i] = value.FromString(t.Raw[i])
			if t.Cooked[i] != nil {
				cooked[i] = value.FromString(*t.Cooked[i])
			}
		}
		r := value.NewArray(raw, h.ArrayProto())
		r.Freeze(true)
		t.obj = value.NewArray(cooked, h.ArrayProto())
		t.obj.Own().Define("raw", value.FromArray(r), 0)
		t.obj.Freeze(true)
	}
	return value.FromArray(t.obj)
}

// --- Variables found by name ---

var withInfo = &value.ScopeInfo{}

// With is the scope of what is in a with statement for o, inside parent.
func With(parent *value.Env, o V) *value.Env {
	return &value.Env{Parent: parent, Info: withInfo, With: &o}
}

func globalLookup(ctx Ctx, h Host, name string) (v V, ok bool, err error) {
	if c := h.Cells()[name]; c != nil {
		if c.V.Kind() == value.KindHole {
			return V{}, true, throwName(h, name)
		}
		return c.V, true, nil
	}
	g := h.Global().Self()
	if ok, err = Has(ctx, h, g, name); !ok || err != nil {
		return V{}, ok, err
	}
	v, err = GetV(ctx, h, g, name)
	return v, true, err
}

// LoadGlobal reads a global variable.
func LoadGlobal(ctx Ctx, h Host, name string, typeof bool, ic *value.PropertyIC) (V, error) {
	if ic.Cell != nil {
		if ic.Cell.V.Kind() == value.KindHole {
			return V{}, throwName(h, name)
		}
		return ic.Cell.V, nil
	}
	g := h.Global()
	if ic.Count > 0 && ic.Entries[0].ShapeID == g.Shape.ID {
		return g.Slots[ic.Entries[0].Slot], nil
	}
	if c := h.Cells()[name]; c != nil {
		ic.Cell = c
	} else if i := g.Shape.Lookup(name); i >= 0 && g.Slots[i].Kind() != value.KindAccessor {
		ic.Entries[0] = value.PropertyICEntry{ShapeID: g.Shape.ID, Slot: int32(i)}
		ic.Count = 1
		return g.Slots[i], nil
	}
	v, ok, err := globalLookup(ctx, h, name)
	if err == nil && !ok && !typeof {
		err = Throw(h, "ReferenceError", "%s is not defined", name)
	}
	return v, err
}

// StoreGlobal assigns a global variable.
func StoreGlobal(ctx Ctx, h Host, name string, v V, strict bool, ic *value.PropertyIC) error {
	c := ic.Cell
	if c == nil {
		g := h.Global()
		if ic.Count > 0 && ic.Entries[0].ShapeID == g.Shape.ID {
			g.Slots[ic.Entries[0].Slot] = v
			return nil
		}
		c = h.Cells()[name]
		ic.Cell = c
		if c == nil {
			if i := g.Shape.Lookup(name); i >= 0 && g.Shape.Flags(i)&(value.Writable|value.AccessorProp) == value.Writable {
				ic.Entries[0] = value.PropertyICEntry{ShapeID: g.Shape.ID, Slot: int32(i)}
				ic.Count = 1
				g.Slots[i] = v
				return nil
			}
		}
	}
	if c != nil {
		if c.V.Kind() == value.KindHole && !(c.Const && c.Repl) {
			return throwName(h, name)
		}
		if c.Const {
			return throwConst(h)
		}
		c.V = v
		return nil
	}
	g := h.Global().Self()
	if strict && !h.Global().HasOwn(name) {
		// V8 does not let strict code add a global either if an object that
		// the global inherits from has it, unless that has a say in it.
		plain := true
		for p := h.Global().Proto; p != nil; p = p.Proto {
			d := p.GetOwnDescriptor(name)
			if _, named := p.Data.(*value.Named); named && d == nil {
				continue // the elements and frames that a window has by name don't count
			}
			if d == nil && p.ProxyData() != nil { // it can tell
				has, err := Has(ctx, h, p.Self(), name)
				if err != nil {
					return err
				}
				plain = !has
				break
			}
			if d != nil || p.Exotic {
				plain = d != nil && d.Get.Kind() == value.KindUndefined && d.Set.Kind() == value.KindUndefined && d.Writable
				break
			}
		}
		if plain {
			return Throw(h, "ReferenceError", "%s is not defined", name)
		}
	}
	return SetNamed(ctx, h, g, name, v, strict)
}

// find looks for name in the scope chain. The result is the slot, or the
// object of a with statement, or the variables added by eval.
func find(ctx Ctx, h Host, e *value.Env, name string) (*value.Env, int, error) {
	typed := false
	for ; e != nil; e = e.Parent {
		typed = typed || e.Info.Typed
		if e.With != nil {
			if name[0] == '.' || name[0] == '#' {
				continue
			}
			if e.Info.Typed { // V8 asks only the object itself then
				d, err := GetOwn(ctx, h, *e.With, name)
				if err != nil {
					return nil, 0, err
				}
				if d == nil {
					continue
				}
				return e, -1, nil
			}
			ok, err := Has(ctx, h, *e.With, name)
			if err != nil {
				return nil, 0, err
			}
			if !ok {
				continue
			}
			u, err := GetV(ctx, h, *e.With, value.SymUnscopables.Key)
			if err != nil {
				return nil, 0, err
			}
			if u.IsObject() {
				x, err := GetV(ctx, h, u, name)
				if err != nil {
					return nil, 0, err
				}
				if x.Truthy() {
					continue
				}
			}
			return e, -1, nil
		}
		for i, n := range e.Info.Names {
			if n == name {
				if e.Info.Gone {
					return e, -3, nil
				}
				if typed && e.Info.Kind == value.ModuleScope && e.Slots[i].Deref().Kind() == value.KindHole {
					return nil, 0, Throw(h, "ReferenceError", "%s is not defined", name) // Context::Lookup knows no hole there
				}
				return e, i, nil
			}
		}
		if _, ok := e.Dyn[name]; ok {
			return e, -2, nil
		}
	}
	return nil, 0, nil
}

func lookup(ctx Ctx, h Host, env *value.Env, name string, mode int32) (v, recv V, err error) {
	e, i, err := find(ctx, h, env, name)
	if err != nil {
		return V{}, V{}, err
	}
	switch {
	case e == nil:
		v, ok, err := globalLookup(ctx, h, name)
		if !ok && err == nil && mode != 1 {
			if name[0] == '#' {
				return value.FromSymbol(value.LoosePrivate(name)), V{}, nil
			}
			if name == ".newtarget" {
				name = ".new.target" // where a function has stopped that has no use for it
			}
			err = Throw(h, "ReferenceError", "%s is not defined", name)
		}
		return v, V{}, err
	case i == -1:
		v, err = GetV(ctx, h, *e.With, name)
		return v, *e.With, err
	case i == -2:
		return e.Dyn[name], V{}, nil
	case i == -3:
		if mode != 1 {
			err = Throw(h, "ReferenceError", "%s is not defined", name)
		}
		return V{}, V{}, err
	}
	v = e.Slots[i].Deref()
	if v.Kind() == value.KindHole && mode != 2 {
		return V{}, V{}, unavailable(h, e, name)
	}
	return v, V{}, nil
}

// unavailable is the error for a variable of e that has no value yet.
func unavailable(h Host, e *value.Env, name string) error {
	if e.Info.Typed {
		return Throw(h, "ReferenceError", "Cannot access '%s' from debugger", strings.TrimPrefix(name, "."))
	}
	return throwName(h, name)
}

func assignLookup(ctx Ctx, h Host, env *value.Env, name string, v V, mode int32) error {
	e, i, err := find(ctx, h, env, name)
	if err != nil {
		return err
	}
	switch {
	case e == nil || i == -3:
		return StoreGlobal(ctx, h, name, v, mode == 1, &value.PropertyIC{})
	case i == -1:
		return SetNamed(ctx, h, *e.With, name, v, mode == 1)
	case i == -2:
		e.Dyn[name] = v
		return nil
	}
	if mode != 2 {
		if e.Slots[i].Kind() == value.KindHole {
			return unavailable(h, e, name)
		}
		if c := e.Info.Consts[i]; c == 1 {
			return throwConst(h)
		} else if c == 3 || c == 4 {
			return throwUsing(h, c == 4)
		} else if c == 2 {
			if mode == 1 {
				return throwConst(h)
			}
			return nil
		}
	}
	e.Slots[i] = v
	return nil
}

func deleteLookup(ctx Ctx, h Host, env *value.Env, name string) (bool, error) {
	e, i, err := find(ctx, h, env, name)
	if err != nil {
		return false, err
	}
	switch {
	case e == nil:
		if h.Cells()[name] != nil {
			return false, nil
		}
		return Delete(ctx, h, h.Global().Self(), name)
	case i == -1:
		return Delete(ctx, h, *e.With, name)
	case i == -2:
		delete(e.Dyn, name)
		return true, nil
	}
	return false, nil
}

// redeclared is the error of a script ba that declares name again. The script has not
// begun, so the error's stack has only what called it.
func redeclared(h Host, ba *BytecodeArray, name string) error {
	return &JSException{Val: h.MakeError(EarlyError, "Identifier '"+name+"' has already been declared"), Code: ba}
}

// EarlyError is, for Host.MakeError, a SyntaxError of a script that has not begun.
const EarlyError = "early SyntaxError"

// evalScope is where the vars of a sloppy direct eval go; nil for global. With an error it is
// the scope of a function that has stopped, which refuses them.
func evalScope(h Host, env *value.Env, names []string) (*value.Env, error) {
	typed := false
	for e := env; e != nil; e = e.Parent {
		if e.Info.Typed {
			typed = true
			continue
		}
		if typed {
			if yes, err := typedScope(h, e, names); err != nil {
				return e, err
			} else if yes {
				return e, nil
			}
			continue
		}
		for i, n := range e.Info.Names {
			if i < len(e.Info.Lex) && (e.Info.Lex[i] || e.Info.Params) {
				for _, m := range names {
					if m == n {
						return nil, redeclared(h, nil, n)
					}
				}
			}
		}
		if e.Info.Func {
			return e, nil
		}
	}
	return nil, nil
}

func declareVars(ctx Ctx, h Host, f *frame) error {
	ba := f.ba
	g := h.Global()
	cells := h.Cells()
	f.outer = f.env
	var annexB []string
	for _, n := range ba.AnnexB {
		if ba.IsEval {
			e, err := evalScope(h, f.env, []string{n})
			if err != nil {
				if e != nil {
					return err
				}
				continue
			}
			if e != nil {
				declareDyn(e, n)
				continue
			}
		}
		if cells[n] == nil {
			annexB = append(annexB, n)
		}
	}
	if ba.IsEval && len(ba.Vars) > 0 {
		e, err := evalScope(h, f.env, ba.Vars)
		if err != nil {
			return err
		}
		if e != nil {
			for _, n := range ba.Vars {
				declareDyn(e, n)
			}
			return nil
		}
	}
	for _, l := range ba.Lex {
		if x := cells[l.Name]; x != nil && !(x.Repl && ba.opts.Repl && x.Const == l.Const) {
			return redeclared(h, ba, l.Name)
		}
		if i := g.Shape.Lookup(l.Name); i >= 0 && g.Shape.Flags(i)&value.Configurable == 0 {
			return redeclared(h, ba, l.Name)
		}
	}
	for _, n := range ba.Vars {
		if cells[n] != nil {
			return redeclared(h, ba, n)
		}
	}
	for _, n := range ba.Funcs {
		if i := g.Shape.Lookup(n); i >= 0 && g.Shape.Flags(i)&value.Configurable == 0 &&
			g.Shape.Flags(i)&(value.Writable|value.Enumerable) != value.Writable|value.Enumerable || i < 0 && g.NoExt {
			return Throw(h, "TypeError", "Identifier '%s' has already been declared", n)
		}
	}
	for _, l := range ba.Lex {
		if x := cells[l.Name]; x != nil { // functions of the earlier script use the new one
			continue // and see its value until it is declared again
		}
		cells[l.Name] = &value.Cell{V: value.Hole(), Const: l.Const, Repl: ba.opts.Repl, Order: int32(len(cells))}
	}
	if len(ba.Lex) > 0 {
		g.Touch() // the new names hide global properties that code may have cached
	}
	fl := value.Writable | value.Enumerable
	if ba.IsEval {
		fl |= value.Configurable
	}
	for k, l := range [][]string{ba.Vars, annexB} {
		for _, n := range l {
			if g.Shape.Lookup(n) < 0 {
				if g.NoExt {
					if ba.IsEval || k == 0 {
						return Throw(h, "TypeError", "Cannot add property %s, object is not extensible", n)
					}
					continue
				}
				g.Define(n, V{}, fl)
			}
		}
	}
	return nil
}

// typedScope reports whether e is where the vars of code go that was typed while a function
// inside of e has stopped, and whether they can (DeclareEvalHelper).
func typedScope(h Host, e *value.Env, names []string) (bool, error) {
	module := e.Info.Kind == value.ModuleScope
	eval := e.Info.Kind == value.EvalScope
	if !module && !eval && e.Info.Kind != value.FunctionScope {
		return false, nil
	}
	for _, n := range names {
		i := indexName(e.Info.Names, n)
		if eval && i < 0 && e.Parent != nil && e.Parent.Info.Kind == value.FunctionScope && !e.Parent.Info.Func && indexName(e.Parent.Info.Names, n) >= 0 {
			return false, nil // a var of a strict eval, which has a scope of its own here
		}
		if _, dyn := e.Dyn[n]; module || i < 0 && !dyn && !e.Info.Func {
			return false, Throw(h, "EvalError", "Identifier '%s' cannot be declared with 'var' in current evaluation scope, consider trying 'let' instead", n)
		}
		if i >= 0 && (e.Info.Lex[i] || e.Info.Params) {
			return false, redeclared(h, nil, n)
		}
	}
	return true, nil
}

func declareDyn(e *value.Env, n string) {
	if _, ok := e.Dyn[n]; ok || indexName(e.Info.Names, n) >= 0 {
		return
	}
	if e.Dyn == nil {
		e.Dyn = map[string]V{}
	}
	e.Dyn[n] = V{}
}

// storeAnnexB gives the var of a function in a block its value, if the name
// could become one.
func storeAnnexB(ctx Ctx, h Host, f *frame, name string, v V) {
	if f.ba.IsEval {
		e, err := evalScope(h, f.outer, []string{name})
		if err != nil {
			return
		}
		if e != nil {
			if i := indexName(e.Info.Names, name); i >= 0 {
				e.Slots[i] = v
			} else if e.Dyn != nil {
				e.Dyn[name] = v
			}
			return
		}
	}
	if h.Cells()[name] == nil {
		_ = SetNamed(ctx, h, h.Global().Self(), name, v, false)
	}
}

func indexName(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

func declareFunc(ctx Ctx, h Host, f *frame, name string, v V) error {
	if f.ba.IsEval {
		e, err := evalScope(h, f.env, nil)
		if err != nil {
			return err
		}
		if e != nil {
			if i := indexName(e.Info.Names, name); i >= 0 {
				e.Slots[i] = v
			} else {
				e.Dyn[name] = v
			}
			return nil
		}
	}
	g := h.Global()
	fl := value.Writable | value.Enumerable
	if f.ba.IsEval {
		fl |= value.Configurable
	}
	if i := g.Shape.Lookup(name); i >= 0 && g.Shape.Flags(i)&value.Configurable == 0 {
		g.Slots[i] = v
		return nil
	}
	g.Define(name, v, fl)
	return nil
}

// --- Named properties with inline caches ---

const chainMisses = 16

// near reports whether p, or the end of the chain if it is nil, is so close
// to o in the prototype chain that a ChainIC can hold what is between them.
func near(o, p *value.Object) bool {
	for i := 0; i < len(value.ChainIC{}.Protos); i++ {
		if o = o.Proto; o == p {
			return true
		}
	}
	return p == nil && o.Proto == nil
}

// LoadNamed reads v.key.
func LoadNamed(ctx Ctx, h Host, v V, key string, ic *value.PropertyIC) (V, error) {
	var o, start *value.Object
	recv := uint32(0)
	switch v.Kind() {
	case value.KindObject:
		o = v.Obj()
	case value.KindFunction:
		o = v.Fn().Own(h.Shapes())
	case value.KindArray:
		if key == "length" {
			return value.NumberValue(float64(v.Arr().Len())), nil
		}
		if o = v.Arr().Props; o == nil {
			start = v.Arr().Proto
		}
	case value.KindString:
		if key == "length" {
			return value.Smi(int32(v.StrLen())), nil
		}
		start = h.StringProto()
	case value.KindUndefined, value.KindNull:
		return Get(ctx, h, v, key, v)
	default:
		start = protoOfPrim(h, v)
	}
	c := ic.Known()
	if o != nil {
		// A typed array has rules only for the names that are numbers.
		if o.Exotic && (key == "" || key[0] < 'a' || key[0] > 'z' || o.TypedArrayData() == nil) {
			return Get(ctx, h, v, key, v)
		}
		if v.Kind() == value.KindObject {
			if s := ic.Lookup(o.Shape.ID); s >= 0 {
				return o.Slots[s], nil
			}
		}
		recv, start = o.Shape.ID, o.Proto
	}
	if c.Recv == recv && c.Kind == v.Kind() && c.Match(start) {
		x := o
		if c.N > 0 {
			x = c.Protos[c.N-1]
		}
		if r := x.Slots[c.Slot]; r.Kind() != value.KindAccessor {
			return r, nil
		} else {
			return callGetter(ctx, h, r.Acc(), v)
		}
	}
	if o != nil {
		p, i, ok := o.Find(key)
		if ok {
			switch {
			case p == nil:
				return V{}, nil
			case p != o && (c.Misses >= chainMisses || !near(o, p)):
				if r := p.Slots[i]; r.Kind() != value.KindAccessor {
					return r, nil
				} else {
					return callGetter(ctx, h, r.Acc(), v)
				}
			}
		} else if i = o.Shape.Lookup(key); i >= 0 {
			p = o
		}
		if p == o {
			r := o.Slots[i]
			if r.Kind() != value.KindAccessor {
				if v.Kind() == value.KindObject {
					if !o.Shape.Dict() {
						ic.RecordLoad(o.Shape.ID, i)
					}
				} else {
					ic.Learn(value.ChainIC{Recv: recv, Kind: v.Kind(), Slot: int32(i), Misses: c.Misses})
				}
				return r, nil
			}
			ic.Learn(value.ChainIC{Recv: recv, Kind: v.Kind(), Slot: int32(i), Misses: c.Misses})
			return callGetter(ctx, h, r.Acc(), v)
		}
	}
	n := value.ChainIC{Recv: recv, Kind: v.Kind(), Misses: c.Misses}
	// Array.prototype and String.prototype are exotic only for the names that
	// arrays and strings have themselves.
	named := key != "length"
	if named {
		_, index := value.ParseIndex(key)
		named = !index
	}
	for p := start; p != nil && (!p.Exotic || named && (p.ArrOwner != nil || p == h.StringProto())); p = p.Proto {
		if int(n.N) < len(n.Protos) {
			n.Protos[n.N], n.Shapes[n.N] = p, p.Shape.ID
		}
		n.N++
		i := p.Shape.Lookup(key)
		if i < 0 {
			continue
		}
		if int(n.N) <= len(n.Protos) && n.Misses < chainMisses {
			n.Slot = int32(i)
			n.Misses++
			ic.Learn(n)
		}
		if r := p.Slots[i]; r.Kind() != value.KindAccessor {
			return r, nil
		} else {
			return callGetter(ctx, h, r.Acc(), v)
		}
	}
	return Get(ctx, h, v, key, v)
}

// GetterOf returns the getter that v.key calls, as LoadNamed finds it with ic, or
// undefined.
func GetterOf(v *V, key string, ic *value.PropertyIC) V {
	if v.Kind() != value.KindObject {
		return V{}
	}
	o := v.Obj()
	if o.Exotic {
		return V{}
	}
	if c := ic.Known(); c.Recv == o.Shape.ID && c.Kind == value.KindObject && c.N > 0 && c.Match(o.Proto) {
		if r := c.Protos[c.N-1].Slots[c.Slot]; r.Kind() == value.KindAccessor {
			return r.Acc().Get
		}
		return V{}
	}
	if p, i, ok := o.Find(key); ok && p != nil && p.Slots[i].Kind() == value.KindAccessor {
		return p.Slots[i].Acc().Get
	}
	return V{}
}

// StoreNamed writes v.key = x.
func StoreNamed(ctx Ctx, h Host, v V, key string, x V, strict bool, ic *value.PropertyIC) error {
	if v.Kind() != value.KindObject || v.Obj().Exotic {
		return SetNamed(ctx, h, v, key, x, strict)
	}
	o := v.Obj()
	if s := ic.Lookup(o.Shape.ID); s >= 0 {
		o.Slots[s] = x
		return nil
	}
	c := ic.Known()
	if c.Next != nil && c.Recv == o.Shape.ID && !o.NoExt && c.Match(o.Proto) {
		o.Moved()
		o.Shape = c.Next
		o.Slots = append(o.Slots, x)
		return nil
	}
	holder, i, ok := o.Find(key)
	if ok && holder != o {
		switch {
		case holder != nil:
			a := holder.Slots[i]
			if a.Kind() != value.KindAccessor || a.Acc().Set.Kind() == value.KindUndefined {
				return SetNamed(ctx, h, v, key, x, strict)
			}
			_, err := h.Call(ctx, a.Acc().Set, v, []V{x})
			return err
		case !o.NoExt && (c.Misses >= chainMisses || !near(o, nil)):
			o.Set(key, x)
			return nil
		}
		i = -1
	} else if !ok {
		i = o.Shape.Lookup(key)
	}
	if i >= 0 {
		if o.Shape.Flags(i)&(value.Writable|value.AccessorProp) == value.Writable {
			if !o.Shape.Dict() {
				ic.RecordLoad(o.Shape.ID, i)
			}
			o.Slots[i] = x
			return nil
		}
		return SetNamed(ctx, h, v, key, x, strict)
	}
	n := value.ChainIC{Recv: o.Shape.ID, Kind: v.Kind(), Misses: c.Misses}
	p := o.Proto
	for ; p != nil && int(n.N) < len(n.Protos) && !p.Exotic && p.Shape.Lookup(key) < 0; p = p.Proto {
		n.Protos[n.N], n.Shapes[n.N] = p, p.Shape.ID
		n.N++
	}
	if p != nil || o.NoExt {
		return SetNamed(ctx, h, v, key, x, strict)
	}
	o.Set(key, x)
	if !o.Shape.Dict() && n.Misses < chainMisses {
		n.Next = o.Shape
		n.Misses++
		ic.Learn(n)
	}
	return nil
}

// DefineNamed adds a property to an object literal under construction.
func DefineNamed(o *value.Object, key string, x V, ic *value.PropertyIC) {
	c := ic.Known()
	if c.Next != nil && c.Recv == o.Shape.ID {
		o.Shape = c.Next
		o.Slots = append(o.Slots, x)
		return
	}
	from := o.Shape.ID
	n := len(o.Slots)
	o.Define(key, x, value.DefaultFlags)
	if !o.Shape.Dict() && len(o.Slots) == n+1 {
		ic.Learn(value.ChainIC{Recv: from, Kind: value.KindObject, Next: o.Shape})
	}
}

func deleteProp(ctx Ctx, h Host, v V, key string, strict bool) (V, error) {
	if v.IsNullish() {
		return V{}, Throw(h, "TypeError", "Cannot convert undefined or null to object")
	}
	o, _ := ToObj(h, v)
	ok, err := Delete(ctx, h, o, key)
	if err == nil && !ok && strict {
		if o.Kind() == value.KindObject && o.Obj().ProxyData() != nil {
			return V{}, Throw(h, "TypeError", "'deleteProperty' on proxy: trap returned falsish for property '%s'", KeyName(h, key))
		}
		if i, is := value.ParseIndex(key); is && o.Kind() == value.KindObject && o.Obj().Exotic {
			if l := legacyOf(o.Obj()); l != nil {
				return V{}, Throw(h, "TypeError", "Failed to delete an indexed property [%d] from '%s': Index property deleter is not supported.", i, l.Iface)
			}
		}
		d := Describe(o)
		if o.Kind() == value.KindArray {
			d = "[object Array]"
		}
		err = Throw(h, "TypeError", "Cannot delete property '%s' of %s", KeyName(h, key), d)
	}
	return value.FromBool(ok), err
}

func deleteKeyed(ctx Ctx, h Host, v, key V, strict bool) (V, error) {
	if v.IsNullish() {
		return V{}, Throw(h, "TypeError", "Cannot convert undefined or null to object")
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return V{}, err
	}
	return deleteProp(ctx, h, v, k, strict)
}

// --- Functions and classes ---

func funcKeyName(h Host, key V, prefix string) string {
	n := ""
	if key.Kind() == value.KindSymbol {
		if s := key.Sym(); !s.NoDesc {
			n = s.Desc
			if !value.IsPrivateKey(s.Key) {
				n = "[" + n + "]"
			}
		}
	} else {
		n = key.ToString()
	}
	return prefix + n
}

func rename(h Host, f *value.Function, name string) {
	f.Name = name
	if f.Props != nil {
		if d := f.Props.GetOwnDescriptor("name"); d == nil || d.Value.Kind() == value.KindString && !f.IsClass {
			f.Props.Define("name", value.FromString(name), value.Configurable)
		}
	}
}

func setFuncName(h Host, fn, key V, kind int32) {
	if fn.Kind() == value.KindFunction {
		if d := fn.Fn().Props; fn.Fn().IsClass && d != nil {
			// A static member called name wins.
			if x := d.GetOwnDescriptor("name"); x != nil && (x.IsAccessor() || x.Value.Kind() != value.KindString || x.Value.Str() != "") {
				return
			}
			fn.Fn().Name = funcKeyName(h, key, "")
			d.Define("name", value.FromString(fn.Fn().Name), value.Configurable)
			return
		}
		rename(h, fn.Fn(), funcKeyName(h, key, [...]string{"", "get ", "set "}[kind]))
	}
}

func defineMethod(ctx Ctx, h Host, target, key, fn V, flags int32) error {
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return err
	}
	kind := flags & 3
	setFuncName(h, fn, key, kind)
	o := target.Object(h.Shapes())
	fn.Fn().HomeObj = o
	d := Desc{HasEnumerable: true, Enumerable: flags&MethodEnum != 0, HasConfigurable: true, Configurable: true}
	switch kind {
	case MethodGet:
		d.HasGet, d.Get = true, fn
	case MethodSet:
		d.HasSet, d.Set = true, fn
	default:
		d.HasValue, d.Value, d.HasWritable, d.Writable = true, fn, true, true
	}
	ok, err := DefineOwn(ctx, h, target, k, d)
	if err == nil && !ok {
		err = Throw(h, "TypeError", "Cannot redefine property: %s", KeyName(h, k))
	}
	return err
}

func (f *frame) createClass(ctx Ctx, h Host, fn *value.Function, super V) (ctor, proto V, err error) {
	t := h.Shapes()
	parent, protoParent := t.FuncProto, h.ObjectProto()
	switch {
	case super.Kind() == value.KindHole:
	case super.Kind() == value.KindNull:
		protoParent = nil
	case !super.IsConstructor():
		text := f.ba.Text(f.info.PC)
		if text == "" {
			text = Describe(super)
		}
		return V{}, V{}, Throw(h, "TypeError", "Class extends value %s is not a constructor or null", Describe(super))
	default:
		p, err := GetV(ctx, h, super, "prototype")
		if err != nil {
			return V{}, V{}, err
		}
		if !p.IsObject() && p.Kind() != value.KindNull {
			return V{}, V{}, Throw(h, "TypeError", "Class extends value does not have valid prototype property %s", p.ToString())
		}
		parent, protoParent = super.Object(t), p.Object(t)
	}
	own := fn.Own(t)
	own.Proto = parent
	po, _ := own.Get("prototype")
	po.Obj().Proto = protoParent
	fn.HomeObj = po.Obj()
	return value.FromFunc(fn), po, nil
}

// superConstruct calls parent for super() in self.
func superConstruct(ctx Ctx, h Host, parent V, self *value.Function, args []V, newTarget V) (V, error) {
	if !parent.IsConstructor() {
		name := "anonymous class"
		if self.Name != "" {
			name = self.Name
		}
		// A class that extends null has the function that all functions are of.
		p := "null"
		if none := parent.Kind() == value.KindNull || parent.Kind() == value.KindFunction && parent.Fn() == h.Shapes().Intrinsics.FuncProto.FnOwner; !none {
			p = Describe(parent)
		}
		return V{}, Throw(h, "TypeError", "Super constructor %s of %s is not a constructor", p, name)
	}
	return h.Construct(ctx, parent, args, newTarget)
}

// InitFields defines the fields and private methods of class fn on this.
func InitFields(ctx Ctx, h Host, fn *value.Function, this V) error {
	if fn.Fields == nil {
		return nil
	}
	_, err := h.Call(ctx, value.FromFunc(fn.Fields), this, nil)
	return err
}

func getSuper(ctx Ctx, h Host, home, key, this V) (V, error) {
	p, err := GetProto(ctx, h, home)
	if err != nil {
		return V{}, err
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return V{}, err
	}
	return Get(ctx, h, p, k, this)
}

func setSuper(ctx Ctx, h Host, home, key, v, this V, strict bool) error {
	p, err := GetProto(ctx, h, home)
	if err != nil {
		return err
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return err
	}
	ok, err := Set(ctx, h, p, k, v, this)
	if err != nil || ok || !strict {
		return err
	}
	// A failed super assignment names the home object's prototype, except
	// when the receiver already has an accessor that cannot be replaced.
	if this.IsObject() {
		d, err := GetOwn(ctx, h, this, k)
		if err != nil {
			return err
		}
		if d != nil && d.IsAccessor() {
			return Throw(h, "TypeError", "Cannot redefine property: %s", KeyName(h, k))
		}
		if d != nil && !d.Writable {
			return Throw(h, "TypeError", "Cannot assign to read only property '%s' of object '%s'", KeyName(h, k), Describe(p))
		}
	}
	return setError(ctx, h, p, k)
}

// loosePrivate is what the loose name stands for in v (FindPrivateMembersFromReceiver).
func loosePrivate(h Host, v V, name *value.Symbol) (*value.Symbol, V, error) {
	if !v.IsObject() {
		return nil, V{}, Throw(h, "TypeError", "Cannot access private name %s from %s", name.Desc, v.ToString())
	}
	s, err := privateOf(h, v, name)
	if err != nil {
		return nil, V{}, err
	}
	o := v.Object(h.Shapes())
	i := o.Shape.Lookup(s.Key)
	if i < 0 {
		return nil, V{}, Throw(h, "Error", "Cannot read private member %s from an object whose class did not declare it", name.Desc)
	}
	return s, o.Slots[i], nil
}

// countLoose sets the private member of v to x and is what ++ then gives in V8: for an
// accessor what the setter returned.
func countLoose(ctx Ctx, h Host, v V, name *value.Symbol, x V) (V, error) {
	if _, a, err := loosePrivate(h, v, name); err == nil && a.Kind() == value.KindAccessor && a.Acc().Set.Kind() != value.KindUndefined {
		return h.Call(ctx, a.Acc().Set, v, []V{x})
	}
	return x, setPrivate(ctx, h, v, name, x)
}

// privateOf is name, or, if it is loose, the one that v has a member for.
func privateOf(h Host, v V, name *value.Symbol) (*value.Symbol, error) {
	if !name.Loose {
		return name, nil
	}
	found := name
	if o := v.Object(h.Shapes()); o != nil {
		for _, k := range o.Shape.AllKeys() {
			if n, ok := value.PrivateName(k); !ok || n != name.Desc {
				continue
			}
			if found != name {
				return nil, Throw(h, "Error", "Operation is ambiguous because there are more than one private name'%s' on the object", name.Desc)
			}
			found = &value.Symbol{Desc: name.Desc, Key: k}
		}
	}
	return found, nil
}

func getPrivate(ctx Ctx, h Host, v V, name *value.Symbol) (V, error) {
	if name.Loose {
		if err := h.CheckRealmAccess(v); err != nil {
			return V{}, err
		}
		s, x, err := loosePrivate(h, v, name)
		if err == nil && x.Kind() == value.KindAccessor && x.Acc().Get.Kind() == value.KindUndefined {
			err = Throw(h, "Error", "'%s' was defined without a getter", name.Desc)
		}
		if err != nil {
			return V{}, err
		}
		name = s
	}
	if v.IsNullish() {
		what := name.Desc
		if class, ok := strings.CutPrefix(name.Brand, "an instance of class "); ok {
			what = class // V8 looks for the mark of the class
		}
		return V{}, Throw(h, "TypeError", "Cannot read properties of %s (reading '%s')", v.ToString(), what)
	}
	if err := h.CheckRealmAccess(v); err != nil {
		return V{}, err
	}
	if o := v.Object(h.Shapes()); o != nil {
		if i := o.Shape.Lookup(name.Key); i >= 0 {
			x := o.Slots[i]
			if x.Kind() == value.KindAccessor {
				if x.Acc().Get.Kind() == value.KindUndefined {
					return V{}, Throw(h, "TypeError", "'%s' was defined without a getter", name.Desc)
				}
				return callGetter(ctx, h, x.Acc(), v)
			}
			return x, nil
		}
	}
	if name.Brand != "" {
		return V{}, Throw(h, "TypeError", "Receiver must be %s", name.Brand)
	}
	return V{}, Throw(h, "TypeError", "Cannot read private member %s from an object whose class did not declare it", name.Desc)
}

func setPrivate(ctx Ctx, h Host, v V, name *value.Symbol, x V) error {
	if name.Loose {
		if err := h.CheckRealmAccess(v); err != nil {
			return err
		}
		s, x, err := loosePrivate(h, v, name)
		switch {
		case err != nil:
		case x.Kind() == value.KindAccessor && x.Acc().Set.Kind() == value.KindUndefined:
			err = Throw(h, "Error", "'%s' was defined without a setter", name.Desc)
		case x.Kind() != value.KindAccessor && v.Object(h.Shapes()).Shape.Flags(v.Object(h.Shapes()).Shape.Lookup(s.Key))&value.Writable == 0:
			err = Throw(h, "Error", "Private method '%s' is not writable", name.Desc)
		}
		if err != nil {
			return err
		}
		name = s
	}
	if v.IsNullish() {
		return Throw(h, "TypeError", "Cannot set properties of %s (setting '%s')", v.ToString(), name.Desc)
	}
	if err := h.CheckRealmAccess(v); err != nil {
		return err
	}
	if o := v.Object(h.Shapes()); o != nil {
		if i := o.Shape.Lookup(name.Key); i >= 0 {
			if a := o.Slots[i]; a.Kind() == value.KindAccessor {
				if a.Acc().Set.Kind() == value.KindUndefined {
					return Throw(h, "TypeError", "'%s' was defined without a setter", name.Desc)
				}
				_, err := h.Call(ctx, a.Acc().Set, v, []V{x})
				return err
			}
			if o.Shape.Flags(i)&value.Writable == 0 {
				return Throw(h, "TypeError", "Private method '%s' is not writable", name.Desc)
			}
			o.Slots[i] = x
			return nil
		}
	}
	if name.Brand != "" {
		return Throw(h, "TypeError", "Receiver must be %s", name.Brand)
	}
	return Throw(h, "TypeError", "Cannot write private member %s to an object whose class did not declare it", name.Desc)
}

func defineField(ctx Ctx, h Host, this, key, v V, private bool) error {
	if private {
		if err := h.CheckRealmAccess(this); err != nil {
			return err
		}
		o := this.Object(h.Shapes())
		if h.PrivateOnNonExtensible() {
			if ok, err := IsExtensible(ctx, h, this); err != nil {
				return err
			} else if !ok {
				return Throw(h, "TypeError", "Cannot define property %s, object is not extensible", key.Sym().Desc)
			}
		}
		if o.HasOwn(key.Sym().Key) {
			return Throw(h, "TypeError", "Cannot initialize %s twice on the same object", key.Sym().Desc)
		}
		o.Define(key.Sym().Key, v, value.Writable)
		return nil
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return err
	}
	ok, err := DefineOwn(ctx, h, this, k, *data(v, value.DefaultFlags))
	if err == nil && !ok {
		err = Throw(h, "TypeError", "Cannot redefine property: %s", KeyName(h, k))
		if d, _ := GetOwn(ctx, h, this, k); d == nil {
			err = Throw(h, "TypeError", "Cannot define property %s, object is not extensible", KeyName(h, k))
		}
	}
	return err
}

func definePrivateMethod(ctx Ctx, h Host, home *value.Object, this V, name *value.Symbol, fn V, kind int32) error {
	if err := h.CheckRealmAccess(this); err != nil {
		return err
	}
	o := this.Object(h.Shapes())
	fn.Fn().HomeObj = home
	if err := checkPrivateExtensible(ctx, h, this, name, true); err != nil {
		return err
	}
	i := o.Shape.Lookup(name.Key)
	if kind == MethodPlain {
		if i >= 0 {
			return Throw(h, "TypeError", "Cannot initialize private methods of class %s twice on the same object", privateClassName(name))
		}
		o.Define(name.Key, fn, 0)
		return nil
	}
	a := &value.Accessor{}
	if i >= 0 && o.Slots[i].Kind() == value.KindAccessor {
		old := o.Slots[i].Acc()
		a.Get, a.Set = old.Get, old.Set
	}
	p := &a.Get
	if kind == MethodSet {
		p = &a.Set
	}
	if p.Kind() != value.KindUndefined {
		return Throw(h, "TypeError", "Cannot initialize private methods of class %s twice on the same object", privateClassName(name))
	}
	*p = fn
	o.Define(name.Key, value.FromAccessor(a), value.AccessorProp)
	return nil
}

func privateClassName(name *value.Symbol) string {
	if i := strings.LastIndex(name.Brand, "class "); i >= 0 {
		return name.Brand[i+6:]
	}
	return "anonymous"
}

func checkPrivateExtensible(ctx Ctx, h Host, this V, name *value.Symbol, method bool) error {
	if !h.PrivateOnNonExtensible() {
		return nil
	}
	ok, err := IsExtensible(ctx, h, this)
	if err != nil {
		return err
	}
	if !ok {
		if method {
			return Throw(h, "TypeError", "Cannot add private methods of class %s, object is not extensible", privateClassName(name))
		}
		return Throw(h, "TypeError", "Cannot define property %s, object is not extensible", name.Desc)
	}
	return nil
}

func autoAccessor(ctx Ctx, h Host, target, key V, slot *value.Symbol) error {
	native := func(prefix string, n int, f value.NativeFunc) V {
		return value.FromFunc(&value.Function{Name: funcKeyName(h, key, prefix), NParams: n, Native: f, Realm: h.Shapes().Realm()})
	}
	d := Desc{HasGet: true, HasSet: true, HasEnumerable: true, HasConfigurable: true, Configurable: true}
	d.Get = native("get ", 0, func(ctx Ctx, this V, _ []V) (V, error) { return getPrivate(ctx, h, this, slot) })
	d.Set = native("set ", 1, func(ctx Ctx, this V, a []V) (V, error) {
		var x V
		if len(a) > 0 {
			x = a[0]
		}
		return V{}, setPrivate(ctx, h, this, slot, x)
	})
	if key.Kind() == value.KindSymbol && value.IsPrivateKey(key.Sym().Key) {
		if err := checkPrivateExtensible(ctx, h, target, key.Sym(), false); err != nil {
			return err
		}
		if target.Object(h.Shapes()).HasOwn(key.Sym().Key) {
			return Throw(h, "TypeError", "Cannot initialize %s twice on the same object", key.Sym().Desc)
		}
		target.Object(h.Shapes()).DefineProperty(key.Sym().Key, d)
		return nil
	}
	k, err := ToKey(ctx, h, key)
	if err != nil {
		return err
	}
	_, err = DefineOwn(ctx, h, target, k, d)
	return err
}

func bigSmall(n int32) *big.Int { return big.NewInt(int64(n)) }
