package ignition

import (
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// assigns reports whether evaluating e may change a local variable.
func assigns(e ast.Expr) bool {
	switch e := e.(type) {
	case nil, *ast.Ident, *ast.NumberLit, *ast.StringLit, *ast.BoolLit, *ast.NullLit, *ast.ThisExpr, *ast.BigIntLit,
		*ast.RegExpLit, *ast.FuncExpr:
		return false
	case *ast.MemberExpr:
		return assigns(e.Object) || assigns(e.Index)
	case *ast.BinaryExpr:
		return assigns(e.Right) || assigns(e.Left)
	case *ast.LogicalExpr:
		return assigns(e.Left) || assigns(e.Right)
	case *ast.UnaryExpr:
		return assigns(e.Arg)
	case *ast.CondExpr:
		return assigns(e.Cond) || assigns(e.Then) || assigns(e.Else)
	case *ast.OptChain:
		return assigns(e.Expr)
	case *ast.CallExpr:
		return assigns(e.Callee) || anyAssigns(e.Args)
	case *ast.NewExpr:
		return assigns(e.Callee) || anyAssigns(e.Args)
	case *ast.SpreadExpr:
		return assigns(e.Arg)
	case *ast.TemplateLit:
		return anyAssigns(e.Exprs)
	case *ast.ArrayLit:
		return anyAssigns(e.Elements)
	case *ast.ObjectLit:
		for _, p := range e.Props {
			if assigns(p.Key.Computed) || assigns(p.Value) {
				return true
			}
		}
		return false
	}
	return true
}

func anyAssigns(l []ast.Expr) bool {
	for _, e := range l {
		if e != nil && assigns(e) {
			return true
		}
	}
	return false
}

// operand evaluates e into a register, which is the variable's own one if e
// is a local variable that evaluating later cannot change.
func (c *compiler) operand(e ast.Expr, later ...ast.Expr) int32 {
	if id, ok := e.(*ast.Ident); ok && id.Var != nil && !id.Var.Captured && !id.Dynamic && !id.Check && !anyAssigns(later) {
		c.consume()
		c.loads(id, len(c.ba.Code))
		c.dbg.pass(len(c.ba.Code))
		return int32(id.Var.Index)
	}
	c.expr(e)
	return c.star()
}

// effect evaluates e for its side effects.
func (c *compiler) effect(e ast.Expr) {
	if u, ok := e.(*ast.UpdateExpr); ok {
		c.update(u, false)
		return
	}
	c.expr(e)
}

// named evaluates e and names it if it is an anonymous function.
func (c *compiler) named(e ast.Expr, name string) {
	switch x := e.(type) {
	case *ast.FuncExpr:
		if x.Fn.Name == "" {
			c.closure(x.Fn, name)
			return
		}
	case *ast.ClassExpr:
		if x.Name == "" {
			c.class(x, name)
			return
		}
	}
	c.expr(e)
}

func anonymous(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.FuncExpr:
		return x.Fn.Name == ""
	case *ast.ClassExpr:
		return x.Name == ""
	}
	return false
}

func (c *compiler) closure(f *ast.Func, name string) {
	if name == "" {
		name = f.Name
	}
	c.ba.SubFuncs = append(c.ba.SubFuncs, describe(f, name, c.ba.src, c.ba.opts))
	c.emit(OpCreateClosure, int32(len(c.ba.SubFuncs)-1), 0, 0)
}

var binaryOps = map[ast.TokenKind]Opcode{
	ast.TokPlus: OpAdd, ast.TokMinus: OpSub, ast.TokStar: OpMul, ast.TokSlash: OpDiv, ast.TokPct: OpMod, ast.TokStarStar: OpPow,
	ast.TokBitAnd: OpBitwiseAnd, ast.TokBitOr: OpBitwiseOr, ast.TokBitXor: OpBitwiseXor,
	ast.TokShl: OpShiftLeft, ast.TokShr: OpShiftRight, ast.TokUShr: OpShiftRightLogical,
	ast.TokEq: OpTestEqual, ast.TokNeq: OpTestEqual, ast.TokStrictEq: OpTestEqualStrict, ast.TokStrictNeq: OpTestEqualStrict,
	ast.TokLT: OpTestLessThan, ast.TokLE: OpTestLessThanOrEqual, ast.TokGT: OpTestGreaterThan, ast.TokGE: OpTestGreaterThanOrEqual,
	ast.TokIn: OpTestIn, ast.TokInstanceof: OpTestInstanceOf,
}

var assignOps = map[ast.TokenKind]ast.TokenKind{
	ast.TokPlusAssign: ast.TokPlus, ast.TokMinusAssign: ast.TokMinus, ast.TokStarAssign: ast.TokStar, ast.TokStarStarAssign: ast.TokStarStar,
	ast.TokSlashAssign: ast.TokSlash, ast.TokPctAssign: ast.TokPct, ast.TokAndAssign: ast.TokBitAnd, ast.TokOrAssign: ast.TokBitOr,
	ast.TokXorAssign: ast.TokBitXor, ast.TokShlAssign: ast.TokShl, ast.TokShrAssign: ast.TokShr, ast.TokUShrAssign: ast.TokUShr,
}

