package ignition

import (
	"godeep/pkg/web/v8/value"
)

// How a suspended function continues.
const (
	ModeNext int32 = iota
	ModeThrow
	ModeReturn
	modeQuit // yield*: the iterator has no return method
)

type genState uint8

const (
	genStart genState = iota
	genSuspended
	genRunning
	genAwaitReturn // an async generator awaits the value given to return
	genDone
)

// Generator is the state behind a generator object.
type Generator struct {
	f     *frame
	state genState
	async bool
	waits bool // at an await
	queue []genRequest
	fn    *value.Function
	this  V
}

// EachValue gives what the generator holds (value.Holder).
func (g *Generator) EachValue(yield func(value.Value)) {
	if g.f != nil {
		g.f.info.EachValue(yield)
	}
	yield(value.FromFunc(g.fn))
	yield(g.this)
	for _, r := range g.queue {
		yield(r.val)
	}
}

type genRequest struct {
	mode            int32
	val             V
	resolve, reject func(V)
	p               *value.JSPromise
}

func newGenerator(ctx Ctx, h Host, f *frame) (V, signal, error) {
	t := h.Shapes()
	def := t.GenProto
	if f.ba.IsAsync {
		def = t.AsyncGenProto
	}
	p, err := GetV(ctx, h, value.FromFunc(f.info.Fn), "prototype")
	if err != nil {
		return V{}, sigReturn, err
	}
	if p.IsObject() {
		def = p.Object(t)
	}
	o := value.NewObject(t, def)
	o.Data = &Generator{f: f, async: f.ba.IsAsync, fn: f.info.Fn, this: f.info.This}
	return value.FromObject(o), sigReturn, nil
}

// resume continues f with v.
func (f *frame) resume(ctx Ctx, h Host, mode int32, v V) (V, signal, error) {
	if r := h.EnterRealm(f.info.Fn.Realm); r != f.info.Fn.Realm {
		defer h.EnterRealm(r)
	}
	in := &f.ba.Code[f.pc-1]
	f.acc = v
	switch in.Op {
	case OpYield:
		switch {
		case in.B > 0:
			f.regs[in.B], f.regs[in.B+1] = v, value.Smi(mode)
			f.pc = int(in.A)
			mode = ModeNext
		case mode == ModeNext:
			f.pc = int(in.A)
		}
	}
	if mode == ModeThrow {
		f.thrown = &JSException{Val: v, Told: in.Op != OpYield, Again: in.Op != OpYield} // after await V8 throws it again (ReThrow)
	}
	if err := h.Enter(&f.info); err != nil {
		f.thrown = nil
		return V{}, sigReturn, err
	}
	r, s, err := f.run(ctx, h)
	h.Leave(&f.info)
	return r, s, err
}

// Resume implements next, throw and return of generators.
func Resume(ctx Ctx, h Host, this V, name string, mode int32, v V) (V, error) {
	var g *Generator
	if this.Kind() == value.KindObject {
		g, _ = this.Obj().Data.(*Generator)
	}
	if g == nil || g.async {
		return V{}, Throw(h, "TypeError", "%s method called on incompatible receiver %s", name, Describe(this))
	}
	if g.state == genRunning {
		return V{}, Throw(h, "TypeError", "Generator is already running")
	}
	if g.state == genStart && mode != ModeNext {
		g.state, g.f = genDone, nil
	}
	if g.state == genDone {
		switch mode {
		case ModeThrow:
			return V{}, &JSException{Val: v}
		case ModeReturn:
			return IterResult(h, v, true), nil
		}
		return IterResult(h, V{}, true), nil
	}
	g.state = genRunning
	r, s, err := g.f.resume(ctx, h, mode, v)
	if s == sigYield {
		g.state = genSuspended
		if g.f.ba.Code[g.f.pc-1].C == 1 {
			return r, nil
		}
		return IterResult(h, r, false), nil
	}
	g.state, g.f = genDone, nil
	if err != nil {
		return V{}, err
	}
	return IterResult(h, r, true), nil
}

// startAsync runs an async function up to its first await.
func startAsync(ctx Ctx, h Host, f *frame) (V, error) {
	p, resolve, reject := h.NewPendingPromise()
	f.info.Promise = p.Obj().PromiseData()
	if err := h.Enter(&f.info); err != nil {
		return settle(ctx, h, p, V{}, err, resolve, reject)
	}
	v, s, err := f.run(ctx, h)
	h.Leave(&f.info)
	return p, f.driveAsync(ctx, h, v, s, err, resolve, reject)
}

func settle(ctx Ctx, h Host, p, v V, err error, resolve, reject func(V)) (V, error) {
	if err != nil {
		e, ok := ToException(ctx, h, err)
		if !ok {
			return p, err
		}
		if je, ok := err.(*JSException); ok && !je.Again {
			h.Frames().Message = je
		}
		reject(e)
		h.Frames().Message = nil
		return p, nil
	}
	resolve(v)
	return p, nil
}

