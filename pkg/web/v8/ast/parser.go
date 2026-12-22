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
	lex     *Lexer
	cur     Token
	peek    Token
	prevEnd int
}

func (p *parser) advance() Token {
	prev := p.cur
	p.prevEnd = prev.End
	p.cur = p.peek
	p.peek = p.lex.Next()
	return prev
}

func (p *parser) sliceSrc(start, end int) string {
	if start < 0 || end < start || end > len(p.lex.src) {
		return ""
	}
	return strings.TrimSpace(p.lex.src[start:end])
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
		return p.parseFuncDecl(false)
	case TokIdent:
		if p.cur.Lit == "async" && p.peek.Kind == TokFunction && !p.peek.NewlineBefore {
			p.advance()
			return p.parseFuncDecl(true)
		}
		if p.cur.Kind == TokIdent && p.peek.Kind == TokColon {
			label := p.advance().Lit
			p.advance() // :
			body, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			return &LabeledStmt{Label: label, Body: body}, nil
		}
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.consumeSemi()
		return &ExprStmt{Expr: expr}, nil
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
		var label string
		if p.cur.Kind == TokIdent && !p.cur.NewlineBefore {
			label = p.advance().Lit
		}
		p.consumeSemi()
		return &BreakStmt{Label: label}, nil
	case TokContinue:
		p.advance()
		var label string
		if p.cur.Kind == TokIdent && !p.cur.NewlineBefore {
			label = p.advance().Lit
		}
		p.consumeSemi()
		return &ContinueStmt{Label: label}, nil
	case TokSwitch:
		return p.parseSwitch()
	case TokWith:
		p.advance() // with
		if _, err := p.expect(TokLParen); err != nil {
			return nil, err
		}
		obj, err := p.parseExpr()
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
		return &WithStmt{Object: obj, Body: body}, nil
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
		if p.cur.Kind == TokIdent && p.peek.Kind == TokColon {
			label := p.advance().Lit
			p.advance() // :
			body, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			return &LabeledStmt{Label: label, Body: body}, nil
		}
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
		var decl *VarDecl
		if p.cur.Kind == TokLBracket || p.cur.Kind == TokLBrace {
			pat, err := p.parseBindingPattern()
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
			decl = &VarDecl{Kind: kind, Pattern: pat, Init: initExpr}
		} else {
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
			decl = &VarDecl{Kind: kind, Name: nameTok.Lit, Init: initExpr}
		}
		list.Decls = append(list.Decls, decl)
		if p.cur.Kind != TokComma {
			break
		}
		p.advance()
	}
	return list, nil
}

func (p *parser) parseBindingPattern() (Expr, error) {
	switch p.cur.Kind {
	case TokLBracket:
		return p.parseArrayPattern()
	case TokLBrace:
		return p.parseObjectPattern()
	case TokIdent:
		tok := p.advance()
		return &Ident{Name: tok.Lit}, nil
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q in binding pattern", p.cur.Line, p.cur.Lit)
	}
}

func (p *parser) parseArrayPattern() (*ArrayPattern, error) {
	p.advance() // [
	ap := &ArrayPattern{}
	for p.cur.Kind != TokRBracket && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokComma {
			ap.Elements = append(ap.Elements, nil)
			p.advance()
			continue
		}
		if p.cur.Kind == TokSpread {
			p.advance()
			rest, err := p.parseBindingPattern()
			if err != nil {
				return nil, err
			}
			ap.Rest = rest
			if p.cur.Kind == TokComma {
				p.advance()
			}
			break
		}
		el, err := p.parseBindingPattern()
		if err != nil {
			return nil, err
		}
		if p.cur.Kind == TokAssign {
			p.advance()
			def, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			el = &AssignPattern{Left: el, Right: def}
		}
		ap.Elements = append(ap.Elements, el)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRBracket); err != nil {
		return nil, err
	}
	return ap, nil
}

