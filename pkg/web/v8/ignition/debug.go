package ignition

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// What the debugger knows of code (V8's src/debug/debug.cc, class BreakIterator).
// Nothing of it is kept when a function is compiled: once somebody debugs, a
// second compilation of the same source, which gives the same code, says it.

// BreakKind is what there is to stop at.
type BreakKind uint8

const (
	BreakStatement BreakKind = iota
	BreakCall
	BreakReturn
	BreakDebugger
	BreakSuspend // a yield or await: only steps stop there
)

// Break is a place where a function can stop.
type Break struct {
	PC   int
	At   int // offset in the source
	Kind BreakKind
	Stmt bool // a statement begins here
	Of   int  // where the statement begins that it is in
}

type scopeFrom struct {
	pc    int
	scope *ast.Scope
}

// DebugInfo is a function as the debugger sees it.
type DebugInfo struct {
	Breaks []Break // by PC, then as V8 has them
	From   int     // the parenthesis of the parameters
	Start  int     // the function's first letter
	To     int
	Top    bool // it is the script itself

	ba      *BytecodeArray // compiled for this only
	kids    []*DebugInfo
	fn      *ast.Func
	scopes  []scopeFrom
	last    *ast.Scope
	catches map[int]bool      // where catch blocks begin
	kept    map[int]bool      // where a variable is stored
	passed  map[int]bool      // where a variable is used that needs no instruction
	arrays  map[int]bool      // where V8 makes an array, which is before its elements
	classes map[int]bool      // where a finished class or array is loaded, and whether V8 doesn't have it in the accumulator
	caught  map[ast.Expr]bool // calls whose result gets a handler for rejections at once
	calls   map[int]bool      // where those are
	awaits  map[int]int       // where await is whose operand begins there
	born    map[*ast.Var]int
	loops   map[*ast.Scope]int // where what is after their declarations begins
	ret     int                // where the return statement ends that is compiled now, or -1, or -2-i for the one of finals[i]
	finals  []*final
	context map[int]bool           // where a variable is loaded that V8 has in a context: a catch block's, the script's
	live    []bool                 // what can be reached
	used    map[*ast.ExprStmt]bool // whose value the script may come to
	done    bool
	// around has the scopes that the default constructors of classes are in.
	around map[*BytecodeArray]*ast.Scope
}

func (d *DebugInfo) statement(pc, at int) {
	if d == nil {
		return
	}
	if n := len(d.Breaks); n > 0 && d.Breaks[n-1].PC == pc && d.Breaks[n-1].Stmt {
		d.Breaks = d.Breaks[:n-1]
	}
	d.Breaks = append(d.Breaks, Break{PC: pc, At: at, Stmt: true})
}

// keep says that a variable is stored at pc.
func (d *DebugInfo) keep(pc int) {
	if d == nil {
		return
	}
	if d.kept == nil {
		d.kept = map[int]bool{}
	}
	d.kept[pc] = true
}

// loads says that the load at pc is the one of a finished class or array.
func (d *DebugInfo) loads(pc int) {
	if d == nil {
		return
	}
	if d.classes == nil {
		d.classes = map[int]bool{}
	}
	d.classes[pc] = true
}

// has says that V8 has the value in the accumulator that is loaded at pc.
func (d *DebugInfo) has(pc int) {
	if d != nil {
		d.loads(pc)
		d.classes[pc] = false
	}
}

func (d *DebugInfo) pass(pc int) {
	if d == nil {
		return
	}
	if d.passed == nil {
		d.passed = map[int]bool{}
	}
	d.passed[pc] = true
}

func (d *DebugInfo) array(pc int) {
	if d == nil {
		return
	}
	if d.arrays == nil {
		d.arrays = map[int]bool{}
	}
	d.arrays[pc] = true
}

// late reports whether the variable stored at pc is something that has to be loaded for that.
func (d *DebugInfo) late(pc int) bool {
	for pc--; pc > 0 && d.ba.Code[pc].Op == OpPopEnv; pc-- {
	}
	if pc < 0 {
		return false
	}
	if late, ok := d.classes[pc]; ok {
		return late
	}
	return d.ba.Code[pc].Op == OpLdar
}

func (d *DebugInfo) end() int {
	if d.Top || d.fn.Kind == ast.FuncFieldInit {
		return d.To
	}
	if d.To > d.Start && d.To <= len(d.ba.src.Text) && d.ba.src.Text[d.To-1] == '}' && !(d.fn.Arrow && d.implied()) {
		return d.To - 1
	}
	return d.To
}

func (d *DebugInfo) implied() bool {
	if len(d.fn.Body) != 1 {
		return false
	}
	r, ok := d.fn.Body[0].(*ast.ReturnStmt)
	return ok && r.Implied
}

func isCall(op Opcode) bool {
	switch op {
	case OpCallAnyReceiver, OpCallAnyReceiverSpread, OpCallProperty, OpCallPropertySpread, OpCallEval, OpConstruct, OpConstructSpread, OpSuperCall:
		return true
	}
	return false
}

