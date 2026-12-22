// Package sparkplug implements Tier 1 of the V8 pipeline: a fast, single-pass,
// non-optimizing baseline compiler that lowers Ignition bytecode directly into
// fused, pre-decoded baseline operations with zero CFG/SSA overhead and exact
// bytecode-PC mapping for OSR entry.
package sparkplug

import (
	"context"
	"fmt"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// BaselineOp is a fused Sparkplug baseline operation.
type BaselineOp uint8

const (
	BaseOpFallback BaselineOp = iota // Direct 1:1 lowered Ignition instruction
	BaseOpFusedAddSmi                // regs[Dst] = regs[Src] + Smi(Imm)
	BaseOpFusedSubSmi                // regs[Dst] = regs[Src] - Smi(Imm)
	BaseOpFusedAddReg                // regs[Dst] = regs[Src] + regs[Src2]
	BaseOpFusedSubReg                // regs[Dst] = regs[Src] - regs[Src2]
	BaseOpFusedMulReg                // regs[Dst] = regs[Src] * regs[Src2]
	BaseOpFusedIncReg                // regs[Dst] = regs[Src] + 1
	BaseOpFusedLTJumpFalse           // if !(regs[Src] < regs[Src2]) { pc = Target }
	BaseOpFusedLEJumpFalse           // if !(regs[Src] <= regs[Src2]) { pc = Target }
	BaseOpFusedLoadConst             // regs[Dst] = ConstVal
	BaseOpFusedLoadSmi               // regs[Dst] = Smi(Imm)
	BaseOpJump                       // pc = Target
	BaseOpJumpLoop                   // pc = Target (back-edge)
	BaseOpReturnReg                  // return regs[Src]
	BaseOpReturnAcc                  // return acc
)

// Inst is a single pre-decoded Sparkplug baseline instruction.
type Inst struct {
	Kind       BaselineOp
	RawOp      ignition.Opcode
	BytecodePC int
	A, B, C    int32
	Dst        int32
	Target     int // resolved baseline PC for jumps
	FBSlot     int32
	ConstVal   value.Value
	Name       string
}

// Code is a Sparkplug-compiled function.
type Code struct {
	Bytecode *ignition.BytecodeArray
	Ops      []Inst
	BCPCToSP []int // maps Ignition PC -> Sparkplug PC for OSR & jump patching
	FusedCnt int   // count of peephole-fused sequences
}

// Compile performs a single linear pass over Ignition bytecode to produce
// Sparkplug baseline code (no CFG, no SSA, no speculation).
func Compile(ba *ignition.BytecodeArray) *Code {
	n := len(ba.Code)
	bcToSP := make([]int, n+1)
	for i := range bcToSP {
		bcToSP[i] = -1
	}

	// Mark jump targets so single-pass peephole fusion never merges across a label.
	isTarget := make([]bool, n+1)
	for _, ins := range ba.Code {
		switch ins.Op {
		case ignition.OpJump, ignition.OpJumpIfTrue, ignition.OpJumpIfFalse,
			ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish, ignition.OpJumpLoop, ignition.OpEnterTry:
			if int(ins.A) >= 0 && int(ins.A) <= n {
				isTarget[ins.A] = true
			}
			if ins.Op == ignition.OpEnterTry && int(ins.C) >= 0 && int(ins.C) <= n {
				isTarget[ins.C] = true
			}
		}
	}

	ops := make([]Inst, 0, n)
	fused := 0

	for i := 0; i < n; {
		spPC := len(ops)
		bcToSP[i] = spPC
		ins := ba.Code[i]

		// Single-pass peephole fusion (strictly within straight-line segments):
		// 1. LdaSmi/LdaZero + Star rD -> FusedLoadSmi
		if (ins.Op == ignition.OpLdaSmi || ins.Op == ignition.OpLdaZero) &&
			i+1 < n && !isTarget[i+1] && ba.Code[i+1].Op == ignition.OpStar {
			imm := ins.A
			if ins.Op == ignition.OpLdaZero {
				imm = 0
			}
			ops = append(ops, Inst{
				Kind:       BaseOpFusedLoadSmi,
				BytecodePC: i,
				A:          imm,
				Dst:        ba.Code[i+1].A,
			})
			bcToSP[i+1] = spPC
			fused++
			i += 2
			continue
		}

		// 2. Ldar rA + AddSmi/SubSmi/Inc + Star rD
		if ins.Op == ignition.OpLdar && i+2 < n && !isTarget[i+1] && !isTarget[i+2] &&
			ba.Code[i+2].Op == ignition.OpStar {
			mid := ba.Code[i+1]
			switch mid.Op {
			case ignition.OpAddSmi:
				ops = append(ops, Inst{
					Kind:       BaseOpFusedAddSmi,
					BytecodePC: i,
					A:          ins.A,
					B:          mid.A,
					Dst:        ba.Code[i+2].A,
					FBSlot:     mid.FBSlot,
				})
				bcToSP[i+1], bcToSP[i+2] = spPC, spPC
				fused++
				i += 3
				continue
			case ignition.OpSubSmi:
				ops = append(ops, Inst{
					Kind:       BaseOpFusedSubSmi,
					BytecodePC: i,
					A:          ins.A,
					B:          mid.A,
					Dst:        ba.Code[i+2].A,
					FBSlot:     mid.FBSlot,
				})
				bcToSP[i+1], bcToSP[i+2] = spPC, spPC
				fused++
				i += 3
				continue
			case ignition.OpInc:
				ops = append(ops, Inst{
					Kind:       BaseOpFusedIncReg,
					BytecodePC: i,
					A:          ins.A,
					Dst:        ba.Code[i+2].A,
					FBSlot:     mid.FBSlot,
				})
				bcToSP[i+1], bcToSP[i+2] = spPC, spPC
				fused++
				i += 3
				continue
			case ignition.OpAdd, ignition.OpSub, ignition.OpMul:
				// Ldar rRhs; Add rLhs (acc = regs[rLhs] + acc); Star rDst
				k := BaseOpFusedAddReg
				if mid.Op == ignition.OpSub {
					k = BaseOpFusedSubReg
				} else if mid.Op == ignition.OpMul {
					k = BaseOpFusedMulReg
				}
				ops = append(ops, Inst{
					Kind:       k,
					BytecodePC: i,
					A:          mid.A, // lhs
					B:          ins.A, // rhs
					Dst:        ba.Code[i+2].A,
					FBSlot:     mid.FBSlot,
				})
				bcToSP[i+1], bcToSP[i+2] = spPC, spPC
				fused++
				i += 3
				continue
			}
		}

		// 3. Ldar rRhs + TestLessThan/TestLessThanOrEqual rLhs + JumpIfFalse target
		if ins.Op == ignition.OpLdar && i+2 < n && !isTarget[i+1] && !isTarget[i+2] &&
			(ba.Code[i+1].Op == ignition.OpTestLessThan || ba.Code[i+1].Op == ignition.OpTestLessThanOrEqual) &&
			ba.Code[i+2].Op == ignition.OpJumpIfFalse {
			k := BaseOpFusedLTJumpFalse
			if ba.Code[i+1].Op == ignition.OpTestLessThanOrEqual {
				k = BaseOpFusedLEJumpFalse
			}
			ops = append(ops, Inst{
				Kind:       k,
				BytecodePC: i,
				A:          ba.Code[i+1].A, // lhs
				B:          ins.A,          // rhs
				C:          ba.Code[i+2].A, // bytecode jump target
				FBSlot:     ba.Code[i+1].FBSlot,
			})
			bcToSP[i+1], bcToSP[i+2] = spPC, spPC
			fused++
			i += 3
			continue
		}

		// 4. Ldar rSrc + Return -> ReturnReg
		if ins.Op == ignition.OpLdar && i+1 < n && !isTarget[i+1] && ba.Code[i+1].Op == ignition.OpReturn {
			ops = append(ops, Inst{
				Kind:       BaseOpReturnReg,
				BytecodePC: i,
				A:          ins.A,
			})
			bcToSP[i+1] = spPC
			fused++
			i += 2
			continue
		}

		// Direct 1:1 lowering with pre-decoded constant/name payload.
		op := Inst{
			Kind:       BaseOpFallback,
			RawOp:      ins.Op,
			BytecodePC: i,
			A:          ins.A,
			B:          ins.B,
			C:          ins.C,
			FBSlot:     ins.FBSlot,
		}
		switch ins.Op {
		case ignition.OpJump:
			op.Kind = BaseOpJump
		case ignition.OpJumpLoop:
			op.Kind = BaseOpJumpLoop
		case ignition.OpReturn:
			op.Kind = BaseOpReturnAcc
		case ignition.OpLdaConstant:
			op.ConstVal = ba.Constants[ins.A]
		case ignition.OpLdaGlobal, ignition.OpStaGlobal:
			op.Name = ba.Names[ins.A]
		case ignition.OpGetNamedProperty, ignition.OpSetNamedProperty:
			op.Name = ba.Names[ins.B]
		}
		ops = append(ops, op)
		i++
	}
	bcToSP[n] = len(ops)

	// Patch all jump targets from bytecode PC to Sparkplug PC.
	for i := range ops {
		switch ops[i].Kind {
		case BaseOpJump, BaseOpJumpLoop:
			ops[i].Target = bcToSP[ops[i].A]
		case BaseOpFusedLTJumpFalse, BaseOpFusedLEJumpFalse:
			ops[i].Target = bcToSP[ops[i].C]
		case BaseOpFallback:
			switch ops[i].RawOp {
			case ignition.OpJump, ignition.OpJumpIfTrue, ignition.OpJumpIfFalse, ignition.OpJumpLoop, ignition.OpEnterTry:
				ops[i].Target = bcToSP[ops[i].A]
			}
		}
	}

	return &Code{
		Bytecode: ba,
		Ops:      ops,
		BCPCToSP: bcToSP,
		FusedCnt: fused,
	}
}

// Run executes Sparkplug baseline code from PC 0.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	regs := make([]value.Value, code.Bytecode.NumRegs)
	for i := 0; i < len(code.Bytecode.Params) && i < len(args); i++ {
		regs[i] = args[i]
	}
	return RunFromPC(ctx, host, fn, code, this, 0, regs, value.Undefined())
}