func (p *parser) parseObjectPattern() (*ObjectPattern, error) {
	p.advance() // {
	op := &ObjectPattern{}
	for p.cur.Kind != TokRBrace && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSpread {
			p.advance()
			rest, err := p.parseBindingPattern()
			if err != nil {
				return nil, err
			}
			op.Rest = rest
			if p.cur.Kind == TokComma {
				p.advance()
			}
			break
		}
		var prop ObjectPatternProp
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
			val, err := p.parseBindingPattern()
			if err != nil {
				return nil, err
			}
			if p.cur.Kind == TokAssign {
				p.advance()
				def, err := p.parseAssign()
				if err != nil {
					return nil, err
				}
				val = &AssignPattern{Left: val, Right: def}
			}
			prop.Value = val
		} else {
			keyTok := p.advance()
			prop.Key = keyTok.Lit
			if p.cur.Kind == TokColon {
				p.advance()
				val, err := p.parseBindingPattern()
				if err != nil {
					return nil, err
				}
				if p.cur.Kind == TokAssign {
					p.advance()
					def, err := p.parseAssign()
					if err != nil {
						return nil, err
					}
					val = &AssignPattern{Left: val, Right: def}
				}
				prop.Value = val
			} else {
				var val Expr = &Ident{Name: prop.Key}
				if p.cur.Kind == TokAssign {
					p.advance()
					def, err := p.parseAssign()
					if err != nil {
						return nil, err
					}
					val = &AssignPattern{Left: val, Right: def}
				}
				prop.Value = val
			}
		}
		op.Props = append(op.Props, prop)
		if p.cur.Kind == TokComma {
			p.advance()
		} else {
			break
		}
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return op, nil
}

func (p *parser) parseFuncDecl(isAsync bool) (*FuncDecl, error) {
	startPos := p.cur.Pos
	p.advance() // function
	isGen := false
	if p.cur.Kind == TokStar {
		isGen = true
		p.advance()
	}
	nameTok, err := p.expect(TokIdent)
	if err != nil {
		return nil, err
	}
	params, patterns, defaults, rest, err := p.parseParamListFull()
	if err != nil {
		return nil, err
	}
	blk, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &FuncDecl{Name: nameTok.Lit, Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Async: isAsync, Generator: isGen, Body: blk.Body, Source: p.sliceSrc(startPos, p.prevEnd)}, nil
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
		Fields:      ce.Fields,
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
		isAsync := false
		isGen := false
		kind := ""
		if p.cur.Kind == TokIdent && p.cur.Lit == "static" && p.peek.Kind == TokLBrace {
			p.advance() // static
			blk, err := p.parseBlock()
			if err != nil {
				return nil, err
			}
			cd.Fields = append(cd.Fields, ClassField{Static: true, StaticBlock: blk.Body})
			continue
		}
		if p.cur.Kind == TokIdent && p.cur.Lit == "static" && p.peek.Kind != TokLParen && p.peek.Kind != TokAssign && p.peek.Kind != TokSemicolon && p.peek.Kind != TokRBrace {
			isStatic = true
			p.advance()
		}
		if p.cur.Kind == TokIdent && p.cur.Lit == "async" && p.peek.Kind != TokLParen && p.peek.Kind != TokAssign && p.peek.Kind != TokSemicolon && p.peek.Kind != TokRBrace && !p.peek.NewlineBefore {
			isAsync = true
			p.advance()
		}
		if p.cur.Kind == TokStar {
			isGen = true
			p.advance()
		}
		if !isAsync && !isGen && p.cur.Kind == TokIdent && (p.cur.Lit == "get" || p.cur.Lit == "set") && p.peek.Kind != TokLParen && p.peek.Kind != TokAssign && p.peek.Kind != TokSemicolon && p.peek.Kind != TokRBrace {
			kind = p.advance().Lit
		}
		var mname string
		var computed Expr
		if p.cur.Kind == TokLBracket {
			p.advance()
			ce, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(TokRBracket); err != nil {
				return nil, err
			}
			computed = ce
		} else {
			tok := p.advance()
			if tok.Kind != TokIdent && tok.Lit == "" {
				return nil, fmt.Errorf("line %d: expected method or field name", tok.Line)
			}
			mname = tok.Lit
		}
		if !isAsync && !isGen && kind == "" && p.cur.Kind != TokLParen {
			var initExpr Expr
			if p.cur.Kind == TokAssign {
				p.advance()
				var err error
				initExpr, err = p.parseAssign()
				if err != nil {
					return nil, err
				}
			}
			p.consumeSemi()
			cd.Fields = append(cd.Fields, ClassField{
				Name:     mname,
				Computed: computed,
				Init:     initExpr,
				Static:   isStatic,
			})
			continue
		}
		params, patterns, defaults, rest, err := p.parseParamListFull()
		if err != nil {
			return nil, err
		}
		blk, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		fn := &FuncExpr{Name: mname, Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Async: isAsync, Generator: isGen, Body: blk.Body}
		if !isStatic && kind == "" && computed == nil && mname == "constructor" {
			cd.Constructor = fn
		} else {
			cd.Methods = append(cd.Methods, ClassMethod{Name: mname, Computed: computed, Kind: kind, Static: isStatic, Fn: fn})
		}
	}
	if _, err := p.expect(TokRBrace); err != nil {
		return nil, err
	}
	return cd, nil
}

