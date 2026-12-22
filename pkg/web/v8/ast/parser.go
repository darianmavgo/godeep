package ast

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Parse parses JavaScript source code into an AST Program.
func Parse(src string) (*Program, error) {
	p := &parser{lex: NewLexer(src)}
	p.advance()
	p.advance()
	prog := &Program{}
	for p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSemicolon {
			p.advance()
			continue
		}
		stmt, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		if stmt != nil {
			prog.Body = append(prog.Body, stmt)
		}
	}
	return prog, nil
}

type parser struct {
	lex  *Lexer
	cur  Token
	peek Token
}

func (p *parser) advance() Token {
	prev := p.cur
	p.cur = p.peek
	p.peek = p.lex.Next()
	return prev
}

func (p *parser) expect(k TokenKind) (Token, error) {
	if p.cur.Kind != k {
		return Token{}, fmt.Errorf("line %d: unexpected token %q", p.cur.Line, p.cur.Lit)
	}
	return p.advance(), nil
}

func (p *parser) consumeSemi() {
	if p.cur.Kind == TokSemicolon {
		p.advance()
	}
}

func (p *parser) parseStmt() (Stmt, error) {
	switch p.cur.Kind {
	case TokLBrace:
		return p.parseBlock()
	case TokVar, TokLet, TokConst:
		s, err := p.parseVarDeclList()
		if err != nil {
			return nil, err
		}
		p.consumeSemi()
		return s, nil
	case TokFunction:
		return p.parseFuncDecl()
	case TokClass:
		return p.parseClassDecl()
	case TokReturn:
		return p.parseReturn()
	case TokIf:
		return p.parseIf()
	case TokWhile:
		return p.parseWhile()
	case TokDo:
		return p.parseDoWhile()
	case TokFor:
		return p.parseFor()
	case TokBreak:
		p.advance()
		p.consumeSemi()
		return &BreakStmt{}, nil
	case TokContinue:
		p.advance()
		p.consumeSemi()
		return &ContinueStmt{}, nil
	case TokSwitch:
		return p.parseSwitch()
	case TokTry:
		return p.parseTry()
	case TokThrow:
		p.advance()
		arg, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.consumeSemi()
		return &ThrowStmt{Arg: arg}, nil
	case TokSemicolon:
		p.advance()
		return nil, nil
	default:
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.consumeSemi()
		return &ExprStmt{Expr: expr}, nil
	}
}

func (p *parser) parseBlock() (*BlockStmt, error) {
	if _, err := p.expect(TokLBrace); err != nil {
		return nil, err
	}
	blk := &BlockStmt{}
	for p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSemicolon {
			p.advance()
			continue
		}
		s, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		if s != nil {
			blk.Body = append(blk.Body, s)
		}
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return blk, nil
}

func (p *parser) parseVarDeclList() (*VarDeclList, error) {
	kind := p.advance().Kind
	list := &VarDeclList{}
	for {
		nameTok, err := p.expect(TokIdent)
		if err != nil {
			return nil, err
		}
		var initExpr Expr
		if p.cur.Kind == TokAssign {
			p.advance()
			initExpr, err = p.parseAssign()
			if err != nil {
				return nil, err
			}
		}
		list.Decls = append(list.Decls, &VarDecl{Kind: kind, Name: nameTok.Lit, Init: initExpr})
		if p.cur.Kind != TokComma {
			break
		}
		p.advance()
	}
	return list, nil
}

func (p *parser) parseFuncDecl() (*FuncDecl, error) {
	p.advance() // function
	nameTok, err := p.expect(TokIdent)
	if err != nil {
		return nil, err
	}
	params, defaults, rest, err := p.parseParamListFull()
	if err != nil {
		return nil, err
	}
	blk, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &FuncDecl{Name: nameTok.Lit, Params: params, Defaults: defaults, RestParam: rest, Body: blk.Body}, nil
}

