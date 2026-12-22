package turboshaft

import (
	"context"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

// Run executes an optimized Turboshaft function using unboxed Int32/Float64
// register banks (with unboxed loop Phis) and exact deoptimization back to
// Ignition if any speculative guard fails.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	g := code.Graph
	i32 := make([]int32, g.NumI32Regs)
	f64 := make([]float64, g.NumF64Regs)
	vals := make([]value.Value, g.NumValRegs)
	bools := make([]bool, g.NumBoolReg)
	all := g.AllNodes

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
		return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
			PC:   d.BytecodePC,
			Acc:  readVal(d.AccNode),
			Regs: regs,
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
	stagedVal := make([]value.Value, maxPhis)

	curBlk := 0
	prevBlk := -1
	backEdges := 0

	for {
		blk := g.Blocks[curBlk]

		if len(blk.Phis) > 0 {
			predIdx := 0
			if prevBlk >= 0 && blk.IsLoopHeader && prevBlk >= curBlk {
				predIdx = 1
			}
			for i, phi := range blk.Phis {
				inIdx := predIdx
				if inIdx >= len(phi.Inputs) {
					inIdx = len(phi.Inputs) - 1
				}
				src := all[phi.Inputs[inIdx]]
				if phi.Rep == maglev.RepInt32 {
					stagedI32[i] = i32[src.Reg]
				} else {
					stagedVal[i] = readVal(src.ID)
				}
			}
			for i, phi := range blk.Phis {
				if phi.Rep == maglev.RepInt32 {
					i32[phi.Reg] = stagedI32[i]
				} else {
					vals[phi.Reg] = stagedVal[i]
				}
			}
		}

		nextBlk := -1
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpNop:
			case maglev.OpParam:
				if int(n.Imm) < len(args) {
					vals[n.Reg] = args[n.Imm]
				} else {
					vals[n.Reg] = value.Undefined()
				}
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
					v := vals[src.Reg]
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
					v := vals[src.Reg]
					if v.Kind == value.KindSmi {
						f64[n.Reg] = float64(v.Int)
					} else if v.Kind == value.KindNumber {
						f64[n.Reg] = v.Num
					} else {
						return deopt(n.Deopt)
					}
				}

			case maglev.OpCheckMaps:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.Shape.ID != n.ShapeID || v.Obj.HasAccessors || v.Obj.Deleted != nil {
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

			case maglev.OpFloat64Add:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] + f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Sub:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] - f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Mul:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] * f64[all[n.Inputs[1]].Reg]
			case maglev.OpFloat64Div:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] / f64[all[n.Inputs[1]].Reg]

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

			case maglev.OpLoadTaggedField:
				vals[n.Reg] = vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot]
			case maglev.OpStoreTaggedField:
				vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot] = readVal(n.Inputs[1])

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
			case maglev.OpGenericLessThan:
				bools[n.Reg] = value.LessThan(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericLessEqual:
				bools[n.Reg] = value.LessEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericEqual:
				bools[n.Reg] = value.StrictEqual(readVal(n.Inputs[0]), readVal(n.Inputs[1]))
			case maglev.OpGenericLoadNamed:
				o := readVal(n.Inputs[0])
				if o.Kind == value.KindObject && o.Obj != nil {
					v, _ := o.Obj.Get(n.Name)
					vals[n.Reg] = v
				} else {
					vals[n.Reg] = value.Undefined()
				}
			case maglev.OpGenericStoreNamed:
				o := readVal(n.Inputs[0])
				if o.Kind == value.KindObject && o.Obj != nil {
					o.Obj.Set(n.Name, readVal(n.Inputs[1]))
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
			case maglev.OpCreateObject:
				vals[n.Reg] = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))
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
