package ignition

import (
	"context"
	"fmt"
	"math"
	"math/big"

	"godeep/pkg/web/v8/value"
)

// Host provides runtime hooks from the Isolate (globals, shapes, prototypes,
// error construction, call/construct dispatch, regex/promise/symbol hooks, and OSR tier-up).
type Host interface {
	Shapes() *value.ShapeTree
	Global() *value.Object
	ArrayProto() *value.Object
	ObjectProto() *value.Object
	StringProto() *value.Object
	NumberProto() *value.Object
	BoolProto() *value.Object
	BigIntProto() *value.Object
	FuncProto() *value.Object
	MakeError(name, msg string) value.Value
	Call(ctx context.Context, callee, this value.Value, args []value.Value) (value.Value, error)
	Construct(ctx context.Context, callee value.Value, args []value.Value, newTarget value.Value) (value.Value, error)
	NewRegExp(pattern, flags string) (value.Value, error)
	WellKnownSymbol(name string) *value.Symbol
	NewResolvedPromise(v value.Value) value.Value
	NewRejectedPromise(v value.Value) value.Value
	NewPendingPromise() (value.Value, func(value.Value), func(value.Value))
	AttachPromiseHandlers(p value.Value, onFulfilled, onRejected value.NativeFunc)
	DrainMicrotasks(ctx context.Context) error
	EvalInScope(ctx context.Context, src string, this value.Value, env *value.Env) (value.Value, error)
	// OnLoopBackEdge is called on JumpLoop back-edges so the Isolate can trigger
	// OSR (On-Stack Replacement) into Sparkplug/Maglev/Turboshaft.
	OnLoopBackEdge(ctx context.Context, fn *value.Function, this value.Value, pc int, regs []value.Value, acc value.Value) (res value.Value, replaced bool, err error)
}

// FrameState holds an Ignition register frame for deoptimization resumption
// from Maglev or Turboshaft back into Ignition at an exact bytecode PC.
type FrameState struct {
	PC           int
	Acc          value.Value
	Regs         []value.Value
	Args         []value.Value
	NewTarget    value.Value
	Env          *value.Env
	Handlers     []tryHandler
	PendingStack []pendingCompletion
	ThrowErr     error
}

type asyncSuspend struct {
	awaited value.Value
	state   FrameState
}

func (a *asyncSuspend) Error() string { return "async suspend" }

// JSException wraps a thrown JavaScript value.
type JSException struct {
	Val value.Value
}

func (e *JSException) Error() string {
	if e.Val.Kind == value.KindObject && e.Val.Obj != nil && e.Val.Obj.IsError {
		if sv, ok := e.Val.Obj.Get("stack"); ok && sv.Kind == value.KindString && sv.Str != "" {
			return "Uncaught " + sv.Str
		}
	}
	return "Uncaught " + e.Val.ToString()
}

type tryHandler struct {
	catchPC   int // -1 if no catch
	catchReg  int32
	finallyPC int // -1 if no finally
	env       *value.Env
}

type pendingKind uint8

const (
	pendingNone pendingKind = iota
	pendingReturn
	pendingThrow
)

type pendingCompletion struct {
	kind pendingKind
	val  value.Value
	err  error
}

// Run executes fn from bytecode PC 0 in Ignition, collecting type & IC feedback.
func Run(ctx context.Context, host Host, fn *value.Function, this value.Value, args []value.Value) (value.Value, error) {
	return RunWithTarget(ctx, host, fn, this, args, value.Undefined())
}

// RunWithTarget executes fn from bytecode PC 0 in Ignition with an explicit new.target.
func RunWithTarget(ctx context.Context, host Host, fn *value.Function, this value.Value, args []value.Value, newTarget value.Value) (value.Value, error) {
	ba := fn.Bytecode.(*BytecodeArray)
	regs := make([]value.Value, ba.NumRegs)
	if ba.RestParam && len(ba.Params) > 0 {
		fixed := len(ba.Params) - 1
		for i := 0; i < fixed && i < len(args); i++ {
			regs[i] = args[i]
		}
		var restElems []value.Value
		if len(args) > fixed {
			restElems = make([]value.Value, len(args)-fixed)
			copy(restElems, args[fixed:])
		}
		regs[fixed] = value.FromArray(value.NewArray(restElems, host.ArrayProto()))
	} else {
		for i := 0; i < len(ba.Params) && i < len(args); i++ {
			regs[i] = args[i]
		}
	}
	if ba.IsAsync && ba.IsGenerator {
		return makeAsyncGeneratorIterator(host, fn, this, FrameState{PC: 0, Regs: regs, Args: args, NewTarget: newTarget}), nil
	}
	if ba.IsAsync {
		outP, resolve, reject := host.NewPendingPromise()
		var step func(ctx context.Context, fs FrameState)
		step = func(ctx context.Context, fs FrameState) {
			res, err := RunFromFrame(ctx, host, fn, this, fs)
			if susp, ok := err.(*asyncSuspend); ok {
				host.AttachPromiseHandlers(susp.awaited,
					func(rctx context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
						st := susp.state
						if len(rargs) > 0 {
							st.Acc = rargs[0]
						} else {
							st.Acc = value.Undefined()
						}
						step(rctx, st)
						return value.Undefined(), nil
					},
					func(rctx context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
						st := susp.state
						var reason value.Value
						if len(rargs) > 0 {
							reason = rargs[0]
						}
						st.ThrowErr = &JSException{Val: reason}
						step(rctx, st)
						return value.Undefined(), nil
					},
				)
				return
			}
			if err != nil {
				reject(errorToJSValue(host, err))
				return
			}
			resolve(res)
		}
		step(ctx, FrameState{PC: 0, Regs: regs, Args: args, NewTarget: newTarget})
		return outP, nil
	}
	return RunFromFrame(ctx, host, fn, this, FrameState{PC: 0, Regs: regs, Args: args, NewTarget: newTarget})
}

