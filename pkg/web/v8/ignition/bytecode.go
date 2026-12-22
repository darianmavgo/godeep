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
	OpLdaArguments // acc = Array of call arguments
	OpLdaNewTarget // acc = new.target (constructor or undefined)
	OpLdar         // acc = regs[A]
	OpStar         // regs[A] = acc
	OpMov          // regs[B] = regs[A]

	// Globals & Closures
	OpLdaGlobal     // acc = env/global[Names[A]]
	OpStaGlobal     // env/global[Names[A]] = acc
	OpPushEnv       // push child lexical Env
	OpPushWith      // push `with (acc)` Env
	OpPopEnv        // pop child lexical Env
	OpDefClosureVar // env.Define(Names[A], acc)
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
	OpJump             // pc = A
	OpJumpIfTrue       // if acc.Truthy() { pc = A }
	OpJumpIfFalse      // if !acc.Truthy() { pc = A }
	OpJumpIfNullish    // if acc is null or undefined { pc = A }
	OpJumpIfNotNullish // if acc is not null and not undefined { pc = A }
	OpJumpLoop         // back-edge to pc = A (increments LoopTicks, checks ctx & OSR)

	// Properties & Collections (FBSlot = PropertyIC index for named ops)
	OpGetNamedProperty    // acc = regs[A].(Names[B])
	OpSetNamedProperty    // regs[A].(Names[B]) = acc
	OpGetKeyedProperty    // acc = regs[A][acc]
	OpSetKeyedProperty    // regs[A][regs[B]] = acc
	OpDeleteNamedProperty // acc = delete regs[A].(Names[B])
	OpDeleteKeyedProperty      // acc = delete regs[A][acc]
	OpDefineAccessor           // define getter (C=0) or setter (C=1) acc on regs[A].(Names[B])
	OpDefineKeyedAccessor      // define getter (C=0) or setter (C=1) acc on regs[A][regs[B]]
	OpCreateObject             // acc = {}
	OpCreateArray              // acc = Array(regs[A : A+B])
	OpCreateRegExp             // acc = new RegExp(Names[A], Names[B])
	OpArrayPush                // regs[A].Arr.Elements = append(..., acc)
	OpArrayAppendIter          // append all iterable values of acc to regs[A].Arr
	OpArraySliceFrom           // acc = Array(regs[A].Arr.Elements[B:])
	OpCopyDataProperties       // copy own enumerable props from acc into regs[A].Obj
	OpCopyDataPropertiesExcept // acc = new obj with own enumerable props of regs[A] excluding keys in regs[B]
	OpCreateClosure            // acc = Function(SubFuncs[A])
	OpSetupClassExtends        // setup class Sub=regs[A] extends Super=regs[B] (B=-1 if no super)
	OpSetHomeProto             // acc.Fn.HomeProto = regs[A].Obj
	OpCallSuperCtor            // acc = super(regs[A : A+B])
	OpCallSuperCtorSpread      // acc = super(...regs[A].Arr)
	OpGetSuperProperty         // acc = super.(Names[A])
	OpGetIterKeys              // acc = Array of enumerable keys for for..in
	OpGetIterValues            // acc = Array of iterable values for for..of
	OpGetAsyncIterator         // acc = async iterator object { next() } for for-await-of

	// Calls & Construction (FBSlot = CallIC index)
	OpCallAnyReceiver       // acc = regs[A](regs[B : B+C]) with this=undefined
	OpCallAnyReceiverSpread // acc = regs[A](...regs[B].Arr) with this=undefined
	OpCallProperty          // receiver=regs[A], callee=regs[B], args=regs[B+1 : B+1+C]
	OpCallPropertySpread    // receiver=regs[A], callee=regs[B], args=...regs[C].Arr
	OpConstruct             // acc = new regs[A](regs[B : B+C])
	OpConstructSpread       // acc = new regs[A](...regs[B].Arr)

	// Generators & Async
	OpYield // A=0: yield acc; A=1: yield* acc
	OpAwait // acc = await acc

	// Exceptions & Return
	OpEnterTry   // push handler: catchPC=A (-1 if none), catchReg=B (-1 if none), finallyPC=C (-1 if none)
	OpLeaveTry   // pop try handler
	OpEndFinally // resume pending return/throw after finally block
	OpThrow      // throw acc
	OpReturn     // return acc
)

