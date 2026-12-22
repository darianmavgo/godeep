package v8

import (
	"context"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// EnqueueMicrotask appends a job to the Isolate's FIFO microtask queue.
func (iso *Isolate) EnqueueMicrotask(job func(context.Context)) {
	iso.microtasks = append(iso.microtasks, job)
}

// NewPendingPromise creates a pending Promise and returns its value along with resolve/reject callbacks.
func (iso *Isolate) NewPendingPromise() (value.Value, func(value.Value), func(value.Value)) {
	obj, _, resolve, reject := iso.newPromiseObject()
	return value.FromObject(obj), resolve, reject
}

// AttachPromiseHandlers attaches Go callbacks to a Promise's settlement (via microtasks).
func (iso *Isolate) AttachPromiseHandlers(p value.Value, onFulfilled, onRejected value.NativeFunc) {
	if p.Kind != value.KindObject || p.Obj == nil || p.Obj.PromiseData == nil {
		iso.EnqueueMicrotask(func(ctx context.Context) {
			if onFulfilled != nil {
				_, _ = onFulfilled(ctx, value.Undefined(), []value.Value{p})
			}
		})
		return
	}
	pd := p.Obj.PromiseData
	r := value.PromiseReaction{
		OnFulfilled: value.FromNative(onFulfilled),
		OnRejected:  value.FromNative(onRejected),
		Resolve:     func(value.Value) {},
		Reject:      func(value.Value) {},
	}
	if pd.State == value.PromisePending {
		pd.Reactions = append(pd.Reactions, r)
		return
	}
	state := pd.State
	res := pd.Result
	iso.EnqueueMicrotask(func(ctx context.Context) {
		if state == value.PromiseFulfilled && onFulfilled != nil {
			_, _ = onFulfilled(ctx, value.Undefined(), []value.Value{res})
		} else if state == value.PromiseRejected && onRejected != nil {
			_, _ = onRejected(ctx, value.Undefined(), []value.Value{res})
		}
	})
}

// DrainMicrotasks executes all queued microtasks (including microtasks
// enqueued by earlier microtasks) until the queue is empty or ctx is canceled.
func (iso *Isolate) DrainMicrotasks(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for len(iso.microtasks) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		job := iso.microtasks[0]
		iso.microtasks = iso.microtasks[1:]
		job(ctx)
	}
	return nil
}

