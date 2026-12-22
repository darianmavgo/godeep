package ignition

import "godeep/pkg/web/v8/ast"

// findCapturedNames walks stmts and returns the set of identifier names
// referenced inside any nested function, arrow function, or class method.
// Any local variable or parameter in the enclosing function whose name is in
// this set must be allocated in the lexical Env rather than a flat register.
func findCapturedNames(stmts []ast.Stmt) map[string]bool {
	captured := make(map[string]bool)
	var walkStmt func(s ast.Stmt, inNested bool)
	var walkExpr func(e ast.Expr, inNested bool)

	walkStmts := func(list []ast.Stmt, inNested bool) {
		for _, s := range list {
			walkStmt(s, inNested)
		}
	}

	walkFunc := func(patterns, defaults []ast.Expr, body []ast.Stmt) {
		for _, p := range patterns {
			if p != nil {
				walkExpr(p, true)
			}
		}
		for _, d := range defaults {
			if d != nil {
				walkExpr(d, true)
			}
		}
		walkStmts(body, true)
	}

	walkStmt = func(s ast.Stmt, inNested bool) {
		if s == nil {
			return
		}
		switch st := s.(type) {
		case *ast.BlockStmt:
			walkStmts(st.Body, inNested)
		case *ast.ExprStmt:
			walkExpr(st.Expr, inNested)
		case *ast.VarDeclList:
			for _, d := range st.Decls {
				if d.Pattern != nil {
					walkExpr(d.Pattern, inNested)
				}
				if d.Init != nil {
					walkExpr(d.Init, inNested)
				}
			}
		case *ast.FuncDecl:
			walkFunc(st.ParamPatterns, st.Defaults, st.Body)
		case *ast.ReturnStmt:
			walkExpr(st.Arg, inNested)
		case *ast.IfStmt:
			walkExpr(st.Cond, inNested)
			walkStmt(st.Then, inNested)
			walkStmt(st.Else, inNested)
		case *ast.WhileStmt:
			walkExpr(st.Cond, inNested)
			walkStmt(st.Body, inNested)
		case *ast.DoWhileStmt:
			walkStmt(st.Body, inNested)
			walkExpr(st.Cond, inNested)
		case *ast.ForStmt:
			walkStmt(st.Init, inNested)
			walkExpr(st.Cond, inNested)
			walkExpr(st.Post, inNested)
			walkStmt(st.Body, inNested)
		case *ast.ForInOfStmt:
			walkExpr(st.Pattern, inNested)
			walkExpr(st.Iter, inNested)
			walkStmt(st.Body, inNested)
		case *ast.LabeledStmt:
			walkStmt(st.Body, inNested)
		case *ast.SwitchStmt:
			walkExpr(st.Discriminant, inNested)
			for _, cs := range st.Cases {
				walkExpr(cs.Test, inNested)
				walkStmts(cs.Body, inNested)
			}
		case *ast.TryStmt:
			walkStmts(st.Try, inNested)
			walkStmts(st.Catch, inNested)
			walkStmts(st.Finally, inNested)
		case *ast.ThrowStmt:
			walkExpr(st.Arg, inNested)
		case *ast.ClassDecl:
			if st.SuperExpr != nil {
				walkExpr(st.SuperExpr, inNested)
			}
			if st.Constructor != nil {
				walkFunc(st.Constructor.ParamPatterns, st.Constructor.Defaults, st.Constructor.Body)
			}
			for _, m := range st.Methods {
				walkExpr(m.Computed, inNested)
				if m.Fn != nil {
					walkFunc(m.Fn.ParamPatterns, m.Fn.Defaults, m.Fn.Body)
				}
			}
		}
	}

	walkExpr = func(e ast.Expr, inNested bool) {
		if e == nil {
			return
		}
		switch ex := e.(type) {
		case *ast.Ident:
			if inNested {
				captured[ex.Name] = true
			}
		case *ast.ArrayLit:
			for _, el := range ex.Elements {
				walkExpr(el, inNested)
			}
		case *ast.ObjectLit:
			for _, p := range ex.Props {
				walkExpr(p.Computed, inNested)
				walkExpr(p.Value, inNested)
			}
		case *ast.FuncExpr:
			walkFunc(ex.ParamPatterns, ex.Defaults, ex.Body)
		case *ast.ClassExpr:
			if ex.SuperExpr != nil {
				walkExpr(ex.SuperExpr, inNested)
			}
			if ex.Constructor != nil {
				walkFunc(ex.Constructor.ParamPatterns, ex.Constructor.Defaults, ex.Constructor.Body)
			}
			for _, m := range ex.Methods {
				walkExpr(m.Computed, inNested)
				if m.Fn != nil {
					walkFunc(m.Fn.ParamPatterns, m.Fn.Defaults, m.Fn.Body)
				}
			}
		case *ast.TemplateLit:
			for _, sub := range ex.Exprs {
				walkExpr(sub, inNested)
			}
		case *ast.SpreadExpr:
			walkExpr(ex.Arg, inNested)
		case *ast.ArrayPattern:
			for _, el := range ex.Elements {
				walkExpr(el, inNested)
			}
			walkExpr(ex.Rest, inNested)
		case *ast.ObjectPattern:
			for _, p := range ex.Props {
				walkExpr(p.Computed, inNested)
				walkExpr(p.Value, inNested)
			}
			walkExpr(ex.Rest, inNested)
		case *ast.AssignPattern:
			walkExpr(ex.Left, inNested)
			walkExpr(ex.Right, inNested)
		case *ast.YieldExpr:
			walkExpr(ex.Arg, inNested)
		case *ast.AwaitExpr:
			walkExpr(ex.Arg, inNested)
		case *ast.UnaryExpr:
			walkExpr(ex.Arg, inNested)
		case *ast.UpdateExpr:
			walkExpr(ex.Arg, inNested)
		case *ast.BinaryExpr:
			walkExpr(ex.Left, inNested)
			walkExpr(ex.Right, inNested)
		case *ast.LogicalExpr:
			walkExpr(ex.Left, inNested)
			walkExpr(ex.Right, inNested)
		case *ast.CondExpr:
			walkExpr(ex.Cond, inNested)
			walkExpr(ex.Then, inNested)
			walkExpr(ex.Else, inNested)
		case *ast.AssignExpr:
			walkExpr(ex.Left, inNested)
			walkExpr(ex.Right, inNested)
		case *ast.MemberExpr:
			walkExpr(ex.Object, inNested)
			walkExpr(ex.Index, inNested)
		case *ast.CallExpr:
			walkExpr(ex.Callee, inNested)
			for _, a := range ex.Args {
				walkExpr(a, inNested)
			}
		case *ast.NewExpr:
			walkExpr(ex.Callee, inNested)
			for _, a := range ex.Args {
				walkExpr(a, inNested)
			}
		case *ast.SeqExpr:
			for _, sub := range ex.Exprs {
				walkExpr(sub, inNested)
			}
		}
	}

	walkStmts(stmts, false)
	return captured
}

