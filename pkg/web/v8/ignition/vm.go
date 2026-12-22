package ignition

import (
	"context"
	"fmt"
	"math"

	"godeep/pkg/web/v8/value"
)

// Host provides runtime hooks from the Isolate (globals, shapes, prototypes,
// error construction, call dispatch, and OSR tier-up).
type Host interface {
	Shapes() *value.ShapeTree
	Global() *value.Object
	ArrayProto() *value.Object
	ObjectProto() *value.Object
	StringProto() *value.Object
	FuncProto() *value.Object
	MakeError(name, msg string) value.Value
	Call(ctx context.Context, callee, this value.Value, args []value.Value) (value.Value, error)
	// OnLoopBackEdge is called on JumpLoop back-edges so the Isolate can trigger
	// OSR (On-Stack Replacement) into Sparkplug/Maglev/Turboshaft.
	OnLoopBackEdge(ctx context.Context, fn *value.Function, pc int, regs []value.Value, acc value.Value) (res value.Value, replaced bool, err error)
}

// FrameState holds an Ignition register frame for deoptimization resumption
// from Maglev or Turboshaft back into Ignition at an exact bytecode PC.
type FrameState struct {
	PC   int
	Acc  value.Value
	Regs []value.Value
}

// JSException wraps a thrown JavaScript value.
type JSException struct {
	Val value.Value
}