// own is the place that the instruction at pc has itself.
func (d *DebugInfo) own(pc int) (int, bool) {
	if at, ok := d.awaits[pc]; ok && !reads(d.ba.Code[pc].Op) {
		if op := d.ba.Code[pc].Op; op <= OpLdaSelf || op == OpLdaContext && d.ba.Code[pc].C == 0 {
			return 0, false // these can't fail, so V8 gives them no place (IsWithoutExternalSideEffects)
		}
		return at, true
	}
	if d.context[pc] {
		return 0, false
	}
	switch d.ba.Code[pc].Op {
	case OpLdaContext, OpThrowIfHole:
		return 0, false
	}
	if at, ok := d.ba.Place(pc); ok {
		return at, true
	}
	if _, _, ok := d.ba.Pos(pc); ok {
		return d.ba.Where(pc), true
	}
	return 0, false
}

// reads reports whether op is the read of a property, or a call. If a statement or the
// operand of await begins with that, V8 has loaded a variable before.
func reads(op Opcode) bool { return op == OpGetNamedProperty || op == OpGetKeyedProperty || isCall(op) && op != OpConstruct && op != OpConstructSpread }

// elide moves the statements that begin with the load of a register, for which V8 has no
// code if an instruction takes it from there, or if the accumulator has it anyway: such a
// statement begins with that instruction, and has its place
// (BytecodeRegisterOptimizer, BytecodeArrayBuilder::AttachOrEmitDeferredSourceInfo).
func (d *DebugInfo) elide() {
	code := d.ba.Code
	to := jumpedTo(code)
	begins := map[int]bool{}
	for _, b := range d.Breaks {
		if b.Stmt && b.PC < len(code) && code[b.PC].Op != OpReturn {
			begins[b.PC] = true
		}
	}
	for i := range d.Breaks {
		b := &d.Breaks[i]
		if !b.Stmt {
			continue
		}
		pc, loads, over, copied := b.PC, false, false, false
	scan:
		for ; pc < len(code); pc++ {
			if over = pc > b.PC && begins[pc]; over {
				break
			}
			switch op := code[pc].Op; {
			case d.arrays[pc]:
				break scan
			case d.context[pc]:
				break scan
			case op == OpLdar && pc+1 < len(code) && isBinary(code[pc+1].Op) && code[pc+1].A != code[pc].A: // V8 has loaded the left side since
				loads = true
				break scan
			case op == OpLdar && pc > 0 && code[pc-1].Op == OpStar && code[pc-1].A == code[pc].A && !(d.kept[pc-1] && pc > 1 && d.late(pc-1)):
			case op == OpStar && d.kept[pc]: // a copy between variables
				copied = true
				break scan
			case op == OpLdar && pc > 2 && pc+1 < len(code) && code[pc+1].Op == OpArraySpread && code[pc-2].Op == OpCreateArray &&
				code[pc-3].Op == OpStar && code[pc-3].A == code[pc].A: // V8 makes the array of the first spread
			case op == OpLdar, op == OpLdaThis:
				if pc+3 < len(code) && code[pc+1].Op == OpRequireObject && code[pc+1].B > 0 && code[pc+3].Op == OpGetNamedProperty {
					pc++ // the first property is read from the register
					break scan
				}
				if pc+1 < len(code) && code[pc+1].Op != OpStar && code[pc+1].Op != OpLdar && code[pc+1].Op != OpLdaThis {
					loads = true
					break scan
				}
			case op == OpMov, op == OpStar && pc > b.PC, op == OpLeaveTry:
			default:
				break scan
			}
		}
		if copied || pc < len(code) && !over && d.arrays[pc] {
			continue
		}
		if next := pc + int(b32(loads)); (over || loads) && begins[next] { // a variable alone: the next statement takes its place
			if to[next] { // unless there is another way to get there
				continue
			}
			b.PC = len(code) // which drops b
			continue
		}
		if loads || pc >= len(code) {
			continue
		}
		if code[pc].Op == OpReturn {
			if d.fn.Async && pc > b.PC { // more than one instruction in V8, the first of which has it
				continue
			}
			for j := range d.Breaks {
				if r := &d.Breaks[j]; r.PC == pc && j != i {
					r.Stmt, b.PC = true, len(code) // which drops b
				}
			}
			continue
		}
		if _, ok := d.awaits[pc]; ok && pc == b.PC && !reads(code[pc].Op) && strings.HasPrefix(d.ba.src.Text[b.At:], "return") {
			continue
		}
		if at, ok := d.own(pc); ok && (pc > b.PC || d.passed[pc] || code[pc].Op != OpLdaGlobal && code[pc].Op != OpLdaLookup && code[pc].Op != OpLdaLookupCall) {
			b.PC, b.At = pc, at
		}
	}
}

// isBinary reports whether op has its left side in a register and the right one in the
// accumulator.
func isBinary(op Opcode) bool {
	return op >= OpAdd && op <= OpPow || op >= OpTestEqual && op <= OpTestInstanceOf
}

// jumpedTo has where jumps go.
func jumpedTo(code []Instruction) []bool {
	to := make([]bool, len(code)+1)
	for i := range code {
		if t, ok := code[i].IsJump(); ok && t >= 0 && int(t) < len(to) {
			to[t] = true
		}
	}
	return to
}

