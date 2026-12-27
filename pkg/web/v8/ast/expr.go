package ast

import "strings"

// ParseExpr parses the text of one expression of a script that has been
// parsed before, wherever in that it was. Its identifiers are not resolved.
func ParseExpr(src string) (e Expr, err error) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			e, err = nil, se
		}
	}()
	p := &parser{lex: NewLexer(src), src: src, cover: -1, dup: -1, private: true}
	p.fn = &fnState{isFn: true, superProp: true, superCall: true, async: strings.Contains(src, "await "), generator: strings.Contains(src, "yield ")}
	p.next()
	e = p.expr()
	p.expect(TokEOF)
	return e, nil
}
