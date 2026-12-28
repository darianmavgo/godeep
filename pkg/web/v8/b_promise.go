package v8

import (
	"context"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// EnqueueMicrotask adds a job to the microtask queue.
func (iso *Isolate) EnqueueMicrotask(job func(context.Context)) {
	iso.microtasks = append(iso.microtasks, job)
}

// DrainMicrotasks runs queued jobs until none are left.
func (iso *Isolate) DrainMicrotasks(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if iso.draining {
		return nil
	}
	iso.draining = true
	defer func() {
		iso.draining = false
		if iso.depth == 0 {
			iso.kept = nil
			iso.frames.Forget()
			iso.tasks++
		}
	}()
	defer iso.use(ctx)()
	iso.finalize()
	iso.settleShared(ctx)
	if len(iso.waiters) > 0 {
		iso.expireWaiters(ctx)
	}
	var failed error
	for i := 0; i < len(iso.microtasks); i++ {
		if err := ctx.Err(); err != nil {
			iso.microtasks = append(iso.microtasks[:0], iso.microtasks[i:]...)
			return err
		}
		job := iso.microtasks[i]
		iso.microtasks[i] = nil
		if err := iso.runJob(ctx, job); err != nil {
			failed = err
		}
		if iso.dropped() || len(iso.microtasks) == 0 {
			break
		}
		if i > 1024 && i*2 > len(iso.microtasks) {
			iso.microtasks = append(iso.microtasks[:0], iso.microtasks[i+1:]...)
			i = -1
		}
	}
	iso.microtasks = iso.microtasks[:0]
	return failed
}

func (iso *Isolate) runJob(ctx Ctx, job func(Ctx)) (err error) {
	defer iso.contain(iso.depth, &err)
	base := iso.jobBase
	iso.jobBase = iso.top
	job(ctx)
	iso.jobBase, iso.jobPromise = base, nil
	return nil
}

// promiseLink is the Waiter of a promise whose result goes to another one,
// for a combinator as element i.
type promiseLink struct {
	next   *value.JSPromise
	fn     *value.Function // Promise.all and the like, or nil
	i      int32
	caught bool // a rejection ends there
}

// waits records who waits for p, which is only known if there is just one, or if
// somebody debugs.
func (iso *Isolate) waits(p *value.JSPromise, w any) {
	if _, ok := p.Waiter.(*ignition.JSException); ok {
		return
	}
	if iso.dbg != nil && len(p.Reactions) > 1 {
		l, ok := p.Waiter.(waiters)
		if !ok {
			l = waiters{p.Waiter}
		}
		if n := len(l); n == len(p.Reactions) {
			l[n-1] = w // it says more of the last
		} else {
			l = append(l, w)
		}
		p.Waiter = l
		return
	}
	if len(p.Reactions) > 1 {
		w = nil
	}
	p.Waiter = w
}

// waiters is the Waiter of a promise that several wait for.
type waiters []any

func (iso *Isolate) newPromise() *value.Object {
	o := iso.newObj(iso.promiseProto)
	o.Data = &value.JSPromise{Self: o}
	return o
}

func (iso *Isolate) settle(p *value.JSPromise, state value.PromiseState, v V) {
	if p.State != value.PromisePending {
		return
	}
	p.State, p.Result = state, v
	if iso.dbg != nil && state == value.PromiseRejected && iso.frames.Message != nil {
		p.Waiter = iso.frames.Message // MoveMessageToPromise
	}
	if iso.trackRejects && state == value.PromiseRejected && !p.Handled {
		iso.rejected = append(iso.rejected, p)
		if e, ok := p.Waiter.(*ignition.JSException); iso.thrownFrom > 0 && !ok && !(v.Kind() == value.KindObject && traceOf(v.Obj()) != nil) {
			e = &ignition.JSException{Val: v, Stack: &trace{sites: iso.capture(iso.thrownFrom, 0, nil), led: iso.LedHere()}}
			p.Waiter = rejection{e}
		}
	}
	l := p.Reactions
	p.Reactions = nil
	for _, r := range l {
		iso.EnqueueMicrotask(func(ctx Ctx) { r(ctx, state, v) })
	}
}

// TrackRejections remembers rejected promises so UnhandledRejection can report them.
func (iso *Isolate) TrackRejections() { iso.trackRejects = true }

// UnhandledRejection is the reason of a rejection that still has no handler.
func (iso *Isolate) UnhandledRejection() (V, bool) {
	for _, p := range iso.rejected {
		if !p.Handled {
			return p.Result, true
		}
	}
	return V{}, false
}

// Rejections returns the promises that were rejected since the last call and
// still have no handler.
func (iso *Isolate) Rejections() (unhandled []*value.JSPromise) {
	for _, p := range iso.rejected {
		if !p.Handled {
			unhandled = append(unhandled, p)
		}
	}
	iso.rejected = nil
	return unhandled
}

func (iso *Isolate) react(p *value.JSPromise, r value.PromiseReaction) {
	if p.Told && !p.Handled && iso.LateHandler != nil {
		iso.LateHandler(p)
	}
	p.Handled = true
	if p.State == value.PromisePending {
		p.Reactions = append(p.Reactions, r)
		return
	}
	state, v := p.State, p.Result
	iso.EnqueueMicrotask(func(ctx Ctx) { r(ctx, state, v) })
}

// resolvers makes the pair of functions that settle o once.
func (iso *Isolate) resolvers(o *value.Object) (resolve, reject func(ctx Ctx, v V)) {
	resolve, reject, _ = iso.resolvers3(o)
	return resolve, reject
}

// resolvers3 also says whether one of them was called.
func (iso *Isolate) resolvers3(o *value.Object) (resolve, reject func(ctx Ctx, v V), called *bool) {
	done := false
	p := o.PromiseData()
	reject = func(_ Ctx, v V) {
		if !done {
			done = true
			iso.settle(p, value.PromiseRejected, v)
		}
	}
	resolve = func(ctx Ctx, v V) {
		if done {
			return
		}
		done = true
		if !v.IsObject() {
			iso.settle(p, value.PromiseFulfilled, v)
			return
		}
		if v.Kind() == value.KindObject && v.Obj() == o {
			iso.settle(p, value.PromiseRejected, iso.MakeError("TypeError", "Chaining cycle detected for promise #<Promise>"))
			return
		}
		then, err := ignition.GetV(ctx, iso, v, "then")
		if err != nil {
			if e, ok := ignition.ToException(ctx, iso, err); ok {
				iso.settle(p, value.PromiseRejected, e)
			}
			return
		}
		if !then.IsCallable() {
			iso.settle(p, value.PromiseFulfilled, v)
			return
		}
		var from *value.JSPromise
		if iso.dbg != nil && iso.isPromise(v) {
			from = v.Obj().PromiseData()
			iso.dbg.leads(from, p)
		}
		iso.EnqueueMicrotask(func(ctx Ctx) {
			if from != nil && iso.dbg != nil {
				delete(iso.dbg.outer, from)
			}
			res, rej := iso.resolvers(o)
			if then.Fn() != nil && then.Fn() == iso.intr["PromiseThen"].Fn() && iso.isPromise(v) {
				if c, err := iso.speciesCtor(ctx, v); err == nil && (c.Kind() == kindUndef || c.Fn() == iso.promiseCtor) {
					iso.react(v.Obj().PromiseData(), func(ctx Ctx, s value.PromiseState, x V) {
						if s == value.PromiseRejected {
							rej(ctx, x)
						} else {
							res(ctx, x)
						}
					})
					iso.waits(v.Obj().PromiseData(), promiseLink{next: p})
					return
				}
			}
			a, b := iso.resolverFns(res, rej)
			iso.jobPromise = p
			if _, err := iso.Call(ctx, then, v, []V{a, b}); err != nil {
				if e, ok := ignition.ToException(ctx, iso, err); ok {
					rej(ctx, e)
				}
			}
		})
	}
	return resolve, reject, &done
}

func (iso *Isolate) resolverFns(res, rej func(Ctx, V)) (V, V) {
	return iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) { res(ctx, arg(a, 0)); return V{}, nil }),
		iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) { rej(ctx, arg(a, 0)); return V{}, nil })
}

