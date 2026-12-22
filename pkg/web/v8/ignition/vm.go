package ignition

import (
	"context"
	"fmt"
	"math"

	"godeep/pkg/web/v8/value"
)

// Host provides runtime hooks from the Isolate (globals, shapes, call dispatch,
// and OSR tier-up).
type Host interface {
	Shapes() *value.ShapeTree
	Global() *value.Object
	ArrayProto() *value.Object
	ObjectProto() *value.Object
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
	catchPC  int
	catchReg int32
}

// Run executes fn from bytecode PC 0 in Ignition, collecting type & IC feedback.
func Run(ctx context.Context, host Host, fn *value.Function, this value.Value, args []value.Value) (value.Value, error) {
	ba := fn.Bytecode.(*BytecodeArray)
	regs := make([]value.Value, ba.NumRegs)
	for i := 0; i < len(ba.Params) && i < len(args); i++ {
		regs[i] = args[i]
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
	var handlers []tryHandler
	backEdges := 0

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
			acc = this
		case OpLdar:
			acc = regs[ins.A]
		case OpStar:
			regs[ins.A] = acc
		case OpMov:
			regs[ins.B] = regs[ins.A]

		case OpLdaGlobal:
			name := names[ins.A]
			if fn.ClosureEnv != nil {
				if v, ok := fn.ClosureEnv.Get(name); ok {
					acc = v
					break
				}
			}
			v, _ := host.Global().Get(name)
			acc = v
		case OpStaGlobal:
			name := names[ins.A]
			host.Global().Set(name, acc)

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
			if acc.Kind == value.KindObject && acc.Obj != nil {
				_, ok := acc.Obj.Get(key)
				acc = value.FromBool(ok)
			} else {
				acc = value.FromBool(false)
			}
		case OpTestInstanceOf:
			if regs[ins.A].Kind == value.KindObject && regs[ins.A].Obj != nil && acc.Kind == value.KindFunction && acc.Fn != nil {
				found := false
				for p := regs[ins.A].Obj.Proto; p != nil; p = p.Proto {
					if p == acc.Fn.Proto {
						found = true
						break
					}
				}
				acc = value.FromBool(found)
			} else {
				acc = value.FromBool(false)
			}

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
			acc = getNamedProperty(host, objVal, key, fb, ins.FBSlot)

		case OpSetNamedProperty:
			objVal := regs[ins.A]
			key := names[ins.B]
			setNamedProperty(objVal, key, acc, fb, ins.FBSlot)

		case OpGetKeyedProperty:
			objVal := regs[ins.A]
			acc = getKeyedProperty(host, objVal, acc)

		case OpSetKeyedProperty:
			objVal := regs[ins.A]
			keyVal := regs[ins.B]
			setKeyedProperty(objVal, keyVal, acc)

		case OpCreateObject:
			acc = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))

		case OpCreateArray:
			elems := make([]value.Value, ins.B)
			copy(elems, regs[ins.A:ins.A+ins.B])
			acc = value.FromArray(value.NewArray(elems, host.ArrayProto()))

		case OpCreateClosure:
			subBA := ba.SubFuncs[ins.A]
			childFn := &value.Function{
				Name:       subBA.Name,
				Params:     subBA.Params,
				Bytecode:   subBA,
				Feedback:   value.NewFeedbackVector(subBA.NumBinaryFB, subBA.NumCompareFB, subBA.NumPropFB, subBA.NumCallFB),
				ClosureEnv: fn.ClosureEnv,
				Proto:      value.NewObject(host.Shapes(), host.ObjectProto()),
			}
			acc = value.FromFunc(childFn)

		case OpCallAnyReceiver:
			callee := regs[ins.A]
			if fb != nil && ins.FBSlot >= 0 && callee.Kind == value.KindFunction {
				fb.CallICs[ins.FBSlot].Record(callee.Fn)
			}
			callArgs := regs[ins.B : ins.B+ins.C]
			res, err := host.Call(ctx, callee, value.Undefined(), callArgs)
			if err != nil {
				if nextPC, handled := dispatchException(err, handlers, regs, &acc); handled {
					handlers = handlers[:len(handlers)-1]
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
				if nextPC, handled := dispatchException(err, handlers, regs, &acc); handled {
					handlers = handlers[:len(handlers)-1]
					pc = nextPC
					continue
				}
				return value.Undefined(), err
			}
			acc = res

		case OpConstruct:
			callee := regs[ins.A]
			callArgs := regs[ins.B : ins.B+ins.C]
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
				if nextPC, handled := dispatchException(err, handlers, regs, &acc); handled {
					handlers = handlers[:len(handlers)-1]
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
			handlers = append(handlers, tryHandler{catchPC: int(ins.A), catchReg: ins.B})
		case OpLeaveTry:
			if len(handlers) > 0 {
				handlers = handlers[:len(handlers)-1]
			}
		case OpThrow:
			err := &JSException{Val: acc}
			if nextPC, handled := dispatchException(err, handlers, regs, &acc); handled {
				handlers = handlers[:len(handlers)-1]
				pc = nextPC
				continue
			}
			return value.Undefined(), err

		case OpReturn:
			return acc, nil

		default:
			return value.Undefined(), fmt.Errorf("ignition: unknown opcode %d at pc %d", ins.Op, pc-1)
		}
	}
	return acc, nil
}

