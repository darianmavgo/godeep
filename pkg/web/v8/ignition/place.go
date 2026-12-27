package ignition

import (
	"strings"

	"godeep/pkg/web/v8/ast"
)

// Where an error is reported follows V8's table of positions: the first
// instruction of a statement has the statement's place, whatever place it has
// itself, and an instruction without one has that of the last before it which
// has.

// Where is the place in the source of the instruction at pc.
func (ba *BytecodeArray) Where(pc int) int {
	if pc < 0 { // a constructor that has not begun, whose fields are made
		at := int(ba.start)
		if text := ba.src.Text; at < len(text) && !strings.HasPrefix(text[at:], "class") {
			at += max(strings.IndexByte(text[at:], '('), 0)
		}
		return at
	}
	if at, ok := ba.Place(pc); ok {
		return at
	}
	start, end, _ := ba.Pos(pc)
	if pc < len(ba.Code) && end <= len(ba.src.Text) {
		text := ba.src.Text
		switch ba.Code[pc].Op {
		case OpCallProperty, OpCallPropertySpread, OpCallAnyReceiver, OpCallAnyReceiverSpread:
			return callPlace(text, start, end)
		case OpConstruct, OpConstructSpread:
			if i := strings.LastIndex(text[:start], "new"); i >= 0 && strings.TrimSpace(text[i+3:start]) == "" {
				return i
			}
		}
	}
	return start
}

// callPlace is the place of a call whose callee is text[start:end]: the last
// name in that, unless it is private or a reserved word (Token::IsCallable), or else the parenthesis
// after it.
func callPlace(text string, start, end int) int {
	if rest := strings.TrimLeft(text[end:], " \t\r\n"); end > start && strings.HasPrefix(rest, "?.") {
		return end + strings.IndexByte(text[end:], '(')
	}
	i := end
	for i > start && identByte(text[i-1]) {
		i--
	}
	literal := i < end && (text[i] == '#' || text[i] >= '0' && text[i] <= '9' || ast.Reserved(text[i:end]))
	if i < end && !literal {
		return i
	}
	if n := strings.IndexByte(text[end:], '('); n >= 0 && end > start && strings.Trim(text[end:end+n], " \t\r\n?.") == "" {
		return end + n
	}
	return start
}

func identByte(c byte) bool {
	return c == '_' || c == '$' || c == '#' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// begin says that a statement, or what counts as one, begins at pos.
func (c *compiler) begin(pos int) { c.pend = pos + 1 }

// stops is begin for the debugger alone: errors aren't reported there.
func (c *compiler) stops(pos int) { c.dbg.statement(len(c.ba.Code), pos) }

// constant reports whether V8 has no code for e where only its effect counts, or only
// whether it is true.
func constant(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.NumberLit, *ast.StringLit, *ast.BoolLit, *ast.NullLit:
		return true
	case *ast.UnaryExpr:
		return (e.Op == ast.TokNot || e.Op == ast.TokMinus || e.Op == ast.TokPlus) && constant(e.Arg)
	case *ast.BinaryExpr:
		return numeric(e.Left) && numeric(e.Right)
	}
	return false
}

func numeric(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.NumberLit:
		return true
	case *ast.BinaryExpr:
		return numeric(e.Left) && numeric(e.Right)
	}
	return false
}

// begun is called for each instruction.
func (c *compiler) begun(op Opcode) {
	if c.pend == 0 || op == OpStar {
		return
	}
	switch op {
	case OpLdaGlobal, OpLdaLookup, OpLdaLookupCall, OpLdaContext, OpThrowIfHole:
		c.point(c.pend - 1)
	}
	c.dbg.statement(len(c.ba.Code)-1, c.pend-1)
	c.place, c.placePC, c.pend = c.pend, len(c.ba.Code)-1, 0
}

// lastPlace is the place of the last instruction that has one, or -1.
func (c *compiler) lastPlace() int {
	if c.pend > 0 {
		return c.pend - 1
	}
	if c.place > 0 {
		return c.place - 1
	}
	if c.placePC < len(c.ba.Code) && len(c.ba.pos) > 0 {
		return c.ba.Where(c.placePC)
	}
	return -1
}

// placeless says that the instruction emitted last has no place of its own.
// last is what lastPlace was before it.
func (c *compiler) placeless(last int) {
	if last >= 0 {
		c.point(last)
	}
}

// literal reports whether e is a constant that V8 doesn't load to test it.
func literal(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.NumberLit, *ast.StringLit, *ast.BoolLit, *ast.NullLit:
		return true
	case *ast.UnaryExpr:
		return e.Op == ast.TokNot && literal(e.Arg)
	}
	return false
}

// test evaluates a condition.
func (c *compiler) test(e ast.Expr) {
	p := c.pend
	c.expr(e)
	if literal(e) {
		c.pend = p
	}
}

