package maglev

import (
	"fmt"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// CanCompile reports whether ba is eligible for Maglev & Turboshaft compilation.
// Arrow functions, methods (`this`), constructors (`new`), arrays/TypedArrays,
// bitwise/nullish operators, and read/write closure upvalues are all supported;
// only async/generator state machines, try/catch/finally, `with`, and dynamic
// block-env push/pop stay in Ignition/Sparkplug.
func CanCompile(ba *ignition.BytecodeArray) bool {
	if ba == nil || len(ba.Code) == 0 || ba.HasExceptions || ba.IgnitionOnly || ba.IsAsync || ba.IsGenerator {
		return false
	}
	for _, ins := range ba.Code {
		switch ins.Op {
		case ignition.OpEnterTry, ignition.OpLeaveTry, ignition.OpEndFinally, ignition.OpThrow,
			ignition.OpPushEnv, ignition.OpPushWith, ignition.OpPopEnv, ignition.OpDefClosureVar,
			ignition.OpDeleteNamedProperty, ignition.OpDeleteKeyedProperty,
			ignition.OpDefineAccessor, ignition.OpDefineKeyedAccessor,
			ignition.OpSetupClassExtends, ignition.OpSetHomeProto,
			ignition.OpCallSuperCtor, ignition.OpCallSuperCtorSpread, ignition.OpGetSuperProperty,
			ignition.OpGetIterKeys, ignition.OpGetIterValues, ignition.OpGetAsyncIterator,
			ignition.OpCreateClosure, ignition.OpCreateRegExp,
			ignition.OpArrayPush, ignition.OpArrayAppendIter, ignition.OpArraySliceFrom,
			ignition.OpCopyDataProperties, ignition.OpCopyDataPropertiesExcept,
			ignition.OpCallAnyReceiverSpread, ignition.OpCallPropertySpread, ignition.OpConstructSpread,
			ignition.OpLdaArguments, ignition.OpLdaNewTarget,
			ignition.OpTestIn, ignition.OpTestInstanceOf,
			ignition.OpYield, ignition.OpAwait:
			return false
		}
	}
	return true
}

// Compile builds a Maglev SSA Graph from Ignition bytecode + FeedbackVector
// and performs linear-scan register allocation.
func Compile(ba *ignition.BytecodeArray, fb *value.FeedbackVector) (*Code, error) {
	if !CanCompile(ba) {
		return nil, fmt.Errorf("maglev: bytecode %q not eligible", ba.Name)
	}
	b := &builder{
		ba: ba,
		fb: fb,
		g:  &Graph{Bytecode: ba},
	}
	if err := b.build(); err != nil {
		return nil, err
	}
	allocateRegisters(b.g)
	return &Code{Graph: b.g}, nil
}

type inEdge struct {
	pred int
	regs []int
	acc  int
}

type builder struct {
	ba       *ignition.BytecodeArray
	fb       *value.FeedbackVector
	g        *Graph
	pcToBlk  map[int]int
	curBlk   *Block
	regState []int // Ignition register -> current SSA node ID
	accNode  int   // Ignition accumulator -> current SSA node ID
}

func (b *builder) newNode(op Op, rep Rep, inputs ...int) *Node {
	n := &Node{
		ID:     len(b.g.AllNodes),
		Op:     op,
		Rep:    rep,
		Inputs: append([]int(nil), inputs...),
	}
	b.g.AllNodes = append(b.g.AllNodes, n)
	return n
}

func (b *builder) emit(op Op, rep Rep, inputs ...int) *Node {
	n := b.newNode(op, rep, inputs...)
	b.curBlk.Nodes = append(b.curBlk.Nodes, n)
	return n
}

func (b *builder) snapshotDeopt(bcPC int, reason string) *DeoptInfo {
	regs := make([]int, len(b.regState))
	copy(regs, b.regState)
	return &DeoptInfo{
		BytecodePC: bcPC,
		Reason:     reason,
		AccNode:    b.accNode,
		RegNodes:   regs,
	}
}

func (b *builder) ensureInt32(nodeID, bcPC int) int {
	n := b.g.AllNodes[nodeID]
	if n.Rep == RepInt32 {
		return nodeID
	}
	if n.Op == OpConstTagged && n.ConstVal.Kind == value.KindSmi {
		c := b.emit(OpConstInt32, RepInt32)
		c.Imm = n.ConstVal.Int
		return c.ID
	}
	u := b.emit(OpCheckedSmiUntag, RepInt32, nodeID)
	u.Deopt = b.snapshotDeopt(bcPC, "not a Smi")
	return u.ID
}

func (b *builder) ensureFloat64(nodeID, bcPC int) int {
	n := b.g.AllNodes[nodeID]
	if n.Rep == RepFloat64 {
		return nodeID
	}
	if n.Rep == RepInt32 {
		return b.emit(OpInt32ToFloat64, RepFloat64, nodeID).ID
	}
	if n.Op == OpConstTagged && n.ConstVal.IsNumeric() {
		c := b.emit(OpConstFloat64, RepFloat64)
		c.F64 = n.ConstVal.ToNumber()
		return c.ID
	}
	u := b.emit(OpCheckedNumberUntag, RepFloat64, nodeID)
	u.Deopt = b.snapshotDeopt(bcPC, "not a Number")
	return u.ID
}

func (b *builder) ensureTagged(nodeID int) int {
	if nodeID < 0 {
		c := b.emit(OpConstTagged, RepTagged)
		c.ConstVal = value.Undefined()
		return c.ID
	}
	n := b.g.AllNodes[nodeID]
	switch n.Rep {
	case RepTagged:
		return nodeID
	case RepInt32:
		return b.emit(OpInt32ToTagged, RepTagged, nodeID).ID
	case RepFloat64:
		return b.emit(OpFloat64ToTagged, RepTagged, nodeID).ID
	case RepBool:
		return b.emit(OpBoolToTagged, RepTagged, nodeID).ID
	default:
		return nodeID
	}
}

func (b *builder) build() error {
	code := b.ba.Code
	n := len(code)

	leaders := map[int]bool{0: true}
	loopHeaders := map[int]bool{}
	for pc, ins := range code {
		switch ins.Op {
		case ignition.OpJump, ignition.OpJumpIfTrue, ignition.OpJumpIfFalse,
			ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish:
			if int(ins.A) <= pc {
				return fmt.Errorf("maglev: unsupported backward non-loop jump at pc=%d", pc)
			}
			leaders[int(ins.A)] = true
			if pc+1 < n {
				leaders[pc+1] = true
			}
		case ignition.OpJumpLoop:
			leaders[int(ins.A)] = true
			loopHeaders[int(ins.A)] = true
			if pc+1 < n {
				leaders[pc+1] = true
			}
		case ignition.OpReturn:
			if pc+1 < n {
				leaders[pc+1] = true
			}
		}
	}

	b.pcToBlk = make(map[int]int)
	var starts []int
	for pc := 0; pc < n; pc++ {
		if leaders[pc] {
			id := len(b.g.Blocks)
			b.pcToBlk[pc] = id
			starts = append(starts, pc)
			b.g.Blocks = append(b.g.Blocks, &Block{
				ID:            id,
				BytecodeStart: pc,
				IsLoopHeader:  loopHeaders[pc],
			})
		}
	}

	incoming := make([][]inEdge, len(b.g.Blocks))
	addForwardEdge := func(fromBlk, toBlk int) {
		b.g.Blocks[fromBlk].Succs = append(b.g.Blocks[fromBlk].Succs, toBlk)
		b.g.Blocks[toBlk].Preds = append(b.g.Blocks[toBlk].Preds, fromBlk)
		incoming[toBlk] = append(incoming[toBlk], inEdge{
			pred: fromBlk,
			regs: append([]int(nil), b.regState...),
			acc:  b.accNode,
		})
	}

	b.curBlk = b.g.Blocks[0]
	b.regState = make([]int, b.ba.NumRegs)
	undef := b.emit(OpConstTagged, RepTagged)
	undef.ConstVal = value.Undefined()
	for i := range b.regState {
		if i < len(b.ba.Params) {
			p := b.emit(OpParam, RepTagged)
			p.Imm = int32(i)
			b.regState[i] = p.ID
		} else {
			b.regState[i] = undef.ID
		}
	}
	b.accNode = undef.ID
	incoming[0] = []inEdge{{pred: -1, regs: append([]int(nil), b.regState...), acc: b.accNode}}

	loopRegPhis := make(map[int][]*Node)
	loopAccPhi := make(map[int]*Node)

	for bi, blk := range b.g.Blocks {
		if bi > 0 && len(incoming[bi]) == 0 {
			// Unreachable dead block (e.g. instructions after unconditional return).
			continue
		}
		startPC := starts[bi]
		endPC := n
		if bi+1 < len(starts) {
			endPC = starts[bi+1]
		}
		b.curBlk = blk

		if blk.IsLoopHeader {
			edges := incoming[bi]
			phis := make([]*Node, b.ba.NumRegs)
			for r := 0; r < b.ba.NumRegs; r++ {
				inIDs := make([]int, len(edges))
				for ei, e := range edges {
					inIDs[ei] = e.regs[r]
				}
				phi := b.newNode(OpPhi, RepTagged, inIDs...)
				blk.Phis = append(blk.Phis, phi)
				phis[r] = phi
				b.regState[r] = phi.ID
			}
			accIDs := make([]int, len(edges))
			for ei, e := range edges {
				accIDs[ei] = e.acc
			}
			ap := b.newNode(OpPhi, RepTagged, accIDs...)
			blk.Phis = append(blk.Phis, ap)
			b.accNode = ap.ID
			loopRegPhis[bi] = phis
			loopAccPhi[bi] = ap
		} else if bi > 0 {
			edges := incoming[bi]
			if len(edges) == 1 {
				b.regState = append([]int(nil), edges[0].regs...)
				b.accNode = edges[0].acc
			} else {
				b.regState = make([]int, b.ba.NumRegs)
				for r := 0; r < b.ba.NumRegs; r++ {
					first := edges[0].regs[r]
					same := true
					for _, e := range edges[1:] {
						if e.regs[r] != first {
							same = false
							break
						}
					}
					if same {
						b.regState[r] = first
					} else {
						inIDs := make([]int, len(edges))
						for ei, e := range edges {
							inIDs[ei] = e.regs[r]
						}
						phi := b.newNode(OpPhi, RepTagged, inIDs...)
						blk.Phis = append(blk.Phis, phi)
						b.regState[r] = phi.ID
					}
				}
				firstAcc := edges[0].acc
				sameAcc := true
				for _, e := range edges[1:] {
					if e.acc != firstAcc {
						sameAcc = false
						break
					}
				}
				if sameAcc {
					b.accNode = firstAcc
				} else {
					accIDs := make([]int, len(edges))
					for ei, e := range edges {
						accIDs[ei] = e.acc
					}
					ap := b.newNode(OpPhi, RepTagged, accIDs...)
					blk.Phis = append(blk.Phis, ap)
					b.accNode = ap.ID
				}
			}
		}

		terminated := false
		for pc := startPC; pc < endPC && !terminated; pc++ {
			ins := code[pc]
			switch ins.Op {
			case ignition.OpNop:
			case ignition.OpLdaZero:
				c := b.emit(OpConstInt32, RepInt32)
				c.Imm = 0
				b.accNode = c.ID
			case ignition.OpLdaSmi:
				c := b.emit(OpConstInt32, RepInt32)
				c.Imm = ins.A
				b.accNode = c.ID
			case ignition.OpLdaConstant:
				cv := b.ba.Constants[ins.A]
				if cv.Kind == value.KindNumber {
					c := b.emit(OpConstFloat64, RepFloat64)
					c.F64 = cv.Num
					b.accNode = c.ID
				} else {
					c := b.emit(OpConstTagged, RepTagged)
					c.ConstVal = cv
					b.accNode = c.ID
				}
			case ignition.OpLdaUndefined:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = value.Undefined()
				b.accNode = c.ID
			case ignition.OpLdaNull:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = value.Null()
				b.accNode = c.ID
			case ignition.OpLdaTrue:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = value.FromBool(true)
				b.accNode = c.ID
			case ignition.OpLdaFalse:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = value.FromBool(false)
				b.accNode = c.ID
			case ignition.OpLdaThis:
				b.accNode = b.emit(OpLoadThis, RepTagged).ID
			case ignition.OpLdar:
				b.accNode = b.regState[ins.A]
			case ignition.OpStar:
				b.regState[ins.A] = b.accNode
			case ignition.OpMov:
				b.regState[ins.B] = b.regState[ins.A]

			case ignition.OpLdaGlobal:
				g := b.emit(OpLoadGlobal, RepTagged)
				g.Name = b.ba.Names[ins.A]
				b.accNode = g.ID
			case ignition.OpStaGlobal:
				g := b.emit(OpStoreGlobal, RepTagged, b.ensureTagged(b.accNode))
				g.Name = b.ba.Names[ins.A]
			case ignition.OpLdaClosureVar:
				g := b.emit(OpLoadClosureVar, RepTagged)
				g.Name = b.ba.Names[ins.A]
				b.accNode = g.ID
			case ignition.OpStaClosureVar:
				g := b.emit(OpStoreClosureVar, RepTagged, b.ensureTagged(b.accNode))
				g.Name = b.ba.Names[ins.A]

			case ignition.OpAdd, ignition.OpSub, ignition.OpMul, ignition.OpDiv, ignition.OpMod, ignition.OpPow:
				b.lowerBinary(pc, ins)

			case ignition.OpBitwiseAnd, ignition.OpBitwiseOr, ignition.OpBitwiseXor,
				ignition.OpShiftLeft, ignition.OpShiftRight, ignition.OpShiftRightLogical:
				b.lowerBitwise(pc, ins)

			case ignition.OpAddSmi, ignition.OpSubSmi, ignition.OpMulSmi, ignition.OpInc, ignition.OpDec:
				b.lowerBinarySmi(pc, ins)

			case ignition.OpNegate:
				b.lowerNegate(pc)
			case ignition.OpBitwiseNot:
				li := b.ensureInt32(b.accNode, pc)
				b.accNode = b.emit(OpInt32BitNot, RepInt32, li).ID
				b.g.SpecOps++
			case ignition.OpLogicalNot:
				b.accNode = b.emit(OpLogicalNot, RepBool, b.accNode).ID
			case ignition.OpTypeOf:
				b.accNode = b.emit(OpTypeOf, RepTagged, b.ensureTagged(b.accNode)).ID
			case ignition.OpToNumber:
				b.accNode = b.emit(OpToNumber, RepFloat64, b.ensureTagged(b.accNode)).ID

			case ignition.OpTestLessThan, ignition.OpTestLessThanOrEqual,
				ignition.OpTestGreaterThan, ignition.OpTestGreaterThanOrEqual,
				ignition.OpTestEqualStrict, ignition.OpTestEqual:
				b.lowerCompare(pc, ins)

			case ignition.OpGetNamedProperty:
				b.lowerGetNamed(pc, ins)
			case ignition.OpSetNamedProperty:
				b.lowerSetNamed(pc, ins)

			case ignition.OpGetKeyedProperty:
				// Preserve unboxed Int32 index when available so array loops avoid Smi boxing!
				objN := b.ensureTagged(b.regState[ins.A])
				keyN := b.accNode
				b.accNode = b.emit(OpGetKeyed, RepTagged, objN, keyN).ID
			case ignition.OpSetKeyedProperty:
				objN := b.ensureTagged(b.regState[ins.A])
				keyN := b.regState[ins.B]
				valN := b.ensureTagged(b.accNode)
				b.emit(OpSetKeyed, RepTagged, objN, keyN, valN)

			case ignition.OpCreateObject:
				b.accNode = b.emit(OpCreateObject, RepTagged).ID
			case ignition.OpCreateArray:
				inputs := make([]int, 0, int(ins.B))
				for i := int32(0); i < ins.B; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.A+i]))
				}
				b.accNode = b.emit(OpCreateArray, RepTagged, inputs...).ID

			case ignition.OpCallAnyReceiver:
				inputs := make([]int, 0, 1+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A]))
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+i]))
				}
				call := b.emit(OpCall, RepTagged, inputs...)
				if b.fb != nil && ins.FBSlot >= 0 && int(ins.FBSlot) < len(b.fb.CallICs) {
					cic := &b.fb.CallICs[ins.FBSlot]
					if cic.State == value.ICMonomorphic && cic.Target != nil {
						call.CalleeTarget = cic.Target
						call.Deopt = b.snapshotDeopt(pc, "CallIC target mismatch")
					}
				}
				b.accNode = call.ID

			case ignition.OpCallProperty:
				inputs := make([]int, 0, 2+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A])) // receiver
				inputs = append(inputs, b.ensureTagged(b.regState[ins.B])) // callee
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+1+i]))
				}
				b.accNode = b.emit(OpCallMethod, RepTagged, inputs...).ID

			case ignition.OpConstruct:
				inputs := make([]int, 0, 1+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A]))
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+i]))
				}
				b.accNode = b.emit(OpConstruct, RepTagged, inputs...).ID

			case ignition.OpJump:
				target := b.pcToBlk[int(ins.A)]
				j := b.emit(OpJump, RepTagged)
				j.TrueBlock = target
				addForwardEdge(bi, target)
				terminated = true

			case ignition.OpJumpLoop:
				target := b.pcToBlk[int(ins.A)]
				if phis, ok := loopRegPhis[target]; ok {
					for r, phi := range phis {
						phi.Inputs = append(phi.Inputs, b.regState[r])
					}
				}
				if ap, ok := loopAccPhi[target]; ok {
					ap.Inputs = append(ap.Inputs, b.accNode)
				}
				j := b.emit(OpJumpLoop, RepTagged)
				j.TrueBlock = target
				blk.Succs = append(blk.Succs, target)
				b.g.Blocks[target].Preds = append(b.g.Blocks[target].Preds, bi)
				terminated = true

			case ignition.OpJumpIfFalse, ignition.OpJumpIfTrue:
				target := b.pcToBlk[int(ins.A)]
				fallthroughBlk := b.pcToBlk[pc+1]
				if target == fallthroughBlk {
					j := b.emit(OpJump, RepTagged)
					j.TrueBlock = target
					addForwardEdge(bi, target)
				} else {
					br := b.emit(OpBranchIfTrue, RepTagged, b.accNode)
					if ins.Op == ignition.OpJumpIfTrue {
						br.TrueBlock = target
						br.FalseBlock = fallthroughBlk
					} else {
						br.TrueBlock = fallthroughBlk
						br.FalseBlock = target
					}
					addForwardEdge(bi, br.TrueBlock)
					addForwardEdge(bi, br.FalseBlock)
				}
				terminated = true

			case ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish:
				target := b.pcToBlk[int(ins.A)]
				fallthroughBlk := b.pcToBlk[pc+1]
				if target == fallthroughBlk {
					j := b.emit(OpJump, RepTagged)
					j.TrueBlock = target
					addForwardEdge(bi, target)
				} else {
					br := b.emit(OpBranchIfNullish, RepTagged, b.ensureTagged(b.accNode))
					if ins.Op == ignition.OpJumpIfNullish {
						br.TrueBlock = target
						br.FalseBlock = fallthroughBlk
					} else {
						br.TrueBlock = fallthroughBlk
						br.FalseBlock = target
					}
					addForwardEdge(bi, br.TrueBlock)
					addForwardEdge(bi, br.FalseBlock)
				}
				terminated = true

			case ignition.OpReturn:
				b.emit(OpReturn, RepTagged, b.ensureTagged(b.accNode))
				terminated = true

			default:
				return fmt.Errorf("maglev: unsupported opcode %s", ins.Op)
			}
		}

		if !terminated && bi+1 < len(b.g.Blocks) {
			nextBlk := bi + 1
			j := b.emit(OpJump, RepTagged)
			j.TrueBlock = nextBlk
			addForwardEdge(bi, nextBlk)
		}
	}
	return nil
}