// RunFromFrame executes (or resumes after deoptimization) fn in Ignition at
// the exact PC, accumulator, and register state in frame.
func RunFromFrame(ctx context.Context, host Host, fn *value.Function, this value.Value, frame FrameState) (value.Value, error) {
	ba := fn.Bytecode.(*BytecodeArray)
	fb := fn.Feedback
	code := ba.Code
	consts := ba.Constants
	names := ba.Names
	regs := frame.Regs
	if len(regs) < ba.NumRegs {
		grown := make([]value.Value, ba.NumRegs)
		copy(grown, regs)
		regs = grown
	}
	acc := frame.Acc
	pc := frame.PC
	env := fn.ClosureEnv
	if frame.Env != nil {
		env = frame.Env
	}
	handlers := frame.Handlers
	pendingStack := frame.PendingStack
	var yieldBuf []value.Value
	backEdges := 0

	handleErr := func(err error) (int, bool) {
		for len(handlers) > 0 {
			h := handlers[len(handlers)-1]
			handlers = handlers[:len(handlers)-1]
			env = h.env
			if h.catchPC >= 0 {
				// If there is also a finally block, keep a finally-only handler active while catch runs.
				if h.finallyPC >= 0 {
					handlers = append(handlers, tryHandler{
						catchPC:   -1,
						catchReg:  -1,
						finallyPC: h.finallyPC,
						env:       h.env,
					})
				}
				thrown := errorToJSValue(host, err)
				acc = thrown
				if h.catchReg >= 0 && int(h.catchReg) < len(regs) {
					regs[h.catchReg] = thrown
				}
				return h.catchPC, true
			}
			if h.finallyPC >= 0 {
				pendingStack = append(pendingStack, pendingCompletion{kind: pendingThrow, err: err})
				return h.finallyPC, true
			}
		}
		return 0, false
	}

	if frame.ThrowErr != nil {
		if nextPC, handled := handleErr(frame.ThrowErr); handled {
			pc = nextPC
		} else {
			return value.Undefined(), frame.ThrowErr
		}
	}

	for pc < len(code) {
		ins := code[pc]
		pc++

		switch ins.Op {
		case OpNop:

		case OpLdaZero:
			acc = value.Smi(0)
		case OpLdaSmi:
			acc = value.Smi(ins.A)
		case OpLdaConstant:
			acc = consts[ins.A]
		case OpLdaUndefined:
			acc = value.Undefined()
		case OpLdaNull:
			acc = value.Null()
		case OpLdaTrue:
			acc = value.FromBool(true)
		case OpLdaFalse:
			acc = value.FromBool(false)
		case OpLdaThis:
			if fn.IsArrow {
				acc = fn.LexicalThis
			} else {
				acc = this
			}
		case OpLdaArguments:
			cp := make([]value.Value, len(frame.Args))
			copy(cp, frame.Args)
			acc = value.FromArray(value.NewArray(cp, host.ArrayProto()))
		case OpLdaNewTarget:
			acc = frame.NewTarget
		case OpLdar:
			acc = regs[ins.A]
		case OpStar:
			regs[ins.A] = acc
		case OpMov:
			regs[ins.B] = regs[ins.A]

		case OpPushEnv:
			env = value.NewEnv(env)
		case OpPushWith:
			var wobj *value.Object
			if acc.Kind == value.KindObject {
				wobj = acc.Obj
			}
			env = &value.Env{Parent: env, WithObj: wobj}
		case OpPopEnv:
			if env != nil {
				env = env.Parent
			}
		case OpDefClosureVar:
			if env == nil {
				env = value.NewEnv(nil)
			}
			env.Define(names[ins.A], acc)
		case OpLdaClosureVar:
			name := names[ins.A]
			if env != nil {
				if v, ok := env.Get(name); ok {
					acc = v
					break
				}
			}
			v, _ := host.Global().Get(name)
			acc = v
		case OpStaClosureVar:
			name := names[ins.A]
			if env != nil && env.Has(name) {
				env.Set(name, acc)
			} else if env != nil {
				env.Define(name, acc)
			} else {
				host.Global().Set(name, acc)
			}

		case OpLdaGlobal:
			name := names[ins.A]
			resolved := false
			for cur := env; cur != nil; cur = cur.Parent {
				if cur.WithObj != nil {
					has := false
					var herr error
					if cur.WithObj.ProxyData != nil {
						has, herr = proxyHas(ctx, host, cur.WithObj.ProxyData, value.FromString(name))
					} else {
						_, d := cur.WithObj.LookupDescriptor(name)
						has = d != nil
					}
					if herr != nil {
						if nextPC, handled := handleErr(herr); handled {
							pc = nextPC
							resolved = true
							break
						}
						return value.Undefined(), herr
					}
					if has {
						v, err := getNamedProperty(ctx, host, value.FromObject(cur.WithObj), name, nil, -1)
						if err != nil {
							if nextPC, handled := handleErr(err); handled {
								pc = nextPC
								resolved = true
								break
							}
							return value.Undefined(), err
						}
						acc = v
						resolved = true
						break
					}
				} else if cur.Slots != nil {
					if v, ok := cur.Slots[name]; ok {
						acc = v
						resolved = true
						break
					}
				}
			}
			if resolved {
				break
			}
			v, err := getNamedProperty(ctx, host, value.FromObject(host.Global()), name, nil, -1)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = v
		case OpStaGlobal:
			name := names[ins.A]
			stored := false
			for cur := env; cur != nil; cur = cur.Parent {
				if cur.WithObj != nil {
					has := false
					var herr error
					if cur.WithObj.ProxyData != nil {
						has, herr = proxyHas(ctx, host, cur.WithObj.ProxyData, value.FromString(name))
					} else {
						_, d := cur.WithObj.LookupDescriptor(name)
						has = d != nil
					}
					if herr != nil {
						if nextPC, handled := handleErr(herr); handled {
							pc = nextPC
							stored = true
							break
						}
						return value.Undefined(), herr
					}
					if has {
						if err := setNamedProperty(ctx, host, value.FromObject(cur.WithObj), name, acc, nil, -1); err != nil {
							if nextPC, handled := handleErr(err); handled {
								pc = nextPC
								stored = true
								break
							}
							return value.Undefined(), err
						}
						stored = true
						break
					}
				} else if cur.Slots != nil {
					if _, ok := cur.Slots[name]; ok {
						cur.Slots[name] = acc
						stored = true
						break
					}
				}
			}
			if stored {
				break
			}
			if err := setNamedProperty(ctx, host, value.FromObject(host.Global()), name, acc, nil, -1); err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}

		case OpAdd:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) && lhs.Kind != value.KindString && acc.Kind != value.KindString {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt && acc.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).Add(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Add(lhs, acc)
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpSub:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).Sub(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Sub(lhs, acc)
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpMul:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).Mul(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Mul(lhs, acc)
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpDiv:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				d := bigOrZero(acc.Big)
				if d.Sign() == 0 {
					err := bigHostErr(host, "RangeError", "Division by zero")
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				res = value.FromBigInt(new(big.Int).Quo(bigOrZero(lhs.Big), d))
			} else {
				res = value.Div(lhs, acc)
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpMod:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				d := bigOrZero(acc.Big)
				if d.Sign() == 0 {
					err := bigHostErr(host, "RangeError", "Division by zero")
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				res = value.FromBigInt(new(big.Int).Rem(bigOrZero(lhs.Big), d))
			} else {
				res = value.Mod(lhs, acc)
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpPow:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				exp := bigOrZero(acc.Big)
				if exp.Sign() < 0 {
					err := bigHostErr(host, "RangeError", "Exponent must be positive")
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				res = value.FromBigInt(new(big.Int).Exp(bigOrZero(lhs.Big), exp, nil))
			} else {
				res = value.FromNumber(math.Pow(lhs.ToNumber(), acc.ToNumber()))
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseAnd:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).And(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Smi(lhs.ToInt32() & acc.ToInt32())
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseOr:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).Or(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Smi(lhs.ToInt32() | acc.ToInt32())
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseXor:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				res = value.FromBigInt(new(big.Int).Xor(bigOrZero(lhs.Big), bigOrZero(acc.Big)))
			} else {
				res = value.Smi(lhs.ToInt32() ^ acc.ToInt32())
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftLeft:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				sh := bigOrZero(acc.Big).Int64()
				if sh >= 0 {
					res = value.FromBigInt(new(big.Int).Lsh(bigOrZero(lhs.Big), uint(sh)))
				} else {
					res = value.FromBigInt(new(big.Int).Rsh(bigOrZero(lhs.Big), uint(-sh)))
				}
			} else {
				res = value.Smi(lhs.ToInt32() << (acc.ToUint32() & 31))
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftRight:
			lhs := regs[ins.A]
			if (lhs.Kind == value.KindBigInt) != (acc.Kind == value.KindBigInt) {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var res value.Value
			if lhs.Kind == value.KindBigInt {
				sh := bigOrZero(acc.Big).Int64()
				if sh >= 0 {
					res = value.FromBigInt(new(big.Int).Rsh(bigOrZero(lhs.Big), uint(sh)))
				} else {
					res = value.FromBigInt(new(big.Int).Lsh(bigOrZero(lhs.Big), uint(-sh)))
				}
			} else {
				res = value.Smi(lhs.ToInt32() >> (acc.ToUint32() & 31))
			}
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftRightLogical:
			lhs := regs[ins.A]
			if lhs.Kind == value.KindBigInt || acc.Kind == value.KindBigInt {
				err := bigHostErr(host, "TypeError", "BigInts have no unsigned right shift, use >> instead")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			res := value.FromInt64(int64(lhs.ToUint32() >> (acc.ToUint32() & 31)))
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res

		case OpAddSmi:
			if acc.Kind == value.KindBigInt {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			rhs := value.Smi(ins.A)
			res := value.Add(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpSubSmi:
			if acc.Kind == value.KindBigInt {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			rhs := value.Smi(ins.A)
			res := value.Sub(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpMulSmi:
			if acc.Kind == value.KindBigInt {
				err := bigHostErr(host, "TypeError", "Cannot mix BigInt and other types, use explicit conversions")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			rhs := value.Smi(ins.A)
			res := value.Mul(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res

		case OpInc:
			if acc.Kind == value.KindBigInt {
				acc = value.FromBigInt(new(big.Int).Add(bigOrZero(acc.Big), big.NewInt(1)))
				break
			}
			rhs := value.Smi(1)
			res := value.Add(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpDec:
			if acc.Kind == value.KindBigInt {
				acc = value.FromBigInt(new(big.Int).Sub(bigOrZero(acc.Big), big.NewInt(1)))
				break
			}
			rhs := value.Smi(1)
			res := value.Sub(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpNegate:
			if acc.Kind == value.KindBigInt {
				acc = value.FromBigInt(new(big.Int).Neg(bigOrZero(acc.Big)))
			} else if acc.Kind == value.KindSmi && acc.Int != math.MinInt32 {
				acc = value.Smi(-acc.Int)
			} else {
				acc = value.FromNumber(-acc.ToNumber())
			}
		case OpBitwiseNot:
			if acc.Kind == value.KindBigInt {
				acc = value.FromBigInt(new(big.Int).Not(bigOrZero(acc.Big)))
			} else {
				acc = value.Smi(^acc.ToInt32())
			}
		case OpLogicalNot:
			acc = value.FromBool(!acc.Truthy())
		case OpTypeOf:
			acc = value.FromString(acc.Typeof())
		case OpToNumber:
			if acc.Kind == value.KindBigInt {
				err := bigHostErr(host, "TypeError", "Cannot convert a BigInt value to a number")
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = value.FromNumber(acc.ToNumber())

		case OpTestEqual:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.AbstractEqual(lhs, acc))
		case OpTestEqualStrict:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.StrictEqual(lhs, acc))
		case OpTestLessThan:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.LessThan(lhs, acc))
		case OpTestLessThanOrEqual:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.LessEqual(lhs, acc))
		case OpTestGreaterThan:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.GreaterThan(lhs, acc))
		case OpTestGreaterThanOrEqual:
			lhs := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 {
				fb.CompareOps[ins.FBSlot].Record(lhs, acc)
			}
			acc = value.FromBool(value.GreaterEqual(lhs, acc))
		case OpTestIn:
			keyVal := regs[ins.A]
			key := value.PropKey(keyVal)
			switch acc.Kind {
			case value.KindObject:
				if acc.Obj != nil {
					found := false
					var hasErr error
					for cur := acc.Obj; cur != nil; cur = cur.Proto {
						if cur.ProxyData != nil {
							found, hasErr = proxyHas(ctx, host, cur.ProxyData, keyVal)
							break
						}
						if cur.HasOwn(key) {
							found = true
							break
						}
					}
					if hasErr != nil {
						if nextPC, handled := handleErr(hasErr); handled {
							pc = nextPC
							continue
						}
						return value.Undefined(), hasErr
					}
					acc = value.FromBool(found)
				} else {
					acc = value.FromBool(false)
				}
			case value.KindArray:
				if acc.Arr != nil {
					if key == "length" {
						acc = value.FromBool(true)
					} else if acc.Arr.Proto != nil {
						if _, d := acc.Arr.Proto.LookupDescriptor(key); d != nil {
							acc = value.FromBool(true)
							break
						}
						idx := int(keyVal.ToInt32())
						acc = value.FromBool(idx >= 0 && idx < len(acc.Arr.Elements))
					} else {
						idx := int(keyVal.ToInt32())
						acc = value.FromBool(idx >= 0 && idx < len(acc.Arr.Elements))
					}
				} else {
					acc = value.FromBool(false)
				}
			case value.KindFunction:
				if acc.Fn != nil {
					if key == "prototype" || key == "name" || key == "length" {
						acc = value.FromBool(true)
					} else if acc.Fn.Props != nil {
						_, d := acc.Fn.Props.LookupDescriptor(key)
						acc = value.FromBool(d != nil)
					} else {
						acc = value.FromBool(false)
					}
				} else {
					acc = value.FromBool(false)
				}
			default:
				acc = value.FromBool(false)
			}
		case OpTestInstanceOf:
			res, err := evalInstanceOf(ctx, regs[ins.A], acc, host)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = value.FromBool(res)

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
			if acc.Kind == value.KindNull || acc.Kind == value.KindUndefined {
				pc = int(ins.A)
			}
		case OpJumpIfNotNullish:
			if acc.Kind != value.KindNull && acc.Kind != value.KindUndefined {
				pc = int(ins.A)
			}
		case OpJumpLoop:
			pc = int(ins.A)
			backEdges++
			if fb != nil {
				fb.LoopTicks++
			}
			if backEdges&0xff == 0 {
				if err := ctx.Err(); err != nil {
					return value.Undefined(), err
				}
			}
			if host != nil && backEdges&0x3f == 0 {
				if res, replaced, err := host.OnLoopBackEdge(ctx, fn, this, pc, regs, acc); replaced || err != nil {
					return res, err
				}
			}

		case OpGetNamedProperty:
			objVal := regs[ins.A]
			key := names[ins.B]
			v, err := getNamedProperty(ctx, host, objVal, key, fb, ins.FBSlot)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = v

		case OpSetNamedProperty:
			objVal := regs[ins.A]
			key := names[ins.B]
			if err := setNamedProperty(ctx, host, objVal, key, acc, fb, ins.FBSlot); err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}

		case OpGetKeyedProperty:
			objVal := regs[ins.A]
			v, err := getKeyedProperty(ctx, host, objVal, acc)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = v

		case OpSetKeyedProperty:
			objVal := regs[ins.A]
			keyVal := regs[ins.B]
			if err := setKeyedProperty(ctx, host, objVal, keyVal, acc); err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}

		case OpDeleteNamedProperty:
			objVal := regs[ins.A]
			key := names[ins.B]
			ok, err := deleteProperty(ctx, host, objVal, key, value.FromString(key))
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = value.FromBool(ok)

		case OpDeleteKeyedProperty:
			objVal := regs[ins.A]
			keyVal := acc
			ok, err := deleteProperty(ctx, host, objVal, value.PropKey(keyVal), keyVal)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = value.FromBool(ok)

		case OpDefineAccessor:
			target := regs[ins.A]
			key := names[ins.B]
			isSetter := ins.C == 1
			defineAccessor(host, target, key, acc, isSetter)

		case OpDefineKeyedAccessor:
			target := regs[ins.A]
			key := value.PropKey(regs[ins.B])
			isSetter := ins.C == 1
			defineAccessor(host, target, key, acc, isSetter)

		case OpCreateObject:
			acc = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))

		case OpCreateArray:
			elems := make([]value.Value, ins.B)
			copy(elems, regs[ins.A:ins.A+ins.B])
			acc = value.FromArray(value.NewArray(elems, host.ArrayProto()))

		case OpCreateRegExp:
			reVal, err := host.NewRegExp(names[ins.A], names[ins.B])
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = reVal

		case OpArrayPush:
			if regs[ins.A].Kind == value.KindArray && regs[ins.A].Arr != nil {
				regs[ins.A].Arr.Elements = append(regs[ins.A].Arr.Elements, acc)
			}

		case OpArrayAppendIter:
			if regs[ins.A].Kind == value.KindArray && regs[ins.A].Arr != nil {
				iterVal, err := collectIterValues(ctx, host, acc)
				if err != nil {
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				if iterVal.Kind == value.KindArray && iterVal.Arr != nil {
					regs[ins.A].Arr.Elements = append(regs[ins.A].Arr.Elements, iterVal.Arr.Elements...)
				}
			}

		case OpArraySliceFrom:
			var out []value.Value
			if regs[ins.A].Kind == value.KindArray && regs[ins.A].Arr != nil {
				start := int(ins.B)
				elems := regs[ins.A].Arr.Elements
				if start < len(elems) {
					out = make([]value.Value, len(elems)-start)
					copy(out, elems[start:])
				}
			}
			acc = value.FromArray(value.NewArray(out, host.ArrayProto()))

		case OpCopyDataProperties:
			if regs[ins.A].Kind == value.KindObject && regs[ins.A].Obj != nil {
				if err := copyDataProperties(ctx, host, regs[ins.A].Obj, acc, nil); err != nil {
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
			}

		case OpCopyDataPropertiesExcept:
			dst := value.NewObject(host.Shapes(), host.ObjectProto())
			excl := make(map[string]bool)
			if regs[ins.B].Kind == value.KindArray && regs[ins.B].Arr != nil {
				for _, k := range regs[ins.B].Arr.Elements {
					excl[value.PropKey(k)] = true
				}
			}
			if err := copyDataProperties(ctx, host, dst, regs[ins.A], excl); err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = value.FromObject(dst)

		case OpCreateClosure:
			subBA := ba.SubFuncs[ins.A]
			lexThis := this
			if fn.IsArrow {
				lexThis = fn.LexicalThis
			}
			childProto := value.NewObject(host.Shapes(), host.ObjectProto())
			childFn := &value.Function{
				Name:        subBA.Name,
				Params:      subBA.Params,
				Source:      subBA.Source,
				Bytecode:    subBA,
				Feedback:    value.NewFeedbackVector(subBA.NumBinaryFB, subBA.NumCompareFB, subBA.NumPropFB, subBA.NumCallFB),
				ClosureEnv:  env,
				Proto:       childProto,
				Props:       value.NewObject(host.Shapes(), host.FuncProto()),
				IsArrow:     subBA.IsArrow,
				IsAsync:     subBA.IsAsync,
				IsGenerator: subBA.IsGenerator,
				LexicalThis: lexThis,
			}
			childProto.DefineProperty("constructor", value.PropDesc{
				HasValue: true, Value: value.FromFunc(childFn),
				Writable: true, Enumerable: false, Configurable: true,
			})
			acc = value.FromFunc(childFn)

		case OpSetupClassExtends:
			clsVal := regs[ins.A]
			if clsVal.Kind == value.KindFunction && clsVal.Fn != nil {
				if ins.B >= 0 {
					supVal := regs[ins.B]
					clsVal.Fn.SuperCtor = supVal
					supTarget := supVal
					if supTarget.Kind == value.KindObject && supTarget.Obj != nil && supTarget.Obj.ProxyData != nil {
						supTarget = supTarget.Obj.ProxyData.Target
					}
					if supTarget.Kind == value.KindFunction && supTarget.Fn != nil {
						if supTarget.Fn.Proto != nil {
							clsVal.Fn.Proto.Proto = supTarget.Fn.Proto
						}
						if supTarget.Fn.Props != nil {
							clsVal.Fn.Props.Proto = supTarget.Fn.Props
						}
					}
				}
			}

		case OpSetHomeProto:
			if acc.Kind == value.KindFunction && acc.Fn != nil {
				target := regs[ins.A]
				if target.Kind == value.KindObject && target.Obj != nil {
					acc.Fn.HomeProto = target.Obj
				} else if target.Kind == value.KindFunction && target.Fn != nil && target.Fn.Props != nil {
					acc.Fn.HomeProto = target.Fn.Props
				}
			}

		case OpCallSuperCtor, OpCallSuperCtorSpread:
			if fn.SuperCtor.Kind != value.KindFunction && fn.SuperCtor.Kind != value.KindNative && !(fn.SuperCtor.Kind == value.KindObject && fn.SuperCtor.Obj != nil && fn.SuperCtor.Obj.ProxyData != nil) {
				err := &JSException{Val: host.MakeError("TypeError", "super is not a constructor")}
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var callArgs []value.Value
			if ins.Op == OpCallSuperCtorSpread {
				if regs[ins.A].Kind == value.KindArray && regs[ins.A].Arr != nil {
					callArgs = regs[ins.A].Arr.Elements
				}
			} else {
				callArgs = regs[ins.A : ins.A+ins.B]
			}
			nt := frame.NewTarget
			if nt.Kind == value.KindUndefined {
				nt = value.FromFunc(fn)
			}
			res, err := host.Construct(ctx, fn.SuperCtor, callArgs, nt)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			if res.Kind == value.KindObject || res.Kind == value.KindArray || res.Kind == value.KindFunction {
				this = res
			}
			acc = this

		case OpGetSuperProperty:
			key := names[ins.A]
			var superProto *value.Object
			if fn.HomeProto != nil {
				superProto = fn.HomeProto.Proto
			} else if fn.SuperCtor.Kind == value.KindFunction && fn.SuperCtor.Fn != nil {
				superProto = fn.SuperCtor.Fn.Proto
			}
			if superProto == nil {
				acc = value.Undefined()
			} else {
				v, err := lookupOnProtoWithReceiver(ctx, host, superProto, this, key)
				if err != nil {
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				acc = v
			}

		case OpGetIterKeys:
			keys, err := collectIterKeys(ctx, host, acc)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = keys

		case OpGetIterValues:
			vals, err := collectIterValues(ctx, host, acc)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = vals

		case OpGetAsyncIterator:
			it, err := getAsyncIterator(ctx, host, acc)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = it

		case OpCallAnyReceiver:
			callee := regs[ins.A]
			if callee.Kind != value.KindFunction && callee.Kind != value.KindNative && !(callee.Kind == value.KindObject && callee.Obj != nil && callee.Obj.ProxyData != nil) {
				if name := findCalleeName(code, names, pc-1, ins.A); name != "" {
					err := &JSException{Val: host.MakeError("TypeError", fmt.Sprintf("%s is not a function", name))}
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
			}
			if fb != nil && ins.FBSlot >= 0 && callee.Kind == value.KindFunction {
				fb.CallICs[ins.FBSlot].Record(callee.Fn)
			}
			callArgs := regs[ins.B : ins.B+ins.C]
			var res value.Value
			var err error
			if env != nil && env.HasWith() && len(callArgs) > 0 && callArgs[0].Kind == value.KindString {
				isDirectEval := false
				if gEval, ok := host.Global().Get("eval"); ok {
					if callee.Kind == value.KindNative && gEval.Kind == value.KindNative && fmt.Sprintf("%p", callee.Nat) == fmt.Sprintf("%p", gEval.Nat) {
						isDirectEval = true
					} else if value.StrictEqual(callee, gEval) {
						isDirectEval = true
					}
				}
				if isDirectEval {
					res, err = host.EvalInScope(ctx, callArgs[0].Str, this, env)
				} else {
					res, err = host.Call(ctx, callee, value.Undefined(), callArgs)
				}
			} else {
				res, err = host.Call(ctx, callee, value.Undefined(), callArgs)
			}
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpCallAnyReceiverSpread:
			callee := regs[ins.A]
			var callArgs []value.Value
			if regs[ins.B].Kind == value.KindArray && regs[ins.B].Arr != nil {
				callArgs = regs[ins.B].Arr.Elements
			}
			res, err := host.Call(ctx, callee, value.Undefined(), callArgs)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpCallProperty:
			recv := regs[ins.A]
			callee := regs[ins.B]
			if callee.Kind != value.KindFunction && callee.Kind != value.KindNative && !(callee.Kind == value.KindObject && callee.Obj != nil && callee.Obj.ProxyData != nil) {
				if name := findCalleeName(code, names, pc-1, ins.B); name != "" {
					err := &JSException{Val: host.MakeError("TypeError", fmt.Sprintf("%s.%s is not a function", recv.Typeof(), name))}
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
			}
			if fb != nil && ins.FBSlot >= 0 && callee.Kind == value.KindFunction {
				fb.CallICs[ins.FBSlot].Record(callee.Fn)
			}
			callArgs := regs[ins.B+1 : ins.B+1+ins.C]
			res, err := host.Call(ctx, callee, recv, callArgs)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpCallPropertySpread:
			recv := regs[ins.A]
			callee := regs[ins.B]
			var callArgs []value.Value
			if regs[ins.C].Kind == value.KindArray && regs[ins.C].Arr != nil {
				callArgs = regs[ins.C].Arr.Elements
			}
			res, err := host.Call(ctx, callee, recv, callArgs)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpConstruct, OpConstructSpread:
			callee := regs[ins.A]
			var callArgs []value.Value
			if ins.Op == OpConstructSpread {
				if regs[ins.B].Kind == value.KindArray && regs[ins.B].Arr != nil {
					callArgs = regs[ins.B].Arr.Elements
				}
			} else {
				callArgs = regs[ins.B : ins.B+ins.C]
			}
			res, err := host.Construct(ctx, callee, callArgs, callee)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpYield:
			if ba.IsAsync && ba.IsGenerator {
				return value.Undefined(), &asyncYieldSuspend{
					yielded: acc,
					state: FrameState{
						PC:           pc,
						Regs:         regs,
						Args:         frame.Args,
						NewTarget:    frame.NewTarget,
						Env:          env,
						Handlers:     handlers,
						PendingStack: pendingStack,
					},
				}
			}
			if ins.A == 1 {
				// yield* iterable
				vals, err := collectIterValues(ctx, host, acc)
				if err != nil {
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				}
				if vals.Kind == value.KindArray && vals.Arr != nil {
					yieldBuf = append(yieldBuf, vals.Arr.Elements...)
				}
			} else {
				yieldBuf = append(yieldBuf, acc)
			}
			acc = value.Undefined()

		case OpAwait:
			if acc.Kind == value.KindObject && acc.Obj != nil && acc.Obj.PromiseData != nil {
				if acc.Obj.PromiseData.State == value.PromisePending {
					_ = host.DrainMicrotasks(ctx)
				}
				switch acc.Obj.PromiseData.State {
				case value.PromiseFulfilled:
					acc = acc.Obj.PromiseData.Result
				case value.PromiseRejected:
					err := &JSException{Val: acc.Obj.PromiseData.Result}
					if nextPC, handled := handleErr(err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), err
				case value.PromisePending:
					return value.Undefined(), &asyncSuspend{
						awaited: acc,
						state: FrameState{
							PC:           pc,
							Regs:         regs,
							Args:         frame.Args,
							NewTarget:    frame.NewTarget,
							Env:          env,
							Handlers:     handlers,
							PendingStack: pendingStack,
						},
					}
				}
			}

		case OpEnterTry:
			handlers = append(handlers, tryHandler{
				catchPC:   int(ins.A),
				catchReg:  ins.B,
				finallyPC: int(ins.C),
				env:       env,
			})
		case OpLeaveTry:
			if len(handlers) > 0 {
				handlers = handlers[:len(handlers)-1]
			}
		case OpEndFinally:
			if len(pendingStack) > 0 {
				p := pendingStack[len(pendingStack)-1]
				pendingStack = pendingStack[:len(pendingStack)-1]
				switch p.kind {
				case pendingThrow:
					if nextPC, handled := handleErr(p.err); handled {
						pc = nextPC
						continue
					}
					return value.Undefined(), p.err
				case pendingReturn:
					// Check if there is an outer finally handler to run before returning.
					if finPC, ok := popNextFinally(&handlers, &env); ok {
						pendingStack = append(pendingStack, p)
						pc = finPC
						continue
					}
					return p.val, nil
				}
			}
		case OpThrow:
			err := &JSException{Val: acc}
			if nextPC, handled := handleErr(err); handled {
				pc = nextPC
				continue
			}
			return value.Undefined(), err

		case OpReturn:
			if finPC, ok := popNextFinally(&handlers, &env); ok {
				pendingStack = append(pendingStack, pendingCompletion{kind: pendingReturn, val: acc})
				pc = finPC
				continue
			}
			if ba.IsGenerator {
				return makeGeneratorIterator(host, yieldBuf), nil
			}
			if frame.NewTarget.Kind != value.KindUndefined && acc.Kind != value.KindObject && acc.Kind != value.KindArray && acc.Kind != value.KindFunction {
				return this, nil
			}
			return acc, nil

		default:
			return value.Undefined(), fmt.Errorf("ignition: unknown opcode %d at pc %d", ins.Op, pc-1)
		}
	}
	if ba.IsGenerator {
		return makeGeneratorIterator(host, yieldBuf), nil
	}
	if frame.NewTarget.Kind != value.KindUndefined && acc.Kind != value.KindObject && acc.Kind != value.KindArray && acc.Kind != value.KindFunction {
		return this, nil
	}
	return acc, nil
}

func makeGeneratorIterator(host Host, items []value.Value) value.Value {
	it := value.NewObject(host.Shapes(), host.ObjectProto())
	idx := 0
	it.Set("next", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		res := value.NewObject(host.Shapes(), host.ObjectProto())
		if idx < len(items) {
			res.Set("value", items[idx])
			res.Set("done", value.FromBool(false))
			idx++
		} else {
			res.Set("value", value.Undefined())
			res.Set("done", value.FromBool(true))
		}
		return value.FromObject(res), nil
	}))
	if sym := host.WellKnownSymbol("iterator"); sym != nil {
		it.Set(sym.Key, value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			return this, nil
		}))
	}
	return value.FromObject(it)
}

type asyncYieldSuspend struct {
	yielded value.Value
	state   FrameState
}

func (a *asyncYieldSuspend) Error() string { return "async generator yield" }

func makeAsyncGeneratorIterator(host Host, fn *value.Function, this value.Value, initFrame FrameState) value.Value {
	it := value.NewObject(host.Shapes(), host.ObjectProto())
	curFrame := initFrame
	started := false
	finished := false

	makeIterResult := func(v value.Value, done bool) value.Value {
		obj := value.NewObject(host.Shapes(), host.ObjectProto())
		obj.Set("value", v)
		obj.Set("done", value.FromBool(done))
		return value.FromObject(obj)
	}

	it.Set("next", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if finished {
			return host.NewResolvedPromise(makeIterResult(value.Undefined(), true)), nil
		}
		if started {
			if len(args) > 0 {
				curFrame.Acc = args[0]
			} else {
				curFrame.Acc = value.Undefined()
			}
		}
		started = true

		outP, resolve, reject := host.NewPendingPromise()
		var step func(sctx context.Context, fs FrameState)
		step = func(sctx context.Context, fs FrameState) {
			res, err := RunFromFrame(sctx, host, fn, this, fs)
			if ys, ok := err.(*asyncYieldSuspend); ok {
				curFrame = ys.state
				// If yielded value is itself a Promise, unwrap it before resolving {value, done:false}.
				if ys.yielded.Kind == value.KindObject && ys.yielded.Obj != nil && ys.yielded.Obj.PromiseData != nil {
					host.AttachPromiseHandlers(ys.yielded,
						func(_ context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
							var val value.Value
							if len(rargs) > 0 {
								val = rargs[0]
							}
							resolve(makeIterResult(val, false))
							return value.Undefined(), nil
						},
						func(_ context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
							finished = true
							var reason value.Value
							if len(rargs) > 0 {
								reason = rargs[0]
							}
							reject(reason)
							return value.Undefined(), nil
						},
					)
					return
				}
				resolve(makeIterResult(ys.yielded, false))
				return
			}
			if susp, ok := err.(*asyncSuspend); ok {
				host.AttachPromiseHandlers(susp.awaited,
					func(rctx context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
						st := susp.state
						if len(rargs) > 0 {
							st.Acc = rargs[0]
						} else {
							st.Acc = value.Undefined()
						}
						step(rctx, st)
						return value.Undefined(), nil
					},
					func(rctx context.Context, _ value.Value, rargs []value.Value) (value.Value, error) {
						st := susp.state
						var reason value.Value
						if len(rargs) > 0 {
							reason = rargs[0]
						}
						st.ThrowErr = &JSException{Val: reason}
						step(rctx, st)
						return value.Undefined(), nil
					},
				)
				return
			}
			finished = true
			if err != nil {
				reject(errorToJSValue(host, err))
				return
			}
			// Note: RunFromFrame on IsGenerator returns makeGeneratorIterator(yieldBuf)
			// when falling off the end; for async generators return undefined or explicit return acc.
			if res.Kind == value.KindObject && res.Obj != nil {
				if nxt, ok := res.Obj.Get("next"); ok && nxt.Kind == value.KindNative {
					res = value.Undefined()
				}
			}
			resolve(makeIterResult(res, true))
		}
		step(ctx, curFrame)
		return outP, nil
	}))

	it.Set("return", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		finished = true
		var v value.Value
		if len(args) > 0 {
			v = args[0]
		} else {
			v = value.Undefined()
		}
		return host.NewResolvedPromise(makeIterResult(v, true)), nil
	}))

	if sym := host.WellKnownSymbol("asyncIterator"); sym != nil {
		it.Set(sym.Key, value.FromNative(func(_ context.Context, recv value.Value, _ []value.Value) (value.Value, error) {
			return recv, nil
		}))
	}
	return value.FromObject(it)
}

func getAsyncIterator(ctx context.Context, host Host, v value.Value) (value.Value, error) {
	if v.Kind == value.KindObject && v.Obj != nil && host != nil {
		if sym := host.WellKnownSymbol("asyncIterator"); sym != nil {
			if m, err := getNamedProperty(ctx, host, v, sym.Key, nil, -1); err == nil && (m.Kind == value.KindFunction || m.Kind == value.KindNative) {
				return host.Call(ctx, m, v, nil)
			}
		}
		if sym := host.WellKnownSymbol("iterator"); sym != nil {
			if m, err := getNamedProperty(ctx, host, v, sym.Key, nil, -1); err == nil && (m.Kind == value.KindFunction || m.Kind == value.KindNative) {
				return host.Call(ctx, m, v, nil)
			}
		}
	}
	arr, err := collectIterValues(ctx, host, v)
	if err != nil {
		return value.Undefined(), err
	}
	var items []value.Value
	if arr.Kind == value.KindArray && arr.Arr != nil {
		items = arr.Arr.Elements
	}
	return makeGeneratorIterator(host, items), nil
}

func findCalleeName(code []Instruction, names []string, callPC int, fnReg int32) string {
	for i := callPC - 1; i >= 1 && i >= callPC-32; i-- {
		if code[i].Op == OpStar && code[i].A == fnReg {
			prev := code[i-1]
			switch prev.Op {
			case OpGetNamedProperty:
				if int(prev.B) < len(names) {
					return names[prev.B]
				}
			case OpLdaGlobal, OpLdaClosureVar:
				if int(prev.A) < len(names) {
					return names[prev.A]
				}
			}
			return ""
		}
	}
	return ""
}

func popNextFinally(handlers *[]tryHandler, env **value.Env) (int, bool) {
	for len(*handlers) > 0 {
		h := (*handlers)[len(*handlers)-1]
		*handlers = (*handlers)[:len(*handlers)-1]
		*env = h.env
		if h.finallyPC >= 0 {
			return h.finallyPC, true
		}
	}
	return 0, false
}

func errorToJSValue(host Host, err error) value.Value {
	if je, ok := err.(*JSException); ok {
		return je.Val
	}
	if host != nil {
		msg := err.Error()
		name := "Error"
		for _, prefix := range []string{"TypeError: ", "ReferenceError: ", "RangeError: ", "SyntaxError: "} {
			if len(msg) >= len(prefix) && msg[:len(prefix)] == prefix {
				name = prefix[:len(prefix)-2]
				msg = msg[len(prefix):]
				break
			}
		}
		return host.MakeError(name, msg)
	}
	return value.FromString(err.Error())
}

func evalInstanceOf(ctx context.Context, lhs, rhs value.Value, host Host) (bool, error) {
	// Check Symbol.hasInstance on rhs
	if host != nil {
		if sym := host.WellKnownSymbol("hasInstance"); sym != nil {
			if rhs.Kind == value.KindObject || rhs.Kind == value.KindFunction {
				if hi, err := getNamedProperty(ctx, host, rhs, sym.Key, nil, -1); err == nil && (hi.Kind == value.KindFunction || hi.Kind == value.KindNative) {
					res, err := host.Call(ctx, hi, rhs, []value.Value{lhs})
					if err != nil {
						return false, err
					}
					return res.Truthy(), nil
				}
			}
		}
	}
	// Unwrap Proxy target if lhs is a Proxy
	for lhs.Kind == value.KindObject && lhs.Obj != nil && lhs.Obj.ProxyData != nil {
		lhs = lhs.Obj.ProxyData.Target
	}
	// Unwrap Proxy target if rhs is a Proxy wrapping a constructor
	if rhs.Kind == value.KindObject && rhs.Obj != nil && rhs.Obj.ProxyData != nil {
		rhs = rhs.Obj.ProxyData.Target
	}
	if rhs.Kind != value.KindFunction || rhs.Fn == nil || rhs.Fn.Proto == nil {
		return false, nil
	}
	target := rhs.Fn.Proto
	var start *value.Object
	switch lhs.Kind {
	case value.KindObject:
		if lhs.Obj != nil {
			start = lhs.Obj.Proto
		}
	case value.KindArray:
		if lhs.Arr != nil {
			start = lhs.Arr.Proto
		}
	case value.KindFunction:
		if lhs.Fn != nil && lhs.Fn.Props != nil {
			start = lhs.Fn.Props.Proto
		} else if host != nil {
			start = host.FuncProto()
		}
	default:
		return false, nil
	}
	for p := start; p != nil; p = p.Proto {
		if p == target {
			return true, nil
		}
	}
	return false, nil
}

func lookupOnProtoWithReceiver(ctx context.Context, host Host, startProto *value.Object, recv value.Value, key string) (value.Value, error) {
	for cur := startProto; cur != nil; cur = cur.Proto {
		if cur.ProxyData != nil {
			px := cur.ProxyData
			if px.Revoked {
				return value.Undefined(), &JSException{Val: host.MakeError("TypeError", "Cannot perform 'get' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("get"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					return host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyValFromInternal(host, key), recv})
				}
			}
			if px.Target.Kind == value.KindObject && px.Target.Obj != nil {
				return lookupOnProtoWithReceiver(ctx, host, px.Target.Obj, recv, key)
			}
			return getNamedProperty(ctx, host, px.Target, key, nil, -1)
		}
		if desc := cur.GetOwnDescriptor(key); desc != nil {
			if desc.IsAccessor() {
				if desc.HasGet && (desc.Get.Kind == value.KindFunction || desc.Get.Kind == value.KindNative) {
					return host.Call(ctx, desc.Get, recv, nil)
				}
				return value.Undefined(), nil
			}
			return desc.Value, nil
		}
	}
	return value.Undefined(), nil
}

func proxyHas(ctx context.Context, host Host, px *value.JSProxy, keyVal value.Value) (bool, error) {
	if px.Revoked {
		return false, &JSException{Val: host.MakeError("TypeError", "Cannot perform 'has' on a proxy that has been revoked")}
	}
	if px.Handler != nil {
		if trap, ok := px.Handler.Get("has"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
			res, err := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyVal})
			if err != nil {
				return false, err
			}
			return res.Truthy(), nil
		}
	}
	key := value.PropKey(keyVal)
	if px.Target.Kind == value.KindObject && px.Target.Obj != nil {
		_, d := px.Target.Obj.LookupDescriptor(key)
		return d != nil, nil
	}
	return false, nil
}

func keyValFromInternal(host Host, key string) value.Value {
	if value.IsSymbolKey(key) && host != nil && host.Shapes() != nil {
		if sym, ok := host.Shapes().Symbols[key]; ok {
			return value.FromSymbol(sym)
		}
	}
	return value.FromString(key)
}

// EvalGetNamed performs full ECMAScript property lookup (including Proxy traps,
// primitive wrapper prototypes, accessors, and exotic internal slots), shared
// with Maglev and Turboshaft generic fallbacks.
func EvalGetNamed(ctx context.Context, host Host, objVal value.Value, key string) (value.Value, error) {
	return getNamedProperty(ctx, host, objVal, key, nil, -1)
}

// EvalSetNamed performs full ECMAScript property assignment (including Proxy
// traps, inherited setters, Function.Props, and Array.length).
func EvalSetNamed(ctx context.Context, host Host, objVal value.Value, key string, val value.Value) error {
	return setNamedProperty(ctx, host, objVal, key, val, nil, -1)
}

// EvalGetKeyedSlow performs full ECMAScript computed property lookup.
func EvalGetKeyedSlow(ctx context.Context, host Host, objVal, keyVal value.Value) (value.Value, error) {
	return getKeyedProperty(ctx, host, objVal, keyVal)
}

// EvalSetKeyedSlow performs full ECMAScript computed property assignment.
func EvalSetKeyedSlow(ctx context.Context, host Host, objVal, keyVal, val value.Value) error {
	return setKeyedProperty(ctx, host, objVal, keyVal, val)
}

func getNamedProperty(ctx context.Context, host Host, objVal value.Value, key string, fb *value.FeedbackVector, fbSlot int32) (value.Value, error) {
	switch objVal.Kind {
	case value.KindObject:
		o := objVal.Obj
		if o == nil {
			return value.Undefined(), nil
		}
		if o.ProxyData != nil {
			px := o.ProxyData
			if px.Revoked {
				return value.Undefined(), &JSException{Val: host.MakeError("TypeError", "Cannot perform 'get' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("get"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					return host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyValFromInternal(host, key), objVal})
				}
			}
			return getNamedProperty(ctx, host, px.Target, key, nil, -1)
		}
		if o.TypedArrayData != nil {
			switch key {
			case "length":
				return value.Smi(int32(o.TypedArrayData.Length)), nil
			case "byteLength":
				return value.Smi(int32(o.TypedArrayData.Length * o.TypedArrayData.BytesPerElement)), nil
			case "byteOffset":
				return value.Smi(int32(o.TypedArrayData.ByteOffset)), nil
			case "BYTES_PER_ELEMENT":
				return value.Smi(int32(o.TypedArrayData.BytesPerElement)), nil
			case "buffer":
				if o.TypedArrayData.BufferObj != nil {
					return value.FromObject(o.TypedArrayData.BufferObj), nil
				}
			}
		}
		if o.ArrayBufferData != nil && key == "byteLength" {
			return value.Smi(int32(len(o.ArrayBufferData.Data))), nil
		}
		if o.DataViewData != nil {
			switch key {
			case "byteLength":
				return value.Smi(int32(o.DataViewData.ByteLength)), nil
			case "byteOffset":
				return value.Smi(int32(o.DataViewData.ByteOffset)), nil
			case "buffer":
				if o.DataViewData.BufferObj != nil {
					return value.FromObject(o.DataViewData.BufferObj), nil
				}
			}
		}
		if o.RegExpData != nil {
			switch key {
			case "source":
				if o.RegExpData.Pattern == "" {
					return value.FromString("(?:)"), nil
				}
				return value.FromString(o.RegExpData.Pattern), nil
			case "flags":
				return value.FromString(o.RegExpData.Flags), nil
			case "global":
				return value.FromBool(o.RegExpData.Global), nil
			case "ignoreCase":
				return value.FromBool(o.RegExpData.IgnoreCase), nil
			case "multiline":
				return value.FromBool(o.RegExpData.Multiline), nil
			case "dotAll":
				return value.FromBool(o.RegExpData.DotAll), nil
			case "unicode":
				return value.FromBool(o.RegExpData.Unicode), nil
			case "sticky":
				return value.FromBool(o.RegExpData.Sticky), nil
			case "lastIndex":
				return value.Smi(int32(o.RegExpData.LastIndex)), nil
			}
		}
		if key == "__proto__" {
			if o.Proto == nil {
				return value.Null(), nil
			}
			return value.FromObject(o.Proto), nil
		}
		// Inline cache fast path (only for own data slots without accessors/tombstones)
		if !o.HasAccessors && o.Deleted == nil && fb != nil && fbSlot >= 0 {
			ic := &fb.PropertyICs[fbSlot]
			if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
				return o.Slots[slot], nil
			}
			if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
				if o.Descs == nil || !o.Descs[key].IsAccessor() {
					ic.RecordLoad(o.Shape.ID, idx)
					return o.Slots[idx], nil
				}
			}
		}
		return lookupOnProtoWithReceiver(ctx, host, o, objVal, key)

	case value.KindArray:
		if objVal.Arr == nil {
			return value.Undefined(), nil
		}
		if key == "length" {
			return value.Smi(int32(len(objVal.Arr.Elements))), nil
		}
		if key == "__proto__" {
			if objVal.Arr.Proto == nil {
				return value.Null(), nil
			}
			return value.FromObject(objVal.Arr.Proto), nil
		}
		if objVal.Arr.Props != nil && objVal.Arr.Props.HasOwn(key) {
			return lookupOnProtoWithReceiver(ctx, host, objVal.Arr.Props, objVal, key)
		}
		if objVal.Arr.Proto != nil {
			return lookupOnProtoWithReceiver(ctx, host, objVal.Arr.Proto, objVal, key)
		}
		return value.Undefined(), nil

	case value.KindString:
		if key == "length" {
			return value.Smi(int32(value.UTF16Len(objVal.Str))), nil
		}
		if host != nil && host.StringProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.StringProto(), objVal, key)
		}
		return value.Undefined(), nil

	case value.KindFunction:
		if objVal.Fn == nil {
			return value.Undefined(), nil
		}
		if key == "prototype" {
			if objVal.Fn.Proto == nil {
				return value.Undefined(), nil
			}
			return value.FromObject(objVal.Fn.Proto), nil
		}
		if key == "name" {
			if objVal.Fn.Props != nil && objVal.Fn.Props.HasOwn("name") {
				return lookupOnProtoWithReceiver(ctx, host, objVal.Fn.Props, objVal, "name")
			}
			return value.FromString(objVal.Fn.Name), nil
		}
		if key == "length" {
			if objVal.Fn.Props != nil && objVal.Fn.Props.HasOwn("length") {
				return lookupOnProtoWithReceiver(ctx, host, objVal.Fn.Props, objVal, "length")
			}
			return value.Smi(int32(len(objVal.Fn.Params))), nil
		}
		if key == "__proto__" {
			if objVal.Fn.Props != nil && objVal.Fn.Props.Proto != nil {
				return value.FromObject(objVal.Fn.Props.Proto), nil
			}
			if host != nil && host.FuncProto() != nil {
				return value.FromObject(host.FuncProto()), nil
			}
			return value.Null(), nil
		}
		if objVal.Fn.Props != nil {
			if _, d := objVal.Fn.Props.LookupDescriptor(key); d != nil {
				return lookupOnProtoWithReceiver(ctx, host, objVal.Fn.Props, objVal, key)
			}
		}
		if host != nil && host.FuncProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.FuncProto(), objVal, key)
		}
		return value.Undefined(), nil

	case value.KindSmi, value.KindNumber:
		if host != nil && host.NumberProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.NumberProto(), objVal, key)
		}
		return value.Undefined(), nil

	case value.KindBool:
		if host != nil && host.BoolProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.BoolProto(), objVal, key)
		}
		return value.Undefined(), nil

	case value.KindBigInt:
		if host != nil && host.BigIntProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.BigIntProto(), objVal, key)
		}
		return value.Undefined(), nil

	case value.KindNative:
		if host != nil && host.FuncProto() != nil {
			return lookupOnProtoWithReceiver(ctx, host, host.FuncProto(), objVal, key)
		}
		return value.Undefined(), nil

	default:
		return value.Undefined(), nil
	}
}

