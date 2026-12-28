package ast

import (
	"fmt"
	"godeep/pkg/web/v8/value"
	"strings"
)

// Options says what surrounds the source being parsed.
type Options struct {
	Eval               bool // eval code; its var declarations belong to the caller
	Strict             bool
	Function           bool // inside a function: new.target is allowed
	SuperProp          bool
	SuperCall          bool
	NoArgs             bool     // in a class field initializer: arguments is an error
	paramsEnd          int      // where the parameters for the Function constructor end, or 0
	PrivateEnv         bool     // private names may come from outside
	Private            []string // the names that may, if known
	ExperimentalRegexp bool     // V8's experimental regexp l flag
	NestLimit          int      // parser nesting; 0 means 3000
	Blocks             bool     // keep Program.Blocks
	Hide               bool     // a host script: properties with names such as _x are hidden
	Paused             bool     // eval code typed in the tools where a function has stopped
	Meta               bool     // import.meta is allowed, as such code may have it in a module
	Repl               bool     // typed at a console: await is allowed, and makes Program.Async true
}

// CheckRegExp, when set, reports an error in a regular expression literal.
var CheckRegExp func(pattern, flags string) error

// CheckExperimentalRegExp is CheckRegExp when the experimental l flag is allowed.
var CheckExperimentalRegExp func(pattern, flags string) error

// Parse parses a script.
func Parse(src string) (*Program, error) { return ParseWith(src, Options{}) }

// ParseWith parses a script or eval code and resolves its identifiers.
func ParseWith(src string, opt Options) (prog *Program, err error) { return parse(src, opt, nil) }

func parse(src string, opt Options, module *Module) (prog *Program, err error) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			prog, err = nil, se
		}
	}()
	nest := opt.NestLimit
	if nest <= 0 {
		nest = 3000
	}
	p := &parser{lex: NewLexer(src), src: src, cover: -1, dup: -1, module: module, eval: opt.Eval, experimentalRegexp: opt.ExperimentalRegexp, nestLimit: nest, hide: opt.Hide}
	p.fn = &fnState{strict: opt.Strict, isFn: opt.Function, superProp: opt.SuperProp, superCall: opt.SuperCall, noArgs: opt.NoArgs}
	p.private, p.paramsEnd = opt.PrivateEnv || opt.Repl, opt.paramsEnd
	p.meta, p.paused = opt.Meta, opt.Paused
	if opt.Blocks {
		p.blocks = &Blocks{}
	}
	if module != nil {
		p.lex.html = false
		p.fn.async = true
	}
	if opt.Repl {
		p.repl, p.fn.async = true, true
	}
	p.next()
	prog = &Program{Src: src, Module: module, Blocks: p.blocks}
	prog.Body = p.body(TokEOF)
	prog.Strict, prog.Async = p.fn.strict, p.async
	resolve(prog, opt, p)
	return prog, nil
}

// ParseFunction parses the parts given to the Function constructor.
func ParseFunction(params, body string, async, generator bool) (*Program, error) {
	return ParseFunctionWith(params, body, async, generator, Options{})
}

// ParseFunctionWith is ParseFunction with the options of the surrounding code.
func ParseFunctionWith(params, body string, async, generator bool, opt Options) (*Program, error) {
	head := "function"
	if async {
		head = "async function"
	}
	if generator {
		head += "*"
	}
	// The parts must be valid on their own, so that "*/" or ")" tricks fail.
	parse := func(params, body string) (*Program, error) {
		src := "(" + head + " anonymous(" + params + "\n"
		end := len(src)
		src += ") {\n" + body + "\n})"
		prog, err := ParseWith(src, Options{ExperimentalRegexp: opt.ExperimentalRegexp, NestLimit: opt.NestLimit, paramsEnd: end})
		if err != nil {
			return nil, err
		}
		if len(prog.Body) == 1 {
			if s, ok := prog.Body[0].(*ExprStmt); ok {
				if f, ok := s.Expr.(*FuncExpr); ok && f.Fn.Pos == 1 && f.Fn.End == len(src)-1 {
					return prog, nil
				}
			}
		}
		return nil, &SyntaxError{Kind: "SyntaxError", Msg: "Single function literal required", Line: 1 + strings.Count(src, "\n"), Col: 2}
	}
	prog, err := parse(params, body)
	if err != nil {
		return nil, err
	}
	if _, err := parse("", body); err != nil {
		return nil, err
	}
	if _, err := parse(params, ""); err != nil {
		return nil, err
	}
	return prog, nil
}

type fnState struct {
	up                             *fnState
	strict, async, generator, isFn bool
	arrow                          bool
	superProp, superCall           bool
	noArgs                         bool
	static                         bool // in a class static block: await is reserved
	useStrict                      bool // the body has a "use strict" directive
	strictPos                      int  // where that is
	labels                         []label
	loops, switches                int
	nest                           int  // blocks around the statement
	params                         bool // parsing the parameters
}

type label struct {
	name string
	loop bool
}

type parser struct {
	hide               bool // see Options.Hide
	lex                *Lexer
	experimentalRegexp bool
	src                string
	cur                Token
	prevPos, prevEnd   int // where the token before cur starts and ends
	fn                 *fnState
	cover              int // position of a {a = 1} not yet turned into a pattern, or -1
	dup                int // the value of cover that stands for a second __proto__
	arrowAt            int // where the innermost assignment expression starts
	depth              int
	nestLimit          int
	noIn               bool
	module             *Module // nil in a script
	repl, async        bool    // see Options.Repl
	meta, paused       bool    // see Options.Meta and Options.Paused
	awaitAt            int     // the last place where await was read as a name, plus one; 0 if none
	eval               bool    // eval code
	names              int     // about how many names were read
	private            bool    // in a class, or in code that may be in one
	paramsEnd          int     // see Options
	blocks             *Blocks // nil if nobody wants them
	inner              int     // functions and calls of eval so far, for blocks
}

func (p *parser) next() Token {
	t := p.cur
	p.prevPos, p.prevEnd = t.Pos, t.End
	p.cur = p.lex.Next()
	return t
}

// peek returns the token after cur without consuming anything.
func (p *parser) peek() Token {
	pos := p.lex.pos
	defer func() { p.lex.pos = pos }()
	return p.lex.Next()
}

// peek2 returns the token after peek without consuming anything.
func (p *parser) peek2() Token {
	pos := p.lex.pos
	defer func() { p.lex.pos = pos }()
	p.lex.Next()
	return p.lex.Next()
}

func (p *parser) fail(pos int, format string, a ...any) {
	p.lex.fail(pos, fmt.Sprintf(format, a...))
}

func (p *parser) unexpected(t Token) {
	switch t.Kind {
	case TokEOF:
		p.fail(t.Pos, "Unexpected end of input")
	case TokPrivate:
		p.fail(t.Pos, "Unexpected identifier '%s'", t.Lit)
	case TokIdent:
		if p.fn.strict && strictReserved[t.Lit] {
			p.fail(t.Pos, "Unexpected strict mode reserved word")
		}
		p.fail(t.Pos, "Unexpected identifier '%s'", t.Lit)
	case TokNumber, TokBigInt:
		p.fail(t.Pos, "Unexpected number")
	case TokString:
		p.fail(t.Pos, "Unexpected string")
	case TokTemplate, TokTemplateHead:
		p.fail(t.Pos, "Unexpected template string")
	case TokEnum:
		p.fail(t.Pos, "Unexpected reserved word")
	}
	if t.Escaped {
		p.fail(t.Pos, "Keyword must not contain escaped characters")
	}
	p.fail(t.Pos, "Unexpected token '%s'", t.Lit)
}

func (p *parser) is(k TokenKind) bool { return p.cur.Kind == k }

func (p *parser) eat(k TokenKind) bool {
	if p.cur.Kind == k {
		p.next()
		return true
	}
	return false
}

func (p *parser) expect(k TokenKind) Token {
	if p.cur.Kind != k || (p.cur.Escaped && k >= TokVar) {
		p.unexpected(p.cur)
	}
	return p.next()
}

// word reports whether cur is the contextual keyword s.
func (p *parser) word(s string) bool {
	return p.cur.Kind == TokIdent && !p.cur.Escaped && p.cur.Lit == s
}

func (p *parser) semi() {
	if p.eat(TokSemicolon) || p.is(TokRBrace) || p.is(TokEOF) || p.cur.NewlineBefore {
		return
	}
	if !p.fn.async && p.src[p.prevPos:p.prevEnd] == "await" && !p.is(TokIllegal) {
		if p.paused {
			p.fail(p.prevPos, "await can not be used when evaluating code while paused in the debugger")
		}
		p.fail(p.prevPos, "await is only valid in async functions and the top level bodies of modules")
	}
	p.unexpected(p.cur)
}

func (p *parser) enter() {
	limit := p.nestLimit
	if limit <= 0 {
		limit = 3000
	}
	if p.depth++; p.depth > limit {
		panic(&SyntaxError{Kind: "RangeError", Msg: "Maximum call stack size exceeded", Line: 1})
	}
}

var strictReserved = map[string]bool{"implements": true, "interface": true, "let": true, "package": true, "private": true,
	"protected": true, "public": true, "static": true, "yield": true}

// bindingName checks that t can be used as an identifier here.
func (p *parser) identName(t Token) string {
	if t.Kind != TokIdent {
		p.unexpected(t)
	}
	switch {
	case p.fn.strict && strictReserved[t.Lit]:
		p.unexpected(t)
	case t.Lit == "yield" && p.fn.generator:
		p.fail(t.Pos, "Unexpected identifier 'yield'")
	case t.Lit == "await" && (p.fn.async || p.fn.static || p.module != nil):
		p.fail(t.Pos, "Unexpected reserved word")
	case t.Lit == "await":
		p.awaitAt = t.Pos + 1
	}
	return t.Lit
}

func (p *parser) bindingIdent() *Ident {
	t := p.next()
	n := p.identName(t)
	if p.fn.strict && (n == "eval" || n == "arguments") {
		p.fail(t.Pos, "Unexpected eval or arguments in strict mode")
	}
	p.names++
	return &Ident{Name: n, Pos: t.Pos}
}

func (p *parser) checkOctal(t Token) {
	if t.Octal && p.fn.strict {
		if t.Kind == TokString {
			if t.Octal89 {
				p.fail(t.OctalPos, "\\8 and \\9 are not allowed in strict mode.")
			}
			p.fail(t.OctalPos, "Octal escape sequences are not allowed in strict mode.")
		}
		if s := p.src[t.Pos:t.End]; strings.ContainsAny(s, "89") {
			p.fail(t.Pos, "Decimals with leading zeros are not allowed in strict mode.")
		}
		p.fail(t.Pos, "Octal literals are not allowed in strict mode.")
	}
}

// --- Statements ---

// body parses statements up to end, handling the directive prologue.
func (p *parser) body(end TokenKind) []Stmt {
	return p.bodyFrom(end, p.directivePrologue(end))
}

func (p *parser) bodyFrom(end TokenKind, out []Stmt) []Stmt {
	for !p.is(end) {
		s := Stmt(nil)
		if p.module != nil && p.fn.up == nil {
			s = p.moduleItem()
		} else {
			s = p.stmt(true)
		}
		if s != nil {
			out = append(out, s)
		}
	}
	return out
}

