// Package ignition implements Tier 0 of the V8 pipeline: an accumulator-and-
// register bytecode ISA, AST-to-bytecode compiler, and profiling interpreter
// with feedback collection, OSR triggers, and deoptimization entry points.
package ignition

import (
	"fmt"
	"strings"

	"godeep/pkg/web/v8/value"
)

// Opcode identifies an Ignition bytecode instruction.
type Opcode uint8

const (
	OpNop Opcode = iota

	// Loads into accumulator
	OpLdaZero
	OpLdaSmi       // acc = Smi(A)
	OpLdaConstant  // acc = Constants[A]
	OpLdaUndefined // acc = undefined
	OpLdaNull      // acc = null
	OpLdaTrue      // acc = true
	OpLdaFalse     // acc = false
	OpLdaThis      // acc = this
	OpLdar         // acc = regs[A]
	OpStar         // regs[A] = acc
	OpMov          // regs[B] = regs[A]

	// Globals & Closures
	OpLdaGlobal // acc = global[Names[A]]
	OpStaGlobal // global[Names[A]] = acc
	OpLdaClosureVar // acc = env.Get(Names[A])
	OpStaClosureVar // env.Set(Names[A], acc)

	// Binary ops: acc = regs[A] <op> acc  (FBSlot = BinaryOp feedback index)
	OpAdd
	OpSub
	OpMul
	OpDiv
	OpMod
	OpBitwiseAnd
	OpBitwiseOr
	OpBitwiseXor
	OpShiftLeft
	OpShiftRight
	OpShiftRightLogical
	OpPow

	// Immediate Smi fast ops: acc = acc <op> Smi(A)
	OpAddSmi
	OpSubSmi
	OpMulSmi

	// Unary ops on acc
	OpInc
	OpDec
	OpNegate
	OpBitwiseNot
	OpLogicalNot
	OpTypeOf
	OpToNumber

	// Comparisons: acc = regs[A] <cmp> acc (FBSlot = CompareOp feedback index)
	OpTestEqual
	OpTestEqualStrict
	OpTestLessThan
	OpTestLessThanOrEqual
	OpTestGreaterThan
	OpTestGreaterThanOrEqual
	OpTestIn
	OpTestInstanceOf

	// Control flow
	OpJump        // pc = A
	OpJumpIfTrue  // if acc.Truthy() { pc = A }
	OpJumpIfFalse // if !acc.Truthy() { pc = A }
	OpJumpLoop    // back-edge to pc = A (increments LoopTicks, checks ctx & OSR)

	// Properties & Collections (FBSlot = PropertyIC index for named ops)
	OpGetNamedProperty // acc = regs[A].(Names[B])
	OpSetNamedProperty // regs[A].(Names[B]) = acc
	OpGetKeyedProperty // acc = regs[A][acc]
	OpSetKeyedProperty // regs[A][regs[B]] = acc
	OpCreateObject     // acc = {}
	OpCreateArray      // acc = Array(regs[A : A+B])
	OpCreateClosure    // acc = Function(SubFuncs[A])

	// Calls & Construction (FBSlot = CallIC index)
	OpCallAnyReceiver // acc = regs[A](regs[B : B+C]) with this=undefined
	OpCallProperty    // acc = regs[A].(Names[?]) -> actually receiver=regs[A], callee=regs[B], args=regs[B+1 : B+1+C]
	OpConstruct       // acc = new regs[A](regs[B : B+C])

	// Exceptions & Return
	OpEnterTry // push catch handler pc = A, catchReg = B
	OpLeaveTry // pop catch handler
	OpThrow    // throw acc
	OpReturn   // return acc
)