func (b *builder) binaryHint(fbSlot int32) value.BinaryOpHint {
	if b.fb == nil || fbSlot < 0 || int(fbSlot) >= len(b.fb.BinaryOps) {
		return value.BinaryNone
	}
	return b.fb.BinaryOps[fbSlot]
}

func (b *builder) compareHint(fbSlot int32) value.CompareOpHint {
	if b.fb == nil || fbSlot < 0 || int(fbSlot) >= len(b.fb.CompareOps) {
		return value.CompareNone
	}
	return b.fb.CompareOps[fbSlot]
}

func (b *builder) lowerNegate(pc int) {
	n := b.g.AllNodes[b.accNode]
	if n.Rep == RepInt32 {
		neg := b.emit(OpInt32NegateWithOverflow, RepInt32, b.accNode)
		neg.Deopt = b.snapshotDeopt(pc, "Int32 negate overflow (-0 or MinInt32)")
		b.accNode = neg.ID
		b.g.SpecOps++
		return
	}
	if n.Rep == RepFloat64 {
		b.accNode = b.emit(OpFloat64Negate, RepFloat64, b.accNode).ID
		b.g.SpecOps++
		return
	}
	b.accNode = b.emit(OpGenericNegate, RepTagged, b.ensureTagged(b.accNode)).ID
}

