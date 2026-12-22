package maglev

import (
	"context"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Run executes a compiled Maglev function. If any speculative guard fails
// (Smi tag check, Int32 overflow, or Hidden Class CheckMaps), it reconstructs
// the exact Ignition FrameState and deoptimizes seamlessly into Ignition.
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
		return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
			PC:   d.BytecodePC,
			Acc:  readVal(d.AccNode),
			Regs: regs,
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

		// Resolve loop-header Phis using which predecessor we arrived from.
		if len(blk.Phis) > 0 {
			predIdx := 0
			if prevBlk >= 0 && blk.IsLoopHeader && prevBlk >= curBlk {
				predIdx = 1
			}
			// Stage phi values before writing so parallel phis don't clobber each other.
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
				if int(n.Imm) < len(args) {
					vals[n.Reg] = args[n.Imm]
				} else {
					vals[n.Reg] = value.Undefined()
				}
			case OpConstInt32:
				i32[n.Reg] = n.Imm
			case OpConstFloat64:
				f64[n.Reg] = n.F64
			case OpConstTagged:
				vals[n.Reg] = n.ConstVal

			case OpCheckedSmiUntag:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindSmi {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = v.Int

			case OpCheckedNumberUntag:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind == value.KindSmi {
					f64[n.Reg] = float64(v.Int)
				} else if v.Kind == value.KindNumber {
					f64[n.Reg] = v.Num
				} else {
					return deopt(n.Deopt)
				}

			case OpCheckMaps:
				v := vals[all[n.Inputs[0]].Reg]
				if v.Kind != value.KindObject || v.Obj == nil || v.Obj.Shape.ID != n.ShapeID || v.Obj.HasAccessors || v.Obj.Deleted != nil {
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
				a := int64(i32[all[n.Inputs[0]].Reg])
				b := int64(i32[all[n.Inputs[1]].Reg])
				s := a + b
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32SubWithOverflow:
				a := int64(i32[all[n.Inputs[0]].Reg])
				b := int64(i32[all[n.Inputs[1]].Reg])
				s := a - b
				if s < math.MinInt32 || s > math.MaxInt32 {
					return deopt(n.Deopt)
				}
				i32[n.Reg] = int32(s)

			case OpInt32MulWithOverflow:
				a := int64(i32[all[n.Inputs[0]].Reg])
				b := int64(i32[all[n.Inputs[1]].Reg])
				s := a * b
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

			case OpFloat64Add:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] + f64[all[n.Inputs[1]].Reg]
			case OpFloat64Sub:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] - f64[all[n.Inputs[1]].Reg]
			case OpFloat64Mul:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] * f64[all[n.Inputs[1]].Reg]
			case OpFloat64Div:
				f64[n.Reg] = f64[all[n.Inputs[0]].Reg] / f64[all[n.Inputs[1]].Reg]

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

			case OpLoadTaggedField:
				vals[n.Reg] = vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot]
			case OpStoreTaggedField:
				vals[all[n.Inputs[0]].Reg].Obj.Slots[n.Slot] = vals[all[n.Inputs[1]].Reg]

			case OpGenericAdd:
				vals[n.Reg] = value.Add(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericSub:
				vals[n.Reg] = value.Sub(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericMul:
				vals[n.Reg] = value.Mul(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericDiv:
				vals[n.Reg] = value.Div(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericMod:
				vals[n.Reg] = value.Mod(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericLessThan:
				bools[n.Reg] = value.LessThan(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericLessEqual:
				bools[n.Reg] = value.LessEqual(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericEqual:
				bools[n.Reg] = value.StrictEqual(vals[all[n.Inputs[0]].Reg], vals[all[n.Inputs[1]].Reg])
			case OpGenericLoadNamed:
				o := vals[all[n.Inputs[0]].Reg]
				if o.Kind == value.KindObject && o.Obj != nil {
					v, _ := o.Obj.Get(n.Name)
					vals[n.Reg] = v
				} else {
					vals[n.Reg] = value.Undefined()
				}
			case OpGenericStoreNamed:
				o := vals[all[n.Inputs[0]].Reg]
				if o.Kind == value.KindObject && o.Obj != nil {
					o.Obj.Set(n.Name, vals[all[n.Inputs[1]].Reg])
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
				val := vals[all[n.Inputs[0]].Reg]
				if fn.ClosureEnv != nil && fn.ClosureEnv.Has(n.Name) {
					fn.ClosureEnv.Set(n.Name, val)
					break
				}
				host.Global().Set(n.Name, val)
			case OpCreateObject:
				vals[n.Reg] = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))
			case OpCall:
				callee := vals[all[n.Inputs[0]].Reg]
				callArgs := make([]value.Value, len(n.Inputs)-1)
				for i := 1; i < len(n.Inputs); i++ {
					callArgs[i-1] = vals[all[n.Inputs[i]].Reg]
				}
				res, err := host.Call(ctx, callee, value.Undefined(), callArgs)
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
				return vals[all[n.Inputs[0]].Reg], nil
			}
		}
		if nextBlk < 0 {
			return value.Undefined(), nil
		}
		prevBlk = curBlk
		curBlk = nextBlk
	}
}