// nowhere is the place of the return that yield has for generators that are told to return.
const nowhere = math.MinInt

// A final is the end of a try statement with a finally block: the ways out of that, and
// where they come from.
type final struct {
	from    map[int][]int // of the jump at a pc: where its token is set
	returns []finalReturn // those that wait until the block has run
}

type finalReturn struct{ pc, at int }

// leaves notes that a return whose place is d.ret goes on at pc to a finally block.
func (f *final) leaves(pc, at int) { f.returns = append(f.returns, finalReturn{pc, at}) }

// dead drops what can't be reached, which V8 has no code for.
func (d *DebugInfo) dead() {
	code := d.ba.Code
	live := make([]bool, len(code)+1)
	var todo []int
	visit := func(pc int) {
		if pc >= 0 && pc < len(live) && !live[pc] {
			live[pc] = true
			todo = append(todo, pc)
		}
	}
	from := map[int][]int{}
	for _, f := range d.finals {
		for pc, l := range f.from {
			from[pc] = l
		}
	}
	to := jumpedTo(code)
	var tries, waits []int
	visit(0)
	for len(todo) > 0 {
		pc := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if pc < len(code) {
			t, jumps := code[pc].IsJump()
			next := true
			switch op := code[pc].Op; {
			case op == OpReturn, op == OpThrow:
				next = false
			case from[pc] != nil:
				waits = append(waits, pc)
				jumps, next = false, op != OpJump
			case op == OpJump, op == OpJumpLoop:
				next = false
			case op == OpEnterTry:
				tries = append(tries, pc)
				jumps = false
			case (op == OpJumpIfFalse || op == OpJumpIfTrue) && pc > 0 && !to[pc]:
				if yes, ok := truth(&code[pc-1]); ok {
					jumps = yes == (op == OpJumpIfTrue)
					next = !jumps
				}
			}
			if jumps {
				visit(int(t))
			}
			if next {
				visit(pc + 1)
			}
		}
		if len(todo) > 0 {
			continue
		}
		waits = slices.DeleteFunc(waits, func(pc int) bool {
			ok := slices.ContainsFunc(from[pc], func(pc int) bool { return live[pc] })
			if ok {
				visit(int(code[pc].A))
			}
			return ok
		})
		tries = slices.DeleteFunc(tries, func(pc int) bool {
			for i := pc + 1; i < int(code[pc].A); i++ {
				if live[i] && fails(code[i].Op) {
					visit(int(code[pc].A))
					return true
				}
			}
			return false
		})
	}
	d.live = live
	d.Breaks = slices.DeleteFunc(d.Breaks, func(b Break) bool { return b.PC < len(live) && !live[b.PC] })
	for i := range d.Breaks {
		if b := &d.Breaks[i]; b.At < 0 {
			switch b.At = d.finals[-2-b.At].last(d, live); {
			case b.At == nowhere: // only for a generator that is told to return
				b.PC = len(code)
			case b.At < 0:
				b.At = d.end()
			}
		}
	}
	d.Breaks = slices.DeleteFunc(d.Breaks, func(b Break) bool { return b.PC >= len(code) })
}

// last is the place of the return that stands for all that wait: the last that can be
// reached. It is nowhere if none of those has a place.
func (f *final) last(d *DebugInfo, live []bool) int {
	at := -1
	for _, r := range slices.Backward(f.returns) {
		switch {
		case !live[r.pc]:
		case r.at == nowhere:
			at = nowhere
		case r.at < -1:
			return d.finals[-2-r.at].last(d, live)
		default:
			return r.at
		}
	}
	return at
}

// truth is what a condition is that needs no code.
func truth(in *Instruction) (yes, ok bool) {
	switch in.Op {
	case OpLdaTrue:
		return true, true
	case OpLdaFalse, OpLdaNull:
		return false, true
	case OpLdaSmi:
		return in.A != 0, true
	}
	return false, false
}

// fails reports whether op can throw.
func fails(op Opcode) bool {
	switch op {
	case OpLdaTrue, OpLdaFalse, OpLdaNull, OpLdaUndefined, OpLdaSmi, OpLdaThis, OpLdaSelf, OpLdaHole, OpLdar, OpStar, OpMov, OpReturn,
		OpJump, OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNullish, OpJumpIfNotNullish, OpJumpIfUndefined, OpJumpIfToken, OpEnterTry, OpLeaveTry, OpPopEnv, OpCount:
		return false
	}
	return true
}

