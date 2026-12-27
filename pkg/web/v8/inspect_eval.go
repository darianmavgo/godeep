package v8

import (
	"errors"
	"fmt"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
)

// Code is a script that was compiled for tools, to run once or often.
type Code struct {
	ba     *ignition.BytecodeArray
	awaits bool
}

// Script is where the code comes from.
func (c *Code) Script() *Script { return c.ba.Src() }

// CompileAt compiles src as a script named name. As typed at a console (repl) it may
// use await at its top level and declare again what others from there have declared.
// The error is one that a script can catch.
func (iso *Isolate) CompileAt(src, name string, repl bool) (*Code, error) {
	return iso.compileAt(src, name, repl, true)
}

// CompileUntold is CompileAt for a try: who debugs doesn't hear of a script that can't be
// compiled.
func (iso *Isolate) CompileUntold(src string) (*Code, error) {
	return iso.compileAt(src, "", false, false)
}

func (iso *Isolate) compileAt(src, name string, repl, tell bool) (*Code, error) {
	opts := iso.parseOptions()
	opts.Repl = repl
	prog, err := ast.ParseWith(src, opts)
	if err != nil {
		var se *ast.SyntaxError
		if errors.As(err, &se) {
			se.File = name
		}
		var s *Script
		if tell {
			s = iso.mistaken(src, name, 0, 0, false)
		}
		if s == nil {
			s = ignition.NewSource(src, name)
			iso.numbered(s)
		}
		return nil, iso.syntaxErrorIn(err, name, s)
	}
	ba := ignition.CompileScript(prog, name, ast.Options{Repl: repl})
	ba.Src().Opts = opts
	iso.adopt(ba)
	return &Code{ba, prog.Async}, nil
}

// RunCode runs c. Later is true if v is a promise of an array with the value: the
// script awaits something.
func (iso *Isolate) RunCode(ctx Ctx, c *Code) (v V, later bool, err error) {
	defer iso.contain(iso.depth, &err)
	defer iso.use(ctx)()
	v, err = iso.runTyped(ctx, ignition.NewClosure(c.ba, nil), iso.global.Self())
	return v, c.awaits, err
}

// Unfinished says whether src only lacks its end: what is typed next may complete it.
func Unfinished(err error) bool {
	var se *ast.SyntaxError
	return errors.As(err, &se) && fmt.Sprint(se.Msg) == "Unexpected end of input"
}

// EvalOnce runs src for tools, which no script and no tool hears of.
func (iso *Isolate) EvalOnce(ctx Ctx, src string) (V, error) {
	c, err := CompileInternal(src, "")
	if err != nil {
		return V{}, err
	}
	return iso.RunInternal(ctx, c)
}

// ThrowError is the error for a function of the host to end with.
func (iso *Isolate) ThrowError(kind, text string) error { return ignition.Throw(iso, kind, "%s", text) }
