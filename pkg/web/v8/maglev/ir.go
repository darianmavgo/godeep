// Package maglev implements Tier 2 of the V8 pipeline: a fast CFG/SSA
// optimizing compiler driven by FeedbackVector hints (Smi/Float64 arithmetic,
// bitwise/shift specialization, monomorphic & polymorphic CheckMaps + direct
// slot loads/stores, dense Array/TypedArray indexing, closures, methods/this,
// constructors, linear-scan register allocation, and exact deoptimization
// checkpoints back to Ignition).
package maglev

import (
	"context"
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
	OpLoadThis
	OpConstInt32
	OpConstFloat64
	OpConstTagged
	OpConstBool // Imm is 1 for true
	OpPhi

	// Speculative guards (deopt to Ignition on failure)
	OpCheckedSmiUntag    // Tagged -> Int32 (deopts if not Smi)
	OpCheckedNumberUntag // Tagged -> Float64 (deopts if not a Number)
	OpTruncateToInt32    // Number -> Int32 as bitwise operators convert (deopts if not a Number)
	OpCheckMaps          // Guards obj.Shape.ID == ShapeID (deopts on mismatch)
	OpCheckFunction      // Guards that val is a closure of CalleeTarget's function (deopts on mismatch, used for inlining)

	// Conversions
	OpInt32ToTagged   // Int32 -> Tagged Smi
	OpFloat64ToTagged // Float64 -> Tagged Number
	OpBoolToTagged    // Bool -> Tagged Bool
	OpInt32ToFloat64  // Int32 -> Float64

	// Unboxed speculative Int32 arithmetic (deopts on int32 overflow)
	OpInt32AddWithOverflow
	OpInt32SubWithOverflow
	OpInt32MulWithOverflow
	OpInt32Mod // deopts on division by zero and a result of -0
	OpInt32AddImmWithOverflow
	OpInt32SubImmWithOverflow
	OpInt32MulImmWithOverflow
	OpInt32NegateWithOverflow

	// Unboxed Int32 bitwise & shifts
	OpInt32BitAnd
	OpInt32BitOr
	OpInt32BitXor
	OpInt32BitNot
	OpInt32Shl
	OpInt32Shr
	OpInt32UShr

	// Unboxed Float64 arithmetic
	OpFloat64Add
	OpFloat64Sub
	OpFloat64Mul
	OpFloat64Div
	OpFloat64Pow
	OpFloat64Mod
	OpFloat64Negate

	// Unboxed comparisons -> Bool
	OpInt32LessThan
	OpInt32LessEqual
	OpInt32GreaterThan
	OpInt32GreaterEqual
	OpInt32Equal
	OpFloat64LessThan
	OpFloat64LessEqual
	OpFloat64GreaterThan
	OpFloat64GreaterEqual
	OpFloat64Equal

	// Direct Hidden-Class slot access (monomorphic & polymorphic IC)
	OpLoadTaggedField       // obj.Slots[Slot] after OpCheckMaps
	OpStoreTaggedField      // obj.Slots[Slot] = val after OpCheckMaps
	OpLoadPolymorphicField  // 2..4 ShapeID -> Slot dispatch (deopts on unseen shape)
	OpStorePolymorphicField // 2..4 ShapeID -> Slot store (deopts on unseen shape)

	// Dense Array / TypedArray / Object keyed access & construction
	OpCreateObject
	OpCreateArray
	OpCloneArray
	OpCreateRegExp
	OpCreateClosure
	OpDefineNamed // property of an object literal
	OpGetKeyed
	OpSetKeyed

	// Closures & Globals
	OpLoadGlobal
	OpStoreGlobal
	OpLoadContext  // Slot of the Env Imm levels up; Name: check for the hole
	OpStoreContext // the same
	OpPushEnv      // the current Env becomes a new one for Scopes[Imm]
	OpPopEnv
	OpCopyEnv
	OpThrowIfHole
	OpGetPrivate
	OpSetPrivate

	// Unary & Generic fallbacks
	OpLogicalNot
	OpTypeOf
	OpTypeOfIs       // typeof is Name
	OpGenericUnary   // Imm is the bytecode
	OpGenericBinary  // Imm is the bytecode
	OpGenericCompare // Imm is the bytecode; ConstVal: the right side, if that is a constant
	OpGenericLoadNamed
	OpGenericStoreNamed
	OpRequireObject // TypeError for undefined and null
	OpRuntime       // whatever ignition.RuntimeOp does for the bytecode at PC; Slot: iterator operation (Iter)
	OpIterReg       // register Imm of the iterator that the OpRuntime before it used
	OpEnterTry      // a handler at bytecode Imm catches what follows
	OpLeaveTry

	// Calls & Construction
	OpCall
	OpCallMethod
	OpConstruct

	// Control flow
	OpBranchIfTrue
	OpBranchIfNullish
	OpBranchIfUndefined
	OpJump
	OpJumpLoop
	OpReturn
	OpThrow

	// A node and the one after it at once, only in an Ins. The second one stays
	// in the code, for what it needs and for who starts there.
	OpCheckMapsLoad
	OpCheckMapsStore
	OpInt32EqualBranch
	OpInt32LessThanBranch
	OpGenericCompareBranch
	OpEnd // of a block that does not say where to go on

	// Of code that is entered at a loop (Entry).
	OpEntryReg // register Imm of the frame that ran until then
	OpExit     // back to that frame, for a loop around this one

	// In the body of an inlined function.
	OpLoadSlot     // OpLoadContext in the function that is the input
	OpStoreSlot    // OpStoreContext in the function that is the second input
	OpLoadBySymbol // a property without a getter
	OpLoadLength   // of an array or a string
	OpLoadGetter   // the getter of a property on the prototype chain
	OpLoadElement  // of an array, a string or a typed array, by an Int32
	OpBail         // make the call in Ignition: it does what the body can't
)