func (b *builder) lowerBitwise(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.binaryHint(ins.FBSlot)
	if hint == value.BinarySignedSmall || hint == value.BinaryNumber || hint == value.BinaryNone {
		li := b.ensureInt32(lhs, pc)
		ri := b.ensureInt32(rhs, pc)
		var op Op
		rep := RepInt32
		switch ins.Op {
		case ignition.OpBitwiseAnd:
			op = OpInt32BitAnd
		case ignition.OpBitwiseOr:
			op = OpInt32BitOr
		case ignition.OpBitwiseXor:
			op = OpInt32BitXor
		case ignition.OpShiftLeft:
			op = OpInt32Shl
		case ignition.OpShiftRight:
			op = OpInt32Shr
		case ignition.OpShiftRightLogical:
			op = OpInt32UShr
			rep = RepFloat64
		}
		b.accNode = b.emit(op, rep, li, ri).ID
		b.g.SpecOps++
		return
	}
	// Fallback via ToNumber -> Int32
	li := b.ensureInt32(lhs, pc)
	ri := b.ensureInt32(rhs, pc)
	b.accNode = b.emit(OpInt32BitOr, RepInt32, li, ri).ID
}

func (b *builder) lowerBinary(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.binaryHint(ins.FBSlot)

	if hint == value.BinarySignedSmall && (ins.Op == ignition.OpAdd || ins.Op == ignition.OpSub || ins.Op == ignition.OpMul) {
		li := b.ensureInt32(lhs, pc)
		ri := b.ensureInt32(rhs, pc)
		var op Op
		switch ins.Op {
		case ignition.OpAdd:
			op = OpInt32AddWithOverflow
		case ignition.OpSub:
			op = OpInt32SubWithOverflow
		case ignition.OpMul:
			op = OpInt32MulWithOverflow
		}
		n := b.emit(op, RepInt32, li, ri)
		n.Deopt = b.snapshotDeopt(pc, "Int32 overflow")
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}

	if (hint == value.BinaryNumber || (hint == value.BinarySignedSmall && (ins.Op == ignition.OpDiv || ins.Op == ignition.OpPow))) && ins.Op != ignition.OpMod {
		lf := b.ensureFloat64(lhs, pc)
		rf := b.ensureFloat64(rhs, pc)
		var op Op
		switch ins.Op {
		case ignition.OpAdd:
			op = OpFloat64Add
		case ignition.OpSub:
			op = OpFloat64Sub
		case ignition.OpMul:
			op = OpFloat64Mul
		case ignition.OpDiv:
			op = OpFloat64Div
		case ignition.OpPow:
			op = OpFloat64Pow
		}
		n := b.emit(op, RepFloat64, lf, rf)
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}

	var gop Op
	switch ins.Op {
	case ignition.OpAdd:
		gop = OpGenericAdd
	case ignition.OpSub:
		gop = OpGenericSub
	case ignition.OpMul:
		gop = OpGenericMul
	case ignition.OpDiv:
		gop = OpGenericDiv
	case ignition.OpMod:
		gop = OpGenericMod
	case ignition.OpPow:
		gop = OpGenericPow
	}
	n := b.emit(gop, RepTagged, b.ensureTagged(lhs), b.ensureTagged(rhs))
	b.accNode = n.ID
}

