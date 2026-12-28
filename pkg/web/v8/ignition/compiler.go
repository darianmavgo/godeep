package ignition

import (
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// sourceURL returns the last //# sourceURL= or //@ sourceURL= of src.
func sourceURL(src string) string {
	if !strings.Contains(src, "sourceURL=") {
		return ""
	}
	url := ""
	take := func(rest string) {
		if !strings.HasPrefix(rest, "# sourceURL=") && !strings.HasPrefix(rest, "@ sourceURL=") {
			return
		}
		rest = rest[len("# sourceURL="):]
		end := 0
		for end < len(rest) && rest[end] != '\n' && rest[end] != '\r' && rest[end] != ' ' && rest[end] != '\t' && rest[end] != '"' && rest[end] != '\'' {
			end++
		}
		url = rest[:end]
	}
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '\'', '"', '`':
			q := src[i]
			for i++; i < len(src) && src[i] != q; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '/':
			if i+1 >= len(src) {
				continue
			}
			if src[i+1] == '/' {
				take(src[i+2:])
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else if src[i+1] == '*' {
				j := strings.Index(src[i+2:], "*/")
				if j < 0 {
					return url
				}
				i += j + 3
			}
		}
	}
	return url
}

// CompileProgram compiles a script or eval code.
func CompileProgram(prog *ast.Program) (*BytecodeArray, error) {
	return CompileScript(prog, "", ast.Options{}), nil
}

// CompileScript compiles prog, which was parsed with opts.
func CompileScript(prog *ast.Program, name string, opts ast.Options) *BytecodeArray {
	if u := sourceURL(prog.Src); u != "" {
		name = u
	}
	return compileScript(prog, &Source{Text: prog.Src, Name: name}, opts, nil)
}

func compileScript(prog *ast.Program, src *Source, opts ast.Options, dbg *DebugInfo) *BytecodeArray {
	src.Blocks = prog.Blocks
	ba := &BytecodeArray{Name: "<script>", Strict: prog.Strict, IsEval: opts.Eval, IsAsync: prog.Async, src: src, opts: opts, Compiled: &Compiled{}}
	ba.Vars, ba.AnnexB = prog.VarNames, prog.AnnexB
	for _, v := range prog.LexVars {
		ba.Lex = append(ba.Lex, LexDecl{v.Name, v.Kind == ast.VarConst || v.Kind == ast.VarUsing || v.Kind == ast.VarAwaitUsing})
	}
	c := newCompiler(ba, prog.Fn)
	if dbg != nil {
		c.dbg, dbg.ba, dbg.fn = dbg, ba, prog.Fn
	}
	c.enter(prog.Fn.Scope, nil)
	if t := prog.Fn.This; t != nil && t.Captured {
		c.emit(OpLdaThis, 0, 0, 0)
		c.initVar(t)
	}
	c.completion = c.tmp()
	if len(ba.Vars)+len(ba.Lex)+len(prog.Funcs)+len(ba.AnnexB) > 0 {
		c.emit(OpDeclareVars, 0, 0, 0)
	}
	// The functions see the lexical declarations, so their Env comes first.
	c.enter(prog.Scope, nil)
	c.hoist(prog.Fn.Funcs, prog.Fn.Scope)
	for _, f := range prog.Funcs {
		ba.Funcs = append(ba.Funcs, f.Name)
		c.closure(f.Fn, "")
		c.emit(OpDeclareFunc, c.name(f.Name), 0, 0)
	}
	c.counted()
	if c.dbg != nil {
		c.dbg.used = resultsOf(prog.Body)
	}
	c.stmts(prog.Body)
	if prog.Async { // in an array: the promise is not to wait for the value
		c.emit(OpCreateArray, c.completion, 1, 0)
	} else {
		c.emit(OpLdar, c.completion, 0, 0)
	}
	c.returns()
	c.emit(OpReturn, 0, 0, 0)
	c.finish()
	return ba
}

// ModuleCode is a compiled module. Init and Body run in an Env of Lex inside
// one of Vars: Init creates the functions and Body is the rest.
type ModuleCode struct {
	Vars, Lex  *value.ScopeInfo
	Init, Body *BytecodeArray
}

// CompileModule compiles prog, which ast.ParseModule returned.
func CompileModule(prog *ast.Program, name string) *ModuleCode {
	return compileModule(prog, &Source{Text: prog.Src, Name: name, Module: true}, nil)
}

func compileModule(prog *ast.Program, src *Source, dbg *DebugInfo) *ModuleCode {
	src.Blocks = prog.Blocks
	m := &ModuleCode{Vars: scopeInfo(prog.Fn.Scope), Lex: scopeInfo(prog.Scope)}
	m.Vars.Kind, m.Lex.Kind = value.ModuleScope, value.ModuleScope
	// Both Envs exist even when empty.
	compile := func(async bool, code func(c *compiler)) *BytecodeArray {
		ba := &BytecodeArray{Name: "", Strict: true, IsAsync: async, src: src, Compiled: &Compiled{}}
		c := newCompiler(ba, prog.Fn)
		c.scope = prog.Scope
		code(c)
		c.emit(OpLdaUndefined, 0, 0, 0)
		c.returns()
		c.emit(OpReturn, 0, 0, 0)
		c.finish()
		return ba
	}
	prog.Fn.Scope.KeepEnv()
	prog.Scope.KeepEnv()
	m.Init = compile(false, func(c *compiler) { c.hoist(prog.Fn.Funcs, prog.Fn.Scope) })
	prog.Fn.Async = prog.Module.Async
	m.Body = compile(prog.Module.Async, func(c *compiler) {
		if dbg != nil {
			c.dbg, dbg.ba, dbg.fn = dbg, c.ba, prog.Fn
		}
		c.counted()
		c.disposing(prog.Scope, func() { c.stmts(prog.Body) })
	})
	return m
}

// describe makes the BytecodeArray of f without compiling it.
func describe(f *ast.Func, name string, src *Source, opts ast.Options) *BytecodeArray {
	ba := &BytecodeArray{
		Name: name, Source: f.Source, Length: f.Length,
		IsArrow: f.Arrow, IsAsync: f.Async, IsGenerator: f.Generator,
		IsMethod: f.Kind == ast.FuncMethod || f.Kind == ast.FuncGetter || f.Kind == ast.FuncSetter || f.Kind == ast.FuncFieldInit,
		IsClass:  f.Kind == ast.FuncCtor || f.Kind == ast.FuncDerivedCtor, IsDerived: f.Kind == ast.FuncDerivedCtor,
		Strict: f.Strict, src: src, fn: f, opts: opts, end: int32(f.End),
	}
	if f.Kind == ast.FuncFieldInit && name == "" {
		ba.end = 0 // a static block is a part of the initializer around it
	}
	return ba
}

type ctlKind uint8

const (
	ctlLabel   ctlKind = iota // break (and continue) target
	ctlEnv                    // an Env to pop
	ctlTry                    // a handler to pop
	ctlFinally                // a handler to pop and a finally block to run
	ctlIter                   // a handler to pop and an iterator to close
)

type exitKind uint8

const (
	exitBreak exitKind = iota
	exitContinue
	exitReturn
)

type exit struct {
	kind   exitKind
	target *ctl
}

// ctl is something between a jump and its target.
type ctl struct {
	kind          ctlKind
	labels        []string
	loop          bool
	plain         bool  // unlabeled break applies (loops and switch)
	breaks, conts []int // jumps to patch
	token, val    int32 // finally
	exits         []exit
	final         *final // for the debugger
	index         int    // of that
	entries       []int
	iter          int32
	async         bool
	owner         *ctl // loop that the iterator belongs to
}