// findDeclaredLocals returns all variable/function/class names declared inside
// stmts (non-recursive into nested functions) so we know whether any local is captured.
func findDeclaredLocals(stmts []ast.Stmt) map[string]bool {
	decls := make(map[string]bool)
	var walk func(s ast.Stmt)
	walkList := func(list []ast.Stmt) {
		for _, s := range list {
			walk(s)
		}
	}
	var collectPattern func(e ast.Expr)
	collectPattern = func(e ast.Expr) {
		switch p := e.(type) {
		case *ast.Ident:
			decls[p.Name] = true
		case *ast.AssignPattern:
			collectPattern(p.Left)
		case *ast.ArrayPattern:
			for _, el := range p.Elements {
				collectPattern(el)
			}
			collectPattern(p.Rest)
		case *ast.ObjectPattern:
			for _, pr := range p.Props {
				collectPattern(pr.Value)
			}
			collectPattern(p.Rest)
		}
	}
	walk = func(s ast.Stmt) {
		if s == nil {
			return
		}
		switch st := s.(type) {
		case *ast.BlockStmt:
			walkList(st.Body)
		case *ast.VarDeclList:
			for _, d := range st.Decls {
				if d.Pattern != nil {
					collectPattern(d.Pattern)
				} else if d.Name != "" {
					decls[d.Name] = true
				}
			}
		case *ast.FuncDecl:
			if st.Name != "" {
				decls[st.Name] = true
			}
		case *ast.ClassDecl:
			if st.Name != "" {
				decls[st.Name] = true
			}
		case *ast.IfStmt:
			walk(st.Then)
			walk(st.Else)
		case *ast.WhileStmt:
			walk(st.Body)
		case *ast.DoWhileStmt:
			walk(st.Body)
		case *ast.ForStmt:
			walk(st.Init)
			walk(st.Body)
		case *ast.ForInOfStmt:
			if st.IsDecl {
				if st.Pattern != nil {
					collectPattern(st.Pattern)
				} else if st.Name != "" {
					decls[st.Name] = true
				}
			}
			walk(st.Body)
		case *ast.LabeledStmt:
			walk(st.Body)
		case *ast.SwitchStmt:
			for _, cs := range st.Cases {
				walkList(cs.Body)
			}
		case *ast.TryStmt:
			walkList(st.Try)
			if st.HasCatch && st.CatchParam != "" {
				decls[st.CatchParam] = true
			}
			walkList(st.Catch)
			walkList(st.Finally)
		}
	}
	walkList(stmts)
	return decls
}

func collectPatternNames(e ast.Expr, out map[string]bool) {
	switch p := e.(type) {
	case *ast.Ident:
		out[p.Name] = true
	case *ast.AssignPattern:
		collectPatternNames(p.Left, out)
	case *ast.ArrayPattern:
		for _, el := range p.Elements {
			collectPatternNames(el, out)
		}
		collectPatternNames(p.Rest, out)
	case *ast.ObjectPattern:
		for _, pr := range p.Props {
			collectPatternNames(pr.Value, out)
		}
		collectPatternNames(p.Rest, out)
	}
}