// smiOperand returns the value of a small integer literal.
func smiOperand(e ast.Expr) (int32, bool) {
	if n, ok := e.(*ast.NumberLit); ok && n.Value == float64(int32(n.Value)) && n.Value > 0 {
		return int32(n.Value), true
	}
	return 0, false
}

// binary applies op to the operand left (a function that puts it in a
// register) and right.
func (c *compiler) binary(op ast.TokenKind, left func() int32, loadLeft func(), right ast.Expr, pos, end int) {
	if imm, ok := smiOperand(right); ok {
		o := OpNop
		switch op {
		case ast.TokPlus:
			o = OpAddSmi
		case ast.TokMinus:
			o = OpSubSmi
		case ast.TokStar:
			o = OpMulSmi
		}
		if o != OpNop {
			loadLeft()
			last := c.lastPlace()
			c.emitFB(o, imm, 0, 0, &c.ba.NumBinaryFB)
			if pos < 0 {
				pos = last
			}
			c.placeless(pos)
			return
		}
	}
	l := left()
	c.expr(right)
	if pos < 0 {
		pos = c.lastPlace()
	}
	o := binaryOps[op]
	if o >= OpTestEqual && o <= OpTestGreaterThanOrEqual {
		c.emitFB(o, l, 0, 0, &c.ba.NumCompareFB)
		c.point(pos)
	} else if o == OpTestIn || o == OpTestInstanceOf {
		c.emit(o, l, 0, 0)
		c.at(pos, end)
	} else {
		c.emitFB(o, l, 0, 0, &c.ba.NumBinaryFB)
		c.placeless(pos)
	}
	if op == ast.TokNeq || op == ast.TokStrictNeq {
		c.emit(OpLogicalNot, 0, 0, 0)
	}
}

// expr evaluates e into acc.
func (c *compiler) expr(e ast.Expr) {
	n := c.nreg
	switch e := e.(type) {
	case *ast.NumberLit:
		c.number(e.Value)
	case *ast.StringLit:
		c.str(e.Value)
	case *ast.BoolLit:
		if e.Value {
			c.emit(OpLdaTrue, 0, 0, 0)
		} else {
			c.emit(OpLdaFalse, 0, 0, 0)
		}
	case *ast.NullLit:
		c.emit(OpLdaNull, 0, 0, 0)
	case *ast.BigIntLit:
		b, _ := value.ParseBigIntString(e.Raw)
		c.constant(value.FromBigInt(b))
	case *ast.RegExpLit:
		c.emit(OpCreateRegExp, c.name(e.Pattern), c.name(e.Flags), 0)
	case *ast.TemplateLit:
		c.template(e)
	case *ast.TaggedTemplate:
		recv := c.callee(e.Tag, e.Exprs)
		fn := c.star()
		c.ba.Templates = append(c.ba.Templates, &Template{Cooked: e.Cooked, Raw: e.Raw})
		c.emit(OpTemplateObject, int32(len(c.ba.Templates)-1), 0, 0)
		c.star()
		for _, x := range e.Exprs {
			r := c.tmp()
			c.expr(x)
			c.emit(OpStar, r, 0, 0)
		}
		c.call(recv, fn, int32(len(e.Exprs)+1))
		c.at(e.Pos, e.End)
		c.point(e.End)
	case *ast.Ident:
		c.load(e)
	case *ast.ThisExpr:
		if e.Ref != nil {
			c.load(e.Ref)
		} else {
			c.emit(OpLdaThis, 0, 0, 0)
		}
	case *ast.NewTargetExpr:
		c.load(e.Ref)
	case *ast.ImportCall:
		n := c.nreg
		c.consume()
		c.expr(e.Arg)
		spec := c.star()
		if e.Options != nil {
			c.expr(e.Options)
		} else {
			c.emit(OpLdaUndefined, 0, 0, 0)
		}
		c.emit(OpImport, spec, b32(e.Phase == "defer"), 0)
		c.nreg = n
	case *ast.ImportMeta:
		c.emit(OpImportMeta, 0, 0, 0)
	case *ast.ArrayLit:
		c.array(e.Elements, false)
	case *ast.ObjectLit:
		c.object(e)
	case *ast.FuncExpr:
		c.closure(e.Fn, "")
	case *ast.ClassExpr:
		c.class(e, e.Name)
	case *ast.YieldExpr:
		p := c.parts(e)
		c.yield(e)
		c.count(p.next)
	case *ast.AwaitExpr:
		if d := c.dbg; d != nil {
			if d.awaits == nil {
				d.awaits = map[int]int{}
			}
			d.awaits[len(c.ba.Code)] = e.Pos
		}
		p := c.parts(e)
		c.expr(e.Arg)
		c.emit(OpAwait, 0, 0, 0)
		c.point(e.Pos)
		c.count(p.next)
	case *ast.UnaryExpr:
		c.unary(e)
	case *ast.UpdateExpr:
		c.update(e, true)
	case *ast.BinaryExpr:
		// Long chains nest to the left: compile them without recursion.
		chain := []*ast.BinaryExpr{e}
		for {
			l, ok := e.Left.(*ast.BinaryExpr)
			if !ok || privateIn(l) || privateIn(e) {
				break
			}
			chain, e = append(chain, l), l
		}
		if privateIn(e) {
			c.expr(e.Right)
			v := c.star()
			c.load(e.Left.(*ast.Ident))
			k := c.star()
			c.ldar(v)
			c.emit(OpHasPrivate, k, 0, 0)
			if c.loose(e.Left.(*ast.Ident)) {
				at := e.Pos + len("in")
				at += len(c.ba.src.Text[at:]) - len(strings.TrimLeft(c.ba.src.Text[at:], " \t\r\n("))
				c.at(c.exprPos(e.Right, at), e.End)
			} else {
				c.at(e.Pos, e.End)
			}
		} else {
			c.binary(e.Op, func() int32 { return c.operand(e.Left, e.Right) }, func() { c.expr(e.Left) }, e.Right, e.Pos, e.End)
		}
		c.nreg = n
		for i := len(chain) - 2; i >= 0; i-- {
			x := chain[i]
			c.binary(x.Op, c.star, func() {}, x.Right, x.Pos, x.End)
			c.nreg = n
		}
	case *ast.LogicalExpr:
		b := c.parts(e)
		c.test(e.Left)
		p := c.pend
		j := c.jump(logicalJump(e.Op))
		c.pend = p
		c.count(b.then)
		c.expr(e.Right)
		c.patch(j)
	case *ast.CondExpr:
		b := c.parts(e)
		p := c.pend
		c.test(e.Cond)
		p = min(p, c.pend)
		j := c.jump(OpJumpIfFalse)
		c.pend = p
		c.count(b.then)
		c.expr(e.Then)
		k := c.jump(OpJump)
		c.patch(j)
		c.pend = p
		c.count(b.els)
		c.expr(e.Else)
		c.patch(k)
	case *ast.AssignExpr:
		c.assign(e)
	case *ast.MemberExpr:
		c.member(e, nil)
	case *ast.CallExpr:
		c.callExpr(e)
	case *ast.NewExpr:
		f := c.operand(e.Callee, e.Args...)
		if hasSpread(e.Args) {
			c.array(e.Args, true)
			a := c.star()
			c.emitFB(OpConstructSpread, f, a, 0, &c.ba.NumCallFB)
		} else {
			a := c.args(e.Args)
			c.emitFB(OpConstruct, f, a, int32(len(e.Args)), &c.ba.NumCallFB)
		}
		c.at(e.Pos, e.End)
		c.called(e)
	case *ast.SeqExpr:
		for i, x := range e.Exprs {
			if i > 0 {
				c.beginExpr(x, -1)
			}
			if i+1 < len(e.Exprs) && constant(x) {
				c.pend = 0
			}
			c.expr(x)
			c.nreg = n
		}
	case *ast.OptChain:
		c.optChain(func() { c.expr(e.Expr) })
	default:
		c.emit(OpThrowMsg, 2, c.name("Unexpected token"), 0)
	}
	c.nreg = n
}