// directivePrologue consumes leading string-literal directives and notes "use strict".
func (p *parser) directivePrologue(end TokenKind) []Stmt {
	var out []Stmt
	octal := Token{}
	for !p.is(end) && p.is(TokString) {
		t := p.cur
		n := p.peek()
		if !(n.Kind == TokSemicolon || n.Kind == TokRBrace || n.Kind == TokEOF ||
			(n.NewlineBefore && !continuesExpr(n.Kind))) {
			break
		}
		if t.Octal && octal.Kind == 0 {
			octal = t
		}
		if raw := p.src[t.Pos+1 : t.End-1]; raw == "use strict" {
			p.fn.strict = true
			p.fn.useStrict, p.fn.strictPos = true, t.Pos
			if octal.Kind != 0 {
				p.checkOctal(octal)
			}
			if n := p.peek(); n.Octal {
				p.checkOctal(n)
			}
		}
		if s := p.stmt(true); s != nil {
			out = append(out, s)
		}
	}
	return out
}

// awaits notes an await, which at the top level makes the module async.
func (p *parser) awaits() {
	if p.module != nil && p.fn.up == nil {
		p.module.Async = true
	}
	if p.repl && p.fn.up == nil {
		p.async = true
	}
}

func continuesExpr(k TokenKind) bool {
	return k == TokDot || k == TokLParen || k == TokLBracket || k == TokComma || k == TokQuestion || k == TokOptChain ||
		k == TokTemplate || k == TokTemplateHead || k == TokIn || k == TokInstanceof || (k >= TokAssign && k <= TokGE && k != TokInc && k != TokDec && k != TokNot && k != TokBitNot)
}

func (p *parser) checkCover() {
	if p.cover >= 0 {
		if p.cover == p.dup {
			p.fail(p.cover, "Duplicate __proto__ fields are not allowed in object literals")
		}
		p.fail(p.cover, "Invalid shorthand property initializer")
	}
}

// letDecl reports whether the identifier let at cur starts a declaration.
func (p *parser) letDecl() bool {
	if !p.word("let") {
		return false
	}
	n := p.peek()
	return n.Kind == TokIdent || n.Kind == TokLBracket || n.Kind == TokLBrace || (n.Kind == TokEnum)
}

// using reports whether cur starts a using declaration: 1, or 2 for await using.
func (p *parser) using(head bool) int {
	pos, cur, prev := p.lex.pos, p.cur, p.prevEnd
	defer func() { p.lex.pos, p.cur, p.prevEnd = pos, cur, prev }()
	n := 1
	if p.word("await") && p.fn.async {
		if p.next(); p.cur.NewlineBefore {
			return 0
		}
		n = 2
	}
	if !p.word("using") {
		return 0
	}
	p.next()
	if !p.is(TokIdent) || p.cur.NewlineBefore {
		return 0
	}
	if head && n == 1 && p.word("of") {
		if k := p.peek().Kind; k != TokAssign && k != TokSemicolon && k != TokComma {
			return 0
		}
	}
	return n
}

// usingDecls parses the declarations after using.
func (p *parser) usingDecls(kind int, head bool) *VarDeclList {
	if kind == 2 {
		p.awaits()
		p.next()
	}
	p.next()
	l := &VarDeclList{Kind: TokConst, Using: kind}
	for {
		pos := p.cur.Pos
		id := p.bindingIdent()
		if id.Name == "let" {
			p.fail(pos, "let is disallowed as a lexically bound name")
		}
		d := &VarDecl{Target: id, Pos: pos}
		if p.eat(TokAssign) {
			d.Pos = p.cur.Pos
			d.Init = p.assign()
			d.End = p.prevEnd
			p.checkCover()
		} else if !head || len(l.Decls) > 0 || !(p.is(TokIn) || p.word("of")) {
			p.fail(pos, "Missing initializer in using declaration")
		}
		l.Decls = append(l.Decls, d)
		if !p.eat(TokComma) {
			return l
		}
	}
}

// stmt parses a statement; decl says declarations are allowed too.
func (p *parser) stmt(decl bool) Stmt {
	p.enter()
	defer func() { p.depth-- }()
	t := p.cur
	if t.Escaped && t.Kind >= TokVar {
		p.unexpected(t)
	}
	switch t.Kind {
	case TokLBrace:
		return p.block()
	case TokSemicolon:
		p.next()
		return nil
	case TokVar:
		s := p.varDecls(TokVar)
		p.semi()
		return s
	case TokConst:
		if !decl {
			p.unexpected(t)
		}
		s := p.varDecls(TokConst)
		p.semi()
		return s
	case TokFunction:
		if !decl {
			if p.fn.strict {
				p.fail(t.Pos, "In strict mode code, functions can only be declared at top level or inside a block.")
			}
			p.fail(t.Pos, "In non-strict mode code, functions can only be declared at top level, inside a block, or as the body of an if statement.")
		}
		return p.funcDecl(false)
	case TokClass:
		if !decl {
			p.unexpected(t)
		}
		c := p.class(true)
		return &ClassDecl{Id: &Ident{Name: c.Name, Pos: t.Pos}, Class: c}
	case TokIf:
		p.next()
		cond := p.paren()
		at := p.cur.Pos
		s := &IfStmt{Cond: cond, Then: p.ifBody(), Pos: t.Pos}
		b := Block{Then: p.since(at)}
		if p.eat(TokElse) {
			s.Else = p.ifBody()
			b.Else = p.since(b.Then.To)
		}
		b.Next = p.prevEnd
		p.mark(s, b)
		return s
	case TokReturn:
		if !p.fn.isFn || p.fn.up == nil {
			p.fail(t.Pos, "Illegal return statement")
		}
		p.next()
		s := &ReturnStmt{Pos: t.Pos}
		if !p.is(TokSemicolon) && !p.is(TokRBrace) && !p.is(TokEOF) && !p.cur.NewlineBefore {
			s.Arg = p.expr()
		}
		p.semi()
		s.End = p.prevEnd
		p.mark(s, Block{Next: s.End})
		return s
	case TokWhile:
		p.next()
		at := p.peek().Pos
		cond := p.paren()
		s := &WhileStmt{Cond: cond, Pos: at}
		s.Body = p.loopBody(s)
		return s
	case TokDo:
		p.next()
		s := &DoWhileStmt{}
		s.Body = p.loopBody(s)
		p.expect(TokWhile)
		s.Pos = p.peek().Pos
		s.Cond = p.paren()
		p.eat(TokSemicolon)
		return s
	case TokFor:
		return p.forStmt()
	case TokBreak, TokContinue:
		p.next()
		name := ""
		if p.is(TokIdent) && !p.cur.NewlineBefore {
			lt := p.next()
			name = lt.Lit
			var found *label
			for i := range p.fn.labels {
				if p.fn.labels[i].name == name {
					found = &p.fn.labels[i]
				}
			}
			if found == nil {
				p.fail(lt.Pos, "Undefined label '%s'", name)
			}
			if t.Kind == TokContinue && !found.loop {
				p.fail(lt.Pos, "Illegal continue statement: '%s' does not denote an iteration statement", name)
			}
		} else if t.Kind == TokBreak && p.fn.loops+p.fn.switches == 0 {
			p.fail(t.Pos, "Illegal break statement")
		}
		if t.Kind == TokContinue && p.fn.loops == 0 {
			p.fail(t.Pos, "Illegal continue statement: no surrounding iteration statement")
		}
		p.semi()
		if t.Kind == TokBreak {
			s := &BreakStmt{Label: name, Pos: t.Pos}
			p.mark(s, Block{Next: p.prevEnd})
			return s
		}
		s := &ContinueStmt{Label: name, Pos: t.Pos}
		p.mark(s, Block{Next: p.prevEnd})
		return s
	case TokSwitch:
		return p.switchStmt()
	case TokWith:
		if p.fn.strict {
			p.fail(t.Pos, "Strict mode code may not include a with statement")
		}
		p.next()
		obj := p.paren()
		s := &WithStmt{Object: obj, Pos: t.Pos, From: p.prevPos}
		s.Body = p.stmt(false)
		s.To = p.prevEnd
		return s
	case TokTry:
		return p.tryStmt()
	case TokThrow:
		p.next()
		if p.cur.NewlineBefore {
			p.fail(t.Pos, "Illegal newline after throw")
		}
		s := &ThrowStmt{Arg: p.expr(), Pos: t.Pos}
		p.semi()
		p.mark(s, Block{Next: p.prevEnd})
		return s
	case TokDebugger:
		p.next()
		p.semi()
		return &DebuggerStmt{Pos: t.Pos}
	case TokImport:
		if n := p.peek(); n.Kind != TokLParen && n.Kind != TokDot {
			if p.module != nil {
				p.unexpected(n)
			}
			p.fail(t.Pos, "Cannot use import statement outside a module")
		}
	case TokIdent:
		if t.Lit == "let" && !t.Escaped {
			if decl && p.letDecl() {
				s := p.varDecls(TokLet)
				p.semi()
				return s
			}
			if n := p.peek(); !decl && (n.Kind == TokLBracket || !n.NewlineBefore && (n.Kind == TokLBrace || n.Kind == TokIdent)) {
				p.fail(t.Pos, "Lexical declaration cannot appear in a single-statement context")
			}
		}
		if decl && (t.Lit == "using" || t.Lit == "await") && (p.fn.up != nil || p.fn.nest > 0 || p.module != nil) {
			if k := p.using(false); k != 0 {
				s := p.usingDecls(k, false)
				p.semi()
				return s
			}
		}
		if t.Lit == "async" && !t.Escaped {
			if n := p.peek(); n.Kind == TokFunction && !n.NewlineBefore {
				if !decl {
					p.fail(t.Pos, "Async functions can only be declared at the top level or inside a block.")
				}
				return p.funcDecl(true)
			}
		}
		if p.peek().Kind == TokColon {
			return p.labeled(decl)
		}
	}
	e := p.expr()
	p.semi()
	return &ExprStmt{Expr: e, Pos: t.Pos}
}

func (p *parser) labeled(decl bool) Stmt {
	t := p.next()
	p.identName(t)
	p.next()
	for _, l := range p.fn.labels {
		if l.name == t.Lit {
			p.fail(t.Pos, "Label '%s' has already been declared", t.Lit)
		}
	}
	loop := false
	// Look through further labels for the statement this one names.
	pos, cur := p.lex.pos, p.cur
	for p.is(TokIdent) && p.peek().Kind == TokColon {
		p.next()
		p.next()
	}
	loop = p.is(TokFor) || p.is(TokWhile) || p.is(TokDo)
	p.lex.pos, p.cur = pos, cur
	p.fn.labels = append(p.fn.labels, label{t.Lit, loop})
	var body Stmt
	if p.is(TokFunction) && !p.fn.strict {
		if n := p.peek(); n.Kind == TokStar {
			p.fail(n.Pos, "Generators can only be declared at the top level or inside a block.")
		}
		if !decl {
			p.stmt(false)
		}
		body = p.funcDecl(false)
	} else if p.is(TokIdent) && p.peek().Kind == TokColon {
		body = p.labeled(decl)
	} else {
		body = p.stmt(false)
	}
	p.fn.labels = p.fn.labels[:len(p.fn.labels)-1]
	return &LabeledStmt{Label: t.Lit, Body: body}
}