// What a pattern takes apart, where its error doesn't quote the source.
const (
	fromNested = iota // a part of another pattern
	fromParam
	fromDefault // a parameter with a default value
	fromFor
	fromCatch
)

// patternError says, in C of OpRequireObject, how its error is worded.
const (
	quoted    = iota // the source
	described        // the value: "object null"
	namedFor
	namedCatch
	readOnly  // as any read of a property
	defaulted // a parameter with a default value
)

// consume says that V8 has an instruction here, which takes the statement's
// place.
func (c *compiler) consume() {
	if c.pend > 0 {
		c.dbg.statement(len(c.ba.Code), c.pend-1)
		c.place, c.placePC, c.pend = c.pend, -1, 0
	}
}

// loadHere loads a variable whose load has no place of its own.
func (c *compiler) loadHere(id *ast.Ident) {
	last := c.lastPlace()
	c.load(id)
	if id.Var == nil && id.Name != "undefined" || id.Check || id.Dynamic {
		c.placeless(last)
	}
}

// beginExpr is begin for an expression that counts as a statement. start is
// where it begins, or -1 if that is not known.
func (c *compiler) beginExpr(e ast.Expr, start int) {
	for {
		s, ok := e.(*ast.SeqExpr)
		if !ok {
			break
		}
		e = s.Exprs[0]
	}
	if pos := c.exprPos(e, start); pos >= 0 {
		c.begin(pos)
	}
}

// exprPos is the position that V8's parser gives e.
func (c *compiler) exprPos(e ast.Expr, start int) int {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Pos
	case *ast.MemberExpr:
		return e.NamePos
	case *ast.CallExpr:
		return callPlace(c.ba.src.Text, e.Pos, e.End)
	case *ast.TaggedTemplate:
		return e.End
	case *ast.AssignExpr:
		return e.OpPos
	case *ast.UnaryExpr:
		return e.Pos
	case *ast.UpdateExpr:
		if e.Prefix {
			return c.exprPos(e.Arg, e.OpPos)
		}
		return e.OpPos
	case *ast.BinaryExpr:
		if l, ok := e.Left.(*ast.BinaryExpr); ok && l.Op == e.Op { // one operation of many
			for ok {
				e = l
				l, ok = e.Left.(*ast.BinaryExpr)
				ok = ok && l.Op == e.Op
			}
			return c.exprPos(e.Left, start)
		}
		return e.Pos
	case *ast.LogicalExpr:
		if l, ok := e.Left.(*ast.LogicalExpr); ok && l.Op == e.Op {
			for ok {
				e = l
				l, ok = e.Left.(*ast.LogicalExpr)
				ok = ok && l.Op == e.Op
			}
			return c.exprPos(e.Left, start)
		}
		return e.Pos
	case *ast.SeqExpr:
		return c.exprPos(e.Exprs[len(e.Exprs)-1], -1)
	case *ast.ObjectLit:
		return e.Pos
	case *ast.ArrayLit:
		return e.Pos
	case *ast.OptChain:
		return 0 // V8 gives it none
	case *ast.FuncExpr:
		if e.Fn.Arrow {
			return e.Fn.Pos
		}
	}
	return inParens(c.ba.src.Text, start)
}

// inParens is where the expression begins that is in the parentheses at at, if any are there.
func inParens(s string, at int) int {
	for at >= 0 && at < len(s) && s[at] == '(' {
		at++
		for at < len(s) {
			if rest := strings.TrimLeft(s[at:], " \t\r\n\f\v\u00a0\ufeff\u2028\u2029"); len(rest) < len(s)-at {
				at = len(s) - len(rest)
			} else if to := strings.Index(rest, "*/"); strings.HasPrefix(rest, "/*") && to > 0 {
				at += to + 2
			} else if strings.HasPrefix(rest, "//") {
				to := strings.IndexAny(rest, "\r\n\u2028\u2029")
				if to < 0 {
					return len(s)
				}
				at += to
			} else {
				break
			}
		}
	}
	return at
}

// NewSource is a script that isn't compiled.
func NewSource(text, name string) *Source { return &Source{Text: text, Name: name} }

// Magic is the value of the last comment //# name=value in the script, or "".
func (s *Source) Magic(name string) string {
	for to := len(s.Text); ; {
		i := strings.LastIndex(s.Text[:to], name+"=")
		if i < 4 {
			return ""
		}
		to = i
		if b := s.Text[i-4 : i]; b[:2] != "//" || b[2] != '#' && b[2] != '@' || b[3] != ' ' && b[3] != '\t' {
			continue
		}
		v := s.Text[i+len(name)+1:]
		if n := strings.IndexAny(v, "\r\n\u2028\u2029"); n >= 0 {
			v = v[:n]
		}
		if v = strings.TrimSpace(v); strings.ContainsAny(v, "\"' \t") {
			return ""
		}
		return v
	}
}