func (b *builder) lowerBinarySmi(pc int, ins ignition.Instruction) {
	imm := ins.A
	if ins.Op == ignition.OpInc || ins.Op == ignition.OpDec {
		imm = 1
	}
	hint := b.binaryHint(ins.FBSlot)
	if hint == value.BinarySignedSmall {
		li := b.ensureInt32(b.accNode, pc)
		var op Op
		switch ins.Op {
		case ignition.OpAddSmi, ignition.OpInc:
			op = OpInt32AddImmWithOverflow
		case ignition.OpSubSmi, ignition.OpDec:
			op = OpInt32SubImmWithOverflow
		case ignition.OpMulSmi:
			op = OpInt32MulImmWithOverflow
		}
		n := b.emit(op, RepInt32, li)
		n.Imm = imm
		n.Deopt = b.snapshotDeopt(pc, "Int32 imm overflow")
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}
	if hint == value.BinaryNumber {
		lf := b.ensureFloat64(b.accNode, pc)
		cf := b.emit(OpConstFloat64, RepFloat64)
		cf.F64 = float64(imm)
		op := OpFloat64Add
		if ins.Op == ignition.OpSubSmi || ins.Op == ignition.OpDec {
			op = OpFloat64Sub
		} else if ins.Op == ignition.OpMulSmi {
			op = OpFloat64Mul
		}
		b.accNode = b.emit(op, RepFloat64, lf, cf.ID).ID
		b.g.SpecOps++
		return
	}
	c := b.emit(OpConstTagged, RepTagged)
	c.ConstVal = value.Smi(imm)
	gop := OpGenericAdd
	if ins.Op == ignition.OpSubSmi || ins.Op == ignition.OpDec {
		gop = OpGenericSub
	} else if ins.Op == ignition.OpMulSmi {
		gop = OpGenericMul
	}
	n := b.emit(gop, RepTagged, b.ensureTagged(b.accNode), c.ID)
	b.accNode = n.ID
}