func (p *parser) parseClassDecl() (*ClassDecl, error) {
	ce, err := p.parseClass(true)
	if err != nil {
		return nil, err
	}
	return &ClassDecl{
		Name:        ce.Name,
		SuperName:   ce.SuperName,
		SuperExpr:   ce.SuperExpr,
		Constructor: ce.Constructor,
		Methods:     ce.Methods,
	}, nil
}

func (p *parser) parseClass(requireName bool) (*ClassExpr, error) {
	p.advance() // class
	cd := &ClassExpr{}
	if p.cur.Kind == TokIdent {
		cd.Name = p.advance().Lit
	} else if requireName {
		return nil, fmt.Errorf("line %d: expected class name", p.cur.Line)
	}
	if p.cur.Kind == TokExtends {
		p.advance()
		supExpr, err := p.parseMemberOnly()
		if err != nil {
			return nil, err
		}
		cd.SuperExpr = supExpr
		if id, ok := supExpr.(*Ident); ok {
			cd.SuperName = id.Name
		}
	}
	if _, err := p.expect(TokLBrace); err != nil {
		return nil, err
	}
	for p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSemicolon {
			p.advance()
			continue
		}
		isStatic := false
		kind := ""
		if p.cur.Kind == TokIdent && p.cur.Lit == "static" && p.peek.Kind != TokLParen {
			isStatic = true
			p.advance()
		}
		if p.cur.Kind == TokIdent && (p.cur.Lit == "get" || p.cur.Lit == "set") && p.peek.Kind != TokLParen {
			kind = p.advance().Lit
		}
		mname := p.advance()
		if mname.Kind != TokIdent && mname.Lit == "" {
			return nil, fmt.Errorf("line %d: expected method name", mname.Line)
		}
		params, defaults, rest, err := p.parseParamListFull()
		if err != nil {
			return nil, err
		}
		blk, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		fn := &FuncExpr{Name: mname.Lit, Params: params, Defaults: defaults, RestParam: rest, Body: blk.Body}
		if !isStatic && kind == "" && mname.Lit == "constructor" {
			cd.Constructor = fn
		} else {
			cd.Methods = append(cd.Methods, ClassMethod{Name: mname.Lit, Kind: kind, Static: isStatic, Fn: fn})
		}
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return cd, nil
}

func (p *parser) parseParamListFull() ([]string, []Expr, bool, error) {
	if _, err := p.expect(TokLParen); err != nil {
		return nil, nil, false, err
	}
	var params []string
	var defaults []Expr
	hasDefaults := false
	rest := false
	for p.cur.Kind != TokRParen && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSpread {
			p.advance()
			rest = true
		}
		tok, err := p.expect(TokIdent)
		if err != nil {
			return nil, nil, false, err
		}
		params = append(params, tok.Lit)
		var defExpr Expr
		if p.cur.Kind == TokAssign {
			p.advance()
			defExpr, err = p.parseAssign()
			if err != nil {
				return nil, nil, false, err
			}
			hasDefaults = true
		}
		defaults = append(defaults, defExpr)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, nil, false, err
	}
	if !hasDefaults {
		defaults = nil
	}
	return params, defaults, rest, nil
}

func (p *parser) parseReturn() (*ReturnStmt, error) {
	p.advance() // return
	if p.cur.Kind == TokSemicolon || p.cur.Kind == TokRBrace || p.cur.Kind == TokEOF || p.cur.NewlineBefore {
		p.consumeSemi()
		return &ReturnStmt{}, nil
	}
	arg, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.consumeSemi()
	return &ReturnStmt{Arg: arg}, nil
}

func (p *parser) parseIf() (*IfStmt, error) {
	p.advance() // if
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	thenS, err := p.parseStmt()
	if err != nil {
		return nil, err
	}
	var elseS Stmt
	if p.cur.Kind == TokElse {
		p.advance()
		elseS, err = p.parseStmt()
		if err != nil {
			return nil, err
		}
	}
	return &IfStmt{Cond: cond, Then: thenS, Else: elseS}, nil
}

