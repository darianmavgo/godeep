// Package turboshaft implements Tier 3 of the V8 pipeline: V8's modern
// CFG-based SSA optimizing compiler with Loop Phi Unboxing, Constant Folding &
// Algebraic Simplification, Global Value Numbering (GVN) + Redundant Check
// Elimination, Loop-Invariant Code Motion (LICM), Escape Analysis / Scalar
// Replacement, Dead Code Elimination, and compact unboxed execution with exact
// deoptimization back to Ignition.
package turboshaft

import (
	"context"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

// Stats records the optimizations applied by the Turboshaft pipeline.
type Stats struct {
	InlinedCalls              int
	LoopPhisUnboxed           int
	ConstantFolds             int
	AlgebraicSimps            int
	GVNEliminated             int
	RedundantChecksEliminated int
	LICMHoisted               int
	ScalarReplacedAllocs      int
	DeadOpsEliminated         int
}

// Graph is the Turboshaft CFG-based SSA graph.
type Graph struct {
	maglev.Graph
	Stats Stats
}

// Code is a compiled and optimized Turboshaft function.
type Code struct {
	Graph *Graph
}

// Run executes a compiled Turboshaft function.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	return maglev.Exec(ctx, host, &ignition.CallInfo{Fn: fn, This: this}, &code.Graph.Graph, args)
}

// Disassemble returns a human-readable Turboshaft IR dump with optimization stats.
func (g *Graph) Disassemble() string {
	var b strings.Builder
	fmt.Fprintf(&b, "TurboshaftGraph %q (blocks=%d, inlined=%d, unboxedPhis=%d, folds=%d, algSimp=%d, gvn=%d, chkElim=%d, licm=%d, scalarRepl=%d, dce=%d)\n",
		g.Bytecode.Name, len(g.Blocks), g.Stats.InlinedCalls,
		g.Stats.LoopPhisUnboxed, g.Stats.ConstantFolds, g.Stats.AlgebraicSimps,
		g.Stats.GVNEliminated, g.Stats.RedundantChecksEliminated,
		g.Stats.LICMHoisted, g.Stats.ScalarReplacedAllocs, g.Stats.DeadOpsEliminated)
	for _, blk := range g.Blocks {
		fmt.Fprintf(&b, "  B%d (loop=%v):\n", blk.ID, blk.IsLoopHeader)
		for _, p := range blk.Phis {
			fmt.Fprintf(&b, "    v%d = Phi(%v) [rep=%d r=%d]\n", p.ID, p.Inputs, p.Rep, p.Reg)
		}
		for _, n := range blk.Nodes {
			if n.Op == maglev.OpNop {
				continue
			}
			fmt.Fprintf(&b, "    v%d = Op(%d) in=%v imm=%d [rep=%d r=%d]\n",
				n.ID, n.Op, n.Inputs, n.Imm, n.Rep, n.Reg)
		}
	}
	return b.String()
}