type compiler struct {
	ba         *BytecodeArray
	fn         *ast.Func
	scope      *ast.Scope
	names      map[string]int32
	smis       map[string]int32 // string constants
	nreg       int32
	completion int32 // register of the completion value, or -1
	ctls       []*ctl
	opts       [][]int  // short-circuit jumps of the enclosing optional chains
	labels     []string // labels of the statement about to be compiled
	patSrc     span     // the value a pattern takes apart
	patFrom    int      // or where that comes from
	patAt      int      // and, for an array pattern, its place
	pend       int      // 1 + where the statement begins that has no instruction yet
	place      int      // 1 + the last place, or 0: that of the instruction at placePC
	placePC    int
	opPos      int        // of the operator that the next store is for, or 0
	dbg        *DebugInfo // what the debugger wants to know, or nil
	disposer   int32      // register of what the innermost using scope disposes of
	blocks     *blocks    // to count, or nil
	nameKey    int32      // 1+ register of a computed key that names the next anonymous class
}

func newCompiler(ba *BytecodeArray, f *ast.Func) *compiler {
	c := &compiler{ba: ba, fn: f, names: map[string]int32{}, completion: -1}
	if ba.src != nil && ba.src.Blocks != nil {
		c.blocks = &blocks{Blocks: ba.src.Blocks}
	}
	return c
}

// compileFunc generates the code of a function described by describe.
func compileFunc(ba *BytecodeArray) { compileFor(ba, nil) }

func compileFor(ba *BytecodeArray, dbg *DebugInfo) {
	f := ba.fn
	ba.fn, ba.Compiled = nil, &Compiled{}
	ba.start = int32(f.Pos)
	c := newCompiler(ba, f)
	c.dbg = dbg
	c.scope = f.Scope.Parent
	n := int32(len(f.Params))
	ba.Params = make([]string, n)
	c.nreg = n
	ba.NumRegs = int(n)
	if f.SelfScope != nil {
		c.scope = f.SelfScope.Parent
		c.enter(f.SelfScope, nil)
		c.emit(OpLdaSelf, 0, 0, 0)
		c.initVar(f.SelfName)
		c.scope = f.SelfScope
	}
	c.counted()
	c.enterFunc(f)
	if f.Generator {
		c.emit(OpInitialYield, 0, 0, 0)
	}
	c.disposing(c.scope, func() { c.stmts(f.Body) })
	if len(ba.Code) == 0 || ba.Code[len(ba.Code)-1].Op != OpReturn || c.jumpsToEnd() {
		c.emit(OpLdaUndefined, 0, 0, 0)
		c.ret()
	}
	c.finish()
}

func (c *compiler) jumpsToEnd() bool {
	n := int32(len(c.ba.Code))
	for i := range c.ba.Code {
		if t, ok := c.ba.Code[i].IsJump(); ok && t == n {
			return true
		}
	}
	return false
}

func (c *compiler) enterFunc(f *ast.Func) {
	ba := c.ba
	// Plain parameters live in the registers they arrive in.
	c.scope = f.Scope
	if f.Simple {
		for i, p := range f.Params {
			if v := f.Scope.Lookup(p.(*ast.Ident).Name); !v.Captured {
				v.Index = i
			}
		}
	}
	c.enterVars(f.Scope, f.Simple)
	for _, h := range []struct {
		v  *ast.Var
		op Opcode
	}{{f.This, OpLdaThis}, {f.NewTarget, OpLdaNewTarget}, {f.HomeObj, OpLdaHome}, {f.Self, OpLdaSelf}} {
		if h.v != nil && !(h.v == f.This && f.Kind == ast.FuncDerivedCtor) {
			c.emit(h.op, 0, 0, 0)
			c.initVar(h.v)
		}
	}
	if v := f.Arguments; v != nil {
		mapped := int32(0)
		if f.Strict || !f.Simple {
			mapped = 2
		}
		if !f.Strict && f.Simple && len(f.Params) > 0 {
			mapped = 1
			ba.MappedSlots = make([]int, len(f.Params))
			seen := map[string]bool{}
			for i := len(f.Params) - 1; i >= 0; i-- {
				n := f.Params[i].(*ast.Ident).Name
				ba.MappedSlots[i] = -1
				if !seen[n] {
					ba.MappedSlots[i] = f.Scope.Lookup(n).Index
				}
				seen[n] = true
			}
		}
		c.emit(OpCreateArgs, mapped, 0, 0)
		c.initVar(v)
	}
	for i, p := range f.Params {
		if id, ok := p.(*ast.Ident); ok && f.Simple {
			if v := f.Scope.Lookup(id.Name); v.Captured {
				c.emit(OpLdar, int32(i), 0, 0)
				c.initVar(v)
			}
			continue
		}
		if r, ok := p.(*ast.RestElement); ok {
			ba.RestParam = true
			p = r.Arg
		}
		c.emit(OpLdar, int32(i), 0, 0)
		c.patFrom, c.patAt = fromParam, f.Pos
		if n := strings.IndexByte(c.ba.src.Text[f.Pos:], '('); n >= 0 {
			c.patAt += n
		}
		c.assignTo(p, true)
	}
	if b := f.BodyScope; b != nil {
		c.scope = b
		c.enterVars(b, false)
		for _, v := range b.Vars {
			if v.Param {
				c.loadVar(f.Scope.Lookup(v.Name))
				c.initVar(v)
			}
		}
	}
	c.hoist(f.Funcs, c.scope)
}

// hoist creates the functions declared at the top of a function, whose
// bindings are in s.
func (c *compiler) hoist(l []*ast.FuncDecl, s *ast.Scope) {
	for i, f := range l {
		last := true
		for _, g := range l[i+1:] {
			last = last && g.Name != f.Name
		}
		if last {
			c.closure(f.Fn, "")
			c.initVar(s.Lookup(f.Name))
		}
	}
}

func (c *compiler) finish() {
	c.names, c.smis, c.ctls = nil, nil, nil
	// Without the room that append left.
	c.ba.Code, c.ba.pos = slices.Clone(c.ba.Code), slices.Clone(c.ba.pos)
	c.ba.points = slices.Clone(c.ba.points)
}

// --- Emission ---

func (c *compiler) emit(op Opcode, a, b, cc int32) int {
	c.ba.Code = append(c.ba.Code, Instruction{Op: op, A: a, B: b, C: cc, FBSlot: -1})
	if op == OpEnterTry {
		c.ba.HasExceptions = true
	}
	if c.dbg != nil && c.scope != c.dbg.last {
		c.dbg.last = c.scope
		c.dbg.scopes = append(c.dbg.scopes, scopeFrom{len(c.ba.Code) - 1, c.scope})
	}
	c.begun(op)
	return len(c.ba.Code) - 1
}

func (c *compiler) emitFB(op Opcode, a, b, cc int32, n *int) int {
	i := c.emit(op, a, b, cc)
	c.ba.Code[i].FBSlot = int32(*n)
	*n++
	return i
}

// at records the source range of the instruction emitted last.
func (c *compiler) at(start, end int) {
	pc := int32(len(c.ba.Code) - 1)
	if n := len(c.ba.pos); n > 0 && c.ba.pos[n-1].pc == pc {
		c.ba.pos = c.ba.pos[:n-1]
	}
	c.ba.pos = append(c.ba.pos, position{pc, int32(start), int32(end)})
	c.placed()
}

// placed is called when the instruction emitted last gets a place.
func (c *compiler) placed() {
	if pc := len(c.ba.Code) - 1; c.place == 0 || c.placePC != pc {
		c.place, c.placePC = 0, pc
	}
}

// span is the text that an error names, where it is reported, and what an
// iterator knows of it (iterText and so on).
type span struct {
	start, end, at int
	kind           int32
}

// spanOf returns the span of e, which is at start to end.
func spanOf(e ast.Expr, start, end int) span {
	s := span{start, end, start, iterText}
	switch e := e.(type) {
	case *ast.CallExpr:
		if _, ok := e.Callee.(*ast.FuncExpr); ok {
			s.kind = iterUnnamed
			break
		}
		s = span{e.Pos, e.End, e.Pos, iterCall}
		if m, ok := e.Callee.(*ast.MemberExpr); ok && m.Index == nil {
			s.at = m.NamePos
		}
	case *ast.NewExpr:
		s = span{e.Pos, e.End, start, iterCall}
	case *ast.AssignExpr:
		s.at = e.OpPos
	case *ast.MemberExpr:
		if e.Index == nil {
			s.at = e.NamePos
		}
	}
	return s
}

