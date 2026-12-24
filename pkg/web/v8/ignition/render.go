package ignition

import (
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/value"
)

// renderLimit is the longest text that is parsed again for a message.
const renderLimit = 4 << 10

// RenderCall writes the text of an expression as V8's CallPrinter does in
// messages such as "a.b is not a function". What that cannot print is an
// "(intermediate value)".
func RenderCall(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	if len(s) > renderLimit {
		return intermediate
	}
	e, err := ast.ParseExpr(s)
	if err != nil {
		return intermediate
	}
	if o, ok := e.(*ast.OptChain); ok {
		e = o.Expr // the call is inside the chain
	}
	var p callPrinter
	p.find(e)
	return p.String()
}

type callPrinter struct{ strings.Builder }

func (p *callPrinter) print(s ...string) {
	for _, s := range s {
		p.WriteString(s)
	}
}

func (p *callPrinter) many(n int) { p.print(strings.Repeat(intermediate, max(n, 1))) }

func (p *callPrinter) binary(op ast.TokenKind, l, r ast.Expr) {
	switch op {
	case ast.TokNeq, ast.TokStrictNeq:
		p.print("(!")
		p.binary(op-1, l, r)
		p.print(")")
		return
	}
	p.print("(")
	p.operand(op, l)
	p.print(" ", operators[op], " ")
	p.find(r)
	p.print(")")
}

// operand prints the left side of op. V8 has one node for a+b+c.
func (p *callPrinter) operand(op ast.TokenKind, e ast.Expr) {
	var l, r ast.Expr
	switch e := e.(type) {
	case *ast.BinaryExpr:
		if e.Op == op && (op < ast.TokEq || op > ast.TokGE) && op != ast.TokIn && op != ast.TokInstanceof && op != ast.TokStarStar {
			l, r = e.Left, e.Right
		}
	case *ast.LogicalExpr:
		if e.Op == op {
			l, r = e.Left, e.Right
		}
	}
	if l == nil {
		p.find(e)
		return
	}
	p.operand(op, l)
	p.print(" ", operators[op], " ")
	p.find(r)
}

func (p *callPrinter) find(e ast.Expr) {
	switch e := e.(type) {
	case *ast.Ident:
		p.print(e.Name)
	case *ast.ThisExpr:
		p.print("this")
	case *ast.NumberLit:
		p.print(value.NumberToString(e.Value))
	case *ast.StringLit:
		p.print(`"`, e.Value, `"`)
	case *ast.BoolLit:
		p.print(map[bool]string{true: "true", false: "false"}[e.Value])
	case *ast.NullLit:
		p.print("null")
	case *ast.RegExpLit:
		p.print("/", e.Pattern, "/", e.Flags)
	case *ast.TemplateLit:
		switch len(e.Exprs) {
		case 0:
			p.print(`"`, strings.Join(e.Quasis, ""), `"`)
		default:
			for _, x := range e.Exprs {
				p.find(x)
			}
		}
	case *ast.ObjectLit:
		p.print("{", strings.Repeat(intermediate, len(e.Props)), "}")
	case *ast.ArrayLit:
		p.print("[")
		for i, x := range e.Elements {
			if i > 0 {
				p.print(",")
			}
			if x != nil {
				p.find(x)
			}
		}
		p.print("]")
	case *ast.SpreadExpr:
		p.print("(...")
		p.find(e.Arg)
		p.print(")")
	case *ast.AssignExpr:
		p.find(e.Left)
	case *ast.CondExpr:
		p.many(3)
	case *ast.MemberExpr:
		p.find(e.Object)
		if e.Optional {
			p.print("?")
		}
		name := e.Property
		s, str := e.Index.(*ast.StringLit)
		if str {
			name = s.Value
		}
		switch {
		case e.Private != nil:
			if e.Optional {
				p.print(".")
			}
			p.print("[", e.Private.Name, "]")
		case e.Index == nil || str:
			p.print(".", name)
		default:
			if e.Optional {
				p.print(".")
			}
			p.print("[")
			p.find(e.Index)
			p.print("]")
		}
	case *ast.CallExpr:
		if _, ok := e.Callee.(*ast.SuperExpr); ok {
			p.print("super")
		} else {
			p.find(e.Callee)
		}
		p.print("(...)")
	case *ast.TaggedTemplate:
		p.find(e.Tag)
		p.print("(...)")
	case *ast.ImportCall:
		p.print("import")
		if e.Phase != "" {
			p.print(".", e.Phase)
		}
		p.print("(")
		p.find(e.Arg)
		if e.Options != nil {
			p.print(", ")
			p.find(e.Options)
		}
		p.print(")")
	case *ast.UnaryExpr:
		n, num := e.Arg.(*ast.NumberLit)
		if num && e.Op == ast.TokMinus {
			p.print(value.NumberToString(-n.Value))
			return
		}
		p.print("(", operators[e.Op])
		if e.Op == ast.TokDelete || e.Op == ast.TokTypeof || e.Op == ast.TokVoid {
			p.print(" ")
		}
		p.find(e.Arg)
		p.print(")")
	case *ast.UpdateExpr:
		p.print("(")
		if e.Prefix {
			p.print(operators[e.Op])
		}
		p.find(e.Arg)
		if !e.Prefix {
			p.print(operators[e.Op])
		}
		p.print(")")
	case *ast.BinaryExpr:
		p.binary(e.Op, e.Left, e.Right)
	case *ast.LogicalExpr:
		p.binary(e.Op, e.Left, e.Right)
	case *ast.SeqExpr:
		p.print("(")
		for i, x := range e.Exprs {
			if i > 0 {
				p.print(" , ")
			}
			p.find(x)
		}
		p.print(")")
	default:
		p.print(intermediate)
	}
}

