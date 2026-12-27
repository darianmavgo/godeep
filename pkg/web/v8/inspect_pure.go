package v8

import (
	"errors"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Pure works out src, an expression, without running a script of the page: what
// reads variables and properties, and operators on what is no object. Others get
// V8's EvalError of a possible side effect.
func (in *Inspector) Pure(ctx Ctx, src, name string) (v V, err error) {
	defer in.contain(in.depth, &err)
	defer in.use(ctx)()
	prog, err := ast.ParseWith(src, in.parseOptions())
	if err != nil {
		var se *ast.SyntaxError
		if errors.As(err, &se) {
			se.File = name
		}
		return V{}, in.syntaxError(err, name)
	}
	for _, s := range prog.Body {
		x, ok := s.(*ast.ExprStmt)
		if !ok {
			return V{}, in.Changes()
		}
		if v, err = in.pure(ctx, x.Expr); err != nil {
			return V{}, err
		}
	}
	return v, nil
}

// Changes is V8's error of a function that may have a side effect.
func (in *Inspector) Changes() error {
	return ignition.Throw(in.Isolate, "EvalError", "Possible side-effect in debug-evaluate")
}

var errShort = errors.New("undefined at ?.")

var pureOps = map[ast.TokenKind]ignition.Opcode{
	ast.TokPlus: ignition.OpAdd, ast.TokMinus: ignition.OpSub, ast.TokStar: ignition.OpMul, ast.TokSlash: ignition.OpDiv,
	ast.TokPct: ignition.OpMod, ast.TokStarStar: ignition.OpPow, ast.TokBitAnd: ignition.OpBitwiseAnd, ast.TokBitOr: ignition.OpBitwiseOr,
	ast.TokBitXor: ignition.OpBitwiseXor, ast.TokShl: ignition.OpShiftLeft, ast.TokShr: ignition.OpShiftRight, ast.TokUShr: ignition.OpShiftRightLogical,
}

var pureTests = map[ast.TokenKind]ignition.Opcode{
	ast.TokEq: ignition.OpTestEqual, ast.TokLT: ignition.OpTestLessThan, ast.TokLE: ignition.OpTestLessThanOrEqual,
	ast.TokGT: ignition.OpTestGreaterThan, ast.TokGE: ignition.OpTestGreaterThanOrEqual,
}

func (in *Inspector) pure(ctx Ctx, e ast.Expr) (V, error) {
	switch e := e.(type) {
	case *ast.NumberLit:
		return value.NumberValue(e.Value), nil
	case *ast.StringLit:
		return value.FromString(e.Value), nil
	case *ast.BoolLit:
		return value.FromBool(e.Value), nil
	case *ast.NullLit:
		return value.Null(), nil
	case *ast.ThisExpr:
		if in.at != nil {
			return in.at.This(), nil
		}
		return in.global.Self(), nil
	case *ast.Ident:
		return in.variable(ctx, e.Name, false)
	case *ast.OptChain:
		v, err := in.pure(ctx, e.Expr)
		if err == errShort {
			return V{}, nil
		}
		return v, err
	case *ast.SeqExpr:
		var v V
		var err error
		for _, x := range e.Exprs {
			if v, err = in.pure(ctx, x); err != nil {
				break
			}
		}
		return v, err
	case *ast.TemplateLit:
		s := ""
		for i, q := range e.Quasis {
			s += q
			if i < len(e.Exprs) {
				v, err := in.pure(ctx, e.Exprs[i])
				if err != nil {
					return V{}, err
				}
				if v.IsObject() {
					return V{}, in.Changes()
				}
				t, err := ignition.ToStr(ctx, in.Isolate, v)
				if err != nil {
					return V{}, err
				}
				s += t
			}
		}
		return value.FromString(s), nil
	case *ast.MemberExpr:
		return in.member(ctx, e)
	case *ast.CondExpr:
		v, err := in.pure(ctx, e.Cond)
		if err != nil {
			return V{}, err
		}
		if v.Truthy() {
			return in.pure(ctx, e.Then)
		}
		return in.pure(ctx, e.Else)
	case *ast.LogicalExpr:
		v, err := in.pure(ctx, e.Left)
		if err != nil {
			return V{}, err
		}
		if e.Op == ast.TokAnd && !v.Truthy() || e.Op == ast.TokOr && v.Truthy() || e.Op == ast.TokNullish && !v.IsNullish() {
			return v, nil
		}
		return in.pure(ctx, e.Right)
	case *ast.UnaryExpr:
		if id, ok := e.Arg.(*ast.Ident); ok && e.Op == ast.TokTypeof {
			v, err := in.variable(ctx, id.Name, true)
			return value.FromString(v.Typeof()), err
		}
		v, err := in.pure(ctx, e.Arg)
		if err != nil {
			return V{}, err
		}
		switch e.Op {
		case ast.TokTypeof:
			return value.FromString(v.Typeof()), nil
		case ast.TokVoid:
			return V{}, nil
		case ast.TokNot:
			return value.FromBool(!v.Truthy()), nil
		}
		op, ok := map[ast.TokenKind]ignition.Opcode{ast.TokMinus: ignition.OpNegate, ast.TokPlus: ignition.OpToNumber, ast.TokBitNot: ignition.OpBitwiseNot}[e.Op]
		if !ok || v.IsObject() {
			return V{}, in.Changes()
		}
		return ignition.UnaryOp(ctx, in.Isolate, op, v)
	case *ast.BinaryExpr:
		a, err := in.pure(ctx, e.Left)
		if err != nil {
			return V{}, err
		}
		b, err := in.pure(ctx, e.Right)
		if err != nil {
			return V{}, err
		}
		objects := a.IsObject() || b.IsObject()
		if e.Op == ast.TokStrictEq || e.Op == ast.TokStrictNeq {
			return value.FromBool(value.StrictEqual(a, b) == (e.Op == ast.TokStrictEq)), nil
		}
		if objects && !(e.Op == ast.TokEq || e.Op == ast.TokNeq) || a.IsObject() != b.IsObject() && !a.IsNullish() && !b.IsNullish() {
			return V{}, in.Changes()
		}
		if op, ok := pureOps[e.Op]; ok {
			return ignition.BinaryOp(ctx, in.Isolate, op, a, b)
		}
		op, ok := pureTests[e.Op]
		if e.Op == ast.TokNeq {
			op, ok = ignition.OpTestEqual, true
		}
		if !ok {
			return V{}, in.Changes()
		}
		is, err := ignition.TestOp(ctx, in.Isolate, op, a, b)
		return value.FromBool(is != (e.Op == ast.TokNeq)), err
	}
	return V{}, in.Changes()
}

func (in *Inspector) variable(ctx Ctx, name string, typeof bool) (V, error) {
	if name == "undefined" {
		return V{}, nil
	}
	if in.at != nil {
		if v, ok, err := in.at.lookup(ctx, name); ok {
			if v.Kind() == value.KindHole {
				return V{}, ignition.HoleError(in.Isolate, name)
			}
			return v, err
		}
	}
	if c := in.cells[name]; c != nil {
		if c.V.Kind() == value.KindHole {
			return V{}, ignition.HoleError(in.Isolate, name)
		}
		return c.V, nil
	}
	v, ok, err := in.read(ctx, in.global.Self(), name)
	if err == nil && !ok && !typeof {
		return V{}, ignition.Throw(in.Isolate, "ReferenceError", "%s is not defined", name)
	}
	return v, err
}

func (in *Inspector) member(ctx Ctx, e *ast.MemberExpr) (V, error) {
	if _, ok := e.Object.(*ast.SuperExpr); ok || e.Private != nil {
		return V{}, in.Changes()
	}
	of, err := in.pure(ctx, e.Object)
	if err != nil {
		return V{}, err
	}
	if e.Optional && of.IsNullish() {
		return V{}, errShort
	}
	key := e.Property
	if e.Index != nil {
		k, err := in.pure(ctx, e.Index)
		if err != nil {
			return V{}, err
		}
		if k.IsObject() {
			return V{}, in.Changes()
		}
		if key, err = ignition.ToKey(ctx, in.Isolate, k); err != nil {
			return V{}, err
		}
	}
	if of.IsNullish() {
		return ignition.GetV(ctx, in.Isolate, of, key) // says why not
	}
	v, _, err := in.read(ctx, of, key)
	return v, err
}

// read gives the property of v named key, unless the page has a function that says it.
func (in *Inspector) read(ctx Ctx, v V, key string) (x V, ok bool, err error) {
	at := v
	switch v.Kind() {
	case value.KindString:
		if _, index := value.ParseIndex(key); index || key == "length" {
			x, err = ignition.GetV(ctx, in.Isolate, v, key)
			return x, true, err
		}
		at = in.strProto.Self()
	case value.KindNumber, value.KindSmi:
		at = in.numProto.Self()
	case value.KindBool:
		at = in.boolProto.Self()
	case value.KindBigInt:
		at = in.bigIntProto.Self()
	case value.KindSymbol:
		at = in.symProto.Self()
	}
	for at.IsObject() {
		if ofPage(at.Object(in.shapes)) {
			return V{}, false, in.Changes()
		}
		d, err := ignition.GetOwn(ctx, in.Isolate, at, key)
		if err != nil {
			return V{}, false, err
		}
		if d != nil && !d.IsAccessor() {
			return d.Value, true, nil
		}
		if d != nil {
			if !d.Get.IsCallable() {
				return V{}, true, nil
			}
			if !in.OfHost(d.Get) || in.observable(at.Object(in.shapes), key) {
				return V{}, false, in.Changes()
			}
			x, err := in.Call(ctx, d.Get, v, nil)
			return x, true, err
		}
		if at, err = ignition.GetProto(ctx, in.Isolate, at); err != nil {
			return V{}, false, err
		}
	}
	return V{}, false, nil
}