func (iso *Isolate) newPromiseObject() (*value.Object, *value.JSPromise, func(value.Value), func(value.Value)) {
	pd := &value.JSPromise{State: value.PromisePending}
	obj := value.NewObject(iso.shapes, iso.promiseProto)
	obj.PromiseData = pd

	var settle func(state value.PromiseState, val value.Value)
	var resolve func(val value.Value)
	var reject func(reason value.Value)

	scheduleReaction := func(r value.PromiseReaction, state value.PromiseState, res value.Value) {
		iso.EnqueueMicrotask(func(ctx context.Context) {
			if state == value.PromiseFulfilled {
				if r.OnFulfilled.Kind == value.KindFunction || r.OnFulfilled.Kind == value.KindNative {
					out, err := iso.Call(ctx, r.OnFulfilled, value.Undefined(), []value.Value{res})
					if err != nil {
						r.Reject(errToVal(iso, err))
						return
					}
					r.Resolve(out)
				} else {
					r.Resolve(res)
				}
			} else {
				if r.OnRejected.Kind == value.KindFunction || r.OnRejected.Kind == value.KindNative {
					out, err := iso.Call(ctx, r.OnRejected, value.Undefined(), []value.Value{res})
					if err != nil {
						r.Reject(errToVal(iso, err))
						return
					}
					r.Resolve(out)
				} else {
					r.Reject(res)
				}
			}
		})
	}

	settle = func(state value.PromiseState, val value.Value) {
		if pd.State != value.PromisePending {
			return
		}
		pd.State = state
		pd.Result = val
		reactions := pd.Reactions
		pd.Reactions = nil
		for _, r := range reactions {
			scheduleReaction(r, state, val)
		}
	}

	resolve = func(val value.Value) {
		if pd.State != value.PromisePending {
			return
		}
		if val.Kind == value.KindObject && val.Obj == obj {
			settle(value.PromiseRejected, iso.MakeError("TypeError", "Chaining cycle detected for promise"))
			return
		}
		// Unwrap Promise / thenable
		if val.Kind == value.KindObject && val.Obj != nil && val.Obj.PromiseData != nil {
			inner := val.Obj.PromiseData
			switch inner.State {
			case value.PromiseFulfilled:
				resolve(inner.Result)
			case value.PromiseRejected:
				reject(inner.Result)
			case value.PromisePending:
				inner.Reactions = append(inner.Reactions, value.PromiseReaction{
					Resolve: resolve,
					Reject:  reject,
				})
			}
			return
		}
		if val.Kind == value.KindObject && val.Obj != nil {
			if thenFn, ok := val.Obj.Get("then"); ok && (thenFn.Kind == value.KindFunction || thenFn.Kind == value.KindNative) {
				iso.EnqueueMicrotask(func(ctx context.Context) {
					called := false
					resFn := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
						if called {
							return value.Undefined(), nil
						}
						called = true
						v := value.Undefined()
						if len(args) > 0 {
							v = args[0]
						}
						resolve(v)
						return value.Undefined(), nil
					})
					rejFn := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
						if called {
							return value.Undefined(), nil
						}
						called = true
						v := value.Undefined()
						if len(args) > 0 {
							v = args[0]
						}
						reject(v)
						return value.Undefined(), nil
					})
					if _, err := iso.Call(ctx, thenFn, val, []value.Value{resFn, rejFn}); err != nil && !called {
						called = true
						reject(errToVal(iso, err))
					}
				})
				return
			}
		}
		settle(value.PromiseFulfilled, val)
	}

	reject = func(reason value.Value) {
		settle(value.PromiseRejected, reason)
	}

	return obj, pd, resolve, reject
}

func errToVal(iso *Isolate, err error) value.Value {
	if je, ok := err.(*ignition.JSException); ok {
		return je.Val
	}
	return iso.MakeError("Error", err.Error())
}

// NewResolvedPromise creates an already-fulfilled Promise.
func (iso *Isolate) NewResolvedPromise(v value.Value) value.Value {
	if v.Kind == value.KindObject && v.Obj != nil && v.Obj.PromiseData != nil {
		return v
	}
	obj, _, resolve, _ := iso.newPromiseObject()
	resolve(v)
	return value.FromObject(obj)
}

// NewRejectedPromise creates an already-rejected Promise.
func (iso *Isolate) NewRejectedPromise(reason value.Value) value.Value {
	obj, _, _, reject := iso.newPromiseObject()
	reject(reason)
	return value.FromObject(obj)
}

func (iso *Isolate) attachPromiseReaction(pd *value.JSPromise, onFulfilled, onRejected value.Value) value.Value {
	childObj, _, childResolve, childReject := iso.newPromiseObject()
	r := value.PromiseReaction{
		OnFulfilled: onFulfilled,
		OnRejected:  onRejected,
		Resolve:     childResolve,
		Reject:      childReject,
	}
	pd.Handled = true
	if pd.State == value.PromisePending {
		pd.Reactions = append(pd.Reactions, r)
	} else {
		state := pd.State
		res := pd.Result
		iso.EnqueueMicrotask(func(ctx context.Context) {
			if state == value.PromiseFulfilled {
				if r.OnFulfilled.Kind == value.KindFunction || r.OnFulfilled.Kind == value.KindNative {
					out, err := iso.Call(ctx, r.OnFulfilled, value.Undefined(), []value.Value{res})
					if err != nil {
						r.Reject(errToVal(iso, err))
						return
					}
					r.Resolve(out)
				} else {
					r.Resolve(res)
				}
			} else {
				if r.OnRejected.Kind == value.KindFunction || r.OnRejected.Kind == value.KindNative {
					out, err := iso.Call(ctx, r.OnRejected, value.Undefined(), []value.Value{res})
					if err != nil {
						r.Reject(errToVal(iso, err))
						return
					}
					r.Resolve(out)
				} else {
					r.Reject(res)
				}
			}
		})
	}
	return value.FromObject(childObj)
}

