package ignition

import (
	"godeep/pkg/web/v8/value"
)

// --- Names of things in messages ---

// source renders the source text of the expression an instruction works on
// the way V8's CallPrinter does, or "" if there is none.
func (f *frame) source() string { return RenderCall(f.ba.Text(f.pcNow())) }

func (f *frame) pcNow() int {
	if f.live != nil {
		return f.live.PC
	}
	return f.info.PC
}

const intermediate = "(intermediate value)"

func (f *frame) notDestructurable(h Host, v V, ins *Instruction) error {
	s := f.source()
	switch ins.C {
	case described:
		s = callSiteOf(v)
	case namedFor:
		s = ".for"
	case namedCatch:
		s = ".catch"
	case defaulted:
		s = intermediate + intermediate + intermediate
	case readOnly:
		return Throw(h, "TypeError", "Cannot read properties of %s (reading '%s')", v.ToString(), f.ba.Names[ins.B-1])
	}
	if s == "" || s == intermediate {
		s = v.ToString()
	}
	if ins.B > 0 {
		return Throw(h, "TypeError", "Cannot destructure property '%s' of '%s' as it is %s.", f.ba.Names[ins.B-1], s, v.ToString())
	}
	return Throw(h, "TypeError", "Cannot destructure '%s' as it is %s.", s, v.ToString())
}

// --- Iterators ---

func openIterator(ctx Ctx, h Host, v V, text string) (it, next V, err error) {
	if v.IsNullish() {
		return V{}, V{}, notIterable(h, v, text)
	}
	m, err := GetV(ctx, h, v, value.SymIterator.Key)
	if err != nil {
		return V{}, V{}, err
	}
	if !m.IsCallable() {
		return V{}, V{}, notIterable(h, v, text)
	}
	return iteratorFrom(ctx, h, v, m, "Symbol.iterator")
}

func iteratorFrom(ctx Ctx, h Host, v, m V, name string) (it, next V, err error) {
	if it, err = h.Call(ctx, m, v, nil); err != nil {
		return V{}, V{}, err
	}
	if !it.IsObject() {
		return V{}, V{}, Throw(h, "TypeError", "Result of the %s method is not an object", name)
	}
	next, err = GetV(ctx, h, it, "next")
	if next.Kind() == value.KindSmi {
		next = value.FromNumber(float64(next.Int())) // a Smi marks a plain array
	}
	return it, next, err
}

// Iterator gets an iterator of v and its next method.
func Iterator(ctx Ctx, h Host, v V) (it, next V, err error) { return openIterator(ctx, h, v, "") }

func (f *frame) iterator(ctx Ctx, h Host, v V) (it, next V, err error) {
	if v.IsNullish() {
		return V{}, V{}, f.noIterator(h, v, false)
	}
	m, err := GetV(ctx, h, v, value.SymIterator.Key)
	if err != nil {
		return V{}, V{}, err
	}
	if !m.IsCallable() {
		return V{}, V{}, f.noIterator(h, v, false)
	}
	return iteratorFrom(ctx, h, v, m, "Symbol.iterator")
}

func notIterResult(h Host, v V) error {
	return Throw(h, "TypeError", "Iterator result %s is not an object", Describe2(v))
}

func iterDone(ctx Ctx, h Host, res V) (bool, error) {
	if !res.IsObject() {
		return true, notIterResult(h, res)
	}
	d, err := GetV(ctx, h, res, "done")
	return err != nil || d.Truthy(), err
}

// IterNext calls next on iterator it.
func IterNext(ctx Ctx, h Host, it, next V) (v V, ok bool, err error) {
	if !next.IsCallable() {
		return V{}, false, Throw(h, "TypeError", "%s is not a function", Describe(next))
	}
	res, err := h.Call(ctx, next, it, nil)
	if err != nil {
		return V{}, false, err
	}
	done, err := iterDone(ctx, h, res)
	if done || err != nil {
		return V{}, false, err
	}
	v, err = GetV(ctx, h, res, "value")
	return v, err == nil, err
}

// IterStep calls next on iterator it without reading the value.
func IterStep(ctx Ctx, h Host, it, next V) (ok bool, err error) {
	res, err := h.Call(ctx, next, it, nil)
	if err != nil {
		return false, err
	}
	done, err := iterDone(ctx, h, res)
	return !done && err == nil, err
}