func (p *parser) ifBody() Stmt {
	if p.is(TokFunction) && !p.fn.strict {
		if n := p.peek(); n.Kind == TokStar {
			p.fail(n.Pos, "Generators can only be declared at the top level or inside a block.")
		}
		// Annex B: as if in a block.
		return &BlockStmt{Body: []Stmt{p.funcDecl(false)}}
	}
	return p.stmt(false)
}

// loopBody parses the body of loop.
func (p *parser) loopBody(loop Stmt) Stmt {
	p.fn.loops++
	at := p.cur.Pos
	s := p.stmt(false)
	p.fn.loops--
	p.mark(loop, Block{Then: p.since(at), Next: p.prevEnd})
	return s
}

func (p *parser) paren() Expr {
	p.expect(TokLParen)
	noIn := p.noIn
	p.noIn = false
	e := p.expr()
	p.noIn = noIn
	p.expect(TokRParen)
	return e
}

func (p *parser) block() *BlockStmt {
	p.expect(TokLBrace)
	b := &BlockStmt{Pos: p.prevPos}
	p.fn.nest++
	for !p.is(TokRBrace) {
		if s := p.stmt(true); s != nil {
			b.Body = append(b.Body, s)
		}
	}
	p.fn.nest--
	b.End = p.cur.End
	p.next()
	return b
}

func (p *parser) varDecls(kind TokenKind) *VarDeclList {
	p.next()
	l := &VarDeclList{Kind: kind}
	for {
		l.Decls = append(l.Decls, p.declarator(kind, false))
		if !p.eat(TokComma) {
			return l
		}
	}
}

// declarator parses one binding. In a for head a missing initializer is
// accepted; the caller checks it.
func (p *parser) declarator(kind TokenKind, head bool) *VarDecl {
	pos := p.cur.Pos
	d := &VarDecl{Target: p.bindingTarget(false)}
	d.last = p.prevPos
	if kind != TokVar {
		boundNames(d.Target, func(id *Ident) {
			if id.Name == "let" {
				p.fail(id.Pos, "let is disallowed as a lexically bound name")
			}
		})
	}
	if p.eat(TokAssign) {
		d.Pos = p.cur.Pos
		d.Init = p.assign()
		d.End = p.prevEnd
		p.checkCover()
	} else if !head {
		p.needInit(d, kind, pos)
	}
	return d
}

func (p *parser) needInit(d *VarDecl, kind TokenKind, pos int) {
	if _, simple := d.Target.(*Ident); d.Init != nil {
		return
	} else if !simple {
		p.fail(pos, "Missing initializer in destructuring declaration")
	} else if kind == TokConst {
		p.fail(pos, "Missing initializer in const declaration")
	}
}

// bindingTarget parses what is declared; inner says that it is in a pattern,
// where V8 has parsed an expression before it knows better.
func (p *parser) bindingTarget(inner bool) Expr {
	switch p.cur.Kind {
	case TokNumber, TokString, TokBigInt, TokTrue, TokFalse, TokNull, TokThis:
		if inner {
			p.fail(p.cur.Pos, "Invalid destructuring assignment target")
		}
	case TokLBracket:
		ap := &ArrayPattern{Pos: p.cur.Pos}
		p.next()
		for !p.is(TokRBracket) {
			if p.eat(TokComma) {
				ap.Elements = append(ap.Elements, nil)
				continue
			}
			if p.eat(TokSpread) {
				ap.Rest = p.bindingTarget(true)
				if p.is(TokComma) {
					p.fail(p.cur.Pos, "Rest element must be last element")
				}
				break
			}
			ap.Elements = append(ap.Elements, p.bindingElement(true))
			if !p.eat(TokComma) {
				break
			}
		}
		p.expect(TokRBracket)
		return ap
	case TokLBrace:
		op := &ObjectPattern{Pos: p.cur.Pos}
		p.next()
		for !p.is(TokRBrace) {
			if p.eat(TokSpread) {
				if p.is(TokLBrace) || p.is(TokLBracket) {
					p.fail(p.cur.Pos, "`...` must be followed by an identifier in declaration contexts")
				}
				op.Rest = p.bindingIdent()
				if p.is(TokComma) {
					p.fail(p.cur.Pos, "Rest element must be last element")
				}
				break
			}
			t := p.cur
			key := p.propKey(false)
			var v Expr
			if p.eat(TokColon) {
				v = p.bindingElement(true)
			} else {
				if t.Kind != TokIdent || key.Computed != nil {
					p.unexpected(t)
				}
				n := p.identName(t)
				if p.fn.strict && (n == "eval" || n == "arguments") {
					p.fail(t.Pos, "Unexpected eval or arguments in strict mode")
				}
				v = &Ident{Name: n, Pos: t.Pos}
				if p.eat(TokAssign) {
					at := p.cur.Pos
					v = &AssignPattern{Left: v, Right: p.assignIn(), Pos: at}
					v.(*AssignPattern).End = p.prevEnd
				}
			}
			op.Props = append(op.Props, ObjectPatternProp{Key: key, Value: v})
			if !p.eat(TokComma) {
				break
			}
		}
		p.expect(TokRBrace)
		return op
	}
	id := p.bindingIdent()
	if inner && (p.is(TokDot) || p.is(TokLBracket) || p.is(TokOptChain) || p.is(TokLParen) || p.is(TokTemplate) || p.is(TokTemplateHead)) {
		e := p.tail(id, id.Pos, true)
		p.rejectDeclTarget(e)
		return e
	}
	return id
}

// rejectDeclTarget reports member, call and optional-chain targets in a
// declaration or formal parameter list.
func (p *parser) rejectDeclTarget(e Expr) {
	switch e := e.(type) {
	case *MemberExpr:
		if e.Optional {
			p.fail(e.Pos, "Invalid destructuring assignment target")
		}
		p.fail(e.Pos, "Illegal property in declaration context")
	case *OptChain:
		p.fail(p.cur.Pos, "Invalid destructuring assignment target")
	case *CallExpr:
		p.fail(e.Pos, "Invalid destructuring assignment target")
	case *TaggedTemplate:
		p.fail(e.Pos, "Invalid destructuring assignment target")
	}
}

func (p *parser) bindingElement(inner bool) Expr {
	if p.word("await") && p.fn.async && !p.fn.params {
		switch p.peek().Kind {
		case TokRBracket, TokRBrace, TokComma, TokAssign:
		default:
			p.fail(p.cur.Pos, "Invalid destructuring assignment target")
		}
	}
	t := p.bindingTarget(inner)
	if p.eat(TokAssign) {
		a := &AssignPattern{Left: t, Pos: p.cur.Pos}
		a.Right, a.End = p.assignIn(), p.prevEnd
		return a
	}
	return t
}

// assignIn is assign with the in operator allowed.
func (p *parser) assignIn() Expr {
	noIn := p.noIn
	p.noIn = false
	e := p.assign()
	p.checkCover()
	p.noIn = noIn
	return e
}

func (p *parser) forStmt() Stmt {
	p.next()
	inner := p.inner
	await := false
	if p.word("await") {
		if !p.fn.async {
			p.fail(p.cur.Pos, "Unexpected reserved word")
		}
		p.awaits()
		p.next()
		await = true
	}
	p.expect(TokLParen)
	from := p.prevPos
	var init Stmt
	kind := TokenKind(0)
	start := p.cur
	switch {
	case p.is(TokVar):
		kind = TokVar
	case p.is(TokConst):
		kind = TokConst
	case p.letDecl():
		kind = TokLet
	case p.word("let") && p.peek().Kind == TokIdent:
		kind = TokLet
	}
	inOf := func() bool { return p.is(TokIn) && !p.cur.Escaped || p.word("of") }
	if u := p.using(true); kind == 0 && u != 0 {
		p.noIn = true
		l := p.usingDecls(u, true)
		p.noIn = false
		if d := l.Decls[0]; d.Init == nil {
			if p.is(TokIn) {
				p.fail(p.cur.Pos, "Invalid 'using' in for-in loop")
			}
			return p.forInOf(&ForInOfStmt{IsOf: true, IsAwait: await, Kind: TokConst, Target: d.Target, Using: u, From: from})
		}
		init = l
	} else if kind != 0 {
		p.next()
		p.noIn = true
		pos := p.cur.Pos
		d := p.declarator(kind, true)
		decls := []*VarDecl{d}
		for p.is(TokComma) {
			p.next()
			// A for-of head may list several bindings with no initializer.
			// needInit waits until the head is known not to be for-in/of.
			decls = append(decls, p.declarator(kind, true))
		}
		p.noIn = false
		if inOf() && (!await || !p.is(TokIn)) {
			isOf := !p.is(TokIn)
			seen := map[string]bool{}
			for _, x := range decls {
				boundNames(x.Target, func(id *Ident) {
					if seen[id.Name] && kind != TokVar {
						p.fail(id.Pos, "Identifier '%s' has already been declared", id.Name)
					}
					seen[id.Name] = true
				})
			}
			if len(decls) != 1 {
				p.needInit(d, kind, pos)
				p.fail(pos, "Invalid left-hand side in %s loop: Must have a single binding.", map[bool]string{true: "for-of", false: "for-in"}[isOf])
			}
			d = decls[0]
			if d.Init != nil {
				_, simple := d.Target.(*Ident)
				if isOf || kind != TokVar || p.fn.strict || !simple {
					p.fail(d.last, "%s loop variable declaration may not have an initializer.", map[bool]string{true: "for-of", false: "for-in"}[isOf])
				}
			}
			f := &ForInOfStmt{IsOf: isOf, IsAwait: await, Kind: kind, Target: d.Target, VarInit: d.Init, Last: d.last, From: from}
			return p.forInOf(f)
		}
		p.needInit(d, kind, pos)
		l := &VarDeclList{Kind: kind, Decls: decls}
		for i := 1; i < len(decls); i++ {
			p.needInit(decls[i], kind, pos)
		}
		init = l
	} else if !p.is(TokSemicolon) {
		p.noIn = true
		cover := p.cover
		p.cover = -1
		e := p.unaryOrPattern()
		if p.is(TokComma) {
			e = p.exprFrom(e)
		}
		if inOf() && (!await || !p.is(TokIn)) {
			isOf := !p.is(TokIn)
			if isOf && !await && start.Lit == "async" && start.Kind == TokIdent && !start.Escaped {
				if id, ok := e.(*Ident); ok && id.Name == "async" && !id.Paren {
					p.fail(start.Pos, "The left-hand side of a for-of loop may not be 'async'.")
				}
			}
			if isOf && start.Kind == TokIdent && start.Lit == "let" {
				p.fail(start.Pos, "The left-hand side of a for-of loop may not start with 'let'.")
			}
			p.noIn = false
			msg := "Invalid left-hand side in for-loop"
			switch e := e.(type) {
			case *ObjectLit:
				if e.Paren {
					msg = "Invalid destructuring assignment target"
				}
			case *ArrayLit:
				if e.Paren {
					msg = "Invalid destructuring assignment target"
				}
			}
			tgt := p.target(e, start.Pos, msg)
			if _, ok := tgt.(*AssignPattern); ok {
				p.fail(start.Pos, "Invalid left-hand side in for-loop")
			}
			f := &ForInOfStmt{IsOf: isOf, IsAwait: await, Target: tgt, From: from}
			p.cover = cover
			return p.forInOf(f)
		}
		e = p.exprFrom(e)
		p.noIn = false
		p.checkCover()
		p.cover = cover
		init = &ExprStmt{Expr: e, Pos: start.Pos}
	}
	if await {
		p.unexpected(p.cur)
	}
	semi := p.cur.Pos
	p.expect(TokSemicolon)
	f := &ForStmt{Init: init, From: from}
	if !p.is(TokSemicolon) {
		f.CondPos = p.cur.Pos
		f.Cond = p.expr()
	}
	p.expect(TokSemicolon)
	if !p.is(TokRParen) {
		f.PostPos = p.cur.Pos
		f.Post = p.expr()
	}
	p.expect(TokRParen)
	f.Body = p.loopBody(f)
	f.To = p.prevEnd
	if l, ok := init.(*VarDeclList); ok && l.Kind == TokLet && p.inner > inner {
		f.Semi = semi
		p.each(f)
	}
	return f
}

