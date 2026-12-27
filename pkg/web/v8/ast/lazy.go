package ast

// Most functions of a page's scripts are never called, and their syntax trees
// take several times the memory of the source. Forget drops the tree of a
// function that has not been compiled, and Recall parses it again if it is
// called after all. The variables of the scopes around it stay, so its
// identifiers find the ones they did the first time.

// origin is what parsing a function depends on besides its source.
type origin uint16

const (
	fromStrict origin = 1 << iota
	fromAsync
	fromGenerator
	fromFn
	fromSuperProp
	fromSuperCall
	fromNoArgs
	fromStatic
	fromModule
	fromNoIn
	fromParams
	fromEval
	fromHost
)

func (p *parser) origin() (o origin) {
	f := p.fn
	for i, b := range [...]bool{f.strict, f.async, f.generator, f.isFn, f.superProp, f.superCall, f.noArgs, f.static, p.module != nil, p.noIn, f.params, p.eval, p.hide} {
		if b {
			o |= 1 << i
		}
	}
	return o
}

// Forget drops f's syntax tree. It does nothing for the functions that the
// parser put together itself, which have no source of their own.
func (f *Func) Forget() {
	f.cold = true
	if f.outer != nil || f.Scope == nil || f.at == 0 || f.from&fromNoIn != 0 && f.Arrow {
		return
	}
	f.outer = f.Scope.Parent
	if f.SelfScope != nil {
		f.outer = f.SelfScope.Parent
	}
	f.Params, f.Body, f.Funcs = nil, nil, nil
	f.Scope, f.BodyScope, f.SelfScope = nil, nil, nil
	f.This, f.NewTarget, f.HomeObj, f.Self, f.Arguments = nil, nil, nil, nil, nil
}

// Cold reports whether Forget has been called.
func (f *Func) Cold() bool { return f.cold }

// Release drops the code of a function that has been compiled. Its scopes
// stay for the functions inside.
func (f *Func) Release() {
	if f.at != 0 {
		f.Params, f.Body, f.Funcs = nil, nil, nil
	}
}

// Recall undoes Forget. src is the text that f was parsed from, and blocks its
// Program.Blocks.
func (f *Func) Recall(src string, blocks *Blocks) {
	if f.outer == nil {
		return
	}
	has := func(o origin) bool { return f.from&o != 0 }
	p := &parser{lex: &Lexer{src: src, pos: f.at - 1, html: !has(fromModule)}, src: src, cover: -1, dup: -1, eval: has(fromEval), hide: has(fromHost), private: true, blocks: blocks}
	if has(fromModule) {
		p.module = &Module{}
	}
	p.fn = &fnState{
		up: &fnState{}, strict: has(fromStrict), async: has(fromAsync), generator: has(fromGenerator), isFn: has(fromFn),
		superProp: has(fromSuperProp), superCall: has(fromSuperCall), noArgs: has(fromNoArgs), static: has(fromStatic), params: has(fromParams),
	}
	p.next()
	var g *Func
	if f.Arrow {
		g = p.assign().(*FuncExpr).Fn
	} else {
		g = p.function(f.Kind, f.Async, f.Generator, f.Pos)
	}
	if g.End != f.End {
		panic("ast: a function's source has changed")
	}
	f.Params, f.Body = g.Params, g.Body
	if v := f.SelfName; v != nil {
		f.SelfName = &Var{Name: v.Name, Kind: v.Kind}
	}
	s := f.outer
	f.outer = nil
	top := s
	for top.Parent != nil {
		top = top.Parent
	}
	r := &resolver{p: p, opt: Options{PrivateEnv: true, Eval: p.eval}, prog: &Program{Fn: top.Fn}, s: s, fn: s.Fn}
	r.function(f)
	r.finish()
}