func privateIn(e *ast.BinaryExpr) bool {
	id, ok := e.Left.(*ast.Ident)
	return ok && e.Op == ast.TokIn && id.Name[0] == '#'
}

func logicalJump(op ast.TokenKind) Opcode {
	switch op {
	case ast.TokAnd, ast.TokLogAndAssign:
		return OpJumpIfFalse
	case ast.TokOr, ast.TokLogOrAssign:
		return OpJumpIfTrue
	}
	return OpJumpIfNotNullish
}

// optChain runs f with ?. short circuits going to its end.
func (c *compiler) optChain(f func()) {
	c.opts = append(c.opts, nil)
	f()
	l := c.opts[len(c.opts)-1]
	c.opts = c.opts[:len(c.opts)-1]
	if len(l) == 0 {
		return
	}
	e := c.jump(OpJump)
	c.patchAll(l)
	c.emit(OpLdaUndefined, 0, 0, 0)
	c.patch(e)
}

// optional goes on with the link e of a chain unless acc is nullish.
func (c *compiler) optional(e ast.Expr) {
	n := len(c.opts) - 1
	c.opts[n] = append(c.opts[n], c.jump(OpJumpIfNullish))
	c.count(c.parts(e).then)
}

// member loads e. If recv is not nil, it receives the register of the object.
func (c *compiler) member(e *ast.MemberExpr, recv *int32, later ...ast.Expr) {
	if s, ok := e.Object.(*ast.SuperExpr); ok {
		c.load(s.This)
		t := c.star()
		c.load(s.Home)
		h := c.star()
		if e.Index != nil {
			c.expr(e.Index)
		} else {
			c.str(e.Property)
		}
		c.emit(OpGetSuper, h, t, 0)
		if recv != nil {
			*recv = t
		}
		return
	}
	n := c.nreg
	var o int32
	if e.Optional {
		c.expr(e.Object)
		o = c.star()
		c.ldar(o)
		c.optional(e)
	} else {
		if e.Index != nil {
			later = append(later, e.Index)
		}
		o = c.operand(e.Object, later...)
	}
	if recv != nil {
		*recv = o
		n = c.nreg
	}
	last := -1
	switch {
	case e.Private != nil:
		last = c.lastPlace()
		c.load(e.Private)
		k := c.star()
		c.emit(OpGetPrivate, o, k, 0)
	case e.Index != nil:
		c.expr(e.Index)
		c.emit(OpGetKeyedProperty, o, 0, 0)
	default:
		c.emitFB(OpGetNamedProperty, o, c.name(e.Property), 0, &c.ba.NumPropFB)
	}
	if e.Private != nil && c.loose(e.Private) {
		c.at(c.exprPos(e.Object, e.Pos), e.End)
		c.placeless(last)
	} else if e.Private != nil && e.Optional {
		c.at(e.Private.Pos, e.End)
	} else {
		c.at(e.NamePos, e.End)
	}
	c.nreg = n
}