// patternSource returns the span of init, which the pattern t takes apart. An
// array pattern's error quotes few kinds of values.
func (c *compiler) patternSource(t, init ast.Expr, start, end int) span {
	s := spanOf(init, start, end)
	if _, ok := t.(*ast.ArrayPattern); !ok {
		return s
	}
	switch e := init.(type) {
	case *ast.CallExpr:
		if _, ok := e.Callee.(*ast.MemberExpr); ok {
			s.kind, s.at = iterCalled, start
		}
	case *ast.MemberExpr, *ast.BinaryExpr, *ast.SeqExpr:
		s.kind, s.at = iterUnnamed, start
	}
	return s
}

// atSpan is at for the text s.
func (c *compiler) atSpan(s span) {
	if s.end == 0 {
		return
	}
	c.at(s.start, s.end)
	if s.at != s.start {
		c.point(s.at)
	}
}

// storing says that the operator at pos does the store that follows.
func (c *compiler) storing(pos int, store func()) {
	c.opPos = pos
	store()
	c.opPos = 0
}

// stored is called after an instruction that stores and may fail.
func (c *compiler) stored() {
	if c.opPos > 0 {
		c.point(c.opPos)
	}
}

// point says where errors of the last instruction are.
func (c *compiler) point(at int) {
	c.ba.points = append(c.ba.points, point{int32(len(c.ba.Code) - 1), int32(at)})
	c.placed()
}

func (c *compiler) pc() int32 { return int32(len(c.ba.Code)) }

func (c *compiler) jump(op Opcode) int { return c.emit(op, -1, 0, 0) }

// patch makes the jump at i go to the next instruction.
func (c *compiler) patch(i int) {
	in := &c.ba.Code[i]
	switch in.Op {
	case OpForOfStep, OpIterUnwrap, OpIterReturn, OpForInNext, OpDelegateResult, OpDisposeStep:
		in.B = c.pc()
	default:
		in.A = c.pc()
	}
}

func (c *compiler) patchAll(l []int) {
	for _, i := range l {
		c.patch(i)
	}
}

func (c *compiler) name(s string) int32 {
	if i, ok := c.names[s]; ok {
		return i
	}
	i := int32(len(c.ba.Names))
	c.ba.Names = append(c.ba.Names, s)
	c.names[s] = i
	return i
}

func (c *compiler) constant(v V) {
	i := -1
	if v.Kind() == value.KindString {
		if j, ok := c.smis[v.Str()]; ok {
			i = int(j)
		}
	}
	if i < 0 {
		i = len(c.ba.Constants)
		c.ba.Constants = append(c.ba.Constants, v)
		if v.Kind() == value.KindString {
			if c.smis == nil {
				c.smis = map[string]int32{}
			}
			c.smis[v.Str()] = int32(i)
		}
	}
	c.emit(OpLdaConstant, int32(i), 0, 0)
}

func (c *compiler) str(s string) { c.constant(value.FromString(s)) }

func (c *compiler) number(f float64) {
	switch {
	case f == 0 && !math.Signbit(f):
		c.emit(OpLdaZero, 0, 0, 0)
	case f == math.Trunc(f) && f >= math.MinInt32 && f <= math.MaxInt32 && f != 0:
		c.emit(OpLdaSmi, int32(f), 0, 0)
	default:
		c.constant(value.FromNumber(f))
	}
}

func (c *compiler) tmp() int32 { return c.regs(1) }

func (c *compiler) regs(n int32) int32 {
	r := c.nreg
	c.nreg += n
	c.ba.NumRegs = max(c.ba.NumRegs, int(c.nreg))
	return r
}

func (c *compiler) star() int32 {
	r := c.tmp()
	c.emit(OpStar, r, 0, 0)
	return r
}

func (c *compiler) ldar(r int32) { c.emit(OpLdar, r, 0, 0) }

// --- Scopes and variables ---

func constness(v *ast.Var, strict bool) uint8 {
	switch v.Kind {
	case ast.VarConst, ast.VarPrivate:
		return 1
	case ast.VarUsing:
		return 3
	case ast.VarAwaitUsing:
		return 4
	case ast.VarFnName:
		if strict {
			return 1
		}
		return 2
	}
	return 0
}

// scopeInfo describes the Env of s and numbers the variables in it.
func scopeInfo(s *ast.Scope) *value.ScopeInfo {
	info := &value.ScopeInfo{Func: s.VarEval, Params: s.Kind == ast.ScopeFunc && s.Fn != nil && s.Fn.BodyScope != nil && s.Fn.BodyScope != s}
	if s.Fn != nil {
		info.Of = s.Fn.Name
	}
	switch s.Kind {
	case ast.ScopeBlock:
		if s.Parent != nil && s.Parent.Parent == nil {
			info.Kind = value.EvalScope // a module says so itself
		}
	case ast.ScopeFunc:
		info.Kind = value.FunctionScope
	case ast.ScopeCatch:
		info.Kind = value.CatchScope
	}
	for _, v := range s.Vars {
		if v.Captured {
			v.Index = len(info.Names)
			info.Names = append(info.Names, v.Name)
			info.Consts = append(info.Consts, constness(v, s.Strict || s.Fn.Strict))
			info.Holes = append(info.Holes, v.Hole)
			info.Lex = append(info.Lex, v.Lexical() || v.Kind == ast.VarFunc && (s.Kind == ast.ScopeBlock || s.Kind == ast.ScopeSwitch) || v.Kind == ast.VarCatch && !s.SimpleCatch())
		}
	}
	return info
}

// enterVars gives the variables of s their places and makes its Env.
// Variables that already have a register keep it if params is set.
func (c *compiler) enterVars(s *ast.Scope, params bool) {
	if s.NeedsEnv() {
		c.ba.Scopes = append(c.ba.Scopes, scopeInfo(s))
		c.ba.NeedsEnv = true
		c.emit(OpPushEnv, int32(len(c.ba.Scopes)-1), 0, 0)
	}
	hole := false
	for _, v := range s.Vars {
		if v.Captured || (params && v.Kind == ast.VarParam) {
			continue
		}
		v.Index = int(c.tmp())
		if v.Hole {
			if !hole {
				c.emit(OpLdaHole, 0, 0, 0)
				hole = true
			}
			c.emit(OpStar, int32(v.Index), 0, 0)
		} else if v.Kind == ast.VarVar {
			// A reused register still holds an earlier value.
			c.emit(OpLdaUndefined, 0, 0, 0)
			c.emit(OpStar, int32(v.Index), 0, 0)
		}
	}
}

// enter starts a block scope; body gives the functions to hoist in it.
func (c *compiler) enter(s *ast.Scope, body []ast.Stmt) {
	if s == nil {
		return
	}
	c.scope = s
	if s.Kind == ast.ScopeScript {
		return
	}
	c.enterVars(s, false)
	if s.NeedsEnv() {
		c.push(&ctl{kind: ctlEnv})
	}
	c.hoistBlock(body)
}

// hoistBlock makes the functions declared in body.
func (c *compiler) hoistBlock(body []ast.Stmt) {
	for _, st := range body {
		for {
			l, ok := st.(*ast.LabeledStmt)
			if !ok {
				break
			}
			st = l.Body
		}
		if f, ok := st.(*ast.FuncDecl); ok {
			c.closure(f.Fn, "")
			c.initVar(f.Id.Var)
		}
	}
}

func (c *compiler) leave(s *ast.Scope) {
	if s == nil {
		return
	}
	c.scope = s.Parent
	if s.NeedsEnv() {
		c.pop()
		c.emit(OpPopEnv, 0, 0, 0)
	}
}

func (c *compiler) push(x *ctl) *ctl {
	c.ctls = append(c.ctls, x)
	return x
}

func (c *compiler) pop() { c.ctls = c.ctls[:len(c.ctls)-1] }

func (c *compiler) depth(v *ast.Var) int32 {
	d := int32(0)
	for s := c.scope; s != v.Scope; s = s.Parent {
		if s.NeedsEnv() {
			d++
		}
	}
	return d
}

func (c *compiler) loadVar(v *ast.Var) {
	if v.Captured {
		c.emit(OpLdaContext, c.depth(v), int32(v.Index), 0)
	} else {
		c.ldar(int32(v.Index))
	}
}

