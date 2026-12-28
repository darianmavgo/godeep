// Package ignition implements Tier 0 of the V8 pipeline: an accumulator-and-
// register bytecode ISA, AST-to-bytecode compiler, and profiling interpreter
// with feedback collection, OSR triggers, and deoptimization entry points.
package ignition

import (
	"fmt"
	"sort"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// Opcode identifies an Ignition bytecode instruction.
type Opcode uint8

const (
	OpNop Opcode = iota

	// Loads into the accumulator.
	OpLdaZero
	OpLdaSmi       // acc = Smi(A)
	OpLdaConstant  // acc = Constants[A]
	OpLdaUndefined // acc = undefined
	OpLdaNull      // acc = null
	OpLdaTrue      // acc = true
	OpLdaFalse     // acc = false
	OpLdaHole      // acc = the uninitialized marker
	OpLdaThis      // acc = this
	OpLdaNewTarget // acc = new.target
	OpLdaHome      // acc = home object of the running function
	OpLdaSelf      // acc = the running function
	OpLdar         // acc = regs[A]
	OpStar         // regs[A] = acc
	OpMov          // regs[B] = regs[A]
	OpThrowIfHole  // ReferenceError for Names[A] if acc is the hole
	OpThrowConst   // TypeError: assignment to constant; A=1: using, A=2: await using

	// Variables.
	OpLdaGlobal     // acc = global Names[A]; B=1: undefined if there is none (typeof)
	OpStaGlobal     // global Names[A] = acc; B=1: strict
	OpInitGlobal    // initialize top-level let/const/class Names[A]
	OpDeclareVars   // instantiate the declarations of a script or eval
	OpDeclareFunc   // declare top-level function Names[A] = acc
	OpPushEnv       // enter Scopes[A]
	OpPushWith      // enter with (acc)
	OpPopEnv        // leave the innermost Env
	OpCopyEnv       // replace the innermost Env by a copy
	OpLdaContext    // acc = env.At(A).Slots[B]; C>0: check for the hole, Names[C-1]
	OpStaContext    // env.At(A).Slots[B] = acc; C>0: check
	OpLdaLookup     // acc = variable Names[A] found by name; B=1: typeof, B=2: may be the hole
	OpLdaLookupCall // the same, and regs[B] = the receiver for a call
	OpStaLookup     // assign Names[A] found by name; B=1: strict, B=2: initialize
	OpDeleteLookup  // acc = delete Names[A]
	OpCreateArgs    // acc = arguments; A=1: mapped to the parameters
	OpCreateRest    // acc = array of the arguments from A on

	// Binary ops: acc = regs[A] <op> acc (FBSlot = BinaryOp feedback).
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

	// acc = acc <op> Smi(A).
	OpAddSmi
	OpSubSmi
	OpMulSmi

	// Unary ops on acc.
	OpInc
	OpDec
	OpNegate
	OpBitwiseNot
	OpLogicalNot
	OpTypeOf
	OpToNumber
	OpToNumeric
	OpToString // for template literals
	OpToKey    // ToPropertyKey

	// Comparisons: acc = regs[A] <cmp> acc (FBSlot = CompareOp feedback).
	OpTestEqual
	OpTestEqualStrict
	OpTestLessThan
	OpTestLessThanOrEqual
	OpTestGreaterThan
	OpTestGreaterThanOrEqual
	OpTestIn
	OpTestInstanceOf

	// Control flow.
	OpJump             // pc = A
	OpJumpIfTrue       // if acc is truthy
	OpJumpIfFalse      // if acc is falsy
	OpJumpIfNullish    // if acc is null or undefined
	OpJumpIfNotNullish // if it is not
	OpJumpIfUndefined  // if acc is undefined
	OpJumpIfToken      // if regs[C] is Smi(B)
	OpJumpLoop         // back edge to A

	// Properties (FBSlot = PropertyIC for the named ones).
	OpGetNamedProperty    // acc = regs[A].(Names[B])
	OpSetNamedProperty    // regs[A].(Names[B]) = acc
	OpDefineNamed         // define own property Names[B] of the literal regs[A]
	OpGetKeyedProperty    // acc = regs[A][acc]
	OpSetKeyedProperty    // regs[A][regs[B]] = acc
	OpDefineKeyed         // define own property regs[B] of regs[A]
	OpDeleteNamedProperty // acc = delete regs[A].(Names[B])
	OpDeleteKeyedProperty // acc = delete regs[A][acc]
	OpDefineMethod        // regs[A]: method regs[B] = acc; C: MethodFlags
	OpSetFuncName         // name function acc after key regs[A]; B: 1 get, 2 set
	OpSetProtoLit         // __proto__: acc in the literal regs[A]
	OpGetSuper            // acc = super[acc], home regs[A], this regs[B]
	OpSetSuper            // super[regs[C]] = acc
	OpGetPrivate          // acc = regs[A].#x, name symbol regs[B]
	OpSetPrivate          // regs[A].#x = acc
	OpHasPrivate          // acc = #x in acc, name symbol regs[A]
	OpNewPrivateName      // acc = new private name Names[A]
	OpDefineField         // this[regs[A]] = acc as a class field
	OpDefinePrivateMethod // private method or accessor regs[A] = acc; B: MethodFlags
	OpCopyDataProps       // {...acc} into regs[A]
	OpCopyDataPropsExcept // acc = rest of acc without the B keys from regs[A]
	OpRequireObject       // TypeError if acc is null or undefined; B: name+1

	OpCreateObject   // acc = {}, with room for A properties
	OpCreateArray    // acc = [regs[A : A+B]]
	OpCloneArray     // acc = copy of the array Constants[A]
	OpCreateRegExp   // acc = /Names[A]/Names[B]
	OpCreateClosure  // acc = closure of SubFuncs[A]
	OpTemplateObject // acc = Templates[A]
	OpArrayPush      // append acc to regs[A]
	OpArraySpread    // append the values of iterable acc to regs[A]

	OpCreateClass    // class from closure acc: heritage regs[B] (-1 none); regs[C] = constructor, regs[C+1] = prototype
	OpSetClassFields // regs[A].Fields = acc
	OpRunStatics     // run static initializer function acc for class regs[A]
	OpStaticBlock    // run static block acc
	OpAutoAccessor   // regs[A]: getter and setter regs[B] over the private name regs[C]
	OpDefaultCtor    // body of a derived class's default constructor
	OpGetSuperCtor   // acc = the prototype of function acc, to be called by super()
	OpSuperCall      // acc = super(...): function regs[A], its parent regs[A+1], new.target regs[A+2], B args from regs[A+3], -1: an array
	OpInitFields     // C=0: ReferenceError unless acc is the hole, then acc = regs[B]; C=1: run the field initializers of function regs[A] on acc
	OpDerivedReturn  // acc = result of a derived constructor returning regs[A], this in acc

	// Iteration. A names three registers: iterator, next method, done flag.
	OpGetIterator      // from iterable acc
	OpGetAsyncIterator // from iterable acc
	OpIterStep         // acc = next value, or undefined once done
	OpForOfStep        // the same, but jumps to B when done
	OpIterCall         // acc = result of calling next
	OpIterUnwrap       // acc = value of result acc; jumps to B when done
	OpIterRest         // acc = array of the remaining values
	OpIterClose        // call return and check the result
	OpIterCloseQuiet   // call return, ignoring everything it does
	OpIterReturn       // acc = result of return; jumps to B if there is no such method
	OpCheckIterResult  // TypeError if acc is no object
	OpForInPrepare     // regs[A] = key enumeration of acc
	OpForInNext        // acc = next key; jumps to B at the end

	// Calls (FBSlot = CallIC).
	OpCallAnyReceiver       // acc = regs[A](regs[B : B+C])
	OpCallAnyReceiverSpread // acc = regs[A](...regs[B])
	OpCallProperty          // receiver regs[A], callee regs[B], args regs[B+1 : B+1+C]
	OpCallPropertySpread    // receiver regs[A], callee regs[B], args ...regs[C]
	OpCallEval              // like CallAnyReceiver, but may be a direct eval: Evals[FBSlot]
	OpConstruct             // acc = new regs[A](regs[B : B+C])
	OpConstructSpread       // acc = new regs[A](...regs[B])
	OpImport                // acc = import(regs[A], acc); B=1: import.defer
	OpImportMeta            // acc = import.meta
	OpStaAnnexB             // give the var Names[A] of the program or eval the value acc, unless the name is taken
	OpNewDisposer           // regs[A] = new list of things to dispose of
	OpAddDisposable         // add acc to regs[A]; B=1: await using
	OpDispose               // start disposal of regs[A]; if regs[B] is tokThrow, regs[C] was thrown. B<0: a disposal failed with acc
	OpDisposeStep           // dispose of things in regs[A]; falls through to await acc, or jumps to B when done

	// Generators and async functions.
	OpInitialYield   // return the generator object
	OpYield          // yield acc; resumes at A (next), or falls through (return). B>0: store value and mode in regs[B], regs[B+1]. C=1: acc is a complete result object
	OpAwait          // acc = await acc
	OpDelegateCall   // yield*: pass regs[A+3], mode regs[A+4] to iterator regs[A]
	OpDelegateResult // examine result acc; jumps to B when done

	// Exceptions and return.
	OpEnterTry // push handler at A
	OpLeaveTry // pop it
	OpThrow    // throw acc
	OpThrowMsg // throw an error of kind A (0 TypeError, 1 ReferenceError, 2 SyntaxError) with text Names[B]
	OpReturn   // return acc

	// Sequences fused by Sparkplug. If the fast case does not apply, only the
	// first instruction of the sequence is done and the rest follow.
	OpFusedLoadSmi   // regs[C] = Smi(A)
	OpFusedGetNamed  // regs[C] = regs[A].(Names[B])
	OpFusedReturn    // return regs[A]
	OpFusedMov       // regs[B] = regs[A]
	OpFusedGetKeyed  // acc = regs[A][regs[B]]
	OpFusedAdd       // regs[C] = regs[A] + regs[B]
	OpFusedSub       // regs[C] = regs[A] - regs[B]
	OpFusedMul       // regs[C] = regs[A] * regs[B]
	OpFusedAddSmi    // regs[C] = regs[B] + Smi(A)
	OpFusedLess      // jump to C unless regs[A] < regs[B]
	OpFusedLessEqual // jump to C unless regs[A] <= regs[B]

	OpDebugger   // the statement
	OpDebugBreak // stands for another instruction, where the debugger is to be asked first
	OpCount      // Blocks[A] runs

	numOps
)

// Flags of OpDefineMethod and OpDefinePrivateMethod.
const (
	MethodPlain  = 0
	MethodGet    = 1
	MethodSet    = 2
	MethodEnum   = 4 // object literal
	MethodNoHome = 8 // a plain function value with a computed key
)

var opNames = strings.Fields(`Nop LdaZero LdaSmi LdaConstant LdaUndefined LdaNull LdaTrue LdaFalse LdaHole LdaThis
LdaNewTarget LdaHome LdaSelf Ldar Star Mov ThrowIfHole ThrowConst LdaGlobal StaGlobal InitGlobal DeclareVars DeclareFunc
PushEnv PushWith PopEnv CopyEnv LdaContext StaContext LdaLookup LdaLookupCall StaLookup DeleteLookup CreateArgs CreateRest
Add Sub Mul Div Mod BitwiseAnd BitwiseOr BitwiseXor ShiftLeft ShiftRight ShiftRightLogical Pow AddSmi SubSmi MulSmi
Inc Dec Negate BitwiseNot LogicalNot TypeOf ToNumber ToNumeric ToString ToKey TestEqual TestEqualStrict TestLessThan
TestLessThanOrEqual TestGreaterThan TestGreaterThanOrEqual TestIn TestInstanceOf Jump JumpIfTrue JumpIfFalse JumpIfNullish
JumpIfNotNullish JumpIfUndefined JumpIfToken JumpLoop GetNamedProperty SetNamedProperty DefineNamed GetKeyedProperty
SetKeyedProperty DefineKeyed DeleteNamedProperty DeleteKeyedProperty DefineMethod SetFuncName SetProtoLit GetSuper SetSuper
GetPrivate SetPrivate HasPrivate NewPrivateName DefineField DefinePrivateMethod CopyDataProps CopyDataPropsExcept
RequireObject CreateObject CreateArray CloneArray CreateRegExp CreateClosure TemplateObject ArrayPush ArraySpread
CreateClass SetClassFields RunStatics StaticBlock AutoAccessor DefaultCtor GetSuperCtor SuperCall InitFields DerivedReturn GetIterator GetAsyncIterator IterStep ForOfStep
IterCall IterUnwrap IterRest IterClose IterCloseQuiet IterReturn CheckIterResult ForInPrepare ForInNext CallAnyReceiver
CallAnyReceiverSpread CallProperty CallPropertySpread CallEval Construct ConstructSpread Import ImportMeta StaAnnexB NewDisposer AddDisposable Dispose DisposeStep InitialYield Yield Await
DelegateCall DelegateResult EnterTry LeaveTry Throw ThrowMsg Return
FusedLoadSmi FusedGetNamed FusedReturn FusedMov FusedGetKeyed FusedAdd FusedSub FusedMul FusedAddSmi FusedLess FusedLessEqual Debugger DebugBreak Count`)

func (op Opcode) String() string {
	if int(op) < len(opNames) {
		return opNames[op]
	}
	return fmt.Sprintf("Op(%d)", op)
}

// IsJump reports whether the instruction may continue at a target pc, and
// which one.
func (i *Instruction) IsJump() (target int32, ok bool) {
	switch i.Op {
	case OpJump, OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNullish, OpJumpIfNotNullish, OpJumpIfUndefined, OpJumpIfToken,
		OpJumpLoop, OpEnterTry, OpYield:
		return i.A, true
	case OpForOfStep, OpIterUnwrap, OpIterReturn, OpForInNext, OpDelegateResult, OpDisposeStep:
		return i.B, true
	}
	return 0, false
}

// Instruction is a fixed-width Ignition bytecode instruction.
type Instruction struct {
	Op     Opcode
	A      int32
	B      int32
	C      int32
	FBSlot int32 // feedback vector slot index (-1 if none)
}

type position struct{ pc, start, end int32 }

// point is a place that errors of an instruction are reported at, if it is
// not where the text of the instruction starts.
type point struct{ pc, at int32 }

// EvalSite describes the place of a direct eval call.
type EvalSite struct {
	Options ast.Options
	Recv    int32 // register of the receiver, if it is not eval after all; or -1
}

// Template holds the strings of a tagged template.
type Template struct {
	Cooked []*string
	Raw    []string
	obj    *value.Array
}

// BytecodeArray is the compiled Ignition bytecode for one function or script.
// Functions are compiled when first called: until Prepare has run only the
// fields that describe the function are set.
type BytecodeArray struct {
	Name        string
	Source      string
	Length      int
	IsArrow     bool
	IsAsync     bool
	IsGenerator bool
	IsMethod    bool
	IsClass     bool
	IsDerived   bool
	Strict      bool
	IsEval      bool
	Part        bool  // a static block, which is a part of the function around it for tools
	Guarded     bool  // calls from a page are checked: see Isolate.Guard
	Top         any   // graph of Turboshaft's code, which optimized code calls directly
	start, end  int32 // source offsets of the function; end is 0 for a script
	self        bool
	opts        ast.Options // of the enclosing eval code
	src         *Source
	fn          *ast.Func
	shared      *Shared               // set until it is compiled, if it is a copy
	first       *BytecodeArray        // what it is a copy of
	Feedback    *value.FeedbackVector // shared by all closures of the function
	*Compiled                         // nil until compiled: most functions of a page never run
}

// Compiled is what compiling a function adds to it.
type Compiled struct {
	Params        []string // one per parameter; the first registers hold the arguments
	NumRegs       int
	Code          []Instruction
	Constants     []value.Value
	Names         []string
	SubFuncs      []*BytecodeArray
	Scopes        []*value.ScopeInfo
	Templates     []*Template
	Evals         []EvalSite
	NumBinaryFB   int
	NumCompareFB  int
	NumPropFB     int
	NumCallFB     int
	HasExceptions bool
	NeedsEnv      bool // has Envs of its own
	RestParam     bool
	IgnitionOnly  bool
	NoOpt         bool // an optimizing compiler has refused it
	Debugger      bool // has a debugger statement
	NoInline      bool // it often does what it can't as a part of its callers
	Bails         int  // how often it did
	Compiles      int  // how often it was optimized, whole or from a loop on
	NoLength      bool // a guess that .length is of an array or a string was wrong
	NoElements    bool // a guess that a numbered property is an element was wrong

	// Declarations of a script or eval.
	Vars   []string
	AnnexB []string // vars unless something of that name is in the way
	Funcs  []string
	Lex    []LexDecl

	// Optimized code is shared by all closures of the function.
	Sparkplug, Maglev, Turboshaft any
	Loops                         map[int]any   // Turboshaft's code from the loop at a bytecode on; nil: none
	Fast                          []Instruction // Code with common sequences fused, once Sparkplug has run
	Stops                         bool          // Fast is the debugger's: Code, with OpDebugBreak where it is asked

	MappedSlots []int // Env slot of each parameter, for a mapped arguments object

	Blocks []BlockCount // if they are counted; see blocks.go

	pos    []position
	points []point
}

// LexDecl is a top-level let, const or class of a script.
type LexDecl struct {
	Name  string
	Const bool
}

// Source is a script's text, for messages and stack traces.
type Source struct {
	ID    int // the script's number in its Isolate, for tools; 0: none yet
	Text  string
	Name  string // its address, or what its sourceURL says
	From  string // its address if Name isn't that
	lines []int32
	// EvalOrigin is "eval at f (file:line:col)" for code made by eval.
	EvalOrigin string
	FromEval   bool
	Typed      bool              // in the tools, for a function that has stopped
	Realm      *value.Intrinsics // see value.Function
	Blocks     *ast.Blocks       // of Text, if its blocks are counted
	Internal   bool              // a script of the host, not of the page: hidden from stack traces
	// AtLine and AtCol are where Text begins in the document that it is part
	// of, from 0.
	AtLine, AtCol int
	named         int8 // 1 if it has a sourceURL, -1 if not, 0 if nobody has looked
	// Body is where the code of an event attribute begins in Text, after what was put before it.
	Body int

	// How to parse it again, for the debugger.
	Opts   ast.Options
	Module bool
	MetaOf *Source               // whose import.meta it has, if not its own
	Of     func() *BytecodeArray // a function that is parsed in another way

	Wasm *wasmbin.Module // instead of Text: places are in line 0, their column is the offset in the binary

	// Caller is the function that made this code with a direct eval, at CallerPC.
	Caller   *BytecodeArray
	CallerPC int
}

// Line returns the 1-based line and column of offset pos, in UTF-16 units.
func (s *Source) Line(pos int) (line, col int) {
	if s.lines == nil {
		for i := 0; i >= 0; i = ast.LineEnd(s.Text, i) {
			s.lines = append(s.lines, int32(i))
		}
	}
	i := sort.Search(len(s.lines), func(i int) bool { return int(s.lines[i]) > pos })
	col = 1 + value.UTF16Len(s.Text[s.lines[i-1]:min(pos, len(s.Text))])
	if i == 1 {
		col += s.AtCol
	}
	return i + s.AtLine, col
}

// Start is what the places in s are counted from, for stacks and breakpoints: where Text
// begins in its document, or 0 if it has a name of its own (Script::GetSourceLocation).
func (s *Source) Start() (line, col int) {
	if s.AtLine == 0 && s.AtCol == 0 {
		return 0, 0
	}
	if s.named == 0 {
		if s.named = -1; s.Magic("sourceURL") != "" {
			s.named = 1
		}
	}
	if s.named > 0 {
		return 0, 0
	}
	return s.AtLine, s.AtCol
}

// Own is Line counted from Start.
func (s *Source) Own(pos int) (line, col int) {
	line, col = s.Line(pos)
	if l, c := s.Start(); l != s.AtLine || c != s.AtCol {
		if line -= s.AtLine; line == 1 {
			col -= s.AtCol
		}
	}
	return line, col
}

// Src returns the script the function comes from.
func (ba *BytecodeArray) Src() *Source { return ba.src }

// Start is the source offset where this function begins.
func (ba *BytecodeArray) Start() int {
	if ba.fn != nil {
		return ba.fn.Pos
	}
	return int(ba.start)
}

// End is the source offset where this function ends. It is 0 for a whole script, and for
// a constructor that the source doesn't have.
func (ba *BytecodeArray) End() int { return int(ba.end) }

// Pos returns the source range recorded for the instruction at pc, or the
// last one before it.
func (ba *BytecodeArray) Pos(pc int) (start, end int, exact bool) {
	i := sort.Search(len(ba.pos), func(i int) bool { return int(ba.pos[i].pc) > pc }) - 1
	if i < 0 {
		return 0, 0, false
	}
	p := ba.pos[i]
	return int(p.start), int(p.end), int(p.pc) == pc
}

// Place returns where an error of the instruction at pc is, if that is not
// the start of its text.
func (ba *BytecodeArray) Place(pc int) (at int, ok bool) {
	i := sort.Search(len(ba.points), func(i int) bool { return int(ba.points[i].pc) >= pc })
	if i == len(ba.points) || int(ba.points[i].pc) != pc {
		return 0, false
	}
	return int(ba.points[i].at), true
}

// Text returns the source text recorded for the instruction at pc.
func (ba *BytecodeArray) Text(pc int) string {
	s, e, ok := ba.Pos(pc)
	if !ok || ba.src == nil || s >= e || e > len(ba.src.Text) {
		return ""
	}
	return ba.src.Text[s:e]
}

// Prepare compiles the function if that has not been done.
func (ba *BytecodeArray) Prepare() {
	if s := ba.shared; s != nil {
		s.prepare(ba)
	} else if f := ba.fn; f != nil {
		f.Recall(ba.src.Text, ba.src.Blocks)
		compileFunc(ba)
		f.Release()
		if f.Cold() {
			ba.Forget() // the script has started: what is inside may never run
		}
	}
}

// Forget drops the syntax trees of the functions in ba that have not been
// called, and has functions that run later drop those inside them; see
// ast.Func.Forget.
func (ba *BytecodeArray) Forget() {
	if ba.fn != nil {
		ba.fn.Forget()
		return
	}
	if ba.shared != nil {
		ba.shared.forget(ba)
		return
	}
	for _, s := range ba.SubFuncs {
		s.Forget()
	}
}

// Disassemble returns a human-readable Ignition bytecode listing.
func (ba *BytecodeArray) Disassemble() string {
	ba.Prepare()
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

// SourceText is the source of the function.
func (ba *BytecodeArray) SourceText() string { return ba.Source }