func (p *parser) parseWhile() (*WhileStmt, error) {
	p.advance() // while
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	body, err := p.parseStmt()
	if err != nil {
		return nil, err
	}
	return &WhileStmt{Cond: cond, Body: body}, nil
}

func (p *parser) parseDoWhile() (*DoWhileStmt, error) {
	p.advance() // do
	body, err := p.parseStmt()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokWhile); err != nil {
		return nil, err
	}
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	p.consumeSemi()
	return &DoWhileStmt{Body: body, Cond: cond}, nil
}

func (p *parser) parseFor() (Stmt, error) {
	p.advance() // for
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}

	// Check for `for (let/var/const x of/in iter)`
	if p.cur.Kind == TokVar || p.cur.Kind == TokLet || p.cur.Kind == TokConst {
		declKind := p.advance().Kind
		nameTok, err := p.expect(TokIdent)
		if err != nil {
			return nil, err
		}
		if p.cur.Kind == TokIn || (p.cur.Kind == TokIdent && p.cur.Lit == "of") {
			isOf := p.cur.Lit == "of"
			p.advance()
			iter, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokRParen); err != nil {
				return nil, err
			}
			body, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			return &ForInOfStmt{IsOf: isOf, IsDecl: true, Name: nameTok.Lit, Iter: iter, Body: body}, nil
		}
		// Normal C-style for with var decl
		var initExpr Expr
		if p.cur.Kind == TokAssign {
			p.advance()
			initExpr, err = p.parseAssign()
			if err != nil {
				return nil, err
			}
		}
		decls := &VarDeclList{Decls: []*VarDecl{{Kind: declKind, Name: nameTok.Lit, Init: initExpr}}}
		for p.cur.Kind == TokComma {
			p.advance()
			nt, err := p.expect(TokIdent)
			if err != nil {
				return nil, err
			}
			var ie Expr
			if p.cur.Kind == TokAssign {
				p.advance()
				ie, err = p.parseAssign()
				if err != nil {
					return nil, err
				}
			}
			decls.Decls = append(decls.Decls, &VarDecl{Kind: declKind, Name: nt.Lit, Init: ie})
		}
		return p.finishFor(decls)
	}

	var initS Stmt
	if p.cur.Kind != TokSemicolon {
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		initS = &ExprStmt{Expr: e}
	}
	return p.finishFor(initS)
}

func (p *parser) finishFor(initS Stmt) (*ForStmt, error) {
	if _, err := p.expect(TokSemicolon); err != nil {
		return nil, err
	}
	var cond Expr
	if p.cur.Kind != TokSemicolon {
		var err error
		cond, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(TokSemicolon); err != nil {
		return nil, err
	}
	var post Expr
	if p.cur.Kind != TokRParen {
		var err error
		post, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	body, err := p.parseStmt()
	if err != nil {
		return nil, err
	}
	return &ForStmt{Init: initS, Cond: cond, Post: post, Body: body}, nil
}

func (p *parser) parseSwitch() (*SwitchStmt, error) {
	p.advance() // switch
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}
	disc, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	if _, err := p.expect(TokLBrace); err != nil {
		return nil, err
	}
	sw := &SwitchStmt{Discriminant: disc}
	for p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
		var c SwitchCase
		if p.cur.Kind == TokCase {
			p.advance()
			c.Test, err = p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokColon); err != nil {
				return nil, err
			}
		} else if p.cur.Kind == TokDefault {
			p.advance()
			if _, err := p.expect(TokColon); err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("line %d: expected case or default", p.cur.Line)
		}
		for p.cur.Kind != TokCase && p.cur.Kind != TokDefault && p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
			s, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			if s != nil {
				c.Body = append(c.Body, s)
			}
		}
		sw.Cases = append(sw.Cases, c)
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return sw, nil
}

