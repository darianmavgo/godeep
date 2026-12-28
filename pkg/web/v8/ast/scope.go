package ast

import (
	"math"
	"math/big"
	"slices"
	"strconv"

	"godeep/pkg/web/v8/value"
)

func numName(f float64) string { return value.NumberToString(f) }

func bigName(lit string) string {
	b, ok := new(big.Int).SetString(lit, 0)
	if !ok {
		return lit
	}
	return b.String()
}

// VarKind says how a variable was declared.
type VarKind uint8

const (
	VarVar VarKind = iota
	VarFunc
	VarParam
	VarCatch
	VarFnName   // a function expression's own name; assignment is ignored or, in strict mode, throws
	VarImplicit // .this, arguments and other hidden variables
	VarPrivate  // #name in a class
	VarLet      // from here on lexical: may be in its temporal dead zone
	VarConst
	VarUsing      // using: assignment names the using binding
	VarAwaitUsing // await using
	VarClass
)

// Var is one variable of a Scope.
type Var struct {
	Name     string
	Kind     VarKind
	Scope    *Scope
	Captured bool // lives in an Env, else in a register
	Index    int  // slot or register, assigned by the compiler
	Hole     bool // must start as uninitialized
	Param    bool // body var that starts with the parameter's value
	Method   bool // private method or accessor
	Import   bool // stands for a variable of another module
	Exported bool // by a module; V8 lets writing such a const fail before it checks for initialization
	initSeq  int
	pos      int32 // of a lexical declaration, for errors
	At       int32 // where a declaration names it, for tools
	twice    bool  // a plain function in a block, which sloppy code may declare again
	Used     bool  // something besides its declaration names it, for tools
	Shared   bool  // other functions use it, or other modules, for tools: Captured says so of all in a module
	exprs    bool  // parameter with an initializer or computed key near it, so it can be used too early
}

// Lexical reports whether the variable has a temporal dead zone.
func (v *Var) Lexical() bool { return v.Kind >= VarLet }

// ScopeKind says what made a Scope.
type ScopeKind uint8

const (
	ScopeBlock ScopeKind = iota
	ScopeFunc            // var scope: function, or the hidden outermost scope of a program
	ScopeSwitch
	ScopeCatch
	ScopeWith
	ScopeClass
	ScopeScript // top-level lexical declarations of a script
)

// Scope is a region of the source with its own variables.
type Scope struct {
	Parent *Scope
	Fn     *Func
	Kind   ScopeKind
	Vars   []*Var
	// HasEval: a direct eval inside sees every variable by name.
	HasEval bool
	// VarEval: a sloppy direct eval may add variables here.
	VarEval bool
	Strict  bool
	// Using: the scope has using declarations, disposed of on leaving it.
	Using bool

	m       map[string]*Var
	hoisted map[string]bool // vars declared inside, passing through to the function
	simple  bool            // catch scope with a plain identifier
	catch   bool            // the block of a catch clause
	env     int8            // cached NeedsEnv: 1 no, 2 yes

	From, To int32 // where it is, for tools
	Hidden   bool  // of the parser's own making, for tools
	Later    int32 // where it begins for what is after the declarations of a loop, or 0
}

// NeedsEnv reports whether entering the scope creates an Env.
func (s *Scope) NeedsEnv() bool {
	if s.env == 0 {
		s.env = 1
		if s.needsEnv() {
			s.env = 2
		}
	}
	return s.env == 2
}

func (s *Scope) needsEnv() bool {
	if s.Kind == ScopeScript {
		return false
	}
	if s.Kind == ScopeWith || s.VarEval {
		return true
	}
	for _, v := range s.Vars {
		if v.Captured {
			return true
		}
	}
	return false
}

// Lookup finds a variable declared directly in s.
func (s *Scope) Lookup(name string) *Var {
	if s.m != nil {
		return s.m[name]
	}
	for _, v := range s.Vars {
		if v.Name == name {
			return v
		}
	}
	return nil
}

func (s *Scope) add(v *Var) *Var {
	v.Scope = s
	s.Vars = append(s.Vars, v)
	if s.m != nil {
		s.m[v.Name] = v
	} else if len(s.Vars) > 12 {
		s.m = make(map[string]*Var, 32)
		for _, v := range s.Vars {
			s.m[v.Name] = v
		}
	}
	return v
}

type ref struct {
	id    *Ident
	scope *Scope
	seq   int
	decl  bool // the binding itself, not a use
	bare  bool // a var without a value
}

