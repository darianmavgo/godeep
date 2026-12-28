package turboshaft

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

// Compile builds a Turboshaft CFG-SSA graph from Ignition bytecode + FeedbackVector,
// runs the full Turboshaft optimization pipeline, and allocates unboxed registers.
func Compile(ba *ignition.BytecodeArray, fb *value.FeedbackVector) (*Code, error) {
	return CompileAt(ba, fb, nil)
}

// CompileAt compiles the code from a loop on, for a function that is in it.
func CompileAt(ba *ignition.BytecodeArray, fb *value.FeedbackVector, at *maglev.Entry) (*Code, error) {
	mg, err := maglev.BuildAt(ba, fb, at)
	if err != nil {
		return nil, fmt.Errorf("turboshaft: %w", err)
	}
	g := &Graph{Graph: *mg}

	// Turboshaft optimization pipeline:
	// 0. Trivial Phi Elimination & Monomorphic Function Inlining (CallIC)
	runTrivialPhiElimination(g)
	runFunctionInlining(g)
	// 1. Escape Analysis & Scalar Replacement (eliminate non-escaping object allocs)
	runEscapeAnalysis(g)
	// 2. Loop Phi Unboxing (SimplifiedLowering: Int32 & Float64 loop accumulators/indices)
	runTrivialPhiElimination(g)
	runPhiUnboxing(g)
	loadElements(g)
	// 3. Constant Folding & Algebraic Simplification (MachineOptimizationReducer)
	runConstantFoldAndAlgebraic(g)
	// 4. Global Value Numbering & Redundant Guard Elimination (ValueNumberingReducer)
	runGVNAndCheckElim(g)
	// 5. Loop-Invariant Code Motion (hoist invariant ops & guards to preheader)
	runLICM(g)
	hoistLoads(g)
	// 6. Dead Code Elimination (strip unused pure ops)
	runDCE(g)
	if err := check(g); err != nil {
		return nil, err
	}
	// 7. Representations, registers and Phi moves
	maglev.Finalize(&g.Graph)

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
		case maglev.OpJump, maglev.OpJumpLoop, maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpBranchIfUndefined, maglev.OpReturn, maglev.OpThrow, maglev.OpExit, maglev.OpBail:
			termIdx--
		}
	}
	blk.Nodes = append(blk.Nodes, nil)
	copy(blk.Nodes[termIdx+1:], blk.Nodes[termIdx:])
	blk.Nodes[termIdx] = n
}

func cloneDeopt(d *maglev.DeoptInfo, reason string) *maglev.DeoptInfo {
	return &maglev.DeoptInfo{BytecodePC: d.BytecodePC, Reason: reason, AccNode: d.AccNode, RegNodes: append([]int(nil), d.RegNodes...), Site: d.Site}
}

// replaceUses rewrites all references to oldID with newID across the graph
// (including DeoptInfo snapshots so deoptimization remains exact).
func replaceUses(g *Graph, oldID, newID int) {
	if oldID == newID {
		return
	}
	eachUse(g, func(id *int) {
		if *id == oldID {
			*id = newID
		}
	})
}

// eachUse calls f with every reference to a value in the graph.
func eachUse(g *Graph, f func(id *int)) {
	for _, blk := range g.Blocks {
		for _, phi := range blk.Phis {
			for i := range phi.Inputs {
				f(&phi.Inputs[i])
			}
		}
		for _, n := range blk.Nodes {
			for i := range n.Inputs {
				f(&n.Inputs[i])
			}
			n.Deopt.Refs(f)
		}
	}
}