// RunFromPC executes (or enters via OSR at startBCPC) Sparkplug baseline code.
func RunFromPC(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, startBCPC int, regs []value.Value, acc value.Value) (value.Value, error) {
	ops := code.Ops
	fb := fn.Feedback
	pc := 0
	if startBCPC > 0 && startBCPC < len(code.BCPCToSP) {
		pc = code.BCPCToSP[startBCPC]
	}
	backEdges := 0

	for pc < len(ops) {
		ins := ops[pc]
		pc++

		switch ins.Kind {
		case BaseOpFusedLoadSmi:
			v := value.Smi(ins.A)
			regs[ins.Dst] = v
			acc = v

		case BaseOpFusedAddSmi:
			lhs := regs[ins.A]
			if lhs.Kind == value.KindSmi {
				s := int64(lhs.Int) + int64(ins.B)
				if s >= math.MinInt32 && s <= math.MaxInt32 {
					res := value.Smi(int32(s))
					if fb != nil && ins.FBSlot >= 0 && fb.BinaryOps[ins.FBSlot] == value.BinaryNone {
						fb.BinaryOps[ins.FBSlot] = value.BinarySignedSmall
					}
					regs[ins.Dst] = res
					acc = res
					continue
				}
			}
			rhs := value.Smi(ins.B)
			res := value.Add(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedSubSmi:
			lhs := regs[ins.A]
			if lhs.Kind == value.KindSmi {
				s := int64(lhs.Int) - int64(ins.B)
				if s >= math.MinInt32 && s <= math.MaxInt32 {
					res := value.Smi(int32(s))
					if fb != nil && ins.FBSlot >= 0 && fb.BinaryOps[ins.FBSlot] == value.BinaryNone {
						fb.BinaryOps[ins.FBSlot] = value.BinarySignedSmall
					}
					regs[ins.Dst] = res
					acc = res
					continue
				}
			}
			rhs := value.Smi(ins.B)
			res := value.Sub(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedIncReg:
			lhs := regs[ins.A]
			if lhs.Kind == value.KindSmi && lhs.Int < math.MaxInt32 {
				res := value.Smi(lhs.Int + 1)
				if fb != nil && ins.FBSlot >= 0 && fb.BinaryOps[ins.FBSlot] == value.BinaryNone {
					fb.BinaryOps[ins.FBSlot] = value.BinarySignedSmall
				}
				regs[ins.Dst] = res
				acc = res
				continue
			}
			rhs := value.Smi(1)
			res := value.Add(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedAddReg:
			lhs, rhs := regs[ins.A], regs[ins.B]
			if lhs.Kind == value.KindSmi && rhs.Kind == value.KindSmi {
				s := int64(lhs.Int) + int64(rhs.Int)
				if s >= math.MinInt32 && s <= math.MaxInt32 {
					res := value.Smi(int32(s))
					if fb != nil && ins.FBSlot >= 0 && fb.BinaryOps[ins.FBSlot] == value.BinaryNone {
						fb.BinaryOps[ins.FBSlot] = value.BinarySignedSmall
					}
					regs[ins.Dst] = res
					acc = res
					continue
				}
			}
			res := value.Add(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedSubReg:
			lhs, rhs := regs[ins.A], regs[ins.B]
			res := value.Sub(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedMulReg:
			lhs, rhs := regs[ins.A], regs[ins.B]
			res := value.Mul(lhs, rhs)
			if fb != nil && ins.FBSlot >= 0 {
				fb.BinaryOps[ins.FBSlot].Record(lhs, rhs, res)
			}
			regs[ins.Dst] = res
			acc = res

		case BaseOpFusedLTJumpFalse:
			lhs, rhs := regs[ins.A], regs[ins.B]
			var cond bool
			if lhs.Kind == value.KindSmi && rhs.Kind == value.KindSmi {
				cond = lhs.Int < rhs.Int
				if fb != nil && ins.FBSlot >= 0 && fb.CompareOps[ins.FBSlot] == value.CompareNone {
					fb.CompareOps[ins.FBSlot] = value.CompareSignedSmall
				}
			} else {
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, rhs)
				}
				cond = value.LessThan(lhs, rhs)
			}
			acc = value.FromBool(cond)
			if !cond {
				pc = ins.Target
			}

		case BaseOpFusedLEJumpFalse:
			lhs, rhs := regs[ins.A], regs[ins.B]
			var cond bool
			if lhs.Kind == value.KindSmi && rhs.Kind == value.KindSmi {
				cond = lhs.Int <= rhs.Int
				if fb != nil && ins.FBSlot >= 0 && fb.CompareOps[ins.FBSlot] == value.CompareNone {
					fb.CompareOps[ins.FBSlot] = value.CompareSignedSmall
				}
			} else {
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, rhs)
				}
				cond = value.LessEqual(lhs, rhs)
			}
			acc = value.FromBool(cond)
			if !cond {
				pc = ins.Target
			}

		case BaseOpJump:
			pc = ins.Target

		case BaseOpJumpLoop:
			pc = ins.Target
			backEdges++
			if fb != nil {
				fb.LoopTicks++
			}
			if backEdges&0xff == 0 {
				if err := ctx.Err(); err != nil {
					return value.Undefined(), err
				}
			}
			if host != nil && backEdges&0x7f == 0 {
				if res, replaced, err := host.OnLoopBackEdge(ctx, fn, this, int(ins.A), regs, acc); replaced || err != nil {
					return res, err
				}
			}

		case BaseOpReturnReg:
			return regs[ins.A], nil

		case BaseOpReturnAcc:
			return acc, nil

		case BaseOpFallback:
			// Execute any non-fused Ignition op directly in baseline without
			// re-entering Ignition (except exceptions which delegate cleanly).
			switch ins.RawOp {
			case ignition.OpNop:
			case ignition.OpLdaZero:
				acc = value.Smi(0)
			case ignition.OpLdaSmi:
				acc = value.Smi(ins.A)
			case ignition.OpLdaConstant:
				acc = ins.ConstVal
			case ignition.OpLdaUndefined:
				acc = value.Undefined()
			case ignition.OpLdaNull:
				acc = value.Null()
			case ignition.OpLdaTrue:
				acc = value.FromBool(true)
			case ignition.OpLdaFalse:
				acc = value.FromBool(false)
			case ignition.OpLdaThis:
				acc = this
			case ignition.OpLdar:
				acc = regs[ins.A]
			case ignition.OpStar:
				regs[ins.A] = acc
			case ignition.OpMov:
				regs[ins.B] = regs[ins.A]
			case ignition.OpLdaGlobal:
				if fn.ClosureEnv != nil {
					if v, ok := fn.ClosureEnv.Get(ins.Name); ok {
						acc = v
						break
					}
				}
				v, _ := host.Global().Get(ins.Name)
				acc = v
			case ignition.OpStaGlobal:
				if fn.ClosureEnv != nil && fn.ClosureEnv.Has(ins.Name) {
					fn.ClosureEnv.Set(ins.Name, acc)
					break
				}
				host.Global().Set(ins.Name, acc)
			case ignition.OpAdd:
				lhs := regs[ins.A]
				res := value.Add(lhs, acc)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
				}
				acc = res
			case ignition.OpSub:
				lhs := regs[ins.A]
				res := value.Sub(lhs, acc)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
				}
				acc = res
			case ignition.OpMul:
				lhs := regs[ins.A]
				res := value.Mul(lhs, acc)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
				}
				acc = res
			case ignition.OpDiv:
				lhs := regs[ins.A]
				res := value.Div(lhs, acc)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
				}
				acc = res
			case ignition.OpMod:
				lhs := regs[ins.A]
				res := value.Mod(lhs, acc)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(lhs, acc, res)
				}
				acc = res
			case ignition.OpAddSmi:
				rhs := value.Smi(ins.A)
				res := value.Add(acc, rhs)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
				}
				acc = res
			case ignition.OpSubSmi:
				rhs := value.Smi(ins.A)
				res := value.Sub(acc, rhs)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
				}
				acc = res
			case ignition.OpMulSmi:
				rhs := value.Smi(ins.A)
				res := value.Mul(acc, rhs)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
				}
				acc = res
			case ignition.OpInc:
				rhs := value.Smi(1)
				res := value.Add(acc, rhs)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
				}
				acc = res
			case ignition.OpDec:
				rhs := value.Smi(1)
				res := value.Sub(acc, rhs)
				if fb != nil && ins.FBSlot >= 0 {
					fb.BinaryOps[ins.FBSlot].Record(acc, rhs, res)
				}
				acc = res
			case ignition.OpNegate:
				if acc.Kind == value.KindSmi && acc.Int != math.MinInt32 {
					acc = value.Smi(-acc.Int)
				} else {
					acc = value.FromNumber(-acc.ToNumber())
				}
			case ignition.OpLogicalNot:
				acc = value.FromBool(!acc.Truthy())
			case ignition.OpTestEqual:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.AbstractEqual(lhs, acc))
			case ignition.OpTestEqualStrict:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.StrictEqual(lhs, acc))
			case ignition.OpTestLessThan:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.LessThan(lhs, acc))
			case ignition.OpTestLessThanOrEqual:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.LessEqual(lhs, acc))
			case ignition.OpTestGreaterThan:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.GreaterThan(lhs, acc))
			case ignition.OpTestGreaterThanOrEqual:
				lhs := regs[ins.A]
				if fb != nil && ins.FBSlot >= 0 {
					fb.CompareOps[ins.FBSlot].Record(lhs, acc)
				}
				acc = value.FromBool(value.GreaterEqual(lhs, acc))
			case ignition.OpJumpIfTrue:
				if acc.Truthy() {
					pc = ins.Target
				}
			case ignition.OpJumpIfFalse:
				if !acc.Truthy() {
					pc = ins.Target
				}
			case ignition.OpGetNamedProperty:
				objVal := regs[ins.A]
				if objVal.Kind == value.KindObject && objVal.Obj != nil && objVal.Obj.ProxyData == nil &&
					objVal.Obj.TypedArrayData == nil && objVal.Obj.ArrayBufferData == nil && objVal.Obj.DataViewData == nil &&
					objVal.Obj.RegExpData == nil && objVal.Obj.MapData == nil && objVal.Obj.SetData == nil &&
					!objVal.Obj.HasAccessors && objVal.Obj.Descs == nil && objVal.Obj.Deleted == nil && ins.Name != "__proto__" {
					o := objVal.Obj
					if fb != nil && ins.FBSlot >= 0 {
						ic := &fb.PropertyICs[ins.FBSlot]
						if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
							acc = o.Slots[slot]
							break
						}
						if idx := o.Shape.Lookup(ins.Name); idx >= 0 && idx < len(o.Slots) {
							ic.RecordLoad(o.Shape.ID, idx)
							acc = o.Slots[idx]
							break
						}
					}
					// If property might be an inherited accessor, fall back to Ignition.
					if _, desc := o.LookupDescriptor(ins.Name); desc != nil && desc.IsAccessor() {
						return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
							PC:   ins.BytecodePC,
							Acc:  acc,
							Regs: regs,
						})
					}
					v, _ := o.Get(ins.Name)
					acc = v
				} else if objVal.Kind == value.KindArray && objVal.Arr != nil && ins.Name == "length" {
					acc = value.Smi(int32(len(objVal.Arr.Elements)))
				} else {
					return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
						PC:   ins.BytecodePC,
						Acc:  acc,
						Regs: regs,
					})
				}
			case ignition.OpSetNamedProperty:
				objVal := regs[ins.A]
				if objVal.Kind == value.KindObject && objVal.Obj != nil && objVal.Obj.ProxyData == nil &&
					objVal.Obj.TypedArrayData == nil && objVal.Obj.ArrayBufferData == nil && objVal.Obj.DataViewData == nil &&
					objVal.Obj.RegExpData == nil && objVal.Obj.MapData == nil && objVal.Obj.SetData == nil &&
					!objVal.Obj.HasAccessors && objVal.Obj.Descs == nil && objVal.Obj.Deleted == nil && ins.Name != "__proto__" {
					o := objVal.Obj
					if fb != nil && ins.FBSlot >= 0 {
						ic := &fb.PropertyICs[ins.FBSlot]
						if slot := ic.Lookup(o.Shape.ID); slot >= 0 && slot < len(o.Slots) {
							o.Slots[slot] = acc
							break
						}
						if idx := o.Shape.Lookup(ins.Name); idx >= 0 && idx < len(o.Slots) {
							o.Slots[idx] = acc
							ic.RecordLoad(o.Shape.ID, idx)
							break
						}
					}
					if _, desc := o.LookupDescriptor(ins.Name); desc != nil && desc.IsAccessor() {
						return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
							PC:   ins.BytecodePC,
							Acc:  acc,
							Regs: regs,
						})
					}
					o.Set(ins.Name, acc)
				} else {
					return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
						PC:   ins.BytecodePC,
						Acc:  acc,
						Regs: regs,
					})
				}
			default:
				// For rare ops (try/catch, calls, closures, keyed props), resume
				// Ignition cleanly at the exact bytecode PC.
				return ignition.RunFromFrame(ctx, host, fn, this, ignition.FrameState{
					PC:   ins.BytecodePC,
					Acc:  acc,
					Regs: regs,
				})
			}
		default:
			return value.Undefined(), fmt.Errorf("sparkplug: unknown baseline op %d", ins.Kind)
		}
	}
	return acc, nil
}