func (iso *Isolate) curCtx() Ctx {
	if iso.ctx != nil {
		return iso.ctx
	}
	return context.Background()
}

// NewPendingPromise returns a promise and the functions that settle it.
func (iso *Isolate) NewPendingPromise() (V, func(V), func(V)) {
	o := iso.newPromise()
	res, rej := iso.resolvers(o)
	return value.FromObject(o), func(v V) { res(iso.curCtx(), v) }, func(v V) { rej(iso.curCtx(), v) }
}

// NewResolvedPromise returns a promise resolved with v.
func (iso *Isolate) NewResolvedPromise(v V) V {
	p, res, _ := iso.NewPendingPromise()
	res(v)
	return p
}

// NewRejectedPromise returns a promise rejected with v.
func (iso *Isolate) NewRejectedPromise(v V) V {
	p, _, rej := iso.NewPendingPromise()
	rej(v)
	return p
}

func (iso *Isolate) isPromise(v V) bool {
	return v.Kind() == value.KindObject && v.Obj().PromiseData() != nil
}

// AttachPromiseHandlers calls one of the functions when p settles.
func (iso *Isolate) AttachPromiseHandlers(p V, onFulfilled, onRejected value.NativeFunc) {
	if !iso.isPromise(p) {
		iso.EnqueueMicrotask(func(ctx context.Context) {
			if onFulfilled != nil {
				_, _ = onFulfilled(ctx, V{}, []V{p})
			}
		})
		return
	}
	iso.react(p.Obj().PromiseData(), func(ctx Ctx, s value.PromiseState, v V) {
		f := onFulfilled
		if s == value.PromiseRejected {
			f = onRejected
		}
		if f != nil {
			_, _ = f(ctx, V{}, []V{v})
		}
	})
	if iso.dbg != nil && onRejected != nil {
		iso.waits(p.Obj().PromiseData(), promiseLink{caught: true})
	}
}

