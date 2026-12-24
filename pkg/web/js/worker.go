package js

import (
	"context"
	"errors"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// initWorkerHost registers __evalScript(source, name), which runs a classic
// script for importScripts: what the script throws comes out of it.
func (r *Runtime) initWorkerHost() {
	// __wasmModule is for clones: "copy" gives another object for a module,
	// "bytes" what it was made of, and "fixed" tells whether a buffer is that of
	// a memory, which can't go away.
	r.v8iso.RegisterHostFunc("__wasmModule", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 {
			return value.Undefined(), nil
		}
		switch a[0].ToString() {
		case "copy":
			return r.v8iso.CloneWasmModule(a[1]), nil
		case "bytes":
			return r.v8iso.NewArrayBuffer(v8.WasmModuleBytes(a[1])), nil
		}
		b := a[1].Obj().ArrayBufferData()
		return value.FromBool(b != nil && b.Resize != nil), nil
	})
	r.v8iso.RegisterHostFunc("__evalScript", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 {
			return value.Undefined(), nil
		}
		_, err := r.v8iso.EvalNamed(ctx, a[0].ToString(), a[1].ToString())
		var se *ast.SyntaxError
		if errors.As(err, &se) {
			kind := se.Kind
			if kind == "" {
				kind = "SyntaxError"
			}
			err = &ignition.JSException{Val: r.v8iso.MakeError(kind, se.Msg)}
		}
		return value.Undefined(), err
	})
}

// Stop ends what the runtime runs and will run. Unlike the other methods it may
// be called from any goroutine; the owner still has to call Close.
func (r *Runtime) Stop() { r.cancel() }

// TryPost is Post, but it reports false rather than wait for a place.
func (r *Runtime) TryPost(fn func()) bool {
	select {
	case r.posted <- fn:
	default:
		return false
	}
	if r.onPost != nil {
		r.onPost()
	}
	return true
}
