package js

import (
	"context"
	"errors"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Uncaught exceptions and rejections: HTML §8.1.4.6. The events are made in
// prelude/00_base.js, and what is not handled there goes to the console.

func (r *Runtime) initUncaught() {
	r.v8iso.TrackRejections()
	r.v8iso.Owner = r
	r.v8iso.LateHandler = func(p *value.JSPromise) {
		r.After(0, func() { // a task of its own
			r.task(func() {
				if p.Self != nil {
					r.handled(p)
					r.callInternal("__rejectionHandled", p.Self.Self(), p.Result)
					r.microtasks()
				}
			})
		})
	}
	// __farReport(at, e) has the page that at belongs to report e, and is false if
	// that is this one.
	r.v8iso.RegisterHostFunc("__farReport", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 {
			return value.FromBool(false), nil
		}
		home, e := r.v8iso.ForHome(a[0], a[1])
		if home == nil {
			return value.FromBool(false), nil
		}
		other, ok := home.Owner.(*Runtime)
		if ok {
			other.callInternal("__reportError", e)
		}
		return value.FromBool(ok), nil
	})
	// __farCall(name, at, ...args) calls the function name of the prelude on the
	// page that at belongs to, and is what that says, true or false.
	r.v8iso.RegisterHostFunc("__farCall", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 {
			return value.Undefined(), nil
		}
		var other *Runtime
		var args []value.Value
		for _, v := range a[1:] {
			home, v := r.v8iso.ForHome(a[1], v)
			if home == nil {
				return value.Undefined(), nil
			}
			other, _ = home.Owner.(*Runtime)
			args = append(args, v)
		}
		if other == nil {
			return value.Undefined(), nil
		}
		return value.FromBool(other.callInternal(a[0].ToString(), args...)), nil
	})
	// __checkpoint runs what waits for the end of the page's functions, if none
	// is running: after each listener of an event, for one.
	r.v8iso.RegisterHostFunc("__checkpoint", func(ctx context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		if err := r.v8iso.Checkpoint(ctx); err != nil {
			r.report(err)
		}
		return value.Undefined(), nil
	})
	r.initPreview()
	r.v8iso.RegisterHostFunc("__caught", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 {
			return value.Undefined(), nil
		}
		err := r.v8iso.Caught(a[0])
		if len(a) == 1 { // a rejection is told of by tellRejections
			r.thrown("error", err)
		}
		return r.errorInfo(ctx, err), nil
	})
}

// muted says whether the script is one of another origin that did not allow
// this page to read it, so the page may not learn what goes wrong in it.
func (r *Runtime) muted(script string) bool { return r.Muted[script] }

// errorInfo is [message, filename, line, column] of an ErrorEvent, or null
// for an error that the page may not see.
func (r *Runtime) errorInfo(ctx context.Context, err error) value.Value {
	script, line, col := r.v8iso.Where(err)
	if r.muted(script) {
		return value.Null()
	}
	msg := r.errorText(ctx, err)
	if !strings.Contains(script, ":") {
		script = r.DocumentURL // of an inline script, or of text that was run
	}
	l := []value.Value{value.FromString(msg), value.FromString(script), value.Smi(int32(line)), value.Smi(int32(col))}
	return value.FromArray(value.NewArray(l, r.v8iso.ArrayProto()))
}

// errorText is what V8 says of an error that nothing caught.
func (r *Runtime) errorText(ctx context.Context, err error) string {
	var se *ast.SyntaxError
	if errors.As(err, &se) {
		kind := se.Kind
		if kind == "" {
			kind = "SyntaxError"
		}
		return "Uncaught " + kind + ": " + se.Msg
	}
	return r.v8iso.Uncaught(ctx, err)
}

// dispatchUncaught gives err to the page's "error" listeners. It reports
// whether one of them handled it.
func (r *Runtime) dispatchUncaught(err error) bool {
	var je *ignition.JSException
	var se *ast.SyntaxError
	var val value.Value
	switch {
	case errors.As(err, &je):
		val = je.Val
	case errors.As(err, &se):
		val = r.v8iso.MakeError("SyntaxError", se.Msg)
	default:
		return false // the end of the task's time and such
	}
	ctx, cancel := r.taskCtx()
	defer cancel()
	return r.callInternal("__dispatchError", r.errorInfo(ctx, err), val)
}

// callInternal calls a function of the prelude and reports whether it
// returned true.
func (r *Runtime) callInternal(name string, args ...value.Value) bool {
	if !r.hasInternal || r.internalVal.Kind() != value.KindObject {
		return false
	}
	fn, ok := r.internalVal.Obj().Get(name)
	if !ok || !fn.IsCallable() {
		return false
	}
	ctx, cancel := r.taskCtx()
	defer cancel()
	v, err := r.v8iso.Call(ctx, fn, value.FromObject(r.v8iso.Global()), args)
	return err == nil && v.Kind() == value.KindBool && v.Bool()
}

// rejections tells the page about promises that were rejected and have no
// handler. That is a task of its own, which comes after those that wait already.
func (r *Runtime) rejections() {
	if unhandled := r.v8iso.Rejections(); len(unhandled) > 0 {
		r.After(0, func() {
			r.task(func() { r.tellRejections(unhandled) })
		})
	}
}

func (r *Runtime) tellRejections(unhandled []*value.JSPromise) {
	for _, p := range unhandled {
		if p.Handled || p.Self == nil {
			continue
		}
		r.thrown("rejection", &ignition.JSException{Val: p.Result})
		script, _, _ := r.v8iso.Where(&ignition.JSException{Val: p.Result})
		if r.muted(script) {
			p.Told = true
			continue
		}
		r.callInternal("__reportRejection", p.Self.Self(), p.Result)
		p.Told = !p.Handled // a listener may just have given it a handler
		r.microtasks()
	}
}

// Uncaught is what an ErrorEvent says of err: what was thrown and where.
func (r *Runtime) Uncaught(err error) (text, script string, line, col int) {
	ctx, cancel := r.taskCtx()
	defer cancel()
	script, line, col = r.v8iso.Where(err)
	return r.errorText(ctx, err), script, line, col
}
