package ast

// Blocks are the parts of a script that can run more or less often than what is around
// them (V8's ast-source-ranges.h). The parser keeps them if Options.Blocks says so, for
// the counts of the developer tools' Coverage panel.
type Blocks struct{ at map[any]Block }

// Span is a piece of the source, from the first letter to after the last; To is 0 if
// there is none.
type Span struct{ From, To int }

// Block has the parts of one statement or expression. Next is where the source goes on
// after it, or 0.
type Block struct {
	Then, Else Span
	Next       int
	Each       bool // a for loop whose variables are new each time: Next begins after each
}

// The keys of parts that have no node of their own.
type (
	CaseOf struct { // a clause, with its case
		S *SwitchStmt
		I int
	}
	CatchOf   struct{ S *TryStmt }
	FinallyOf struct{ S *TryStmt }
)

// Of has the parts of a node, or of one of the keys above.
func (b *Blocks) Of(n any) Block {
	switch n := n.(type) {
	case *BlockStmt:
		return Block{Next: n.End}
	case *SwitchStmt:
		return Block{Next: n.To}
	case *StaticBlock:
		return Block{Next: n.Fn.End}
	}
	return b.at[n]
}

func (p *parser) mark(n any, x Block) {
	if b := p.blocks; b != nil {
		if b.at == nil {
			b.at = map[any]Block{}
		}
		b.at[n] = x
	}
}

func (p *parser) each(f *ForStmt) {
	if p.blocks != nil {
		x := p.blocks.at[f]
		x.Each = true
		p.mark(f, x)
	}
}

// since is the source from a place to the end of the last token.
func (p *parser) since(from int) Span { return Span{from, p.prevEnd} }

// afterSemi is where the source goes on after an expression that may end a statement.
func (p *parser) afterSemi() int {
	if p.is(TokSemicolon) {
		return p.cur.End
	}
	return p.prevEnd
}