type resolver struct {
	p     *parser
	opt   Options
	prog  *Program
	s     *Scope
	fn    *Func
	refs  []ref
	seq   int
	local bool // top-level var declarations are locals (strict eval)
	evals []*Scope
	// Of a module: its imports are being declared, and its top-level functions,
	// which may not be declared twice.
	importing bool
	funcs     map[string]bool
	keys      int
}

func resolve(prog *Program, opt Options, p *parser) {
	r := &resolver{p: p, opt: opt, prog: prog}
	if p != nil {
		r.refs = make([]ref, 0, p.names+p.names/8)
	}
	r.local = opt.Eval && prog.Strict || prog.Module != nil
	top := &Scope{Kind: ScopeFunc, Strict: prog.Strict}
	fn := &Func{Strict: prog.Strict, Scope: top, Simple: true}
	top.Fn = fn
	prog.Fn = fn
	r.fn, r.s = fn, top
	if !opt.Eval {
		fn.This = top.add(&Var{Name: ".this", Kind: VarImplicit})
	}
	kind := ScopeScript
	if opt.Eval || prog.Module != nil {
		kind = ScopeBlock
	}
	prog.Scope = r.push(kind)
	if prog.Module != nil {
		r.p.checkDuplicates()
		r.importing = true
		r.declareImports(prog.Module)
		r.importing = false
	}
	r.declareAll(prog.Body, true)
	r.stmts(prog.Body)
	if prog.Module != nil {
		r.checkExports(prog.Module)
	} else if !opt.Eval {
		prog.LexVars = prog.Scope.Vars
	} else {
		for _, v := range prog.Scope.Vars { // V8 keeps those of an eval too
			v.Captured = v.Captured || v.Lexical()
		}
	}
	r.finish()
}

func (r *resolver) push(kind ScopeKind) *Scope {
	s := &Scope{Parent: r.s, Fn: r.fn, Kind: kind, Strict: r.fn.Strict}
	r.s = s
	return s
}

func (r *resolver) pushAt(kind ScopeKind, from, to int) *Scope {
	s := r.push(kind)
	s.From, s.To = int32(from), int32(to)
	return s
}

func (r *resolver) pop() { r.s = r.s.Parent }

func (r *resolver) dup(id *Ident) {
	if m := r.prog.Module; m != nil && r.s == r.prog.Scope {
		// Imports are declared first, wherever they are.
		at := -1
		for _, e := range m.Imports {
			if e.Local.Name == id.Name {
				at = max(at, e.start)
			}
		}
		if at >= 0 && !r.importing {
			at = max(at, id.Pos)
		}
		if at >= 0 {
			r.p.fail(at, "Identifier '%s' has already been declared", id.Name)
		}
	}
	// The later of the two is wrong, whichever of them is looked at first.
	at := id.Pos
	for s := r.s; s != nil && s.Fn == r.s.Fn; s = s.Parent {
		if v := s.Lookup(id.Name); v != nil {
			at = max(at, int(v.pos))
		}
	}
	r.p.fail(at, "Identifier '%s' has already been declared", id.Name)
}

// declVar declares a var-scoped name.
func (r *resolver) declVar(id *Ident, kind VarKind) {
	s := r.s
	for ; s.Kind != ScopeFunc; s = s.Parent {
		if v := s.Lookup(id.Name); v != nil && v.Scope.Kind != ScopeClass && !(s.Kind == ScopeCatch && s.simple) {
			if v.Lexical() || v.Kind == VarFunc || v.Kind == VarCatch {
				if s != r.prog.Scope && s.Fn.BodyScope != s {
					r.p.fail(id.Pos, "Identifier '%s' has already been declared", id.Name)
				}
				r.dup(id)
			}
		}
		if s.Kind == ScopeWith {
			continue
		}
		if s.hoisted == nil {
			s.hoisted = map[string]bool{}
		}
		s.hoisted[id.Name] = true
	}
	if s == r.prog.Fn.Scope && r.funcs[id.Name] {
		r.dup(id)
	}
	r.varIn(s, id, kind)
}

func (r *resolver) varIn(s *Scope, id *Ident, kind VarKind) {
	if s == r.prog.Fn.Scope && !r.local {
		for _, n := range r.prog.VarNames {
			if n == id.Name {
				return
			}
		}
		r.prog.VarNames = append(r.prog.VarNames, id.Name)
		return
	}
	if v := s.Lookup(id.Name); v != nil {
		if v.Lexical() {
			r.dup(id)
		}
		return
	}
	v := s.add(&Var{Name: id.Name, Kind: kind, At: int32(id.Pos)})
	if f := s.Fn; f.BodyScope == s && f.Scope.Lookup(id.Name) != nil && f.Scope.Lookup(id.Name).Kind != VarFunc {
		v.Param = true
	}
}