// initVar stores acc in v without any check.
func (c *compiler) initVar(v *ast.Var) {
	if c.dbg != nil && v.Lexical() {
		if c.dbg.born == nil {
			c.dbg.born = map[*ast.Var]int{}
		}
		if _, ok := c.dbg.born[v]; !ok {
			c.dbg.born[v] = len(c.ba.Code)
		}
	}
	if v.Captured {
		c.emit(OpStaContext, c.depth(v), int32(v.Index), 0)
	} else {
		c.emit(OpStar, int32(v.Index), 0, 0)
		c.dbg.keep(len(c.ba.Code) - 1)
	}
}

func (c *compiler) load(id *ast.Ident) { c.loadIdent(id, 0) }

func (c *compiler) loadIdent(id *ast.Ident, typeof int32) {
	switch {
	case id.Dynamic:
		c.emit(OpLdaLookup, c.name(id.Name), typeof, 0)
		c.at(id.Pos, id.Pos+len(id.Name))
	case id.Var == nil:
		if id.Name == "undefined" {
			c.emit(OpLdaUndefined, 0, 0, 0)
			return
		}
		if c.dbg != nil && c.ofScript(id.Name) {
			c.dbg.inContext(len(c.ba.Code))
		}
		c.emitFB(OpLdaGlobal, c.name(id.Name), typeof, 0, &c.ba.NumPropFB)
		c.at(id.Pos, id.Pos+len(id.Name))
	case id.Var.Captured:
		n := int32(0)
		if id.Check {
			n = c.name(id.Name) + 1
		}
		c.emit(OpLdaContext, c.depth(id.Var), int32(id.Var.Index), n)
		if id.Check {
			c.at(id.Pos, id.Pos+len(id.Name))
		}
	default:
		p := c.pend
		c.ldar(int32(id.Var.Index))
		c.loads(id, len(c.ba.Code)-1)
		if id.Check {
			c.pend = p
			c.emit(OpThrowIfHole, c.name(id.Name), 0, 0)
			c.at(id.Pos, id.Pos+len(id.Name))
		}
	}
}

func b32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// store assigns acc to id and leaves acc as it is.
func (c *compiler) store(id *ast.Ident) {
	v := id.Var
	switch {
	case id.Dynamic:
		c.emit(OpStaLookup, c.name(id.Name), b32(c.strict()), 0)
		c.at(id.Pos, id.Pos+len(id.Name))
		c.stored()
	case v == nil:
		c.emitFB(OpStaGlobal, c.name(id.Name), b32(c.strict()), 0, &c.ba.NumPropFB)
		c.at(id.Pos, id.Pos+len(id.Name))
		c.stored()
	case v.Kind == ast.VarFnName:
		if c.strict() {
			c.emit(OpThrowConst, 0, 0, 0)
			c.stored()
		}
	case v.Kind == ast.VarConst, v.Kind == ast.VarUsing, v.Kind == ast.VarAwaitUsing:
		if id.Check && !v.Import && !v.Exported {
			c.load(id)
			c.stored()
		}
		using := int32(0)
		if v.Kind == ast.VarUsing {
			using = 1
		} else if v.Kind == ast.VarAwaitUsing {
			using = 2
		}
		c.emit(OpThrowConst, using, 0, 0)
		c.at(id.Pos, id.Pos+len(id.Name))
		c.stored()
	case v.Captured:
		n := int32(0)
		if id.Check {
			n = c.name(id.Name) + 1
		}
		c.emit(OpStaContext, c.depth(v), int32(v.Index), n)
		if id.Check {
			c.at(id.Pos, id.Pos+len(id.Name))
			c.stored()
		}
	default:
		if id.Check {
			t := c.star()
			c.load(id)
			c.stored()
			c.ldar(t)
			c.nreg--
		}
		c.emit(OpStar, int32(v.Index), 0, 0)
		c.dbg.keep(len(c.ba.Code) - 1)
	}
}

// define initializes a let, const or class binding with acc.
func (c *compiler) define(id *ast.Ident) {
	if id.Var == nil {
		c.emit(OpInitGlobal, c.name(id.Name), 0, 0)
		return
	}
	c.initVar(id.Var)
}

func (c *compiler) strict() bool { return c.fn.Strict || c.scope.Strict }

// --- Statements ---

func (c *compiler) stmts(l []ast.Stmt) {
	if len(l) > 0 {
		c.ends(l[len(l)-1])
	}
	for i, s := range l {
		if c.dbg != nil && i+1 < len(l) {
			c.followed(s, l[i+1])
		}
		c.stmt(s)
	}
}

func (c *compiler) block(b *ast.BlockStmt) {
	n, p := c.nreg, c.parts(b)
	c.enter(b.Scope, b.Body)
	c.disposing(b.Scope, func() { c.stmts(b.Body) })
	c.leave(b.Scope)
	c.count(p.next)
	c.nreg = n
}

// empty resets the completion value, for statements that produce their own.
func (c *compiler) empty() {
	if c.completion >= 0 {
		c.emit(OpLdaUndefined, 0, 0, 0)
		c.emit(OpStar, c.completion, 0, 0)
	}
}