var opNames = [...]string{
	OpNop:                    "Nop",
	OpLdaZero:                "LdaZero",
	OpLdaSmi:                 "LdaSmi",
	OpLdaConstant:            "LdaConstant",
	OpLdaUndefined:           "LdaUndefined",
	OpLdaNull:                "LdaNull",
	OpLdaTrue:                "LdaTrue",
	OpLdaFalse:                 "LdaFalse",
	OpLdaThis:                  "LdaThis",
	OpLdaArguments:             "LdaArguments",
	OpLdaNewTarget:             "LdaNewTarget",
	OpLdar:                     "Ldar",
	OpStar:                   "Star",
	OpMov:                    "Mov",
	OpLdaGlobal:              "LdaGlobal",
	OpStaGlobal:              "StaGlobal",
	OpPushEnv:                "PushEnv",
	OpPushWith:               "PushWith",
	OpPopEnv:                 "PopEnv",
	OpDefClosureVar:          "DefClosureVar",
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
	OpJumpIfNullish:          "JumpIfNullish",
	OpJumpIfNotNullish:       "JumpIfNotNullish",
	OpJumpLoop:               "JumpLoop",
	OpGetNamedProperty:       "GetNamedProperty",
	OpSetNamedProperty:       "SetNamedProperty",
	OpGetKeyedProperty:       "GetKeyedProperty",
	OpSetKeyedProperty:       "SetKeyedProperty",
	OpDeleteNamedProperty:    "DeleteNamedProperty",
	OpDeleteKeyedProperty:      "DeleteKeyedProperty",
	OpDefineAccessor:           "DefineAccessor",
	OpDefineKeyedAccessor:      "DefineKeyedAccessor",
	OpCreateObject:             "CreateObject",
	OpCreateArray:              "CreateArray",
	OpCreateRegExp:             "CreateRegExp",
	OpArrayPush:                "ArrayPush",
	OpArrayAppendIter:          "ArrayAppendIter",
	OpArraySliceFrom:           "ArraySliceFrom",
	OpCopyDataProperties:       "CopyDataProperties",
	OpCopyDataPropertiesExcept: "CopyDataPropertiesExcept",
	OpCreateClosure:            "CreateClosure",
	OpSetupClassExtends:        "SetupClassExtends",
	OpSetHomeProto:             "SetHomeProto",
	OpCallSuperCtor:            "CallSuperCtor",
	OpCallSuperCtorSpread:      "CallSuperCtorSpread",
	OpGetSuperProperty:         "GetSuperProperty",
	OpGetIterKeys:              "GetIterKeys",
	OpGetIterValues:            "GetIterValues",
	OpGetAsyncIterator:         "GetAsyncIterator",
	OpCallAnyReceiver:          "CallAnyReceiver",
	OpCallAnyReceiverSpread:    "CallAnyReceiverSpread",
	OpCallProperty:             "CallProperty",
	OpCallPropertySpread:       "CallPropertySpread",
	OpConstruct:                "Construct",
	OpConstructSpread:          "ConstructSpread",
	OpYield:                    "Yield",
	OpAwait:                    "Await",
	OpEnterTry:               "EnterTry",
	OpLeaveTry:               "LeaveTry",
	OpEndFinally:             "EndFinally",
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
	Source        string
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
	NeedsEnv      bool
	RestParam     bool
	IsArrow       bool
	IsAsync       bool
	IsGenerator   bool
	IgnitionOnly  bool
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