// compiled puts together what compiling ba has said.
func (d *DebugInfo) compiled() {
	ba := d.ba
	d.dead()
	d.elide()
	seen := map[int]bool{}
	for i := range d.Breaks {
		b := &d.Breaks[i]
		if b.PC >= len(ba.Code) {
			continue
		}
		switch op := ba.Code[b.PC].Op; {
		case op == OpReturn:
			b.Kind = BreakReturn
		case op == OpDebugger:
			b.Kind = BreakDebugger
		case isCall(op):
			b.Kind = BreakCall
			seen[b.PC] = true
		}
	}
	for pc := range ba.Code {
		switch op := ba.Code[pc].Op; {
		case !d.live[pc]:
		case isCall(op) && !seen[pc]:
			d.Breaks = append(d.Breaks, Break{PC: pc, At: ba.Where(pc), Kind: BreakCall})
		case op == OpYield, op == OpAwait, op == OpInitialYield:
			d.Breaks = append(d.Breaks, Break{PC: pc, At: ba.Where(pc), Kind: BreakSuspend})
		}
	}
	d.Breaks = slices.DeleteFunc(d.Breaks, func(b Break) bool { return b.PC >= len(ba.Code) })
	sort.SliceStable(d.Breaks, func(i, j int) bool { return d.Breaks[i].PC < d.Breaks[j].PC })
	at := d.From
	for i := range d.Breaks {
		if d.Breaks[i].Stmt {
			at = d.Breaks[i].At
		}
		d.Breaks[i].Of = at
	}
	for _, s := range ba.SubFuncs {
		f := s.fn
		if f == nil { // one that no source has, such as a default constructor
			if s.IsClass {
				at, end := int(s.start), len(s.Code)-1
				fn := &ast.Func{Name: s.Name, Pos: at, End: at + 1, Strict: true}
				fn.Scope = &ast.Scope{Kind: ast.ScopeFunc, Fn: fn, Parent: d.around[s], Strict: true, From: int32(at), To: int32(at)}
				d.kids = append(d.kids, &DebugInfo{ba: s, fn: fn, Start: at, From: at, To: at + 1, ret: -1, done: true, scopes: []scopeFrom{{0, fn.Scope}},
					Breaks: []Break{{PC: end, At: at, Of: at, Stmt: true, Kind: BreakReturn}}})
				if s.IsDerived {
					k := d.kids[len(d.kids)-1]
					k.Breaks = append([]Break{{At: at, Of: at, Stmt: true}}, k.Breaks...)
				}
			}
			continue
		}
		k := &DebugInfo{ba: s, fn: f, Start: f.Pos, From: f.Pos, To: f.End, ret: -1}
		if f.Scope != nil && int(f.Scope.From) >= f.Pos {
			k.From = int(f.Scope.From)
		}
		d.kids = append(d.kids, k)
	}
	d.done = true
}

// Prepare compiles the function for the debugger.
func (d *DebugInfo) Prepare() {
	if !d.done {
		d.ret = -1
		compileFor(d.ba, d)
		d.compiled()
	}
}

// DebugScript parses src again, for the debugger. It is nil if that isn't possible.
func DebugScript(src *Source) *DebugInfo {
	copied := *src
	d := &DebugInfo{Top: true, To: len(src.Text), ret: -1}
	if src.Of != nil {
		ba := src.Of()
		if ba == nil || ba.fn == nil {
			return nil
		}
		d.ba, d.fn, d.Start, d.To = ba, ba.fn, ba.fn.Pos, ba.fn.End
		d.Top = false
		if ba.fn.Scope != nil {
			d.From = int(ba.fn.Scope.From)
		}
		return d
	}
	if src.Module {
		prog, err := ast.ParseModuleWith(src.Text, src.Opts)
		if err != nil {
			return nil
		}
		m := compileModule(prog, &copied, d)
		d.ba = m.Body
		d.compiled()
		// Its functions are made by Init.
		init := &DebugInfo{ba: m.Init, ret: -1}
		init.compiled()
		d.kids = append(d.kids, init.kids...)
		return d
	}
	prog, err := ast.ParseWith(src.Text, src.Opts)
	if err != nil {
		return nil
	}
	opts := src.Opts
	if !opts.Eval {
		opts = ast.Options{Repl: opts.Repl}
	}
	d.ba = compileScript(prog, &copied, opts, d)
	d.compiled()
	return d
}

// Kids are the functions in d.
func (d *DebugInfo) Kids() []*DebugInfo { return d.kids }

// Strict and the like for tools.
func (d *DebugInfo) Name() string { return d.ba.Name }

// Has reports whether at is in the function.
func (d *DebugInfo) Has(at int) bool { return d.Top || d.Start <= at && at < d.To }

// Find is the part of d for ba, or nil.
func (d *DebugInfo) Find(ba *BytecodeArray) *DebugInfo {
	ba.Prepare()
	d.Prepare()
	if d.is(ba) {
		return d
	}
	for _, k := range d.kids {
		if k.To > k.Start && (ba.Start() < k.Start || ba.Start() >= k.To) {
			continue
		}
		if x := k.Find(ba); x != nil {
			return x
		}
	}
	return nil
}

func (d *DebugInfo) is(ba *BytecodeArray) bool {
	if d.Top != (ba.fn == nil && ba.start == 0 && ba.Source == "") {
		return false
	}
	if !d.Top && d.Start != ba.Start() || len(d.ba.Code) != len(ba.Code) || d.ba.IsArrow != ba.IsArrow || d.ba.IsMethod != ba.IsMethod || d.ba.IsClass != ba.IsClass {
		return false
	}
	for i := range ba.Code {
		if a, b := &ba.Code[i], &d.ba.Code[i]; a.Op != b.Op || a.A != b.A || a.B != b.B || a.C != b.C {
			return false
		}
	}
	return true
}