// loose reports whether id is a private name for which the class isn't known.
func (c *compiler) loose(id *ast.Ident) bool {
	o := &c.ba.opts
	return id.Dynamic && (o.Repl || o.PrivateEnv && o.Private == nil)
}

// callee evaluates a call's function into acc and returns the register of
// the receiver, or -1.
func (c *compiler) callee(e ast.Expr, args []ast.Expr) int32 {
	recv := int32(-1)
	switch x := e.(type) {
	case *ast.MemberExpr:
		c.member(x, &recv, args...)
	case *ast.OptChain:
		// A receiver found inside the chain may be skipped, so it gets a
		// register that is always set.
		c.optChain(func() { recv = c.callee(x.Expr, args) })
	case *ast.Ident:
		if x.Dynamic {
			recv = c.tmp()
			c.emit(OpLdaLookupCall, c.name(x.Name), recv, 0)
			c.at(x.Pos, x.Pos+len(x.Name))
			return recv
		}
		c.loadHere(x)
	default:
		c.expr(e)
	}
	return recv
}

func hasSpread(l []ast.Expr) bool {
	for _, e := range l {
		if _, ok := e.(*ast.SpreadExpr); ok {
			return true
		}
	}
	return false
}

// args evaluates arguments into consecutive registers.
func (c *compiler) args(l []ast.Expr) int32 {
	first := c.nreg
	for _, e := range l {
		r := c.tmp()
		c.expr(e)
		c.emit(OpStar, r, 0, 0)
	}
	return first
}

// call calls fn with argc arguments in the registers after it.
func (c *compiler) call(recv, fn, argc int32) {
	if recv >= 0 {
		c.emitFB(OpCallProperty, recv, fn, argc, &c.ba.NumCallFB)
	} else {
		c.emitFB(OpCallAnyReceiver, fn, fn+1, argc, &c.ba.NumCallFB)
	}
}

func (c *compiler) callExpr(e *ast.CallExpr) {
	if s, ok := e.Callee.(*ast.SuperExpr); ok {
		c.superCall(e, s)
		return
	}
	if c.dbg != nil {
		c.chained(e)
	}
	recv := c.callee(e.Callee, e.Args)
	fn := c.star()
	if e.Optional {
		c.ldar(fn)
		c.optional(e)
	}
	if hasSpread(e.Args) {
		c.array(e.Args, true)
		a := c.star()
		if e.Eval {
			c.ba.Evals = append(c.ba.Evals, EvalSite{c.evalOptions(e.EvalScope), recv})
			i := c.emit(OpCallEval, fn, a, -1)
			c.ba.Code[i].FBSlot = int32(len(c.ba.Evals) - 1)
		} else if recv >= 0 {
			c.emitFB(OpCallPropertySpread, recv, fn, a, &c.ba.NumCallFB)
		} else {
			c.emitFB(OpCallAnyReceiverSpread, fn, a, 0, &c.ba.NumCallFB)
		}
	} else {
		c.args(e.Args)
		if e.Eval {
			c.ba.Evals = append(c.ba.Evals, EvalSite{c.evalOptions(e.EvalScope), recv})
			i := c.emit(OpCallEval, fn, fn+1, int32(len(e.Args)))
			c.ba.Code[i].FBSlot = int32(len(c.ba.Evals) - 1)
		} else {
			c.call(recv, fn, int32(len(e.Args)))
		}
	}
	c.at(e.Pos, e.End)
	c.called(e)
}

// evalOptions says what a direct eval in scope s may contain.
func (c *compiler) evalOptions(s *ast.Scope) ast.Options {
	o := c.ba.opts
	o.Eval, o.Strict = true, c.strict()
	o.Private = append([]string{}, o.Private...)
	found := false
	for ; s != nil; s = s.Parent {
		if s.Kind == ast.ScopeClass {
			o.PrivateEnv = true
			for _, v := range s.Vars {
				if v.Name[0] == '#' {
					o.Private = append(o.Private, v.Name)
				}
			}
		}
		if f := s.Fn; !found && f != nil && !f.Arrow && s.Parent != nil && s.Kind == ast.ScopeFunc && f.BodyScope != s {
			found = true
			o.Function = true
			o.SuperProp = f.Kind != ast.FuncNormal
			o.SuperCall = f.Kind == ast.FuncDerivedCtor
			o.NoArgs = f.Kind == ast.FuncFieldInit
		}
	}
	return o
}

