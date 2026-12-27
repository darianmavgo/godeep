package v8

import (
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Handler makes the function name of the text of an event attribute, as V8's
// ScriptCompiler::CompileFunction does. The text begins in file after line
// lines and, in the line it begins in, col UTF-16 units. It finds the
// properties of scopes, the last one first, before the global variables.
func (iso *Isolate) Handler(ctx Ctx, name, params, body, file string, line, col int, scopes []V) (V, error) {
	if err := iso.CheckDepth(); err != nil {
		return V{}, err
	}
	head := "(function (" + params + ") {"
	src := head + body + "\n})"
	opts := iso.parseOptions()
	opts.Eval, opts.Function = true, true
	prog, err := ast.ParseWith(src, opts)
	if err == nil {
		err = closesEarly(prog, src)
	}
	col -= value.UTF16Len(head)
	if err != nil {
		if se, ok := err.(*ast.SyntaxError); ok {
			if se.Line == 1 {
				se.Col += col
			}
			se.Line += line
		}
		return V{}, iso.syntaxError(err, file)
	}
	env := value.NewEnv(nil, evalThis)
	env.Slots[0] = iso.global.Self()
	for _, o := range scopes {
		env = ignition.With(env, o)
	}
	ba := ignition.CompileScript(prog, file, opts)
	ba.Src().AtLine, ba.Src().AtCol, ba.Src().Opts = line, col, opts
	iso.adopt(ba)
	ba.Src().Body = len(head)
	iso.remember(len(src), ba)
	var v V
	run := func() { v, err = ignition.Run(ctx, iso, ignition.NewClosure(ba, env), iso.global.Self(), nil) }
	if d := iso.dbg; d != nil {
		d.Unbroken(run) // it only makes the function
	} else {
		run()
	}
	if err != nil {
		return V{}, err
	}
	f := v.Fn()
	f.Name = name
	if fb, ok := f.Bytecode.(*ignition.BytecodeArray); ok {
		fb.Name = name
		fb.Source = "function " + name + "(" + params + ") {\n" + body + "\n}"
	}
	return v, nil
}

// closesEarly is the error of a body with a } that ends the function around it.
func closesEarly(prog *ast.Program, src string) error {
	end := 0
	if len(prog.Body) > 0 {
		if s, ok := prog.Body[0].(*ast.ExprStmt); ok {
			x := s.Expr
			for {
				if c, ok := x.(*ast.CallExpr); ok {
					x = c.Callee
					continue
				}
				break
			}
			if f, ok := x.(*ast.FuncExpr); ok {
				end = f.Fn.End
			}
		}
	}
	if end == len(src)-1 && len(prog.Body) == 1 {
		return nil
	}
	at := src[:max(end-1, 0)]
	line := strings.Count(at, "\n")
	return &ast.SyntaxError{Kind: "SyntaxError", Msg: "Unexpected token '}'", Line: line + 1, Col: value.UTF16Len(at[strings.LastIndexByte(at, '\n')+1:]) + 1}
}