func (p *parser) forInOf(f *ForInOfStmt) Stmt {
	p.next()
	f.Pos = p.cur.Pos
	if f.IsOf {
		f.Iter = p.assign()
		p.checkCover()
	} else {
		f.Iter = p.expr()
	}
	f.End = p.prevEnd
	p.expect(TokRParen)
	f.Body = p.loopBody(f)
	f.To = p.prevEnd
	return f
}

func (p *parser) switchStmt() Stmt {
	at := p.cur.Pos
	p.next()
	s := &SwitchStmt{Discriminant: p.paren(), Pos: at}
	p.expect(TokLBrace)
	s.From = p.prevPos
	p.fn.switches++
	def := false
	for !p.eat(TokRBrace) {
		var c SwitchCase
		at := p.cur.Pos
		if p.is(TokDefault) {
			if def {
				p.fail(p.cur.Pos, "More than one default clause in switch statement")
			}
			def = true
			p.next()
		} else {
			p.expect(TokCase)
			c.Test = p.expr()
		}
		p.expect(TokColon)
		for !p.is(TokCase) && !p.is(TokDefault) && !p.is(TokRBrace) {
			if (p.word("using") || p.word("await")) && p.using(false) != 0 {
				if p.word("await") {
					p.next()
				}
				p.next()
				p.unexpected(p.cur) // only a block may hold it
			}
			if st := p.stmt(true); st != nil {
				c.Body = append(c.Body, st)
			}
		}
		p.mark(CaseOf{s, len(s.Cases)}, Block{Then: p.since(at)})
		s.Cases = append(s.Cases, c)
	}
	p.fn.switches--
	s.To = p.prevEnd
	return s
}

func (p *parser) tryStmt() Stmt {
	p.next()
	s := &TryStmt{Try: p.block()}
	at := p.cur.Pos
	if p.eat(TokCatch) {
		s.HasCatch = true
		if p.eat(TokLParen) {
			s.CatchPos = p.prevPos
			s.Param = p.bindingTarget(false)
			p.expect(TokRParen)
		}
		s.Catch = p.block()
		p.mark(CatchOf{s}, Block{Then: p.since(at), Next: p.prevEnd})
		at = p.cur.Pos
	}
	if p.eat(TokFinally) {
		s.Finally = p.block()
		p.mark(FinallyOf{s}, Block{Then: p.since(at), Next: p.prevEnd})
	}
	if !s.HasCatch && s.Finally == nil {
		p.fail(p.prevPos, "Missing catch or finally after try")
	}
	return s
}

// --- Functions ---

func (p *parser) funcDecl(async bool) *FuncDecl {
	pos := p.cur.Pos
	if async {
		p.next()
	}
	p.expect(TokFunction)
	gen := p.eat(TokStar)
	if p.is(TokLParen) {
		p.fail(p.prevPos, "Function statements require a function name")
	}
	id := p.bindingIdent()
	f := p.function(FuncNormal, async, gen, pos)
	f.Name = id.Name
	p.checkFuncName(f, id.Pos)
	return &FuncDecl{Name: id.Name, Fn: f, Id: id}
}

func (p *parser) funcExpr() Expr {
	pos := p.cur.Pos
	async := p.word("async")
	if async {
		p.next()
	}
	p.expect(TokFunction)
	gen := p.eat(TokStar)
	// The name "anonymous" of what the Function constructor makes is no binding
	// inside the body (Function("return typeof anonymous")).
	made := p.paramsEnd > 0 && pos == 1
	name := ""
	namePos := p.cur.Pos
	if p.is(TokIdent) {
		up := p.fn
		p.fn = &fnState{up: up, strict: up.strict, async: async, generator: gen, isFn: true}
		name = p.bindingIdent().Name
		p.fn = up
	}
	if made {
		name = ""
	}
	f := p.function(FuncNormal, async, gen, pos)
	f.Name = name
	if name != "" {
		f.SelfName = &Var{Name: name, Kind: VarFnName}
		p.checkFuncName(f, namePos)
	}
	return &FuncExpr{Fn: f}
}

// checkFuncName rejects names that a "use strict" in the body forbids.
func (p *parser) checkFuncName(f *Func, pos int) {
	if !f.Strict {
		return
	}
	if f.Name == "eval" || f.Name == "arguments" {
		p.fail(pos, "Unexpected eval or arguments in strict mode")
	}
	if strictReserved[f.Name] {
		p.fail(pos, "Unexpected strict mode reserved word")
	}
}

// function parses parameters and body.
func (p *parser) function(kind FuncKind, async, gen bool, pos int) *Func {
	f := &Func{Kind: kind, Async: async, Generator: gen, Pos: pos, at: p.cur.Pos + 1, from: p.origin()}
	up := p.fn
	st := &fnState{up: up, strict: up.strict, async: async, generator: gen, isFn: true}
	if kind != FuncNormal {
		st.superProp = true
		st.superCall = kind == FuncDerivedCtor
	}
	p.fn = st
	noIn, cover, await := p.noIn, p.cover, p.awaitAt
	defer func() { p.awaitAt = await }()
	p.noIn, p.cover = false, -1
	open := p.expect(TokLParen).Pos
	st.params = true
	for !p.is(TokRParen) {
		if p.eat(TokSpread) {
			arg := p.bindingTarget(false)
			if p.eat(TokAssign) {
				p.fail(p.prevPos, "Rest parameter may not have a default initializer")
			}
			f.Params = append(f.Params, &RestElement{Arg: arg})
			if !p.is(TokRParen) {
				p.fail(p.cur.Pos, "Rest parameter must be last formal parameter")
			}
			break
		}
		f.Params = append(f.Params, p.bindingElement(false))
		if !p.is(TokRParen) {
			if !p.is(TokComma) {
				p.paramsDone()
				p.unexpected(p.cur)
			}
			p.next()
		}
	}
	p.paramsDone()
	p.expect(TokRParen)
	st.params = false
	if len(f.Params) > maxArgs {
		p.fail(pos, "Too many parameters in function definition (only 65534 allowed)")
	}
	if kind == FuncGetter && len(f.Params) != 0 {
		p.fail(open, "Getter must not have any formal parameters.")
	}
	if kind == FuncSetter {
		if len(f.Params) != 1 {
			p.fail(open, "Setter must have exactly one formal parameter.")
		}
		if _, ok := f.Params[0].(*RestElement); ok {
			p.fail(open, "Setter function argument must not be a rest parameter")
		}
	}
	p.funcBody(f)
	p.fn = up
	p.inner++
	p.noIn, p.cover = noIn, cover
	return f
}

// paramsDone checks that the text of the parameters for the Function constructor
// ends where the parameters do.
func (p *parser) paramsDone() {
	if end := p.paramsEnd; end > 0 && p.fn.up.up == nil {
		p.paramsEnd = 0
		if p.cur.Pos < end {
			p.fail(p.cur.Pos, "Arg string terminates parameters early")
		} else if p.cur.Pos > end {
			p.fail(end-2, "Unexpected end of arg string")
		}
	}
}

// maxArgs is the most parameters or arguments that a function takes.
const maxArgs = 65534

// funcBody parses { ... } for f in the current fnState.
func (p *parser) funcBody(f *Func) {
	pos := p.cur.Pos
	outer := p.fn.strict
	p.fn.useStrict = false
	p.expect(TokLBrace)
	dirs := p.directivePrologue(TokRBrace)
	f.Strict = p.fn.strict
	if p.fn.useStrict {
		// Parameter errors come before a later body syntax error.
		p.finishFunc(f, true, pos)
	}
	f.Body = p.bodyFrom(TokRBrace, dirs)
	f.End = p.cur.End
	f.Strict = p.fn.strict
	directive := p.fn.useStrict
	p.fn.strict = outer // the token after } is not in the function
	p.next()
	if !directive {
		p.finishFunc(f, false, pos)
	} else {
		f.Source = p.src[f.Pos:f.End]
	}
}

func (p *parser) finishFunc(f *Func, useStrict bool, pos int) {
	if f.End > f.Pos {
		f.Source = p.src[f.Pos:f.End]
	}
	f.Simple = true
	counting := true
	for _, a := range f.Params {
		switch a.(type) {
		case *Ident:
		case *AssignPattern:
			f.Simple, counting = false, false
		case *RestElement:
			f.Simple, counting = false, false
		default:
			f.Simple = false
		}
		if counting {
			f.Length++
		}
	}
	seen := map[string]bool{}
	for _, a := range f.Params {
		boundNames(a, func(id *Ident) {
			if f.Strict && (id.Name == "eval" || id.Name == "arguments") {
				p.fail(id.Pos, "Unexpected eval or arguments in strict mode")
			}
			if f.Strict && strictReserved[id.Name] {
				p.fail(id.Pos, "Unexpected strict mode reserved word")
			}
			if seen[id.Name] && (f.Strict || !f.Simple || f.Arrow || f.Kind != FuncNormal) {
				p.fail(id.Pos, "Duplicate parameter name not allowed in this context")
			}
			seen[id.Name] = true
		})
	}
	if useStrict && !f.Simple {
		p.fail(p.fn.strictPos, "Illegal 'use strict' directive in function with non-simple parameter list")
	}
}

// boundNames calls fn for every identifier a pattern binds.
func boundNames(e Expr, fn func(*Ident)) {
	switch e := e.(type) {
	case *Ident:
		fn(e)
	case *AssignPattern:
		boundNames(e.Left, fn)
	case *RestElement:
		boundNames(e.Arg, fn)
	case *ArrayPattern:
		for _, x := range e.Elements {
			if x != nil {
				boundNames(x, fn)
			}
		}
		if e.Rest != nil {
			boundNames(e.Rest, fn)
		}
	case *ObjectPattern:
		for _, x := range e.Props {
			boundNames(x.Value, fn)
		}
		if e.Rest != nil {
			boundNames(e.Rest, fn)
		}
	}
}