func dispatchException(err error, handlers []tryHandler, regs []value.Value, acc *value.Value) (int, bool) {
	if len(handlers) == 0 {
		return 0, false
	}
	h := handlers[len(handlers)-1]
	var thrown value.Value
	if je, ok := err.(*JSException); ok {
		thrown = je.Val
	} else {
		thrown = value.FromString(err.Error())
	}
	*acc = thrown
	if h.catchReg >= 0 && int(h.catchReg) < len(regs) {
		regs[h.catchReg] = thrown
	}
	return h.catchPC, true
}

func getNamedProperty(host Host, objVal value.Value, key string, fb *value.FeedbackVector, fbSlot int32) value.Value {
	switch objVal.Kind {
	case value.KindObject:
		o := objVal.Obj
		if o == nil {
			return value.Undefined()
		}
		// Inline cache fast path
		if fb != nil && fbSlot >= 0 {
			ic := &fb.PropertyICs[fbSlot]
			if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
				return o.Slots[slot]
			}
			if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
				ic.RecordLoad(o.Shape.ID, idx)
				return o.Slots[idx]
			}
		}
		v, _ := o.Get(key)
		return v
	case value.KindArray:
		if objVal.Arr == nil {
			return value.Undefined()
		}
		if key == "length" {
			return value.Smi(int32(len(objVal.Arr.Elements)))
		}
		if objVal.Arr.Proto != nil {
			v, _ := objVal.Arr.Proto.Get(key)
			return v
		}
		return value.Undefined()
	case value.KindString:
		if key == "length" {
			return value.Smi(int32(len(objVal.Str)))
		}
		return value.Undefined()
	case value.KindFunction:
		if objVal.Fn != nil && key == "prototype" {
			return value.FromObject(objVal.Fn.Proto)
		}
		return value.Undefined()
	default:
		return value.Undefined()
	}
}

func setNamedProperty(objVal value.Value, key string, val value.Value, fb *value.FeedbackVector, fbSlot int32) {
	if objVal.Kind == value.KindObject && objVal.Obj != nil {
		o := objVal.Obj
		if fb != nil && fbSlot >= 0 {
			ic := &fb.PropertyICs[fbSlot]
			if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
				o.Slots[slot] = val
				return
			}
			// Only record in-place updates (no Shape transition) in StoreIC.
			if idx := o.Shape.Lookup(key); idx >= 0 && idx < len(o.Slots) {
				o.Slots[idx] = val
				ic.RecordLoad(o.Shape.ID, idx)
				return
			}
		}
		o.Set(key, val)
	}
}

func getKeyedProperty(host Host, objVal, keyVal value.Value) value.Value {
	switch objVal.Kind {
	case value.KindArray:
		if objVal.Arr == nil {
			return value.Undefined()
		}
		if keyVal.Kind == value.KindSmi {
			return objVal.Arr.GetIndex(int(keyVal.Int))
		}
		if keyVal.Kind == value.KindString && keyVal.Str == "length" {
			return value.Smi(int32(len(objVal.Arr.Elements)))
		}
		return objVal.Arr.GetIndex(int(keyVal.ToInt32()))
	case value.KindObject:
		if objVal.Obj == nil {
			return value.Undefined()
		}
		v, _ := objVal.Obj.Get(keyVal.ToString())
		return v
	case value.KindString:
		idx := int(keyVal.ToInt32())
		if idx >= 0 && idx < len(objVal.Str) {
			return value.FromString(objVal.Str[idx : idx+1])
		}
		return value.Undefined()
	default:
		return value.Undefined()
	}
}

func setKeyedProperty(objVal, keyVal, val value.Value) {
	switch objVal.Kind {
	case value.KindArray:
		if objVal.Arr != nil {
			objVal.Arr.SetIndex(int(keyVal.ToInt32()), val)
		}
	case value.KindObject:
		if objVal.Obj != nil {
			objVal.Obj.Set(keyVal.ToString(), val)
		}
	}
}