func setNamedProperty(ctx context.Context, host Host, objVal value.Value, key string, val value.Value, fb *value.FeedbackVector, fbSlot int32) error {
	switch objVal.Kind {
	case value.KindObject:
		o := objVal.Obj
		if o == nil {
			return nil
		}
		if o.ProxyData != nil {
			px := o.ProxyData
			if px.Revoked {
				return &JSException{Val: host.MakeError("TypeError", "Cannot perform 'set' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("set"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					_, err := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyValFromInternal(host, key), val, objVal})
					return err
				}
			}
			return setNamedProperty(ctx, host, px.Target, key, val, nil, -1)
		}
		if o.RegExpData != nil && key == "lastIndex" {
			o.RegExpData.LastIndex = int(val.ToInt32())
			return nil
		}
		if key == "__proto__" {
			if val.Kind == value.KindObject {
				o.Proto = val.Obj
			} else if val.Kind == value.KindNull {
				o.Proto = nil
			}
			return nil
		}
		// Fast path: in-place data slot update on object with no own accessors and no own descriptor override
		if !o.HasAccessors && o.Descs == nil && o.Deleted == nil && fb != nil && fbSlot >= 0 {
			ic := &fb.PropertyICs[fbSlot]
			if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
				o.Slots[slot] = val
				return nil
			}
			if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
				o.Slots[idx] = val
				ic.RecordLoad(o.Shape.ID, idx)
				return nil
			}
		}
		// Check for accessor (setter) or Proxy on o or its prototype chain
		for cur := o; cur != nil; cur = cur.Proto {
			if cur != o && cur.ProxyData != nil {
				px := cur.ProxyData
				if px.Revoked {
					return &JSException{Val: host.MakeError("TypeError", "Cannot perform 'set' on a proxy that has been revoked")}
				}
				if px.Handler != nil {
					if trap, ok := px.Handler.Get("set"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
						_, err := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyValFromInternal(host, key), val, objVal})
						return err
					}
				}
				return setNamedProperty(ctx, host, px.Target, key, val, nil, -1)
			}
			if desc := cur.GetOwnDescriptor(key); desc != nil {
				if desc.IsAccessor() {
					if desc.HasSet && (desc.Set.Kind == value.KindFunction || desc.Set.Kind == value.KindNative) {
						_, err := host.Call(ctx, desc.Set, objVal, []value.Value{val})
						return err
					}
					return nil
				}
				break
			}
		}
		o.Set(key, val)
		return nil

	case value.KindFunction:
		if objVal.Fn == nil {
			return nil
		}
		if key == "prototype" && val.Kind == value.KindObject {
			objVal.Fn.Proto = val.Obj
			return nil
		}
		if objVal.Fn.Props == nil && host != nil {
			objVal.Fn.Props = value.NewObject(host.Shapes(), host.FuncProto())
		}
		if objVal.Fn.Props != nil {
			if _, desc := objVal.Fn.Props.LookupDescriptor(key); desc != nil && desc.IsAccessor() {
				if desc.HasSet && (desc.Set.Kind == value.KindFunction || desc.Set.Kind == value.KindNative) {
					_, err := host.Call(ctx, desc.Set, objVal, []value.Value{val})
					return err
				}
				return nil
			}
			objVal.Fn.Props.Set(key, val)
		}
		return nil

	case value.KindArray:
		if objVal.Arr != nil && key == "length" {
			n := int(val.ToInt32())
			if n < 0 {
				n = 0
			}
			if n < len(objVal.Arr.Elements) {
				objVal.Arr.Elements = objVal.Arr.Elements[:n]
			} else if n > len(objVal.Arr.Elements) {
				grow := make([]value.Value, n)
				copy(grow, objVal.Arr.Elements)
				objVal.Arr.Elements = grow
			}
		}
		return nil
	}
	return nil
}

