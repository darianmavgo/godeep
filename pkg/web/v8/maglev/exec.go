package maglev

import (
	"context"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Run executes a compiled Maglev function. If any speculative guard fails
// (Smi tag check, Int32 overflow, Hidden Class CheckMaps, or Polymorphic IC miss),
// it reconstructs the exact Ignition FrameState and deoptimizes into Ignition.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	g := code.Graph
	ba := g.Bytecode
	i32 := make([]int32, g.NumI32Regs)
	f64 := make([]float64, g.NumF64Regs)
	vals := make([]value.Value, g.NumValRegs)
	bools := make([]bool, g.NumBoolReg)
	all := g.AllNodes

	effThis := this
	if ba.IsArrow && fn.LexicalThis.Kind != value.KindUndefined {
		effThis = fn.LexicalThis
	}

	readVal := func(id int) value.Value {
		if id < 0 {
			return value.Undefined()
		}
		n := all[id]
		switch n.Rep {
		case RepInt32:
			return value.Smi(i32[n.Reg])
		case RepFloat64:
			return value.FromNumber(f64[n.Reg])
		case RepBool:
			return value.FromBool(bools[n.Reg])
		default:
			return vals[n.Reg]
		}
	}

	deopt := func(d *DeoptInfo) (value.Value, error) {
		if fn.Feedback != nil {
			fn.Feedback.DeoptCount++
		}
		fn.DeoptReason = d.Reason
		fn.CurrentTier = value.TierIgnition
		regs := make([]value.Value, len(d.RegNodes))
		for i, nid := range d.RegNodes {
			regs[i] = readVal(nid)
		}
		return ignition.RunFromFrame(ctx, host, fn, effThis, ignition.FrameState{
			PC:   d.BytecodePC,
			Acc:  readVal(d.AccNode),
			Regs: regs,
			Args: args,
			Env:  fn.ClosureEnv,
		})
	}

	maxPhis := 0
	for _, blk := range g.Blocks {
		if len(blk.Phis) > maxPhis {
			maxPhis = len(blk.Phis)
		}
	}
	staged := make([]value.Value, maxPhis)

	curBlk := 0
	prevBlk := -1
	backEdges := 0

	for {
		blk := g.Blocks[curBlk]

		if len(blk.Phis) > 0 {
			predIdx := 0
			for pi, pred := range blk.Preds {
				if pred == prevBlk {
					predIdx = pi
					break
				}
			}
			for i, phi := range blk.Phis {
				inIdx := predIdx
				if inIdx >= len(phi.Inputs) {
					inIdx = len(phi.Inputs) - 1
				}
				staged[i] = readVal(phi.Inputs[inIdx])
			}
			for i, phi := range blk.Phis {
				vals[phi.Reg] = staged[i]
			}
		}

		nextBlk := -1
		for _, n := range blk.Nodes {
			switch n.Op {
			case OpNop:
			case OpParam:
				idx := int(n.Imm)
				if ba.RestParam && idx == len(ba.Params)-1 {
					var rest []value.Value
					if len(args) > idx {
						rest = append([]value.Value(nil), args[idx:]...)
					}
					vals[n.Reg] = value.FromArray(value.NewArray(rest, host.ArrayProto()))
				} else if idx < len(args) {
					vals[n.Reg] = args[idx]
				} else {
					vals[n.Reg] = value.Undefined()
				}
			case OpLoadThis:
				vals[n.Reg] = effThis
			case OpConstInt32:
				i32[n.Reg] = n.Imm
			case OpConstFloat64:
				f64[n.Reg] = n.F64
			case OpConstTagged:
				vals[n.Reg] = n.ConstVal

			case OpCheckedSmiUntag:
				src := all[n.Inputs[0]]
				if src.Rep == RepInt32 {
					i32[n.Reg] = i32[src.Reg]
				} else {
					v := vals[src.Reg]
					if v.Kind != value.KindSmi {
						return deopt(n.Deopt)
					}
					i32[n.Reg] = v.Int
				}

			case OpCheckedNumberUntag:
				src := all[n.Inputs[0]]
				if src.Rep == RepInt32 {
					f64[n.Reg] = float64(i32[src.Reg])
				} else if src.Rep == RepFloat64 {
					f64[n.Reg] = f64[src.Reg]
				} else {
					v := vals[src.Reg]
					if v.Kind == value.KindSmi {
						f64[n.Reg] = float64(v.Int)
					} else if v.Kind == value.KindNumber {
						f64[n.Reg] = v.Num
					} else {
						return deopt(n.Deopt)
					}
				}

			case OpCheckMaps:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.Shape.ID != n.ShapeID {
					return deopt(n.Deopt)
				}

			case OpCheckFunction:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindFunction || v.Fn != n.CalleeTarget {
					return deopt(n.Deopt)
				}

			case OpInt32ToTagged:
				vals[n.Reg] = value.Smi(i32[all[n.Inputs[0]].Reg])
			case OpFloat64ToTagged:
				vals[n.Reg] = value.FromNumber(f64[all[n.Inputs[0]].Reg])
			case OpBoolToTagged:
				vals[n.Reg] = value.FromBool(bools[all[n.Inputs[0]].Reg])
			case OpInt32ToFloat64:
				f64[n.Reg] = float64(i32[all[n.Inputs[0]].Reg])

			case OpInt32AddWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) + int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32SubWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) - int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32MulWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) * int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32AddImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) + int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32SubImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) - int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32MulImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) * int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32NegateWithOverflow:
				v := i32[all[n.Inputs[0]].Reg]
				if v == 0 || v == math.MinInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = -v

			case OpInt32BitAnd:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] & i32[all[n.Inputs[1]].Reg]
			case OpInt32BitOr:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] | i32[all[n.Inputs[1]].Reg]
			case OpInt32BitXor:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] ^ i32[all[n.Inputs[1]].Reg]
			case OpInt32BitNot:
				i32[n.Reg] = ^i32[all[n.Inputs[0]].Reg]
			case OpInt32Shl:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] << (uint32(i32[all[n.Inputs[1]].Reg]) & 31)
			case OpInt32Shr:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] >> (uint32(i32[all[n.Inputs[1]].Reg]) & 31)
			case OpInt32UShr:
				f64[n.Reg] = float64(uint32(i32[all[n.Inputs[0]].Reg]) >> (uint32(i32[all[n.Inputs[1]].Reg]) & 31))

			case OpFloat64Add:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] + f64[all[n.Inputs[1]].Reg]
			case OpFloat64Sub:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] - f64[all[n.Inputs[1]].Reg]
			case OpFloat64Mul:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] * f64[all[n.Inputs[1]].Reg]
			case OpFloat64Div:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] / f64[all[n.Inputs[1]].Reg]
			case OpFloat64Pow:
				f64[n.Reg] = math.Pow(f64[all[n.Inputs[0]].Reg], f64[all[n.Inputs[1]].Reg])
			case OpFloat64Negate:
				f64[n.Reg] = -f64[all[n.Inputs[0]].Reg]

			case OpInt32LessThan:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] < i32[all[n.Inputs[1]].Reg]
			case OpInt32LessEqual:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] <= i32[all[n.Inputs[1]].Reg]
			case OpInt32GreaterThan:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] > i32[all[n.Inputs[1]].Reg]
			case OpInt32GreaterEqual:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] >= i32[all[n.Inputs[1]].Reg]
			case OpInt32Equal:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] == i32[all[n.Inputs[1]].Reg]
			case OpFloat64LessThan:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] < f64[all[n.Inputs[1]].Reg]
			case OpFloat64LessEqual:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] <= f64[all[n.Inputs[1]].Reg]
			case OpFloat64GreaterThan:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] > f64[all[n.Inputs[1]].Reg]
			case OpFloat64GreaterEqual:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] >= f64[all[n.Inputs[1]].Reg]
			case OpFloat64Equal:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] == f64[all[n.Inputs[1]].Reg]

			case OpLoadTaggedField:
				vals[n.Reg] = vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot]
			case OpStoreTaggedField:
				vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot] = readVal(n.Inputs[1])

			case OpLoadPolymorphicField:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindObject || v.Obj == nil {
					return deopt(n.Deopt)
				}
				sid := v.Obj.Shape.ID
				hit := false
				for i := 0; i < n.PolyCount; i++ {
					if n.PolyEntries[i].ShapeID == sid {
						slot := n.PolyEntries[i].Slot
						if slot >= 0 && slot < len(v.Obj.Slots) {
							vals[n.Reg] = v.Obj.Slots[slot]
							hit = true
						}
						break
					}
				}
				if !hit {
					return deopt(n.Deopt)
				}

			case OpStorePolymorphicField:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindObject || v.Obj == nil {
					return deopt(n.Deopt)
				}
				sid := v.Obj.Shape.ID
				hit := false
				for i := 0; i < n.PolyCount; i++ {
					if n.PolyEntries[i].ShapeID == sid {
						slot := n.PolyEntries[i].Slot
						if slot >= 0 && slot < len(v.Obj.Slots) {
							v.Obj.Slots[slot] = readVal(n.Inputs[1])
							hit = true
						}
						break
					}
				}
				if !hit {
					return deopt(n.Deopt)
				}

			case OpCreateObject:
				vals[n.Reg] = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))
			case OpCreateArray:
				elems := make([]value.Value, len(n.Inputs))
				for i, inID := range n.Inputs {
					elems[i] = readVal(inID)
				}
				vals[n.Reg] = value.FromArray(value.NewArray(elems, host.ArrayProto()))

			case OpGetKeyed:
				v, err := EvalGetKeyed(ctx, host, readVal(n.Inputs[0]), all, n.Inputs[1], i32, f64, vals, bools)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = v
			case OpSetKeyed:
				if err := EvalSetKeyed(ctx, host, readVal(n.Inputs[0]), all, n.Inputs[1], readVal(n.Inputs[2]), i32, f64, vals, bools); err != nil {
					return value.Undefined(), err
				}

			case OpLoadGlobal:
				if fn.ClosureEnv != nil {
					if v, ok := fn.ClosureEnv.Get(n.Name); ok {
						vals[n.Reg] = v
						break
					}
				}
				v, _ := host.Global().Get(n.Name)
				vals[n.Reg] = v
			case OpStoreGlobal:
				val := readVal(n.Inputs[0])
				if fn.ClosureEnv != nil {
					if _, ok := fn.ClosureEnv.Get(n.Name); ok {
						fn.ClosureEnv.Set(n.Name, val)
						break
					}
				}
				host.Global().Set(n.Name, val)
			case OpLoadClosureVar:
				if fn.ClosureEnv != nil {
					if v, ok := fn.ClosureEnv.Get(n.Name); ok {
						vals[n.Reg] = v
						break
					}
				}
				v, _ := host.Global().Get(n.Name)
				vals[n.Reg] = v
			case OpStoreClosureVar:
				val := readVal(n.Inputs[0])
				if fn.ClosureEnv != nil {
					fn.ClosureEnv.Set(n.Name, val)
				} else {
					host.Global().Set(n.Name, val)
				}

			case OpLogicalNot:
				in := all[n.Inputs[0]]
				if in.Rep == RepBool {
					bools[n.Reg] = !bools[in.Reg]
				} else {
					bools[n.Reg] = !readVal(in.ID).Truthy()
				}
			case OpTypeOf:
				vals[n.Reg] = value.FromString(readVal(n.Inputs[0]).Typeof())
			case OpToNumber:
				f64[n.Reg] = readVal(n.Inputs[0]).ToNumber()

			case OpGenericAdd:
				vals[n.Reg] = value.Add(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericSub:
				vals[n.Reg] = value.Sub(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericMul:
				vals[n.Reg] = value.Mul(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericDiv:
				vals[n.Reg] = value.Div(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericMod:
				vals[n.Reg] = value.Mod(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericPow:
				vals[n.Reg] = value.FromNumber(math.Pow(readVal(n.Inputs[0]).ToNumber(), readVal(n.Inputs[1]).ToNumber()))
			case OpGenericNegate:
				v := readVal(n.Inputs[0])
				if v.Kind == value.KindSmi && v.Int != 0 && v.Int != math.MinInt32 {
					vals[n.Reg] = value.Smi(-v.Int)
				} else {
					vals[n.Reg] = value.FromNumber(-v.ToNumber())
				}
			case OpGenericLessThan:
				bools[n.Reg] = value.LessThan(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericLessEqual:
				bools[n.Reg] = value.LessEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericGreaterThan:
				bools[n.Reg] = value.GreaterThan(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericGreaterEqual:
				bools[n.Reg] = value.GreaterEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericEqual:
				bools[n.Reg] = value.AbstractEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericStrictEqual:
				bools[n.Reg] = value.StrictEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case OpGenericLoadNamed:
				v, err := EvalLoadNamed(ctx, host, readVal(n.Inputs[0]), n.Name)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = v
			case OpGenericStoreNamed:
				if err := EvalStoreNamed(ctx, host, readVal(n.Inputs[0]), n.Name, readVal(n.Inputs[1])); err != nil {
					return value.Undefined(), err
				}

			case OpCall:
				callee := readVal(n.Inputs[0])
				callArgs := make([]value.Value, len(n.Inputs)-1)
				for i := 1; i < len(n.Inputs); i++ {
					callArgs[i-1] = readVal(n.Inputs[i])
				}
				res, err := host.Call(ctx, callee, value.Undefined(), callArgs)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = res

			case OpCallMethod:
				recv := readVal(n.Inputs[0])
				callee := readVal(n.Inputs[1])
				callArgs := make([]value.Value, len(n.Inputs)-2)
				for i := 2; i < len(n.Inputs); i++ {
					callArgs[i-2] = readVal(n.Inputs[i])
				}
				res, err := host.Call(ctx, callee, recv, callArgs)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = res

			case OpConstruct:
				callee := readVal(n.Inputs[0])
				callArgs := make([]value.Value, len(n.Inputs)-1)
				for i := 1; i < len(n.Inputs); i++ {
					callArgs[i-1] = readVal(n.Inputs[i])
				}
				res, err := host.Construct(ctx, callee, callArgs, callee)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = res

			case OpBranchIfTrue:
				in := all[n.Inputs[0]]
				var cond bool
				if in.Rep == RepBool {
					cond = bools[in.Reg]
				} else {
					cond = readVal(in.ID).Truthy()
				}
				if cond {
					nextBlk = n.TrueBlock
				} else {
					nextBlk = n.FalseBlock
				}

			case OpBranchIfNullish:
				v := readVal(n.Inputs[0])
				if v.Kind == value.KindNull || v.Kind == value.KindUndefined {
					nextBlk = n.TrueBlock
				} else {
					nextBlk = n.FalseBlock
				}

			case OpJump:
				nextBlk = n.TrueBlock

			case OpJumpLoop:
				backEdges++
				if backEdges&0xff == 0 {
					if err := ctx.Err(); err != nil {
						return value.Undefined(), err
					}
				}
				if fn.Feedback != nil {
					fn.Feedback.LoopTicks++
				}
				nextBlk = n.TrueBlock

			case OpReturn:
				return readVal(n.Inputs[0]), nil
			}
		}
		if nextBlk < 0 {
			return value.Undefined(), nil
		}
		prevBlk = curBlk
		curBlk = nextBlk
	}
}

// EvalLoadNamed performs full ECMAScript property lookup (Objects, Arrays,
// TypedArrays, Strings, Functions, Natives, Symbols, Primitives, Proxies, and
// getters), shared between Maglev and Turboshaft executors.
func EvalLoadNamed(ctx context.Context, host ignition.Host, obj value.Value, name string) (value.Value, error) {
	return ignition.EvalGetNamed(ctx, host, obj, name)
}

// EvalStoreNamed performs full ECMAScript property assignment, shared between
// Maglev and Turboshaft executors.
func EvalStoreNamed(ctx context.Context, host ignition.Host, obj value.Value, name string, val value.Value) error {
	return ignition.EvalSetNamed(ctx, host, obj, name, val)
}

// EvalGetKeyed reads obj[key] with an unboxed fast path when key is RepInt32
// and obj is a dense JS Array or TypedArray, falling back to full Ignition
// semantics for Proxies, Symbols, Strings, and prototype chains.
func EvalGetKeyed(ctx context.Context, host ignition.Host, obj value.Value, all []*Node, keyID int, i32 []int32, f64 []float64, vals []value.Value, bools []bool) (value.Value, error) {
	kn := all[keyID]
	if kn.Rep == RepInt32 {
		idx := int(i32[kn.Reg])
		switch obj.Kind {
		case value.KindArray:
			if obj.Arr != nil && idx >= 0 && idx < len(obj.Arr.Elements) {
				return obj.Arr.Elements[idx], nil
			}
		case value.KindObject:
			if obj.Obj != nil && obj.Obj.TypedArrayData != nil {
				return obj.Obj.TypedArrayData.GetElement(idx), nil
			}
		case value.KindString:
			if idx >= 0 {
				if ch, ok := value.UTF16CharAt(obj.Str, idx); ok {
					return value.FromString(ch), nil
				}
			}
		}
	}
	var kv value.Value
	switch kn.Rep {
	case RepInt32:
		kv = value.Smi(i32[kn.Reg])
	case RepFloat64:
		kv = value.FromNumber(f64[kn.Reg])
	case RepBool:
		kv = value.FromBool(bools[kn.Reg])
	default:
		kv = vals[kn.Reg]
	}
	return ignition.EvalGetKeyedSlow(ctx, host, obj, kv)
}

// EvalSetKeyed writes obj[key] = val with an unboxed fast path for Arrays and
// TypedArrays, falling back to full Ignition semantics otherwise.
func EvalSetKeyed(ctx context.Context, host ignition.Host, obj value.Value, all []*Node, keyID int, val value.Value, i32 []int32, f64 []float64, vals []value.Value, bools []bool) error {
	kn := all[keyID]
	if kn.Rep == RepInt32 {
		idx := int(i32[kn.Reg])
		switch obj.Kind {
		case value.KindArray:
			if obj.Arr != nil && !obj.Arr.Frozen && idx >= 0 {
				obj.Arr.SetIndex(idx, val)
				return nil
			}
		case value.KindObject:
			if obj.Obj != nil && obj.Obj.TypedArrayData != nil {
				obj.Obj.TypedArrayData.SetElement(idx, val)
				return nil
			}
		}
	}
	var kv value.Value
	switch kn.Rep {
	case RepInt32:
		kv = value.Smi(i32[kn.Reg])
	case RepFloat64:
		kv = value.FromNumber(f64[kn.Reg])
	case RepBool:
		kv = value.FromBool(bools[kn.Reg])
	default:
		kv = vals[kn.Reg]
	}
	return ignition.EvalSetKeyedSlow(ctx, host, obj, kv, val)
}
