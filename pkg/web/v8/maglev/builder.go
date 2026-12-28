package maglev

import (
	"fmt"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// maxCode is the longest function worth compiling, in instructions.
const maxCode = 3000

// CanCompile reports whether ba is worth handing to Maglev and Turboshaft:
// generators and async functions stay in Ignition and Sparkplug. Compile fails for the few others that use an instruction it does
// not know.
func CanCompile(ba *ignition.BytecodeArray) bool {
	return CanCompileLoops(ba) && !ba.NoOpt
}

// CanCompileLoops is CanCompile for the loops of ba: they may do without the
// instruction that keeps the whole from being compiled.
func CanCompileLoops(ba *ignition.BytecodeArray) bool {
	return ba != nil && len(ba.Code) > 0 && len(ba.Code) <= maxCode &&
		!ba.IgnitionOnly && !ba.IsAsync && !ba.IsGenerator
}

// Compile builds a Maglev SSA graph from Ignition bytecode and its feedback.
func Compile(ba *ignition.BytecodeArray, fb *value.FeedbackVector) (*Code, error) {
	g, err := Build(ba, fb)
	if err != nil {
		return nil, err
	}
	Finalize(g)
	return &Code{Graph: g}, nil
}

// Entry is where code starts that a running function goes on in: at the head of
// a loop, inside Tries handlers.
type Entry struct{ PC, Tries int }

// Build makes the graph without readying it for execution.
func Build(ba *ignition.BytecodeArray, fb *value.FeedbackVector) (*Graph, error) {
	return BuildAt(ba, fb, nil)
}

// BuildAt is Build for code that starts at a loop, unless at is nil.
func BuildAt(ba *ignition.BytecodeArray, fb *value.FeedbackVector, at *Entry) (*Graph, error) {
	if !CanCompileLoops(ba) || at == nil && ba.NoOpt {
		return nil, fmt.Errorf("maglev: bytecode %q not eligible", ba.Name)
	}
	b := &builder{
		ba: ba,
		fb: fb,
		g:  &Graph{Bytecode: ba},
		at: at,
	}
	if err := b.build(); err != nil {
		return nil, err
	}
	return b.g, nil
}

type inEdge struct {
	pred int
	regs []int
	acc  int
	try  int
}

type builder struct {
	at       *Entry
	live     *liveness
	ba       *ignition.BytecodeArray
	fb       *value.FeedbackVector
	g        *Graph
	pcToBlk  map[int]int
	curBlk   *Block
	regState []int // Ignition register -> current SSA node ID
	accNode  int   // Ignition accumulator -> current SSA node ID
	pc       int   // of the instruction being lowered
	try      int   // how many handlers are active
}

// GetterGuess is the reason of a DeoptInfo that is only for a getter that gets inlined.
const GetterGuess = "another getter"

// call emits a call, with its target if it has always been the same.
func (b *builder) call(op Op, pc int, slot int32, inputs []int) int {
	call := b.emit(op, RepTagged, inputs...)
	call.Cold = b.ran() && slot >= 0 && int(slot) < len(b.fb.CallICs) && b.fb.CallICs[slot].State == value.ICUninitialized
	if b.fb != nil && slot >= 0 && int(slot) < len(b.fb.CallICs) {
		if ic := &b.fb.CallICs[slot]; ic.State == value.ICMonomorphic && ic.Target != nil {
			call.CalleeTarget = ic.Target
			call.Deopt = b.snapshotDeopt(pc, "CallIC target mismatch")
		}
	}
	return call.ID
}

// ran reports whether the function has run often enough in Ignition for code that
// has no feedback to be code that is hardly ever needed.
func (b *builder) ran() bool { return b.fb != nil && b.fb.InvocationCount >= 16 }

func (b *builder) newNode(op Op, rep Rep, inputs ...int) *Node {
	n := &Node{
		ID:     len(b.g.AllNodes),
		Op:     op,
		Rep:    rep,
		Inputs: append([]int(nil), inputs...),
		PC:     b.pc,
	}
	b.g.AllNodes = append(b.g.AllNodes, n)
	return n
}

func (b *builder) emit(op Op, rep Rep, inputs ...int) *Node {
	n := b.newNode(op, rep, inputs...)
	if b.try > 0 && throws(op) {
		n.Deopt = b.snapshotDeopt(b.pc, "exception")
	}
	b.curBlk.Nodes = append(b.curBlk.Nodes, n)
	return n
}

// throws reports whether op may throw an exception.
func throws(op Op) bool {
	switch op {
	case OpCreateRegExp, OpGetKeyed, OpSetKeyed, OpLoadGlobal, OpStoreGlobal, OpLoadContext, OpStoreContext,
		OpThrowIfHole, OpGetPrivate, OpSetPrivate, OpGenericUnary, OpGenericBinary, OpGenericCompare,
		OpGenericLoadNamed, OpGenericStoreNamed, OpRequireObject, OpRuntime, OpCall, OpCallMethod, OpConstruct, OpThrow:
		return true
	}
	return false
}

func (b *builder) snapshotDeopt(bcPC int, reason string) *DeoptInfo {
	regs := make([]int, len(b.regState))
	copy(regs, b.regState)
	acc := b.accNode
	if b.live != nil {
		for r := range regs {
			if !b.live.has(bcPC, r) {
				regs[r] = -1
			}
		}
		if !b.live.has(bcPC, len(regs)) {
			acc = -1
		}
	}
	return &DeoptInfo{
		BytecodePC: bcPC,
		Reason:     reason,
		AccNode:    acc,
		RegNodes:   regs,
	}
}

func (b *builder) ensureInt32(nodeID, bcPC int) int {
	n := b.g.AllNodes[nodeID]
	if n.Rep == RepInt32 {
		return nodeID
	}
	if n.Op == OpConstTagged && n.ConstVal.Kind() == value.KindSmi {
		c := b.emit(OpConstInt32, RepInt32)
		c.Imm = n.ConstVal.Int()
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
		c.ConstVal = Ref(value.Undefined())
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

	b.live = findLive(b.ba)
	leaders := map[int]bool{0: true}
	loopHeaders := map[int]bool{}
	for pc, ins := range code {
		switch ins.Op {
		case ignition.OpJump, ignition.OpJumpIfTrue, ignition.OpJumpIfFalse,
			ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish, ignition.OpJumpIfUndefined:
			if int(ins.A) <= pc {
				return fmt.Errorf("maglev: unsupported backward non-loop jump at pc=%d", pc)
			}
			leaders[int(ins.A)] = true
			if pc+1 < n {
				leaders[pc+1] = true
			}
		case ignition.OpForInNext:
			leaders[int(ins.B)], leaders[pc+1] = true, true
		case ignition.OpForOfStep:
			leaders[int(ins.B)], leaders[pc+1] = true, true
		case ignition.OpEnterTry:
			leaders[int(ins.A)] = true
		case ignition.OpJumpIfToken:
			leaders[int(ins.A)], leaders[pc+1] = true, true
		case ignition.OpJumpLoop:
			leaders[int(ins.A)] = true
			loopHeaders[int(ins.A)] = true
			if pc+1 < n {
				leaders[pc+1] = true
			}
		case ignition.OpReturn, ignition.OpThrow:
			if pc+1 < n {
				leaders[pc+1] = true
			}
		}
	}

	b.pcToBlk = make(map[int]int)
	var starts []int
	if b.at != nil && !loopHeaders[b.at.PC] {
		return fmt.Errorf("maglev: no loop at pc=%d", b.at.PC)
	}
	if loopHeaders[0] || b.at != nil {
		// The loop needs a block in front of it, which its Phis start from.
		starts = append(starts, 0)
		b.g.Blocks = append(b.g.Blocks, &Block{})
	}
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
			try:  b.try,
		})
		// A loop may be compiled for numbers that are checked before it.
		to := b.g.Blocks[toBlk]
		if l := b.curBlk.Nodes; to.IsLoopHeader && (b.fb == nil || !b.fb.NoLoopGuards) && len(l) > 0 && l[len(l)-1].Op == OpJump {
			l[len(l)-1].Deopt = b.snapshotDeopt(to.BytecodeStart, ignition.LoopGuard)
		}
	}

	b.curBlk = b.g.Blocks[0]
	b.regState = make([]int, b.ba.NumRegs)
	undef := b.emit(OpConstTagged, RepTagged)
	undef.ConstVal = Ref(value.Undefined())
	for i := range b.regState {
		if b.at != nil {
			b.regState[i] = undef.ID
			if b.live == nil || b.live.has(b.at.PC, i) {
				p := b.emit(OpEntryReg, RepTagged)
				p.Imm = int32(i)
				b.regState[i] = p.ID
			}
		} else if i < len(b.ba.Params) {
			p := b.emit(OpParam, RepTagged)
			p.Imm = int32(i)
			b.regState[i] = p.ID
		} else {
			b.regState[i] = undef.ID
		}
	}
	b.accNode = undef.ID
	incoming[0] = []inEdge{{pred: -1, regs: append([]int(nil), b.regState...), acc: b.accNode}}
	if b.at != nil {
		b.try = b.at.Tries
		incoming[0][0].try = b.try
	}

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
		b.try = incoming[bi][0].try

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
		if bi == 0 && b.at != nil {
			target := b.pcToBlk[b.at.PC]
			b.emit(OpJump, RepTagged).TrueBlock = target
			addForwardEdge(bi, target)
			terminated = true
		}
		for pc := startPC; pc < endPC && !terminated; pc++ {
			ins := code[pc]
			b.pc = pc
			switch ins.Op {
			case ignition.OpNop, ignition.OpDebugger, ignition.OpCount:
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
				if cv.Kind() == value.KindNumber {
					c := b.emit(OpConstFloat64, RepFloat64)
					c.F64 = cv.Num()
					b.accNode = c.ID
				} else {
					c := b.emit(OpConstTagged, RepTagged)
					c.ConstVal = Ref(cv)
					b.accNode = c.ID
				}
			case ignition.OpLdaUndefined:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = Ref(value.Undefined())
				b.accNode = c.ID
			case ignition.OpLdaNull:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = Ref(value.Null())
				b.accNode = c.ID
			case ignition.OpLdaTrue:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = Ref(value.FromBool(true))
				b.accNode = c.ID
			case ignition.OpLdaFalse:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = Ref(value.FromBool(false))
				b.accNode = c.ID
			case ignition.OpLdaHole:
				c := b.emit(OpConstTagged, RepTagged)
				c.ConstVal = Ref(value.Hole())
				b.accNode = c.ID
			case ignition.OpLdaThis:
				b.accNode = b.emit(OpLoadThis, RepTagged).ID
			case ignition.OpLdar:
				b.accNode = b.regState[ins.A]
			case ignition.OpStar:
				b.regState[ins.A] = b.accNode
			case ignition.OpMov:
				b.regState[ins.B] = b.regState[ins.A]

			case ignition.OpThrowIfHole:
				if x := b.g.AllNodes[b.accNode]; x.Rep == RepTagged {
					c := b.emit(OpThrowIfHole, RepTagged, b.accNode)
					c.Name = b.ba.Names[ins.A]
				}
			case ignition.OpLdaGlobal:
				g := b.emit(OpLoadGlobal, RepTagged)
				g.Name, g.Strict, g.IC = b.ba.Names[ins.A], ins.B != 1, b.ic(ins)
				b.accNode = g.ID
			case ignition.OpStaGlobal:
				g := b.emit(OpStoreGlobal, RepTagged, b.ensureTagged(b.accNode))
				g.Name, g.Strict, g.IC = b.ba.Names[ins.A], ins.B == 1, b.ic(ins)
			case ignition.OpPushEnv:
				b.emit(OpPushEnv, RepTagged).Imm = ins.A
			case ignition.OpPopEnv:
				b.emit(OpPopEnv, RepTagged)
			case ignition.OpCopyEnv:
				b.emit(OpCopyEnv, RepTagged)
			case ignition.OpLdaContext, ignition.OpStaContext:
				var g *Node
				if ins.Op == ignition.OpLdaContext {
					g = b.emit(OpLoadContext, RepTagged)
					b.accNode = g.ID
				} else {
					g = b.emit(OpStoreContext, RepTagged, b.ensureTagged(b.accNode))
				}
				g.Imm, g.Slot = ins.A, int(ins.B)
				if ins.C > 0 {
					g.Name = b.ba.Names[ins.C-1]
				}

			case ignition.OpAdd, ignition.OpSub, ignition.OpMul, ignition.OpDiv, ignition.OpMod, ignition.OpPow:
				b.lowerBinary(pc, ins)

			case ignition.OpBitwiseAnd, ignition.OpBitwiseOr, ignition.OpBitwiseXor,
				ignition.OpShiftLeft, ignition.OpShiftRight, ignition.OpShiftRightLogical:
				b.lowerBitwise(pc, ins)

			case ignition.OpAddSmi, ignition.OpSubSmi, ignition.OpMulSmi, ignition.OpInc, ignition.OpDec:
				b.lowerBinarySmi(pc, ins)

			case ignition.OpNegate:
				b.lowerNegate(pc, ins)
			case ignition.OpBitwiseNot:
				if h := b.binaryHint(ins.FBSlot); h == value.BinarySignedSmall || h == value.BinaryNumber {
					b.accNode = b.emit(OpInt32BitNot, RepInt32, b.bitOperand(b.accNode, h, pc)).ID
					b.g.SpecOps++
				} else {
					b.unary(ins.Op)
				}
			case ignition.OpLogicalNot:
				b.accNode = b.emit(OpLogicalNot, RepBool, b.accNode).ID
			case ignition.OpTypeOf:
				c := b.emit(OpTypeOf, RepTagged, b.ensureTagged(b.accNode))
				c.Imm = int32(ignition.OpTypeOf)
				b.accNode = c.ID
			case ignition.OpToNumber, ignition.OpToNumeric:
				if r := b.g.AllNodes[b.accNode].Rep; r != RepInt32 && r != RepFloat64 {
					b.unary(ins.Op)
				}
			case ignition.OpToString:
				b.unary(ins.Op)

			case ignition.OpTestLessThan, ignition.OpTestLessThanOrEqual,
				ignition.OpTestGreaterThan, ignition.OpTestGreaterThanOrEqual,
				ignition.OpTestEqualStrict, ignition.OpTestEqual, ignition.OpTestIn, ignition.OpTestInstanceOf:
				b.lowerCompare(pc, ins)

			case ignition.OpGetNamedProperty:
				b.lowerGetNamed(pc, ins)
			case ignition.OpSetNamedProperty:
				b.lowerSetNamed(pc, ins)
			case ignition.OpDefineNamed:
				d := b.emit(OpDefineNamed, RepTagged, b.regState[ins.A], b.ensureTagged(b.accNode))
				d.Name, d.IC = b.ba.Names[ins.B], b.ic(ins)
			case ignition.OpGetPrivate:
				b.accNode = b.emit(OpGetPrivate, RepTagged, b.ensureTagged(b.regState[ins.A]), b.regState[ins.B]).ID
			case ignition.OpSetPrivate:
				b.emit(OpSetPrivate, RepTagged, b.ensureTagged(b.regState[ins.A]), b.regState[ins.B], b.ensureTagged(b.accNode))

			case ignition.OpGetKeyedProperty:
				// Preserve unboxed Int32 index when available so array loops avoid Smi boxing!
				objN := b.ensureTagged(b.regState[ins.A])
				keyN := b.accNode
				ld := b.emit(OpGetKeyed, RepTagged, objN, keyN)
				if k := b.g.AllNodes[keyN]; b.try == 0 && !b.ba.NoElements && (k.Rep == RepInt32 || k.Op == OpPhi) {
					ld.Deopt = b.snapshotDeopt(pc, ignition.ElementGuess) // for Turboshaft
				}
				b.accNode = ld.ID
			case ignition.OpSetKeyedProperty:
				objN := b.ensureTagged(b.regState[ins.A])
				keyN := b.regState[ins.B]
				valN := b.ensureTagged(b.accNode)
				b.emit(OpSetKeyed, RepTagged, objN, keyN, valN).Strict = ins.C == 1

			case ignition.OpCreateObject:
				c := b.emit(OpCreateObject, RepTagged)
				c.Imm = ins.A
				b.accNode = c.ID
			case ignition.OpCreateArray:
				inputs := make([]int, 0, int(ins.B))
				for i := int32(0); i < ins.B; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.A+i]))
				}
				b.accNode = b.emit(OpCreateArray, RepTagged, inputs...).ID

			case ignition.OpCloneArray:
				c := b.emit(OpCloneArray, RepTagged)
				c.ConstVal = Ref(b.ba.Constants[ins.A])
				b.accNode = c.ID
			case ignition.OpCreateRegExp:
				c := b.emit(OpCreateRegExp, RepTagged)
				c.Imm, c.Slot = ins.A, int(ins.B)
				b.accNode = c.ID
			case ignition.OpCreateClosure:
				c := b.emit(OpCreateClosure, RepTagged)
				c.Imm = ins.A
				b.accNode = c.ID

			case ignition.OpCallAnyReceiver:
				inputs := make([]int, 0, 1+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A]))
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+i]))
				}
				b.accNode = b.call(OpCall, pc, ins.FBSlot, inputs)

			case ignition.OpCallProperty:
				inputs := make([]int, 0, 2+int(ins.C))
				inputs = append(inputs, b.ensureTagged(b.regState[ins.A])) // receiver
				inputs = append(inputs, b.ensureTagged(b.regState[ins.B])) // callee
				for i := int32(0); i < ins.C; i++ {
					inputs = append(inputs, b.ensureTagged(b.regState[ins.B+1+i]))
				}
				b.accNode = b.call(OpCallMethod, pc, ins.FBSlot, inputs)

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
				if b.at != nil && int(ins.A) < b.at.PC {
					b.emit(OpExit, RepTagged).Deopt = b.snapshotDeopt(pc, "")
					terminated = true
					break
				}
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

			case ignition.OpJumpIfNullish, ignition.OpJumpIfNotNullish, ignition.OpJumpIfUndefined:
				target := b.pcToBlk[int(ins.A)]
				fallthroughBlk := b.pcToBlk[pc+1]
				if target == fallthroughBlk {
					j := b.emit(OpJump, RepTagged)
					j.TrueBlock = target
					addForwardEdge(bi, target)
				} else {
					op := OpBranchIfNullish
					if ins.Op == ignition.OpJumpIfUndefined {
						op = OpBranchIfUndefined
					}
					br := b.emit(op, RepTagged, b.ensureTagged(b.accNode))
					if ins.Op != ignition.OpJumpIfNotNullish {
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

			case ignition.OpThrow:
				b.emit(OpThrow, RepTagged, b.ensureTagged(b.accNode))
				terminated = true

			case ignition.OpRequireObject:
				b.emit(OpRequireObject, RepTagged, b.ensureTagged(b.accNode))

			case ignition.OpForInNext:
				b.runtime(&code[pc])
				br := b.emit(OpBranchIfUndefined, RepTagged, b.accNode)
				br.TrueBlock, br.FalseBlock = b.pcToBlk[int(ins.B)], b.pcToBlk[pc+1]
				addForwardEdge(bi, br.TrueBlock)
				addForwardEdge(bi, br.FalseBlock)
				terminated = true

			case ignition.OpForOfStep:
				b.runtime(&code[pc])
				br := b.emit(OpBranchIfTrue, RepTagged, b.regState[ins.A+2])
				br.TrueBlock, br.FalseBlock = b.pcToBlk[int(ins.B)], b.pcToBlk[pc+1]
				addForwardEdge(bi, br.TrueBlock)
				addForwardEdge(bi, br.FalseBlock)
				terminated = true

			case ignition.OpEnterTry:
				b.emit(OpEnterTry, RepTagged).Imm = ins.A
				b.try++
			case ignition.OpLeaveTry:
				b.emit(OpLeaveTry, RepTagged)
				b.try--

			case ignition.OpJumpIfToken:
				to, next := b.pcToBlk[int(ins.A)], b.pcToBlk[pc+1]
				if t := b.g.AllNodes[b.regState[ins.C]]; t.Op == OpConstInt32 || to == next {
					if t.Op == OpConstInt32 && t.Imm != ins.B {
						to = next
					}
					b.emit(OpJump, RepTagged).TrueBlock = to
					addForwardEdge(bi, to)
				} else {
					id := b.emit(OpConstInt32, RepInt32)
					id.Imm = ins.B
					is := b.emit(OpGenericCompare, RepBool, b.ensureTagged(t.ID), b.ensureTagged(id.ID))
					is.Imm = int32(ignition.OpTestEqualStrict)
					br := b.emit(OpBranchIfTrue, RepTagged, is.ID)
					br.TrueBlock, br.FalseBlock = to, next
					addForwardEdge(bi, to)
					addForwardEdge(bi, next)
				}
				terminated = true

			default:
				if !b.runtime(&code[pc]) {
					return fmt.Errorf("maglev: unsupported opcode %s", ins.Op)
				}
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

// ic is the inline cache of a named access.
func (b *builder) ic(ins ignition.Instruction) *value.PropertyIC {
	if b.fb == nil || ins.FBSlot < 0 || int(ins.FBSlot) >= len(b.fb.PropertyICs) {
		return &value.PropertyIC{}
	}
	return &b.fb.PropertyICs[ins.FBSlot]
}

// runtime emits a call of ignition.RuntimeOp, if that knows ins.
func (b *builder) runtime(ins *ignition.Instruction) bool {
	u, ok := ignition.Runtime(ins)
	if !ok {
		return false
	}
	in := make([]int, 0, len(u.Regs)+1)
	for _, r := range u.Regs {
		in = append(in, b.ensureTagged(b.regState[r]))
	}
	if u.Acc {
		in = append(in, b.ensureTagged(b.accNode))
	}
	n := b.emit(OpRuntime, RepTagged, in...)
	if u.SetAcc {
		b.accNode = n.ID
	}
	if u.Iter {
		n.Slot = IterOther
		first := int32(1)
		switch {
		case ins.Op == ignition.OpGetIterator:
			first = 0
		case (ins.Op == ignition.OpForOfStep || ins.Op == ignition.OpIterStep) && ins.C != 1:
			n.Slot = IterStep
		}
		for i := first; i < 3; i++ {
			r := b.emit(OpIterReg, RepTagged)
			r.Imm = i
			b.regState[u.Regs[i]] = r.ID
		}
	}
	if u.SetReg >= 0 {
		b.regState[u.SetReg] = n.ID
	}
	if ins.Op == ignition.OpCreateClass {
		b.regState[ins.C] = in[len(in)-1]
	}
	return true
}

func (b *builder) unary(op ignition.Opcode) {
	n := b.emit(OpGenericUnary, RepTagged, b.ensureTagged(b.accNode))
	n.Imm = int32(op)
	b.accNode = n.ID
}

// binary emits the operator op on two tagged values.
func (b *builder) binary(op ignition.Opcode, l, r int) {
	n := b.emit(OpGenericBinary, RepTagged, b.ensureTagged(l), b.ensureTagged(r))
	n.Imm = int32(op)
	b.accNode = n.ID
}

// bitOperand converts an operand of a bitwise operator.
func (b *builder) bitOperand(id int, hint value.BinaryOpHint, pc int) int {
	if n := b.g.AllNodes[id]; hint == value.BinarySignedSmall || n.Rep == RepInt32 || n.Op == OpConstTagged && n.ConstVal.Kind() == value.KindSmi {
		return b.ensureInt32(id, pc)
	}
	t := b.emit(OpTruncateToInt32, RepInt32, id)
	t.Deopt = b.snapshotDeopt(pc, "not a Number")
	return t.ID
}

func (b *builder) lowerNegate(pc int, ins ignition.Instruction) {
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
	b.unary(ins.Op)
}

func (b *builder) lowerBitwise(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.binaryHint(ins.FBSlot)
	if hint == value.BinarySignedSmall || hint == value.BinaryNumber {
		li := b.bitOperand(lhs, hint, pc)
		ri := b.bitOperand(rhs, hint, pc)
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
	b.binary(ins.Op, lhs, rhs)
}

func (b *builder) lowerBinary(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.binaryHint(ins.FBSlot)

	if hint == value.BinarySignedSmall && (ins.Op == ignition.OpAdd || ins.Op == ignition.OpSub || ins.Op == ignition.OpMul || ins.Op == ignition.OpMod) {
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
		case ignition.OpMod:
			op = OpInt32Mod
		}
		n := b.emit(op, RepInt32, li, ri)
		n.Deopt = b.snapshotDeopt(pc, "Int32 overflow or -0")
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}

	if hint == value.BinaryNumber || hint == value.BinarySignedSmall {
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
		case ignition.OpMod:
			op = OpFloat64Mod
		}
		n := b.emit(op, RepFloat64, lf, rf)
		b.accNode = n.ID
		b.g.SpecOps++
		return
	}

	b.binary(ins.Op, lhs, rhs)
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
	if ins.Op == ignition.OpInc || ins.Op == ignition.OpDec {
		b.unary(ins.Op)
		return
	}
	c := b.emit(OpConstTagged, RepTagged)
	c.ConstVal = Ref(value.Smi(imm))
	op := map[ignition.Opcode]ignition.Opcode{ignition.OpAddSmi: ignition.OpAdd, ignition.OpSubSmi: ignition.OpSub, ignition.OpMulSmi: ignition.OpMul}[ins.Op]
	b.binary(op, b.accNode, c.ID)
}

func (b *builder) lowerCompare(pc int, ins ignition.Instruction) {
	lhs := b.regState[ins.A]
	rhs := b.accNode
	hint := b.compareHint(ins.FBSlot)
	if ins.Op == ignition.OpTestIn || ins.Op == ignition.OpTestInstanceOf {
		hint = value.CompareAny
	}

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
	if ins.Op == ignition.OpTestEqualStrict || ins.Op == ignition.OpTestEqual {
		of, is := b.g.AllNodes[lhs], b.g.AllNodes[rhs]
		if of.Op != OpTypeOf {
			of, is = is, of
		}
		if of.Op == OpTypeOf && is.Op == OpConstTagged && is.ConstVal.Kind() == value.KindString {
			n := b.emit(OpTypeOfIs, RepBool, of.Inputs[0])
			n.Name = is.ConstVal.Str()
			b.accNode = n.ID
			return
		}
	}
	n := b.emit(OpGenericCompare, RepBool, b.ensureTagged(lhs), b.ensureTagged(rhs))
	n.Imm = int32(ins.Op)
	b.accNode = n.ID
}

func (b *builder) lowerGetNamed(pc int, ins ignition.Instruction) {
	objNode := b.ensureTagged(b.regState[ins.A])
	if ic := b.ic(ins); ic.Chain == nil {
		if ic.State == value.ICMonomorphic && ic.Count == 1 {
			chk := b.emit(OpCheckMaps, RepTagged, objNode)
			chk.ShapeID = ic.Entries[0].ShapeID
			chk.Deopt = b.snapshotDeopt(pc, "Map mismatch on GetNamedProperty")
			chk.Deopt.Site = ic
			ld := b.emit(OpLoadTaggedField, RepTagged, objNode)
			ld.Slot = int(ic.Entries[0].Slot)
			b.accNode = ld.ID
			b.g.SpecOps++
			return
		}
		if ic.State == value.ICPolymorphic && ic.Count >= 2 {
			ld := b.emit(OpLoadPolymorphicField, RepTagged, objNode)
			ld.Poly = append([]value.PropertyICEntry(nil), ic.Entries[:ic.Count]...)
			ld.Deopt = b.snapshotDeopt(pc, "Polymorphic Map miss on GetNamedProperty")
			ld.Deopt.Site = ic
			b.accNode = ld.ID
			b.g.SpecOps++
			return
		}
	}
	ic := b.ic(ins)
	if b.ba.Names[ins.B] == "length" && ic.State == value.ICUninitialized && ic.Chain == nil && !b.ba.NoLength && b.try == 0 {
		// The caches are not for arrays and strings.
		ld := b.emit(OpLoadLength, RepTagged, objNode)
		ld.Deopt = b.snapshotDeopt(pc, ignition.LengthGuess)
		b.accNode = ld.ID
		return
	}
	ld := b.emit(OpGenericLoadNamed, RepTagged, objNode)
	ld.Cold = b.ran() && ic.State == value.ICUninitialized && ic.Chain == nil
	ld.Name, ld.IC = b.ba.Names[ins.B], ic
	if c := ic.Known(); c.N > 0 && int(c.N) <= len(c.Protos) && c.Kind == value.KindObject {
		if x := c.Protos[c.N-1]; int(c.Slot) < len(x.Slots) && x.Slots[c.Slot].Kind() == value.KindAccessor {
			// One with Quick is fast already, and its code may never have been needed.
			if f := x.Slots[c.Slot].Acc().Get.Fn(); f != nil && f.Quick == nil && f.Feedback != nil {
				if ld.Getter = f; ld.Deopt == nil {
					ld.Deopt = b.snapshotDeopt(pc, GetterGuess)
				}
			}
		}
	}
	b.accNode = ld.ID
}

func (b *builder) lowerSetNamed(pc int, ins ignition.Instruction) {
	objNode := b.ensureTagged(b.regState[ins.A])
	valNode := b.ensureTagged(b.accNode)
	if ic := b.ic(ins); ic.Chain == nil {
		if ic.State == value.ICMonomorphic && ic.Count == 1 {
			chk := b.emit(OpCheckMaps, RepTagged, objNode)
			chk.ShapeID = ic.Entries[0].ShapeID
			chk.Deopt = b.snapshotDeopt(pc, "Map mismatch on SetNamedProperty")
			chk.Deopt.Site = ic
			st := b.emit(OpStoreTaggedField, RepTagged, objNode, valNode)
			st.Slot = int(ic.Entries[0].Slot)
			b.g.SpecOps++
			return
		}
		if ic.State == value.ICPolymorphic && ic.Count >= 2 {
			st := b.emit(OpStorePolymorphicField, RepTagged, objNode, valNode)
			st.Poly = append([]value.PropertyICEntry(nil), ic.Entries[:ic.Count]...)
			st.Deopt = b.snapshotDeopt(pc, "Polymorphic Map miss on SetNamedProperty")
			st.Deopt.Site = ic
			b.g.SpecOps++
			return
		}
	}
	st := b.emit(OpGenericStoreNamed, RepTagged, objNode, valNode)
	st.Name, st.IC, st.Strict = b.ba.Names[ins.B], b.ic(ins), ins.C == 1
}