// At is the break that a function at pc is at, or the last before it; nil if there is none.
func (d *DebugInfo) At(pc int) *Break {
	var b *Break
	for i := range d.Breaks {
		if d.Breaks[i].PC > pc {
			break
		}
		b = &d.Breaks[i]
	}
	return b
}

// begins is where s does in the source, for code at pc.
func (d *DebugInfo) begins(s *ast.Scope, pc int) int {
	at, mine := d.loops[s]
	if s.Later > 0 && (mine && pc >= at || !mine && d.Start >= int(s.Later)) {
		return int(s.Later)
	}
	return int(s.From)
}

// scopeAt is the innermost scope at pc.
func (d *DebugInfo) scopeAt(pc int) *ast.Scope {
	var s *ast.Scope
	for _, x := range d.scopes {
		if x.pc > max(pc, 0) {
			break
		}
		s = x.scope
	}
	return s
}

// Slot is a variable of a scope.
type Slot struct {
	Name  string
	Reg   int // in a register, or -1
	Env   *value.Env
	Index int
	Const bool
	Gone  bool // it has no value that can be had
	at    int32
}

// Get is its value, a hole if there is none.
func (s *Slot) Get(regs []V) V {
	switch {
	case s.Gone:
	case s.Env != nil:
		return s.Env.Slots[s.Index].Deref()
	case s.Reg >= 0 && s.Reg < len(regs):
		return regs[s.Reg]
	}
	return value.Hole()
}

// Set changes it.
func (s *Slot) Set(regs []V, v V) bool {
	if s.Env != nil {
		p := &s.Env.Slots[s.Index]
		if p.Kind() == value.KindRef { // of another module
			return false
		}
		*p = v
	} else if s.Reg >= 0 && s.Reg < len(regs) {
		regs[s.Reg] = v
	} else {
		return false
	}
	return true
}

// Level is a scope that a function sees which has stopped.
type Level struct {
	Kind     ast.ScopeKind
	Slots    []Slot
	Env      *value.Env // if it has one
	Rest     *value.Env // that, or else the next one further out
	From, To int
	Body     bool // a function's own, or a program's
	Leaks    bool // the body's of a function with other than plain parameters, where eval adds variables
	Top      bool // a program's
	Local    bool // the body's of the function that a static block is a part of
	Outer    bool // not of the function that has stopped
	Named    bool // the function around it can say its name
	Of       string
}

// Around is env, the scopes around the function that has stopped at pc, for code that is
// typed there: a variable that nothing kept hides those of its name further out
// (EnsureLocalsBlockList). With from it is what that scope and those around it are.
func (d *DebugInfo) Around(pc int, env *value.Env, from *Level) *value.Env {
	type step struct {
		env  *value.Env
		gone *value.ScopeInfo
	}
	var steps []step
	any := false
	for s := d.scopeAt(pc); s != nil && s.Kind != ast.ScopeScript; s = s.Parent {
		if d.fn == nil || s.Fn == d.fn {
			continue
		}
		var x step
		if s.NeedsEnv() && matches(s, env) {
			x.env, env = env, env.Parent
		}
		if from != nil {
			if from.Kind != s.Kind || from.From != d.begins(s, pc) || from.To != int(s.To) {
				continue
			}
			from = nil
		}
		if s.Kind != ast.ScopeFunc || s.Parent != nil {
			for _, v := range s.Vars {
				if (!v.Captured || d.apart(s, v)) && v.Name != "" && v.Name[0] != '.' {
					if x.gone == nil {
						x.gone = &value.ScopeInfo{Typed: true, Gone: true}
					}
					x.gone.Names = append(x.gone.Names, v.Name)
					any = true
				}
			}
		}
		steps = append(steps, x)
	}
	if !any {
		for _, x := range slices.Backward(steps) {
			if x.env != nil {
				env = x.env
			}
		}
		return env
	}
	for _, x := range slices.Backward(steps) {
		if x.env != nil {
			if x.env.Info.Func && x.env.Dyn == nil {
				x.env.Dyn = map[string]V{}
			}
			c := *x.env
			c.Parent, env = env, &c
		}
		if x.gone != nil {
			env = &value.Env{Parent: env, Info: x.gone}
		}
	}
	return env
}

// apart reports whether v, of the scope s, is one that only the code of a module itself
// uses. V8 keeps no such variable for its functions.
func (d *DebugInfo) apart(s *ast.Scope, v *ast.Var) bool {
	return d.ba.src.Module && !v.Shared && !v.Import && (s.Parent == nil || s.Parent.Parent == nil)
}

// Bindless reports whether the function is an arrow function that has no use for this:
// then the tools can't tell what it is.
func (d *DebugInfo) Bindless() bool { return d.fn != nil && d.fn.Arrow && !d.fn.OuterThis }

// onlyThis reports whether env has nothing but what this is.
func onlyThis(env *value.Env) bool {
	return env != nil && env.Info != nil && len(env.Info.Names) == 1 && env.Info.Names[0] == ".this" && len(env.Dyn) == 0
}