// runTrivialPhiElimination collapses Phis whose non-self inputs are identical
// (e.g. loop-invariant registers `Phi(v0, self)`) and prunes dead Phis with zero
// uses (such as unused loop-header accumulator Phis on `for (...; ...; i++)`),
// exposing direct defs to LICM, GVN, and Loop Phi Unboxing.
func runTrivialPhiElimination(g *Graph) {
	// to has what stands for a value from now on. The graph is rewritten once
	// for all of a round.
	to := make([]int, len(g.AllNodes))
	for i := range to {
		to[i] = i
	}
	now := func(id int) int {
		if id < 0 {
			return id
		}
		for to[id] != id {
			to[id] = to[to[id]]
			id = to[id]
		}
		return id
	}
	used := make([]bool, len(g.AllNodes))
	for {
		changed, replaced := false, false
		clear(used)
		use := func(id *int) {
			if *id >= 0 {
				used[*id] = true
			}
		}
		for _, blk := range g.Blocks {
			for _, p := range blk.Phis {
				for i, in := range p.Inputs {
					if in != p.ID {
						use(&p.Inputs[i])
					}
				}
			}
			for _, n := range blk.Nodes {
				if n.Op == maglev.OpNop {
					continue
				}
				for i := range n.Inputs {
					use(&n.Inputs[i])
				}
				n.Deopt.Refs(use)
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
					if inID = now(inID); inID == phi.ID {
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
					to[phi.ID] = base
					phi.Op = maglev.OpNop
					changed, replaced = true, true
				} else {
					kept = append(kept, phi)
				}
			}
			blk.Phis = kept
		}
		if replaced {
			eachUse(g, func(id *int) { *id = now(*id) })
		}
		if !changed {
			break
		}
	}
}

// sameRealm reports whether code of a may run as part of b.
func sameRealm(a, b *ignition.BytecodeArray) bool {
	s, t := a.Src(), b.Src()
	return s == t || s != nil && t != nil && s.Realm == t.Realm
}

// clobbers reports whether op may run script or change the shape of an object.
func clobbers(op maglev.Op) bool {
	if isGVNEligible(op) || isPureOp(op) {
		return false
	}
	switch op {
	case maglev.OpNop, maglev.OpPhi, maglev.OpCheckMaps, maglev.OpCheckFunction,
		maglev.OpLoadTaggedField, maglev.OpStoreTaggedField, maglev.OpLoadPolymorphicField, maglev.OpStorePolymorphicField,
		maglev.OpCreateObject, maglev.OpCreateArray, maglev.OpCloneArray, maglev.OpCreateRegExp, maglev.OpCreateClosure,
		maglev.OpLoadContext, maglev.OpStoreContext, maglev.OpThrowIfHole, maglev.OpRequireObject,
		maglev.OpEnterTry, maglev.OpLeaveTry,
		maglev.OpPushEnv, maglev.OpPopEnv, maglev.OpCopyEnv,
		maglev.OpBranchIfTrue, maglev.OpBranchIfNullish, maglev.OpBranchIfUndefined, maglev.OpJump, maglev.OpJumpLoop,
		maglev.OpReturn, maglev.OpThrow, maglev.OpExit, maglev.OpBail, maglev.OpLoadSlot, maglev.OpStoreSlot, maglev.OpLoadBySymbol, maglev.OpLoadLength, maglev.OpLoadGetter, maglev.OpLoadElement:
		return false
	}
	return true
}

// loadElements makes reads by a number, which may run script, ones of elements.
func loadElements(g *Graph) {
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if n.Op != maglev.OpGetKeyed || n.Deopt == nil || n.Deopt.Reason != ignition.ElementGuess {
				continue
			}
			if g.AllNodes[n.Inputs[1]].Rep == maglev.RepInt32 {
				n.Op = maglev.OpLoadElement
			} else {
				n.Deopt = nil
			}
		}
	}
}

func clobbered(g *Graph) bool {
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if clobbers(n.Op) {
				return true
			}
		}
	}
	return false
}

// runEscapeAnalysis removes objects that are only used, by property name, in
// the block that creates them: reads of a property become the value written.
// A guard that may fail while the object is live learns how to make it.
func runEscapeAnalysis(g *Graph) {
	for _, blk := range g.Blocks {
		for _, alloc := range blk.Nodes {
			if alloc.Op == maglev.OpCreateObject && !escapes(g, blk, alloc.ID) && replaceObject(g, blk, alloc, false) {
				replaceObject(g, blk, alloc, true)
				g.Stats.ScalarReplacedAllocs++
			}
		}
	}
}

