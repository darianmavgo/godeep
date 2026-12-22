package turboshaft

import (
	"context"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

// Run executes an optimized Turboshaft function using unboxed Int32/Float64
// register banks (with unboxed Int32 & Float64 loop Phis, inlined monomorphic
// calls, and polymorphic ICs) and exact deoptimization back to Ignition if any
// speculative guard fails.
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
		case maglev.RepInt32:
			return value.Smi(i32[n.Reg])
		case maglev.RepFloat64:
			return value.FromNumber(f64[n.Reg])
		case maglev.RepBool:
			return value.FromBool(bools[n.Reg])
		default:
			return vals[n.Reg]
		}
	}

	deopt := func(d *maglev.DeoptInfo) (value.Value, error) {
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

	// Preallocate staging slices for parallel Phi resolution (zero allocs in loop!).
	maxPhis := 0
	for _, blk := range g.Blocks {
		if len(blk.Phis) > maxPhis {
			maxPhis = len(blk.Phis)
		}
	}
	stagedI32 := make([]int32, maxPhis)
	stagedF64 := make([]float64, maxPhis)
	stagedVal := make([]value.Value, maxPhis)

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
				src := all[phi.Inputs[inIdx]]
				switch phi.Rep {
				case maglev.RepInt32:
					stagedI32[i] = i32[src.Reg]
				case maglev.RepFloat64:
					if src.Rep == maglev.RepInt32 {
						stagedF64[i] = float64(i32[src.Reg])
					} else {
						stagedF64[i] = f64[src.Reg]
					}
				default:
					stagedVal[i] = readVal(src.ID)
				}
			}
			for i, phi := range blk.Phis {
				switch phi.Rep {
				case maglev.RepInt32:
					i32[phi.Reg] = stagedI32[i]
				case maglev.RepFloat64:
					f64[phi.Reg] = stagedF64[i]
				default:
					vals[phi.Reg] = stagedVal[i]
				}
			}
		}

		nextBlk := -1
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpParam:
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
			case maglev.OpLoadThis:
				vals[n.Reg] = effThis
			case maglev.OpConstInt32:
				i32[n.Reg] = n.Imm
			case maglev.OpConstFloat64:
				f64[n.Reg] = n.F64
			case maglev.OpConstTagged:
				vals[n.Reg] = n.ConstVal

			case maglev.OpCheckedSmiUntag:
				src := all[n.Inputs[0]]
				if src.Rep == maglev.RepInt32 {
					i32[n.Reg] = i32[src.Reg]
				} else {
					v := readVal(src.ID)
					if v.Kind != value.KindSmi {
						return deopt(n.Deopt)
					}
					i32[n.Reg] = v.Int
				}

			case maglev.OpCheckedNumberUntag:
				src := all[n.Inputs[0]]
				if src.Rep == maglev.RepInt32 {
					f64[n.Reg] = float64(i32[src.Reg])
				} else if src.Rep == maglev.RepFloat64 {
					f64[n.Reg] = f64[src.Reg]
				} else {
					v := readVal(src.ID)
					if v.Kind == value.KindSmi {
						f64[n.Reg] = float64(v.Int)
					} else if v.Kind == value.KindNumber {
						f64[n.Reg] = v.Num
					} else {
						return deopt(n.Deopt)
					}
				}

			case maglev.OpCheckMaps:
				v := readVal(n.Inputs[0])
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.Shape.ID != n.ShapeID || v.Obj.HasAccessors || v.Obj.Deleted != nil {
					return deopt(n.Deopt)
				}

			case maglev.OpCheckFunction:
				v := readVal(n.Inputs[0])
				if v.Kind != value.KindFunction || v.Fn != n.CalleeTarget {
					return deopt(n.Deopt)
				}

			case maglev.OpInt32ToTagged:
				vals[n.Reg] = value.Smi(i32[all[n.Inputs[0]].Reg])
			case maglev.OpFloat64ToTagged:
				vals[n.Reg] = value.FromNumber(f64[all[n.Inputs[0]].Reg])
			case maglev.OpBoolToTagged:
				vals[n.Reg] = value.FromBool(bools[all[n.Inputs[0]].Reg])
			case maglev.OpInt32ToFloat64:
				f64[n.Reg] = float64(i32[all[n.Inputs[0]].Reg])

			case maglev.OpInt32AddWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) + int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32SubWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) - int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32MulWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) * int64(i32[all[n.Inputs[1]].Reg])
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32AddImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) + int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32SubImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) - int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32MulImmWithOverflow:
				s := int64(i32[all[n.Inputs[0]].Reg]) * int64(n.Imm)
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case maglev.OpInt32NegateWithOverflow:
				v := i32[all[n.Inputs[0]].Reg]
				if v == 0 || v == math.MinInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = -v

			case maglev.OpInt32BitAnd:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] & i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32BitOr:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] | i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32BitXor:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] ^ i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32BitNot:
				i32[n.Reg] = ^i32[all[n.Inputs[0]].Reg]
			case maglev.OpInt32Shl:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] << (uint32(i32[all[n.Inputs[1]].Reg]) & 31)
			case maglev.OpInt32Shr:
				i32[n.Reg] = i32[all[n.Inputs[0]].Reg] >> (uint32(i32[all[n.Inputs[1]].Reg]) & 31)
			case maglev.OpInt32UShr:
				f64[n.Reg] = float64(uint32(i32[all[n.Inputs[0]].Reg]) >> (uint32(i32[all[n.Inputs[1]].Reg]) & 31))

			case maglev.OpFloat64Add:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] + f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Sub:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] - f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Mul:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] * f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Div:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] / f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Pow:
				f64[n.Reg] = math.Pow(f64[all[n.Inputs[0]].Reg], f64[all[n.Inputs[1]].Reg])
			case maglev.OpFloat64Negate:
				f64[n.Reg] = -f64[all[n.Inputs[0]].Reg]

			case maglev.OpInt32LessThan:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] < i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32LessEqual:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] <= i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32GreaterThan:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] > i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32GreaterEqual:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] >= i32[all[n.Inputs[1]].Reg]
			case maglev.OpInt32Equal:
				bools[n.Reg] = i32[all[n.Inputs[0]].Reg] == i32[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64LessThan:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] < f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64LessEqual:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] <= f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64GreaterThan:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] > f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64GreaterEqual:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] >= f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Equal:
				bools[n.Reg] = f64[all[n.Inputs[0]].Reg] == f64[all[n.Inputs[1]].Reg]

			case maglev.OpLoadTaggedField:
				vals[n.Reg] = readVal(n.Inputs[0]).Obj.Slots[n.Slot]
			case maglev.OpStoreTaggedField:
				readVal(n.Inputs[0]).Obj.Slots[n.Slot] = readVal(n.Inputs[1])

			case maglev.OpLoadPolymorphicField:
				v := readVal(n.Inputs[0])
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.HasAccessors || v.Obj.Deleted != nil {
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

			case maglev.OpStorePolymorphicField:
				v := readVal(n.Inputs[0])
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.HasAccessors || v.Obj.Deleted != nil {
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

			case maglev.OpCreateObject:
				vals[n.Reg] = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))
			case maglev.OpCreateArray:
				elems := make([]value.Value, len(n.Inputs))
				for i, inID := range n.Inputs {
					elems[i] = readVal(inID)
				}
				vals[n.Reg] = value.FromArray(value.NewArray(elems, host.ArrayProto()))

			case maglev.OpGetKeyed:
				v, err := maglev.EvalGetKeyed(ctx, host, readVal(n.Inputs[0]), all, n.Inputs[1], i32, f64, vals, bools)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = v
			case maglev.OpSetKeyed:
				if err := maglev.EvalSetKeyed(ctx, host, readVal(n.Inputs[0]), all, n.Inputs[1], readVal(n.Inputs[2]), i32, f64, vals, bools); err != nil {
					return value.Undefined(), err
				}

			case maglev.OpLoadGlobal:
				if fn.ClosureEnv != nil {
					if v, ok := fn.ClosureEnv.Get(n.Name); ok {
						vals[n.Reg] = v
						break
					}
				}
				v, _ := host.Global().Get(n.Name)
				vals[n.Reg] = v
			case maglev.OpStoreGlobal:
				val := readVal(n.Inputs[0])
				if fn.ClosureEnv != nil && fn.ClosureEnv.Has(n.Name) {
					fn.ClosureEnv.Set(n.Name, val)
					break
				}
				host.Global().Set(n.Name, val)
			case maglev.OpLoadClosureVar:
				if fn.ClosureEnv != nil {
					if v, ok := fn.ClosureEnv.Get(n.Name); ok {
						vals[n.Reg] = v
						break
					}
				}
				v, _ := host.Global().Get(n.Name)
				vals[n.Reg] = v
			case maglev.OpStoreClosureVar:
				val := readVal(n.Inputs[0])
				if fn.ClosureEnv != nil {
					fn.ClosureEnv.Set(n.Name, val)
				} else {
					host.Global().Set(n.Name, val)
				}

			case maglev.OpLogicalNot:
				in := all[n.Inputs[0]]
				if in.Rep == maglev.RepBool {
					bools[n.Reg] = !bools[in.Reg]
				} else {
					bools[n.Reg] = !readVal(in.ID).Truthy()
				}
			case maglev.OpTypeOf:
				vals[n.Reg] = value.FromString(readVal(n.Inputs[0]).Typeof())
			case maglev.OpToNumber:
				f64[n.Reg] = readVal(n.Inputs[0]).ToNumber()

			case maglev.OpGenericAdd:
				vals[n.Reg] = value.Add(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericSub:
				vals[n.Reg] = value.Sub(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericMul:
				vals[n.Reg] = value.Mul(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericDiv:
				vals[n.Reg] = value.Div(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericMod:
				vals[n.Reg] = value.Mod(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericPow:
				vals[n.Reg] = value.FromNumber(math.Pow(readVal(n.Inputs[0]).ToNumber(), readVal(n.Inputs[1]).ToNumber()))
			case maglev.OpGenericNegate:
				v := readVal(n.Inputs[0])
				if v.Kind == value.KindSmi && v.Int != 0 && v.Int != math.MinInt32 {
					vals[n.Reg] = value.Smi(-v.Int)
				} else {
					vals[n.Reg] = value.FromNumber(-v.ToNumber())
				}
			case maglev.OpGenericLessThan:
				bools[n.Reg] = value.LessThan(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericLessEqual:
				bools[n.Reg] = value.LessEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericGreaterThan:
				bools[n.Reg] = value.GreaterThan(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericGreaterEqual:
				bools[n.Reg] = value.GreaterEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericEqual:
				bools[n.Reg] = value.AbstractEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericStrictEqual:
				bools[n.Reg] = value.StrictEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericLoadNamed:
				v, err := maglev.EvalLoadNamed(ctx, host, readVal(n.Inputs[0]), n.Name)
				if err != nil {
					return value.Undefined(), err
				}
				vals[n.Reg] = v
			case maglev.OpGenericStoreNamed:
				if err := maglev.EvalStoreNamed(ctx, host, readVal(n.Inputs[0]), n.Name, readVal(n.Inputs[1])); err != nil {
					return value.Undefined(), err
				}

			case maglev.OpCall:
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

			case maglev.OpCallMethod:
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

			case maglev.OpConstruct:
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

			case maglev.OpBranchIfTrue:
				in := all[n.Inputs[0]]
				var cond bool
				if in.Rep == maglev.RepBool {
					cond = bools[in.Reg]
				} else {
					cond = readVal(in.ID).Truthy()
				}
				if cond {
					nextBlk = n.TrueBlock
				} else {
					nextBlk = n.FalseBlock
				}

			case maglev.OpBranchIfNullish:
				v := readVal(n.Inputs[0])
				if v.Kind == value.KindNull || v.Kind == value.KindUndefined {
					nextBlk = n.TrueBlock
				} else {
					nextBlk = n.FalseBlock
				}

			case maglev.OpJump:
				nextBlk = n.TrueBlock

			case maglev.OpJumpLoop:
				backEdges++
				if backEdges&0x3ff == 0 {
					if err := ctx.Err(); err != nil {
						return value.Undefined(), err
					}
				}
				nextBlk = n.TrueBlock

			case maglev.OpReturn:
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