func getKeyedProperty(ctx context.Context, host Host, objVal, keyVal value.Value) (value.Value, error) {
	switch objVal.Kind {
	case value.KindArray:
		if objVal.Arr == nil {
			return value.Undefined(), nil
		}
		if keyVal.Kind == value.KindSmi {
			return objVal.Arr.GetIndex(int(keyVal.Int)), nil
		}
		if idx, ok := arrayIndexKey(keyVal); ok {
			return objVal.Arr.GetIndex(idx), nil
		}
		return getNamedProperty(ctx, host, objVal, value.PropKey(keyVal), nil, -1)
	case value.KindObject:
		if objVal.Obj != nil && objVal.Obj.TypedArrayData != nil {
			if keyVal.Kind == value.KindSmi {
				return objVal.Obj.TypedArrayData.GetElement(int(keyVal.Int)), nil
			}
			if keyVal.Kind == value.KindNumber {
				if math.Trunc(keyVal.Num) == keyVal.Num && keyVal.Num >= 0 {
					return objVal.Obj.TypedArrayData.GetElement(int(keyVal.Num)), nil
				}
			}
			if keyVal.Kind == value.KindString {
				n := keyVal.ToNumber()
				if !math.IsNaN(n) && math.Trunc(n) == n && n >= 0 && keyVal.Str != "" {
					return objVal.Obj.TypedArrayData.GetElement(int(n)), nil
				}
			}
		}
		return getNamedProperty(ctx, host, objVal, value.PropKey(keyVal), nil, -1)
	case value.KindFunction, value.KindNative:
		return getNamedProperty(ctx, host, objVal, value.PropKey(keyVal), nil, -1)
	case value.KindString:
		if idx, ok := arrayIndexKey(keyVal); ok {
			if ch, ok := value.UTF16CharAt(objVal.Str, idx); ok {
				return value.FromString(ch), nil
			}
			return value.Undefined(), nil
		}
		return getNamedProperty(ctx, host, objVal, value.PropKey(keyVal), nil, -1)
	default:
		return value.Undefined(), nil
	}
}