func (p *parser) arrow(items []Expr, at []int, async bool, pos int) Expr {
	if p.cur.NewlineBefore {
		p.unexpected(p.cur)
	}
	p.next()
	f := &Func{Arrow: true, Async: async, Pos: pos, at: pos + 1, from: p.origin()}
	up := p.fn
	p.fn = &fnState{up: up, strict: up.strict, async: async, isFn: true, arrow: true, superProp: up.superProp, superCall: up.superCall, noArgs: up.noArgs, static: up.static}
	for i, it := range items {
		p.checkYieldParam(it)
		if s, ok := it.(*SpreadExpr); ok {
			if s.comma {
				p.fail(s.End+strings.IndexByte(p.src[s.End:], ','), "Rest parameter must be last formal parameter")
			}
			if a, ok := s.Arg.(*AssignExpr); ok {
				p.fail(a.Pos, "Rest parameter may not have a default initializer")
			}
			if i != len(items)-1 {
				p.fail(s.End+strings.IndexByte(p.src[s.End:], ','), "Rest parameter must be last formal parameter")
			}
			if _, ok := s.Arg.(*NumberLit); ok {
				p.fail(pos, "Unexpected number")
			}
			f.Params = append(f.Params, &RestElement{Arg: p.binding(s.Arg, s.Pos)})
			continue
		}
		f.Params = append(f.Params, p.binding(it, at[i]))
	}
	if len(f.Params) > maxArgs {
		p.fail(pos, "Too many parameters in function definition (only 65534 allowed)")
	}
	if up.up == nil && !up.isFn {
		p.fn.isFn = true
	}
	p.fn.static = false
	noIn, cover := p.noIn, p.cover
	p.cover = -1
	if p.is(TokLBrace) {
		p.noIn = false
		p.funcBody(f)
	} else {
		at := p.cur.Pos
		e := p.assign()
		p.checkCover()
		f.Body = []Stmt{&ReturnStmt{Arg: e, Pos: at, Implied: true}}
		f.End = p.prevEnd
		f.Strict = p.fn.strict
		p.finishFunc(f, false, pos)
	}
	p.fn = up
	p.inner++
	p.noIn, p.cover = noIn, cover
	return &FuncExpr{Fn: f}
}

// checkYieldParam rejects a yield or await that was parsed in an arrow head.
// Arrow parameters are a cover grammar, so it is not yet known to be illegal
// when the head is first read.
func (p *parser) checkYieldParam(e Expr) {
	var walk func(Expr)
	walk = func(e Expr) {
		switch e := e.(type) {
		case nil:
		case *YieldExpr:
			p.fail(e.Pos, "Yield expression not allowed in formal parameter")
		case *AwaitExpr:
			p.fail(e.Pos, "Illegal await-expression in formal parameters of async function")
		case *SpreadExpr:
			walk(e.Arg)
		case *AssignExpr:
			walk(e.Left)
			walk(e.Right)
		case *AssignPattern:
			walk(e.Left)
			walk(e.Right)
		case *ArrayLit:
			for _, x := range e.Elements {
				walk(x)
			}
		case *ArrayPattern:
			for _, x := range e.Elements {
				walk(x)
			}
			walk(e.Rest)
		case *ObjectLit:
			for _, x := range e.Props {
				walk(x.Value)
				walk(x.Key.Computed)
			}
		case *ObjectPattern:
			for _, x := range e.Props {
				walk(x.Value)
			}
			walk(e.Rest)
		case *MemberExpr:
			walk(e.Object)
			walk(e.Index)
		case *CallExpr:
			walk(e.Callee)
			for _, a := range e.Args {
				walk(a)
			}
		case *UnaryExpr:
			walk(e.Arg)
		case *BinaryExpr:
			walk(e.Left)
			walk(e.Right)
		case *LogicalExpr:
			walk(e.Left)
			walk(e.Right)
		case *CondExpr:
			walk(e.Cond)
			walk(e.Then)
			walk(e.Else)
		case *SeqExpr:
			for _, x := range e.Exprs {
				walk(x)
			}
		case *UpdateExpr:
			walk(e.Arg)
		case *OptChain:
			walk(e.Expr)
		case *TaggedTemplate:
			walk(e.Tag)
			for _, x := range e.Exprs {
				walk(x)
			}
		case *TemplateLit:
			for _, x := range e.Exprs {
				walk(x)
			}
		}
	}
	walk(e)
}

// binding converts a parsed expression to a binding pattern (no member
// expressions, nothing parenthesized).
func (p *parser) binding(e Expr, pos int) Expr {
	if m, ok := e.(*MemberExpr); ok && !m.Optional {
		p.checkCover()
		p.fail(pos, "Invalid destructuring assignment target")
	}
	e = p.convert(e, pos, "Invalid destructuring assignment target", true)
	var check func(Expr)
	check = func(e Expr) {
		switch e := e.(type) {
		case nil:
		case *Ident:
			if e.Paren {
				p.fail(e.Pos, "Invalid destructuring assignment target")
			}
			if e.Name == "await" && p.fn.async {
				p.fail(e.Pos, "'await' is not a valid identifier name in an async function")
			}
			if (e.Name == "await" && p.fn.static) || (e.Name == "yield" && p.fn.generator) {
				p.fail(e.Pos, "Unexpected reserved word")
			}
		case *AssignPattern:
			check(e.Left)
		case *ArrayPattern:
			for _, x := range e.Elements {
				check(x)
			}
			check(e.Rest)
		case *ObjectPattern:
			for _, x := range e.Props {
				check(x.Value)
			}
			check(e.Rest)
		default:
			p.checkCover()
			if _, ok := e.(*MemberExpr); ok {
				p.fail(pos, "Illegal property in declaration context")
			}
			p.fail(pos, "Invalid destructuring assignment target")
		}
	}
	check(e)
	return e
}

// target converts an expression to an assignment target.
func (p *parser) target(e Expr, pos int, msg string) Expr { return p.convert(e, pos, msg, false) }

// convert is target, or for a binding, if bind is set, whose places it knows.
func (p *parser) convert(e Expr, pos int, msg string, bind bool) Expr {
	elem := func(e Expr, pos int) Expr {
		return p.convert(e, pos, "Invalid destructuring assignment target", bind)
	}
	switch e := e.(type) {
	case *Ident:
		if bind && e.Paren {
			p.fail(pos, "Invalid destructuring assignment target")
		}
		if p.fn.strict && (e.Name == "eval" || e.Name == "arguments") {
			p.fail(e.Pos, "Unexpected eval or arguments in strict mode")
		}
		return e
	case *MemberExpr:
		if e.Optional {
			p.checkCover()
			p.fail(pos, "%s", msg)
		}
		if bind {
			p.checkCover()
			p.fail(pos, "Illegal property in declaration context")
		}
		return e
	case *OptChain:
		p.checkCover()
		p.fail(pos, "%s", msg)
	case *CallExpr:
		if !p.fn.strict && !e.Eval || !p.fn.strict {
			if msg != "Invalid destructuring assignment target" {
				return e // a ReferenceError when it runs
			}
		}
	case *AssignPattern, *ArrayPattern, *ObjectPattern:
		return e
	case *AssignExpr:
		if e.Op == TokAssign && !e.paren {
			return &AssignPattern{Left: elem(e.Left, pos), Right: e.Right, Pos: e.Pos, End: e.End}
		}
	case *ArrayLit:
		if e.Paren {
			break
		}
		ap := &ArrayPattern{Pos: e.Pos}
		for i, x := range e.Elements {
			if s, ok := x.(*SpreadExpr); ok {
				if i != len(e.Elements)-1 || e.comma {
					p.fail(int(e.at[i]), "Rest element must be last element")
				}
				if _, ok := s.Arg.(*AssignExpr); ok {
					p.fail(s.Pos, "Invalid destructuring assignment target")
				}
				ap.Rest = elem(s.Arg, s.Pos)
				break
			}
			if x == nil {
				ap.Elements = append(ap.Elements, nil)
				continue
			}
			ap.Elements = append(ap.Elements, elem(x, int(e.at[i])))
		}
		return ap
	case *ObjectLit:
		if e.Paren {
			break
		}
		op := &ObjectPattern{Pos: e.Pos}
		for i, x := range e.Props {
			switch x.Kind {
			case "spread":
				if i != len(e.Props)-1 || e.comma {
					p.fail(x.Pos, "Rest element must be last element")
				}
				switch x.Value.(type) {
				case *Ident, *MemberExpr:
					op.Rest = elem(x.Value, x.Pos)
				default:
					p.checkCover()
					p.fail(x.Pos, "`...` must be followed by an assignable reference in assignment contexts")
				}
			case "", "proto":
				op.Props = append(op.Props, ObjectPatternProp{Key: x.Key, Value: elem(x.Value, x.Pos)})
			default:
				p.fail(x.Pos, "Invalid destructuring assignment target")
			}
		}
		return op
	}
	p.checkCover()
	p.fail(pos, "%s", msg)
	return nil
}

// --- Classes ---

func (p *parser) class(decl bool) *ClassExpr {
	c := &ClassExpr{Pos: p.cur.Pos}
	p.next()
	strict, private := p.fn.strict, p.private
	p.fn.strict = true
	defer func() { p.private = private }()
	if p.is(TokIdent) {
		c.Name = p.bindingIdent().Name
	} else if decl {
		p.unexpected(p.cur)
	}
	if p.eat(TokExtends) {
		c.Super = p.leftHandSide()
		p.checkCover()
	}
	p.expect(TokLBrace)
	p.private = true
	names := map[string]string{}
	declare := func(t Token, kind string, static bool) {
		if t.Lit == "#constructor" {
			if kind == "field" {
				p.fail(t.Pos, "Classes may not have a field named 'constructor'")
			}
			p.fail(t.Pos, "Class constructor may not be a private method")
		}
		k := kind
		if static {
			k += " static"
		}
		old, ok := names[t.Lit]
		if ok && !((old == "get" && k == "set") || (old == "set" && k == "get") || (old == "get static" && k == "set static") || (old == "set static" && k == "get static")) {
			p.fail(t.Pos, "Identifier '%s' has already been declared", t.Lit)
		}
		if ok {
			k = "both"
		} else {
			c.Private = append(c.Private, &Var{Name: t.Lit, Kind: VarPrivate})
		}
		names[t.Lit] = k
	}
	for !p.is(TokRBrace) {
		if p.eat(TokSemicolon) {
			continue
		}
		m := ClassMember{Kind: "method", Pos: p.cur.Pos}
		start := p.cur
		endName := func(k TokenKind) bool {
			return k == TokLParen || k == TokAssign || k == TokSemicolon || k == TokRBrace
		}
		if p.word("static") && !endName(p.peek().Kind) {
			p.next()
			m.Static = true
			if p.is(TokLBrace) {
				f := &Func{Kind: FuncFieldInit, Pos: start.Pos, Strict: true, Simple: true}
				up := p.fn
				p.fn = &fnState{up: up, strict: true, superProp: true, noArgs: true, static: true}
				p.next()
				for !p.is(TokRBrace) {
					if s := p.stmt(true); s != nil {
						f.Body = append(f.Body, s)
					}
				}
				p.fn = up
				p.inner++
				f.End = p.cur.End
				p.next()
				m.Kind, m.Fn, m.End = "static-block", f, f.End
				c.Members = append(c.Members, m)
				continue
			}
		}
		pos := p.cur.Pos
		async, gen := false, false
		if p.word("async") {
			if n := p.peek(); !endName(n.Kind) && !n.NewlineBefore {
				p.next()
				async = true
			}
		}
		if p.eat(TokStar) {
			gen = true
		}
		if !async && !gen && (p.word("get") || p.word("set")) {
			if n := p.peek(); !endName(n.Kind) && n.Kind != TokStar {
				m.Kind = p.next().Lit
			}
		}
		if !async && !gen && p.word("accessor") {
			if n := p.peek(); !endName(n.Kind) && !n.NewlineBefore && (n.Kind == TokIdent || n.Kind == TokPrivate || n.Kind == TokString || n.Kind == TokLBracket) {
				p.next()
				m.Kind = "accessor"
			}
		}
		nameTok := p.cur
		m.Key = p.propKey(true)
		plain := m.Key.Computed == nil && m.Key.Private == nil
		if p.is(TokLParen) && m.Kind != "accessor" {
			kind := FuncMethod
			switch m.Kind {
			case "get":
				kind = FuncGetter
			case "set":
				kind = FuncSetter
			}
			ctor := plain && !m.Static && m.Key.Name == "constructor"
			if ctor {
				if m.Kind != "method" || async || gen {
					what := "n accessor"
					if gen {
						what = " generator"
					} else if async {
						what = "n async method"
					}
					p.fail(nameTok.Pos, "Class constructor may not be a%s", what)
				}
				if c.Ctor != nil {
					p.fail(nameTok.Pos, "A class may only have one constructor")
				}
				kind = FuncCtor
				if c.Super != nil {
					kind = FuncDerivedCtor
				}
			}
			if plain && m.Static && m.Key.Name == "prototype" {
				p.fail(nameTok.Pos, "Classes may not have a static property named 'prototype'")
			}
			m.Fn = p.function(kind, async, gen, pos)
			m.Fn.Name = strings.TrimPrefix(m.Key.Name, value.HiddenPrefix)
			if m.Key.Private != nil {
				m.Fn.Name = m.Key.Private.Name
				declare(nameTok, m.Kind, m.Static)
			}
			if ctor {
				c.Ctor = m.Fn
				c.Ctor.Name = c.Name
				continue
			}
		} else {
			if async || gen || m.Kind == "get" || m.Kind == "set" {
				p.unexpected(p.cur)
			}
			if m.Kind != "accessor" {
				m.Kind = "field"
			}
			if plain && (m.Key.Name == "constructor" || (m.Static && m.Key.Name == "prototype")) {
				if m.Static && m.Key.Name == "prototype" {
					p.fail(nameTok.Pos, "Classes may not have a static property named 'prototype'")
				}
				p.fail(nameTok.Pos, "Classes may not have a field named '%s'", m.Key.Name)
			}
			if m.Key.Private != nil {
				declare(nameTok, "field", m.Static)
			}
			if p.eat(TokAssign) {
				up := p.fn
				p.fn = &fnState{up: up, strict: true, superProp: true, noArgs: true, isFn: true}
				m.InitAt = p.cur.Pos
				m.Init = p.assignIn()
				p.fn = up
			}
			p.inner++
			m.End = p.prevEnd
			p.semi()
		}
		c.Members = append(c.Members, m)
	}
	c.End = p.cur.End
	p.fn.strict = strict
	p.next()
	c.Source = p.src[c.Pos:c.End]
	return c
}