func (r *resolver) declLex(id *Ident, kind VarKind) *Var {
	s := r.s
	if v := s.Lookup(id.Name); v != nil {
		if !(kind == VarFunc && v.twice) && v.Kind != VarImplicit {
			r.dup(id)
		}
		if v.Kind != VarImplicit {
			return v
		}
	}
	if s.hoisted[id.Name] {
		r.dup(id)
	}
	if s.catch && s.Parent.Lookup(id.Name) != nil {
		r.dup(id)
	}
	if f := s.Fn; f != nil && f.BodyScope == s && f.Scope != s {
		if v := f.Scope.Lookup(id.Name); v != nil && v.Kind == VarParam {
			r.dup(id)
		}
	}
	if s == r.prog.Scope {
		for _, n := range r.prog.VarNames {
			if n == id.Name {
				r.dup(id)
			}
		}
		if r.prog.Fn.Scope.Lookup(id.Name) != nil {
			r.dup(id)
		}
	}
	return s.add(&Var{Name: id.Name, Kind: kind, initSeq: 1 << 60, pos: int32(id.Pos), At: int32(id.Pos)})
}

// declareAll declares what the statements of one block declare. fnTop says
// they are the top level of a function or program, where functions are vars.
func (r *resolver) declareAll(body []Stmt, fnTop bool) {
	for _, s := range body {
		switch s := s.(type) {
		case *VarDeclList:
			if s.Kind == TokVar {
				continue // when visited
			}
			kind := VarLet
			if s.Using == 2 {
				kind = VarAwaitUsing
			} else if s.Using != 0 {
				kind = VarUsing
			} else if s.Kind == TokConst {
				kind = VarConst
			}
			r.s.Using = r.s.Using || s.Using != 0
			for _, d := range s.Decls {
				boundNames(d.Target, func(id *Ident) {
					if id.Name == "let" {
						r.p.fail(id.Pos, "let is disallowed as a lexically bound name")
					}
					r.declLex(id, kind)
				})
			}
		case *ClassDecl:
			r.declLex(s.Id, VarClass)
		case *LabeledStmt:
			for {
				l, ok := s.Body.(*LabeledStmt)
				if !ok {
					break
				}
				s = l
			}
			if f, ok := s.Body.(*FuncDecl); ok {
				r.declFunc(f, fnTop)
			}
		case *FuncDecl:
			r.declFunc(s, fnTop)
		}
	}
}

func (r *resolver) declFunc(f *FuncDecl, fnTop bool) {
	if !fnTop {
		id := &Ident{Name: f.Name, Pos: f.Fn.Pos}
		plain := !f.Fn.Async && !f.Fn.Generator && !r.fn.Strict
		if v := r.s.Lookup(f.Name); v != nil && !plain && v.Kind != VarImplicit {
			r.dup(id)
		}
		r.declLex(id, VarFunc).twice = plain
		return
	}
	if r.fn == r.prog.Fn {
		if v := r.s.Lookup(f.Name); v != nil {
			r.dup(&Ident{Name: f.Name, Pos: f.Fn.Pos})
		}
		if r.prog.Module != nil {
			if r.funcs[f.Name] {
				r.dup(&Ident{Name: f.Name, Pos: f.Fn.Pos})
			}
			if r.funcs == nil {
				r.funcs = map[string]bool{}
			}
			r.funcs[f.Name] = true
		}
		if !r.local {
			r.prog.Funcs = append(r.prog.Funcs, f)
			r.varIn(r.prog.Fn.Scope, f.Id, VarFunc)
			return
		}
		r.varIn(r.prog.Fn.Scope, f.Id, VarFunc)
		r.fn.Funcs = append(r.fn.Funcs, f)
		return
	}
	r.varIn(r.s, f.Id, VarFunc)
	r.fn.Funcs = append(r.fn.Funcs, f)
}

func (r *resolver) stmts(l []Stmt) {
	for _, s := range l {
		r.stmt(s)
	}
}