// escapes reports whether object id is used by anything but property accesses
// in blk.
func escapes(g *Graph, blk *maglev.Block, id int) bool {
	for _, b := range g.Blocks {
		for _, p := range b.Phis {
			for _, in := range p.Inputs {
				if in == id {
					return true
				}
			}
		}
		for _, n := range b.Nodes {
			for i, in := range n.Inputs {
				if in != id || n.Op == maglev.OpNop {
					continue
				}
				switch n.Op {
				case maglev.OpDefineNamed, maglev.OpGenericStoreNamed, maglev.OpStoreTaggedField,
					maglev.OpGenericLoadNamed, maglev.OpLoadTaggedField, maglev.OpCheckMaps:
					if i != 0 || b != blk {
						return true
					}
				default:
					return true
				}
			}
		}
	}
	return false
}

// replaceObject follows the properties of alloc through blk. It reports
// whether every access is understood and, if commit is set, removes them.
func replaceObject(g *Graph, blk *maglev.Block, alloc *maglev.Node, commit bool) bool {
	var keys []string
	var vals []int
	shape := uint32(0)
	live := false
	describe := func(d *maglev.DeoptInfo) {
		uses := false
		d.Refs(func(id *int) { uses = uses || *id == alloc.ID })
		if uses && commit {
			d.Virtual = append(d.Virtual, maglev.Virtual{Node: alloc.ID, Keys: append([]string(nil), keys...), Vals: append([]int(nil), vals...)})
		}
	}
	for _, n := range blk.Nodes {
		if n == alloc {
			live = true
			continue
		}
		if !live || n.Op == maglev.OpNop {
			continue
		}
		if len(n.Inputs) == 0 || n.Inputs[0] != alloc.ID {
			describe(n.Deopt)
			continue
		}
		i := n.Slot
		switch n.Op {
		case maglev.OpDefineNamed, maglev.OpGenericStoreNamed, maglev.OpGenericLoadNamed:
			i = slices.Index(keys, n.Name)
		case maglev.OpCheckMaps:
			if n.ShapeID != shape {
				return false
			}
			if commit {
				n.Op = maglev.OpNop
			}
			continue
		}
		if n.Op == maglev.OpDefineNamed && i < 0 {
			if n.IC.Chain == nil || n.IC.Chain.Next == nil || n.Name == "__proto__" {
				return false
			}
			keys, vals, shape = append(keys, n.Name), append(vals, n.Inputs[1]), n.IC.Chain.Next.ID
		} else if i < 0 || i >= len(keys) {
			return false
		} else if n.Op == maglev.OpGenericLoadNamed || n.Op == maglev.OpLoadTaggedField {
			if commit {
				replaceUses(g, n.ID, vals[i])
			}
		} else {
			vals[i] = n.Inputs[1]
		}
		if commit {
			n.Op = maglev.OpNop
		}
	}
	for _, b := range g.Blocks {
		if b != blk {
			for _, n := range b.Nodes {
				describe(n.Deopt)
			}
		}
	}
	if commit {
		alloc.Op = maglev.OpNop
	}
	return true
}