func (c *compiler) superCall(e *ast.CallExpr, s *ast.SuperExpr) {
	c.load(s.Self)
	f := c.star()
	c.emit(OpGetSuperCtor, 0, 0, 0) // before the arguments are evaluated
	c.star()
	c.load(s.NewTarget)
	c.star()
	if hasSpread(e.Args) {
		c.array(e.Args, true)
		c.star()
		c.emit(OpSuperCall, f, -1, 0)
	} else {
		c.args(e.Args)
		c.emit(OpSuperCall, f, int32(len(e.Args)), 0)
	}
	c.at(e.Pos, e.End)
	t := c.star()
	// this must still be uninitialized.
	id := *s.This
	id.Check = false
	c.loadIdent(&id, 2)
	c.emit(OpInitFields, f, t, 0)
	if id.Dynamic {
		c.emit(OpStaLookup, c.name(id.Name), 2, 0)
	} else {
		c.initVar(id.Var)
	}
	c.emit(OpInitFields, f, t, 1)
}

func (c *compiler) template(e *ast.TemplateLit) {
	if len(e.Exprs) == 0 {
		c.str(e.Quasis[0])
		return
	}
	acc := int32(-1)
	add := func() {
		if acc < 0 {
			acc = c.star()
			return
		}
		c.emitFB(OpAdd, acc, 0, 0, &c.ba.NumBinaryFB)
		c.emit(OpStar, acc, 0, 0)
	}
	for i, q := range e.Quasis {
		if q != "" || i == 0 {
			p := c.pend
			c.str(q)
			add()
			if q == "" { // V8 has no instruction for it
				c.pend = p
			}
		}
		if i < len(e.Exprs) {
			c.expr(e.Exprs[i])
			c.emit(OpToString, 0, 0, 0)
			add()
		}
	}
	c.ldar(acc)
}

// constantOf returns the value of a literal.
func constantOf(e ast.Expr) (V, bool) {
	switch e := e.(type) {
	case nil:
		return value.Hole(), true
	case *ast.NumberLit:
		return value.NumberValue(e.Value), true
	case *ast.StringLit:
		return value.FromString(e.Value), true
	case *ast.BoolLit:
		return value.FromBool(e.Value), true
	case *ast.NullLit:
		return value.Null(), true
	}
	return V{}, false
}

func (c *compiler) array(l []ast.Expr, args bool) {
	n := c.nreg
	vals := make([]V, 0, len(l))
	for _, e := range l {
		v, ok := constantOf(e)
		if !ok {
			break
		}
		vals = append(vals, v)
	}
	if !args {
		c.dbg.array(len(c.ba.Code))
	}
	if len(vals) == len(l) && len(l) > 0 {
		c.ba.Constants = append(c.ba.Constants, value.FromArray(value.NewArray(vals, nil)))
		c.emit(OpCloneArray, int32(len(c.ba.Constants)-1), 0, 0)
		return
	}
	if len(l) <= 16 && !hasSpread(l) {
		plain := true
		if !args {
			c.consume()
		}
		for _, e := range l {
			plain = plain && e != nil
		}
		if plain {
			from := c.args(l)
			if len(l) > 0 {
				c.dbg.loads(len(c.ba.Code))
			}
			c.emit(OpCreateArray, from, int32(len(l)), 0)
			c.nreg = n
			return
		}
	}
	a := c.tmp()
	if _, ok := l[0].(*ast.SpreadExpr); ok { // V8 evaluates that first
		p := c.pend
		c.pend = 0
		c.emit(OpCreateArray, a, 0, 0)
		c.pend = p
	} else {
		c.emit(OpCreateArray, a, 0, 0)
	}
	c.emit(OpStar, a, 0, 0)
	m := c.nreg
	for i, e := range l {
		switch s := e.(type) {
		case nil:
			c.emit(OpLdaHole, 0, 0, 0)
			c.emit(OpArrayPush, a, 0, 0)
		case *ast.SpreadExpr:
			c.expr(s.Arg)
			src := spanOf(s.Arg, s.Pos, s.End)
			switch {
			case args && i == len(l)-1:
				src = span{s.Pos, s.End, src.at, iterText}
			case args:
				src.kind = iterUnnamed
			}
			c.emit(OpArraySpread, a, src.kind, b32(args && i == len(l)-1))
			c.atSpan(src)
		default:
			c.expr(e)
			c.emit(OpArrayPush, a, 0, 0)
		}
		c.nreg = m
	}
	if _, ok := l[0].(*ast.SpreadExpr); ok && len(l) == 1 {
		c.dbg.has(len(c.ba.Code))
	}
	c.ldar(a)
	c.nreg = n
}

func (c *compiler) object(e *ast.ObjectLit) {
	p := c.pend
	c.emit(OpCreateObject, int32(min(len(e.Props), 32)), 0, 0)
	if len(e.Props) == 0 {
		return
	}
	if e.Props[0].Kind == "spread" { // V8 evaluates that first
		c.pend = p
	}
	o := c.star()
	n := c.nreg
	for _, p := range e.Props {
		key := int32(-1)
		if p.Key.Computed != nil {
			c.expr(p.Key.Computed)
			c.emit(OpToKey, 0, 0, 0)
			key = c.star()
		}
		flags := int32(MethodEnum)
		switch p.Kind {
		case "spread":
			if s, ok := p.Value.(*ast.SpreadExpr); ok {
				c.expr(s.Arg)
			} else {
				c.expr(p.Value)
			}
			c.emit(OpCopyDataProps, o, 0, 0)
		case "proto":
			c.expr(p.Value)
			c.emit(OpSetProtoLit, o, 0, 0)
		case "get", "set", "method":
			if p.Kind == "get" {
				flags |= MethodGet
			} else if p.Kind == "set" {
				flags |= MethodSet
			}
			if key < 0 {
				c.str(p.Key.Name)
				key = c.star()
			}
			c.closure(p.Value.(*ast.FuncExpr).Fn, "")
			c.emit(OpDefineMethod, o, key, flags)
		default:
			if key < 0 {
				c.named(p.Value, p.Key.Name)
				c.emitFB(OpDefineNamed, o, c.name(p.Key.Name), 0, &c.ba.NumPropFB)
				break
			}
			if ce, ok := p.Value.(*ast.ClassExpr); ok && ce.Name == "" {
				c.nameKey = key + 1
				c.expr(p.Value)
			} else {
				c.expr(p.Value)
				if anonymous(p.Value) {
					c.emit(OpSetFuncName, key, 0, 0)
				}
			}
			c.emit(OpDefineKeyed, o, key, 0)
		}
		c.nreg = n
	}
	c.ldar(o)
}