func (r *resolver) block(b *BlockStmt, catch bool) {
	if b == nil {
		return
	}
	lex := catch
	for _, s := range b.Body {
		switch s := s.(type) {
		case *VarDeclList:
			lex = lex || s.Kind != TokVar
		case *ClassDecl, *FuncDecl, *LabeledStmt:
			lex = true
		}
	}
	if !lex {
		r.stmts(b.Body)
		return
	}
	b.Scope = r.pushAt(ScopeBlock, b.Pos, b.End)
	b.Scope.catch = catch
	r.declareAll(b.Body, false)
	r.stmts(b.Body)
	r.pop()
}

func (r *resolver) stmt(s Stmt) {
	switch s := s.(type) {
	case nil:
	case *BlockStmt:
		r.block(s, false)
	case *ExprStmt:
		r.expr(s.Expr)
	case *VarDeclList:
		for _, d := range s.Decls {
			if s.Kind == TokVar {
				boundNames(d.Target, func(id *Ident) { r.declVar(id, VarVar) })
			}
			if d.Init != nil {
				r.expr(d.Init)
			}
			r.initTarget(d.Target, s.Kind != TokVar)
			if n := len(r.refs); d.Init == nil && s.Kind == TokVar && n > 0 && r.refs[n-1].id == d.Target {
				r.refs[n-1].bare = true
			}
		}
	case *FuncDecl:
		if r.s.Kind != ScopeFunc && !(r.fn == r.prog.Fn && r.s == r.prog.Scope) {
			r.ident(s.Id)
			r.annexB(s)
		}
		r.function(s.Fn)
	case *ClassDecl:
		r.class(s.Class)
		r.initTarget(s.Id, true)
	case *ReturnStmt:
		r.expr(s.Arg)
	case *IfStmt:
		r.expr(s.Cond)
		r.stmt(s.Then)
		r.stmt(s.Else)
	case *WhileStmt:
		r.expr(s.Cond)
		r.stmt(s.Body)
	case *DoWhileStmt:
		r.stmt(s.Body)
		r.expr(s.Cond)
	case *ForStmt:
		if l, ok := s.Init.(*VarDeclList); ok && l.Kind != TokVar {
			s.Scope = r.pushAt(ScopeBlock, s.From+1, s.To)
			s.Scope.Later = int32(s.Semi)
			r.declareAll([]Stmt{l}, false)
			defer r.pop()
		}
		r.stmt(s.Init)
		r.expr(s.Cond)
		r.stmt(s.Body)
		r.expr(s.Post)
	case *ForInOfStmt:
		if s.VarInit != nil {
			r.expr(s.VarInit)
		}
		lex := s.Kind == TokLet || s.Kind == TokConst
		declare := func() {
			boundNames(s.Target, func(id *Ident) {
				if id.Name == "let" {
					r.p.fail(id.Pos, "let is disallowed as a lexically bound name")
				}
				k := VarLet
				if s.Using == 2 {
					k = VarAwaitUsing
				} else if s.Using != 0 {
					k = VarUsing
				} else if s.Kind == TokConst {
					k = VarConst
				}
				r.declLex(id, k)
			})
		}
		if s.Kind == TokVar {
			boundNames(s.Target, func(id *Ident) { r.declVar(id, VarVar) })
		}
		if lex {
			s.HeadScope = r.pushAt(ScopeBlock, s.From, s.To)
			s.HeadScope.Hidden = true
			declare()
			r.expr(s.Iter)
			r.pop()
			s.Scope = r.pushAt(ScopeBlock, s.From, s.To)
			s.Scope.Using = s.Using != 0
			declare()
			defer r.pop()
		} else {
			r.expr(s.Iter)
		}
		r.initTarget(s.Target, lex)
		r.stmt(s.Body)
	case *LabeledStmt:
		r.stmt(s.Body)
	case *SwitchStmt:
		r.expr(s.Discriminant)
		s.Scope = r.pushAt(ScopeSwitch, s.From, s.To)
		for _, c := range s.Cases {
			r.declareAll(c.Body, false)
		}
		for _, c := range s.Cases {
			r.expr(c.Test)
			r.stmts(c.Body)
		}
		r.pop()
	case *TryStmt:
		r.block(s.Try, false)
		if s.HasCatch {
			if s.Param != nil {
				s.CatchScope = r.pushAt(ScopeCatch, s.CatchPos, s.Catch.End)
				_, s.CatchScope.simple = s.Param.(*Ident)
				boundNames(s.Param, func(id *Ident) {
					if r.s.Lookup(id.Name) != nil {
						r.dup(id)
					}
					r.s.add(&Var{Name: id.Name, Kind: VarCatch, exprs: hasExprs(s.Param), initSeq: 1 << 60})
				})
				r.initTarget(s.Param, false)
				r.seq++
				for _, v := range r.s.Vars {
					v.initSeq = r.seq
				}
			}
			r.block(s.Catch, s.Param != nil)
			if s.Param != nil {
				r.pop()
			}
		}
		r.block(s.Finally, false)
	case *ThrowStmt:
		r.expr(s.Arg)
	case *WithStmt:
		r.expr(s.Object)
		s.Scope = r.pushAt(ScopeWith, s.From, s.To)
		r.stmt(s.Body)
		r.pop()
	case *FieldDef:
		if s.Key.Private != nil {
			r.ident(s.Key.Private)
		}
		if s.KeyRef != nil {
			r.ident(s.KeyRef)
		}
		r.expr(s.Init)
		if s.Method != nil {
			r.ident(s.Method)
		}
	case *StaticBlock:
		r.function(s.Fn)
	}
}