// rejection is the Waiter of a promise that was rejected with a value that doesn't know
// where it is from.
type rejection struct{ at *ignition.JSException }

// Rejection is what p was rejected with, and where if that is known.
func Rejection(p *value.JSPromise) *ignition.JSException {
	if p == nil {
		return &ignition.JSException{}
	}
	switch w := p.Waiter.(type) {
	case rejection:
		return w.at
	case *ignition.JSException:
		return w
	}
	return &ignition.JSException{Val: p.Result}
}

// MessageOf is what p has been rejected for, if a script has thrown that while somebody
// debugged; else nil.
func (iso *Isolate) MessageOf(p V) *ignition.JSException {
	if !iso.isPromise(p) {
		return nil
	}
	e, _ := p.Obj().PromiseData().Waiter.(*ignition.JSException)
	return e
}

// Await calls done when v, made a promise if it is not one, has settled.
func (iso *Isolate) Await(ctx Ctx, v V, waiter *ignition.CallInfo, done func(ctx Ctx, v V, rejected bool)) error {
	p, err := iso.promiseResolve(ctx, value.FromFunc(iso.promiseCtor), v)
	if err != nil {
		return err
	}
	var t *Task
	if waiter != nil {
		t = iso.awaitTask()
	}
	iso.react(p.Obj().PromiseData(), func(ctx Ctx, s value.PromiseState, v V) {
		if t != nil {
			defer iso.finish(t)
			iso.start(t)
		}
		done(ctx, v, s == value.PromiseRejected)
	})
	if waiter != nil {
		iso.waits(p.Obj().PromiseData(), waiter)
	}
	return nil
}

func (iso *Isolate) promiseResolve(ctx Ctx, c, v V) (V, error) {
	if iso.isPromise(v) {
		k, err := ignition.GetV(ctx, iso, v, "constructor")
		if err != nil {
			return V{}, err
		}
		if value.StrictEqual(k, c) {
			return v, nil
		}
	}
	if c.Fn() == iso.promiseCtor {
		o := iso.newPromise()
		res, _ := iso.resolvers(o)
		res(ctx, v)
		return value.FromObject(o), nil
	}
	cp, err := iso.newCapability(ctx, c)
	if err != nil {
		return V{}, err
	}
	return cp.promise, cp.resolve(ctx, v)
}

// capability is a promise of any class with its resolving functions.
type capability struct {
	promise         V
	resolve, reject func(ctx Ctx, v V) error
	resV, rejV      V
	ret             V // what the last call of resolve or reject returned
}