// ArrayIndexKey reports whether keyVal is an array index (exported for builtins).
func ArrayIndexKey(keyVal value.Value) (int, bool) { return arrayIndexKey(keyVal) }

// arrayIndexKey reports whether keyVal is an array index (an integer Number
// in [0, 2^32-2], or its canonical decimal string). Symbols and other
// strings are property names, never coerced to index 0.
func arrayIndexKey(keyVal value.Value) (int, bool) {
	switch keyVal.Kind {
	case value.KindSmi:
		return int(keyVal.Int), keyVal.Int >= 0
	case value.KindNumber:
		n := keyVal.Num
		if n >= 0 && n < 4294967295 && math.Trunc(n) == n {
			return int(n), true
		}
	case value.KindString:
		s := keyVal.Str
		if s == "" || len(s) > 10 || (len(s) > 1 && s[0] == '0') {
			return 0, false
		}
		n := 0
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false
			}
			n = n*10 + int(s[i]-'0')
		}
		return n, n < 4294967295
	}
	return 0, false
}

func setKeyedProperty(ctx context.Context, host Host, objVal, keyVal, val value.Value) error {
	switch objVal.Kind {
	case value.KindArray:
		if objVal.Arr != nil {
			if idx, ok := arrayIndexKey(keyVal); ok {
				objVal.Arr.SetIndex(idx, val)
				return nil
			}
			return setNamedProperty(ctx, host, objVal, value.PropKey(keyVal), val, nil, -1)
		}
		return nil
	case value.KindObject:
		if objVal.Obj != nil && objVal.Obj.TypedArrayData != nil {
			if keyVal.Kind == value.KindSmi {
				objVal.Obj.TypedArrayData.SetElement(int(keyVal.Int), val)
				return nil
			}
			if keyVal.Kind == value.KindNumber && math.Trunc(keyVal.Num) == keyVal.Num && keyVal.Num >= 0 {
				objVal.Obj.TypedArrayData.SetElement(int(keyVal.Num), val)
				return nil
			}
			if keyVal.Kind == value.KindString && keyVal.Str != "" {
				n := keyVal.ToNumber()
				if !math.IsNaN(n) && math.Trunc(n) == n && n >= 0 {
					objVal.Obj.TypedArrayData.SetElement(int(n), val)
					return nil
				}
			}
		}
		return setNamedProperty(ctx, host, objVal, value.PropKey(keyVal), val, nil, -1)
	case value.KindFunction:
		return setNamedProperty(ctx, host, objVal, value.PropKey(keyVal), val, nil, -1)
	}
	return nil
}

