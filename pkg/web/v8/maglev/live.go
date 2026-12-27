package maglev

import (
	"slices"

	"godeep/pkg/web/v8/ignition"
)

// liveness has, for every instruction, a bit for each register whose value it
// or what follows it may read, and one after those for the accumulator. A frame
// that is given up on needs only those. Without this every loop would carry
// along the last value of each temporary, boxed.
type liveness struct {
	words int
	bits  []uint64
}

func (l *liveness) at(pc int) []uint64 { return l.bits[pc*l.words : (pc+1)*l.words] }

func (l *liveness) has(pc, reg int) bool { return l.at(pc)[reg>>6]>>(reg&63)&1 != 0 }

// findLive returns the liveness of ba, or nil if everything has to count as
// live: a handler may start after any instruction.
func findLive(ba *ignition.BytecodeArray) *liveness {
	if len(ba.Code) == 0 || slices.ContainsFunc(ba.Code, func(i ignition.Instruction) bool { return i.Op == ignition.OpEnterTry }) {
		return nil
	}
	acc := ba.NumRegs
	l := &liveness{words: acc>>6 + 1}
	l.bits = make([]uint64, l.words*len(ba.Code))
	cur := make([]uint64, l.words)
	set := func(r int32) { cur[r>>6] |= 1 << (r & 63) }
	clear := func(r int32) { cur[r>>6] &^= 1 << (r & 63) }
	for changed := true; changed; {
		changed = false
		for pc := len(ba.Code) - 1; pc >= 0; pc-- {
			ins := &ba.Code[pc]
			for i := range cur {
				cur[i] = 0
			}
			join := func(to int) {
				if to < len(ba.Code) {
					for i, w := range l.at(to) {
						cur[i] |= w
					}
				}
			}
			// What the instruction writes is not live before it, unless it
			// also reads that.
			usesAcc, setsAcc := true, false
			switch ins.Op {
			case ignition.OpReturn, ignition.OpThrow:
			case ignition.OpJump, ignition.OpJumpLoop:
				join(int(ins.A))
				usesAcc = false
			case ignition.OpJumpIfTrue, ignition.OpJumpIfFalse, ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish, ignition.OpJumpIfUndefined:
				join(int(ins.A))
				join(pc + 1)
			default:
				join(pc + 1)
				switch ins.Op {
				case ignition.OpNop, ignition.OpDebugger, ignition.OpCount, ignition.OpPushEnv, ignition.OpPopEnv, ignition.OpCopyEnv:
					usesAcc = false
				case ignition.OpMov:
					usesAcc = false
					clear(ins.B)
					set(ins.A)
				case ignition.OpStar:
					clear(ins.A)
				case ignition.OpLdaZero, ignition.OpLdaSmi, ignition.OpLdaConstant, ignition.OpLdaUndefined, ignition.OpLdaNull,
					ignition.OpLdaTrue, ignition.OpLdaFalse, ignition.OpLdaHole, ignition.OpLdaThis,
					ignition.OpLdaGlobal, ignition.OpLdaContext,
					ignition.OpCreateObject, ignition.OpCloneArray, ignition.OpCreateRegExp, ignition.OpCreateClosure:
					usesAcc, setsAcc = false, true
				case ignition.OpLdar, ignition.OpGetNamedProperty:
					usesAcc, setsAcc = false, true
					set(ins.A)
				case ignition.OpCreateArray:
					usesAcc, setsAcc = false, true
					for i := range ins.B {
						set(ins.A + i)
					}
				case ignition.OpCallAnyReceiver, ignition.OpConstruct:
					usesAcc, setsAcc = false, true
					set(ins.A)
					for i := range ins.C {
						set(ins.B + i)
					}
				case ignition.OpCallProperty:
					usesAcc, setsAcc = false, true
					set(ins.A)
					for i := range ins.C + 1 {
						set(ins.B + i)
					}
				case ignition.OpAddSmi, ignition.OpSubSmi, ignition.OpMulSmi, ignition.OpInc, ignition.OpDec, ignition.OpNegate,
					ignition.OpBitwiseNot, ignition.OpLogicalNot, ignition.OpTypeOf, ignition.OpToNumber, ignition.OpToNumeric,
					ignition.OpStaGlobal, ignition.OpStaContext, ignition.OpThrowIfHole:
				case ignition.OpAdd, ignition.OpSub, ignition.OpMul, ignition.OpDiv, ignition.OpMod, ignition.OpPow,
					ignition.OpBitwiseAnd, ignition.OpBitwiseOr, ignition.OpBitwiseXor,
					ignition.OpShiftLeft, ignition.OpShiftRight, ignition.OpShiftRightLogical,
					ignition.OpTestEqual, ignition.OpTestEqualStrict, ignition.OpTestLessThan, ignition.OpTestLessThanOrEqual,
					ignition.OpTestGreaterThan, ignition.OpTestGreaterThanOrEqual,
					ignition.OpSetNamedProperty, ignition.OpGetKeyedProperty:
					set(ins.A)
				case ignition.OpSetKeyedProperty:
					set(ins.A)
					set(ins.B)
				default:
					for i := range cur {
						cur[i] = ^uint64(0)
					}
				}
			}
			if usesAcc {
				set(int32(acc))
			} else if setsAcc {
				clear(int32(acc))
			}
			if old := l.at(pc); !slices.Equal(old, cur) {
				copy(old, cur)
				changed = true
			}
		}
	}
	return l
}