func (iso *Isolate) newCapability(ctx Ctx, c V) (*capability, error) {
	if c.Kind() == value.KindFunction && c.Fn() == iso.promiseCtor {
		o := iso.newPromise()
		res, rej := iso.resolvers(o)
		return &capability{
			promise: value.FromObject(o),
			resolve: func(ctx Ctx, v V) error { res(ctx, v); return nil },
			reject:  func(ctx Ctx, v V) error { rej(ctx, v); return nil },
		}, nil
	}
	if !c.IsConstructor() {
		return nil, iso.typeError("%s is not a constructor", ignition.Describe(c))
	}
	cp := &capability{}
	ex := iso.fn("", 2, func(_ Ctx, _ V, a []V) (V, error) {
		if cp.resV.Kind() != kindUndef || cp.rejV.Kind() != kindUndef {
			return V{}, iso.typeError("Promise executor has already been invoked with non-undefined arguments")
		}
		cp.resV, cp.rejV = arg(a, 0), arg(a, 1)
		return V{}, nil
	})
	p, err := iso.Construct(ctx, c, []V{ex}, V{})
	if err != nil {
		return nil, err
	}
	if !cp.resV.IsCallable() || !cp.rejV.IsCallable() {
		return nil, iso.typeError("Promise resolve or reject function is not callable")
	}
	cp.promise = p
	cp.resolve = func(ctx Ctx, v V) (err error) { cp.ret, err = iso.Call(ctx, cp.resV, V{}, []V{v}); return err }
	cp.reject = func(ctx Ctx, v V) (err error) { cp.ret, err = iso.Call(ctx, cp.rejV, V{}, []V{v}); return err }
	return cp, nil
}

// fns returns the resolving functions as JavaScript values.
func (iso *Isolate) fns(cp *capability) (V, V) {
	if cp.resV.Kind() == kindUndef {
		cp.resV, cp.rejV = iso.resolverFns(func(ctx Ctx, v V) { _ = cp.resolve(ctx, v) }, func(ctx Ctx, v V) { _ = cp.reject(ctx, v) })
	}
	return cp.resV, cp.rejV
}

// then implements PerformPromiseThen; cp may be nil.
func (iso *Isolate) then(p *value.JSPromise, onF, onR V, cp *capability) {
	var next *value.JSPromise
	passing := iso.passing
	iso.passing = false
	if cp != nil && iso.isPromise(cp.promise) {
		next = cp.promise.Obj().PromiseData()
		defer func() {
			if l, ok := p.Waiter.(promiseLink); ok && l.fn != nil {
				return
			}
			iso.waits(p, promiseLink{next: next, caught: onR.IsCallable() && !passing})
		}()
	}
	t := iso.thenTask()
	iso.react(p, func(ctx Ctx, s value.PromiseState, v V) {
		if t != nil {
			defer iso.finish(t)
			iso.start(t)
		}
		h := onF
		if s == value.PromiseRejected {
			h = onR
		}
		if !h.IsCallable() {
			if cp != nil {
				if s == value.PromiseRejected {
					_ = cp.reject(ctx, v)
				} else {
					_ = cp.resolve(ctx, v)
				}
			}
			return
		}
		iso.jobPromise = next
		r, err := iso.Call(ctx, h, V{}, []V{v})
		if cp == nil {
			return
		}
		if err != nil {
			if e, ok := ignition.ToException(ctx, iso, err); ok {
				iso.frames.Message, _ = err.(*ignition.JSException)
				_ = cp.reject(ctx, e)
				iso.frames.Message = nil
			}
			return
		}
		_ = cp.resolve(ctx, r)
	})
}

