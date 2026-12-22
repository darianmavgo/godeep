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
	// 1. Escape Analysis & Scalar Replacement (eliminate non-escaping object allocs)
	runEscapeAnalysis(g)
	// 2. Loop Phi Unboxing (SimplifiedLowering: eliminate Smi box/unbox in hot loops)
	runLoopPhiUnboxing(g)
	// 3. Constant Folding & Algebraic Simplification (MachineOptimizationReducer)
	runConstantFoldAndAlgebraic(g)
	// 4. Global Value Numbering & Redundant Guard Elimination (ValueNumberingReducer)
	runGVNAndCheckElim(g)
	// 5. Loop-Invariant Code Motion (hoist invariant ops & CheckMaps to preheader)
	runLICM(g)
	// 6. Dead Code Elimination (strip unused pure ops)
	runDCE(g)
	// 7. Register Allocation across unboxed Int32/Float64/Bool/Tagged banks
	allocateRegisters(g)

	return &Code{Graph: g}, nil
}

// replaceUses rewrites all references to oldID with newID across the graph
// (including DeoptInfo snapshots so deoptimization remains exact).
func replaceUses(g *Graph, oldID, newID int) {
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
				if len(n.Inputs) > 0 && n.Inputs[0] == alloc.ID {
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
				if len(n.Inputs) > 0 && n.Inputs[0] == alloc.ID {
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

// runLoopPhiUnboxing promotes loop-header Phis whose inputs are Int32ToTagged
// (or ConstTagged Smi) to RepInt32, eliminating boxing on the back-edge and
// CheckedSmiUntag inside the loop body.
func runLoopPhiUnboxing(g *Graph) {
	for _, blk := range g.Blocks {
		if !blk.IsLoopHeader {
			continue
		}
		for _, phi := range blk.Phis {
			if phi.Rep != maglev.RepTagged || len(phi.Inputs) < 2 {
				continue
			}
			allInt32 := true
			unboxedInputs := make([]int, len(phi.Inputs))
			for i, inID := range phi.Inputs {
				in := g.AllNodes[inID]
				switch {
				case in.Rep == maglev.RepInt32:
					unboxedInputs[i] = inID
				case in.Op == maglev.OpInt32ToTagged:
					unboxedInputs[i] = in.Inputs[0]
				case in.Op == maglev.OpConstTagged && in.ConstVal.Kind == value.KindSmi:
					// Rewrite constant to RepInt32 node in place if safe, or create one.
					in.Op = maglev.OpConstInt32
					in.Rep = maglev.RepInt32
					in.Imm = in.ConstVal.Int
					unboxedInputs[i] = in.ID
				default:
					allInt32 = false
				}
			}
			if !allInt32 {
				continue
			}
			// Check that all uses of phi are CheckedSmiUntag, Phi, or Return/generic
			// that we can safely re-tag if needed.
			safe := true
			for _, b2 := range g.Blocks {
				for _, n := range b2.Nodes {
					for _, in := range n.Inputs {
						if in == phi.ID && n.Op != maglev.OpCheckedSmiUntag && n.Op != maglev.OpReturn {
							safe = false
						}
					}
				}
			}
			if !safe {
				continue
			}

			phi.Rep = maglev.RepInt32
			phi.Inputs = unboxedInputs
			g.Stats.LoopPhisUnboxed++

			// Eliminate all CheckedSmiUntag(phi) -> phi directly!
			for _, b2 := range g.Blocks {
				for _, n := range b2.Nodes {
					if n.Op == maglev.OpCheckedSmiUntag && len(n.Inputs) == 1 && n.Inputs[0] == phi.ID {
						replaceUses(g, n.ID, phi.ID)
						n.Op = maglev.OpNop
						g.Stats.RedundantChecksEliminated++
					}
				}
			}
		}
	}
}

// runConstantFoldAndAlgebraic folds constant arithmetic and simplifies
// algebraic identities (x + 0, x - 0, x * 1, x * 0).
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

// runGVNAndCheckElim deduplicates identical pure expressions and eliminates
// redundant CheckMaps / CheckedSmiUntag checks within each block (and inherited
// from the dominating entry block B0).
func runGVNAndCheckElim(g *Graph) {
	if len(g.Blocks) == 0 {
		return
	}
	entryTable := make(map[gvnKey]int)
	entryMaps := make(map[uint64]bool) // (nodeID << 32) | shapeID

	processBlock := func(blk *maglev.Block, table map[gvnKey]int, maps map[uint64]bool) {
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
			// Any call or store invalidates map assumptions for safety.
			if n.Op == maglev.OpCall || n.Op == maglev.OpGenericStoreNamed {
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
				replaceUses(g, n.ID, existing)
				n.Op = maglev.OpNop
				if n.Op == maglev.OpCheckedSmiUntag {
					g.Stats.RedundantChecksEliminated++
				} else {
					g.Stats.GVNEliminated++
				}
			} else {
				table[k] = n.ID
			}
		}
	}

	processBlock(g.Blocks[0], entryTable, entryMaps)
	for bi := 1; bi < len(g.Blocks); bi++ {
		localTable := make(map[gvnKey]int, len(entryTable))
		for k, v := range entryTable {
			localTable[k] = v
		}
		localMaps := make(map[uint64]bool, len(entryMaps))
		for k, v := range entryMaps {
			localMaps[k] = v
		}
		processBlock(g.Blocks[bi], localTable, localMaps)
	}
}

func isGVNEligible(op maglev.Op) bool {
	switch op {
	case maglev.OpConstInt32, maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag,
		maglev.OpInt32AddWithOverflow, maglev.OpInt32SubWithOverflow, maglev.OpInt32MulWithOverflow,
		maglev.OpInt32AddImmWithOverflow, maglev.OpInt32SubImmWithOverflow, maglev.OpInt32MulImmWithOverflow,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div:
		return true
	default:
		return false
	}
}

// runLICM hoists loop-invariant constants and CheckedSmiUntag/CheckMaps on
// loop-invariant parameters out of loop headers/bodies into block B0 (preheader).
func runLICM(g *Graph) {
	if len(g.Blocks) < 2 {
		return
	}
	preheader := g.Blocks[0]
	// Track nodes defined in B0 (definitely loop-invariant).
	inB0 := make(map[int]bool)
	for _, n := range preheader.Nodes {
		if n.Op != maglev.OpNop {
			inB0[n.ID] = true
		}
	}
	// Find terminator index in preheader so hoisted ops insert right before it.
	termIdx := len(preheader.Nodes)
	if termIdx > 0 {
		last := preheader.Nodes[termIdx-1].Op
		if last == maglev.OpJump || last == maglev.OpBranchIfTrue || last == maglev.OpReturn {
			termIdx--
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
			} else if (n.Op == maglev.OpCheckedSmiUntag || n.Op == maglev.OpCheckMaps) &&
				len(n.Inputs) == 1 && inB0[n.Inputs[0]] {
				canHoist = true
			}
			if canHoist {
				// Insert into preheader before its terminator.
				preheader.Nodes = append(preheader.Nodes, nil)
				copy(preheader.Nodes[termIdx+1:], preheader.Nodes[termIdx:])
				preheader.Nodes[termIdx] = n
				termIdx++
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
	case maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstTagged,
		maglev.OpInt32ToTagged, maglev.OpFloat64ToTagged, maglev.OpBoolToTagged,
		maglev.OpInt32ToFloat64, maglev.OpFloat64Add, maglev.OpFloat64Sub,
		maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpInt32LessThan, maglev.OpInt32LessEqual,
		maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal:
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
