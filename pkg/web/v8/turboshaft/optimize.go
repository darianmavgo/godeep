package turboshaft

import (
	"fmt"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

// Compile builds a Turboshaft CFG-SSA graph from Ignition bytecode + FeedbackVector,
// runs the full Turboshaft optimization pipeline, and allocates unboxed registers.
func Compile(ba *ignition.BytecodeArray, fb *value.FeedbackVector) (*Code, error) {
	mc, err := maglev.Compile(ba, fb)
	if err != nil {
		return nil, fmt.Errorf("turboshaft: %w", err)
	}
	g := &Graph{
		Bytecode: ba,
		Blocks:   mc.Graph.Blocks,
		AllNodes: mc.Graph.AllNodes,
	}

	// Turboshaft optimization pipeline:
	// 0. Trivial Phi Elimination & Monomorphic Function Inlining (CallIC)
	runTrivialPhiElimination(g)
	runFunctionInlining(g)
	// 1. Escape Analysis & Scalar Replacement (eliminate non-escaping object allocs)
	runEscapeAnalysis(g)
	// 2. Loop Phi Unboxing (SimplifiedLowering: Int32 & Float64 loop accumulators/indices)
	runTrivialPhiElimination(g)
	runLoopPhiUnboxing(g)
	// 3. Constant Folding & Algebraic Simplification (MachineOptimizationReducer)
	runConstantFoldAndAlgebraic(g)
	// 4. Global Value Numbering & Redundant Guard Elimination (ValueNumberingReducer)
	runGVNAndCheckElim(g)
	// 5. Loop-Invariant Code Motion (hoist invariant ops & guards to preheader)
	runLICM(g)
	// 6. Dead Code Elimination (strip unused pure ops)
	runDCE(g)
	// 7. Register Allocation across unboxed Int32/Float64/Bool/Tagged banks
	allocateRegisters(g)

	return &Code{Graph: g}, nil
}

// newGraphNode allocates a new SSA node in g.AllNodes without inserting it into a block.
func newGraphNode(g *Graph, op maglev.Op, rep maglev.Rep, inputs ...int) *maglev.Node {
	n := &maglev.Node{
		ID:     len(g.AllNodes),
		Op:     op,
		Rep:    rep,
		Inputs: append([]int(nil), inputs...),
	}
	g.AllNodes = append(g.AllNodes, n)
	return n
}

// insertBeforeTerminator inserts n right before blk's control-flow terminator.
func insertBeforeTerminator(blk *maglev.Block, n *maglev.Node) {
	termIdx := len(blk.Nodes)
	if termIdx > 0 {
		switch blk.Nodes[termIdx-1].Op {
		case maglev.OpJump, maglev.OpJumpLoop, maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpReturn:
			termIdx--
		}
	}
	blk.Nodes = append(blk.Nodes, nil)
	copy(blk.Nodes[termIdx+1:], blk.Nodes[termIdx:])
	blk.Nodes[termIdx] = n
}

func cloneDeopt(d *maglev.DeoptInfo, reason string) *maglev.DeoptInfo {
	if d == nil {
		return nil
	}
	regs := make([]int, len(d.RegNodes))
	copy(regs, d.RegNodes)
	return &maglev.DeoptInfo{
		BytecodePC: d.BytecodePC,
		Reason:     reason,
		AccNode:    d.AccNode,
		RegNodes:   regs,
	}
}

// replaceUses rewrites all references to oldID with newID across the graph
// (including DeoptInfo snapshots so deoptimization remains exact).
func replaceUses(g *Graph, oldID, newID int) {
	if oldID == newID {
		return
	}
	for _, blk := range g.Blocks {
		for _, phi := range blk.Phis {
			for i, in := range phi.Inputs {
				if in == oldID {
					phi.Inputs[i] = newID
				}
			}
		}
		for _, n := range blk.Nodes {
			for i, in := range n.Inputs {
				if in == oldID {
					n.Inputs[i] = newID
				}
			}
			if n.Deopt != nil {
				if n.Deopt.AccNode == oldID {
					n.Deopt.AccNode = newID
				}
				for i, rn := range n.Deopt.RegNodes {
					if rn == oldID {
						n.Deopt.RegNodes[i] = newID
					}
				}
			}
		}
	}
}

// runTrivialPhiElimination collapses Phis whose non-self inputs are identical
// (e.g. loop-invariant registers `Phi(v0, self)`) and prunes dead Phis with zero
// uses (such as unused loop-header accumulator Phis on `for (...; ...; i++)`),
// exposing direct defs to LICM, GVN, and Loop Phi Unboxing.
func runTrivialPhiElimination(g *Graph) {
	for {
		changed := false
		used := make(map[int]bool)
		for _, blk := range g.Blocks {
			for _, p := range blk.Phis {
				for _, in := range p.Inputs {
					if in != p.ID {
						used[in] = true
					}
				}
			}
			for _, n := range blk.Nodes {
				if n.Op == maglev.OpNop {
					continue
				}
				for _, in := range n.Inputs {
					used[in] = true
				}
				if n.Deopt != nil {
					used[n.Deopt.AccNode] = true
					for _, rn := range n.Deopt.RegNodes {
						used[rn] = true
					}
				}
			}
		}

		for _, blk := range g.Blocks {
			if len(blk.Phis) == 0 {
				continue
			}
			var kept []*maglev.Node
			for _, phi := range blk.Phis {
				if !used[phi.ID] {
					phi.Op = maglev.OpNop
					changed = true
					continue
				}
				base := -1
				trivial := true
				for _, inID := range phi.Inputs {
					if inID == phi.ID {
						continue
					}
					if base == -1 {
						base = inID
					} else if inID != base {
						trivial = false
						break
					}
				}
				if trivial && base >= 0 {
					replaceUses(g, phi.ID, base)
					phi.Op = maglev.OpNop
					changed = true
				} else {
					kept = append(kept, phi)
				}
			}
			blk.Phis = kept
		}
		if !changed {
			break
		}
	}
}

// runFunctionInlining inlines monomorphic single-block non-recursive callees
// recorded in CallICs, guarded by OpCheckFunction with exact deoptimization back
// to the caller's call site if the callee or any speculative guard mismatches.
func runFunctionInlining(g *Graph) {
	for _, blk := range g.Blocks {
		var out []*maglev.Node
		for _, n := range blk.Nodes {
			if n.Op != maglev.OpCall || n.CalleeTarget == nil || n.Deopt == nil || len(n.Inputs) == 0 {
				out = append(out, n)
				continue
			}
			calleeFn := n.CalleeTarget
			calleeBA, ok := calleeFn.Bytecode.(*ignition.BytecodeArray)
			if !ok || calleeBA == nil || calleeBA == g.Bytecode || calleeBA.RestParam || !maglev.CanCompile(calleeBA) {
				out = append(out, n)
				continue
			}
			calleeMC, err := maglev.Compile(calleeBA, calleeFn.Feedback)
			if err != nil || len(calleeMC.Graph.Blocks) == 0 {
				out = append(out, n)
				continue
			}
			cblk := calleeMC.Graph.Blocks[0]
			if len(cblk.Succs) != 0 || len(cblk.Phis) > 0 || len(cblk.Nodes) == 0 || len(cblk.Nodes) > 40 ||
				cblk.Nodes[len(cblk.Nodes)-1].Op != maglev.OpReturn {
				out = append(out, n)
				continue
			}
			inlinable := true
			hasReturn := false
			for _, cn := range cblk.Nodes {
				if !isInlinableCalleeOp(cn.Op) {
					inlinable = false
					break
				}
				if cn.Op == maglev.OpReturn {
					hasReturn = true
				}
			}
			if !inlinable || !hasReturn {
				out = append(out, n)
				continue
			}

			// Emit OpCheckFunction guard before the inlined body.
			chk := newGraphNode(g, maglev.OpCheckFunction, maglev.RepTagged, n.Inputs[0])
			chk.CalleeTarget = calleeFn
			chk.Deopt = cloneDeopt(n.Deopt, "CallIC target mismatch")
			out = append(out, chk)

			idMap := make(map[int]int, len(calleeMC.Graph.AllNodes))
			undefID := -1
			getUndef := func() int {
				if undefID < 0 {
					u := newGraphNode(g, maglev.OpConstTagged, maglev.RepTagged)
					u.ConstVal = value.Undefined()
					out = append(out, u)
					undefID = u.ID
				}
				return undefID
			}

			retNodeID := -1
			for _, cn := range cblk.Nodes {
				switch cn.Op {
				case maglev.OpNop:
					continue
				case maglev.OpParam:
					argPos := 1 + int(cn.Imm)
					if argPos < len(n.Inputs) {
						idMap[cn.ID] = n.Inputs[argPos]
					} else {
						idMap[cn.ID] = getUndef()
					}
				case maglev.OpReturn:
					retNodeID = idMap[cn.Inputs[0]]
				default:
					mappedInputs := make([]int, len(cn.Inputs))
					for i, inID := range cn.Inputs {
						mappedInputs[i] = idMap[inID]
					}
					cloned := newGraphNode(g, cn.Op, cn.Rep, mappedInputs...)
					cloned.Imm = cn.Imm
					cloned.F64 = cn.F64
					cloned.ConstVal = cn.ConstVal
					cloned.ShapeID = cn.ShapeID
					cloned.Slot = cn.Slot
					cloned.PolyEntries = cn.PolyEntries
					cloned.PolyCount = cn.PolyCount
					cloned.CalleeTarget = cn.CalleeTarget
					cloned.Name = cn.Name
					if cn.Deopt != nil {
						cloned.Deopt = cloneDeopt(n.Deopt, "inlined: "+cn.Deopt.Reason)
					}
					idMap[cn.ID] = cloned.ID
					out = append(out, cloned)
				}
			}
			if retNodeID < 0 {
				retNodeID = getUndef()
			}
			replaceUses(g, n.ID, retNodeID)
			n.Op = maglev.OpNop
			g.Stats.InlinedCalls++
		}
		blk.Nodes = out
	}
}

func isInlinableCalleeOp(op maglev.Op) bool {
	switch op {
	case maglev.OpNop, maglev.OpParam, maglev.OpReturn,
		maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstTagged,
		maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag, maglev.OpCheckMaps,
		maglev.OpInt32ToTagged, maglev.OpFloat64ToTagged, maglev.OpBoolToTagged, maglev.OpInt32ToFloat64,
		maglev.OpInt32AddWithOverflow, maglev.OpInt32SubWithOverflow, maglev.OpInt32MulWithOverflow,
		maglev.OpInt32AddImmWithOverflow, maglev.OpInt32SubImmWithOverflow, maglev.OpInt32MulImmWithOverflow,
		maglev.OpInt32NegateWithOverflow,
		maglev.OpInt32BitAnd, maglev.OpInt32BitOr, maglev.OpInt32BitXor, maglev.OpInt32BitNot,
		maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpFloat64Pow, maglev.OpFloat64Negate,
		maglev.OpInt32LessThan, maglev.OpInt32LessEqual, maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal,
		maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual, maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal,
		maglev.OpLoadTaggedField, maglev.OpLoadPolymorphicField, maglev.OpGenericLoadNamed, maglev.OpGetKeyed,
		maglev.OpCreateObject, maglev.OpCreateArray,
		maglev.OpLogicalNot, maglev.OpTypeOf, maglev.OpToNumber,
		maglev.OpGenericAdd, maglev.OpGenericSub, maglev.OpGenericMul, maglev.OpGenericDiv,
		maglev.OpGenericMod, maglev.OpGenericPow, maglev.OpGenericNegate,
		maglev.OpGenericLessThan, maglev.OpGenericLessEqual, maglev.OpGenericGreaterThan, maglev.OpGenericGreaterEqual,
		maglev.OpGenericEqual, maglev.OpGenericStrictEqual:
		return true
	default:
		return false
	}
}

// runEscapeAnalysis performs intra-procedural escape analysis on OpCreateObject:
// if a newly created object never escapes via Return, Call, StoreGlobal, or
// being stored into another object, its StoreTaggedField/LoadTaggedField pairs
// are scalar-replaced with direct SSA values and the allocation is removed.
func runEscapeAnalysis(g *Graph) {
	for _, blk := range g.Blocks {
		for _, alloc := range blk.Nodes {
			if alloc.Op != maglev.OpCreateObject {
				continue
			}
			escaped := false
			for _, b2 := range g.Blocks {
				for _, p := range b2.Phis {
					for _, in := range p.Inputs {
						if in == alloc.ID {
							escaped = true
						}
					}
				}
				for _, n := range b2.Nodes {
					if n.Op == maglev.OpNop {
						continue
					}
					for idx, in := range n.Inputs {
						if in != alloc.ID {
							continue
						}
						switch n.Op {
						case maglev.OpGenericStoreNamed, maglev.OpStoreTaggedField:
							if idx != 0 {
								escaped = true
							}
						case maglev.OpGenericLoadNamed, maglev.OpLoadTaggedField, maglev.OpCheckMaps:
							// Non-escaping read/check
						default:
							escaped = true
						}
					}
				}
			}
			if escaped {
				continue
			}
			// Scalar-replace fields within the same block.
			fieldVal := make(map[string]int)
			fieldSlot := make(map[string]int)
			slotVal := make(map[int]int)
			nextSlot := 0
			allLoadsReplaced := true
			hadOps := false
			for _, n := range blk.Nodes {
				if n.Op != maglev.OpNop && len(n.Inputs) > 0 && n.Inputs[0] == alloc.ID {
					switch n.Op {
					case maglev.OpGenericStoreNamed:
						slot, ok := fieldSlot[n.Name]
						if !ok {
							slot = nextSlot
							fieldSlot[n.Name] = slot
							nextSlot++
						}
						fieldVal[n.Name] = n.Inputs[1]
						slotVal[slot] = n.Inputs[1]
						hadOps = true
					case maglev.OpStoreTaggedField:
						slotVal[n.Slot] = n.Inputs[1]
						hadOps = true
					case maglev.OpGenericLoadNamed:
						if _, ok := fieldVal[n.Name]; !ok {
							allLoadsReplaced = false
						}
						hadOps = true
					case maglev.OpLoadTaggedField:
						if _, ok := slotVal[n.Slot]; !ok {
							allLoadsReplaced = false
						}
						hadOps = true
					}
				}
			}
			if !hadOps || !allLoadsReplaced {
				continue
			}
			// Second pass: commit scalar replacements and remove allocation.
			fieldVal = make(map[string]int)
			fieldSlot = make(map[string]int)
			slotVal = make(map[int]int)
			nextSlot = 0
			for _, n := range blk.Nodes {
				if n.Op != maglev.OpNop && len(n.Inputs) > 0 && n.Inputs[0] == alloc.ID {
					switch n.Op {
					case maglev.OpGenericStoreNamed:
						slot, ok := fieldSlot[n.Name]
						if !ok {
							slot = nextSlot
							fieldSlot[n.Name] = slot
							nextSlot++
						}
						fieldVal[n.Name] = n.Inputs[1]
						slotVal[slot] = n.Inputs[1]
						n.Op = maglev.OpNop
					case maglev.OpStoreTaggedField:
						slotVal[n.Slot] = n.Inputs[1]
						n.Op = maglev.OpNop
					case maglev.OpGenericLoadNamed:
						replaceUses(g, n.ID, fieldVal[n.Name])
						n.Op = maglev.OpNop
					case maglev.OpLoadTaggedField:
						replaceUses(g, n.ID, slotVal[n.Slot])
						n.Op = maglev.OpNop
					case maglev.OpCheckMaps:
						n.Op = maglev.OpNop
					}
				}
			}
			alloc.Op = maglev.OpNop
			g.Stats.ScalarReplacedAllocs++
		}
	}
}

// runLoopPhiUnboxing promotes loop-header Phis to RepInt32 or RepFloat64,
// eliminating Smi/Number boxing on back-edges and tag checks inside hot loops
// (including array-indexed `arr[i]` loops, coupled induction variables, and
// Float64 numerical accumulators).
func runLoopPhiUnboxing(g *Graph) {
	for {
		changed := false
		for _, blk := range g.Blocks {
			if !blk.IsLoopHeader {
				continue
			}
			for _, phi := range blk.Phis {
				if phi.Rep != maglev.RepTagged || len(phi.Inputs) < 2 {
					continue
				}
				if tryUnboxPhiInt32(g, blk, phi) {
					changed = true
					continue
				}
				if tryUnboxPhiFloat64(g, blk, phi) {
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

func tryUnboxPhiInt32(g *Graph, blk *maglev.Block, phi *maglev.Node) bool {
	for i, inID := range phi.Inputs {
		if inID == phi.ID {
			continue
		}
		in := g.AllNodes[inID]
		switch {
		case in.Rep == maglev.RepInt32:
		case in.Op == maglev.OpInt32ToTagged:
		case in.Op == maglev.OpConstTagged && in.ConstVal.Kind == value.KindSmi && i < len(blk.Preds) && blk.Preds[i] >= 0:
		default:
			return false
		}
	}

	// Verify all uses of phi are compatible with RepInt32.
	for _, b2 := range g.Blocks {
		for _, p2 := range b2.Phis {
			if p2.ID == phi.ID {
				continue
			}
			for _, in := range p2.Inputs {
				if in == phi.ID && p2.Rep != maglev.RepTagged && p2.Rep != maglev.RepInt32 && p2.Rep != maglev.RepFloat64 {
					return false
				}
			}
		}
		for _, n := range b2.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			for idx, in := range n.Inputs {
				if in != phi.ID {
					continue
				}
				if !isSafeInt32PhiUse(n.Op, idx) {
					return false
				}
			}
		}
	}

	unboxedInputs := make([]int, len(phi.Inputs))
	for i, inID := range phi.Inputs {
		if inID == phi.ID {
			unboxedInputs[i] = phi.ID
			continue
		}
		in := g.AllNodes[inID]
		switch {
		case in.Rep == maglev.RepInt32:
			unboxedInputs[i] = inID
		case in.Op == maglev.OpInt32ToTagged:
			unboxedInputs[i] = in.Inputs[0]
		case in.Op == maglev.OpConstTagged && in.ConstVal.Kind == value.KindSmi:
			c := newGraphNode(g, maglev.OpConstInt32, maglev.RepInt32)
			c.Imm = in.ConstVal.Int
			insertBeforeTerminator(g.Blocks[blk.Preds[i]], c)
			unboxedInputs[i] = c.ID
		}
	}

	phi.Rep = maglev.RepInt32
	phi.Inputs = unboxedInputs
	g.Stats.LoopPhisUnboxed++

	for _, b2 := range g.Blocks {
		for _, n := range b2.Nodes {
			if len(n.Inputs) == 1 && n.Inputs[0] == phi.ID {
				switch n.Op {
				case maglev.OpCheckedSmiUntag, maglev.OpInt32ToTagged:
					if n.Op == maglev.OpCheckedSmiUntag {
						replaceUses(g, n.ID, phi.ID)
						n.Op = maglev.OpNop
						g.Stats.RedundantChecksEliminated++
					}
				case maglev.OpCheckedNumberUntag:
					n.Op = maglev.OpInt32ToFloat64
					n.Deopt = nil
					g.Stats.RedundantChecksEliminated++
				}
			}
		}
	}
	return true
}

func isSafeInt32PhiUse(op maglev.Op, idx int) bool {
	switch op {
	case maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag,
		maglev.OpInt32ToTagged, maglev.OpInt32ToFloat64,
		maglev.OpReturn, maglev.OpBranchIfTrue, maglev.OpBranchIfNullish,
		maglev.OpLogicalNot, maglev.OpTypeOf, maglev.OpToNumber,
		maglev.OpGenericAdd, maglev.OpGenericSub, maglev.OpGenericMul,
		maglev.OpGenericDiv, maglev.OpGenericMod, maglev.OpGenericPow, maglev.OpGenericNegate,
		maglev.OpGenericLessThan, maglev.OpGenericLessEqual,
		maglev.OpGenericGreaterThan, maglev.OpGenericGreaterEqual,
		maglev.OpGenericEqual, maglev.OpGenericStrictEqual,
		maglev.OpCreateArray, maglev.OpStoreGlobal, maglev.OpStoreClosureVar,
		maglev.OpCall, maglev.OpCallMethod, maglev.OpConstruct:
		return true
	case maglev.OpGetKeyed:
		return idx == 1
	case maglev.OpSetKeyed:
		return idx == 1 || idx == 2
	case maglev.OpStoreTaggedField, maglev.OpStorePolymorphicField, maglev.OpGenericStoreNamed:
		return idx == 1
	default:
		return false
	}
}

func tryUnboxPhiFloat64(g *Graph, blk *maglev.Block, phi *maglev.Node) bool {
	hasFloatSource := false
	for i, inID := range phi.Inputs {
		if inID == phi.ID {
			continue
		}
		in := g.AllNodes[inID]
		switch {
		case in.Rep == maglev.RepFloat64:
			hasFloatSource = true
		case in.Op == maglev.OpFloat64ToTagged:
			hasFloatSource = true
		case in.Op == maglev.OpConstTagged && in.ConstVal.Kind == value.KindNumber && i < len(blk.Preds) && blk.Preds[i] >= 0:
			hasFloatSource = true
		case (in.Rep == maglev.RepInt32 || in.Op == maglev.OpInt32ToTagged || (in.Op == maglev.OpConstTagged && in.ConstVal.Kind == value.KindSmi)) &&
			i < len(blk.Preds) && blk.Preds[i] >= 0:
		default:
			return false
		}
	}
	if !hasFloatSource {
		return false
	}

	for _, b2 := range g.Blocks {
		for _, p2 := range b2.Phis {
			if p2.ID == phi.ID {
				continue
			}
			for _, in := range p2.Inputs {
				if in == phi.ID && p2.Rep != maglev.RepTagged && p2.Rep != maglev.RepFloat64 {
					return false
				}
			}
		}
		for _, n := range b2.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			for idx, in := range n.Inputs {
				if in != phi.ID {
					continue
				}
				if !isSafeFloat64PhiUse(n.Op, idx) {
					return false
				}
			}
		}
	}

	unboxedInputs := make([]int, len(phi.Inputs))
	for i, inID := range phi.Inputs {
		if inID == phi.ID {
			unboxedInputs[i] = phi.ID
			continue
		}
		in := g.AllNodes[inID]
		switch {
		case in.Rep == maglev.RepFloat64:
			unboxedInputs[i] = inID
		case in.Op == maglev.OpFloat64ToTagged:
			unboxedInputs[i] = in.Inputs[0]
		case in.Op == maglev.OpConstInt32:
			c := newGraphNode(g, maglev.OpConstFloat64, maglev.RepFloat64)
			c.F64 = float64(in.Imm)
			insertBeforeTerminator(g.Blocks[blk.Preds[i]], c)
			unboxedInputs[i] = c.ID
		case in.Rep == maglev.RepInt32:
			conv := newGraphNode(g, maglev.OpInt32ToFloat64, maglev.RepFloat64, inID)
			insertBeforeTerminator(g.Blocks[blk.Preds[i]], conv)
			unboxedInputs[i] = conv.ID
		case in.Op == maglev.OpInt32ToTagged:
			conv := newGraphNode(g, maglev.OpInt32ToFloat64, maglev.RepFloat64, in.Inputs[0])
			insertBeforeTerminator(g.Blocks[blk.Preds[i]], conv)
			unboxedInputs[i] = conv.ID
		case in.Op == maglev.OpConstTagged && in.ConstVal.IsNumeric():
			c := newGraphNode(g, maglev.OpConstFloat64, maglev.RepFloat64)
			c.F64 = in.ConstVal.ToNumber()
			insertBeforeTerminator(g.Blocks[blk.Preds[i]], c)
			unboxedInputs[i] = c.ID
		}
	}

	phi.Rep = maglev.RepFloat64
	phi.Inputs = unboxedInputs
	g.Stats.LoopPhisUnboxed++

	for _, b2 := range g.Blocks {
		for _, n := range b2.Nodes {
			if n.Op == maglev.OpCheckedNumberUntag && len(n.Inputs) == 1 && n.Inputs[0] == phi.ID {
				replaceUses(g, n.ID, phi.ID)
				n.Op = maglev.OpNop
				g.Stats.RedundantChecksEliminated++
			}
		}
	}
	return true
}

func isSafeFloat64PhiUse(op maglev.Op, idx int) bool {
	switch op {
	case maglev.OpCheckedNumberUntag, maglev.OpFloat64ToTagged,
		maglev.OpReturn, maglev.OpBranchIfTrue, maglev.OpBranchIfNullish,
		maglev.OpLogicalNot, maglev.OpTypeOf, maglev.OpToNumber,
		maglev.OpGenericAdd, maglev.OpGenericSub, maglev.OpGenericMul,
		maglev.OpGenericDiv, maglev.OpGenericMod, maglev.OpGenericPow, maglev.OpGenericNegate,
		maglev.OpGenericLessThan, maglev.OpGenericLessEqual,
		maglev.OpGenericGreaterThan, maglev.OpGenericGreaterEqual,
		maglev.OpGenericEqual, maglev.OpGenericStrictEqual,
		maglev.OpCreateArray, maglev.OpStoreGlobal, maglev.OpStoreClosureVar,
		maglev.OpCall, maglev.OpCallMethod, maglev.OpConstruct:
		return true
	case maglev.OpSetKeyed:
		return idx == 2
	case maglev.OpStoreTaggedField, maglev.OpStorePolymorphicField, maglev.OpGenericStoreNamed:
		return idx == 1
	default:
		return false
	}
}

// runConstantFoldAndAlgebraic folds constant arithmetic/bitwise ops and simplifies
// algebraic identities (x + 0, x - 0, x * 1, x * 0, x | 0, x ^ 0, x << 0, x >> 0).
func runConstantFoldAndAlgebraic(g *Graph) {
	all := g.AllNodes
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpInt32AddWithOverflow:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) + int64(b.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 {
						n.Op = maglev.OpConstInt32
						n.Imm = int32(s)
						n.Inputs = nil
						n.Deopt = nil
						g.Stats.ConstantFolds++
					}
				} else if b.Op == maglev.OpConstInt32 && b.Imm == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if a.Op == maglev.OpConstInt32 && a.Imm == 0 {
					replaceUses(g, n.ID, b.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32SubWithOverflow:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) - int64(b.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 {
						n.Op = maglev.OpConstInt32
						n.Imm = int32(s)
						n.Inputs = nil
						n.Deopt = nil
						g.Stats.ConstantFolds++
					}
				} else if b.Op == maglev.OpConstInt32 && b.Imm == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32MulWithOverflow:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) * int64(b.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 {
						n.Op = maglev.OpConstInt32
						n.Imm = int32(s)
						n.Inputs = nil
						n.Deopt = nil
						g.Stats.ConstantFolds++
					}
				} else if b.Op == maglev.OpConstInt32 && b.Imm == 1 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if a.Op == maglev.OpConstInt32 && a.Imm == 1 {
					replaceUses(g, n.ID, b.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if (b.Op == maglev.OpConstInt32 && b.Imm == 0) || (a.Op == maglev.OpConstInt32 && a.Imm == 0) {
					n.Op = maglev.OpConstInt32
					n.Imm = 0
					n.Inputs = nil
					n.Deopt = nil
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32AddImmWithOverflow:
				a := all[n.Inputs[0]]
				if n.Imm == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if a.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) + int64(n.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 {
						n.Op = maglev.OpConstInt32
						n.Imm = int32(s)
						n.Inputs = nil
						n.Deopt = nil
						g.Stats.ConstantFolds++
					}
				}

			case maglev.OpInt32MulImmWithOverflow:
				a := all[n.Inputs[0]]
				if n.Imm == 1 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if n.Imm == 0 {
					n.Op = maglev.OpConstInt32
					n.Imm = 0
					n.Inputs = nil
					n.Deopt = nil
					g.Stats.AlgebraicSimps++
				} else if a.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) * int64(n.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 {
						n.Op = maglev.OpConstInt32
						n.Imm = int32(s)
						n.Inputs = nil
						n.Deopt = nil
						g.Stats.ConstantFolds++
					}
				}

			case maglev.OpInt32BitAnd:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					n.Op = maglev.OpConstInt32
					n.Imm = a.Imm & b.Imm
					n.Inputs = nil
					g.Stats.ConstantFolds++
				} else if (b.Op == maglev.OpConstInt32 && b.Imm == 0) || (a.Op == maglev.OpConstInt32 && a.Imm == 0) {
					n.Op = maglev.OpConstInt32
					n.Imm = 0
					n.Inputs = nil
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32BitOr:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					n.Op = maglev.OpConstInt32
					n.Imm = a.Imm | b.Imm
					n.Inputs = nil
					g.Stats.ConstantFolds++
				} else if b.Op == maglev.OpConstInt32 && b.Imm == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				} else if a.Op == maglev.OpConstInt32 && a.Imm == 0 {
					replaceUses(g, n.ID, b.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32BitXor:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					n.Op = maglev.OpConstInt32
					n.Imm = a.Imm ^ b.Imm
					n.Inputs = nil
					g.Stats.ConstantFolds++
				} else if b.Op == maglev.OpConstInt32 && b.Imm == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpInt32Shl, maglev.OpInt32Shr:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstInt32 && b.Op == maglev.OpConstInt32 {
					sh := uint32(b.Imm) & 31
					if n.Op == maglev.OpInt32Shl {
						n.Imm = a.Imm << sh
					} else {
						n.Imm = a.Imm >> sh
					}
					n.Op = maglev.OpConstInt32
					n.Inputs = nil
					g.Stats.ConstantFolds++
				} else if b.Op == maglev.OpConstInt32 && (uint32(b.Imm)&31) == 0 {
					replaceUses(g, n.ID, a.ID)
					n.Op = maglev.OpNop
					g.Stats.AlgebraicSimps++
				}

			case maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div:
				a, b := all[n.Inputs[0]], all[n.Inputs[1]]
				if a.Op == maglev.OpConstFloat64 && b.Op == maglev.OpConstFloat64 {
					switch n.Op {
					case maglev.OpFloat64Add:
						n.F64 = a.F64 + b.F64
					case maglev.OpFloat64Sub:
						n.F64 = a.F64 - b.F64
					case maglev.OpFloat64Mul:
						n.F64 = a.F64 * b.F64
					case maglev.OpFloat64Div:
						n.F64 = a.F64 / b.F64
					}
					n.Op = maglev.OpConstFloat64
					n.Inputs = nil
					g.Stats.ConstantFolds++
				}
			}
		}
	}
}