func (p *parser) parseTry() (*TryStmt, error) {
	p.advance() // try
	tryBlk, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	ts := &TryStmt{Try: tryBlk.Body}
	if p.cur.Kind == TokCatch {
		p.advance()
		ts.HasCatch = true
		if p.cur.Kind == TokLParen {
			p.advance()
			id, err := p.expect(TokIdent)
			if err != nil {
				return nil, err
			}
			ts.CatchParam = id.Lit
			if _, err := p.expect(TokRParen); err != nil {
				return nil, err
			}
		}
		cb, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		ts.Catch = cb.Body
	}
	if p.cur.Kind == TokFinally {
		p.advance()
		fb, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		ts.Finally = fb.Body
	}
	return ts, nil
}

// --- Expressions ---

func (p *parser) parseExpr() (Expr, error) {
	first, err := p.parseAssign()
	if err != nil {
		return nil, err
	}
	if p.cur.Kind != TokComma {
		return first, nil
	}
	exprs := []Expr{first}
	for p.cur.Kind == TokComma {
		p.advance()
		next, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, next)
	}
	return &SeqExpr{Exprs: exprs}, nil
}

func (p *parser) parseAssign() (Expr, error) {
	// Single-param arrow: `x => ...`
	if p.cur.Kind == TokIdent && p.peek.Kind == TokArrow {
		param := p.advance().Lit
		p.advance() // =>
		return p.parseArrowBody([]string{param})
	}
	left, err := p.parseCond()
	if err != nil {
		return nil, err
	}
	if isAssignOp(p.cur.Kind) {
		op := p.advance().Kind
		right, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		return &AssignExpr{Op: op, Left: left, Right: right}, nil
	}
	return left, nil
}

func (p *parser) parseArrowBody(params []string) (*FuncExpr, error) {
	if p.cur.Kind == TokLBrace {
		blk, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return &FuncExpr{Params: params, Body: blk.Body, Arrow: true}, nil
	}
	e, err := p.parseAssign()
	if err != nil {
		return nil, err
	}
	return &FuncExpr{Params: params, Body: []Stmt{&ReturnStmt{Arg: e}}, Arrow: true}, nil
}

func isAssignOp(k TokenKind) bool {
	return k >= TokAssign && k <= TokUShrAssign
}

func (p *parser) parseCond() (Expr, error) {
	cond, err := p.parseBinary(1)
	if err != nil {
		return nil, err
	}
	if p.cur.Kind == TokQuestion {
		p.advance()
		thenE, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(TokColon); err != nil {
			return nil, err
		}
		elseE, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		return &CondExpr{Cond: cond, Then: thenE, Else: elseE}, nil
	}
	return cond, nil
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
	default:
		return 0
	}
}

func (p *parser) parseBinary(minPrec int) (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		prec := binaryPrec(p.cur.Kind)
		if prec < minPrec {
			break
		}
		op := p.advance().Kind
		nextMin := prec + 1
		if op == TokStarStar {
			nextMin = prec // right-associative
		}
		right, err := p.parseBinary(nextMin)
		if err != nil {
			return nil, err
		}
		if op == TokAnd || op == TokOr || op == TokNullish {
			left = &LogicalExpr{Op: op, Left: left, Right: right}
		} else {
			left = &BinaryExpr{Op: op, Left: left, Right: right}
		}
	}
	return left, nil
}

func (p *parser) parseUnary() (Expr, error) {
	switch p.cur.Kind {
	case TokNot, TokMinus, TokPlus, TokBitNot, TokTypeof, TokVoid, TokDelete:
		op := p.advance().Kind
		arg, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: op, Arg: arg}, nil
	case TokInc, TokDec:
		op := p.advance().Kind
		arg, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UpdateExpr{Op: op, Arg: arg, Prefix: true}, nil
	default:
		return p.parsePostfix()
	}
}

func (p *parser) parsePostfix() (Expr, error) {
	expr, err := p.parseCallOrMember()
	if err != nil {
		return nil, err
	}
	if (p.cur.Kind == TokInc || p.cur.Kind == TokDec) && !p.cur.NewlineBefore {
		op := p.advance().Kind
		return &UpdateExpr{Op: op, Arg: expr, Prefix: false}, nil
	}
	return expr, nil
}