func deleteProperty(ctx context.Context, host Host, objVal value.Value, key string, keyVal value.Value) (bool, error) {
	switch objVal.Kind {
	case value.KindObject:
		if objVal.Obj != nil {
			if objVal.Obj.ProxyData != nil {
				px := objVal.Obj.ProxyData
				if px.Revoked {
					return false, &JSException{Val: host.MakeError("TypeError", "Cannot perform 'deleteProperty' on a proxy that has been revoked")}
				}
				if px.Handler != nil {
					if trap, ok := px.Handler.Get("deleteProperty"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
						res, err := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target, keyVal})
						if err != nil {
							return false, err
						}
						return res.Truthy(), nil
					}
				}
				return deleteProperty(ctx, host, px.Target, key, keyVal)
			}
			return objVal.Obj.Delete(key), nil
		}
	case value.KindFunction:
		if objVal.Fn != nil && objVal.Fn.Props != nil {
			return objVal.Fn.Props.Delete(key), nil
		}
	}
	return true, nil
}

func defineAccessor(host Host, target value.Value, key string, fnVal value.Value, isSetter bool) {
	var o *value.Object
	switch target.Kind {
	case value.KindObject:
		o = target.Obj
	case value.KindFunction:
		if target.Fn != nil {
			if target.Fn.Props == nil && host != nil {
				target.Fn.Props = value.NewObject(host.Shapes(), host.FuncProto())
			}
			o = target.Fn.Props
		}
	}
	if o == nil {
		return
	}
	var desc value.PropDesc
	if existing := o.GetOwnDescriptor(key); existing != nil && existing.IsAccessor() {
		desc = *existing
	} else {
		desc = value.PropDesc{Enumerable: true, Configurable: true}
	}
	if isSetter {
		desc.HasSet = true
		desc.Set = fnVal
	} else {
		desc.HasGet = true
		desc.Get = fnVal
	}
	o.DefineProperty(key, desc)
}