// propKey parses a property name. Private names are allowed in classes.
func (p *parser) propKey(class bool) PropKey {
	t := p.cur
	k := PropKey{Pos: t.Pos}
	switch {
	case t.Kind == TokLBracket:
		p.next()
		k.ExprAt = p.cur.Pos
		k.Computed = p.assignIn()
		p.expect(TokRBracket)
		return k
	case t.Kind == TokString:
		p.checkOctal(t)
		k.Name = p.hidden(t.Lit)
	case t.Kind == TokNumber:
		p.checkOctal(t)
		k.Name = numName(t.Num)
	case t.Kind == TokBigInt:
		k.Name = bigName(t.Lit)
	case t.Kind == TokPrivate && class:
		k.Private = &Ident{Name: t.Lit, Pos: t.Pos}
	case t.Kind == TokIdent || t.Kind >= TokVar:
		k.Name = p.hidden(t.Lit)
	default:
		p.unexpected(t)
	}
	p.next()
	return k
}

// hidden is the key for name in this script: a hidden one if it begins with one
// _ and the script is the host's.
func (p *parser) hidden(name string) string {
	if !p.hide || len(name) < 2 || name[0] != '_' || name[1]|0x20 < 'a' || name[1]|0x20 > 'z' {
		return name
	}
	switch name {
	case "_blank", "_self", "_top", "_parent", "_new": // windows
		return name
	}
	for i := 2; i < len(name); i++ {
		if c := name[i]; c != '_' && (c|0x20 < 'a' || c|0x20 > 'z') && (c < '0' || c > '9') {
			return name
		}
	}
	return value.HiddenPrefix + name
}

// --- Expressions ---

func (p *parser) expr() Expr {
	e := p.exprFrom(p.assign())
	p.checkCover()
	return e
}

func (p *parser) exprFrom(e Expr) Expr {
	if !p.is(TokComma) {
		return e
	}
	s := &SeqExpr{Exprs: []Expr{e}}
	for p.eat(TokComma) {

		s.Exprs = append(s.Exprs, p.assign())
	}
	return s
}

func isAssignOp(k TokenKind) bool { return k >= TokAssign && k <= TokNullishAssign }

// unaryOrPattern parses the head of a for statement: an expression that may
// turn out to be a target.
func (p *parser) unaryOrPattern() Expr { return p.assign() }

func (p *parser) assign() Expr {
	p.enter()
	defer func() { p.depth-- }()
	t := p.cur
	p.arrowAt = t.Pos
	if t.Kind == TokIdent {
		if p.fn.generator && t.Lit == "yield" && !t.Escaped {
			return p.yield()
		}
		if t.Lit == "async" && !t.Escaped {
			if n := p.peek(); n.Kind == TokIdent && !n.NewlineBefore {
				if a := p.peek2(); a.Kind == TokArrow {
					p.next()
					id := &Ident{Name: p.cur.Lit, Pos: p.cur.Pos}
					if id.Name == "await" {
						p.unexpected(p.cur)
					}
					p.next()
					if !p.is(TokArrow) {
						p.unexpected(p.cur)
					}
					return p.arrow([]Expr{id}, []int{id.Pos}, true, t.Pos)
				}
			}
		}
	}
	saved := p.cover
	p.cover = -1
	left := p.cond()
	if p.is(TokArrow) {
		if id, ok := left.(*Ident); ok && !id.Paren {
			p.identName(t)
			p.cover = saved
			return p.arrow([]Expr{id}, []int{id.Pos}, false, t.Pos)
		}
		p.fail(p.cur.Pos, "Malformed arrow function parameter list")
	}
	if isAssignOp(p.cur.Kind) {
		op := p.cur.Kind
		if op == TokAssign {
			_, isArr := left.(*ArrayLit)
			_, isObj := left.(*ObjectLit)
			left = p.target(left, t.Pos, "Invalid left-hand side in assignment")
			if isArr || isObj {
				p.cover = -1
			}
			if _, ok := left.(*AssignPattern); ok {
				p.fail(t.Pos, "Invalid left-hand side in assignment")
			}
		} else {
			switch left.(type) {
			case *Ident, *MemberExpr, *CallExpr:
				if _, ok := left.(*CallExpr); ok && op >= TokLogAndAssign {
					p.checkCover()
					p.fail(t.Pos, "Invalid left-hand side in assignment")
				}
				left = p.target(left, t.Pos, "Invalid left-hand side in assignment")
				if _, ok := left.(*CallExpr); ok && op >= TokLogAndAssign {
					p.fail(t.Pos, "Invalid left-hand side in assignment")
				}
			default:
				p.checkCover()
				p.fail(t.Pos, "Invalid left-hand side in assignment")
			}
		}
		opPos := p.next().Pos
		if p.cover < 0 {
			p.cover = saved
		}
		pos := p.cur.Pos
		right := p.assign()
		return &AssignExpr{Op: op, Left: left, Right: right, Pos: pos, End: p.prevEnd, OpPos: opPos}
	}
	if p.cover < 0 {
		p.cover = saved
	}
	return left
}

func (p *parser) yield() Expr {
	y := &YieldExpr{Pos: p.cur.Pos, Tok: p.cur.Pos}
	if p.fn.params {
		p.fail(p.cur.Pos, "Yield expression not allowed in formal parameter")
	}
	p.next()
	defer func() { p.mark(y, Block{Next: p.afterSemi()}) }()
	if p.cur.NewlineBefore {
		return y
	}
	switch p.cur.Kind {
	case TokSemicolon, TokRBrace, TokRParen, TokRBracket, TokColon, TokComma, TokEOF, TokIn:
		return y
	case TokStar:
		p.next()
		y.Delegate = true
	}
	y.Pos = p.cur.Pos
	y.Arg = p.assign()
	y.End = p.prevEnd
	return y
}

func (p *parser) cond() Expr {
	c := p.binary(1)
	if f, ok := c.(*FuncExpr); ok && f.Fn.Arrow && p.prevEnd == f.Fn.End && p.is(TokQuestion) {
		p.unexpected(p.cur)
	}
	if !p.is(TokQuestion) {
		return c
	}
	at := p.next().Pos
	x := &CondExpr{Cond: c, Then: p.assignIn()}
	b := Block{Then: p.since(at)}
	at = p.expect(TokColon).Pos
	x.Else = p.assign()
	b.Else = p.since(at)
	p.mark(x, b)
	return x
}

func binaryPrec(k TokenKind) int {
	switch k {
	case TokNullish:
		return 1
	case TokOr:
		return 2
	case TokAnd:
		return 3
	case TokBitOr:
		return 4
	case TokBitXor:
		return 5
	case TokBitAnd:
		return 6
	case TokEq, TokNeq, TokStrictEq, TokStrictNeq:
		return 7
	case TokLT, TokLE, TokGT, TokGE, TokIn, TokInstanceof:
		return 8
	case TokShl, TokShr, TokUShr:
		return 9
	case TokPlus, TokMinus:
		return 10
	case TokStar, TokSlash, TokPct:
		return 11
	case TokStarStar:
		return 12
	}
	return 0
}

// noPrivate fails for the private name t outside of all classes.
func (p *parser) noPrivate(at int, t Token) {
	p.fail(at, "Private field '%s' must be declared in an enclosing class", t.Lit)
}

func (p *parser) binary(min int) Expr {
	var left Expr
	pos := p.cur.Pos
	if p.is(TokPrivate) {
		t := p.next()
		if !p.private {
			p.noPrivate(t.Pos, t)
		}
		if !p.is(TokIn) || min > 8 || p.noIn {
			p.unexpected(t)
		}
		in := p.next()
		left = &BinaryExpr{Op: TokIn, Left: &Ident{Name: t.Lit, Pos: t.Pos}, Right: p.binary(9), Pos: in.Pos, End: p.prevEnd}
	} else {
		left = p.unary()
	}
	for {
		op := p.cur.Kind
		prec := binaryPrec(op)
		if prec < min || prec == 0 || (op == TokIn && p.noIn) {
			return left
		}
		if p.cur.Escaped {
			p.unexpected(p.cur)
		}
		if op == TokStarStar {
			_, neg := left.(*NumberLit) // -1 is one
			if _, ok := left.(*UnaryExpr); ok && p.src[pos] != '(' || neg && p.src[pos] == '-' {
				p.fail(pos, "Unary operator used immediately before exponentiation expression. Parenthesis must be used to disambiguate operator precedence")
			}
			if _, ok := left.(*AwaitExpr); ok && p.src[pos] != '(' {
				p.fail(pos, "Unary operator used immediately before exponentiation expression. Parenthesis must be used to disambiguate operator precedence")
			}
		}
		opTok := p.next()
		next := prec + 1
		if op == TokStarStar {
			next = prec
		}
		if op == TokNullish {
			next = binaryPrec(TokBitOr)
		}
		at := opTok.Pos
		if op == TokNullish {
			at = p.cur.Pos
		}
		right := p.binary(next)
		if op == TokNullish && (p.is(TokAnd) || p.is(TokOr)) {
			p.unexpected(p.cur)
		}
		if op == TokAnd || op == TokOr || op == TokNullish {
			if l, ok := left.(*LogicalExpr); ok && !l.paren && (l.Op == TokNullish) != (op == TokNullish) {
				p.unexpected(opTok)
			}
			left = &LogicalExpr{Op: op, Left: left, Right: right, Pos: at}
			p.mark(left, Block{Then: p.since(opTok.Pos)})
		} else {
			left = &BinaryExpr{Op: op, Left: left, Right: right, Pos: opTok.Pos, End: p.prevEnd}
		}
	}
}