var operators = map[ast.TokenKind]string{
	ast.TokPlus: "+", ast.TokMinus: "-", ast.TokStar: "*", ast.TokStarStar: "**", ast.TokSlash: "/", ast.TokPct: "%",
	ast.TokInc: "++", ast.TokDec: "--", ast.TokBitAnd: "&", ast.TokBitOr: "|", ast.TokBitXor: "^", ast.TokBitNot: "~",
	ast.TokShl: "<<", ast.TokShr: ">>", ast.TokUShr: ">>>", ast.TokNot: "!", ast.TokAnd: "&&", ast.TokOr: "||",
	ast.TokNullish: "??", ast.TokEq: "==", ast.TokStrictEq: "===", ast.TokLT: "<", ast.TokLE: "<=", ast.TokGT: ">",
	ast.TokGE: ">=", ast.TokTypeof: "typeof", ast.TokVoid: "void", ast.TokDelete: "delete", ast.TokIn: "in",
	ast.TokInstanceof: "instanceof",
}

// What an instruction that gets an iterator knows of the text at its place.
const (
	iterText    = 0 // the text is the iterable
	iterCall    = 1 // the text is a function whose result is the iterable
	iterUnnamed = 2 // the text is no help to a reader
	iterFor     = 3 // what a loop takes apart
	iterCalled  = 4 // iterUnnamed, but iterCall if there is no such function
	iterPart    = 5 // the text is what the iterable is a property of
	iterPartFor = 6 // iterPart of what a loop takes apart
)

// callSiteOf describes a value that has no text, as BuildDefaultCallSite.
func callSiteOf(v V) string {
	s := v.Typeof()
	switch v.Kind() {
	case value.KindString:
		t := v.Str()
		if value.UTF16Len(t) > 100 {
			t = value.UTF16Slice(t, 0, 100)
		}
		s += ` "` + t + `"`
	case value.KindNull, value.KindBool:
		s += " " + v.ToString()
	case value.KindSmi, value.KindNumber:
		s += " " + v.ToString()
	}
	return s
}

// notIterable is the error for a v that has no iterator. s is its text.
func notIterable(h Host, v V, s string) error {
	if s == "" {
		return Throw(h, "TypeError", "%s is not iterable (cannot read property Symbol(Symbol.iterator))", callSiteOf(v))
	}
	return Throw(h, "TypeError", "%s is not iterable", s)
}

// noIterator is notIterable for the instruction that f is at.
func (f *frame) noIterator(h Host, v V, async bool) error {
	ins := &f.ba.Code[f.pcNow()]
	s, kind := f.source(), ins.C
	if ins.Op == OpArraySpread {
		kind = ins.B
		if ins.C == 1 { // the last argument of a call
			if s == "" {
				s = callSiteOf(v)
			}
			if !v.IsNullish() {
				return Throw(h, "TypeError", "Spread syntax requires ...iterable[Symbol.iterator] to be a function")
			}
			return Throw(h, "TypeError", "%s is not iterable (cannot read property %s)", s, v.ToString())
		}
	}
	if kind == iterFor {
		s = ".for"
	}
	if kind == iterPart || kind == iterPartFor {
		if s == "" {
			s = callSiteOf(v)
		}
		if kind == iterPartFor {
			s = ".for"
		}
		if v.IsNullish() {
			return Throw(h, "TypeError", "Cannot destructure property 'Symbol(Symbol.iterator)' of '%s' as it is %s.", s, v.ToString())
		}
		return Throw(h, "TypeError", "%s is not iterable (cannot read property Symbol(Symbol.iterator))", s)
	}
	if kind == iterUnnamed || kind == iterCalled {
		s = ""
	}
	what := "iterable"
	if async {
		what = "async iterable"
	}
	switch {
	case s == "" && async:
		return Throw(h, "TypeError", "%s is not async iterable", callSiteOf(v))
	case s == "":
		return notIterable(h, v, "")
	}
	if ins.Op != OpArraySpread && ins.B == 1 {
		s = "yield* " + s
	}
	if kind == iterCall {
		return Throw(h, "TypeError", "%s is not a function or its return value is not %s", s, what)
	}
	return Throw(h, "TypeError", "%s is not %s", s, what)
}

func (f *frame) notCallable(h Host, v V) error {
	s := f.source()
	if s == "" {
		s = callSiteOf(v)
	}
	// The place of a call that something iterates over is also that of the
	// iterable.
	pc := f.pcNow() + 1
	for pc < len(f.ba.Code) && f.ba.Code[pc].Op == OpStar {
		pc++
	}
	if pc < len(f.ba.Code) {
		switch n := &f.ba.Code[pc]; {
		case n.Op == OpGetIterator && (n.C == iterCall || n.C == iterCalled), n.Op == OpArraySpread && n.B == iterCall:
			return Throw(h, "TypeError", "%s is not a function or its return value is not iterable", s)
		case n.Op == OpGetAsyncIterator && n.C == iterCall:
			return Throw(h, "TypeError", "%s is not a function or its return value is not async iterable", s)
		}
	}
	return Throw(h, "TypeError", "%s is not a function", s)
}

func (f *frame) notConstructor(h Host, v V) error {
	s := f.source()
	if s == "" {
		s = callSiteOf(v)
	}
	return Throw(h, "TypeError", "%s is not a constructor", s)
}