// iterStep advances the iterator record it, which counts as done after a
// failure too.
func iterStep(ctx Ctx, h Host, it []V) (v V, ok bool, err error) {
	if it[2].Bool() {
		return V{}, false, nil
	}
	if it[1].Kind() == value.KindSmi {
		a, i := it[0].Arr(), int(it[1].Int())
		if i < len(a.Elements) && a.Elements[i].Kind() != value.KindHole {
			it[1] = value.Smi(int32(i) + 1)
			return a.Elements[i], true, nil
		}
		if i < a.Len() {
			it[1] = value.Smi(int32(i) + 1)
			v, err = GetIdx(ctx, h, it[0], i)
			return v, err == nil, err
		}
		it[2] = value.FromBool(true)
		return V{}, false, nil
	}
	v, ok, err = IterNext(ctx, h, it[0], it[1])
	if !ok {
		it[2] = value.FromBool(true)
	}
	return v, ok, err
}

// iterSkip advances it without looking at the value.
func iterSkip(ctx Ctx, h Host, it []V) error {
	if it[2].Bool() {
		return nil
	}
	it[2] = value.FromBool(true) // unless all goes well
	if !it[1].IsCallable() {
		return Throw(h, "TypeError", "%s is not a function", Describe(it[1]))
	}
	res, err := h.Call(ctx, it[1], it[0], nil)
	if err != nil {
		return err
	}
	done, err := iterDone(ctx, h, res)
	it[2] = value.FromBool(done || err != nil)
	return err
}

// iterRest returns an array of the values that iterator it still has.
func iterRest(ctx Ctx, h Host, it []V) (V, error) {
	var l []V
	for {
		v, ok, err := iterStep(ctx, h, it)
		if !ok || err != nil {
			return value.FromArray(value.NewArray(l, h.ArrayProto())), err
		}
		l = append(l, v)
	}
}

// iterEnd gives up iterator it, unless it is done. With quiet, what goes wrong
// does not matter.
func iterEnd(ctx Ctx, h Host, it []V, quiet bool) error {
	if it[2].Bool() || it[1].Kind() == value.KindSmi {
		return nil
	}
	it[2] = value.FromBool(true)
	if err := IterClose(ctx, h, it[0]); !quiet || ctx.Err() != nil {
		return err
	}
	return nil
}

// IterClose calls the return method of an iterator that is given up.
func IterClose(ctx Ctx, h Host, it V) error {
	m, err := GetMethod(ctx, h, it, "return")
	if err != nil || m.Kind() == value.KindUndefined {
		return err
	}
	r, err := h.Call(ctx, m, it, nil)
	if err == nil && !r.IsObject() {
		err = Throw(h, "TypeError", "%s is not an object", Describe(r))
	}
	return err
}

// Iterate calls fn with every value of iterable v, closing the iterator if
// fn fails.
func Iterate(ctx Ctx, h Host, v V, fn func(V) error) error {
	if v.Kind() == value.KindArray && h.PlainArrayIteration(v.Arr()) {
		for i := 0; i < v.Arr().Len(); i++ {
			x, err := GetIdx(ctx, h, v, i)
			if err != nil {
				return err
			}
			if err = fn(x); err != nil {
				return err
			}
		}
		return nil
	}
	it, next, err := Iterator(ctx, h, v)
	if err != nil {
		return err
	}
	return IterateFrom(ctx, h, it, next, fn)
}

// IterateFrom is Iterate for an iterator that is already open.
func IterateFrom(ctx Ctx, h Host, it, next V, fn func(V) error) error {
	for n := 0; ; n++ {
		if n&0xff == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		x, ok, err := IterNext(ctx, h, it, next)
		if !ok || err != nil {
			return err
		}
		if err = fn(x); err != nil {
			if ctx.Err() == nil {
				_ = IterClose(ctx, h, it)
			}
			return err
		}
	}
}

// List returns the values of an iterable.
func List(ctx Ctx, h Host, v V) ([]V, error) {
	var l []V
	err := Iterate(ctx, h, v, func(x V) error { l = append(l, x); return nil })
	return l, err
}

func (f *frame) spread(ctx Ctx, h Host, l []V, v V) ([]V, error) {
	if v.Kind() == value.KindArray && h.PlainArrayIteration(v.Arr()) && v.Arr().Dense() {
		return append(l, v.Arr().Elements...), nil
	}
	if v.Kind() == value.KindArray && h.PlainArrayIteration(v.Arr()) {
		err := Iterate(ctx, h, v, func(x V) error { l = append(l, x); return nil })
		return l, err
	}
	it, next, err := f.iterator(ctx, h, v)
	if err != nil {
		return l, err
	}
	err = IterateFrom(ctx, h, it, next, func(x V) error { l = append(l, x); return nil })
	return l, err
}