func copyDataProperties(ctx context.Context, host Host, dst *value.Object, src value.Value, excl map[string]bool) error {
	if src.Kind == value.KindUndefined || src.Kind == value.KindNull {
		return nil
	}
	switch src.Kind {
	case value.KindObject:
		if src.Obj == nil {
			return nil
		}
		if src.Obj.ProxyData != nil {
			keysVal, err := collectIterKeys(ctx, host, src)
			if err != nil {
				return err
			}
			if keysVal.Kind == value.KindArray && keysVal.Arr != nil {
				for _, kv := range keysVal.Arr.Elements {
					k := value.PropKey(kv)
					if excl != nil && excl[k] {
						continue
					}
					v, err := getNamedProperty(ctx, host, src, k, nil, -1)
					if err != nil {
						return err
					}
					dst.Set(k, v)
				}
			}
			return nil
		}
		for _, k := range src.Obj.Keys() {
			if excl != nil && excl[k] {
				continue
			}
			v, err := getNamedProperty(ctx, host, src, k, nil, -1)
			if err != nil {
				return err
			}
			dst.Set(k, v)
		}
		for _, sym := range src.Obj.OwnSymbols() {
			if excl != nil && excl[sym.Key] {
				continue
			}
			v, err := getNamedProperty(ctx, host, src, sym.Key, nil, -1)
			if err != nil {
				return err
			}
			dst.Set(sym.Key, v)
		}
	case value.KindArray:
		if src.Arr != nil {
			for i, el := range src.Arr.Elements {
				k := fmt.Sprintf("%d", i)
				if excl != nil && excl[k] {
					continue
				}
				dst.Set(k, el)
			}
		}
	}
	return nil
}