// driveAsync handles what running f has led to. Only errors that script
// must not see are returned.
func (f *frame) driveAsync(ctx Ctx, h Host, v V, s signal, err error, resolve, reject func(V)) error {
	for s == sigAwait && err == nil {
		f.info.PC = f.pc - 1
		err = h.Await(ctx, v, &f.info, func(ctx Ctx, v V, rejected bool) {
			mode := ModeNext
			if rejected {
				mode = ModeThrow
			}
			r, s, err := f.resume(ctx, h, mode, v)
			_ = f.driveAsync(ctx, h, r, s, err, resolve, reject)
		})
		if err == nil {
			return nil
		}
		e, ok := ToException(ctx, h, err)
		if !ok {
			return err
		}
		v, s, err = f.resume(ctx, h, ModeThrow, e)
	}
	_, err = settle(ctx, h, V{}, v, err, resolve, reject)
	return err
}

// ResumeAsync implements next, throw and return of async generators.
func ResumeAsync(ctx Ctx, h Host, this V, name string, mode int32, v V) (V, error) {
	p, resolve, reject := h.NewPendingPromise()
	var g *Generator
	if this.Kind() == value.KindObject {
		g, _ = this.Obj().Data.(*Generator)
	}
	if g == nil || !g.async {
		return settle(ctx, h, p, V{}, Throw(h, "TypeError", "%s method called on incompatible receiver %s", name, Describe(this)), resolve, reject)
	}
	g.queue = append(g.queue, genRequest{mode, v, resolve, reject, p.Obj().PromiseData()})
	return p, g.pump(ctx, h)
}

func (g *Generator) finish(h Host, v V, done bool) {
	r := g.queue[0]
	g.queue = g.queue[1:]
	r.resolve(IterResult(h, v, done))
}

func (g *Generator) fail(ctx Ctx, h Host, err error) error {
	r := g.queue[0]
	g.queue = g.queue[1:]
	_, err = settle(ctx, h, V{}, V{}, err, nil, r.reject)
	return err
}

// pump serves queued requests until the generator has to wait.
func (g *Generator) pump(ctx Ctx, h Host) error {
	for len(g.queue) > 0 && g.state != genRunning && g.state != genAwaitReturn {
		r := g.queue[0]
		if g.state == genStart && r.mode != ModeNext {
			g.state, g.f = genDone, nil
		}
		if g.state == genDone {
			switch r.mode {
			case ModeNext:
				g.finish(h, V{}, true)
			case ModeThrow:
				if err := g.fail(ctx, h, &JSException{Val: r.val}); err != nil {
					return err
				}
			default:
				g.state = genAwaitReturn
				err := h.Await(ctx, r.val, nil, func(ctx Ctx, v V, rejected bool) {
					g.state = genDone
					if rejected {
						_ = g.fail(ctx, h, &JSException{Val: v})
					} else {
						g.finish(h, v, true)
					}
					_ = g.pump(ctx, h)
				})
				if err != nil {
					g.state = genDone
					if err = g.fail(ctx, h, err); err != nil {
						return err
					}
				}
			}
			continue
		}
		g.state = genRunning
		g.f.info.Promise = r.p
		v, s, err := g.f.resume(ctx, h, r.mode, r.val)
		if err := g.drive(ctx, h, v, s, err); err != nil {
			return err
		}
	}
	return nil
}

func (g *Generator) drive(ctx Ctx, h Host, v V, s signal, err error) error {
	for s == sigAwait && err == nil {
		g.f.info.PC = g.f.pc - 1
		g.waits = true
		err = h.Await(ctx, v, &g.f.info, func(ctx Ctx, v V, rejected bool) {
			mode := ModeNext
			if rejected {
				mode = ModeThrow
			}
			g.waits = false
			r, s, err := g.f.resume(ctx, h, mode, v)
			if g.drive(ctx, h, r, s, err) == nil {
				_ = g.pump(ctx, h)
			}
		})
		if err == nil {
			return nil
		}
		e, ok := ToException(ctx, h, err)
		if !ok {
			return err
		}
		g.waits = false
		v, s, err = g.f.resume(ctx, h, ModeThrow, e)
	}
	if s == sigYield && err == nil {
		g.state = genSuspended
		g.finish(h, v, false)
		return nil
	}
	g.state, g.f = genDone, nil
	if err != nil {
		return g.fail(ctx, h, err)
	}
	g.finish(h, v, true)
	return nil
}

// --- yield* and async iteration ---

func delegateCall(ctx Ctx, h Host, r []V, async bool) (V, error) {
	it, val := r[0], r[3]
	switch r[4].Int() {
	case ModeThrow:
		m, err := GetMethod(ctx, h, it, "throw")
		if err != nil {
			return V{}, err
		}
		if m.Kind() == value.KindUndefined {
			if err := IterClose(ctx, h, it); err != nil {
				return V{}, err
			}
			return V{}, Throw(h, "TypeError", "The iterator does not provide a 'throw' method")
		}
		return h.Call(ctx, m, it, []V{val})
	case ModeReturn:
		m, err := GetMethod(ctx, h, it, "return")
		if err != nil {
			return V{}, err
		}
		if m.Kind() == value.KindUndefined {
			r[4] = value.Smi(modeQuit)
			return val, nil
		}
		return h.Call(ctx, m, it, []V{val})
	}
	if !r[1].IsCallable() {
		return V{}, Throw(h, "TypeError", "%s is not a function", Describe(r[1]))
	}
	return h.Call(ctx, r[1], it, []V{val})
}