func (p *parser) parseCallOrMember() (Expr, error) {
	var expr Expr
	var err error
	if p.cur.Kind == TokNew {
		p.advance()
		callee, err := p.parseMemberOnly()
		if err != nil {
			return nil, err
		}
		var args []Expr
		if p.cur.Kind == TokLParen {
			args, err = p.parseArgList()
			if err != nil {
				return nil, err
			}
		}
		expr = &NewExpr{Callee: callee, Args: args}
	} else {
		expr, err = p.parsePrimary()
		if err != nil {
			return nil, err
		}
	}
	for {
		switch p.cur.Kind {
		case TokDot, TokOptChain:
			opt := p.advance().Kind == TokOptChain
			if opt && p.cur.Kind == TokLBracket {
				p.advance()
				idx, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				if _, err := p.expect(TokRBracket); err != nil {
					return nil, err
				}
				expr = &MemberExpr{Object: expr, Index: idx, Computed: true, Optional: true}
				continue
			}
			propTok := p.advance()
			if propTok.Kind != TokIdent && propTok.Lit == "" {
				return nil, fmt.Errorf("line %d: expected property name", propTok.Line)
			}
			expr = &MemberExpr{Object: expr, Property: propTok.Lit, Optional: opt}
		case TokLBracket:
			p.advance()
			idx, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokRBracket); err != nil {
				return nil, err
			}
			expr = &MemberExpr{Object: expr, Index: idx, Computed: true}
		case TokLParen:
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			expr = &CallExpr{Callee: expr, Args: args}
		default:
			return expr, nil
		}
	}
}

func (p *parser) parseMemberOnly() (Expr, error) {
	expr, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		if p.cur.Kind == TokDot {
			p.advance()
			propTok := p.advance()
			expr = &MemberExpr{Object: expr, Property: propTok.Lit}
		} else if p.cur.Kind == TokLBracket {
			p.advance()
			idx, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokRBracket); err != nil {
				return nil, err
			}
			expr = &MemberExpr{Object: expr, Index: idx, Computed: true}
		} else {
			return expr, nil
		}
	}
}

func (p *parser) parseArgList() ([]Expr, error) {
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}
	var args []Expr
	for p.cur.Kind != TokRParen && p.cur.Kind != TokEOF {
		arg, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	return args, nil
}

func (p *parser) parsePrimary() (Expr, error) {
	switch p.cur.Kind {
	case TokNumber:
		tok := p.advance()
		return parseNumberLit(tok.Lit)
	case TokString, TokTemplate:
		tok := p.advance()
		return &StringLit{Value: tok.Lit}, nil
	case TokTrue:
		p.advance()
		return &BoolLit{Value: true}, nil
	case TokFalse:
		p.advance()
		return &BoolLit{Value: false}, nil
	case TokNull:
		p.advance()
		return &NullLit{}, nil
	case TokThis:
		p.advance()
		return &ThisExpr{}, nil
	case TokSuper:
		p.advance()
		return &SuperExpr{}, nil
	case TokClass:
		return p.parseClass(false)
	case TokIdent:
		tok := p.advance()
		return &Ident{Name: tok.Lit}, nil
	case TokLParen:
		return p.parseParenOrArrow()
	case TokLBracket:
		return p.parseArrayLit()
	case TokLBrace:
		return p.parseObjectLit()
	case TokFunction:
		p.advance()
		var name string
		if p.cur.Kind == TokIdent {
			name = p.advance().Lit
		}
		params, defaults, rest, err := p.parseParamListFull()
		if err != nil {
			return nil, err
		}
		blk, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return &FuncExpr{Name: name, Params: params, Defaults: defaults, RestParam: rest, Body: blk.Body}, nil
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q in expression", p.cur.Line, p.cur.Lit)
	}
}

func (p *parser) parseParenOrArrow() (Expr, error) {
	p.advance() // (
	// Empty arrow `() => ...`
	if p.cur.Kind == TokRParen {
		p.advance()
		if p.cur.Kind == TokArrow {
			p.advance()
			return p.parseArrowBody(nil)
		}
		return nil, fmt.Errorf("line %d: unexpected ()", p.cur.Line)
	}
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	if p.cur.Kind == TokArrow {
		p.advance()
		params, err := exprToParams(expr)
		if err != nil {
			return nil, err
		}
		return p.parseArrowBody(params)
	}
	return expr, nil
}