func (p *parser) parseParamListFull() ([]string, []Expr, []Expr, bool, error) {
	if _, err := p.expect(TokLParen); err != nil {
		return nil, nil, nil, false, err
	}
	var params []string
	var patterns []Expr
	var defaults []Expr
	hasPatterns := false
	hasDefaults := false
	rest := false
	for p.cur.Kind != TokRParen && p.cur.Kind != TokEOF {
		if p.cur.Kind == TokSpread {
			p.advance()
			rest = true
		}
		var pname string
		var pat Expr
		if p.cur.Kind == TokLBracket || p.cur.Kind == TokLBrace {
			var err error
			pat, err = p.parseBindingPattern()
			if err != nil {
				return nil, nil, nil, false, err
			}
			pname = fmt.Sprintf("__p%d", len(params))
			hasPatterns = true
		} else {
			tok, err := p.expect(TokIdent)
			if err != nil {
				return nil, nil, nil, false, err
			}
			pname = tok.Lit
		}
		params = append(params, pname)
		patterns = append(patterns, pat)
		var defExpr Expr
		if p.cur.Kind == TokAssign {
			p.advance()
			var err error
			defExpr, err = p.parseAssign()
			if err != nil {
				return nil, nil, nil, false, err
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
		return nil, nil, nil, false, err
	}
	if !hasPatterns {
		patterns = nil
	}
	if !hasDefaults {
		defaults = nil
	}
	return params, patterns, defaults, rest, nil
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
	isAwait := false
	if p.cur.Kind == TokIdent && p.cur.Lit == "await" {
		isAwait = true
		p.advance()
	}
	if _, err := p.expect(TokLParen); err != nil {
		return nil, err
	}

	// Check for `for (let/var/const x of/in iter)` or destructuring `for (const [k, v] of iter)`
	if p.cur.Kind == TokVar || p.cur.Kind == TokLet || p.cur.Kind == TokConst {
		declKind := p.advance().Kind
		var name string
		var pat Expr
		var err error
		if p.cur.Kind == TokLBracket || p.cur.Kind == TokLBrace {
			pat, err = p.parseBindingPattern()
			if err != nil {
				return nil, err
			}
		} else {
			nameTok, err := p.expect(TokIdent)
			if err != nil {
				return nil, err
			}
			name = nameTok.Lit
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
			return &ForInOfStmt{IsOf: isOf, IsAwait: isAwait, IsDecl: true, Kind: declKind, Name: name, Pattern: pat, Iter: iter, Body: body}, nil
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
		decls := &VarDeclList{Decls: []*VarDecl{{Kind: declKind, Name: name, Pattern: pat, Init: initExpr}}}
		for p.cur.Kind == TokComma {
			p.advance()
			var d *VarDecl
			if p.cur.Kind == TokLBracket || p.cur.Kind == TokLBrace {
				dp, err := p.parseBindingPattern()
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
				d = &VarDecl{Kind: declKind, Pattern: dp, Init: ie}
			} else {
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
				d = &VarDecl{Kind: declKind, Name: nt.Lit, Init: ie}
			}
			decls.Decls = append(decls.Decls, d)
		}
		return p.finishFor(decls)
	}

	var initS Stmt
	if p.cur.Kind != TokSemicolon {
		// Handle `for (x of iter)` / `for (x in obj)` without declaration
		if p.cur.Kind == TokIdent && (p.peek.Kind == TokIn || (p.peek.Kind == TokIdent && p.peek.Lit == "of")) {
			name := p.advance().Lit
			isOf := p.advance().Lit == "of"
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
			return &ForInOfStmt{IsOf: isOf, IsAwait: isAwait, IsDecl: false, Name: name, Iter: iter, Body: body}, nil
		}
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.cur.Kind == TokIn || (p.cur.Kind == TokIdent && p.cur.Lit == "of") {
			isOf := p.advance().Lit == "of"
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
			if id, ok := e.(*Ident); ok {
				return &ForInOfStmt{IsOf: isOf, IsAwait: isAwait, IsDecl: false, Name: id.Name, Iter: iter, Body: body}, nil
			}
			pat, err := exprToPattern(e)
			if err != nil {
				return nil, err
			}
			return &ForInOfStmt{IsOf: isOf, IsAwait: isAwait, IsDecl: false, Pattern: pat, Iter: iter, Body: body}, nil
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
	// yield / yield* expression
	if p.cur.Kind == TokIdent && p.cur.Lit == "yield" &&
		p.peek.Kind != TokColon && p.peek.Kind != TokDot && p.peek.Kind != TokLParen && p.peek.Kind != TokAssign {
		p.advance()
		if p.cur.Kind == TokSemicolon || p.cur.Kind == TokRBrace || p.cur.Kind == TokRParen || p.cur.Kind == TokRBracket || p.cur.Kind == TokComma || p.cur.Kind == TokEOF || p.cur.NewlineBefore {
			return &YieldExpr{}, nil
		}
		delegate := false
		if p.cur.Kind == TokStar {
			delegate = true
			p.advance()
		}
		arg, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		return &YieldExpr{Delegate: delegate, Arg: arg}, nil
	}
	// async arrow: `async x => ...` or `async (...) => ...`
	if p.cur.Kind == TokIdent && p.cur.Lit == "async" && !p.peek.NewlineBefore {
		if p.peek.Kind == TokIdent {
			// `async x => ...`: an identifier right after `async` on the same
			// line can only start a single-parameter async arrow.
			startPos := p.cur.Pos
			p.advance() // async
			param := p.advance().Lit
			if p.cur.Kind != TokArrow || p.cur.NewlineBefore {
				return nil, fmt.Errorf("line %d: unexpected token %q after async %s", p.cur.Line, p.cur.Lit, param)
			}
			p.advance() // =>
			fn, err := p.parseArrowBody([]string{param}, nil, nil, false)
			if err != nil {
				return nil, err
			}
			fn.Async = true
			fn.Source = p.sliceSrc(startPos, p.prevEnd)
			return fn, nil
		} else if p.peek.Kind == TokLParen {
			p.advance() // async
			fn, err := p.parseParenOrArrow()
			if err != nil {
				return nil, err
			}
			if fe, ok := fn.(*FuncExpr); ok {
				fe.Async = true
			}
			return fn, nil
		}
	}
	// Single-param arrow: `x => ...`
	if p.cur.Kind == TokIdent && p.peek.Kind == TokArrow {
		startPos := p.cur.Pos
		param := p.advance().Lit
		p.advance() // =>
		fn, err := p.parseArrowBody([]string{param}, nil, nil, false)
		if err == nil && fn != nil {
			fn.Source = p.sliceSrc(startPos, p.prevEnd)
		}
		return fn, err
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
		if op == TokAssign {
			switch left.(type) {
			case *ArrayLit, *ObjectLit:
				pat, err := exprToPattern(left)
				if err != nil {
					return nil, err
				}
				left = pat
			}
		}
		return &AssignExpr{Op: op, Left: left, Right: right}, nil
	}
	return left, nil
}

func (p *parser) parseArrowBody(params []string, patterns []Expr, defaults []Expr, rest bool) (*FuncExpr, error) {
	if p.cur.Kind == TokLBrace {
		blk, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return &FuncExpr{Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Body: blk.Body, Arrow: true}, nil
	}
	e, err := p.parseAssign()
	if err != nil {
		return nil, err
	}
	return &FuncExpr{Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Body: []Stmt{&ReturnStmt{Arg: e}}, Arrow: true}, nil
}

func isAssignOp(k TokenKind) bool {
	return k >= TokAssign && k <= TokNullishAssign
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
	case TokIdent:
		if p.cur.Lit == "await" && p.peek.Kind != TokDot && p.peek.Kind != TokLParen && p.peek.Kind != TokColon && p.peek.Kind != TokAssign && p.peek.Kind != TokComma && p.peek.Kind != TokSemicolon && p.peek.Kind != TokRParen && p.peek.Kind != TokRBrace {
			p.advance()
			arg, err := p.parseUnary()
			if err != nil {
				return nil, err
			}
			return &AwaitExpr{Arg: arg}, nil
		}
		return p.parsePostfix()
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
		if p.cur.Kind == TokDot && p.peek.Kind == TokIdent && p.peek.Lit == "target" {
			p.advance() // .
			p.advance() // target
			expr = &NewTargetExpr{}
		} else {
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
		}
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
			if opt && p.cur.Kind == TokLParen {
				args, err := p.parseArgList()
				if err != nil {
					return nil, err
				}
				expr = &CallExpr{Callee: expr, Args: args, Optional: true}
				continue
			}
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
		case TokTemplate, TokTemplateHead:
			// Tagged template: tag`a${x}b` -> tag(strings, x), where strings
			// is the cooked quasis with a .raw array (ECMA-262 13.2.8.3).
			cooked, raw, exprs, err := p.parseTemplateParts()
			if err != nil {
				return nil, err
			}
			expr = &CallExpr{Callee: expr, Args: append([]Expr{taggedStrings(cooked, raw)}, exprs...)}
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
		if p.cur.Kind == TokSpread {
			p.advance()
			arg, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			args = append(args, &SpreadExpr{Arg: arg})
		} else {
			arg, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
		}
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
	case TokBigInt:
		tok := p.advance()
		return &BigIntLit{Raw: tok.Lit}, nil
	case TokString, TokTemplate:
		tok := p.advance()
		return &StringLit{Value: tok.Lit}, nil
	case TokTemplateHead:
		return p.parseTemplateLit()
	case TokRegExp:
		tok := p.advance()
		return &RegExpLit{Pattern: tok.Lit, Flags: tok.Flags}, nil
	case TokSlash, TokSlashAssign:
		reTok := p.lex.RescanRegExp(p.cur.Pos, p.cur.Line)
		if reTok.Kind != TokRegExp {
			return nil, fmt.Errorf("line %d: %s", reTok.Line, reTok.Lit)
		}
		p.cur = p.lex.Next()
		p.peek = p.lex.Next()
		return &RegExpLit{Pattern: reTok.Lit, Flags: reTok.Flags}, nil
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
		if p.cur.Lit == "async" && p.peek.Kind == TokFunction && !p.peek.NewlineBefore {
			p.advance() // async
			return p.parseFuncExpr(true)
		}
		tok := p.advance()
		return &Ident{Name: tok.Lit}, nil
	case TokLParen:
		return p.parseParenOrArrow()
	case TokLBracket:
		return p.parseArrayLit()
	case TokLBrace:
		return p.parseObjectLit()
	case TokFunction:
		return p.parseFuncExpr(false)
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q in expression", p.cur.Line, p.cur.Lit)
	}
}

func (p *parser) parseFuncExpr(isAsync bool) (*FuncExpr, error) {
	startPos := p.cur.Pos
	p.advance() // function
	isGen := false
	if p.cur.Kind == TokStar {
		isGen = true
		p.advance()
	}
	var name string
	if p.cur.Kind == TokIdent {
		name = p.advance().Lit
	}
	params, patterns, defaults, rest, err := p.parseParamListFull()
	if err != nil {
		return nil, err
	}
	blk, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return &FuncExpr{Name: name, Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Async: isAsync, Generator: isGen, Body: blk.Body, Source: p.sliceSrc(startPos, p.prevEnd)}, nil
}

// parseTemplateParts consumes a template (no-substitution or head..tail) and
// returns its cooked and raw strings and substitution expressions.
func (p *parser) parseTemplateParts() (cooked, raw []string, exprs []Expr, err error) {
	rawOf := func(t Token) string {
		s := p.sliceSrc(t.Pos, t.End)
		if len(s) > 0 && (s[0] == '`' || s[0] == '}') {
			s = s[1:]
		}
		if strings.HasSuffix(s, "${") {
			s = s[:len(s)-2]
		} else if strings.HasSuffix(s, "`") {
			s = s[:len(s)-1]
		}
		return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	if p.cur.Kind == TokTemplate {
		t := p.advance()
		return []string{t.Lit}, []string{rawOf(t)}, nil, nil
	}
	head := p.advance()
	cooked, raw = []string{head.Lit}, []string{rawOf(head)}
	for {
		e, err := p.parseExpr()
		if err != nil {
			return nil, nil, nil, err
		}
		exprs = append(exprs, e)
		switch p.cur.Kind {
		case TokTemplateMid:
			t := p.advance()
			cooked, raw = append(cooked, t.Lit), append(raw, rawOf(t))
		case TokTemplateTail:
			t := p.advance()
			return append(cooked, t.Lit), append(raw, rawOf(t)), exprs, nil
		default:
			return nil, nil, nil, fmt.Errorf("line %d: expected template continuation, got %q", p.cur.Line, p.cur.Lit)
		}
	}
}

// taggedStrings builds Object.defineProperty([cooked...], "raw", {value: [raw...]}).
func taggedStrings(cooked, raw []string) Expr {
	strs := func(ss []string) *ArrayLit {
		a := &ArrayLit{}
		for _, s := range ss {
			a.Elements = append(a.Elements, &StringLit{Value: s})
		}
		return a
	}
	return &CallExpr{
		Callee: &MemberExpr{Object: &Ident{Name: "Object"}, Property: "defineProperty"},
		Args: []Expr{strs(cooked), &StringLit{Value: "raw"},
			&ObjectLit{Props: []ObjectProp{{Key: "value", Value: strs(raw)}}}},
	}
}

func (p *parser) parseTemplateLit() (*TemplateLit, error) {
	head := p.advance() // TokTemplateHead
	tl := &TemplateLit{Quasis: []string{head.Lit}}
	for {
		expr, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		tl.Exprs = append(tl.Exprs, expr)
		if p.cur.Kind == TokTemplateMid {
			mid := p.advance()
			tl.Quasis = append(tl.Quasis, mid.Lit)
			continue
		}
		if p.cur.Kind == TokTemplateTail {
			tail := p.advance()
			tl.Quasis = append(tl.Quasis, tail.Lit)
			break
		}
		return nil, fmt.Errorf("line %d: expected template continuation, got %q", p.cur.Line, p.cur.Lit)
	}
	return tl, nil
}

func (p *parser) parseParenOrArrow() (Expr, error) {
	startPos := p.cur.Pos
	p.advance() // (
	// Empty arrow `() => ...`
	if p.cur.Kind == TokRParen {
		p.advance()
		if p.cur.Kind == TokArrow {
			p.advance()
			fn, err := p.parseArrowBody(nil, nil, nil, false)
			if err == nil && fn != nil {
				fn.Source = p.sliceSrc(startPos, p.prevEnd)
			}
			return fn, err
		}
		return nil, fmt.Errorf("line %d: unexpected ()", p.cur.Line)
	}
	// Rest-only arrow `(...rest) => ...`
	if p.cur.Kind == TokSpread {
		p.advance()
		pat, err := p.parseBindingPattern()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(TokRParen); err != nil {
			return nil, err
		}
		if _, err := p.expect(TokArrow); err != nil {
			return nil, err
		}
		var fn *FuncExpr
		if id, ok := pat.(*Ident); ok {
			fn, err = p.parseArrowBody([]string{id.Name}, nil, nil, true)
		} else {
			fn, err = p.parseArrowBody([]string{"__p0"}, []Expr{pat}, nil, true)
		}
		if err == nil && fn != nil {
			fn.Source = p.sliceSrc(startPos, p.prevEnd)
		}
		return fn, err
	}
	// Parse comma-separated items; allow trailing `...rest` inside parens for arrow params.
	var items []Expr
	hasRest := false
	for {
		if p.cur.Kind == TokSpread {
			p.advance()
			arg, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			items = append(items, &SpreadExpr{Arg: arg})
			hasRest = true
			if p.cur.Kind == TokComma {
				p.advance()
			}
			break
		}
		e, err := p.parseAssign()
		if err != nil {
			return nil, err
		}
		items = append(items, e)
		if p.cur.Kind == TokComma {
			p.advance()
			if p.cur.Kind == TokRParen {
				break
			}
			continue
		}
		break
	}
	if _, err := p.expect(TokRParen); err != nil {
		return nil, err
	}
	if p.cur.Kind == TokArrow {
		p.advance()
		params, patterns, defaults, rest, err := exprsToArrowParams(items)
		if err != nil {
			return nil, err
		}
		fn, err := p.parseArrowBody(params, patterns, defaults, rest)
		if err == nil && fn != nil {
			fn.Source = p.sliceSrc(startPos, p.prevEnd)
		}
		return fn, err
	}
	if hasRest {
		return nil, fmt.Errorf("line %d: unexpected spread in parenthesized expression", p.cur.Line)
	}
	if len(items) == 1 {
		return items[0], nil
	}
	return &SeqExpr{Exprs: items}, nil
}

func exprsToArrowParams(items []Expr) ([]string, []Expr, []Expr, bool, error) {
	var params []string
	var patterns []Expr
	var defaults []Expr
	hasPatterns := false
	hasDefaults := false
	rest := false
	for i, item := range items {
		if sp, ok := item.(*SpreadExpr); ok {
			if i != len(items)-1 {
				return nil, nil, nil, false, fmt.Errorf("rest parameter must be last")
			}
			rest = true
			item = sp.Arg
		}
		var def Expr
		if ae, ok := item.(*AssignExpr); ok && ae.Op == TokAssign {
			def = ae.Right
			hasDefaults = true
			item = ae.Left
		}
		if id, ok := item.(*Ident); ok {
			params = append(params, id.Name)
			patterns = append(patterns, nil)
		} else {
			pat, err := exprToPattern(item)
			if err != nil {
				return nil, nil, nil, false, err
			}
			params = append(params, fmt.Sprintf("__p%d", len(params)))
			patterns = append(patterns, pat)
			hasPatterns = true
		}
		defaults = append(defaults, def)
	}
	if !hasPatterns {
		patterns = nil
	}
	if !hasDefaults {
		defaults = nil
	}
	return params, patterns, defaults, rest, nil
}

func exprToPattern(e Expr) (Expr, error) {
	switch v := e.(type) {
	case *Ident, *MemberExpr, *ArrayPattern, *ObjectPattern, *AssignPattern:
		return v, nil
	case *AssignExpr:
		if v.Op != TokAssign {
			return nil, fmt.Errorf("invalid assignment pattern")
		}
		left, err := exprToPattern(v.Left)
		if err != nil {
			return nil, err
		}
		return &AssignPattern{Left: left, Right: v.Right}, nil
	case *ArrayLit:
		ap := &ArrayPattern{}
		for i, el := range v.Elements {
			if el == nil {
				ap.Elements = append(ap.Elements, nil)
				continue
			}
			if id, ok := el.(*Ident); ok && id.Name == "undefined" {
				// Elision placeholder from parseArrayLit
				ap.Elements = append(ap.Elements, nil)
				continue
			}
			if sp, ok := el.(*SpreadExpr); ok {
				if i != len(v.Elements)-1 {
					return nil, fmt.Errorf("rest element must be last")
				}
				rest, err := exprToPattern(sp.Arg)
				if err != nil {
					return nil, err
				}
				ap.Rest = rest
				break
			}
			pat, err := exprToPattern(el)
			if err != nil {
				return nil, err
			}
			ap.Elements = append(ap.Elements, pat)
		}
		return ap, nil
	case *ObjectLit:
		op := &ObjectPattern{}
		for i, pr := range v.Props {
			if pr.Spread {
				if i != len(v.Props)-1 {
					return nil, fmt.Errorf("rest property must be last")
				}
				rest, err := exprToPattern(pr.Value)
				if err != nil {
					return nil, err
				}
				op.Rest = rest
				break
			}
			val, err := exprToPattern(pr.Value)
			if err != nil {
				return nil, err
			}
			op.Props = append(op.Props, ObjectPatternProp{
				Key:      pr.Key,
				Computed: pr.Computed,
				Value:    val,
			})
		}
		return op, nil
	default:
		return nil, fmt.Errorf("invalid destructuring target %T", e)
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
		if p.cur.Kind == TokSpread {
			p.advance()
			el, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			arr.Elements = append(arr.Elements, &SpreadExpr{Arg: el})
		} else {
			el, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			arr.Elements = append(arr.Elements, el)
		}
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
		if p.cur.Kind == TokSpread {
			p.advance()
			val, err := p.parseAssign()
			if err != nil {
				return nil, err
			}
			prop.Spread = true
			prop.Value = val
		} else {
			isAsync := false
			isGen := false
			if p.cur.Kind == TokIdent && p.cur.Lit == "async" &&
				p.peek.Kind != TokColon && p.peek.Kind != TokLParen && p.peek.Kind != TokComma && p.peek.Kind != TokRBrace && !p.peek.NewlineBefore {
				isAsync = true
				p.advance()
			}
			if p.cur.Kind == TokStar {
				isGen = true
				p.advance()
			}
			if !isAsync && !isGen && p.cur.Kind == TokIdent && (p.cur.Lit == "get" || p.cur.Lit == "set") &&
				p.peek.Kind != TokColon && p.peek.Kind != TokLParen && p.peek.Kind != TokComma && p.peek.Kind != TokRBrace {
				prop.Kind = p.advance().Lit
			}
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
				if p.cur.Kind == TokLParen {
					params, patterns, defaults, rest, err := p.parseParamListFull()
					if err != nil {
						return nil, err
					}
					blk, err := p.parseBlock()
					if err != nil {
						return nil, err
					}
					prop.Value = &FuncExpr{Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Async: isAsync, Generator: isGen, Body: blk.Body}
				} else {
					if _, err := p.expect(TokColon); err != nil {
						return nil, err
					}
					val, err := p.parseAssign()
					if err != nil {
						return nil, err
					}
					prop.Value = val
				}
			} else {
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
					params, patterns, defaults, rest, err := p.parseParamListFull()
					if err != nil {
						return nil, err
					}
					blk, err := p.parseBlock()
					if err != nil {
						return nil, err
					}
					prop.Value = &FuncExpr{Name: prop.Key, Params: params, ParamPatterns: patterns, Defaults: defaults, RestParam: rest, Async: isAsync, Generator: isGen, Body: blk.Body}
				} else if p.cur.Kind == TokAssign {
					// CoverInitializedName `{ a = 1 }` for destructuring assignment `({ a = 1 } = obj)`
					p.advance()
					def, err := p.parseAssign()
					if err != nil {
						return nil, err
					}
					prop.Value = &AssignExpr{Op: TokAssign, Left: &Ident{Name: prop.Key}, Right: def}
				} else {
					// Shorthand `{ a }` -> `{ a: a }`
					prop.Value = &Ident{Name: prop.Key}
				}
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