func (c *compiler) unary(e *ast.UnaryExpr) {
	switch e.Op {
	case ast.TokTypeof:
		if id, ok := e.Arg.(*ast.Ident); ok {
			c.loadIdent(id, 1)
		} else {
			c.expr(e.Arg)
		}
		c.emit(OpTypeOf, 0, 0, 0)
	case ast.TokDelete:
		c.delete(e.Arg)
	case ast.TokMinus:
		if n, ok := e.Arg.(*ast.NumberLit); ok {
			c.number(-n.Value)
			return
		}
		c.expr(e.Arg)
		c.emitFB(OpNegate, 0, 0, 0, &c.ba.NumBinaryFB)
		c.point(e.Pos)
	default:
		c.expr(e.Arg)
		switch e.Op {
		case ast.TokPlus:
			c.emit(OpToNumber, 0, 0, 0)
			c.point(e.Pos)
		case ast.TokNot:
			c.emit(OpLogicalNot, 0, 0, 0)
		case ast.TokBitNot:
			c.emitFB(OpBitwiseNot, 0, 0, 0, &c.ba.NumBinaryFB)
			c.point(e.Pos)
		case ast.TokVoid:
			c.emit(OpLdaUndefined, 0, 0, 0)
		}
	}
}

func (c *compiler) delete(e ast.Expr) {
	switch x := e.(type) {
	case *ast.Ident:
		if x.Var != nil && !x.Dynamic {
			c.emit(OpLdaFalse, 0, 0, 0)
		} else {
			c.emit(OpDeleteLookup, c.name(x.Name), 0, 0)
		}
	case *ast.OptChain:
		c.opts = append(c.opts, nil)
		c.delete(x.Expr)
		l := c.opts[len(c.opts)-1]
		c.opts = c.opts[:len(c.opts)-1]
		j := c.jump(OpJump)
		c.patchAll(l)
		c.emit(OpLdaTrue, 0, 0, 0)
		c.patch(j)
	case *ast.MemberExpr:
		if s, ok := x.Object.(*ast.SuperExpr); ok {
			c.load(s.This)
			if x.Index != nil {
				c.expr(x.Index)
			}
			c.emit(OpThrowMsg, 1, c.name("Unsupported reference to 'super'"), 0)
			return
		}
		c.expr(x.Object)
		o := c.star()
		if x.Optional {
			c.ldar(o)
			c.optional(x)
		}
		if x.Index != nil {
			c.expr(x.Index)
		}
		last := c.lastPlace()
		if x.Index != nil {
			c.emit(OpDeleteKeyedProperty, o, 0, b32(c.strict()))
		} else {
			c.emit(OpDeleteNamedProperty, o, c.name(x.Property), b32(c.strict()))
		}
		c.at(x.NamePos, x.End)
		c.placeless(last)
	default:
		c.expr(e)
		c.emit(OpLdaTrue, 0, 0, 0)
	}
}

func (c *compiler) update(e *ast.UpdateExpr, used bool) {
	n := c.nreg
	if x, ok := e.Arg.(*ast.CallExpr); ok && e.Prefix {
		c.expr(x) // the call still happens
		c.at(e.OpPos, e.OpPos)
		c.emit(OpThrowMsg, 1, c.name("Invalid left-hand side expression in prefix operation"), 0)
		return
	}
	r := c.ref(e.Arg)
	c.get(r)
	last := c.lastPlace()
	old := int32(-1)
	if used && !e.Prefix {
		c.emit(OpToNumeric, 0, 0, 0)
		c.placeless(last)
		old = c.star()
	}
	op := OpInc
	if e.Op == ast.TokDec {
		op = OpDec
	}
	c.emitFB(op, 0, 0, 0, &c.ba.NumBinaryFB)
	c.placeless(last)
	if m, ok := r.t.(*ast.MemberExpr); ok && e.Prefix && r.private {
		r.result = c.loose(m.Private)
	}
	c.storing(e.OpPos, func() { c.put(r) })
	if old >= 0 {
		c.ldar(old)
	}
	c.nreg = n
}