// annexB gives a sloppy-mode block function its var binding in the function,
// if no enclosing declaration is in the way.
func (r *resolver) annexB(f *FuncDecl) {
	if r.fn.Strict || f.Fn.Async || f.Fn.Generator {
		return
	}
	s := r.s.Parent
	for ; s.Kind != ScopeFunc; s = s.Parent {
		if v := s.Lookup(f.Name); v != nil && v.Kind != VarFunc && !(s.Kind == ScopeCatch && s.simple) && s.Kind != ScopeClass {
			return
		}
	}
	fn := r.fn
	if v := s.Lookup(f.Name); v != nil && (v.Lexical() || v.Kind == VarParam) {
		return
	}
	if fn.BodyScope == s && fn.Scope.Lookup(f.Name) != nil {
		return
	}
	id := &Ident{Name: f.Name, Pos: f.Id.Pos}
	if fn == r.prog.Fn && !r.local {
		// Whether the name can become a var is found out when it runs.
		r.prog.AnnexB = append(r.prog.AnnexB, f.Name)
	} else {
		r.varIn(s, id, VarVar)
	}
	for t := r.s.Parent; t.Kind != ScopeFunc; t = t.Parent {
		if t.hoisted == nil {
			t.hoisted = map[string]bool{}
		}
		if t.Kind == ScopeScript {
			t.hoisted[f.Name] = true
		}
	}
	f.VarId = id
	r.refs = append(r.refs, ref{id: id, scope: s})
}

// bind resolves the names a declaration binds and the expressions inside it.
func (r *resolver) bind(t Expr) {
	n := len(r.refs)
	r.expr(t)
	boundNames(t, func(id *Ident) {
		for i := n; i < len(r.refs); i++ {
			if r.refs[i].id == id {
				r.refs[i].decl = true
				return
			}
		}
	})
}

// initTarget resolves a binding pattern and marks its names initialized.
func (r *resolver) initTarget(t Expr, lex bool) {
	if !lex {
		r.expr(t)
		return
	}
	r.bind(t)
	if lex {
		r.seq++
		boundNames(t, func(id *Ident) {
			if v := r.s.Lookup(id.Name); v != nil {
				v.initSeq = r.seq
			}
		})
	}
}

func (r *resolver) ident(id *Ident) {
	r.seq++
	r.refs = append(r.refs, ref{id: id, scope: r.s, seq: r.seq})
}

// thisFn is the function whose this, super and arguments apply here.
func (r *resolver) thisFn() *Func {
	for s := r.s; s != nil; s = s.Parent {
		if !s.Fn.Arrow {
			return s.Fn
		}
	}
	return r.prog.Fn
}

// implicit returns a reference to a hidden variable of thisFn.
func (r *resolver) implicit(name string) *Ident {
	f := r.thisFn()
	if f != r.prog.Fn {
		var p **Var
		switch name {
		case ".this":
			p = &f.This
		case ".newtarget":
			p = &f.NewTarget
		case ".home":
			p = &f.HomeObj
		case ".self":
			p = &f.Self
		}
		if *p == nil {
			*p = f.Scope.add(&Var{Name: name, Kind: VarImplicit})
			if name == ".this" && f.Kind == FuncDerivedCtor {
				(*p).Kind = VarConst
				(*p).initSeq = 1 << 60
			}
		}
	}
	if name == ".this" {
		for s := r.s; s != nil && s.Fn != nil && s.Fn.Arrow; s = s.Parent {
			s.Fn.OuterThis = true
		}
	}
	id := &Ident{Name: name}
	r.ident(id)
	return id
}

func (r *resolver) exprs(l []Expr) {
	for _, e := range l {
		if e != nil {
			r.expr(e)
		}
	}
}