func (p *parser) unary() Expr {
	t := p.cur
	switch t.Kind {
	case TokNot, TokMinus, TokPlus, TokBitNot, TokTypeof, TokVoid, TokDelete:
		if t.Escaped {
			p.unexpected(t)
		}
		p.enter()
		defer func() { p.depth-- }()
		p.next()
		arg := p.unary()
		if t.Kind == TokDelete {
			if id, ok := arg.(*Ident); ok && p.fn.strict {
				_ = id
				p.fail(p.prevPos, "Delete of an unqualified identifier in strict mode.")
			}
			x := arg
			if c, ok := x.(*OptChain); ok {
				x = c.Expr
			}
			if m, ok := x.(*MemberExpr); ok && m.Private != nil {
				p.fail(p.prevPos, "Private fields can not be deleted")
			}
		}
		if n, ok := arg.(*NumberLit); ok && t.Kind == TokMinus {
			return &NumberLit{Value: -n.Value}
		}
		return &UnaryExpr{Op: t.Kind, Arg: arg, Pos: t.Pos}
	case TokInc, TokDec:
		p.next()
		pos := p.cur.Pos
		arg := p.unary()
		return &UpdateExpr{Op: t.Kind, OpPos: t.Pos, Arg: p.simpleTarget(arg, pos, "Invalid left-hand side expression in prefix operation"), Prefix: true}
	case TokIdent:
		if t.Lit == "await" && !t.Escaped && p.fn.async {
			if p.fn.params {
				p.fail(t.Pos, "Illegal await-expression in formal parameters of async function")
			}
			p.awaits()
			p.enter()
			defer func() { p.depth-- }()
			p.next()
			x := &AwaitExpr{Pos: t.Pos, Arg: p.unary()}
			p.mark(x, Block{Next: p.afterSemi()})
			return x
		}
	}
	e := p.leftHandSide()
	if (p.is(TokInc) || p.is(TokDec)) && !p.cur.NewlineBefore {
		e = p.simpleTarget(e, t.Pos, "Invalid left-hand side expression in postfix operation")
		op := p.next()
		return &UpdateExpr{Op: op.Kind, OpPos: op.Pos, Arg: e}
	}
	return e
}

func (p *parser) simpleTarget(e Expr, pos int, msg string) Expr {
	switch e.(type) {
	case *Ident, *MemberExpr, *CallExpr:
		return p.target(e, pos, msg)
	}
	p.checkCover()
	p.fail(pos, "%s", msg)
	return nil
}

func (p *parser) leftHandSide() Expr {
	pos := p.cur.Pos
	var e Expr
	if p.is(TokNew) {
		e = p.newExpr()
	} else {
		if p.word("async") {
			if n := p.peek(); n.Kind == TokLParen && !n.NewlineBefore {
				id := p.next()
				cover := p.cover
				ok := p.arrowAt == pos
				p.cover = -1
				await := p.awaitAt
				p.awaitAt = 0
				var at []int
				args := p.args(&at)
				if p.is(TokArrow) {
					if p.awaitAt != 0 {
						p.fail(p.awaitAt-1, "'await' is not a valid identifier name in an async function")
					}
					if !ok {
						p.fail(p.cur.Pos, "Malformed arrow function parameter list")
					}
					e := p.arrow(args, at, true, pos)
					p.cover = cover
					return e
				}
				p.awaitAt = max(await, p.awaitAt)
				p.checkCover()
				p.cover = cover
				e = &CallExpr{Callee: &Ident{Name: "async", Pos: id.Pos}, Args: args, Pos: pos, End: id.End}
			}
		}
		if e == nil {
			e = p.primary()
			if f, ok := e.(*FuncExpr); ok && f.Fn.Arrow && p.src[pos] == '(' && p.prevEnd == f.Fn.End {
				return e // an arrow function is not a call target
			}
		}
	}
	return p.tail(e, pos, true)
}

func (p *parser) member(obj Expr, pos int) *MemberExpr {
	m := &MemberExpr{Object: obj, Pos: pos, ObjEnd: p.prevEnd}
	return m
}

func (p *parser) dotName(m *MemberExpr) {
	t, dot := p.cur, p.prevPos
	m.NamePos = t.Pos
	switch {
	case t.Kind == TokPrivate:
		if s, ok := m.Object.(*SuperExpr); ok {
			p.fail(s.Pos, "Unexpected private field")
		}
		m.Private = &Ident{Name: t.Lit, Pos: dot} // where V8 reports errors
	case t.Kind == TokIdent || t.Kind >= TokVar:
		m.Property = p.hidden(t.Lit)
	default:
		p.unexpected(t)
	}
	if t.Kind == TokPrivate && !p.private {
		p.noPrivate(dot, t)
	}
	p.next()
	m.End = p.prevEnd
}

func (p *parser) index() Expr {
	noIn := p.noIn
	p.noIn = false
	p.next()
	e := p.expr()
	p.expect(TokRBracket)
	p.noIn = noIn
	return e
}

// tail parses member accesses, and calls if allowed, after e.
func (p *parser) tail(e Expr, pos int, calls bool) Expr {
	chain := false
	start := p.depth
	defer func() { p.depth = start }()
	switch e.(type) {
	case *ObjectLit, *ArrayLit:
		if k := p.cur.Kind; k == TokDot || k == TokLBracket || k == TokLParen || k == TokOptChain {
			p.checkCover() // no pattern after all
		}
	}
	for {
		switch p.cur.Kind {
		case TokDot:
			m := p.member(e, pos)
			p.next()
			p.dotName(m)
			e = m
		case TokOptChain:
			if !calls {
				p.fail(p.cur.Pos, "Invalid optional chain from new expression")
			}
			chain = true
			end := p.prevEnd
			at := p.next().Pos
			switch p.cur.Kind {
			case TokLParen:
				e = &CallExpr{Callee: e, Args: p.callArgs(), Optional: true, Pos: pos, End: end}
			case TokLBracket:
				m := &MemberExpr{Object: e, Pos: pos, ObjEnd: end, Optional: true}
				m.NamePos = p.cur.Pos
				m.Index = p.index()
				m.End = p.prevEnd
				e = m
			case TokTemplate, TokTemplateHead:
				p.fail(p.cur.Pos, "Invalid tagged template on optional chain")
			default:
				m := &MemberExpr{Object: e, Pos: pos, ObjEnd: end, Optional: true}
				p.dotName(m)
				e = m
			}
			p.mark(e, Block{Then: p.since(at)})
		case TokLBracket:
			m := p.member(e, pos)
			m.NamePos = p.cur.Pos
			m.Index = p.index()
			m.End = p.prevEnd
			e = m
		case TokLParen:
			if !calls {
				return e
			}
			p.enter()
			c := &CallExpr{Callee: e, Pos: pos, End: p.prevEnd}
			c.Args = p.callArgs()
			if id, ok := e.(*Ident); ok && id.Name == "eval" {
				c.Eval = true
				p.inner++
			}
			e = c
		case TokTemplate, TokTemplateHead:
			if chain {
				p.fail(p.cur.Pos, "Invalid tagged template on optional chain")
			}
			tt := &TaggedTemplate{Tag: e, Pos: pos, End: p.prevEnd}
			p.templateParts(func(t Token) {
				if t.BadEscape != "" {
					tt.Cooked = append(tt.Cooked, nil)
				} else {
					s := t.Lit
					tt.Cooked = append(tt.Cooked, &s)
				}
				tt.Raw = append(tt.Raw, t.Raw)
			}, &tt.Exprs)
			e = tt
		default:
			if s, ok := e.(*SuperExpr); ok {
				p.fail(s.Pos, "'super' keyword unexpected here")
			}
			if chain {
				return &OptChain{Expr: e}
			}
			return e
		}
	}
}

func (p *parser) callArgs() []Expr {
	cover := p.cover
	p.cover = -1
	a := p.args(nil)
	p.checkCover()
	p.cover = cover
	return a
}

// spread parses what follows "...".
func (p *parser) spread() *SpreadExpr {
	s := &SpreadExpr{Pos: p.cur.Pos}
	s.Arg = p.assign()
	s.End = p.prevEnd
	return s
}

// args parses arguments. at, if it isn't nil, gets where they begin.
func (p *parser) args(at *[]int) []Expr {
	noIn := p.noIn
	p.noIn = false
	p.expect(TokLParen)
	var out []Expr
	for !p.is(TokRParen) {
		if at != nil {
			*at = append(*at, p.cur.Pos)
		}
		if p.eat(TokSpread) {
			out = append(out, p.spread())
		} else {
			out = append(out, p.assign())
		}
		if !p.is(TokRParen) {
			if !p.is(TokComma) {
				if p.is(TokIllegal) {
					p.unexpected(p.cur)
				}
				p.fail(p.prevPos, "missing ) after argument list")
			}
			p.next()
			if s, ok := out[len(out)-1].(*SpreadExpr); ok {
				s.comma = p.is(TokRParen)
			}
		}
	}
	p.next()
	p.noIn = noIn
	if len(out) > maxArgs {
		p.fail(p.cur.Pos, "Too many arguments in function call (only 65534 allowed)")
	}
	return out
}

func isImportMeta(e Expr) bool {
	_, ok := e.(*ImportMeta)
	return ok
}

func (p *parser) newExpr() Expr {
	if p.cur.Escaped {
		p.unexpected(p.cur)
	}
	start := p.next().Pos
	if p.eat(TokDot) {
		t := p.cur
		if t.Escaped && t.Lit == "target" {
			p.fail(start, "'new.target' must not contain escaped characters")
		}
		if !p.word("target") {
			p.unexpected(t)
		}
		p.next()
		fn := p.fn
		for fn.arrow && fn.up != nil {
			fn = fn.up
		}
		if !fn.isFn && !fn.superProp {
			p.fail(t.Pos, "new.target expression is not allowed here")
		}
		return &NewTargetExpr{}
	}
	pos := p.cur.Pos
	var c Expr
	if p.is(TokNew) {
		p.enter()
		c = p.newExpr()
		p.depth--
	} else if p.is(TokImport) {
		if c = p.primary(); !isImportMeta(c) {
			p.fail(p.prevPos, "Cannot use new with import")
		}
	} else {
		c = p.primary()
	}
	c = p.tail(c, pos, false)
	n := &NewExpr{Callee: c, Pos: pos, End: p.prevEnd}
	if p.is(TokLParen) {
		n.Args = p.callArgs()
	}
	return n
}