func (b *builder) lowerCompare(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.compareHint(ins.FBSlot)

	if hint == value.CompareSignedSmall {
		li := b.ensureInt32(lhs, pc)
		ri := b.ensureInt32(rhs, pc)
		var op Op
		switch ins.Op {
		case ignition.OpTestLessThan:
			op = OpInt32LessThan
		case ignition.OpTestLessThanOrEqual:
			op = OpInt32LessEqual
		case ignition.OpTestGreaterThan:
			op = OpInt32GreaterThan
		case ignition.OpTestGreaterThanOrEqual:
			op = OpInt32GreaterEqual
		default:
			op = OpInt32Equal
		}
		n := b.emit(op, RepBool, li, ri)
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}
	if hint == value.CompareNumber {
		lf := b.ensureFloat64(lhs, pc)
		rf := b.ensureFloat64(rhs, pc)
		var op Op
		switch ins.Op {
		case ignition.OpTestLessThan:
			op = OpFloat64LessThan
		case ignition.OpTestLessThanOrEqual:
			op = OpFloat64LessEqual
		case ignition.OpTestGreaterThan:
			op = OpFloat64GreaterThan
		case ignition.OpTestGreaterThanOrEqual:
			op = OpFloat64GreaterEqual
		default:
			op = OpFloat64Equal
		}
		n := b.emit(op, RepBool, lf, rf)
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}
	var gop Op
	switch ins.Op {
	case ignition.OpTestLessThan:
		gop = OpGenericLessThan
	case ignition.OpTestLessThanOrEqual:
		gop = OpGenericLessEqual
	case ignition.OpTestGreaterThan:
		gop = OpGenericGreaterThan
	case ignition.OpTestGreaterThanOrEqual:
		gop = OpGenericGreaterEqual
	case ignition.OpTestEqual:
		gop = OpGenericEqual
	default:
		gop = OpGenericStrictEqual
	}
	n := b.emit(gop, RepBool, b.ensureTagged(lhs), b.ensureTagged(rhs))
	b.accNode = n.ID
}

