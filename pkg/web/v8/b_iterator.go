package v8

import (
	"math"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// iterHelper is the state of an iterator made by Iterator.prototype.map and
// the like.
type iterHelper struct {
	next    func(ctx Ctx) (V, bool, error)
	close   func(ctx Ctx) error
	started bool
	running bool
	done    bool
}

func (iso *Isolate) newHelper(next func(ctx Ctx) (V, bool, error), close func(ctx Ctx) error) V {
	o := iso.newObj(iso.protos["IteratorHelper"])
	o.Data = &iterHelper{next: next, close: close}
	return value.FromObject(o)
}

// closeWith closes it because of err, which wins over errors of closing.
func (iso *Isolate) closeWith(ctx Ctx, it V, err error) error {
	if ctx.Err() == nil {
		_ = ignition.IterClose(ctx, iso, it)
	}
	return err
}

// flattenable implements GetIteratorFlattenable.
func (iso *Isolate) flattenable(ctx Ctx, v V, allowString bool) (it, next V, err error) {
	if !v.IsObject() && !(allowString && v.Kind() == value.KindString) {
		return V{}, V{}, iso.typeError("%s is not an object", ignition.Describe(v))
	}
	m, err := ignition.GetMethod(ctx, iso, v, value.SymIterator.Key)
	if err != nil {
		return V{}, V{}, err
	}
	it = v
	if m.Kind() != kindUndef {
		if it, err = iso.Call(ctx, m, v, nil); err != nil {
			return V{}, V{}, err
		}
	}
	if !it.IsObject() {
		return V{}, V{}, iso.typeError("%s is not an object", ignition.Describe(it))
	}
	next, err = ignition.GetV(ctx, iso, it, "next")
	return it, next, err
}

func (iso *Isolate) installIterators() {
	t := iso.shapes
	ip := t.IterProto
	iso.symMethod(ip, value.SymIterator, "[Symbol.iterator]", 0, func(_ Ctx, this V, _ []V) (V, error) { return this, nil })
	iso.symMethod(t.AsyncIterProto, value.SymAsyncIterator, "[Symbol.asyncIterator]", 0, func(_ Ctx, this V, _ []V) (V, error) { return this, nil })
	var self *value.Function
	self = iso.ctor("Iterator", 0, ip, func(Ctx, V, []V) (V, error) {
		return V{}, iso.typeError("Constructor Iterator requires 'new'")
	}, func(ctx Ctx, nt V, _ []V) (V, error) {
		if nt.Kind() == value.KindFunction && nt.Fn() == self {
			return V{}, iso.typeError("Abstract class Iterator not directly constructable")
		}
		o, err := iso.newFrom(ctx, nt, ip)
		return value.FromObject(o), err
	})
	c := self.Own(t)
	// constructor and toStringTag are accessors, for compatibility.
	weird := func(key, name string, v V) {
		iso.accessor(ip, key, name, func(Ctx, V, []V) (V, error) { return v, nil }, func(ctx Ctx, this V, a []V) (V, error) {
			if !this.IsObject() {
				return V{}, iso.typeError("Iterator.prototype.%s setter called on non-object", name)
			}
			if this.Kind() == value.KindObject && this.Obj() == ip {
				return V{}, iso.typeError("Cannot assign to this property on Iterator.prototype")
			}
			has, err := ignition.HasOwn(ctx, iso, this, key)
			if err != nil {
				return V{}, err
			}
			if has {
				return V{}, ignition.Put(ctx, iso, this, key, arg(a, 0))
			}
			return V{}, ignition.CreateData(ctx, iso, this, key, arg(a, 0))
		})
	}
	weird("constructor", "constructor", value.FromFunc(self))
	weird(value.SymToStringTag.Key, "[Symbol.toStringTag]", str("Iterator"))

	hp := iso.newObj(ip)
	iso.protos["IteratorHelper"] = hp
	helper := func(name string, this V) (*iterHelper, error) {
		if this.Kind() == value.KindObject {
			if h, ok := this.Obj().Data.(*iterHelper); ok {
				if h.running {
					return nil, iso.typeError("Generator is already running")
				}
				return h, nil
			}
		}
		return nil, iso.incompatible("Iterator Helper.prototype."+name, this)
	}
	iso.method(hp, "next", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		h, err := helper("next", this)
		if err != nil {
			return V{}, err
		}
		if h.done {
			return ignition.IterResult(iso, V{}, true), nil
		}
		h.started, h.running = true, true
		v, ok, err := h.next(ctx)
		h.running = false
		if !ok || err != nil {
			h.done = true
			if err != nil {
				return V{}, err
			}
			return ignition.IterResult(iso, V{}, true), nil
		}
		return ignition.IterResult(iso, v, false), nil
	})
	iso.method(hp, "return", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		h, err := helper("return", this)
		if err != nil {
			return V{}, err
		}
		if !h.done {
			h.done, h.running = true, h.started
			err = h.close(ctx)
			h.running = false
		}
		if err != nil {
			return V{}, err
		}
		return ignition.IterResult(iso, V{}, true), nil
	})
	iso.tag(hp, "Iterator Helper")

	// def defines a method of Iterator.prototype whose argument is a function.
	open := func(ctx Ctx, this V) (func() (V, bool, error), error) {
		next, err := ignition.GetV(ctx, iso, this, "next")
		return func() (V, bool, error) { return ignition.IterNext(ctx, iso, this, next) }, err
	}
	object := func(name string, this V) error {
		if !this.IsObject() {
			return iso.typeError("Iterator.prototype.%s called on non-object", name)
		}
		return nil
	}
	lazy := func(name string, f func(this, next, fn V) (func(Ctx) (V, bool, error), func(Ctx) error)) {
		iso.method(ip, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			if err := object(name, this); err != nil {
				return V{}, err
			}
			fn := arg(a, 0)
			if err := iso.callable(fn); err != nil {
				return V{}, iso.closeWith(ctx, this, err)
			}
			next, err := ignition.GetV(ctx, iso, this, "next")
			if err != nil {
				return V{}, err
			}
			n, c := f(this, next, fn)
			if c == nil {
				c = func(ctx Ctx) error { return ignition.IterClose(ctx, iso, this) }
			}
			return iso.newHelper(n, c), nil
		})
	}
	eager := func(name string, f func(ctx Ctx, this, fn V, a []V, next func() (V, bool, error)) (V, error)) {
		iso.method(ip, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			if err := object(name, this); err != nil {
				return V{}, err
			}
			if err := iso.callable(arg(a, 0)); err != nil {
				return V{}, iso.closeWith(ctx, this, err)
			}
			next, err := open(ctx, this)
			if err != nil {
				return V{}, err
			}
			return f(ctx, this, a[0], a, next)
		})
	}
	eager("reduce", func(ctx Ctx, this, fn V, a []V, next func() (V, bool, error)) (V, error) {
		acc, i := arg(a, 1), 0
		if len(a) < 2 {
			v, ok, err := next()
			if err != nil {
				return V{}, err
			}
			if !ok {
				return V{}, iso.typeError("Reduce of a done iterator with no initial value")
			}
			acc, i = v, 1
		}
		for ; ; i++ {
			v, ok, err := next()
			if !ok || err != nil {
				return acc, err
			}
			if acc, err = iso.Call(ctx, fn, V{}, []V{acc, v, intv(i)}); err != nil {
				return V{}, iso.closeWith(ctx, this, err)
			}
		}
	})
	iso.method(ip, "toArray", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if err := object("toArray", this); err != nil {
			return V{}, err
		}
		next, err := open(ctx, this)
		if err != nil {
			return V{}, err
		}
		var l []V
		for {
			v, ok, err := next()
			if !ok || err != nil {
				return iso.array(l), err
			}
			l = append(l, v)
		}
	})
	// visit calls fn for each value until f says to stop.
	visit := func(name string, end V, f func(v, r V) (V, bool)) {
		eager(name, func(ctx Ctx, this, fn V, _ []V, next func() (V, bool, error)) (V, error) {
			for i := 0; ; i++ {
				v, ok, err := next()
				if !ok || err != nil {
					return end, err
				}
				r, err := iso.Call(ctx, fn, V{}, []V{v, intv(i)})
				if err != nil {
					return V{}, iso.closeWith(ctx, this, err)
				}
				if x, stop := f(v, r); stop {
					return x, ignition.IterClose(ctx, iso, this)
				}
			}
		})
	}
	visit("forEach", V{}, func(_, _ V) (V, bool) { return V{}, false })
	visit("some", boolv(false), func(_, r V) (V, bool) { return boolv(true), r.Truthy() })
	visit("every", boolv(true), func(_, r V) (V, bool) { return boolv(false), !r.Truthy() })
	visit("find", V{}, func(v, r V) (V, bool) { return v, r.Truthy() })
	// closing makes a call on this fail with err after closing it.
	closing := func(ctx Ctx, this V, err error) (V, error) { return V{}, iso.closeWith(ctx, this, err) }
	iso.method(ip, "join", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if err := object("join", this); err != nil {
			return V{}, err
		}
		sep := ","
		if s := arg(a, 0); s.Kind() != kindUndef {
			var err error
			if sep, err = ignition.ToStr(ctx, iso, s); err != nil {
				return closing(ctx, this, err)
			}
		}
		next, err := ignition.GetV(ctx, iso, this, "next")
		if err != nil {
			return V{}, err
		}
		var parts []string
		n, wide := 0, !value.IsASCII(sep)
		for {
			if err := iso.poll(ctx, len(parts)); err != nil {
				return V{}, err
			}
			v, ok, err := ignition.IterNext(ctx, iso, this, next)
			if err != nil {
				return V{}, err
			}
			if !ok {
				return joinParts(wide, strings.Join(parts, sep)), nil
			}
			s := ""
			if !v.IsNullish() {
				if s, err = ignition.ToStr(ctx, iso, v); err != nil {
					return closing(ctx, this, err)
				}
			}
			if n += len(s) + len(sep); n > maxStringLen {
				return closing(ctx, this, iso.throw("RangeError", "Invalid string length"))
			}
			wide = wide || !value.IsASCII(s)
			parts = append(parts, s)
		}
	})
	iso.method(ip, "includes", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if err := object("includes", this); err != nil {
			return V{}, err
		}
		skip := 0.0
		if s := arg(a, 1); s.Kind() != kindUndef {
			if s.Kind() != value.KindSmi && s.Kind() != value.KindNumber || s.ToNumber() != s.ToNumber() || !math.IsInf(s.ToNumber(), 0) && s.ToNumber() != math.Trunc(s.ToNumber()) {
				return closing(ctx, this, iso.typeError("%s is not an integral number", ignition.Describe2(s)))
			}
			if skip = s.ToNumber(); skip < 0 || skip > maxLen && !math.IsInf(skip, 1) {
				return closing(ctx, this, iso.throw("RangeError", "%s must be positive", ignition.Describe2(s)))
			}
		}
		next, err := ignition.GetV(ctx, iso, this, "next")
		if err != nil {
			return V{}, err
		}
		for i := 0; ; i++ {
			if err := iso.poll(ctx, i); err != nil {
				return V{}, err
			}
			v, ok, err := ignition.IterNext(ctx, iso, this, next)
			if !ok || err != nil {
				return boolv(false), err
			}
			if float64(i) >= skip && value.SameValueZero(v, arg(a, 0)) {
				return boolv(true), ignition.IterClose(ctx, iso, this)
			}
		}
	})
	lazy("filter", func(this, next, fn V) (func(Ctx) (V, bool, error), func(Ctx) error) {
		i := -1
		return func(ctx Ctx) (V, bool, error) {
			for {
				v, ok, err := ignition.IterNext(ctx, iso, this, next)
				if !ok || err != nil {
					return V{}, false, err
				}
				i++
				r, err := iso.Call(ctx, fn, V{}, []V{v, intv(i)})
				if err != nil {
					return V{}, false, iso.closeWith(ctx, this, err)
				}
				if r.Truthy() {
					return v, true, nil
				}
			}
		}, nil
	})
	lazy("map", func(this, next, fn V) (func(Ctx) (V, bool, error), func(Ctx) error) {
		i := -1
		return func(ctx Ctx) (V, bool, error) {
			v, ok, err := ignition.IterNext(ctx, iso, this, next)
			if !ok || err != nil {
				return V{}, false, err
			}
			i++
			if v, err = iso.Call(ctx, fn, V{}, []V{v, intv(i)}); err != nil {
				return V{}, false, iso.closeWith(ctx, this, err)
			}
			return v, true, nil
		}, nil
	})
	limit := func(name string, f func(this, next V, n float64) (func(Ctx) (V, bool, error), func(Ctx) error)) {
		iso.method(ip, name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			if err := object(name, this); err != nil {
				return V{}, err
			}
			n, err := ignition.ToNumber(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, iso.closeWith(ctx, this, err)
			}
			if n != n || math.Trunc(n) < 0 || n > maxLen && !math.IsInf(n, 1) {
				return V{}, iso.closeWith(ctx, this, iso.throw("RangeError", "%s must be positive", ignition.Describe2(arg(a, 0))))
			}
			next, err := ignition.GetV(ctx, iso, this, "next")
			if err != nil {
				return V{}, err
			}
			x, c := f(this, next, math.Trunc(n))
			return iso.newHelper(x, c), nil
		})
	}
	limit("take", func(this, next V, n float64) (func(Ctx) (V, bool, error), func(Ctx) error) {
		return func(ctx Ctx) (V, bool, error) {
			if n <= 0 {
				return V{}, false, ignition.IterClose(ctx, iso, this)
			}
			n--
			return ignition.IterNext(ctx, iso, this, next)
		}, func(ctx Ctx) error { return ignition.IterClose(ctx, iso, this) }
	})
	limit("drop", func(this, next V, n float64) (func(Ctx) (V, bool, error), func(Ctx) error) {
		return func(ctx Ctx) (V, bool, error) {
			for ; n > 0; n-- {
				if ok, err := ignition.IterStep(ctx, iso, this, next); !ok || err != nil {
					return V{}, false, err
				}
			}
			return ignition.IterNext(ctx, iso, this, next)
		}, func(ctx Ctx) error { return ignition.IterClose(ctx, iso, this) }
	})
	iso.installChunking = func() {
		chunkSize := func(ctx Ctx, this V, v V) (float64, error) {
			n, err := ignition.ToNumber(ctx, iso, v)
			if err != nil {
				return 0, iso.closeWith(ctx, this, err)
			}
			if n != n || n == 0 || math.IsInf(n, 0) || n != math.Trunc(n) || n < 0 || n > 1<<32-1 {
				return 0, iso.closeWith(ctx, this, iso.throw("RangeError", "%s is not a valid chunk size", ignition.Describe2(v)))
			}
			return n, nil
		}
		iso.method(ip, "chunks", 1, func(ctx Ctx, this V, a []V) (V, error) {
			if err := object("chunks", this); err != nil {
				return V{}, err
			}
			next, err := ignition.GetV(ctx, iso, this, "next")
			if err != nil {
				return V{}, err
			}
			size, err := chunkSize(ctx, this, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			done := false
			return iso.newHelper(func(ctx Ctx) (V, bool, error) {
				if done {
					return V{}, false, nil
				}
				var chunk []V
				for float64(len(chunk)) < size {
					if err := iso.poll(ctx, len(chunk)); err != nil {
						return V{}, false, err
					}
					v, ok, err := ignition.IterNext(ctx, iso, this, next)
					if err != nil {
						return V{}, false, err
					}
					if !ok {
						done = true
						break
					}
					chunk = append(chunk, v)
				}
				if len(chunk) == 0 {
					return V{}, false, nil
				}
				return iso.array(chunk), true, nil
			}, func(ctx Ctx) error {
				if done {
					return nil
				}
				return ignition.IterClose(ctx, iso, this)
			}), nil
		})
		iso.method(ip, "windows", 1, func(ctx Ctx, this V, a []V) (V, error) {
			if err := object("windows", this); err != nil {
				return V{}, err
			}
			next, err := ignition.GetV(ctx, iso, this, "next")
			if err != nil {
				return V{}, err
			}
			size, err := chunkSize(ctx, this, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			partial := false
			if u := arg(a, 1); u.Kind() != kindUndef {
				if u.Kind() != value.KindString {
					return closing(ctx, this, iso.typeError("undersized must be a string"))
				}
				switch u.Str() {
				case "only-full":
				case "allow-partial":
					partial = true
				default:
					return closing(ctx, this, iso.typeError("%s is not a valid undersized value", ignition.Describe2(u)))
				}
			}
			var buf []V
			start := 0
			filled := false
			done := false
			snapshot := func() V {
				out := make([]V, len(buf))
				for i := range buf {
					out[i] = buf[(start+i)%len(buf)]
				}
				return iso.array(out)
			}
			return iso.newHelper(func(ctx Ctx) (V, bool, error) {
				if done {
					return V{}, false, nil
				}
				for {
					if err := iso.poll(ctx, len(buf)); err != nil {
						return V{}, false, err
					}
					v, ok, err := ignition.IterNext(ctx, iso, this, next)
					if err != nil {
						return V{}, false, err
					}
					if !ok {
						done = true
						if partial && !filled && len(buf) > 0 {
							return snapshot(), true, nil
						}
						return V{}, false, nil
					}
					if filled {
						buf[start] = v
						start = (start + 1) % len(buf)
						return snapshot(), true, nil
					}
					buf = append(buf, v)
					if float64(len(buf)) == size {
						filled = true
						return snapshot(), true, nil
					}
				}
			}, func(ctx Ctx) error {
				if done {
					return nil
				}
				return ignition.IterClose(ctx, iso, this)
			}), nil
		})
	}
	lazy("flatMap", func(this, next, fn V) (func(Ctx) (V, bool, error), func(Ctx) error) {
		i := -1
		var in, inNext V
		return func(ctx Ctx) (V, bool, error) {
				for {
					if in.Kind() != kindUndef {
						v, ok, err := ignition.IterNext(ctx, iso, in, inNext)
						if err != nil {
							return V{}, false, iso.closeWith(ctx, this, err)
						}
						if ok {
							return v, true, nil
						}
						in = V{}
					}
					v, ok, err := ignition.IterNext(ctx, iso, this, next)
					if !ok || err != nil {
						return V{}, false, err
					}
					i++
					if v, err = iso.Call(ctx, fn, V{}, []V{v, intv(i)}); err == nil {
						in, inNext, err = iso.flattenable(ctx, v, false)
					}
					if err != nil {
						return V{}, false, iso.closeWith(ctx, this, err)
					}
				}
			}, func(ctx Ctx) error {
				if in.Kind() != kindUndef {
					if err := ignition.IterClose(ctx, iso, in); err != nil {
						return iso.closeWith(ctx, this, err)
					}
				}
				return ignition.IterClose(ctx, iso, this)
			}
	})

	wp := iso.newObj(ip)
	type wrapped struct{ it, next V }
	iso.method(wp, "next", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if this.Kind() == value.KindObject {
			if w, ok := this.Obj().Data.(*wrapped); ok {
				return iso.Call(ctx, w.next, w.it, nil)
			}
		}
		return V{}, iso.incompatible("%WrapForValidIteratorPrototype%.next", this)
	})
	iso.method(wp, "return", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if this.Kind() == value.KindObject {
			if w, ok := this.Obj().Data.(*wrapped); ok {
				m, err := ignition.GetMethod(ctx, iso, w.it, "return")
				if err != nil {
					return V{}, err
				}
				if m.Kind() == kindUndef {
					return ignition.IterResult(iso, V{}, true), nil
				}
				return iso.Call(ctx, m, w.it, nil)
			}
		}
		return V{}, iso.incompatible("%WrapForValidIteratorPrototype%.return", this)
	})
	iso.method(c, "from", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		it, next, err := iso.flattenable(ctx, arg(a, 0), true)
		if err != nil {
			return V{}, err
		}
		ok, err := ignition.OrdinaryInstance(ctx, iso, value.FromFunc(self), it)
		if ok || err != nil {
			return it, err
		}
		o := iso.newObj(wp)
		o.Data = &wrapped{it, next}
		return value.FromObject(o), nil
	})
	iso.installZip(c)
	iso.method(c, "concat", 0, func(ctx Ctx, _ V, a []V) (V, error) {
		type item struct{ v, m V }
		var items []item
		for _, v := range a {
			if !v.IsObject() {
				return V{}, iso.typeError("Iterator.concat called on non-object")
			}
			m, err := ignition.GetMethod(ctx, iso, v, value.SymIterator.Key)
			if err != nil {
				return V{}, err
			}
			if m.Kind() == kindUndef {
				return V{}, iso.typeError("%s is not iterable", ignition.Describe(v))
			}
			items = append(items, item{v, m})
		}
		var it, next V
		return iso.newHelper(func(ctx Ctx) (V, bool, error) {
			for {
				if it.Kind() == kindUndef {
					if len(items) == 0 {
						return V{}, false, nil
					}
					x := items[0]
					items = items[1:]
					var err error
					if it, err = iso.Call(ctx, x.m, x.v, nil); err != nil {
						return V{}, false, err
					}
					if !it.IsObject() {
						return V{}, false, iso.typeError("%s is not an object", ignition.Describe(it))
					}
					if next, err = ignition.GetV(ctx, iso, it, "next"); err != nil {
						return V{}, false, err
					}
				}
				v, ok, err := ignition.IterNext(ctx, iso, it, next)
				if err != nil {
					return V{}, false, iso.closeWith(ctx, it, err)
				}
				if ok {
					return v, ok, nil
				}
				it = V{}
			}
		}, func(ctx Ctx) error {
			if it.Kind() == kindUndef {
				return nil
			}
			return ignition.IterClose(ctx, iso, it)
		}), nil
	})

	// Generators
	for _, x := range []struct {
		name string
		mode int32
	}{{"next", ignition.ModeNext}, {"return", ignition.ModeReturn}, {"throw", ignition.ModeThrow}} {
		iso.method(t.GenProto, x.name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			return ignition.Resume(ctx, iso, this, x.name, x.mode, arg(a, 0))
		})
		iso.method(t.AsyncGenProto, x.name, 1, func(ctx Ctx, this V, a []V) (V, error) {
			return ignition.ResumeAsync(ctx, iso, this, x.name, x.mode, arg(a, 0))
		})
	}
	iso.tag(t.GenProto, "Generator")
	iso.tag(t.AsyncGenProto, "AsyncGenerator")
	iso.symMethod(ip, value.SymDispose, "[Symbol.dispose]", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		m, err := ignition.GetMethod(ctx, iso, this, "return")
		if err == nil && m.Kind() != kindUndef {
			_, err = iso.Call(ctx, m, this, nil)
		}
		return V{}, err
	})
	iso.symMethod(t.AsyncIterProto, value.SymAsyncDispose, "[Symbol.asyncDispose]", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		p, resolve, reject := iso.NewPendingPromise()
		m, err := ignition.GetMethod(ctx, iso, this, "return")
		if err == nil {
			if m.Kind() == kindUndef {
				resolve(V{})
				return p, nil
			}
			var r V
			if r, err = iso.Call(ctx, m, this, []V{{}}); err == nil {
				err = iso.Await(ctx, r, nil, func(_ Ctx, v V, rejected bool) {
					if rejected {
						reject(v)
					} else {
						resolve(V{})
					}
				})
			}
		}
		if err != nil {
			e, ok := ignition.ToException(ctx, iso, err)
			if !ok {
				return V{}, err
			}
			reject(e)
		}
		return p, nil
	})
}