func (c *compiler) stmt(s ast.Stmt) {
	n := c.nreg
	labels := c.labels
	c.labels = nil
	p := c.parts(s)
	switch s := s.(type) {
	case nil:
	case *ast.BlockStmt:
		if labels != nil {
			c.labeled(labels, s)
		} else {
			c.block(s)
		}
	case *ast.ExprStmt:
		idle := constant(s.Expr)
		if !idle {
			c.begin(s.Pos)
		} else if c.pend = 0; c.dbg != nil && c.dbg.used[s] {
			c.stops(s.Pos)
			idle = false
		}
		if c.completion >= 0 {
			c.expr(s.Expr)
			c.emit(OpStar, c.completion, 0, 0)
		} else {
			e := s.Expr
			for u, ok := e.(*ast.UnaryExpr); ok && u.Op == ast.TokNot && !idle; u, ok = e.(*ast.UnaryExpr) {
				e = u.Arg
			}
			c.effect(e)
		}
		if idle { // no code: what comes next has its place, unless that begins a statement
			c.begin(s.Pos)
		}
	case *ast.VarDeclList:
		for _, d := range s.Decls {
			if d.Init == nil {
				if s.Kind == ast.TokVar {
					continue
				}
				c.begin(targetPos(d.Target))
				c.emit(OpLdaUndefined, 0, 0, 0)
			} else {
				c.begin(d.Pos)
				c.named(d.Init, targetName(d.Target))
				if _, ok := d.Target.(*ast.Ident); !ok {
					c.patSrc = c.patternSource(d.Target, d.Init, d.Pos, d.End)
				}
			}
			c.addDisposable(s.Using)
			c.assignTo(d.Target, s.Kind != ast.TokVar)
			c.nreg = n
		}
	case *ast.FuncDecl:
		if s.VarId != nil {
			c.stops(s.Fn.End)
			c.load(&ast.Ident{Name: s.Name, Var: s.Id.Var})
			if len(c.ba.AnnexB) > 0 {
				c.emit(OpStaAnnexB, c.name(s.Name), 0, 0)
			} else {
				c.store(s.VarId)
			}
		}
	case *ast.ClassDecl:
		c.class(s.Class, s.Class.Name)
		c.define(s.Id)
	case *ast.ReturnStmt:
		if s.Arg != nil {
			if s.Implied {
				c.beginExpr(s.Arg, s.Pos)
			} else {
				c.begin(s.Pos)
			}
			c.expr(s.Arg)
			if c.fn.Async && c.fn.Generator {
				c.emit(OpAwait, 0, 0, 0)
			}
		} else {
			c.begin(s.Pos)
			c.emit(OpLdaUndefined, 0, 0, 0)
		}
		if c.dbg != nil && !s.Implied {
			c.dbg.ret = s.End
		}
		c.ret()
		if c.dbg != nil {
			c.dbg.ret = -1
		}
	case *ast.DebuggerStmt:
		c.begin(s.Pos)
		c.emit(OpDebugger, 0, 0, 0)
		c.ba.Debugger, c.ba.NoInline = true, true
	case *ast.IfStmt:
		c.empty()
		if !constant(s.Cond) {
			c.begin(s.Pos)
		}
		c.expr(s.Cond)
		c.nreg = n
		j := c.jump(OpJumpIfFalse)
		c.count(p.then)
		c.branch(labels, s.Then)
		if s.Else != nil {
			e := c.jump(OpJump)
			c.patch(j)
			c.count(p.els)
			c.branch(labels, s.Else)
			j = e
		}
		c.patch(j)
	case *ast.WhileStmt:
		c.empty()
		l := c.push(&ctl{loop: true, plain: true, labels: labels})
		start := c.pc()
		if !constant(s.Cond) {
			c.beginExpr(s.Cond, s.Pos)
		}
		c.expr(s.Cond)
		c.nreg = n
		j := c.jump(OpJumpIfFalse)
		c.count(p.then)
		c.stmt(s.Body)
		c.patchAll(l.conts)
		c.emit(OpJumpLoop, start, 0, 0)
		c.patch(j)
		c.pop()
		c.patchAll(l.breaks)
	case *ast.DoWhileStmt:
		c.empty()
		l := c.push(&ctl{loop: true, plain: true, labels: labels})
		start := c.pc()
		c.count(p.then)
		c.stmt(s.Body)
		c.patchAll(l.conts)
		if !constant(s.Cond) {
			c.beginExpr(s.Cond, s.Pos)
		}
		c.expr(s.Cond)
		c.nreg = n
		j := c.jump(OpJumpIfFalse)
		c.emit(OpJumpLoop, start, 0, 0)
		c.patch(j)
		c.pop()
		c.patchAll(l.breaks)
	case *ast.ForStmt:
		c.forStmt(s, labels, p)
	case *ast.ForInOfStmt:
		c.forInOf(s, labels, p)
	case *ast.LabeledStmt:
		c.labels = append(labels, s.Label)
		switch s.Body.(type) {
		case *ast.WhileStmt, *ast.DoWhileStmt, *ast.ForStmt, *ast.ForInOfStmt, *ast.LabeledStmt, *ast.BlockStmt, *ast.SwitchStmt, *ast.IfStmt:
			c.stmt(s.Body)
		default:
			l := c.labels
			c.labels = nil
			c.labeled(l, s.Body)
		}
	case *ast.BreakStmt:
		c.stops(s.Pos)
		for i := len(c.ctls) - 1; i >= 0; i-- {
			if x := c.ctls[i]; x.kind == ctlLabel && (s.Label == "" && x.plain || s.Label != "" && has(x.labels, s.Label)) {
				c.exit(exitBreak, x)
				break
			}
		}
	case *ast.ContinueStmt:
		c.stops(s.Pos)
		for i := len(c.ctls) - 1; i >= 0; i-- {
			if x := c.ctls[i]; x.loop && (s.Label == "" || has(x.labels, s.Label)) {
				c.exit(exitContinue, x)
				break
			}
		}
	case *ast.SwitchStmt:
		c.switchStmt(s, labels)
	case *ast.TryStmt:
		c.tryStmt(s)
	case *ast.ThrowStmt:
		c.begin(s.Pos)
		c.expr(s.Arg)
		c.emit(OpThrow, 0, 0, 0)
		c.at(s.Pos, s.Pos)
	case *ast.WithStmt:
		c.empty()
		c.begin(s.Pos)
		c.expr(s.Object)
		c.emit(OpPushWith, 0, 0, 0)
		c.ba.NeedsEnv = true
		c.scope = s.Scope
		c.push(&ctl{kind: ctlEnv})
		c.stmt(s.Body)
		c.leave(s.Scope)
	case *ast.FieldDef:
		c.fieldDef(s)
	case *ast.StaticBlock:
		c.closure(s.Fn, "")
		b := c.ba.SubFuncs[len(c.ba.SubFuncs)-1]
		b.Part, b.Name = true, "<static_initializer>"
		c.emit(OpStaticBlock, 0, 0, 0)
	}
	c.count(p.next)
	c.nreg = n
}

