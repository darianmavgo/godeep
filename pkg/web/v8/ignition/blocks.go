package ignition

import "godeep/pkg/web/v8/ast"

// Counts of blocks, for the developer tools' Coverage panel (V8's
// block-coverage-builder.h and source-range-ast-visitor.cc). A script that was parsed
// with its blocks is compiled with an OpCount at the begin of each.

// BlockCount is how often a block has run. To is -1 for one that goes on until the next
// one begins, or the one around it ends.
type BlockCount struct{ From, To, Count int }

type blocks struct {
	*ast.Blocks
	next  map[int]bool // where the source goes on after something: the outermost counts
	ended map[any]bool // the last in a list, after which nothing goes on
}

// parts are the counters of a statement or expression, from 1; 0: none.
type parts struct{ then, els, next, each int32 }

func (c *compiler) parts(n any) (p parts) {
	b := c.blocks
	if b == nil {
		return p
	}
	x := b.Of(n)
	slot := func(s ast.Span) int32 {
		if s.To == 0 {
			return 0
		}
		c.ba.Blocks = append(c.ba.Blocks, BlockCount{From: s.From, To: s.To})
		return int32(len(c.ba.Blocks))
	}
	p.then, p.els = slot(x.Then), slot(x.Else)
	if x.Next > 0 && !b.next[x.Next] {
		if b.next == nil {
			b.next = map[int]bool{}
		}
		b.next[x.Next] = true
		if !b.ended[n] {
			p.next = slot(ast.Span{From: x.Next, To: -1})
		}
	}
	if x.Each {
		p.next, p.each = 0, p.next
	}
	switch n.(type) {
	case *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt, *ast.ThrowStmt:
		p.next = 0 // stays at 0: nothing gets there
	}
	return p
}

// count counts a block, without a change to what the code around it does.
func (c *compiler) count(slot int32) {
	if slot > 0 {
		c.ba.Code = append(c.ba.Code, Instruction{Op: OpCount, A: slot - 1, FBSlot: -1})
	}
}

// counted counts the function itself, in the first of Blocks.
func (c *compiler) counted() {
	if c.blocks != nil {
		c.ba.Blocks = append(c.ba.Blocks, BlockCount{})
		c.count(1)
	}
}

// ends is told of the statement at the end of a list. V8 has some of them in a block of
// its own, which keeps the count after them.
func (c *compiler) ends(s ast.Stmt) {
	b := c.blocks
	if b == nil {
		return
	}
	n := any(s)
	switch s := s.(type) {
	case *ast.LabeledStmt:
		switch s.Body.(type) {
		case *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt, *ast.ThrowStmt, *ast.TryStmt:
		default:
			c.ends(s.Body)
		}
		return
	case *ast.ForStmt:
		if l, ok := s.Init.(*ast.VarDeclList); ok && l.Kind != ast.TokVar {
			return
		}
	case *ast.ForInOfStmt:
		if s.Kind != 0 && s.Kind != ast.TokVar || s.VarInit != nil {
			return
		}
	case *ast.SwitchStmt:
		if s.Scope != nil && len(s.Scope.Vars) > 0 {
			return
		}
	case *ast.TryStmt:
		if n = (ast.CatchOf{S: s}); s.Finally != nil {
			n = ast.FinallyOf{S: s}
		}
	}
	if b.ended == nil {
		b.ended = map[any]bool{}
	}
	b.ended[n] = true
}