func (r *resolver) key(k *PropKey) {
	if k.Computed != nil {
		r.expr(k.Computed)
	}
}

func (r *resolver) expr(e Expr) {
	switch e := e.(type) {
	case nil:
	case *Ident:
		if e.Name == "arguments" {
			r.useArguments()
		}
		r.ident(e)
	case *TemplateLit:
		r.exprs(e.Exprs)
	case *TaggedTemplate:
		r.expr(e.Tag)
		r.exprs(e.Exprs)
	case *SpreadExpr:
		r.expr(e.Arg)
	case *RestElement:
		r.expr(e.Arg)
	case *ArrayPattern:
		r.exprs(e.Elements)
		r.expr(e.Rest)
	case *ObjectPattern:
		for i := range e.Props {
			r.key(&e.Props[i].Key)
			r.expr(e.Props[i].Value)
		}
		r.expr(e.Rest)
	case *AssignPattern:
		r.expr(e.Right)
		r.expr(e.Left)
	case *ThisExpr:
		f := r.thisFn()
		if r.fn.Arrow || f.Kind == FuncDerivedCtor || f == r.prog.Fn && r.opt.Eval {
			e.Ref = r.implicit(".this")
			e.Ref.Pos = e.Pos
		}
	case *SuperExpr:
		e.Home = r.implicit(".home")
		e.This = r.implicit(".this")
	case *NewTargetExpr:
		e.Ref = r.implicit(".newtarget")
	case *ImportCall:
		r.expr(e.Arg)
		r.expr(e.Options)
	case *ArrayLit:
		r.exprs(e.Elements)
	case *ObjectLit:
		for i := range e.Props {
			r.key(&e.Props[i].Key)
			r.expr(e.Props[i].Value)
		}
	case *FuncExpr:
		r.function(e.Fn)
	case *ClassExpr:
		r.class(e)
	case *YieldExpr:
		r.expr(e.Arg)
	case *AwaitExpr:
		r.expr(e.Arg)
	case *UnaryExpr:
		r.expr(e.Arg)
	case *UpdateExpr:
		r.expr(e.Arg)
	case *BinaryExpr:
		for {
			// Long chains of + nest to the left: walk them in a loop.
			l, ok := e.Left.(*BinaryExpr)
			if !ok {
				break
			}
			var chain []*BinaryExpr
			chain = append(chain, e)
			for ok {
				chain = append(chain, l)
				l, ok = l.Left.(*BinaryExpr)
			}
			r.expr(chain[len(chain)-1].Left)
			for i := len(chain) - 1; i >= 0; i-- {
				r.expr(chain[i].Right)
			}
			return
		}
		r.expr(e.Left)
		r.expr(e.Right)
	case *LogicalExpr:
		r.expr(e.Left)
		r.expr(e.Right)
	case *CondExpr:
		r.expr(e.Cond)
		r.expr(e.Then)
		r.expr(e.Else)
	case *AssignExpr:
		r.expr(e.Left)
		r.expr(e.Right)
	case *MemberExpr:
		r.expr(e.Object)
		r.expr(e.Index)
		if e.Private != nil {
			r.ident(e.Private)
		}
	case *CallExpr:
		if s, ok := e.Callee.(*SuperExpr); ok {
			r.expr(s)
			s.Self = r.implicit(".self")
			s.NewTarget = r.implicit(".newtarget")
		} else {
			r.expr(e.Callee)
		}
		r.exprs(e.Args)
		if e.Eval {
			r.directEval(e)
		}
	case *NewExpr:
		r.expr(e.Callee)
		r.exprs(e.Args)
	case *SeqExpr:
		r.exprs(e.Exprs)
	case *OptChain:
		r.expr(e.Expr)
	}
}

func (r *resolver) useArguments() {
	f := r.thisFn()
	if f == r.prog.Fn || f.Arguments != nil || f.Kind == FuncFieldInit {
		return
	}
	// Only if no parameter or body declaration of that name wins; vars named
	// arguments share the binding.
	if v := f.Scope.Lookup("arguments"); v != nil {
		if v.Kind == VarVar {
			f.Arguments = v
		}
		return
	}
	f.Arguments = f.Scope.add(&Var{Name: "arguments", Kind: VarImplicit, At: math.MaxInt32})
}