// DeoptInfo records the exact Ignition frame state needed to bail out from
// a speculative Maglev guard back into Ignition without losing any live state.
// What may throw inside a try has one too: the handler runs in Ignition.
type DeoptInfo struct {
	BytecodePC int
	Reason     string
	AccNode    int       // SSA node ID for accumulator (-1 if undefined)
	RegNodes   []int     // SSA node ID per Ignition register (-1 if undefined)
	Virtual    []Virtual // objects that escape analysis removed

	Site *value.PropertyIC // of the property access, if its object's shape is the reason
}

// Virtual is an object to be made when the code gives up.
type Virtual struct {
	Node int
	Keys []string
	Vals []int // SSA node IDs
}

// Refs calls f with every node ID in d.
func (d *DeoptInfo) Refs(f func(*int)) {
	if d == nil {
		return
	}
	f(&d.AccNode)
	for i := range d.RegNodes {
		f(&d.RegNodes[i])
	}
	for _, v := range d.Virtual {
		for i := range v.Vals {
			f(&v.Vals[i])
		}
	}
}

// Slot of an OpRuntime that works on an iterator.
const (
	IterOther = 1 + iota
	IterStep  // the next element, which OpGetIterator made easy for arrays
)

// Node is a single SSA value or side-effecting instruction in a Maglev Block.
type Node struct {
	ID           int
	Op           Op
	Rep          Rep
	InRep        Rep  // representation of the input that may have several; set by Finalize
	Strict       bool // failed assignments throw; an undeclared typeof does not
	Imm          int32
	ShapeID      uint32
	Inputs       []int
	F64          float64
	ConstVal     *value.Value // of OpConstTagged and OpCloneArray
	Slot         int
	Poly         []value.PropertyICEntry
	CalleeTarget *value.Function
	Name         string
	TrueBlock    int
	FalseBlock   int
	IC           *value.PropertyIC
	Getter       *value.Function // what an OpGenericLoadNamed has called so far, if it is one
	Env          *value.Env      // of an OpLoadSlot in the first function that was called
	Cold         bool            // has not run in Ignition
	PC           int             // bytecode the node comes from
	Deopt        *DeoptInfo

	// Set by Finalize.
	Reg  int // register within its Rep bank
	T, F *Edge
	Args []int32 // registers of all inputs
}

// Ins is a Node as it is executed: what most operations need is next to each
// other in memory, in the order of execution. The rest is in the Node. R1 of a
// jump is where in Graph.Run it goes, and R2 if the condition is false, or -1 if
// something has to move into Phis first. Slot of a constant is its index in
// Graph.Consts, and R1 that of the right side of a comparison if Slot is 1.
type Ins struct {
	Op         Op
	InRep      Rep
	Reg        int32
	R0, R1, R2 int32
	Imm        int32
	Slot       int32
	ShapeID    uint32
	*Node
}

// Edge is a jump to a block and what to move into its Phis, in order.
type Edge struct {
	To    int
	Block *Block
	Moves []Move
}

// Move copies one register of a bank.
type Move struct {
	Rep      Rep
	Dst, Src int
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
	Code          []Ins // of Nodes, made by Finalize: a part of Run
	Start         int   // where that is in Run
	Native        any   // for the Native of the graph
}

// Graph is the SSA CFG built by Maglev.
type Graph struct {
	Bytecode   *ignition.BytecodeArray
	Blocks     []*Block
	AllNodes   []*Node // by ID; nil once Finalize has found that nothing uses it
	NumI32Regs int
	NumF64Regs int
	NumValRegs int
	NumBoolReg int
	Run        []Ins         // the code of all blocks, made by Finalize
	Consts     []value.Value // of Run
	SpecOps    int           // count of feedback-specialized ops emitted
	Native     Native
}

// Native runs loops of a graph as machine code (package native).
type Native interface {
	// Loop goes around the loop that head starts for as long as it can, with
	// the registers of the graph. It returns where to go on, and whether that
	// is a stop to look if the script is to end. Without machine code for the
	// loop that is head itself.
	Loop(ctx context.Context, g *Graph, head *Block, vals []value.Value, i32 []int32, f64 []float64, bools []bool) (blk *Block, at int, pause bool)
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

// Ref returns v for Node.ConstVal.
func Ref(v value.Value) *value.Value { return &v }