func (p *parser) templateParts(part func(Token), exprs *[]Expr) {
	t := p.cur
	for t.Kind != TokTemplate {
		part(t)
		p.next()
		noIn := p.noIn
		p.noIn = false
		*exprs = append(*exprs, p.expr())
		p.noIn = noIn
		if !p.is(TokRBrace) {
			p.fail(p.prevPos, "Missing } in template expression")
		}
		t = p.lex.TemplateRest(p.cur)
		p.cur = t
		if t.Kind == TokTemplateTail {
			break
		}
	}
	part(t)
	p.next()
}

func (p *parser) primary() Expr {
	t := p.cur
	switch t.Kind {
	case TokNumber:
		p.checkOctal(t)
		p.next()
		return &NumberLit{Value: t.Num}
	case TokBigInt:
		p.next()
		return &BigIntLit{Raw: t.Lit}
	case TokString:
		p.checkOctal(t)
		p.next()
		return &StringLit{Value: p.hidden(t.Lit), Pos: t.Pos}
	case TokTemplate, TokTemplateHead:
		tl := &TemplateLit{}
		p.templateParts(func(t Token) {
			if t.BadEscape != "" {
				p.fail(t.OctalPos, "%s", t.BadEscape)
			}
			tl.Quasis = append(tl.Quasis, t.Lit)
		}, &tl.Exprs)
		if len(tl.Exprs) == 0 {
			return &StringLit{Value: tl.Quasis[0], Pos: t.Pos}
		}
		return tl
	case TokSlash, TokSlashAssign:
		re := p.lex.RegExp(t)
		p.cur = re
		check := CheckRegExp
		if p.experimentalRegexp && CheckExperimentalRegExp != nil {
			check = CheckExperimentalRegExp
		}
		if check != nil {
			if err := check(re.Lit, re.Flags); err != nil {
				if err.Error() == "Invalid regular expression flags" {
					p.fail(t.Pos, "%s", err.Error())
				}
				p.fail(t.Pos, "Invalid regular expression: /%s/%s: %s", re.Lit, re.Flags, err.Error())
			}
		}
		p.next()
		return &RegExpLit{Pattern: re.Lit, Flags: re.Flags}
	case TokTrue, TokFalse, TokNull, TokThis, TokSuper, TokImport:
		if t.Escaped {
			p.unexpected(t)
		}
		p.next()
		switch t.Kind {
		case TokTrue, TokFalse:
			return &BoolLit{Value: t.Kind == TokTrue}
		case TokNull:
			return &NullLit{}
		case TokThis:
			return &ThisExpr{Pos: t.Pos}
		case TokImport:
			phase := ""
			if p.eat(TokDot) {
				if p.word("defer") && p.peek().Kind == TokLParen {
					phase = p.next().Lit
				} else if !p.word("meta") {
					p.unexpected(p.cur)
				} else if p.module == nil && !p.meta {
					p.fail(p.cur.Pos, "Cannot use 'import.meta' outside a module")
				} else {
					p.next()
					return &ImportMeta{}
				}
			}
			if !p.is(TokLParen) {
				if phase == "" && p.module == nil && p.prevPos == t.Pos {
					p.fail(t.Pos, "Cannot use import statement outside a module")
				}
				p.unexpected(p.cur)
			}
			if p.peek().Kind == TokRParen {
				p.fail(p.cur.Pos, "import() requires a specifier")
			}
			c := &ImportCall{Phase: phase}
			cover, noIn := p.cover, p.noIn
			p.cover, p.noIn = -1, false
			p.next()
			c.Arg = p.assign()
			if p.eat(TokComma) && !p.is(TokRParen) {
				c.Options = p.assign()
				p.eat(TokComma)
			}
			p.expect(TokRParen)
			p.checkCover()
			p.cover, p.noIn = cover, noIn
			return c
		}
		if p.is(TokOptChain) && p.fn.superProp {
			p.fail(t.Pos, "Invalid optional chain from super property")
		}
		if !((p.is(TokLParen) && p.fn.superCall) || ((p.is(TokDot) || p.is(TokLBracket)) && p.fn.superProp)) {
			p.fail(t.Pos, "'super' keyword unexpected here")
		}
		return &SuperExpr{Pos: t.Pos}
	case TokClass:
		return p.class(false)
	case TokFunction:
		return p.funcExpr()
	case TokIdent:
		if t.Lit == "async" && !t.Escaped {
			if n := p.peek(); n.Kind == TokFunction && !n.NewlineBefore {
				return p.funcExpr()
			}
		}
		p.next()
		n := p.identName(t)
		if n == "arguments" && p.fn.noArgs {
			p.fail(t.Pos, "'arguments' is not allowed in class field initializer or static initialization block")
		}
		p.names++
		return &Ident{Name: n, Pos: t.Pos}
	case TokLParen:
		return p.parenOrArrow()
	case TokLBracket:
		p.next()
		noIn := p.noIn
		p.noIn = false
		a := &ArrayLit{Pos: t.Pos}
		for !p.is(TokRBracket) {
			if p.eat(TokComma) {
				a.Elements, a.at = append(a.Elements, nil), append(a.at, 0)
				continue
			}
			a.at = append(a.at, int32(p.cur.Pos))
			if p.eat(TokSpread) {
				a.Elements = append(a.Elements, p.spread())
			} else {
				a.Elements = append(a.Elements, p.assign())
			}
			a.comma = false
			if !p.is(TokRBracket) {
				p.expect(TokComma)
				a.comma = true
			}
		}
		p.next()
		p.noIn = noIn
		return a
	case TokLBrace:
		return p.objectLit()
	}
	p.unexpected(t)
	return nil
}

// patterns reports the first of items, which begin at at, that cannot be a parameter.
func (p *parser) patterns(items []Expr, at []int) {
	for i, e := range items {
		p.binding(e, at[i])
	}
}

func (p *parser) parenOrArrow() Expr {
	start := p.cur.Pos
	arrowOK := p.arrowAt == start
	noIn, saved := p.noIn, p.cover
	p.noIn, p.cover = false, -1
	p.next()
	var items []Expr
	var at []int
	mustArrow := false
	spreadPos := -1
	for !p.is(TokRParen) {
		at = append(at, p.cur.Pos)
		if p.is(TokSpread) {
			spreadPos = p.cur.Pos
			p.next()
			s := p.spread()
			if a, ok := s.Arg.(*AssignExpr); ok && a.Op == TokAssign {
				end := len(strings.TrimRight(p.src[:a.OpPos], " \t\r\n")) - 1
				if id, ok := a.Left.(*Ident); ok {
					end = id.Pos
				}
				p.patterns(items, at)
				p.fail(end, "Rest parameter may not have a default initializer")
			}
			items = append(items, s)
			mustArrow = true
			if p.is(TokComma) {
				p.patterns(items[:len(items)-1], at)
				p.fail(p.prevPos, "Rest parameter must be last formal parameter")
			}
			if !p.is(TokRParen) {
				p.unexpected(p.cur)
			}
			continue
		}
		items = append(items, p.assign())
		if !p.is(TokRParen) {
			p.expect(TokComma)
			mustArrow = p.is(TokRParen)
		}
	}
	end := p.cur
	p.next()
	p.noIn = noIn
	if p.is(TokArrow) {
		if !arrowOK {
			p.fail(p.cur.Pos, "Malformed arrow function parameter list")
		}
		e := p.arrow(items, at, false, start)
		p.cover = saved
		return e
	}
	if mustArrow || len(items) == 0 {
		if spreadPos >= 0 {
			p.fail(spreadPos, "Unexpected token '...'")
		}
		// The closing parenthesis is where the list stopped being an expression.
		p.unexpected(end)
	}
	p.checkCover()
	p.cover = saved
	if len(items) > 1 {
		return &SeqExpr{Exprs: items}
	}
	switch e := items[0].(type) {
	case *Ident:
		e.Paren = true
	case *ArrayLit:
		e.Paren = true
	case *ObjectLit:
		e.Paren = true
	case *LogicalExpr:
		e.paren = true
	case *AssignExpr:
		e.paren = true
	}
	return items[0]
}

func (p *parser) objectLit() Expr {
	o := &ObjectLit{Pos: p.cur.Pos}
	p.next()
	noIn := p.noIn
	p.noIn = false
	proto := false
	for !p.is(TokRBrace) {
		start := p.cur
		x := ObjectProp{Pos: start.Pos}
		if p.eat(TokSpread) {
			x.Kind, x.Pos = "spread", p.cur.Pos
			x.Value = p.assign()
		} else {
			async, gen := false, false
			endName := func(k TokenKind) bool {
				return k == TokColon || k == TokLParen || k == TokComma || k == TokRBrace || k == TokAssign
			}
			if p.word("async") {
				if n := p.peek(); !endName(n.Kind) && !n.NewlineBefore {
					p.next()
					async = true
				}
			}
			if p.eat(TokStar) {
				gen = true
			}
			if !async && !gen && (p.word("get") || p.word("set")) && !endName(p.peek().Kind) {
				x.Kind = p.next().Lit
			}
			t := p.cur
			x.Key = p.propKey(false)
			switch {
			case p.is(TokLParen) || async || gen || x.Kind != "":
				kind := FuncMethod
				switch x.Kind {
				case "get":
					kind = FuncGetter
				case "set":
					kind = FuncSetter
				default:
					x.Kind = "method"
				}
				f := p.function(kind, async, gen, start.Pos)
				f.Name = strings.TrimPrefix(x.Key.Name, value.HiddenPrefix)
				x.Value = &FuncExpr{Fn: f}
			case p.eat(TokColon):
				x.Pos = p.cur.Pos
				x.Value = p.assign()
				if x.Key.Computed == nil && x.Key.Name == "__proto__" {
					x.Kind = "proto"
					if proto && p.cover < 0 {
						p.cover = start.Pos // only an error if this is not a pattern
						p.dup = p.cover
					}
					proto = true
				}
			default:
				if t.Kind != TokIdent || x.Key.Computed != nil {
					p.unexpected(t)
				}
				id := &Ident{Name: p.identName(t), Pos: t.Pos}
				if id.Name == "arguments" && p.fn.noArgs {
					p.fail(t.Pos, "'arguments' is not allowed in class field initializer or static initialization block")
				}
				x.Value, x.shorthand = id, true
				if p.is(TokAssign) {
					if p.cover < 0 {
						p.cover = t.Pos
					}
					p.next()
					x.coverInit = true
					cover := p.cover
					p.cover = -1
					right := p.assign()
					p.checkCover()
					p.cover = cover
					x.Value = &AssignExpr{Op: TokAssign, Left: id, Right: right}
				}
			}
		}
		o.Props = append(o.Props, x)
		if !p.is(TokRBrace) {
			p.expect(TokComma)
			o.comma = p.is(TokRBrace)
		}
	}
	p.next()
	p.noIn = noIn
	return o
}

func sourceLine(src string, pos int) int { return 1 + strings.Count(src[:min(pos, len(src))], "\n") }

func hasSpread(l []Expr) bool {
	for _, e := range l {
		if _, ok := e.(*SpreadExpr); ok {
			return true
		}
	}
	return false
}