func (iso *Isolate) installPromise() {
	pp := iso.promiseProto

	pp.Set("then", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.PromiseData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Promise.prototype.then called on non-Promise")}
		}
		var onFulfilled, onRejected value.Value
		if len(args) > 0 {
			onFulfilled = args[0]
		}
		if len(args) > 1 {
			onRejected = args[1]
		}
		return iso.attachPromiseReaction(this.Obj.PromiseData, onFulfilled, onRejected), nil
	}))

	pp.Set("catch", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.PromiseData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Promise.prototype.catch called on non-Promise")}
		}
		var onRejected value.Value
		if len(args) > 0 {
			onRejected = args[0]
		}
		return iso.attachPromiseReaction(this.Obj.PromiseData, value.Undefined(), onRejected), nil
	}))

	pp.Set("finally", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.PromiseData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Promise.prototype.finally called on non-Promise")}
		}
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return iso.attachPromiseReaction(this.Obj.PromiseData, value.Undefined(), value.Undefined()), nil
		}
		cb := args[0]
		onFul := value.FromNative(func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			if _, err := iso.Call(ctx, cb, value.Undefined(), nil); err != nil {
				return value.Undefined(), err
			}
			if len(a) > 0 {
				return a[0], nil
			}
			return value.Undefined(), nil
		})
		onRej := value.FromNative(func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			if _, err := iso.Call(ctx, cb, value.Undefined(), nil); err != nil {
				return value.Undefined(), err
			}
			r := value.Undefined()
			if len(a) > 0 {
				r = a[0]
			}
			return value.Undefined(), &ignition.JSException{Val: r}
		})
		return iso.attachPromiseReaction(this.Obj.PromiseData, onFul, onRej), nil
	}))

	promiseCtor := iso.newNativeCtor("Promise", pp, func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "Promise resolver is not a function")}
		}
		obj, _, resolve, reject := iso.newPromiseObject()
		resFn := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			v := value.Undefined()
			if len(a) > 0 {
				v = a[0]
			}
			resolve(v)
			return value.Undefined(), nil
		})
		rejFn := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
			v := value.Undefined()
			if len(a) > 0 {
				v = a[0]
			}
			reject(v)
			return value.Undefined(), nil
		})
		if _, err := iso.Call(ctx, args[0], value.Undefined(), []value.Value{resFn, rejFn}); err != nil {
			reject(errToVal(iso, err))
		}
		return value.FromObject(obj), nil
	})

	promiseCtor.Props.Set("resolve", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		v := value.Undefined()
		if len(args) > 0 {
			v = args[0]
		}
		return iso.NewResolvedPromise(v), nil
	}))

	promiseCtor.Props.Set("reject", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		v := value.Undefined()
		if len(args) > 0 {
			v = args[0]
		}
		return iso.NewRejectedPromise(v), nil
	}))

	collectItems := func(arg value.Value) []value.Value {
		if arg.Kind == value.KindArray && arg.Arr != nil {
			return arg.Arr.Elements
		}
		if arg.Kind == value.KindObject && arg.Obj != nil && arg.Obj.SetData != nil {
			return arg.Obj.SetData.Items
		}
		return nil
	}

	promiseCtor.Props.Set("all", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		obj, _, resolve, reject := iso.newPromiseObject()
		var items []value.Value
		if len(args) > 0 {
			items = collectItems(args[0])
		}
		if len(items) == 0 {
			resolve(value.FromArray(value.NewArray(nil, iso.arrProto)))
			return value.FromObject(obj), nil
		}
		results := make([]value.Value, len(items))
		remaining := len(items)
		for i, item := range items {
			idx := i
			p := iso.NewResolvedPromise(item)
			onFul := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				if len(a) > 0 {
					results[idx] = a[0]
				}
				remaining--
				if remaining == 0 {
					resolve(value.FromArray(value.NewArray(results, iso.arrProto)))
				}
				return value.Undefined(), nil
			})
			onRej := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				r := value.Undefined()
				if len(a) > 0 {
					r = a[0]
				}
				reject(r)
				return value.Undefined(), nil
			})
			iso.attachPromiseReaction(p.Obj.PromiseData, onFul, onRej)
		}
		return value.FromObject(obj), nil
	}))

	promiseCtor.Props.Set("race", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		obj, _, resolve, reject := iso.newPromiseObject()
		var items []value.Value
		if len(args) > 0 {
			items = collectItems(args[0])
		}
		for _, item := range items {
			p := iso.NewResolvedPromise(item)
			onFul := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				v := value.Undefined()
				if len(a) > 0 {
					v = a[0]
				}
				resolve(v)
				return value.Undefined(), nil
			})
			onRej := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				r := value.Undefined()
				if len(a) > 0 {
					r = a[0]
				}
				reject(r)
				return value.Undefined(), nil
			})
			iso.attachPromiseReaction(p.Obj.PromiseData, onFul, onRej)
		}
		return value.FromObject(obj), nil
	}))

	promiseCtor.Props.Set("allSettled", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		obj, _, resolve, _ := iso.newPromiseObject()
		var items []value.Value
		if len(args) > 0 {
			items = collectItems(args[0])
		}
		if len(items) == 0 {
			resolve(value.FromArray(value.NewArray(nil, iso.arrProto)))
			return value.FromObject(obj), nil
		}
		results := make([]value.Value, len(items))
		remaining := len(items)
		for i, item := range items {
			idx := i
			p := iso.NewResolvedPromise(item)
			onFul := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				entry := value.NewObject(iso.shapes, iso.objProto)
				entry.Set("status", value.FromString("fulfilled"))
				if len(a) > 0 {
					entry.Set("value", a[0])
				} else {
					entry.Set("value", value.Undefined())
				}
				results[idx] = value.FromObject(entry)
				remaining--
				if remaining == 0 {
					resolve(value.FromArray(value.NewArray(results, iso.arrProto)))
				}
				return value.Undefined(), nil
			})
			onRej := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				entry := value.NewObject(iso.shapes, iso.objProto)
				entry.Set("status", value.FromString("rejected"))
				if len(a) > 0 {
					entry.Set("reason", a[0])
				} else {
					entry.Set("reason", value.Undefined())
				}
				results[idx] = value.FromObject(entry)
				remaining--
				if remaining == 0 {
					resolve(value.FromArray(value.NewArray(results, iso.arrProto)))
				}
				return value.Undefined(), nil
			})
			iso.attachPromiseReaction(p.Obj.PromiseData, onFul, onRej)
		}
		return value.FromObject(obj), nil
	}))

	promiseCtor.Props.Set("any", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		obj, _, resolve, reject := iso.newPromiseObject()
		var items []value.Value
		if len(args) > 0 {
			items = collectItems(args[0])
		}
		if len(items) == 0 {
			reject(iso.MakeError("AggregateError", "All promises were rejected"))
			return value.FromObject(obj), nil
		}
		errs := make([]value.Value, len(items))
		remaining := len(items)
		for i, item := range items {
			idx := i
			p := iso.NewResolvedPromise(item)
			onFul := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				v := value.Undefined()
				if len(a) > 0 {
					v = a[0]
				}
				resolve(v)
				return value.Undefined(), nil
			})
			onRej := value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
				if len(a) > 0 {
					errs[idx] = a[0]
				}
				remaining--
				if remaining == 0 {
					ae := iso.MakeError("AggregateError", "All promises were rejected")
					if ae.Obj != nil {
						ae.Obj.Set("errors", value.FromArray(value.NewArray(errs, iso.arrProto)))
					}
					reject(ae)
				}
				return value.Undefined(), nil
			})
			iso.attachPromiseReaction(p.Obj.PromiseData, onFul, onRej)
		}
		return value.FromObject(obj), nil
	}))

	iso.global.Set("Promise", value.FromFunc(promiseCtor))

	iso.global.Set("queueMicrotask", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || (args[0].Kind != value.KindFunction && args[0].Kind != value.KindNative) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "queueMicrotask callback must be a function")}
		}
		cb := args[0]
		iso.EnqueueMicrotask(func(ctx context.Context) {
			_, _ = iso.Call(ctx, cb, value.Undefined(), nil)
		})
		return value.Undefined(), nil
	}))
}