func (iso *Isolate) installPromise() {
	p := iso.promiseProto
	f := iso.ctor("Promise", 1, p, func(Ctx, V, []V) (V, error) {
		return V{}, iso.typeError("Promise constructor cannot be invoked without 'new'")
	}, func(ctx Ctx, nt V, a []V) (V, error) {
		ex := arg(a, 0)
		if !ex.IsCallable() {
			return V{}, iso.typeError("Promise resolver %s is not a function", ignition.Describe2(ex))
		}
		o, err := iso.newFrom(ctx, nt, p)
		if err != nil {
			return V{}, err
		}
		o.Data = &value.JSPromise{Self: o}
		res, rej, done := iso.resolvers3(o)
		x := iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) { res(ctx, arg(a, 0)); return V{}, nil })
		y := iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) {
			var err error
			if iso.dbg != nil && !*done {
				err = iso.dbg.rejects(ctx, o.PromiseData(), arg(a, 0))
			}
			rej(ctx, arg(a, 0))
			return V{}, err
		})
		if _, err := iso.Call(ctx, ex, V{}, []V{x, y}); err != nil {
			e, ok := ignition.ToException(ctx, iso, err)
			if !ok {
				return V{}, err
			}
			iso.frames.Message, _ = err.(*ignition.JSException)
			rej(ctx, e)
			iso.frames.Message = nil
		}
		return value.FromObject(o), nil
	})
	iso.promiseCtor = f
	iso.species(f)
	c := f.Own(iso.shapes)
	// all is the common part of all, allSettled, any and race.
	all := func(name string, each func(ctx Ctx, cp *capability, i int, vals *[]V, left *int) (V, V), finish func(cp *capability, vals []V) (V, bool)) {
		var self V
		self = iso.method(c, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			if !this.IsObject() {
				return V{}, iso.typeError("Promise.%s called on non-object", name)
			}
			cp, err := iso.newCapability(ctx, this)
			if err != nil {
				return V{}, err
			}
			fail := func(err error) (V, error) {
				e, ok := ignition.ToException(ctx, iso, err)
				if !ok {
					return V{}, err
				}
				if je, _ := err.(*ignition.JSException); iso.dbg != nil && (je == nil || !je.Told) {
					if err := iso.dbg.rejects(ctx, nil, e); err != nil {
						return V{}, err
					}
				}
				return cp.promise, cp.reject(ctx, e)
			}
			resolve, err := ignition.GetV(ctx, iso, this, "resolve")
			if err == nil && !resolve.IsCallable() {
				err = iso.typeError("Promise resolve or reject function is not callable")
			}
			if err != nil {
				return fail(err)
			}
			var vals []V
			left, n := 1, 0
			err = ignition.Iterate(ctx, iso, arg(a, 0), func(v V) error {
				i := n
				n++
				vals = append(vals, V{})
				var np V
				var err error
				if resolve.Fn() != nil && resolve.Fn() == iso.intr["PromiseResolve"].Fn() {
					np, err = iso.promiseResolve(ctx, this, v)
				} else {
					np, err = iso.Call(ctx, resolve, this, []V{v})
				}
				if err != nil {
					return err
				}
				left++
				x, y := each(ctx, cp, i, &vals, &left)
				_, err = iso.invoke(ctx, np, "then", x, y)
				if iso.isPromise(np) && iso.isPromise(cp.promise) {
					iso.waits(np.Obj().PromiseData(), promiseLink{cp.promise.Obj().PromiseData(), self.Fn(), int32(i), name == "allSettled"})
				}
				return err
			})
			if err != nil {
				return fail(err)
			}
			if left--; left == 0 {
				if v, bad := finish(cp, vals); bad {
					return cp.promise, cp.reject(ctx, v)
				} else if name != "race" {
					if err := cp.resolve(ctx, v); err != nil {
						return fail(err)
					}
				}
			}
			return cp.promise, nil
		})
	}
	// collect makes a function that stores its argument as value i.
	collect := func(cp *capability, i int, vals *[]V, left *int, called *bool, wrap func(V) V, finish func(ctx Ctx, vals []V) error) V {
		return iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) {
			if *called {
				return V{}, nil
			}
			*called = true
			(*vals)[i] = wrap(arg(a, 0))
			if *left--; *left == 0 {
				err := finish(ctx, *vals)
				return cp.ret, err
			}
			return V{}, nil
		})
	}
	list := func(_ *capability, vals []V) (V, bool) { return iso.array(vals), false }
	same := func(v V) V { return v }
	all("all", func(ctx Ctx, cp *capability, i int, vals *[]V, left *int) (V, V) {
		_, rej := iso.fns(cp)
		return collect(cp, i, vals, left, new(bool), same, func(ctx Ctx, l []V) error { return cp.resolve(ctx, iso.array(l)) }), rej
	}, list)
	all("allSettled", func(ctx Ctx, cp *capability, i int, vals *[]V, left *int) (V, V) {
		called := new(bool)
		mk := func(status, key string) V {
			return collect(cp, i, vals, left, called, func(v V) V {
				o := iso.newObj(iso.objProto)
				o.Set("status", str(status))
				o.Set(key, v)
				return value.FromObject(o)
			}, func(ctx Ctx, l []V) error { return cp.resolve(ctx, iso.array(l)) })
		}
		return mk("fulfilled", "value"), mk("rejected", "reason")
	}, list)
	aggregate := func(vals []V) V {
		e := iso.MakeError("AggregateError", "All promises were rejected")
		e.Obj().Define("errors", iso.array(vals), value.HiddenFlags)
		return e
	}
	all("any", func(ctx Ctx, cp *capability, i int, vals *[]V, left *int) (V, V) {
		res, _ := iso.fns(cp)
		return res, collect(cp, i, vals, left, new(bool), same, func(ctx Ctx, l []V) error { return cp.reject(ctx, aggregate(l)) })
	}, func(_ *capability, vals []V) (V, bool) { return aggregate(vals), true })
	all("race", func(ctx Ctx, cp *capability, _ int, _ *[]V, _ *int) (V, V) { return iso.fns(cp) }, func(*capability, []V) (V, bool) { return V{}, false })
	static := func(name string, n int, f func(ctx Ctx, this V, a []V, cp *capability) error) V {
		return iso.method(c, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			if !this.IsObject() {
				return V{}, iso.typeError("PromiseResolve called on non-object")
			}
			cp, err := iso.newCapability(ctx, this)
			if err != nil {
				return V{}, err
			}
			return cp.promise, f(ctx, this, a, cp)
		})
	}
	static("reject", 1, func(ctx Ctx, _ V, a []V, cp *capability) error {
		if iso.dbg != nil && iso.isPromise(cp.promise) && cp.resV.Kind() == kindUndef {
			if err := iso.dbg.rejects(ctx, nil, arg(a, 0)); err != nil {
				return err
			}
		}
		return cp.reject(ctx, arg(a, 0))
	})
	iso.method(c, "try", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.typeError("PromiseResolve called on non-object")
		}
		var rest []V
		if len(a) > 1 {
			rest = a[1:]
		}
		v, err := iso.Call(ctx, arg(a, 0), V{}, rest)
		if err != nil {
			e, ok := ignition.ToException(ctx, iso, err)
			if !ok {
				return V{}, err
			}
			cp, err := iso.newCapability(ctx, this)
			if err != nil {
				return V{}, err
			}
			return cp.promise, cp.reject(ctx, e)
		}
		return iso.promiseResolve(ctx, this, v)
	})
	iso.intr["PromiseResolve"] = iso.method(c, "resolve", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.typeError("PromiseResolve called on non-object")
		}
		return iso.promiseResolve(ctx, this, arg(a, 0))
	})
	iso.method(c, "withResolvers", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		cp, err := iso.newCapability(ctx, this)
		if err != nil {
			return V{}, err
		}
		res, rej := iso.fns(cp)
		o := iso.newObj(iso.objProto)
		o.Set("promise", cp.promise)
		o.Set("resolve", res)
		o.Set("reject", rej)
		return value.FromObject(o), nil
	})

	iso.intr["PromiseThen"] = iso.method(p, "then", 2, func(ctx Ctx, this V, a []V) (V, error) {
		if !iso.isPromise(this) {
			return V{}, iso.incompatible("Promise.prototype.then", this)
		}
		k, err := iso.speciesCtor(ctx, this)
		if err != nil {
			return V{}, err
		}
		if k.Kind() == kindUndef {
			k = value.FromFunc(iso.promiseCtor)
		}
		cp, err := iso.newCapability(ctx, k)
		if err != nil {
			return V{}, err
		}
		iso.then(this.Obj().PromiseData(), arg(a, 0), arg(a, 1), cp)
		return cp.promise, nil
	})
	iso.intr["PromiseCatch"] = iso.method(p, "catch", 1, func(ctx Ctx, this V, a []V) (V, error) { return iso.invoke(ctx, this, "then", V{}, arg(a, 0)) })
	iso.intr["PromiseFinally"] = iso.method(p, "finally", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.typeError("Promise.prototype.finally called on a non-object")
		}
		k, err := iso.speciesCtor(ctx, this)
		if err != nil {
			return V{}, err
		}
		if k.Kind() == kindUndef {
			k = value.FromFunc(iso.promiseCtor)
		}
		fn := arg(a, 0)
		if !fn.IsCallable() {
			return iso.invoke(ctx, this, "then", fn, fn)
		}
		mk := func(end nativeFn) V {
			return iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) {
				x := arg(a, 0)
				r, err := iso.Call(ctx, fn, V{}, nil)
				if err != nil {
					return V{}, err
				}
				q, err := iso.promiseResolve(ctx, k, r)
				if err != nil {
					return V{}, err
				}
				return iso.invoke(ctx, q, "then", iso.fn("", 0, func(ctx Ctx, _ V, _ []V) (V, error) { return end(ctx, x, nil) }))
			})
		}
		iso.passing = iso.dbg != nil
		return iso.invoke(ctx, this, "then",
			mk(func(_ Ctx, x V, _ []V) (V, error) { return x, nil }),
			mk(func(_ Ctx, x V, _ []V) (V, error) { return V{}, &ignition.JSException{Val: x} }))
	})
	iso.tag(p, "Promise")
}