func (r *resolver) directEval(e *CallExpr) {
	e.EvalScope = r.s
	r.fn.HasEval = true
	r.useArguments()
	if f := r.thisFn(); f != r.prog.Fn {
		for _, n := range []string{".this", ".newtarget", ".home"} {
			r.implicit(n)
		}
		if f.Kind == FuncDerivedCtor {
			r.implicit(".self")
		}
	}
	r.evals = append(r.evals, r.s)
	for s := r.s; s != nil && s.Fn != nil && s.Fn.Arrow; s = s.Parent {
		s.Fn.OuterThis = true
	}
}

func (r *resolver) function(f *Func) {
	up, upFn := r.s, r.fn
	if f.SelfName != nil {
		s := &Scope{Parent: r.s, Fn: f, Kind: ScopeBlock, Strict: f.Strict}
		s.add(f.SelfName)
		f.SelfScope = s
		r.s = s
	}
	for s := up; s != nil && s.Fn == upFn; s = s.Parent {
		if s.Kind == ScopeCatch { // V8 always keeps what was caught, and tools show it
			for _, v := range s.Vars {
				v.Captured = true
			}
		}
	}
	r.fn = f
	f.Scope = r.pushAt(ScopeFunc, max(f.at-1, f.Pos), f.End)
	exprs := false
	for _, a := range f.Params {
		boundNames(a, func(id *Ident) {
			if f.Scope.Lookup(id.Name) == nil {
				f.Scope.add(&Var{Name: id.Name, Kind: VarParam})
			}
		})
		exprs = exprs || hasExprs(a)
	}
	if exprs {
		for _, v := range f.Scope.Vars {
			v.exprs = v.Kind == VarParam
			v.initSeq = 1 << 60
		}
	}
	for _, a := range f.Params {
		if as, ok := a.(*AssignPattern); ok {
			r.expr(as.Right)
			a = as.Left
		}
		r.bind(a)
		r.seq++
		boundNames(a, func(id *Ident) { f.Scope.Lookup(id.Name).initSeq = r.seq })
	}
	if exprs {
		f.BodyScope = r.push(ScopeFunc)
	}
	r.declareAll(f.Body, true)
	r.stmts(f.Body)
	// Mapped arguments alias the parameters, so those live in the Env.
	if f.Arguments != nil && !f.Strict && f.Simple {
		for _, v := range f.Scope.Vars {
			if v.Kind == VarParam {
				v.Captured = true
			}
		}
	}
	r.s, r.fn = up, upFn
}

func hasExprs(e Expr) bool {
	switch e := e.(type) {
	case *AssignPattern:
		return true
	case *RestElement:
		return hasExprs(e.Arg)
	case *ArrayPattern:
		for _, x := range e.Elements {
			if hasExprs(x) {
				return true
			}
		}
		return hasExprs(e.Rest)
	case *ObjectPattern:
		for _, x := range e.Props {
			if x.Key.Computed != nil || hasExprs(x.Value) {
				return true
			}
		}
		return hasExprs(e.Rest)
	}
	return false
}