type gvnKey struct {
	op      maglev.Op
	in0     int
	in1     int
	imm     int32
	shapeID uint32
}

type fnChkKey struct {
	in0    int
	target *value.Function
}

// runGVNAndCheckElim deduplicates identical pure expressions and eliminates
// redundant CheckMaps / CheckFunction / CheckedSmiUntag checks within each
// block (and inherited from the dominating entry block B0).
func runGVNAndCheckElim(g *Graph) {
	if len(g.Blocks) == 0 {
		return
	}
	entryTable := make(map[gvnKey]int)
	entryMaps := make(map[uint64]bool) // (nodeID << 32) | shapeID
	entryFns := make(map[fnChkKey]bool)

	processBlock := func(blk *maglev.Block, table map[gvnKey]int, maps map[uint64]bool, fns map[fnChkKey]bool) {
		for _, n := range blk.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			// Redundant CheckMaps elimination
			if n.Op == maglev.OpCheckMaps && len(n.Inputs) == 1 {
				k := (uint64(n.Inputs[0]) << 32) | uint64(n.ShapeID)
				if maps[k] {
					n.Op = maglev.OpNop
					g.Stats.RedundantChecksEliminated++
					continue
				}
				maps[k] = true
				continue
			}
			// Redundant CheckFunction elimination
			if n.Op == maglev.OpCheckFunction && len(n.Inputs) == 1 {
				fk := fnChkKey{in0: n.Inputs[0], target: n.CalleeTarget}
				if fns[fk] {
					n.Op = maglev.OpNop
					g.Stats.RedundantChecksEliminated++
					continue
				}
				fns[fk] = true
				continue
			}
			// Calls or shape-changing stores invalidate map assumptions for safety.
			switch n.Op {
			case maglev.OpCall, maglev.OpCallMethod, maglev.OpConstruct,
				maglev.OpGenericStoreNamed, maglev.OpSetKeyed:
				clear(maps)
				continue
			}
			if !isGVNEligible(n.Op) {
				continue
			}
			k := gvnKey{op: n.Op, imm: n.Imm, shapeID: n.ShapeID}
			if len(n.Inputs) > 0 {
				k.in0 = n.Inputs[0]
			}
			if len(n.Inputs) > 1 {
				k.in1 = n.Inputs[1]
			}
			if existing, ok := table[k]; ok {
				wasCheck := n.Op == maglev.OpCheckedSmiUntag || n.Op == maglev.OpCheckedNumberUntag
				replaceUses(g, n.ID, existing)
				n.Op = maglev.OpNop
				if wasCheck {
					g.Stats.RedundantChecksEliminated++
				} else {
					g.Stats.GVNEliminated++
				}
			} else {
				table[k] = n.ID
			}
		}
	}

	processBlock(g.Blocks[0], entryTable, entryMaps, entryFns)
	for bi := 1; bi < len(g.Blocks); bi++ {
		localTable := make(map[gvnKey]int, len(entryTable))
		for k, v := range entryTable {
			localTable[k] = v
		}
		localMaps := make(map[uint64]bool, len(entryMaps))
		for k, v := range entryMaps {
			localMaps[k] = v
		}
		localFns := make(map[fnChkKey]bool, len(entryFns))
		for k, v := range entryFns {
			localFns[k] = v
		}
		processBlock(g.Blocks[bi], localTable, localMaps, localFns)
	}
}

