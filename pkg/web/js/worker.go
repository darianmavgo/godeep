package js

import (
	"context"
	"errors"
	"sync"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// initWorkerHost registers __evalScript(source, name), which runs a classic
// script for importScripts: what the script throws comes out of it.
func (r *Runtime) initWorkerHost() {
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