func (c *compiler) assign(e *ast.AssignExpr) {
	id, _ := e.Left.(*ast.Ident)
	if e.Op == ast.TokAssign {
		if id != nil {
			name := id.Name
			if id.Paren {
				name = ""
			}
			c.named(e.Right, name)
			c.storing(e.OpPos, func() { c.store(id) })
			return
		}
		if _, ok := e.Left.(*ast.MemberExpr); ok {
			r := c.ref(e.Left, e.Right)
			c.expr(e.Right)
			c.storing(e.OpPos, func() { c.put(r) })
			return
		}
		if _, ok := e.Left.(*ast.CallExpr); ok {
			c.assignTo(e.Left, false) // throws before e.Right runs
			return
		}
		c.expr(e.Right)
		c.patSrc = spanOf(e.Right, e.Pos, e.End)
		if _, ok := e.Left.(*ast.ArrayPattern); ok {
			c.patSrc = span{e.Pos, e.End, e.OpPos, iterUnnamed}
			if _, ok := e.Right.(*ast.CallExpr); ok {
				c.patSrc.kind = iterCalled
			}
		}
		c.assignTo(e.Left, false)
		return
	}
	r := c.ref(e.Left, e.Right)
	if op, ok := assignOps[e.Op]; ok {
		c.binary(op, func() int32 {
			if id != nil && id.Var != nil && !id.Check {
				return c.operand(id, e.Right)
			}
			c.get(r)
			return c.star()
		}, func() { c.get(r) }, e.Right, -1, 0)
		c.storing(e.OpPos, func() { c.put(r) })
		return
	}
	c.get(r)
	j := c.jump(logicalJump(e.Op))
	name := ""
	if id != nil && !id.Paren {
		name = id.Name
	}
	c.named(e.Right, name)
	c.storing(e.OpPos, func() { c.put(r) })
	c.patch(j)
}

func (c *compiler) yield(e *ast.YieldExpr) {
	async := c.fn.Async
	if e.Arg != nil {
		c.expr(e.Arg)
	} else {
		c.emit(OpLdaUndefined, 0, 0, 0)
	}
	giveBack := func(await bool) {
		if await {
			c.emit(OpAwait, 0, 0, 0)
		}
		if c.dbg != nil {
			defer func(at int) { c.dbg.ret = at }(c.dbg.ret)
			c.dbg.ret = nowhere
		}
		c.ret()
	}
	if !e.Delegate {
		if async {
			c.emit(OpAwait, 0, 0, 0)
		}
		j := c.jump(OpYield)
		c.point(e.Tok)
		giveBack(async)
		c.patch(j)
		return
	}
	// iterator, next, done, received value, how it was received
	it := c.regs(5)
	op := OpGetIterator
	if async {
		op = OpGetAsyncIterator
	}
	src := spanOf(e.Arg, e.Pos, e.End)
	c.emit(op, it, 1, src.kind)
	c.atSpan(src)
	c.emit(OpLdaUndefined, 0, 0, 0)
	c.emit(OpStar, it+3, 0, 0)
	c.emit(OpLdaZero, 0, 0, 0)
	c.emit(OpStar, it+4, 0, 0)
	start := c.pc()
	c.emit(OpDelegateCall, it, b32(async), 0)
	quit := c.emit(OpJumpIfToken, -1, 3, it+4)
	if async {
		c.emit(OpAwait, 0, 0, 0)
	}
	done := c.emit(OpDelegateResult, it, -1, b32(async))
	y := c.emit(OpYield, -1, it+3, b32(!async))
	c.patch(y)
	c.emit(OpJumpLoop, start, 0, 0)
	c.patch(done)
	r := c.emit(OpJumpIfToken, -1, 2, it+4)
	end := c.jump(OpJump)
	c.patch(quit)
	if async {
		c.emit(OpAwait, 0, 0, 0)
	}
	c.patch(r)
	giveBack(false)
	c.patch(end)
}

// --- Classes ---

