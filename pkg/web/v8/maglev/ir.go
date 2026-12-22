// Package maglev implements Tier 2 of the V8 pipeline: a fast CFG/SSA
// optimizing compiler driven by FeedbackVector hints (Smi/Float64 arithmetic,
// CheckMaps + direct slot loads/stores, linear-scan register allocation, and
// exact deoptimization checkpoints back to Ignition).
package maglev

import (
	"fmt"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Rep is the value representation of a Maglev SSA node.
type Rep uint8

const (
	RepTagged Rep = iota
	RepInt32
	RepFloat64
	RepBool
)

// Op identifies a Maglev SSA operation.
type Op uint8

const (
	OpNop Op = iota
	OpParam
	OpConstInt32
	OpConstFloat64
	OpConstTagged
	OpPhi

	// Speculative guards (deopt to Ignition on failure)
	OpCheckedSmiUntag    // Tagged -> Int32 (deopts if not Smi)
	OpCheckedNumberUntag // Tagged -> Float64 (deopts if not numeric)
	OpCheckMaps          // Guards obj.Shape.ID == ShapeID (deopts on mismatch)

	// Conversions
	OpInt32ToTagged   // Int32 -> Tagged Smi
	OpFloat64ToTagged // Float64 -> Tagged Number
	OpBoolToTagged    // Bool -> Tagged Bool
	OpInt32ToFloat64  // Int32 -> Float64

	// Unboxed speculative Int32 arithmetic (deopts on int32 overflow)
	OpInt32AddWithOverflow
	OpInt32SubWithOverflow
	OpInt32MulWithOverflow
	OpInt32AddImmWithOverflow
	OpInt32SubImmWithOverflow
	OpInt32MulImmWithOverflow

	// Unboxed Float64 arithmetic
	OpFloat64Add
	OpFloat64Sub
	OpFloat64Mul
	OpFloat64Div

	// Unboxed comparisons -> Bool
	OpInt32LessThan
	OpInt32LessEqual
	OpInt32GreaterThan
	OpInt32GreaterEqual
	OpInt32Equal
	OpFloat64LessThan
	OpFloat64LessEqual

	// Direct Hidden-Class slot access (after CheckMaps)
	OpLoadTaggedField  // obj.Slots[Slot]
	OpStoreTaggedField // obj.Slots[Slot] = val

	// Generic fallbacks
	OpGenericAdd
	OpGenericSub
	OpGenericMul
	OpGenericDiv
	OpGenericMod
	OpGenericLessThan
	OpGenericLessEqual
	OpGenericEqual
	OpGenericLoadNamed
	OpGenericStoreNamed
	OpLoadGlobal
	OpStoreGlobal
	OpCreateObject
	OpCall

	// Control flow
	OpBranchIfTrue
	OpJump
	OpJumpLoop
	OpReturn
)

// DeoptInfo records the exact Ignition frame state needed to bail out from
// a speculative Maglev guard back into Ignition without losing any live state.
type DeoptInfo struct {
	BytecodePC int
	Reason     string
	AccNode    int   // SSA node ID for accumulator (-1 if undefined)
	RegNodes   []int // SSA node ID per Ignition register (-1 if undefined)
}

// Node is a single SSA value or side-effecting instruction in a Maglev Block.
type Node struct {
	ID          int
	Op          Op
	Rep         Rep
	Inputs      []int
	Imm         int32
	F64         float64
	ConstVal    value.Value
	ShapeID     uint32
	Slot        int
	Name        string
	TrueBlock   int
	FalseBlock  int
	Reg         int // allocated register index within its Rep bank
	Deopt       *DeoptInfo
}

// Block is a basic block in the Maglev CFG.
type Block struct {
	ID            int
	BytecodeStart int
	IsLoopHeader  bool
	Preds         []int
	Succs         []int
	Phis          []*Node
	Nodes         []*Node
}

// Graph is the SSA CFG built by Maglev.
type Graph struct {
	Bytecode   *ignition.BytecodeArray
	Blocks     []*Block
	AllNodes   []*Node
	NumI32Regs int
	NumF64Regs int
	NumValRegs int
	NumBoolReg int
	SpecOps    int // count of feedback-specialized ops emitted
}

// Code is the compiled Maglev artifact ready for execution or codegen.
type Code struct {
	Graph *Graph
}

// Disassemble returns a readable Maglev SSA IR dump.
func (g *Graph) Disassemble() string {
	var b strings.Builder
	fmt.Fprintf(&b, "MaglevGraph %q (blocks=%d, nodes=%d, specialized=%d)\n",
		g.Bytecode.Name, len(g.Blocks), len(g.AllNodes), g.SpecOps)
	for _, blk := range g.Blocks {
		fmt.Fprintf(&b, "  B%d (bc=%d, loop=%v):\n", blk.ID, blk.BytecodeStart, blk.IsLoopHeader)
		for _, p := range blk.Phis {
			fmt.Fprintf(&b, "    v%d = Phi(%v) [rep=%d r=%d]\n", p.ID, p.Inputs, p.Rep, p.Reg)
		}
		for _, n := range blk.Nodes {
			fmt.Fprintf(&b, "    v%d = Op(%d) in=%v imm=%d [rep=%d r=%d]\n",
				n.ID, n.Op, n.Inputs, n.Imm, n.Rep, n.Reg)
		}
	}
	return b.String()
}