// matches reports whether env is the one of s. A function can stop before it has it.
func matches(s *ast.Scope, env *value.Env) bool {
	if env == nil || (s.Kind == ast.ScopeWith) != (env.With != nil) {
		return false
	}
	if s.Kind == ast.ScopeWith {
		return true
	}
	if env.Info == nil {
		return false
	}
	n := 0
	for _, v := range s.Vars {
		if v.Captured {
			if n >= len(env.Info.Names) || env.Info.Names[n] != v.Name {
				return false
			}
			n++
		}
	}
	return n == len(env.Info.Names)
}

// Levels are the scopes that the function sees at pc in env, the innermost first, as far
// as they are in its script, and the Env around those. With own they are only the
// function's.
func (d *DebugInfo) Levels(pc int, env *value.Env, own bool) (l []Level, outer *value.Env) {
	var child *ast.Scope // merged into the next
	for s := d.scopeAt(pc); s != nil && s.Kind != ast.ScopeScript; s = s.Parent {
		mine := d.fn == nil || s.Fn == d.fn
		if own && !mine {
			break
		}
		x := Level{Kind: s.Kind, From: d.begins(s, pc), To: int(s.To), Body: s.Kind == ast.ScopeFunc, Top: s.Parent == nil, Outer: !mine}
		x.Leaks = x.Body && s.VarEval && s.Fn != nil && s.Fn.BodyScope == s && s.Fn.Scope != s
		if mine && !own && child == nil && s.Kind == ast.ScopeClass && !slices.ContainsFunc(s.Vars, func(v *ast.Var) bool {
			return v.Name != "" && v.Name[0] != '.' && v.Name[0] != '#' && (v.Used || v.Captured || s.HasEval)
		}) {
			if s.NeedsEnv() && matches(s, env) {
				env = env.Parent
			}
			continue // V8 has none while it makes such a class
		}
		if s.Fn != nil {
			x.Of = s.Fn.Name
			for f := s; f != nil && f.Fn == s.Fn; f = f.Parent {
				x.Named = x.Named || f.Kind == ast.ScopeFunc && f.Parent != nil && f.NeedsEnv()
			}
		}
		if s.NeedsEnv() {
			if !own && onlyThis(env) && !matches(s, env) && matches(s, env.Parent) {
				env = env.Parent // an eval has one more
			}
			if own && env != nil || matches(s, env) {
				x.Env, env = env, env.Parent
			}
		}
		if x.Rest = x.Env; x.Rest == nil {
			x.Rest = env
		}
		for _, v := range inOrder(s.Vars) {
			if own && v.Kind == ast.VarFnName && !v.Used && !s.HasEval {
				continue // V8 gives it no place
			}
			y := Slot{Name: v.Name, Reg: -1, Const: v.Kind == ast.VarConst, at: v.At}
			switch v.Kind {
			case ast.VarVar, ast.VarFunc, ast.VarFnName, ast.VarConst, ast.VarClass:
				if !own && !v.Used && !s.HasEval && !x.Top && !(x.Kind == ast.ScopeBlock && s.Parent != nil && s.Parent.Parent == nil) {
					continue
				}
			}
			if v.Captured {
				if x.Env == nil || v.Index >= len(x.Env.Slots) || !mine && d.apart(s, v) {
					y.Gone = true
				} else {
					y.Env, y.Index = x.Env, v.Index
				}
			} else if s.Kind == ast.ScopeFunc && mine && d.Top && !d.ba.IsEval && !d.ba.src.Module {
				continue // global
			} else if !mine {
				y.Gone = true
			} else {
				y.Reg = v.Index
			}
			if at, ok := d.born[v]; ok && mine && !v.Hole && pc <= at {
				y.Gone = true
			}
			x.Slots = append(x.Slots, y)
		}
		if own {
			l = append(l, x)
			continue
		}
		n := len(l)
		hidden := s.Hidden && n > 0
		if hidden {
			for _, v := range x.Slots {
				hidden = hidden && slices.ContainsFunc(l[n-1].Slots, func(y Slot) bool { return y.Name == v.Name })
			}
		}
		switch {
		case hidden:
		case n > 0 && s.Kind == ast.ScopeBlock && len(s.Vars) > 0 && s.Vars[0].Kind == ast.VarFnName:
			// The name of a function expression is with its own variables.
			for _, v := range x.Slots {
				if !slices.ContainsFunc(l[n-1].Slots, func(y Slot) bool { return y.Name == v.Name }) {
					l[n-1].Slots = append([]Slot{v}, l[n-1].Slots...)
				}
			}
		case n > 0 && child != nil:
			y := &l[n-1]
			x.Slots = append(x.Slots, y.Slots...)
			if x.Top {
				slices.SortStableFunc(x.Slots, func(a, b Slot) int { return cmp.Compare(a.at, b.at) })
			}
			if x.Env == nil || len(x.Env.Dyn) == 0 {
				x.Env = y.Env
			}
			x.Rest = y.Rest
			*y = x
		case s.Kind == ast.ScopeBlock && len(s.Vars) == 0 && !x.Top && !(s.Parent != nil && s.Parent.Parent == nil):
		default:
			l = append(l, x)
		}
		child = nil
		if p := s.Parent; p != nil && (p.Parent == nil || s.Kind == ast.ScopeFunc && p.Kind == ast.ScopeFunc && p.Fn == s.Fn && !s.VarEval ||
			s.Kind == ast.ScopeClass && p.Kind == ast.ScopeClass && p.From == s.From) {
			child = s
		}
	}
	return l, env
}