func (e *JSException) Error() string {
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
	return RunFromFrame(ctx, host, fn, this, FrameState{PC: 0, Regs: regs})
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
	var handlers []tryHandler
	var pendingStack []pendingCompletion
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
		case OpLdar:
			acc = regs[ins.A]
		case OpStar:
			regs[ins.A] = acc
		case OpMov:
			regs[ins.B] = regs[ins.A]

		case OpPushEnv:
			env = value.NewEnv(env)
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
			if env != nil {
				if v, ok := env.Get(name); ok {
					acc = v
					break
				}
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
			if env != nil && env.Has(name) {
				env.Set(name, acc)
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
			res := value.Add(lhs, acc)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpSub:
			lhs := regs[ins.A]
			res := value.Sub(lhs, acc)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpMul:
			lhs := regs[ins.A]
			res := value.Mul(lhs, acc)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpDiv:
			lhs := regs[ins.A]
			res := value.Div(lhs, acc)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpMod:
			lhs := regs[ins.A]
			res := value.Mod(lhs, acc)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpPow:
			lhs := regs[ins.A]
			res := value.FromNumber(math.Pow(lhs.ToNumber(), acc.ToNumber()))
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseAnd:
			lhs := regs[ins.A]
			res := value.Smi(lhs.ToInt32() & acc.ToInt32())
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseOr:
			lhs := regs[ins.A]
			res := value.Smi(lhs.ToInt32() | acc.ToInt32())
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpBitwiseXor:
			lhs := regs[ins.A]
			res := value.Smi(lhs.ToInt32() ^ acc.ToInt32())
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftLeft:
			lhs := regs[ins.A]
			res := value.Smi(lhs.ToInt32() << (acc.ToUint32() & 31))
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftRight:
			lhs := regs[ins.A]
			res := value.Smi(lhs.ToInt32() >> (acc.ToUint32() & 31))
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res
		case OpShiftRightLogical:
			lhs := regs[ins.A]
			res := value.FromInt64(int64(lhs.ToUint32() >> (acc.ToUint32() & 31)))
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
			}
			acc = res

		case OpAddSmi:
			rhs := value.Smi(ins.A)
			res := value.Add(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpSubSmi:
			rhs := value.Smi(ins.A)
			res := value.Sub(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpMulSmi:
			rhs := value.Smi(ins.A)
			res := value.Mul(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res

		case OpInc:
			rhs := value.Smi(1)
			res := value.Add(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpDec:
			rhs := value.Smi(1)
			res := value.Sub(acc, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
			}
			acc = res
		case OpNegate:
			if acc.Kind == value.KindSmi && acc.Int != math.MinInt32 {
				acc = value.Smi(-acc.Int)
			} else {
				acc = value.FromNumber(-acc.ToNumber())
			}
		case OpBitwiseNot:
			acc = value.Smi(^acc.ToInt32())
		case OpLogicalNot:
			acc = value.FromBool(!acc.Truthy())
		case OpTypeOf:
			acc = value.FromString(acc.Typeof())
		case OpToNumber:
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
			key := regs[ins.A].ToString()
			switch acc.Kind {
			case value.KindObject:
				if acc.Obj != nil {
					_, d := acc.Obj.LookupDescriptor(key)
					acc = value.FromBool(d != nil)
				} else {
					acc = value.FromBool(false)
				}
			case value.KindArray:
				if acc.Arr != nil {
					if key == "length" {
						acc = value.FromBool(true)
					} else {
						idx := int(regs[ins.A].ToInt32())
						acc = value.FromBool(idx >= 0 && idx < len(acc.Arr.Elements))
					}
				} else {
					acc = value.FromBool(false)
				}
			default:
				acc = value.FromBool(false)
			}
		case OpTestInstanceOf:
			acc = value.FromBool(evalInstanceOf(regs[ins.A], acc, host))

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
				if res, replaced, err := host.OnLoopBackEdge(ctx, fn, pc, regs, acc); replaced || err != nil {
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
			acc = value.FromBool(deleteProperty(objVal, key))

		case OpDeleteKeyedProperty:
			objVal := regs[ins.A]
			key := acc.ToString()
			acc = value.FromBool(deleteProperty(objVal, key))

		case OpDefineAccessor:
			target := regs[ins.A]
			key := names[ins.B]
			isSetter := ins.C == 1
			defineAccessor(host, target, key, acc, isSetter)

		case OpCreateObject:
			acc = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))

		case OpCreateArray:
			elems := make([]value.Value, ins.B)
			copy(elems, regs[ins.A:ins.A+ins.B])
			acc = value.FromArray(value.NewArray(elems, host.ArrayProto()))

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
				Bytecode:    subBA,
				Feedback:    value.NewFeedbackVector(subBA.NumBinaryFB, subBA.NumCompareFB, subBA.NumPropFB, subBA.NumCallFB),
				ClosureEnv:  env,
				Proto:       childProto,
				Props:       value.NewObject(host.Shapes(), host.FuncProto()),
				IsArrow:     subBA.IsArrow,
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
					if supVal.Kind == value.KindFunction && supVal.Fn != nil {
						if supVal.Fn.Proto != nil {
							clsVal.Fn.Proto.Proto = supVal.Fn.Proto
						}
						if supVal.Fn.Props != nil {
							clsVal.Fn.Props.Proto = supVal.Fn.Props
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

		case OpCallSuperCtor:
			if fn.SuperCtor.Kind != value.KindFunction && fn.SuperCtor.Kind != value.KindNative {
				err := &JSException{Val: host.MakeError("TypeError", "super is not a constructor")}
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			callArgs := regs[ins.A : ins.A+ins.B]
			res, err := host.Call(ctx, fn.SuperCtor, this, callArgs)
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
			acc = collectIterKeys(host, acc)

		case OpGetIterValues:
			acc = collectIterValues(host, acc)

		case OpCallAnyReceiver:
			callee := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 && callee.Kind == value.KindFunction {
				fb.CallICs[ins.FBSlot].Record(callee.Fn)
			}
			callArgs := regs[ins.B : ins.B+ins.C]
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

		case OpConstruct:
			callee := regs[ins.A]
			callArgs := regs[ins.B : ins.B+ins.C]
			if callee.Kind != value.KindFunction && callee.Kind != value.KindNative {
				err := &JSException{Val: host.MakeError("TypeError", callee.ToString()+" is not a constructor")}
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			var proto *value.Object
			if callee.Kind == value.KindFunction && callee.Fn != nil {
				proto = callee.Fn.Proto
			}
			if proto == nil {
				proto = host.ObjectProto()
			}
			inst := value.FromObject(value.NewObject(host.Shapes(), proto))
			res, err := host.Call(ctx, callee, inst, callArgs)
			if err != nil {
				if nextPC, handled := handleErr(err); handled {
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			if res.Kind == value.KindObject || res.Kind == value.KindArray || res.Kind == value.KindFunction {
				acc = res
			} else {
				acc = inst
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
			return acc, nil

		default:
			return value.Undefined(), fmt.Errorf("ignition: unknown opcode %d at pc %d", ins.Op, pc-1)
		}
	}
	return acc, nil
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

func evalInstanceOf(lhs, rhs value.Value, host Host) bool {
	if rhs.Kind != value.KindFunction || rhs.Fn == nil || rhs.Fn.Proto == nil {
		return false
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
		return false
	}
	for p := start; p != nil; p = p.Proto {
		if p == target {
			return true
		}
	}
	return false
}

func lookupOnProtoWithReceiver(ctx context.Context, host Host, startProto *value.Object, recv value.Value, key string) (value.Value, error) {
	_, desc := startProto.LookupDescriptor(key)
	if desc == nil {
		return value.Undefined(), nil
	}
	if desc.IsAccessor() {
		if desc.HasGet && (desc.Get.Kind == value.KindFunction || desc.Get.Kind == value.KindNative) {
			return host.Call(ctx, desc.Get, recv, nil)
		}
		return value.Undefined(), nil
	}
	return desc.Value, nil
}

func getNamedProperty(ctx context.Context, host Host, objVal value.Value, key string, fb *value.FeedbackVector, fbSlot int32) (value.Value, error) {
	switch objVal.Kind {
	case value.KindObject:
		o := objVal.Obj
		if o == nil {
			return value.Undefined(), nil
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
		if objVal.Arr.Proto != nil {
			return lookupOnProtoWithReceiver(ctx, host, objVal.Arr.Proto, objVal, key)
		}
		return value.Undefined(), nil

	case value.KindString:
		if key == "length" {
			return value.Smi(int32(len(objVal.Str))), nil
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
			return value.FromString(objVal.Fn.Name), nil
		}
		if key == "length" {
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
		// Check for accessor (setter) on o or its prototype chain
		if _, desc := o.LookupDescriptor(key); desc != nil && desc.IsAccessor() {
			if desc.HasSet && (desc.Set.Kind == value.KindFunction || desc.Set.Kind == value.KindNative) {
				_, err := host.Call(ctx, desc.Set, objVal, []value.Value{val})
				return err
			}
			return nil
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
		if keyVal.Kind == value.KindString {
			if keyVal.Str == "length" {
				return value.Smi(int32(len(objVal.Arr.Elements))), nil
			}
			// Check if numeric index
			n := keyVal.ToNumber()
			if !math.IsNaN(n) && math.Trunc(n) == n && n >= 0 {
				return objVal.Arr.GetIndex(int(n)), nil
			}
			return getNamedProperty(ctx, host, objVal, keyVal.Str, nil, -1)
		}
		return objVal.Arr.GetIndex(int(keyVal.ToInt32())), nil
	case value.KindObject, value.KindFunction, value.KindNative:
		return getNamedProperty(ctx, host, objVal, keyVal.ToString(), nil, -1)
	case value.KindString:
		if keyVal.Kind == value.KindString && keyVal.Str == "length" {
			return value.Smi(int32(len(objVal.Str))), nil
		}
		idx := int(keyVal.ToInt32())
		if idx >= 0 && idx < len(objVal.Str) {
			return value.FromString(objVal.Str[idx : idx+1]), nil
		}
		return value.Undefined(), nil
	default:
		return value.Undefined(), nil
	}
}

func setKeyedProperty(ctx context.Context, host Host, objVal, keyVal, val value.Value) error {
	switch objVal.Kind {
	case value.KindArray:
		if objVal.Arr != nil {
			objVal.Arr.SetIndex(int(keyVal.ToInt32()), val)
		}
		return nil
	case value.KindObject, value.KindFunction:
		return setNamedProperty(ctx, host, objVal, keyVal.ToString(), val, nil, -1)
	}
	return nil
}

func deleteProperty(objVal value.Value, key string) bool {
	switch objVal.Kind {
	case value.KindObject:
		if objVal.Obj != nil {
			return objVal.Obj.Delete(key)
		}
	case value.KindFunction:
		if objVal.Fn != nil && objVal.Fn.Props != nil {
			return objVal.Fn.Props.Delete(key)
		}
	}
	return true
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

func collectIterKeys(host Host, v value.Value) value.Value {
	var elems []value.Value
	switch v.Kind {
	case value.KindObject:
		seen := make(map[string]bool)
		for cur := v.Obj; cur != nil; cur = cur.Proto {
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
	return value.FromArray(value.NewArray(elems, host.ArrayProto()))
}

func collectIterValues(host Host, v value.Value) value.Value {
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
			if v.Obj.MapData != nil {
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
	return value.FromArray(value.NewArray(elems, host.ArrayProto()))
}