// branch compiles a branch of an if statement, whose labels are at its end.
func (c *compiler) branch(labels []string, s ast.Stmt) {
	if len(labels) == 0 {
		c.stmt(s)
	} else if _, ok := s.(*ast.BlockStmt); ok {
		c.labels = labels
		c.stmt(s)
	} else {
		c.labeled(labels, s)
	}
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (c *compiler) labeled(labels []string, s ast.Stmt) {
	l := c.push(&ctl{labels: labels})
	c.stmt(s)
	c.pop()
	c.patchAll(l.breaks)
}

// finallyIn reports whether a finally block is outside ctls[i]; it runs in the
// environment of its try statement.
func (c *compiler) finallyIn(i int) bool {
	for _, x := range c.ctls[:i] {
		if x.kind == ctlFinally {
			return true
		}
	}
	return false
}

// exit leaves everything up to target, running finally blocks and closing
// iterators on the way. For a return, acc is the value.
func (c *compiler) exit(kind exitKind, target *ctl) {
	val := int32(-1)
	save := func() {
		if kind == exitReturn && val < 0 {
			val = c.star()
		}
	}
	for i := len(c.ctls) - 1; i >= 0 && c.ctls[i] != target; i-- {
		switch x := c.ctls[i]; x.kind {
		case ctlEnv:
			if kind != exitReturn || c.finallyIn(i) {
				c.emit(OpPopEnv, 0, 0, 0)
			}
		case ctlTry:
			c.emit(OpLeaveTry, 0, 0, 0)
		case ctlIter:
			c.emit(OpLeaveTry, 0, 0, 0)
			if kind != exitContinue || x.owner != target {
				save()
				c.iterClose(x.iter, x.async)
			}
		case ctlFinally:
			save()
			c.emit(OpLeaveTry, 0, 0, 0)
			if val >= 0 {
				c.emit(OpMov, val, x.val, 0)
			}
			id := -1
			for k, e := range x.exits {
				if e == (exit{kind, target}) {
					id = k
				}
			}
			if id < 0 {
				id = len(x.exits)
				x.exits = append(x.exits, exit{kind, target})
			}
			c.emit(OpLdaSmi, int32(id), 0, 0)
			c.emit(OpStar, x.token, 0, 0)
			x.entries = append(x.entries, c.jump(OpJump))
			if x.final != nil {
				pc := x.entries[len(x.entries)-1]
				x.final.from[-1-id] = append(x.final.from[-1-id], pc)
				if kind == exitReturn {
					x.final.leaves(pc, c.dbg.ret)
				}
			}
			return
		}
	}
	switch kind {
	case exitBreak:
		target.breaks = append(target.breaks, c.jump(OpJump))
	case exitContinue:
		target.conts = append(target.conts, c.jump(OpJump))
	default:
		if val >= 0 {
			c.ldar(val)
		}
		if c.fn.Kind == ast.FuncDerivedCtor {
			if d := c.dbg; d != nil && d.ret != -1 && d.ret != nowhere {
				d.statement(len(c.ba.Code), d.ret)
				defer func(at int) { d.ret = at }(d.ret)
				d.ret = -1
			}
			val = c.star()
			if c.fn.This != nil {
				c.loadVar(c.fn.This)
			} else {
				c.emit(OpLdaHole, 0, 0, 0)
			}
			c.emit(OpDerivedReturn, val, 0, 0)
		}
		c.returns()
		c.emit(OpReturn, 0, 0, 0)
	}
}

// returns says that a return comes next: a statement of its own for the debugger.
func (c *compiler) returns() {
	if d := c.dbg; d != nil {
		at := d.ret
		if at == nowhere {
			return
		}
		if at == -1 {
			at = d.end()
		}
		d.statement(len(c.ba.Code), at)
	}
}

func (c *compiler) ret() { c.exit(exitReturn, nil) }

// iterClose closes the iterator of a loop or pattern that ends early.
func (c *compiler) iterClose(iter int32, async bool) {
	if !async {
		c.emit(OpIterClose, iter, 0, 0)
		return
	}
	j := c.emit(OpIterReturn, iter, -1, 0)
	c.emit(OpAwait, 0, 0, 0)
	c.emit(OpCheckIterResult, 0, 0, 0)
	c.patch(j)
}

// iterThrow is the handler that closes an iterator and throws acc again.
func (c *compiler) iterThrow(iter int32, async bool) {
	e := c.star()
	if async {
		h := c.jump(OpEnterTry)
		j := c.emit(OpIterReturn, iter, -1, 0)
		c.emit(OpAwait, 0, 0, 0)
		c.patch(j)
		c.emit(OpLeaveTry, 0, 0, 0)
		c.patch(h)
	} else {
		c.emit(OpIterCloseQuiet, iter, 0, 0)
	}
	c.ldar(e)
	c.emit(OpThrow, 1, 0, 0)
	c.nreg--
}

func (c *compiler) forStmt(s *ast.ForStmt, labels []string, p parts) {
	c.empty()
	n := c.nreg
	c.enter(s.Scope, nil)
	c.disposing(s.Scope, func() { c.forLoop(s, labels, p) })
	c.leave(s.Scope)
	c.nreg = n
}

func (c *compiler) forLoop(s *ast.ForStmt, labels []string, p parts) {
	if e, ok := s.Init.(*ast.ExprStmt); ok {
		c.begin(e.Pos)
		c.effect(e.Expr)
	} else {
		c.stmt(s.Init)
	}
	if c.dbg != nil && s.Scope != nil {
		if c.dbg.loops == nil {
			c.dbg.loops = map[*ast.Scope]int{}
		}
		c.dbg.loops[s.Scope] = len(c.ba.Code)
	}
	fresh := s.Scope != nil && s.Scope.NeedsEnv()
	if fresh {
		c.emit(OpCopyEnv, 0, 0, 0)
	}
	l := c.push(&ctl{loop: true, plain: true, labels: labels})
	m := c.nreg
	start := c.pc()
	j := -1
	if s.Cond != nil {
		if !constant(s.Cond) {
			c.beginExpr(s.Cond, s.CondPos)
		}
		c.expr(s.Cond)
		c.nreg = m
		j = c.jump(OpJumpIfFalse)
	}
	c.count(p.then)
	c.stmt(s.Body)
	c.patchAll(l.conts)
	c.count(p.each)
	if fresh {
		c.emit(OpCopyEnv, 0, 0, 0)
	}
	if s.Post != nil {
		c.beginExpr(s.Post, s.PostPos)
		c.effect(s.Post)
		c.nreg = m
	}
	c.emit(OpJumpLoop, start, 0, 0)
	if p.each > 0 && len(l.breaks) > 0 {
		c.patchAll(l.breaks)
		l.breaks = nil
		c.count(p.each)
	}
	if j >= 0 {
		c.patch(j)
	}
	c.pop()
	c.patchAll(l.breaks)
}

func (c *compiler) forInOf(s *ast.ForInOfStmt, labels []string, p parts) {
	c.empty()
	n := c.nreg
	if s.VarInit != nil {
		c.named(s.VarInit, targetName(s.Target))
		c.assignTo(s.Target, false)
	}
	c.enter(s.HeadScope, nil)
	c.beginExpr(s.Iter, s.Pos)
	c.expr(s.Iter)
	c.leave(s.HeadScope)
	c.nreg = n
	l := &ctl{loop: true, plain: true, labels: labels}
	var iter int32
	var start int32
	var done int
	if s.IsOf {
		iter = c.regs(3)
		op := OpGetIterator
		if s.IsAwait {
			op = OpGetAsyncIterator
		}
		src := spanOf(s.Iter, s.Pos, s.End)
		c.emit(op, iter, 0, src.kind)
		c.atSpan(src)
		c.push(l)
		start = c.pc()
		if s.IsAwait {
			c.emit(OpIterCall, iter, 0, 0)
			c.emit(OpAwait, 0, 0, 0)
			done = c.emit(OpIterUnwrap, iter, -1, 0)
		} else {
			done = c.emit(OpForOfStep, iter, -1, 0)
		}
		c.at(s.Pos, s.End)
		if s.Kind != 0 {
			c.point(s.Last)
		} else if at := c.exprPos(s.Target, -1); at >= 0 {
			c.point(at)
		}
		c.push(&ctl{kind: ctlIter, iter: iter, async: s.IsAwait, owner: l})
	} else {
		iter = c.tmp()
		c.emit(OpForInPrepare, iter, 0, 0)
		c.push(l)
		start = c.pc()
		done = c.emit(OpForInNext, iter, -1, 0)
	}
	h := -1
	if s.IsOf {
		h = c.jump(OpEnterTry)
	}
	if c.dbg != nil {
		if s.Kind != 0 {
			c.stops(s.Last)
		} else if at := c.exprPos(s.Target, -1); at >= 0 {
			c.stops(at)
		}
	}
	m := c.nreg
	if s.Scope != nil {
		// Entering the scope overwrites acc when there are holes to set.
		v := c.star()
		c.enter(s.Scope, nil)
		c.ldar(v)
	}
	if s.Using != 0 {
		v := c.star()
		c.disposing(s.Scope, func() {
			c.ldar(v)
			c.addDisposable(s.Using)
			c.patFrom, c.patAt = fromFor, s.Last
			c.assignTo(s.Target, true)
			c.count(p.then)
			c.stmt(s.Body)
		})
	} else {
		if s.Kind != 0 {
			c.patFrom, c.patAt = fromFor, s.Last
		}
		c.assignTo(s.Target, s.Scope != nil)
		c.count(p.then)
		c.stmt(s.Body)
	}
	c.leave(s.Scope)
	c.nreg = m
	if s.IsOf {
		c.emit(OpLeaveTry, 0, 0, 0)
		c.pop()
	}
	c.patchAll(l.conts)
	c.emit(OpJumpLoop, start, 0, 0)
	if s.IsOf {
		c.patch(h)
		c.iterThrow(iter, s.IsAwait)
	}
	c.patch(done)
	c.pop()
	c.patchAll(l.breaks)
	c.nreg = n
}

func (c *compiler) switchStmt(s *ast.SwitchStmt, labels []string) {
	c.empty()
	c.begin(s.Pos)
	c.expr(s.Discriminant)
	d := c.star()
	c.enter(s.Scope, nil)
	for _, k := range s.Cases {
		c.hoistBlock(k.Body)
	}
	l := c.push(&ctl{plain: true, labels: labels})
	jumps := make([]int, len(s.Cases))
	def := -1
	for i, k := range s.Cases {
		if k.Test == nil {
			def = i
			continue
		}
		n := c.nreg
		c.expr(k.Test)
		c.nreg = n
		c.emitFB(OpTestEqualStrict, d, 0, 0, &c.ba.NumCompareFB)
		jumps[i] = c.jump(OpJumpIfTrue)
	}
	out := c.jump(OpJump)
	for i, k := range s.Cases {
		if i == def {
			c.patch(out)
		} else {
			c.patch(jumps[i])
		}
		c.count(c.parts(ast.CaseOf{S: s, I: i}).then)
		c.stmts(k.Body)
	}
	if def < 0 {
		c.patch(out)
	}
	c.pop()
	c.patchAll(l.breaks)
	c.leave(s.Scope)
}

const (
	tokNormal = -1
	tokThrow  = -2
)

// disposing runs body, the contents of s, and then disposes of what the using
// declarations in it have added, however it ends.
func (c *compiler) disposing(s *ast.Scope, body func()) {
	if s == nil || !s.Using {
		body()
		return
	}
	n, up := c.nreg, c.disposer
	st := c.tmp()
	c.emit(OpNewDisposer, st, 0, 0)
	c.disposer = st
	c.tryFinally(body, func(token, val int32) {
		c.emit(OpDispose, st, token, val)
		start := c.pc()
		done := c.emit(OpDisposeStep, st, -1, 0)
		if c.fn.Async {
			h := c.jump(OpEnterTry)
			c.emit(OpAwait, 0, 0, 0)
			c.emit(OpLeaveTry, 0, 0, 0)
			c.emit(OpJump, start, 0, 0)
			c.patch(h)
			c.emit(OpDispose, st, -1, 0)
			c.emit(OpJump, start, 0, 0)
		}
		c.patch(done)
	})
	c.disposer = up
	c.nreg = n
}

// addDisposable adds acc, the value of a using declaration.
func (c *compiler) addDisposable(kind int) {
	if kind != 0 {
		c.emit(OpAddDisposable, c.disposer, int32(kind-1), 0)
	}
}

func (c *compiler) tryStmt(s *ast.TryStmt) {
	c.empty()
	c.ends(s.Try)
	if s.Finally == nil {
		c.tryCatch(s)
		return
	}
	p := c.parts(ast.FinallyOf{S: s})
	c.tryFinally(func() { c.tryCatch(s) }, func(_, _ int32) {
		c.count(p.then)
		saved := int32(-1)
		if c.completion >= 0 {
			saved = c.tmp()
			c.emit(OpMov, c.completion, saved, 0)
			c.empty() // for a break or continue out of the finally block
		}
		c.block(s.Finally)
		if saved >= 0 {
			c.emit(OpMov, saved, c.completion, 0)
		}
	})
	c.count(p.next)
}

func (c *compiler) tryCatch(s *ast.TryStmt) {
	if s.HasCatch {
		p := c.parts(ast.CatchOf{S: s})
		h2 := c.jump(OpEnterTry)
		c.push(&ctl{kind: ctlTry})
		c.block(s.Try)
		c.pop()
		c.emit(OpLeaveTry, 0, 0, 0)
		e := c.jump(OpJump)
		c.patch(h2)
		if c.dbg != nil {
			if c.dbg.catches == nil {
				c.dbg.catches = map[int]bool{}
			}
			c.dbg.catches[len(c.ba.Code)] = true
		}
		c.count(p.then)
		n := c.nreg
		if s.Param != nil {
			x := c.star()
			c.enter(s.CatchScope, nil)
			c.empty()
			c.ldar(x)
			c.patFrom, c.patAt = fromCatch, max(c.lastPlace(), 0)
			c.assignTo(s.Param, true)
		} else {
			c.empty()
		}
		c.block(s.Catch)
		if s.Param != nil {
			c.leave(s.CatchScope)
		}
		c.nreg = n
		c.patch(e)
		c.count(p.next)
	} else {
		c.block(s.Try)
	}
}

// tryFinally compiles body and then finally, which gets the registers that say
// how body ended (tokThrow for an exception) and with what value.
func (c *compiler) tryFinally(body func(), finally func(token, val int32)) {
	fin := c.push(&ctl{kind: ctlFinally, token: c.tmp(), val: c.tmp()})
	if c.dbg != nil {
		fin.final, fin.index = &final{from: map[int][]int{}}, len(c.dbg.finals)
		c.dbg.finals = append(c.dbg.finals, fin.final)
	}
	h1 := c.jump(OpEnterTry)
	body()
	c.pop()
	c.emit(OpLeaveTry, 0, 0, 0)
	c.emit(OpLdaSmi, tokNormal, 0, 0)
	c.emit(OpStar, fin.token, 0, 0)
	j := c.jump(OpJump)
	c.patch(h1)
	h1handler := len(c.ba.Code)
	c.emit(OpStar, fin.val, 0, 0)
	c.emit(OpLdaSmi, tokThrow, 0, 0)
	c.emit(OpStar, fin.token, 0, 0)
	c.patch(j)
	c.patchAll(fin.entries)
	finally(fin.token, fin.val)
	var to []int
	for i := range fin.exits {
		to = append(to, c.emit(OpJumpIfToken, -1, int32(i), fin.token))
	}
	th := c.emit(OpJumpIfToken, -1, tokThrow, fin.token)
	end := c.jump(OpJump)
	if f := fin.final; f != nil {
		for i, pc := range to {
			f.from[pc] = f.from[-1-i]
			delete(f.from, -1-i)
		}
		f.from[th], f.from[end] = []int{h1handler}, []int{j}
	}
	c.patch(th)
	c.ldar(fin.val)
	c.emit(OpThrow, 1, 0, 0)
	for i, e := range fin.exits {
		c.patch(to[i])
		c.ldar(fin.val)
		n := c.nreg
		if c.dbg != nil && e.kind == exitReturn {
			c.dbg.ret = -2 - fin.index
		}
		c.exit(e.kind, e.target)
		if c.dbg != nil {
			c.dbg.ret = -1
		}
		c.nreg = n
	}
	c.patch(end)
}

// --- Assignment targets ---

func targetName(t ast.Expr) string {
	if id, ok := t.(*ast.Ident); ok {
		if id.Name == "*default*" {
			return "default"
		}
		return id.Name
	}
	return ""
}

// ref is an assignment target whose parts have been evaluated.
type ref struct {
	t           ast.Expr
	obj, key    int32
	home, this  int32
	private, sp bool
	result      bool // what storing gives counts
	last        int  // the place before a private name was loaded
}

func (c *compiler) ref(t ast.Expr, later ...ast.Expr) ref {
	r := ref{t: t}
	m, ok := t.(*ast.MemberExpr)
	if !ok {
		if _, ok := t.(*ast.CallExpr); ok {
			c.assignTo(t, false)
		}
		return r
	}
	if s, ok := m.Object.(*ast.SuperExpr); ok {
		r.sp = true
		c.load(s.This)
		r.this = c.star()
		c.load(s.Home)
		r.home = c.star()
		if m.Index != nil {
			c.expr(m.Index)
		} else {
			c.str(m.Property)
		}
		r.key = c.star()
		return r
	}
	if m.Index != nil {
		later = append(later, m.Index)
	}
	r.obj = c.operand(m.Object, later...)
	if m.Private != nil {
		r.private, r.last = true, c.lastPlace()
		c.load(m.Private)
		r.key = c.star()
	} else if m.Index != nil {
		r.key = c.operand(m.Index, later[:len(later)-1]...)
	}
	return r
}

// get loads the current value of r.
func (c *compiler) get(r ref) {
	m, ok := r.t.(*ast.MemberExpr)
	last := c.lastPlace()
	if r.private {
		last = r.last
	}
	switch {
	case !ok:
		if id, ok := r.t.(*ast.Ident); ok {
			c.loadHere(id)
		} else {
			c.expr(r.t)
		}
	case r.sp:
		c.ldar(r.key)
		c.emit(OpGetSuper, r.home, r.this, 0)
	case r.private:
		c.emit(OpGetPrivate, r.obj, r.key, 0)
	case m.Index != nil:
		c.ldar(r.key)
		c.emit(OpGetKeyedProperty, r.obj, 0, 0)
	default:
		c.emitFB(OpGetNamedProperty, r.obj, c.name(m.Property), 0, &c.ba.NumPropFB)
	}
	switch {
	case ok && r.private && m.Private.Var != nil && m.Private.Var.Method:
		c.at(m.NamePos, m.End)
	case ok && r.private && !c.loose(m.Private):
		c.at(m.Private.Pos, m.End)
	case ok:
		c.at(m.NamePos, m.End)
		c.placeless(last)
	}
}

// put assigns acc to r and leaves acc unchanged.
func (c *compiler) put(r ref) {
	m, ok := r.t.(*ast.MemberExpr)
	switch {
	case !ok:
		if id, ok := r.t.(*ast.Ident); ok {
			c.store(id)
			return
		}
		c.assignTo(r.t, false)
		return
	case r.sp:
		c.emit(OpSetSuper, r.home, r.this, r.key)
	case r.private:
		c.emit(OpSetPrivate, r.obj, r.key, b32(r.result))
	case m.Index != nil:
		c.emit(OpSetKeyedProperty, r.obj, r.key, b32(c.strict()))
	default:
		c.emitFB(OpSetNamedProperty, r.obj, c.name(m.Property), b32(c.strict()), &c.ba.NumPropFB)
	}
	c.at(m.NamePos, m.End)
	if r.private && m.Private != nil && m.Private.Var != nil && m.Private.Var.Method {
		return // V8 reports these at the name
	}
	c.stored()
}

// deflt replaces acc by the default value d if it is undefined.
func (c *compiler) deflt(d ast.Expr, name string) {
	j := c.jump(OpJumpIfUndefined)
	e := c.jump(OpJump)
	c.patch(j)
	n := c.nreg
	c.named(d, name)
	c.nreg = n
	c.patch(e)
}

// patternPos is where the value of p is loaded for.
func patternPos(p ast.ObjectPatternProp) int {
	v := p.Value
	if a, ok := v.(*ast.AssignPattern); ok {
		v = a.Left
	}
	if at := targetPos(v); at >= 0 {
		return at
	}
	return p.Key.Pos
}

// targetPos is where the target v of an assignment begins, or -1.
func targetPos(v ast.Expr) int {
	switch v := v.(type) {
	case *ast.Ident:
		return v.Pos
	case *ast.MemberExpr:
		return v.Pos
	case *ast.ObjectPattern:
		return v.Pos
	case *ast.ArrayPattern:
		return v.Pos
	}
	return -1
}

// assignTo stores acc in a binding or assignment target. init says that the
// names are being initialized.
func (c *compiler) assignTo(t ast.Expr, init bool, target ...ref) {
	src, from, at := c.patSrc, c.patFrom, c.patAt
	c.patSrc, c.patFrom, c.patAt = span{}, fromNested, 0
	n := c.nreg
	switch t := t.(type) {
	case *ast.Ident:
		if init {
			c.define(t)
		} else {
			c.store(t)
		}
		return
	case *ast.AssignPattern:
		c.deflt(t.Right, targetName(t.Left))
		c.patSrc, c.patFrom, c.patAt = src, from, at
		switch _, array := t.Left.(*ast.ArrayPattern); {
		case from == fromParam:
			c.patFrom = fromDefault
		case array:
			switch d := t.Right.(type) {
			case *ast.MemberExpr:
				c.patSrc = span{t.Pos, t.End, d.NamePos, iterText}
			case *ast.Ident:
				c.patSrc = span{t.Pos, t.End, t.Pos, iterText}
			}
		default:
			c.patSrc = span{t.Pos, t.End, t.Pos, iterText}
		}
		if len(target) > 0 { // evaluated before
			c.putOr(target[0], init)
		} else {
			c.assignTo(t.Left, init)
		}
	case *ast.MemberExpr:
		v := c.star()
		r := c.ref(t)
		c.ldar(v)
		c.put(r)
	case *ast.ArrayPattern:
		v := c.star()
		it := c.regs(3)
		if src.end == 0 {
			src = span{t.Pos, t.Pos + 1, t.Pos, iterUnnamed}
			if from != fromNested && at > 0 {
				src.at = at
			}
			if from == fromFor {
				src.kind = iterFor
			}
		}
		last := c.lastPlace()
		c.emit(OpGetIterator, it, 0, src.kind)
		c.atSpan(src)
		if last >= 0 { // V8 finds this place when it makes the error
			c.place, c.placePC = last+1, len(c.ba.Code)-1
		}
		h := c.jump(OpEnterTry)
		c.push(&ctl{kind: ctlIter, iter: it})
		m := c.nreg
		elem := func(e ast.Expr, op Opcode) {
			d, _ := e.(*ast.AssignPattern)
			if d != nil {
				e = d.Left
			}
			r := c.ref(e)
			c.emit(op, it, 0, 0)
			if at := targetPos(e); at >= 0 {
				c.point(at)
			}
			if d != nil {
				c.assignTo(d, init, r)
			} else {
				c.putOr(r, init)
			}
			c.nreg = m
		}
		for _, e := range t.Elements {
			if e == nil {
				c.emit(OpIterStep, it, 0, 1)
				continue
			}
			elem(e, OpIterStep)
		}
		if t.Rest != nil {
			elem(t.Rest, OpIterRest)
		}
		c.pop()
		c.emit(OpLeaveTry, 0, 0, 0)
		c.emit(OpIterClose, it, 0, 0)
		j := c.jump(OpJump)
		c.patch(h)
		c.iterThrow(it, false)
		c.patch(j)
		c.ldar(v)
	case *ast.ObjectPattern:
		name := int32(0)
		if len(t.Props) > 0 && t.Props[0].Key.Computed == nil {
			name = c.name(t.Props[0].Key.Name) + 1
		}
		how := int32(quoted)
		switch {
		case src.end > 0:
		case from == fromParam:
			how = described
		case from == fromDefault:
			how = defaulted
		case from == fromFor:
			how = namedFor
		case from == fromCatch:
			how = namedCatch
		case name > 0:
			how = readOnly
		}
		if name > 0 {
			v := t.Props[0].Value
			if d, ok := v.(*ast.AssignPattern); ok {
				v = d.Left
			}
			if _, ok := v.(*ast.MemberExpr); ok {
				how = readOnly
			}
		}
		// An array pattern right in this one is told as a part of it.
		part := span{src.start, src.end, 0, iterPart}
		if from == fromFor {
			part.kind = iterPartFor
		}
		told := src.end > 0 || from != fromNested
		if src.end == 0 {
			part.start, part.end = t.Pos, t.Pos
			src = span{t.Pos, t.Pos, t.Pos, 0}
		}
		if name > 0 {
			src.at = patternPos(t.Props[0])
		}
		c.emit(OpRequireObject, 0, name, how)
		c.at(src.start, src.end)
		if src.at != src.start {
			c.point(src.at)
		}
		v := c.star()
		keys := int32(-1)
		if t.Rest != nil {
			keys = c.regs(int32(len(t.Props)))
		}
		m := c.nreg
		for i, p := range t.Props {
			key := int32(-1)
			if p.Key.Computed != nil {
				c.expr(p.Key.Computed)
				c.emit(OpToKey, 0, 0, 0)
				key = c.star()
			} else if keys >= 0 {
				c.str(p.Key.Name)
			}
			if keys >= 0 {
				c.emit(OpStar, keys+int32(i), 0, 0)
			}
			e := p.Value
			d, _ := e.(*ast.AssignPattern)
			if d != nil {
				e = d.Left
			}
			r := c.ref(e)
			if key >= 0 {
				c.ldar(key)
				c.emit(OpGetKeyedProperty, v, 0, 0)
			} else {
				c.emitFB(OpGetNamedProperty, v, c.name(p.Key.Name), 0, &c.ba.NumPropFB)
			}
			c.at(p.Key.Pos, p.Key.Pos)
			if at := patternPos(p); at != p.Key.Pos {
				c.point(at)
			}
			if d != nil {
				c.assignTo(d, init, r)
			} else {
				if a, ok := e.(*ast.ArrayPattern); ok && told {
					part.at = a.Pos
					c.patSrc = part
				}
				c.putOr(r, init)
			}
			c.nreg = m
		}
		if t.Rest != nil {
			r := c.ref(t.Rest)
			c.ldar(v)
			c.emit(OpCopyDataPropsExcept, keys, int32(len(t.Props)), 0)
			if at := targetPos(t.Rest); at > 0 {
				c.point(at)
			}
			c.putOr(r, init)
		}
		c.ldar(v)
	default:
		if _, ok := t.(*ast.CallExpr); ok { // the call still happens
			c.expr(t)
		}
		c.emit(OpThrowMsg, 1, c.name("Invalid left-hand side in assignment"), 0)
	}
	c.nreg = n
}

func (c *compiler) putOr(r ref, init bool) {
	if m, ok := r.t.(*ast.MemberExpr); ok {
		c.patSrc = span{}
		c.put(r)
		if m.Private == nil || m.Private.Var == nil || !m.Private.Var.Method {
			c.placeless(c.exprPos(m.Object, m.Pos))
		}
	} else {
		c.assignTo(r.t, init)
	}
}

// CompileFunction describes the function that prog, made by
// ast.ParseFunction, consists of.
func CompileFunction(prog *ast.Program) *BytecodeArray {
	f := prog.Body[0].(*ast.ExprStmt).Expr.(*ast.FuncExpr).Fn
	return describe(f, "anonymous", &Source{Text: prog.Src, Name: sourceURL(prog.Src), FromEval: true}, ast.Options{})
}