func exprToParams(e Expr) ([]string, error) {
	switch v := e.(type) {
	case *Ident:
		return []string{v.Name}, nil
	case *SeqExpr:
		out := make([]string, 0, len(v.Exprs))
		for _, sub := range v.Exprs {
			id, ok := sub.(*Ident)
			if !ok {
				return nil, fmt.Errorf("invalid arrow parameter")
			}
			out = append(out, id.Name)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("invalid arrow parameter list")
	}
}

func (p *parser) parseArrayLit() (*ArrayLit, error) {
	p.advance() // [
	arr := &ArrayLit{}
	for p.cur.Kind != TokRBracket && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokComma {
			arr.Elements = append(arr.Elements, &Ident{Name: "undefined"})
			p.advance()
			continue
		}
		el, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		arr.Elements = append(arr.Elements, el)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRBracket); err != nil {
		return nil, err
	}
	return arr, nil
}

func (p *parser) parseObjectLit() (*ObjectLit, error) {
	p.advance() // {
	obj := &ObjectLit{}
	for p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
		var prop ObjectProp
		if p.cur.Kind == TokLBracket {
			p.advance()
			ce, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokRBracket); err != nil {
				return nil, err
			}
			prop.Computed = ce
			if _, err := p.expect(TokColon); err != nil {
				return nil, err
			}
			val, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			prop.Value = val
		} else {
			if p.cur.Kind == TokIdent && (p.cur.Lit == "get" || p.cur.Lit == "set") &&
				p.peek.Kind != TokColon && p.peek.Kind != TokLParen && p.peek.Kind != TokComma && p.peek.Kind != TokRBrace {
				prop.Kind = p.advance().Lit
			}
			keyTok := p.advance()
			prop.Key = keyTok.Lit
			if p.cur.Kind == TokColon {
				p.advance()
				val, err := p.parseAssign()
				if err != nil {
					return nil, err
				}
				prop.Value = val
			} else if p.cur.Kind == TokLParen {
				params, defaults, rest, err := p.parseParamListFull()
				if err != nil {
					return nil, err
				}
				blk, err := p.parseBlock()
				if err != nil {
					return nil, err
				}
				prop.Value = &FuncExpr{Name: prop.Key, Params: params, Defaults: defaults, RestParam: rest, Body: blk.Body}
			} else {
				// Shorthand `{ a }` -> `{ a: a }`
				prop.Value = &Ident{Name: prop.Key}
			}
		}
		obj.Props = append(obj.Props, prop)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return obj, nil
}

func parseNumberLit(raw string) (*NumberLit, error) {
	if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
		v, err := strconv.ParseInt(raw[2:], 16, 64)
		if err == nil {
			return &NumberLit{Raw: raw, Value: float64(v), IsInt: true, Int64: v}, nil
		}
	} else if strings.HasPrefix(raw, "0b") || strings.HasPrefix(raw, "0B") {
		v, err := strconv.ParseInt(raw[2:], 2, 64)
		if err == nil {
			return &NumberLit{Raw: raw, Value: float64(v), IsInt: true, Int64: v}, nil
		}
	} else if strings.HasPrefix(raw, "0o") || strings.HasPrefix(raw, "0O") {
		v, err := strconv.ParseInt(raw[2:], 8, 64)
		if err == nil {
			return &NumberLit{Raw: raw, Value: float64(v), IsInt: true, Int64: v}, nil
		}
	}
	if !strings.ContainsAny(raw, ".eE") {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= math.MinInt32 && v <= math.MaxInt32 {
			return &NumberLit{Raw: raw, Value: float64(v), IsInt: true, Int64: v}, nil
		}
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, err
	}
	return &NumberLit{Raw: raw, Value: f}, nil
}
