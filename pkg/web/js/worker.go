package js

import (
	"context"
	"errors"
	"sync"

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
	r.v8iso.RegisterHostFunc("__sharing", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 {
			return value.Smi(0), nil
		}
		if !a[0].IsObject() {
			s := r.shares.take(int(a[0].ToNumber()))
			if s == nil {
				return value.Value{}, &ignition.JSException{Val: r.v8iso.MakeError("Error", "not here")}
			}
			return r.v8iso.Receive(ctx, s)
		}
		s := r.v8iso.Share(a[0])
		if s == nil || r.shares == nil {
			return value.Smi(0), nil
		}
		return value.Smi(int32(r.shares.put(s, len(a) > 1 && a[1].Truthy()))), nil
	})
	r.v8iso.RegisterHostFunc("__codeFilter", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 {
			r.v8iso.CodeFilter = a[0]
		}
		return value.Value{}, nil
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
	case r.posted <- r.withOver(fn):
	default:
		return false
	}
	if r.onPost != nil {
		r.onPost()
	}
	return true
}

// PostAll is Post for what scripts can do any number of times in one go: it
// never waits for a place. The owner goroutine may be the one that posts (the
// page and its frames take turns on one), and would wait for itself.
func (r *Runtime) PostAll(fn func()) {
	o := &r.over
	o.mu.Lock()
	if len(o.fns) > 0 || !r.TryPost(fn) {
		o.fns = append(o.fns, fn)
	}
	o.mu.Unlock()
}

// overflow are posted tasks that the channel has no place for yet. While there
// are any, the next task from the channel fetches them.
type overflow struct {
	mu  sync.Mutex
	fns []func()
}

func (r *Runtime) withOver(fn func()) func() {
	return func() {
		r.fromOver()
		fn()
	}
}

// fromOver moves what fits from the overflow into the channel.
func (r *Runtime) fromOver() {
	o := &r.over
	o.mu.Lock()
	defer o.mu.Unlock()
	for len(o.fns) > 0 {
		fn := o.fns[0]
		if !r.TryPost(fn) {
			return
		}
		o.fns[0], o.fns = nil, o.fns[1:]
	}
}