// runPhiUnboxing gives a number or a condition instead of a tagged value to
// every Phi that only ever has those: loop counters, sums, flags, and what they
// are merged with in the loop. That holds for Phis that depend on each other if
// it holds for all else that goes into them. What a loop starts with is checked
// before it, if the loop needs a number.
func runPhiUnboxing(g *Graph) {
	const none, ints, floats, conds, other = 0, 1, 2, 3, 4
	kind := map[int]int{}
	join := func(a, b int) int {
		if a+b > conds && a != b && a != none && b != none {
			return other
		}
		return max(a, b)
	}
	of := func(id int) int {
		if id < 0 {
			return other
		}
		switch n := g.AllNodes[id]; {
		case n.Rep == maglev.RepInt32, n.Op == maglev.OpInt32ToTagged:
			return ints
		case n.Rep == maglev.RepFloat64, n.Op == maglev.OpFloat64ToTagged:
			return floats
		case n.Op == maglev.OpConstTagged && n.ConstVal.Kind() == value.KindSmi:
			return ints
		case n.Op == maglev.OpConstTagged && n.ConstVal.Kind() == value.KindNumber:
			return floats
		case n.Rep == maglev.RepBool, n.Op == maglev.OpBoolToTagged, n.Op == maglev.OpConstTagged && n.ConstVal.Kind() == value.KindBool:
			return conds
		case n.Op == maglev.OpPhi && n.Rep == maglev.RepTagged:
			return kind[id]
		}
		return other
	}
	// wanted is what the loops check their Phis for.
	wanted := map[int]int{}
	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpCheckedSmiUntag:
				wanted[n.Inputs[0]] = max(wanted[n.Inputs[0]], ints)
			case maglev.OpCheckedNumberUntag:
				wanted[n.Inputs[0]] = floats
			}
		}
	}
	// guard returns the end of the block before a loop if a check can go there.
	guard := func(blk *maglev.Block, i int) *maglev.Node {
		if l := g.Blocks[blk.Preds[i]].Nodes; blk.IsLoopHeader && len(l) > 0 {
			if j := l[len(l)-1]; j.Op == maglev.OpJump && j.Deopt != nil {
				return j
			}
		}
		return nil
	}
	for changed := true; changed; {
		changed = false
		for _, blk := range g.Blocks {
			for _, phi := range blk.Phis {
				if phi.Rep != maglev.RepTagged {
					continue
				}
				k := kind[phi.ID]
				if len(phi.Inputs) != len(blk.Preds) || slices.Contains(blk.Preds, -1) {
					k = other
				}
				for i, id := range phi.Inputs {
					x := of(id)
					if w := wanted[phi.ID]; x == other && k != other && w != none && g.AllNodes[id].Op != maglev.OpConstTagged && guard(blk, i) != nil {
						x = w
					}
					k = join(k, x)
				}
				if k != kind[phi.ID] {
					kind[phi.ID], changed = k, true
				}
			}
		}
	}

	number := func(id int) bool { return kind[id] == ints || kind[id] == floats }
	reps := []maglev.Rep{ints: maglev.RepInt32, floats: maglev.RepFloat64, conds: maglev.RepBool}
	for _, blk := range g.Blocks {
		for _, phi := range blk.Phis {
			if k := kind[phi.ID]; k != none && k != other {
				phi.Rep = reps[k]
				g.Stats.LoopPhisUnboxed++
			}
		}
	}
	for _, blk := range g.Blocks {
		for _, phi := range blk.Phis {
			if phi.Rep == maglev.RepTagged || kind[phi.ID] == none {
				continue
			}
			for i, id := range phi.Inputs {
				in := g.AllNodes[id]
				if in.Op == maglev.OpInt32ToTagged || in.Op == maglev.OpFloat64ToTagged || in.Op == maglev.OpBoolToTagged {
					id = in.Inputs[0]
					in = g.AllNodes[id]
				}
				if in.Rep != phi.Rep {
					var c *maglev.Node
					switch {
					case phi.Rep == maglev.RepBool:
						c = newGraphNode(g, maglev.OpConstBool, maglev.RepBool)
						if in.ConstVal.Bool() {
							c.Imm = 1
						}
					case in.Op == maglev.OpConstTagged && phi.Rep == maglev.RepInt32:
						c = newGraphNode(g, maglev.OpConstInt32, maglev.RepInt32)
						c.Imm = in.ConstVal.Int()
					case in.Op == maglev.OpConstTagged:
						c = newGraphNode(g, maglev.OpConstFloat64, maglev.RepFloat64)
						c.F64 = in.ConstVal.ToNumber()
					case in.Op == maglev.OpConstInt32:
						c = newGraphNode(g, maglev.OpConstFloat64, maglev.RepFloat64)
						c.F64 = float64(in.Imm)
					case in.Rep == maglev.RepTagged:
						op := maglev.OpCheckedSmiUntag
						if phi.Rep == maglev.RepFloat64 {
							op = maglev.OpCheckedNumberUntag
						}
						c = newGraphNode(g, op, phi.Rep, id)
						d := guard(blk, i).Deopt
						c.Deopt = cloneDeopt(d, d.Reason)
					default:
						c = newGraphNode(g, maglev.OpInt32ToFloat64, maglev.RepFloat64, id)
					}
					insertBeforeTerminator(g.Blocks[blk.Preds[i]], c)
					id = c.ID
				}
				phi.Inputs[i] = id
			}
		}
	}

	for _, blk := range g.Blocks {
		for _, n := range blk.Nodes {
			if len(n.Inputs) != 1 || !number(n.Inputs[0]) {
				continue
			}
			same := false
			switch ints := kind[n.Inputs[0]] == ints; n.Op {
			case maglev.OpCheckedSmiUntag, maglev.OpTruncateToInt32:
				same = ints
			case maglev.OpCheckedNumberUntag:
				if same = !ints; ints {
					n.Op, n.Deopt = maglev.OpInt32ToFloat64, nil
					g.Stats.RedundantChecksEliminated++
				}
			}
			if same {
				replaceUses(g, n.ID, n.Inputs[0])
				n.Op = maglev.OpNop
				g.Stats.RedundantChecksEliminated++
			}
		}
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
					if s >= math.MinInt32 && s <= math.MaxInt32 && !(s == 0 && a.Imm|b.Imm < 0) {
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
				} else if a.Op == maglev.OpConstInt32 {
					s := int64(a.Imm) * int64(n.Imm)
					if s >= math.MinInt32 && s <= math.MaxInt32 && !(s == 0 && a.Imm|n.Imm < 0) {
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
// block, and those that all ways to it go through: the blocks before it, as long
// as there is only one way to them, and the entry block. It also knows what the
// fields of objects hold that were read or written on the way.
func runGVNAndCheckElim(g *Graph) {
	if len(g.Blocks) == 0 {
		return
	}
	type field struct{ obj, slot int }
	type known struct {
		table  map[gvnKey]int
		maps   map[uint64]bool // (nodeID << 32) | shapeID
		fns    map[fnChkKey]bool
		fields map[field]int
	}
	ends := make([]*known, len(g.Blocks))

	processBlock := func(blk *maglev.Block, k *known) {
		table, maps, fns, fields := k.table, k.maps, k.fns, k.fields
		for _, n := range blk.Nodes {
			switch n.Op {
			case maglev.OpNop:
				continue
			case maglev.OpLoadTaggedField:
				f := field{n.Inputs[0], n.Slot}
				if v, ok := fields[f]; ok {
					replaceUses(g, n.ID, v)
					n.Op = maglev.OpNop
					g.Stats.GVNEliminated++
				} else {
					fields[f] = n.ID
				}
				continue
			case maglev.OpStoreTaggedField:
				for f := range fields { // of what may be the same object
					if f.slot == n.Slot {
						delete(fields, f)
					}
				}
				fields[field{n.Inputs[0], n.Slot}] = n.Inputs[1]
				continue
			case maglev.OpStorePolymorphicField:
				clear(fields)
				continue
			case maglev.OpCheckedSmiUntag:
				if in := g.AllNodes[n.Inputs[0]]; in.Op == maglev.OpInt32ToTagged {
					replaceUses(g, n.ID, in.Inputs[0])
					n.Op = maglev.OpNop
					g.Stats.RedundantChecksEliminated++
					continue
				}
			case maglev.OpCheckedNumberUntag:
				if in := g.AllNodes[n.Inputs[0]]; in.Op == maglev.OpFloat64ToTagged {
					replaceUses(g, n.ID, in.Inputs[0])
					n.Op = maglev.OpNop
					g.Stats.RedundantChecksEliminated++
					continue
				}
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
			if clobbers(n.Op) {
				clear(maps)
				clear(fields)
				continue
			}
			if !isGVNEligible(n.Op) && n.Op != maglev.OpLoadThis {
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

	entry := &known{map[gvnKey]int{}, map[uint64]bool{}, map[fnChkKey]bool{}, map[field]int{}}
	ends[0] = entry
	processBlock(g.Blocks[0], entry)
	pure := !clobbered(g)
	for bi := 1; bi < len(g.Blocks); bi++ {
		from, only := entry, false
		if p := g.Blocks[bi].Preds; len(p) == 1 && p[0] >= 0 && p[0] < bi {
			from, only = ends[p[0]], true
		}
		k := &known{table: maps.Clone(from.table), fns: maps.Clone(from.fns), maps: map[uint64]bool{}, fields: map[field]int{}}
		// Code between the entry and another block may change what was checked.
		if only || pure {
			k.maps = maps.Clone(from.maps)
		}
		if only {
			k.fields = maps.Clone(from.fields)
		}
		ends[bi] = k
		processBlock(g.Blocks[bi], k)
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
		maglev.OpFloat64Pow, maglev.OpFloat64Mod, maglev.OpFloat64Negate, maglev.OpInt32Mod, maglev.OpTruncateToInt32:
		return true
	default:
		return false
	}
}

// runLICM hoists constants and speculative guards on values from outside a
// loop out of the loop's header into the block that enters the loop.
func runLICM(g *Graph) {
	pure := !clobbered(g)
	at := map[int]int{} // block of each node
	for bi, blk := range g.Blocks {
		for _, n := range blk.Phis {
			at[n.ID] = bi
		}
		for _, n := range blk.Nodes {
			at[n.ID] = bi
		}
	}
	for bi, blk := range g.Blocks {
		if !blk.IsLoopHeader || len(blk.Preds) < 2 {
			continue
		}
		// There has to be one way in: what the first holds, the others have not
		// computed. A loop that goes round through a catch block, which is not in
		// the graph, may have several and no way back.
		if blk.Preds[0] < 0 || blk.Preds[0] >= bi || slices.ContainsFunc(blk.Preds[1:], func(p int) bool { return p < bi }) {
			continue
		}
		pre := g.Blocks[blk.Preds[0]]
		if len(pre.Succs) != 1 {
			continue
		}
		// outside returns the value that id has when the loop is entered.
		outside := func(id int) (int, bool) {
			if id >= 0 && at[id] == bi {
				if n := g.AllNodes[id]; n.Op == maglev.OpPhi {
					return n.Inputs[0], true
				}
				return 0, false
			}
			return id, id < 0 || at[id] < bi
		}
		var kept []*maglev.Node
		effects := false
		for _, n := range blk.Nodes {
			hoist := n.Op == maglev.OpConstInt32 || n.Op == maglev.OpConstFloat64
			switch n.Op {
			case maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag, maglev.OpTruncateToInt32, maglev.OpCheckMaps, maglev.OpCheckFunction:
				if effects || at[n.Inputs[0]] >= bi || n.Op == maglev.OpCheckMaps && !pure {
					break
				}
				// A failure now happens on entry to the loop: the state must
				// be known there.
				d := cloneDeopt(n.Deopt, n.Deopt.Reason)
				d.Virtual = n.Deopt.Virtual
				hoist = len(d.Virtual) == 0
				d.Refs(func(id *int) {
					o, ok := outside(*id)
					if *id = o; !ok {
						hoist = false
					}
				})
				if hoist {
					n.Deopt = d
				}
			}
			if hoist {
				insertBeforeTerminator(pre, n)
				at[n.ID] = pre.ID
				g.Stats.LICMHoisted++
				continue
			}
			switch n.Op {
			case maglev.OpCheckMaps, maglev.OpCheckFunction, maglev.OpLoadSlot, maglev.OpLoadBySymbol, maglev.OpLoadLength, maglev.OpLoadGetter:
			default:
				effects = effects || !isPureOp(n.Op) && !isGVNEligible(n.Op)
			}
			kept = append(kept, n)
		}
		blk.Nodes = kept
	}
}

// hoistLoads moves what always comes out the same from the body of a loop to
// the block that enters it: guards, and reads of properties that nothing in the
// loop writes. A guard that fails there gives up at the start of the loop, and
// the function then does without (NoLoopGuards), as the loop may end before it.
func hoistLoads(g *Graph) {
	at := make([]int, len(g.AllNodes)) // block of each node
	for bi, blk := range g.Blocks {
		for _, n := range blk.Phis {
			at[n.ID] = bi
		}
		for _, n := range blk.Nodes {
			at[n.ID] = bi
		}
	}
	for bi := len(g.Blocks) - 1; bi > 0; bi-- { // inner loops first
		head := g.Blocks[bi]
		if !head.IsLoopHeader || len(head.Preds) != 2 || head.Preds[0] < 0 || head.Preds[0] >= bi || head.Preds[1] < bi {
			continue
		}
		pre, latch := g.Blocks[head.Preds[0]], head.Preds[1]
		if len(pre.Succs) != 1 || len(pre.Nodes) == 0 {
			continue
		}
		jump := pre.Nodes[len(pre.Nodes)-1]
		if jump.Op != maglev.OpJump || jump.Deopt == nil {
			continue
		}
		in := loopBlocks(g, bi, latch, -1)
		stored := map[int]bool{} // slots
		quiet := true
		for b := range in {
			for _, n := range g.Blocks[b].Nodes {
				switch {
				case clobbers(n.Op):
					quiet = false
				case n.Op == maglev.OpStoreTaggedField:
					stored[n.Slot] = true
				case n.Op == maglev.OpStorePolymorphicField:
					for _, p := range n.Poly {
						stored[int(p.Slot)] = true
					}
				}
			}
		}
		for b := bi; b < len(g.Blocks); b++ {
			if !in[b] || b != latch && loopBlocks(g, bi, latch, b)[bi] {
				continue // not on every way around
			}
			blk := g.Blocks[b]
			checked := map[int]bool{} // objects whose shape is still checked here
			kept := blk.Nodes[:0:0]
			for _, n := range blk.Nodes {
				ok := len(n.Inputs) == 1 && !in[at[n.Inputs[0]]]
				switch n.Op {
				case maglev.OpLoadThis:
					ok = true
				case maglev.OpCheckedSmiUntag, maglev.OpCheckedNumberUntag, maglev.OpTruncateToInt32, maglev.OpCheckFunction:
				case maglev.OpCheckMaps, maglev.OpLoadLength:
					ok = ok && quiet && n.CalleeTarget == nil
					if n.Op == maglev.OpCheckMaps && !ok && len(n.Inputs) == 1 {
						checked[n.Inputs[0]] = true
					}
				case maglev.OpLoadTaggedField:
					ok = ok && quiet && !stored[n.Slot] && !checked[n.Inputs[0]]
				default:
					ok = false
				}
				if !ok {
					kept = append(kept, n)
					continue
				}
				if n.Deopt != nil {
					n.Deopt = cloneDeopt(jump.Deopt, ignition.LoopGuard)
					n.Deopt.Virtual = jump.Deopt.Virtual
				}
				insertBeforeTerminator(pre, n)
				at[n.ID] = pre.ID
				g.Stats.LICMHoisted++
			}
			blk.Nodes = kept
		}
	}
}

// loopBlocks returns the blocks of the loop from head to latch on ways to latch
// that don't go through block without. It has head if there is such a way.
func loopBlocks(g *Graph, head, latch, without int) map[int]bool {
	in := map[int]bool{latch: true}
	for todo := []int{latch}; len(todo) > 0; {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if b == head {
			continue
		}
		for _, p := range g.Blocks[b].Preds {
			if p >= 0 && p != without && !in[p] {
				in[p] = true
				todo = append(todo, p)
			}
		}
	}
	return in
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
			n.Deopt.Refs(func(id *int) { used[*id] = true })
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
	case maglev.OpParam, maglev.OpLoadThis, maglev.OpEntryReg,
		maglev.OpConstInt32, maglev.OpConstFloat64, maglev.OpConstTagged,
		maglev.OpInt32ToTagged, maglev.OpFloat64ToTagged, maglev.OpBoolToTagged,
		maglev.OpInt32ToFloat64,
		maglev.OpInt32BitAnd, maglev.OpInt32BitOr, maglev.OpInt32BitXor, maglev.OpInt32BitNot,
		maglev.OpInt32Shl, maglev.OpInt32Shr, maglev.OpInt32UShr,
		maglev.OpFloat64Add, maglev.OpFloat64Sub, maglev.OpFloat64Mul, maglev.OpFloat64Div,
		maglev.OpFloat64Pow, maglev.OpFloat64Mod, maglev.OpFloat64Negate,
		maglev.OpInt32LessThan, maglev.OpInt32LessEqual,
		maglev.OpInt32GreaterThan, maglev.OpInt32GreaterEqual, maglev.OpInt32Equal,
		maglev.OpFloat64LessThan, maglev.OpFloat64LessEqual,
		maglev.OpFloat64GreaterThan, maglev.OpFloat64GreaterEqual, maglev.OpFloat64Equal,
		maglev.OpLogicalNot, maglev.OpTypeOf, maglev.OpTypeOfIs, maglev.OpIterReg:
		return true
	default:
		return false
	}
}