func isGVNEligible(op maglev.Op) bool {
	switch op {
	case maglev.OpConstInt32, maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag,
		maglev.OpInt32AddWithOverflow, maglev.OpInt32SubWithOverflow, maglev.OpInt32MulWithOverflow,
		maglev.OpInt32AddImmWithOverflow, maglev.OpInt32SubImmWithOverflow, maglev.OpInt32MulImmWithOverflow,
		maglev.OpInt32NegateWithOverflow,
		maglev.OpInt32BitAnd, maglev.OpInt32BitOr, maglev.OpInt32BitXor, maglev.OpInt32BitNot,
		maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpFloat64Pow, maglev.OpFloat64Negate:
		return true
	default:
		return false
	}
}

// runLICM hoists loop-invariant constants and speculative guards
// (CheckedSmiUntag, CheckedNumberUntag, CheckMaps, CheckFunction) on
// loop-invariant B0 values out of loop headers into block B0 (preheader).
func runLICM(g *Graph) {
	if len(g.Blocks) < 2 {
		return
	}
	preheader := g.Blocks[0]
	inB0 := make(map[int]bool)
	for _, n := range preheader.Nodes {
		if n.Op != maglev.OpNop {
			inB0[n.ID] = true
		}
	}

	for bi := 1; bi < len(g.Blocks); bi++ {
		blk := g.Blocks[bi]
		if !blk.IsLoopHeader {
			continue
		}
		var kept []*maglev.Node
		for _, n := range blk.Nodes {
			canHoist := false
			if n.Op == maglev.OpConstInt32 || n.Op == maglev.OpConstFloat64 {
				canHoist = true
			} else if (n.Op == maglev.OpCheckedSmiUntag || n.Op == maglev.OpCheckedNumberUntag ||
				n.Op == maglev.OpCheckMaps || n.Op == maglev.OpCheckFunction) &&
				len(n.Inputs) == 1 && inB0[n.Inputs[0]] {
				canHoist = true
			}
			if canHoist {
				insertBeforeTerminator(preheader, n)
				inB0[n.ID] = true
				g.Stats.LICMHoisted++
			} else {
				kept = append(kept, n)
			}
		}
		blk.Nodes = kept
	}
}