func collectIterKeys(ctx context.Context, host Host, v value.Value) (value.Value, error) {
	var elems []value.Value
	switch v.Kind {
	case value.KindObject:
		if v.Obj != nil && v.Obj.ProxyData != nil {
			px := v.Obj.ProxyData
			if px.Revoked {
				return value.Undefined(), &JSException{Val: host.MakeError("TypeError", "Cannot perform 'ownKeys' on a proxy that has been revoked")}
			}
			if px.Handler != nil {
				if trap, ok := px.Handler.Get("ownKeys"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
					res, err := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target})
					if err != nil {
						return value.Undefined(), err
					}
					return collectIterValues(ctx, host, res)
				}
			}
			return collectIterKeys(ctx, host, px.Target)
		}
		seen := make(map[string]bool)
		for cur := v.Obj; cur != nil; cur = cur.Proto {
			if cur.ProxyData != nil {
				px := cur.ProxyData
				if px.Revoked {
					return value.Undefined(), &JSException{Val: host.MakeError("TypeError", "Cannot perform 'ownKeys' on a proxy that has been revoked")}
				}
				var pkeys value.Value
				var err error
				if px.Handler != nil {
					if trap, ok := px.Handler.Get("ownKeys"); ok && (trap.Kind == value.KindFunction || trap.Kind == value.KindNative) {
						res, cerr := host.Call(ctx, trap, value.FromObject(px.Handler), []value.Value{px.Target})
						if cerr != nil {
							return value.Undefined(), cerr
						}
						pkeys, err = collectIterValues(ctx, host, res)
					} else {
						pkeys, err = collectIterKeys(ctx, host, px.Target)
					}
				} else {
					pkeys, err = collectIterKeys(ctx, host, px.Target)
				}
				if err != nil {
					return value.Undefined(), err
				}
				if pkeys.Kind == value.KindArray && pkeys.Arr != nil {
					for _, kv := range pkeys.Arr.Elements {
						ks := kv.ToString()
						if !seen[ks] {
							seen[ks] = true
							elems = append(elems, value.FromString(ks))
						}
					}
				}
				break
			}
			for _, k := range cur.Keys() {
				if !seen[k] {
					seen[k] = true
					elems = append(elems, value.FromString(k))
				}
			}
		}
	case value.KindArray:
		if v.Arr != nil {
			for i := range v.Arr.Elements {
				elems = append(elems, value.FromString(fmt.Sprintf("%d", i)))
			}
		}
	}
	return value.FromArray(value.NewArray(elems, host.ArrayProto())), nil
}

func collectIterValues(ctx context.Context, host Host, v value.Value) (value.Value, error) {
	var elems []value.Value
	switch v.Kind {
	case value.KindArray:
		if v.Arr != nil {
			elems = make([]value.Value, len(v.Arr.Elements))
			copy(elems, v.Arr.Elements)
		}
	case value.KindString:
		for _, r := range v.Str {
			elems = append(elems, value.FromString(string(r)))
		}
	case value.KindObject:
		if v.Obj != nil {
			// Check Symbol.iterator protocol first!
			if host != nil {
				if sym := host.WellKnownSymbol("iterator"); sym != nil {
					if iterMethod, err := getNamedProperty(ctx, host, v, sym.Key, nil, -1); err == nil && (iterMethod.Kind == value.KindFunction || iterMethod.Kind == value.KindNative) {
						itObj, err := host.Call(ctx, iterMethod, v, nil)
						if err != nil {
							return value.Undefined(), err
						}
						nextFn, err := getNamedProperty(ctx, host, itObj, "next", nil, -1)
						if err != nil {
							return value.Undefined(), err
						}
						if nextFn.Kind == value.KindFunction || nextFn.Kind == value.KindNative {
							for step := 0; step < 100000; step++ {
								res, err := host.Call(ctx, nextFn, itObj, nil)
								if err != nil {
									return value.Undefined(), err
								}
								doneVal, err := getNamedProperty(ctx, host, res, "done", nil, -1)
								if err != nil {
									return value.Undefined(), err
								}
								if doneVal.Truthy() {
									break
								}
								val, err := getNamedProperty(ctx, host, res, "value", nil, -1)
								if err != nil {
									return value.Undefined(), err
								}
								elems = append(elems, val)
							}
							return value.FromArray(value.NewArray(elems, host.ArrayProto())), nil
						}
					}
				}
			}
			if v.Obj.TypedArrayData != nil {
				ta := v.Obj.TypedArrayData
				elems = make([]value.Value, ta.Length)
				for i := 0; i < ta.Length; i++ {
					elems[i] = ta.GetElement(i)
				}
			} else if v.Obj.MapData != nil {
				for _, e := range v.Obj.MapData.Entries {
					pair := value.NewArray([]value.Value{e.Key, e.Value}, host.ArrayProto())
					elems = append(elems, value.FromArray(pair))
				}
			} else if v.Obj.SetData != nil {
				elems = make([]value.Value, len(v.Obj.SetData.Items))
				copy(elems, v.Obj.SetData.Items)
			}
		}
	}
	return value.FromArray(value.NewArray(elems, host.ArrayProto())), nil
}

func bigOrZero(b *big.Int) *big.Int {
	if b == nil {
		return new(big.Int)
	}
	return b
}

func bigHostErr(host Host, name, msg string) *JSException {
	if host != nil {
		return &JSException{Val: host.MakeError(name, msg)}
	}
	return &JSException{Val: value.FromString(name + ": " + msg)}
}
