package maglev

import (
	"fmt"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// CanCompile reports whether ba is eligible for Maglev compilation.
// Functions with try/catch or closures stay in Ignition/Sparkplug for now.
func CanCompile(ba *ignition.BytecodeArray) bool {
	if ba == nil || len(ba.Code) == 0 || ba.HasExceptions || ba.HasClosures || ba.NeedsEnv || ba.RestParam || ba.IsArrow || ba.IgnitionOnly {
		return false
	}
	for _, ins := range ba.Code {
		switch ins.Op {
		case ignition.OpEnterTry, ignition.OpLeaveTry, ignition.OpEndFinally, ignition.OpThrow,
			ignition.OpPushEnv, ignition.OpPopEnv, ignition.OpDefClosureVar,
			ignition.OpLdaClosureVar, ignition.OpStaClosureVar,
			ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish,
			ignition.OpDeleteNamedProperty, ignition.OpDeleteKeyedProperty,
			ignition.OpDefineAccessor, ignition.OpSetupClassExtends, ignition.OpSetHomeProto,
			ignition.OpCallSuperCtor, ignition.OpGetSuperProperty,
			ignition.OpGetIterKeys, ignition.OpGetIterValues,
			ignition.OpCreateClosure, ignition.OpCreateArray,
			ignition.OpGetKeyedProperty, ignition.OpSetKeyedProperty,
			ignition.OpConstruct, ignition.OpCallProperty, ignition.OpLdaThis:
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

type frameSnap struct {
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

// ensureInt32 returns an Int32 SSA node for nodeID, inserting CheckedSmiUntag if tagged.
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

// ensureFloat64 returns a Float64 SSA node for nodeID.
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

// ensureTagged returns a Tagged SSA node for nodeID.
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

	// 1. Identify basic block leaders and loop headers.
	leaders := map[int]bool{0: true}
	loopHeaders := map[int]bool{}
	for pc, ins := range code {
		switch ins.Op {
		case ignition.OpJump, ignition.OpJumpIfTrue, ignition.OpJumpIfFalse:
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

	// Track per-block entry/exit register states for Phi wiring.
	entryStates := make([]frameSnap, len(b.g.Blocks))
	exitStates := make([]frameSnap, len(b.g.Blocks))
	hasEntry := make([]bool, len(b.g.Blocks))

	// Initialize entry block B0 with Param and Undefined nodes.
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
	entryStates[0] = frameSnap{regs: append([]int(nil), b.regState...), acc: b.accNode}
	hasEntry[0] = true

	// Record loop-header Phis so back-edges can wire their second operand.
	loopRegPhis := make(map[int][]*Node)
	loopAccPhi := make(map[int]*Node)

	for bi, blk := range b.g.Blocks {
		startPC := starts[bi]
		endPC := n
		if bi+1 < len(starts) {
			endPC = starts[bi+1]
		}
		b.curBlk = blk

		if bi > 0 {
			if hasEntry[bi] {
				b.regState = append([]int(nil), entryStates[bi].regs...)
				b.accNode = entryStates[bi].acc
			} else if bi > 0 && len(exitStates[bi-1].regs) > 0 {
				b.regState = append([]int(nil), exitStates[bi-1].regs...)
				b.accNode = exitStates[bi-1].acc
			}
		}

		// For loop headers, create Phi nodes for every live register so loop-carried
		// mutations merge cleanly across the preheader and back-edge.
		if blk.IsLoopHeader {
			phis := make([]*Node, b.ba.NumRegs)
			for r := 0; r < b.ba.NumRegs; r++ {
				phi := b.newNode(OpPhi, RepTagged, b.regState[r])
				blk.Phis = append(blk.Phis, phi)
				phis[r] = phi
				b.regState[r] = phi.ID
			}
			ap := b.newNode(OpPhi, RepTagged, b.accNode)
			blk.Phis = append(blk.Phis, ap)
			b.accNode = ap.ID
			loopRegPhis[bi] = phis
			loopAccPhi[bi] = ap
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

			case ignition.OpAdd, ignition.OpSub, ignition.OpMul, ignition.OpDiv, ignition.OpMod:
				b.lowerBinary(pc, ins)

			case ignition.OpAddSmi, ignition.OpSubSmi, ignition.OpMulSmi, ignition.OpInc, ignition.OpDec:
				b.lowerBinarySmi(pc, ins)

			case ignition.OpTestLessThan, ignition.OpTestLessThanOrEqual,
				ignition.OpTestGreaterThan, ignition.OpTestGreaterThanOrEqual,
				ignition.OpTestEqualStrict, ignition.OpTestEqual:
				b.lowerCompare(pc, ins)

			case ignition.OpGetNamedProperty:
				b.lowerGetNamed(pc, ins)

			case ignition.OpSetNamedProperty:
				b.lowerSetNamed(pc, ins)

			case ignition.OpCreateObject:
				o := b.emit(OpCreateObject, RepTagged)
				b.accNode = o.ID

			case ignition.OpCallAnyReceiver:
				inputs := make([]int, 0, 1+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A]))
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+i]))
				}
				call := b.emit(OpCall, RepTagged, inputs...)
				b.accNode = call.ID

			case ignition.OpJump:
				target := b.pcToBlk[int(ins.A)]
				j := b.emit(OpJump, RepTagged)
				j.TrueBlock = target
				blk.Succs = append(blk.Succs, target)
				b.g.Blocks[target].Preds = append(b.g.Blocks[target].Preds, bi)
				b.propagateState(target, &entryStates[target], &hasEntry[target])
				terminated = true

			case ignition.OpJumpLoop:
				target := b.pcToBlk[int(ins.A)]
				// Wire back-edge values directly into the loop header's Phi nodes.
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
				br := b.emit(OpBranchIfTrue, RepTagged, b.accNode)
				if ins.Op == ignition.OpJumpIfTrue {
					br.TrueBlock = target
					br.FalseBlock = fallthroughBlk
				} else {
					br.TrueBlock = fallthroughBlk
					br.FalseBlock = target
				}
				blk.Succs = append(blk.Succs, br.TrueBlock, br.FalseBlock)
				b.g.Blocks[br.TrueBlock].Preds = append(b.g.Blocks[br.TrueBlock].Preds, bi)
				b.g.Blocks[br.FalseBlock].Preds = append(b.g.Blocks[br.FalseBlock].Preds, bi)
				b.propagateState(br.TrueBlock, &entryStates[br.TrueBlock], &hasEntry[br.TrueBlock])
				b.propagateState(br.FalseBlock, &entryStates[br.FalseBlock], &hasEntry[br.FalseBlock])
				terminated = true

			case ignition.OpReturn:
				b.emit(OpReturn, RepTagged, b.ensureTagged(b.accNode))
				terminated = true

			default:
				return fmt.Errorf("maglev: unsupported opcode %s", ins.Op)
			}
		}

		exitStates[bi] = frameSnap{regs: append([]int(nil), b.regState...), acc: b.accNode}

		// Implicit fallthrough to next block if not terminated.
		if !terminated && bi+1 < len(b.g.Blocks) {
			nextBlk := bi + 1
			j := b.emit(OpJump, RepTagged)
			j.TrueBlock = nextBlk
			blk.Succs = append(blk.Succs, nextBlk)
			b.g.Blocks[nextBlk].Preds = append(b.g.Blocks[nextBlk].Preds, bi)
			b.propagateState(nextBlk, &entryStates[nextBlk], &hasEntry[nextBlk])
		}
	}
	return nil
}

func (b *builder) propagateState(target int, dst *frameSnap, has *bool) {
	if !*has {
		dst.regs = append([]int(nil), b.regState...)
		dst.acc = b.accNode
		*has = true
	}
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

	if hint == value.BinaryNumber && ins.Op != ignition.OpMod {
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
	if hint == value.CompareNumber && (ins.Op == ignition.OpTestLessThan || ins.Op == ignition.OpTestLessThanOrEqual) {
		lf := b.ensureFloat64(lhs, pc)
		rf := b.ensureFloat64(rhs, pc)
		op := OpFloat64LessThan
		if ins.Op == ignition.OpTestLessThanOrEqual {
			op = OpFloat64LessEqual
		}
		n := b.emit(op, RepBool, lf, rf)
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}
	gop := OpGenericEqual
	if ins.Op == ignition.OpTestLessThan {
		gop = OpGenericLessThan
	} else if ins.Op == ignition.OpTestLessThanOrEqual {
		gop = OpGenericLessEqual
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
	}
	st := b.emit(OpGenericStoreNamed, RepTagged, objNode, valNode)
	st.Name = b.ba.Names[ins.B]
}

// allocateRegisters assigns each SSA node a register slot in its Rep bank.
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