func (f *frame) asyncIterator(ctx Ctx, h Host, v V) (it, next V, err error) {
	var m V
	if !v.IsNullish() {
		if m, err = GetMethod(ctx, h, v, value.SymAsyncIterator.Key); err != nil {
			return V{}, V{}, err
		}
	}
	if m.Kind() != value.KindUndefined {
		return iteratorFrom(ctx, h, v, m, "Symbol.asyncIterator")
	}
	var ok V
	if !v.IsNullish() {
		if ok, err = GetV(ctx, h, v, value.SymIterator.Key); err != nil {
			return V{}, V{}, err
		}
	}
	if !ok.IsCallable() {
		return V{}, V{}, f.noIterator(h, v, true)
	}
	if it, next, err = iteratorFrom(ctx, h, v, ok, "Symbol.iterator"); err != nil {
		return V{}, V{}, err
	}
	it = AsyncFromSync(h, it, next)
	next, err = GetV(ctx, h, it, "next")
	return it, next, err
}

// AsyncFromSync wraps a synchronous iterator into an asynchronous one.
func AsyncFromSync(h Host, it, next V) V {
	o := value.NewObject(h.Shapes(), h.Shapes().AsyncIterProto)
	method := func(name string, f func(ctx Ctx, args []V, resolve func(V)) (res V, closing, final bool, err error)) {
		o.Define(name, value.FromFunc(&value.Function{Name: name, NParams: 1, Realm: h.Shapes().Realm(), Native: func(ctx Ctx, _ V, args []V) (V, error) {
			p, resolve, reject := h.NewPendingPromise()
			res, closing, final, err := f(ctx, args, resolve)
			if final {
				return p, nil
			}
			if err == nil {
				var done bool
				var v V
				if done, err = iterDone(ctx, h, res); err == nil {
					if v, err = GetV(ctx, h, res, "value"); err == nil {
						closing = closing && !done
						err = h.Await(ctx, v, nil, func(ctx Ctx, v V, rejected bool) {
							if !rejected {
								resolve(IterResult(h, v, done))
								return
							}
							if closing {
								_ = IterClose(ctx, h, it)
							}
							reject(v)
						})
						if err != nil && closing && ctx.Err() == nil {
							_ = IterClose(ctx, h, it)
						}
					}
				}
			}
			if err != nil {
				return settle(ctx, h, p, V{}, err, resolve, reject)
			}
			return p, nil
		}}), value.HiddenFlags)
	}
	method("next", func(ctx Ctx, args []V, _ func(V)) (V, bool, bool, error) {
		r, err := h.Call(ctx, next, it, args)
		return r, true, false, err
	})
	method("return", func(ctx Ctx, args []V, resolve func(V)) (V, bool, bool, error) {
		m, err := GetMethod(ctx, h, it, "return")
		if err != nil {
			return V{}, false, false, err
		}
		if m.Kind() == value.KindUndefined {
			var v V
			if len(args) > 0 {
				v = args[0]
			}
			resolve(IterResult(h, v, true))
			return V{}, false, true, nil
		}
		r, err := h.Call(ctx, m, it, args)
		return r, false, false, err
	})
	method("throw", func(ctx Ctx, args []V, _ func(V)) (V, bool, bool, error) {
		m, err := GetMethod(ctx, h, it, "throw")
		if err != nil {
			return V{}, false, false, err
		}
		if m.Kind() == value.KindUndefined {
			if err = IterClose(ctx, h, it); err == nil {
				err = Throw(h, "TypeError", "The iterator does not provide a 'throw' method")
			}
			return V{}, false, false, err
		}
		r, err := h.Call(ctx, m, it, args)
		return r, true, false, err
	})
	return value.FromObject(o)
}

// At is where the generator goes on, for tools: its function and the instruction.
// The function is nil once it has ended.
func (g *Generator) At() (*value.Function, int) {
	if g.f == nil {
		return nil, 0
	}
	return g.f.info.Fn, max(g.f.pc-1, 0)
}

// Begun reports whether the generator has run, and not to its end.
func (g *Generator) Begun() bool { return g.f != nil && g.state != genStart }

// Function is what made the generator.
func (g *Generator) Function() *value.Function { return g.fn }

// Waiting is the call of the generator's function, or nil if it has ended or runs.
func (g *Generator) Waiting() *CallInfo {
	if g.f == nil || g.State() != "suspended" {
		return nil
	}
	c := g.f.info
	_, c.PC = g.At()
	c.frame = g.f
	return &c
}

// This is the receiver of the generator's function.
func (g *Generator) This() V { return g.this }

// State is what V8 calls the generator's state.
func (g *Generator) State() string {
	switch {
	case g.state == genDone:
		return "closed"
	case g.state == genRunning && !g.waits:
		return "running"
	}
	return "suspended"
}