// --- Code that can stop ---

// Instrument gives ba code of its own that the debugger may change. A frame that runs
// the function has the same.
func (ba *BytecodeArray) Instrument() {
	ba.Prepare()
	if ba.Stops {
		return
	}
	if ba.Stops = true; ba.Fast == nil {
		ba.Fast = slices.Clone(ba.Code)
	} else {
		copy(ba.Fast, ba.Code)
	}
}

// Restore undoes Instrument.
func (ba *BytecodeArray) Restore() {
	if ba.Compiled != nil && ba.Stops {
		copy(ba.Fast, ba.Code)
		ba.Fast, ba.Sparkplug, ba.Stops = nil, nil, false
	}
}

// Stop has frames ask the host before the instruction at pc, or no longer.
func (ba *BytecodeArray) Stop(pc int, on bool) {
	if on {
		ba.Fast[pc].Op = OpDebugBreak
	} else {
		ba.Fast[pc] = ba.Code[pc]
	}
}

// Frame returns the registers of a call and its Env, or false for one whose code is
// optimized.
func (c *CallInfo) Frame() (regs []V, env *value.Env, ok bool) {
	if c.frame == nil {
		return nil, nil, false
	}
	return c.frame.regs, c.frame.env, true
}

// Handled reports whether the call is in a try whose handler gets exceptions.
func (c *CallInfo) Handled() bool {
	if c.frame != nil {
		return len(c.frame.handlers) > 0
	}
	return len(c.Handlers()) > 0
}

// Handlers are where those begin, the innermost last.
func (c *CallInfo) Handlers() (l []int) {
	if c.frame != nil {
		for _, h := range c.frame.handlers {
			l = append(l, int(h.PC))
		}
	} else if c.Fn != nil { // optimized code
		if ba, ok := c.Fn.Bytecode.(*BytecodeArray); ok && ba.HasExceptions {
			l = ba.handlersAt(c.PC)
		}
	}
	return l
}

// handlersAt are the handlers that are active at pc, the innermost last.
func (ba *BytecodeArray) handlersAt(pc int) []int {
	type state struct {
		pc int
		l  []int
	}
	seen := make([]bool, len(ba.Code))
	todo := []state{{}}
	for len(todo) > 0 {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for s.pc >= 0 && s.pc < len(ba.Code) && !seen[s.pc] {
			if s.pc == pc {
				return s.l
			}
			seen[s.pc] = true
			in := &ba.Code[s.pc]
			to, jumps := in.IsJump()
			s.pc++
			switch in.Op {
			case OpEnterTry:
				todo = append(todo, state{int(in.A), s.l})
				s.l = append(slices.Clip(s.l), int(in.A))
				continue
			case OpLeaveTry:
				s.l = s.l[:max(len(s.l)-1, 0)]
				continue
			case OpReturn, OpThrow:
				s.pc = -1
			}
			if jumps {
				todo = append(todo, state{int(to), s.l})
				if in.Op == OpJump || in.Op == OpJumpLoop {
					break
				}
			}
		}
	}
	return nil
}

// Result is what a function returns that has stopped at its end, and SetResult changes it.
func (c *CallInfo) Result() V {
	if c.frame == nil {
		return V{}
	}
	return c.frame.acc
}

func (c *CallInfo) SetResult(v V) {
	if c.frame != nil {
		c.frame.acc = v
	}
}

// Initial reports whether the call is at the yield before a generator's body.
func (c *CallInfo) Initial() bool {
	ba, _ := c.Fn.Bytecode.(*BytecodeArray)
	return ba != nil && ba.Code[c.PC].Op == OpInitialYield
}

// Arguments makes the object arguments for a function that has none of its own.
func (c *CallInfo) Arguments(h Host) (v V, ok bool) {
	if c.frame == nil || c.frame.ba.IsArrow {
		return V{}, false
	}
	return c.frame.arguments(h, 2), true
}

// Passed are the arguments and new.target.
func (c *CallInfo) Passed() ([]V, V) {
	if c.frame != nil {
		return c.frame.args, c.frame.newTarget
	}
	return c.Args, c.NewTarget
}

// Terminated is the error of a script that is ended from outside: none can catch it.
var Terminated = errors.New("execution was terminated")

// Restart is the error that has the function of Call begin again. Those that it has
// called end.
type Restart struct{ Call *CallInfo }

func (*Restart) Error() string { return "a function begins again" }

// uncatchable reports whether scripts must not see err.
// Refused ends a function that may have a side effect, where there must be none.
var Refused = errors.New("possible side effect")

func uncatchable(err error) bool {
	if err == Terminated || err == Refused {
		return true
	}
	_, ok := err.(*Restart)
	return ok
}