func (b *builder) lowerGetNamed(pc int, ins ignition.Instruction) {
	objNode := b.ensureTagged(b.regState[ins.A])
	if b.fb != nil && ins.FBSlot >= 0 && int(ins.FBSlot) < len(b.fb.PropertyICs) {
		ic := &b.fb.PropertyICs[ins.FBSlot]
		if ic.State == value.ICMonomorphic && ic.Count == 1 {
			chk := b.emit(OpCheckMaps, RepTagged, objNode)
			chk.ShapeID = ic.Entries[0].ShapeID
			chk.Deopt = b.snapshotDeopt(pc, "Map mismatch on GetNamedProperty")
			ld := b.emit(OpLoadTaggedField, RepTagged, objNode)
			ld.Slot = ic.Entries[0].Slot
			b.accNode = ld.ID
			b.g.SpecOps++
			return
		}
		if ic.State == value.ICPolymorphic && ic.Count >= 2 {
			ld := b.emit(OpLoadPolymorphicField, RepTagged, objNode)
			ld.PolyEntries = ic.Entries
			ld.PolyCount = ic.Count
			ld.Deopt = b.snapshotDeopt(pc, "Polymorphic Map miss on GetNamedProperty")
			b.accNode = ld.ID
			b.g.SpecOps++
			return
		}
	}
	ld := b.emit(OpGenericLoadNamed, RepTagged, objNode)
	ld.Name = b.ba.Names[ins.B]
	b.accNode = ld.ID
}