// runDCE removes pure nodes that have zero remaining uses.
func runDCE(g *Graph) {
	used := make(map[int]bool)
	for _, blk := range g.Blocks {
		for _, p := range blk.Phis {
			for _, in := range p.Inputs {
				used[in] = true
			}
		}
		for _, n := range blk.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			for _, in := range n.Inputs {
				used[in] = true
			}
			if n.Deopt != nil {
				used[n.Deopt.AccNode] = true
				for _, rn := range n.Deopt.RegNodes {
					used[rn] = true
				}
			}
		}
	}

	for _, blk := range g.Blocks {
		var live []*maglev.Node
		for _, n := range blk.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			if !used[n.ID] && isPureOp(n.Op) {
				g.Stats.DeadOpsEliminated++
				continue
			}
			live = append(live, n)
		}
		blk.Nodes = live
	}
}

func isPureOp(op maglev.Op) bool {
	switch op {
	case maglev.OpParam, maglev.OpLoadThis,
		maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstTagged,
		maglev.OpInt32ToTagged, maglev.OpFloat64ToTagged, maglev.OpBoolToTagged,
		maglev.OpInt32ToFloat64,
		maglev.OpInt32BitAnd, maglev.OpInt32BitOr, maglev.OpInt32BitXor, maglev.OpInt32BitNot,
		maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpFloat64Pow, maglev.OpFloat64Negate,
		maglev.OpInt32LessThan, maglev.OpInt32LessEqual,
		maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal,
		maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual,
		maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal,
		maglev.OpLogicalNot, maglev.OpTypeOf:
		return true
	default:
		return false
	}
}

func allocateRegisters(g *Graph) {
	i32, f64, val, breg := 0, 0, 0, 0
	for _, n := range g.AllNodes {
		switch n.Rep {
		case maglev.RepInt32:
			n.Reg = i32
			i32++
		case maglev.RepFloat64:
			n.Reg = f64
			f64++
		case maglev.RepBool:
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