// again readies f to run from its start if err asks for that.
func (f *frame) again(h Host, info *CallInfo, err error) bool {
	r, ok := err.(*Restart)
	if !ok || r.Call != info || f.ba.IsGenerator || f.ba.IsAsync {
		return false
	}
	clear(f.regs)
	SetArgs(h, f.ba, f.regs, f.args)
	f.env, f.handlers = f.info.Fn.ClosureEnv, f.handlers[:0]
	return true
}

// chained notes the calls in e whose result has catch or then called on it
// (CallsCatchMethod).
func (c *compiler) chained(e *ast.CallExpr) {
	m, ok := e.Callee.(*ast.MemberExpr)
	if !ok || m.Index != nil || m.Private != nil || m.Optional || e.Optional || len(e.Args) == 0 || len(e.Args) > 2 || hasSpread(e.Args) {
		return
	}
	for _, a := range e.Args {
		switch a.(type) {
		case *ast.CondExpr, *ast.LogicalExpr, *ast.AwaitExpr, *ast.YieldExpr:
			return
		}
	}
	switch m.Property {
	case "catch":
	case "then":
		if len(e.Args) != 2 && !c.dbg.caught[e] {
			return
		}
	case "finally":
		if !c.dbg.caught[e] {
			return
		}
	default:
		return
	}
	switch m.Object.(type) {
	case *ast.CallExpr, *ast.NewExpr:
		c.dbg.catching(m.Object)
	}
}

func (d *DebugInfo) catching(e ast.Expr) {
	if d.caught == nil {
		d.caught = map[ast.Expr]bool{}
	}
	d.caught[e] = true
}

// followed notes the call that s stores in a variable, if next goes on with that one.
func (c *compiler) followed(s, next ast.Stmt) {
	var name string
	var from ast.Expr
	switch s := s.(type) {
	case *ast.VarDeclList:
		d := s.Decls[len(s.Decls)-1]
		if id, ok := d.Target.(*ast.Ident); ok {
			name, from = id.Name, d.Init
		}
	case *ast.ExprStmt:
		if a, ok := s.Expr.(*ast.AssignExpr); ok && a.Op == ast.TokAssign {
			if id, ok := a.Left.(*ast.Ident); ok {
				name, from = id.Name, a.Right
			}
		}
	}
	switch from.(type) {
	case *ast.CallExpr, *ast.NewExpr:
	default:
		return
	}
	x, ok := next.(*ast.ExprStmt)
	if !ok {
		return
	}
	gets := false
	for e := x.Expr; ; {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			break
		}
		m, ok := call.Callee.(*ast.MemberExpr)
		if !ok || m.Index != nil || m.Private != nil {
			return
		}
		switch {
		case m.Property == "catch" && len(call.Args) > 0, m.Property == "then" && len(call.Args) == 2:
			gets = true
		case m.Property != "then" && m.Property != "finally":
			gets = false
		}
		e = m.Object
		if id, ok := e.(*ast.Ident); ok && id.Name == name && gets {
			c.dbg.catching(from)
		}
	}
}

// called is told of the call e that was emitted last.
func (c *compiler) called(e ast.Expr) {
	if c.dbg != nil && c.dbg.caught[e] {
		if c.dbg.calls == nil {
			c.dbg.calls = map[int]bool{}
		}
		c.dbg.calls[len(c.ba.Code)-1] = true
	}
}

// CallsCatch reports whether the call at pc gives a promise that gets a handler for
// rejections right after.
func (d *DebugInfo) CallsCatch(pc int) bool { return d.calls[pc] }

// Catches reports whether one of these handlers is a catch, and not only the end of a
// finally block or of a loop, which throw the exception again.
func (d *DebugInfo) Catches(handlers []int) bool {
	for _, pc := range handlers {
		if d.catches[pc] {
			return true
		}
	}
	return false
}

// loads notes for the debugger that id is read at pc, if a catch block has it.
func (c *compiler) loads(id *ast.Ident, pc int) {
	if d := c.dbg; d != nil && id.Var.Scope != nil && id.Var.Scope.Kind == ast.ScopeCatch {
		d.inContext(pc)
	}
}

func (d *DebugInfo) inContext(pc int) {
	if d.context == nil {
		d.context = map[int]bool{}
	}
	d.context[pc] = true
}

// ofScript reports whether name is a let, const or class of the script itself.
func (c *compiler) ofScript(name string) bool {
	for s := c.scope; s != nil; s = s.Parent {
		if s.Kind == ast.ScopeScript {
			return slices.ContainsFunc(s.Vars, func(v *ast.Var) bool { return v.Name == name && v.Lexical() })
		}
	}
	return false
}

// Part reports whether it is a static block, which returns to the rest of its class.
func (d *DebugInfo) Part() bool { return d.ba.Part }

// inOrder are variables in the order of their declarations: parameters and what has none
// are first.
func inOrder(l []*ast.Var) []*ast.Var {
	by := func(a, b *ast.Var) int { return cmp.Compare(a.At, b.At) }
	if slices.IsSortedFunc(l, by) {
		return l
	}
	l = slices.Clone(l)
	slices.SortStableFunc(l, by)
	return l
}