func (r *resolver) class(c *ClassExpr) {
	strict := r.fn.Strict
	defer func() { r.fn.Strict = strict }()
	c.Scope = r.pushAt(ScopeClass, c.Pos, c.End)
	c.Scope.Strict = true
	if c.Name != "" {
		c.NameVar = c.Scope.add(&Var{Name: c.Name, Kind: VarConst, initSeq: 1 << 60})
	}
	r.expr(c.Super)
	if c.Super != nil && len(c.Private) > 0 {
		// The heritage does not see the private names.
		c.PrivScope = r.pushAt(ScopeClass, c.Pos, c.End)
		c.PrivScope.Strict = true
	}
	private := r.s
	for _, v := range c.Private {
		private.add(v)
	}
	field := func(static bool) **Func {
		p := &c.Fields
		if static {
			p = &c.Statics
		}
		if *p == nil {
			*p = &Func{Kind: FuncFieldInit, Strict: true, Simple: true, Pos: c.Pos, End: c.Pos}
		}
		return p
	}
	var priv [2][]Stmt // private methods come before the fields
	for i := range c.Members {
		m := &c.Members[i]
		r.key(&m.Key)
		add := func(d Stmt) {
			f := *field(m.Static)
			if f.End == c.Pos { // from the first of the fields to the last
				f.Pos = m.Pos
			}
			f.End = m.End
			f.Body = append(f.Body, d)
		}
		si := 0
		if m.Static {
			si = 1
		}
		switch m.Kind {
		case "field":
			d := &FieldDef{Key: m.Key, Init: m.Init, InitAt: m.InitAt, Kind: "field"}
			if m.Key.Computed != nil {
				r.keys++
				name := ".key" + strconv.Itoa(r.keys)
				private.add(&Var{Name: name, Kind: VarImplicit})
				m.KeyVar = &Ident{Name: name}
				r.ident(m.KeyVar)
				d.KeyRef = &Ident{Name: name}
				d.Key = PropKey{}
			}
			add(d)
		case "static-block":
			add(&StaticBlock{Fn: m.Fn})
		case "accessor":
			// A private slot with a getter and setter over it.
			r.keys++
			name := "#.acc" + strconv.Itoa(r.keys)
			private.add(&Var{Name: name, Kind: VarPrivate})
			add(&FieldDef{Key: PropKey{Private: &Ident{Name: name}}, Init: m.Init, InitAt: m.InitAt, Kind: "field"})
			m.KeyVar = &Ident{Name: name}
			r.ident(m.KeyVar)
		default:
			if m.Key.Private != nil {
				if v := private.Lookup(m.Key.Private.Name); v != nil {
					v.Method = true
				}
				field(m.Static)
				r.keys++
				name := ".method" + strconv.Itoa(r.keys)
				private.add(&Var{Name: name, Kind: VarImplicit})
				m.KeyVar = &Ident{Name: name}
				r.ident(m.KeyVar)
				priv[si] = append(priv[si], &FieldDef{Key: m.Key, Method: &Ident{Name: name}, Kind: m.Kind})
			}
			r.function(m.Fn)
		}
	}
	for i, f := range []*Func{c.Fields, c.Statics} {
		if f != nil {
			f.Body = append(priv[i], f.Body...)
			r.function(f)
		}
	}
	if c.Ctor != nil {
		r.function(c.Ctor)
	}
	r.seq++
	if c.NameVar != nil {
		c.NameVar.initSeq = r.seq
	}
	r.s = c.Scope.Parent
}

func (r *resolver) finish() {
	for _, s := range r.evals {
		f := s.Fn
		sloppy := !f.Strict && !s.Strict
		for ; s != nil; s = s.Parent {
			s.HasEval = true
			if s.Kind == ScopeFunc && sloppy {
				s.VarEval = s != r.prog.Fn.Scope || r.local
				sloppy = false
			}
		}
	}
	eachScope := func(s *Scope) {
		if s.HasEval {
			for _, v := range s.Vars {
				v.Captured, v.Shared = true, true
				if v.Lexical() || v.exprs {
					v.Hole = true
				}
			}
		}
	}
	for _, s := range r.evals {
		for ; s != nil; s = s.Parent {
			eachScope(s)
		}
	}
	for i := range r.refs {
		r.resolveRef(&r.refs[i])
	}
	r.refs = nil
}

func (r *resolver) resolveRef(f *ref) {
	id := f.id
	fn := f.scope.Fn
	dyn := false
	for s := f.scope; s != nil; s = s.Parent {
		if s.Kind == ScopeWith && id.Name[0] != '.' && id.Name[0] != '#' {
			dyn = true
		}
		if v := s.Lookup(id.Name); v != nil {
			if s.Kind == ScopeScript {
				id.Dynamic = dyn
				return
			}
			id.Var = v
			v.Used = v.Used || !f.bare
			if v.Scope.Fn != fn || dyn {
				v.Captured, v.Shared = true, true
			}
			id.Dynamic = dyn
			if f.decl {
			} else if v.Lexical() {
				id.Check = v.Scope.Fn != fn || f.seq < v.initSeq || s.Kind == ScopeSwitch || v.Import
			} else {
				id.Check = v.exprs && f.seq < v.initSeq
			}
			v.Hole = v.Hole || id.Check
			return
		}
		if s.VarEval && id.Name[0] != '.' && id.Name[0] != '#' {
			dyn = true
		}
	}
	if id.Name[0] == '#' && r.opt.Repl {
		id.Dynamic = true // see value.LoosePrivate
		return
	}
	if id.Name[0] == '#' && (!r.opt.PrivateEnv || r.opt.Private != nil && !slices.Contains(r.opt.Private, id.Name)) {
		r.p.fail(id.Pos, "Private field '%s' must be declared in an enclosing class", id.Name)
	}
	id.Dynamic = dyn || r.opt.Eval
}

// SimpleCatch reports whether s holds the parameter of catch (e), which a var
// may redeclare.
func (s *Scope) SimpleCatch() bool { return s.simple }

// KeepEnv makes s have an Env even if nothing in it is captured.
func (s *Scope) KeepEnv() { s.env = 2 }