var opNames = [...]string{
	OpNop:                    "Nop",
	OpLdaZero:                "LdaZero",
	OpLdaSmi:                 "LdaSmi",
	OpLdaConstant:            "LdaConstant",
	OpLdaUndefined:           "LdaUndefined",
	OpLdaNull:                "LdaNull",
	OpLdaTrue:                "LdaTrue",
	OpLdaFalse:               "LdaFalse",
	OpLdaThis:                "LdaThis",
	OpLdar:                   "Ldar",
	OpStar:                   "Star",
	OpMov:                    "Mov",
	OpLdaGlobal:              "LdaGlobal",
	OpStaGlobal:              "StaGlobal",
	OpLdaClosureVar:          "LdaClosureVar",
	OpStaClosureVar:          "StaClosureVar",
	OpAdd:                    "Add",
	OpSub:                    "Sub",
	OpMul:                    "Mul",
	OpDiv:                    "Div",
	OpMod:                    "Mod",
	OpBitwiseAnd:             "BitwiseAnd",
	OpBitwiseOr:              "BitwiseOr",
	OpBitwiseXor:             "BitwiseXor",
	OpShiftLeft:              "ShiftLeft",
	OpShiftRight:             "ShiftRight",
	OpShiftRightLogical:      "ShiftRightLogical",
	OpPow:                    "Pow",
	OpAddSmi:                 "AddSmi",
	OpSubSmi:                 "SubSmi",
	OpMulSmi:                 "MulSmi",
	OpInc:                    "Inc",
	OpDec:                    "Dec",
	OpNegate:                 "Negate",
	OpBitwiseNot:             "BitwiseNot",
	OpLogicalNot:             "LogicalNot",
	OpTypeOf:                 "TypeOf",
	OpToNumber:               "ToNumber",
	OpTestEqual:              "TestEqual",
	OpTestEqualStrict:        "TestEqualStrict",
	OpTestLessThan:           "TestLessThan",
	OpTestLessThanOrEqual:    "TestLessThanOrEqual",
	OpTestGreaterThan:        "TestGreaterThan",
	OpTestGreaterThanOrEqual: "TestGreaterThanOrEqual",
	OpTestIn:                 "TestIn",
	OpTestInstanceOf:         "TestInstanceOf",
	OpJump:                   "Jump",
	OpJumpIfTrue:             "JumpIfTrue",
	OpJumpIfFalse:            "JumpIfFalse",
	OpJumpLoop:               "JumpLoop",
	OpGetNamedProperty:       "GetNamedProperty",
	OpSetNamedProperty:       "SetNamedProperty",
	OpGetKeyedProperty:       "GetKeyedProperty",
	OpSetKeyedProperty:       "SetKeyedProperty",
	OpCreateObject:           "CreateObject",
	OpCreateArray:            "CreateArray",
	OpCreateClosure:          "CreateClosure",
	OpCallAnyReceiver:        "CallAnyReceiver",
	OpCallProperty:           "CallProperty",
	OpConstruct:              "Construct",
	OpEnterTry:               "EnterTry",
	OpLeaveTry:               "LeaveTry",
	OpThrow:                  "Throw",
	OpReturn:                 "Return",
}

func (op Opcode) String() string {
	if int(op) < len(opNames) && opNames[op] != "" {
		return opNames[op]
	}
	return fmt.Sprintf("Op(%d)", op)
}

// Instruction is a fixed-width Ignition bytecode instruction.
type Instruction struct {
	Op     Opcode
	A      int32
	B      int32
	C      int32
	FBSlot int32 // feedback vector slot index (-1 if none)
}

// BytecodeArray is the compiled Ignition bytecode for one function or script.
type BytecodeArray struct {
	Name          string
	Params        []string
	NumRegs       int
	Code          []Instruction
	Constants     []value.Value
	Names         []string
	SubFuncs      []*BytecodeArray
	NumBinaryFB   int
	NumCompareFB  int
	NumPropFB     int
	NumCallFB     int
	HasClosures   bool
	HasExceptions bool
}

// Disassemble returns a human-readable Ignition bytecode listing.
func (ba *BytecodeArray) Disassemble() string {
	var b strings.Builder
	fmt.Fprintf(&b, "BytecodeArray %q (params=%d, regs=%d, ops=%d)\n",
		ba.Name, len(ba.Params), ba.NumRegs, len(ba.Code))
	for i, ins := range ba.Code {
		fmt.Fprintf(&b, "  %04d  %-22s A=%d B=%d C=%d", i, ins.Op, ins.A, ins.B, ins.C)
		if ins.FBSlot >= 0 {
			fmt.Fprintf(&b, " [fb:%d]", ins.FBSlot)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