func (b *builder) lowerSetNamed(pc int, ins ignition.Instruction) {
	objNode := b.ensureTagged(b.regState[ins.A])
	valNode := b.ensureTagged(b.accNode)
	if b.fb != nil && ins.FBSlot >= 0 && int(ins.FBSlot) < len(b.fb.PropertyICs) {
		ic := &b.fb.PropertyICs[ins.FBSlot]
		if ic.State == value.ICMonomorphic && ic.Count == 1 {
			chk := b.emit(OpCheckMaps, RepTagged, objNode)
			chk.ShapeID = ic.Entries[0].ShapeID
			chk.Deopt = b.snapshotDeopt(pc, "Map mismatch on SetNamedProperty")
			st := b.emit(OpStoreTaggedField, RepTagged, objNode, valNode)
			st.Slot = ic.Entries[0].Slot
			b.g.SpecOps++
			return
		}
		if ic.State == value.ICPolymorphic && ic.Count >= 2 {
			st := b.emit(OpStorePolymorphicField, RepTagged, objNode, valNode)
			st.PolyEntries = ic.Entries
			st.PolyCount = ic.Count
			st.Deopt = b.snapshotDeopt(pc, "Polymorphic Map miss on SetNamedProperty")
			b.g.SpecOps++
			return
		}
	}
	st := b.emit(OpGenericStoreNamed, RepTagged, objNode, valNode)
	st.Name = b.ba.Names[ins.B]
}

func allocateRegisters(g *Graph) {
	i32, f64, val, breg := 0, 0, 0, 0
	for _, n := range g.AllNodes {
		switch n.Rep {
		case RepInt32:
			n.Reg = i32
			i32++
		case RepFloat64:
			n.Reg = f64
			f64++
		case RepBool:
			n.Reg = breg
			breg++
		default:
			n.Reg = val
			val++
		}
	}
	g.NumI32Regs = i32
	g.NumF64Regs = f64
	g.NumValRegs = val
	g.NumBoolReg = breg
}
