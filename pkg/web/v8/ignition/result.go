package ignition

import "godeep/pkg/web/v8/ast"

// results finds the statements of a script whose values may be what it comes to: a
// constant has a place there, and none anywhere else (V8's src/parsing/rewriter.cc).
type results struct {
	used           map[*ast.ExprStmt]bool
	set, breakable bool
}

func resultsOf(body []ast.Stmt) map[*ast.ExprStmt]bool {
	r := &results{used: map[*ast.ExprStmt]bool{}}
	r.list(body)
	return r.used
}

// list goes from the last statement to the first: only the last value counts, unless
// something can leave in between.
func (r *results) list(l []ast.Stmt) {
	for i := len(l) - 1; i >= 0 && (r.breakable || !r.set); i-- {
		r.stmt(l[i])
	}
}

func (r *results) within(breakable bool, f func()) {
	was := r.breakable
	r.breakable = was || breakable
	f()
	r.breakable = was
}

func (r *results) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.ExprStmt:
		if !r.set {
			r.used[s], r.set = true, true
		}
	case *ast.BlockStmt:
		if s != nil {
			r.list(s.Body)
		}
	case *ast.LabeledStmt:
		r.within(true, func() { r.stmt(s.Body) })
	case *ast.IfStmt:
		after := r.set
		r.stmt(s.Then)
		r.set = after
		if s.Else != nil {
			r.stmt(s.Else)
		}
		r.set = true
	case *ast.WhileStmt:
		r.loop(s.Body)
	case *ast.DoWhileStmt:
		r.loop(s.Body)
	case *ast.ForStmt:
		r.loop(s.Body)
	case *ast.ForInOfStmt:
		r.loop(s.Body)
	case *ast.SwitchStmt:
		r.within(true, func() {
			for i := len(s.Cases) - 1; i >= 0; i-- {
				r.list(s.Cases[i].Body)
			}
		})
		r.set = true
	case *ast.TryStmt:
		if s.Finally != nil && r.breakable {
			r.set = true
			r.list(s.Finally.Body)
			r.set = false
		}
		after := r.set
		r.stmt(s.Try)
		if s.HasCatch {
			r.set = after
			r.stmt(s.Catch)
		}
		r.set = true
	case *ast.WithStmt:
		r.stmt(s.Body)
		r.set = true
	case *ast.BreakStmt, *ast.ContinueStmt:
		r.set = false
	}
}

func (r *results) loop(body ast.Stmt) {
	r.within(true, func() { r.stmt(body) })
	r.set = true
}