func (c *compiler) class(e *ast.ClassExpr, name string) {
	nameKey := c.nameKey - 1
	c.nameKey = 0
	n := c.nreg
	strict := c.fn.Strict
	c.fn.Strict = true
	c.enter(e.Scope, nil)
	super := int32(-1)
	if e.Super != nil {
		c.expr(e.Super)
		super = c.star()
	}
	c.enter(e.PrivScope, nil)
	brand := e.Name
	if brand == "" {
		brand = "anonymous"
	}
	for _, v := range e.Private {
		// B: 1 for a method or accessor, 2 if it is static.
		how := int32(0)
		for _, x := range e.Members {
			if x.Key.Private != nil && x.Key.Private.Var == v && x.Kind != "field" && x.Kind != "accessor" {
				if how = 1; x.Static {
					how = 2
				}
			}
		}
		c.emit(OpNewPrivateName, c.name(v.Name), how, c.name(brand))
		c.initVar(v)
	}
	ctor := c.regs(2)
	if e.Ctor != nil {
		c.closure(e.Ctor, name)
		c.ba.SubFuncs[len(c.ba.SubFuncs)-1].Source = e.Source
	} else {
		kind := ast.FuncCtor
		d := &BytecodeArray{Name: name, Source: e.Source, IsClass: true, IsDerived: super >= 0, Strict: true, src: c.ba.src, start: int32(e.Pos), Compiled: &Compiled{}}
		if super >= 0 {
			kind = ast.FuncDerivedCtor
			d.Code = []Instruction{{Op: OpDefaultCtor, FBSlot: -1}, {Op: OpReturn, FBSlot: -1}}
			d.IgnitionOnly = true
		} else {
			d.Code = []Instruction{{Op: OpLdaUndefined, FBSlot: -1}, {Op: OpReturn, FBSlot: -1}}
		}
		_ = kind
		d.pos = []position{{0, int32(e.Pos), int32(e.Pos)}}
		if c.dbg != nil {
			if c.dbg.around == nil {
				c.dbg.around = map[*BytecodeArray]*ast.Scope{}
			}
			c.dbg.around[d] = c.scope
		}
		c.ba.SubFuncs = append(c.ba.SubFuncs, d)
		c.emit(OpCreateClosure, int32(len(c.ba.SubFuncs)-1), 0, 0)
	}
	c.emit(OpCreateClass, 0, super, ctor)
	switch s := e.Super.(type) {
	case *ast.Ident:
		c.at(s.Pos, s.Pos+len(s.Name))
	case *ast.MemberExpr:
		c.at(s.Pos, s.End)
		c.point(s.NamePos)
	}
	m := c.nreg
	for _, x := range e.Members {
		target := ctor + 1
		if x.Static {
			target = ctor
		}
		key := int32(-1)
		if x.Key.Computed != nil {
			c.beginExpr(x.Key.Computed, x.Key.ExprAt)
			c.expr(x.Key.Computed)
			c.emit(OpToKey, 0, 0, 0)
			key = c.star()
		}
		flags := int32(MethodPlain)
		switch x.Kind {
		case "field":
			if x.KeyVar != nil {
				c.initVar(x.KeyVar.Var)
			}
		case "static-block":
		case "accessor":
			c.emit(OpNewPrivateName, c.name("#accessor storage"), 0, 0)
			c.initVar(x.KeyVar.Var)
			s := c.star()
			if x.Key.Private != nil {
				c.load(x.Key.Private)
				key = c.star()
			} else if key < 0 {
				c.str(x.Key.Name)
				key = c.star()
			}
			c.emit(OpAutoAccessor, target, key, s)
		case "get", "set", "method":
			if x.Kind == "get" {
				flags = MethodGet
			} else if x.Kind == "set" {
				flags = MethodSet
			}
			if x.Key.Private != nil {
				// One function for all instances, which the fields define.
				c.load(x.Key.Private)
				key = c.star()
				c.closure(x.Fn, "")
				c.emit(OpSetFuncName, key, flags, 0)
				c.initVar(x.KeyVar.Var)
				break
			}
			if key < 0 {
				c.str(x.Key.Name)
				key = c.star()
			}
			c.closure(x.Fn, "")
			c.emit(OpDefineMethod, target, key, flags)
		}
		c.nreg = m
	}
	if e.Fields != nil {
		c.closure(e.Fields, "<instance_members_initializer>")
		c.emit(OpSetClassFields, ctor, 0, 0)
	}
	if e.NameVar != nil {
		c.ldar(ctor)
		c.initVar(e.NameVar)
	}
	if nameKey >= 0 {
		// The inferred name is visible to static initializers.
		c.ldar(ctor)
		c.emit(OpSetFuncName, nameKey, 0, 0)
	}
	if e.Statics != nil {
		c.closure(e.Statics, "<static_initializer>")
		last := c.lastPlace()
		if last < 0 {
			last = c.ba.Where(-1)
		}
		c.emit(OpRunStatics, ctor, 0, 0)
		c.placeless(last)
	}
	if e.Fields != nil || e.Statics != nil || e.NameVar == nil || !e.NameVar.Captured {
		c.dbg.loads(len(c.ba.Code))
	} else {
		c.dbg.has(len(c.ba.Code))
	}
	c.ldar(ctor)
	c.leave(e.PrivScope)
	c.leave(e.Scope)
	c.fn.Strict = strict
	c.nreg = n
}

func (c *compiler) fieldDef(d *ast.FieldDef) {
	private := int32(0)
	switch {
	case d.Key.Private != nil:
		c.load(d.Key.Private)
		private = 1
	case d.KeyRef != nil:
		c.load(d.KeyRef)
	default:
		c.str(d.Key.Name)
	}
	key := c.star()
	if d.Method != nil {
		flags := int32(MethodPlain)
		if d.Kind == "get" {
			flags = MethodGet
		} else if d.Kind == "set" {
			flags = MethodSet
		}
		c.load(d.Method)
		c.emit(OpDefinePrivateMethod, key, flags, 0)
		return
	}
	if d.Init == nil {
		c.emit(OpLdaUndefined, 0, 0, 0)
	} else {
		name := d.Key.Name
		if d.Key.Private != nil {
			name = d.Key.Private.Name
		}
		c.beginExpr(d.Init, d.InitAt)
		if ce, ok := d.Init.(*ast.ClassExpr); ok && ce.Name == "" && d.KeyRef != nil {
			c.nameKey = key + 1
			c.expr(d.Init)
		} else {
			c.named(d.Init, name)
			if d.KeyRef != nil && anonymous(d.Init) {
				c.emit(OpSetFuncName, key, 0, 0)
			}
		}
	}
	c.emit(OpDefineField, key, private, 0)
	c.at(d.Key.Pos, d.Key.Pos)
}