// IterResult makes a {value, done} object.
func IterResult(h Host, v V, done bool) V {
	o := value.NewObject(h.Shapes(), h.ObjectProto())
	o.Set("value", v)
	o.Set("done", value.FromBool(done))
	return value.FromObject(o)
}

// --- for-in ---

type forIn struct {
	keys  []string
	names []V // the same, if they are at hand
	i     int
	own   int // keys before this index are the object's own
	o     V
	shape *value.Shape // of o, if own keys need no check while it stays
	proxy bool
}

func forInPrepare(ctx Ctx, h Host, v V) (*value.Object, error) {
	it := &forIn{}
	if !v.IsNullish() {
		o, err := ToObj(h, v)
		if err != nil {
			return nil, err
		}
		it.o = o
		if o.Kind() == value.KindObject && !o.Obj().Exotic {
			it.shape = o.Obj().Shape
			if keys, ok := it.shape.EnumKeys(); ok && !inheritsEnum(o.Obj().Proto) {
				it.keys, it.own = keys, len(keys)
				it.names, _ = it.shape.EnumNames()
				return &value.Object{Data: it}, nil
			}
		}
		var seen map[string]bool
		for p, first := o, true; ; first = false {
			x := p.Object(h.Shapes())
			skip := !first && !x.Exotic && x.Shape.Count() == 0
			if !skip {
				proxy := x.ProxyData() != nil
				it.proxy = it.proxy || proxy
				keys, err := OwnKeys(ctx, h, p)
				if err != nil {
					return nil, err
				}
				for _, k := range keys {
					if value.IsSymbolKey(k) || seen[k] {
						continue
					}
					enum := proxy
					if !proxy {
						if i := x.Shape.Lookup(k); i >= 0 && !x.Exotic {
							enum = x.Shape.Flags(i)&value.Enumerable != 0
						} else {
							d, err := GetOwn(ctx, h, p, k)
							if err != nil {
								return nil, err
							}
							enum = d != nil && d.Enumerable
						}
					}
					if !first || !enum {
						if seen == nil {
							seen = map[string]bool{}
							for _, s := range it.keys {
								seen[s] = true
							}
						}
						seen[k] = true
					}
					if enum {
						it.keys = append(it.keys, k)
						if seen != nil {
							seen[k] = true
						}
					}
				}
			}
			if first {
				it.own = len(it.keys)
			}
			if p, err = GetProto(ctx, h, p); err != nil {
				return nil, err
			}
			if !p.IsObject() {
				break
			}
			if seen == nil && (p.Object(h.Shapes()).Exotic || p.Object(h.Shapes()).Shape.Count() > 0) {
				seen = map[string]bool{}
				for _, s := range it.keys {
					seen[s] = true
				}
			}
		}
	}
	return &value.Object{Data: it}, nil
}

// inheritsEnum reports whether for-in may find something in p or above it.
func inheritsEnum(p *value.Object) bool {
	for ; p != nil; p = p.Proto {
		if p.Exotic || p.Shape.HasEnum() {
			return true
		}
	}
	return false
}

func forInNext(ctx Ctx, h Host, it *forIn) (V, bool, error) {
	for it.i < len(it.keys) {
		i := it.i
		k := it.keys[i]
		it.i++
		if i < it.own && it.shape != nil && it.o.Obj().Shape == it.shape && !it.shape.Dict() {
			if it.names != nil {
				return it.names[i], true, nil
			}
			return value.FromString(k), true, nil
		}
		ok, err := forInHas(ctx, h, it, k)
		if err != nil {
			return V{}, false, err
		}
		if ok {
			return value.FromString(k), true, nil
		}
	}
	return V{}, false, nil
}

func forInHas(ctx Ctx, h Host, it *forIn, k string) (bool, error) {
	if !it.proxy {
		return Has(ctx, h, it.o, k)
	}
	for p := it.o; p.IsObject(); {
		d, err := GetOwn(ctx, h, p, k)
		if err != nil {
			return false, err
		}
		if d != nil {
			return d.Enumerable, nil
		}
		if p, err = GetProto(ctx, h, p); err != nil {
			return false, err
		}
	}
	return false, nil
}
