package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// zipped is one of the iterators that Iterator.zip steps together.
type zipped struct {
	it, next V
	pad      V // stands in for its values once it has ended, in mode longest
	open     bool
}

// zipper is the state of Iterator.zip and Iterator.zipKeyed.
type zipper struct {
	iso  *Isolate
	mode string
	l    []*zipped
}

// add opens an iterator over v.
func (z *zipper) add(ctx Ctx, v V) error {
	it, next, err := z.iso.flattenable(ctx, v, false)
	if err == nil {
		z.l = append(z.l, &zipped{it: it, next: next, open: true})
	}
	return err
}

// close closes the iterators that are still open, the last one first. The
// first error, starting with err, is the one that counts.
func (z *zipper) close(ctx Ctx, err error) error {
	for i := len(z.l) - 1; i >= 0; i-- {
		if x := z.l[i]; x.open {
			x.open = false
			if err != nil {
				err = z.iso.closeWith(ctx, x.it, err)
			} else {
				err = ignition.IterClose(ctx, z.iso, x.it)
			}
		}
	}
	return err
}

// step returns the next value of each iterator; ok is false at the end.
func (z *zipper) step(ctx Ctx) (vals []V, ok bool, err error) {
	if len(z.l) == 0 {
		return nil, false, nil
	}
	vals = make([]V, len(z.l)) // a new one each time: the caller keeps it
	for i, x := range z.l {
		if !x.open {
			vals[i] = x.pad
			continue
		}
		v, ok, err := ignition.IterNext(ctx, z.iso, x.it, x.next)
		if ok && err == nil {
			vals[i] = v
			continue
		}
		x.open = false
		switch {
		case err != nil:
			return nil, false, z.close(ctx, err)
		case z.mode == "shortest":
			return nil, false, z.close(ctx, nil)
		case z.mode == "strict":
			return nil, false, z.close(ctx, z.together(ctx, i))
		}
		more := false
		for _, y := range z.l {
			more = more || y.open
		}
		if !more {
			return nil, false, nil
		}
		vals[i] = x.pad
	}
	return vals, true, nil
}

// together checks that all iterators end now that the one at i has.
func (z *zipper) together(ctx Ctx, i int) error {
	uneven := func() error { return z.iso.typeError("Iterators passed to Iterator.zip in strict mode have different lengths") }
	if i != 0 {
		return uneven()
	}
	for _, x := range z.l[1:] {
		ok, err := ignition.IterStep(ctx, z.iso, x.it, x.next)
		if ok && err == nil {
			return uneven()
		}
		if x.open = false; err != nil {
			return err
		}
	}
	return nil
}

// zipOptions reads the options that both functions take.
func (iso *Isolate) zipOptions(ctx Ctx, name string, a []V) (mode string, padding V, err error) {
	if !arg(a, 0).IsObject() {
		return "", V{}, iso.typeError("%s called on non-object", name)
	}
	o := arg(a, 1)
	if o.Kind() == kindUndef {
		return "shortest", V{}, nil
	}
	if !o.IsObject() {
		return "", V{}, iso.typeError("%s is not an object", ignition.Describe(o))
	}
	m, err := ignition.GetV(ctx, iso, o, "mode")
	if err != nil {
		return "", V{}, err
	}
	switch {
	case m.Kind() == kindUndef:
		return "shortest", V{}, nil
	case m.Kind() == value.KindString:
		mode = m.Str()
	}
	switch mode {
	case "shortest", "strict":
		return mode, V{}, nil
	case "longest":
		padding, err = ignition.GetV(ctx, iso, o, "padding")
		if err == nil && padding.Kind() != kindUndef && !padding.IsObject() {
			err = iso.typeError("%s is not an object", ignition.Describe(padding))
		}
		return mode, padding, err
	}
	return "", V{}, iso.typeError("%s is not a valid mode for %s", ignition.Describe2(m), name)
}

// padFrom takes the padding from an iterable, one value for each iterator.
func (z *zipper) padFrom(ctx Ctx, padding V) error {
	it, next, err := ignition.Iterator(ctx, z.iso, padding)
	if err != nil {
		return err
	}
	for _, x := range z.l {
		v, ok, err := ignition.IterNext(ctx, z.iso, it, next)
		if !ok || err != nil {
			return err
		}
		x.pad = v
	}
	return ignition.IterClose(ctx, z.iso, it)
}

func (iso *Isolate) installZip(c *value.Object) {
	helper := func(z *zipper, result func([]V) V) V {
		return iso.newHelper(func(ctx Ctx) (V, bool, error) {
			vals, ok, err := z.step(ctx)
			if !ok || err != nil {
				return V{}, false, err
			}
			return result(vals), true, nil
		}, func(ctx Ctx) error { return z.close(ctx, nil) })
	}
	iso.method(c, "zip", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		mode, padding, err := iso.zipOptions(ctx, "Iterator.zip", a)
		if err != nil {
			return V{}, err
		}
		in, next, err := ignition.Iterator(ctx, iso, a[0])
		if err != nil {
			return V{}, err
		}
		z := &zipper{iso: iso, mode: mode}
		for {
			v, ok, err := ignition.IterNext(ctx, iso, in, next)
			if err != nil {
				return V{}, z.close(ctx, err)
			}
			if !ok {
				break
			}
			if err := z.add(ctx, v); err != nil {
				return V{}, iso.closeWith(ctx, in, z.close(ctx, err))
			}
		}
		if padding.Kind() != kindUndef {
			if err := z.padFrom(ctx, padding); err != nil {
				return V{}, z.close(ctx, err)
			}
		}
		return helper(z, iso.array), nil
	})
	iso.method(c, "zipKeyed", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		mode, padding, err := iso.zipOptions(ctx, "Iterator.zipKeyed", a)
		if err != nil {
			return V{}, err
		}
		all, err := ignition.OwnKeys(ctx, iso, a[0])
		if err != nil {
			return V{}, err
		}
		z := &zipper{iso: iso, mode: mode}
		var keys []string
		for _, k := range all {
			d, err := ignition.GetOwn(ctx, iso, a[0], k)
			if err != nil {
				return V{}, z.close(ctx, err)
			}
			if d == nil || !d.Enumerable {
				continue
			}
			v, err := ignition.GetV(ctx, iso, a[0], k)
			if err == nil {
				if v.Kind() == kindUndef {
					continue
				}
				err = z.add(ctx, v)
			}
			if err != nil {
				return V{}, z.close(ctx, err)
			}
			keys = append(keys, k)
		}
		if padding.Kind() != kindUndef {
			for i, k := range keys {
				if z.l[i].pad, err = ignition.GetV(ctx, iso, padding, k); err != nil {
					return V{}, z.close(ctx, err)
				}
			}
		}
		return helper(z, func(vals []V) V {
			o := iso.newObj(nil)
			for i, k := range keys {
				o.Set(k, vals[i])
			}
			return value.FromObject(o)
		}), nil
	})
}
