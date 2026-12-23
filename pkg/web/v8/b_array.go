package v8

import (
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

const maxLen = 1<<53 - 1

// elem reads element i of o and whether it exists.
func (iso *Isolate) elem(ctx Ctx, o V, i int) (V, bool, error) {
	if o.Kind() == value.KindArray {
		a := o.Arr()
		if i < len(a.Elements) && a.Elements[i].Kind() != value.KindHole {
			return a.Elements[i], true, nil
		}
		if !a.Slow && !iso.IndexedProtos(a.Proto) {
			return V{}, false, iso.poll(ctx, i)
		}
	} else if ta := o.Obj(); ta != nil && ta.TypedArrayData() != nil {
		if i >= ta.TypedArrayData().Len() {
			// %TypedArray%.prototype methods still visit a detached index.
			return V{}, iso.typedReaders, nil
		}
		return ta.TypedArrayData().GetElement(i), true, nil
	}
	if err := iso.poll(ctx, i); err != nil {
		return V{}, false, err
	}
	k := indexKey(i)
	ok, err := ignition.Has(ctx, iso, o, k)
	if !ok || err != nil {
		return V{}, false, err
	}
	v, err := ignition.GetV(ctx, iso, o, k)
	return v, true, err
}

// poll notices cancellation in long loops of built-in code.
func (iso *Isolate) poll(ctx Ctx, i int) error {
	if i&0xfff == 0xfff {
		return ctx.Err()
	}
	return nil
}

func indexKey(i int) string { return value.NumberToString(float64(i)) }

func (iso *Isolate) setElem(ctx Ctx, o V, i int, v V) error {
	return ignition.SetKeyed(ctx, iso, o, intv(i), v, true)
}

func (iso *Isolate) setLength(ctx Ctx, o V, n int) error {
	if o.Kind() == value.KindArray && o.Arr().Plain() && n <= math.MaxUint32 {
		o.Arr().SetLen(n)
		return nil
	}
	return ignition.Put(ctx, iso, o, "length", intv(n))
}

func (iso *Isolate) deleteElem(ctx Ctx, o V, i int) error {
	k := indexKey(i)
	ok, err := ignition.Delete(ctx, iso, o, k)
	if err == nil && !ok {
		err = iso.typeError("Cannot delete property '%s' of %s", k, ignition.Describe(o))
	}
	return err
}

// dense returns the elements of an ordinary array without holes.
func dense(o V) ([]V, bool) {
	if o.Kind() == value.KindArray && o.Arr().Dense() {
		return o.Arr().Elements, true
	}
	return nil, false
}

// packed reports whether all of o is in Elements and its holes, if any, read
// as undefined, so that elements can be moved about.
func (iso *Isolate) packed(o V) bool {
	return o.Kind() == value.KindArray && o.Arr().Plain() && len(o.Arr().Elements) > 0 && o.Arr().Extra == 0 && !iso.IndexedProtos(o.Arr().Proto)
}

func (iso *Isolate) newArrayLen(n int) (V, error) {
	if n > math.MaxUint32 {
		return V{}, iso.throw("RangeError", "Invalid array length")
	}
	return value.FromArray(value.NewArrayLen(n, iso.arrProto)), nil
}

// speciesArray implements ArraySpeciesCreate. plain says that the result is
// an ordinary new array.
func (iso *Isolate) speciesArray(ctx Ctx, o V, n int) (r V, plain bool, err error) {
	arr, err := iso.isArray(o)
	if err != nil {
		return V{}, false, err
	}
	var c V
	if arr {
		if c, err = ignition.GetV(ctx, iso, o, "constructor"); err != nil {
			return V{}, false, err
		}
		if c.Kind() == value.KindFunction && c.Fn().Realm != iso.realm() {
			in := c.Fn().Realm
			if in == nil {
				in = iso.shapes.Main
			}
			if c.Fn() == in.State.(*realmState).intr["Array"].Fn() {
				c = V{} // the Array of another realm
			}
		}
		if c.IsObject() {
			if c, err = ignition.GetV(ctx, iso, c, value.SymSpecies.Key); err != nil {
				return V{}, false, err
			}
			if c.Kind() == value.KindNull {
				c = V{}
			}
		}
	}
	if c.Kind() == kindUndef || c.Kind() == value.KindFunction && c.Fn() == iso.intr["Array"].Fn() {
		r, err = iso.newArrayLen(n)
		return r, true, err
	}
	if !c.IsConstructor() {
		return V{}, false, iso.typeError("object.constructor[Symbol.species] is not a constructor")
	}
	r, err = iso.Construct(ctx, c, []V{intv(n)}, V{})
	return r, false, err
}

// put stores result element i.
func (iso *Isolate) put(ctx Ctx, r V, plain bool, i int, v V) error {
	if plain {
		r.Arr().SetIndex(i, v)
		return nil
	}
	return ignition.CreateData(ctx, iso, r, indexKey(i), v)
}

type listFn = func(ctx Ctx, o V, n int, a []V) (V, error)

// readers are the methods that only read their receiver, shared by Array
// and TypedArray.
func (iso *Isolate) readers() (names []string, m map[string]listFn, length map[string]int) {
	m, length = map[string]listFn{}, map[string]int{}
	def := func(name string, n int, f listFn) { names = append(names, name); m[name] = f; length[name] = n }
	each := func(ctx Ctx, o V, n int, a []V, f func(i int, v, r V) bool) error {
		fn := arg(a, 0)
		if err := iso.callable(fn); err != nil {
			return err
		}
		args := make([]V, 3)
		for i := 0; i < n; i++ {
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			args[0], args[1], args[2] = v, intv(i), o
			r, err := iso.Call(ctx, fn, arg(a, 1), args)
			if err != nil {
				return err
			}
			if !f(i, v, r) {
				return nil
			}
		}
		return nil
	}
	def("forEach", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		return V{}, each(ctx, o, n, a, func(int, V, V) bool { return true })
	})
	def("some", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		res := false
		err := each(ctx, o, n, a, func(_ int, _, r V) bool { res = r.Truthy(); return !res })
		return boolv(res), err
	})
	def("every", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		res := true
		err := each(ctx, o, n, a, func(_ int, _, r V) bool { res = r.Truthy(); return res })
		return boolv(res), err
	})
	find := func(name string, index, last bool) {
		def(name, 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
			fn := arg(a, 0)
			if err := iso.callable(fn); err != nil {
				return V{}, err
			}
			args := make([]V, 3)
			for j := 0; j < n; j++ {
				i := j
				if last {
					i = n - 1 - j
				}
				v, _, err := iso.elem(ctx, o, i)
				if err != nil {
					return V{}, err
				}
				args[0], args[1], args[2] = v, intv(i), o
				r, err := iso.Call(ctx, fn, arg(a, 1), args)
				if err != nil {
					return V{}, err
				}
				if r.Truthy() {
					if index {
						return intv(i), nil
					}
					return v, nil
				}
			}
			if index {
				return value.Smi(-1), nil
			}
			return V{}, nil
		})
	}
	find("find", false, false)
	find("findIndex", true, false)
	find("findLast", false, true)
	find("findLastIndex", true, true)
	reduce := func(name string, right bool) {
		def(name, 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
			fn := arg(a, 0)
			if err := iso.callable(fn); err != nil {
				return V{}, err
			}
			acc, have := arg(a, 1), len(a) > 1
			args := make([]V, 4)
			for j := 0; j < n; j++ {
				i := j
				if right {
					i = n - 1 - j
				}
				v, ok, err := iso.elem(ctx, o, i)
				if err != nil {
					return V{}, err
				}
				if !ok {
					continue
				}
				if !have {
					acc, have = v, true
					continue
				}
				args[0], args[1], args[2], args[3] = acc, v, intv(i), o
				if acc, err = iso.Call(ctx, fn, V{}, args); err != nil {
					return V{}, err
				}
			}
			if !have {
				return V{}, iso.typeError("Reduce of empty array with no initial value")
			}
			return acc, nil
		})
	}
	reduce("reduce", false)
	reduce("reduceRight", true)
	def("indexOf", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if n == 0 {
			return value.Smi(-1), nil
		}
		from, err := iso.relIndex(ctx, arg(a, 1), n, 0)
		if err != nil {
			return V{}, err
		}
		x := arg(a, 0)
		ta := o.Kind() == value.KindObject && o.Obj().TypedArrayData() != nil
		for i := from; i < n; i++ {
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return V{}, err
			}
			if ok && value.StrictEqual(v, x) && !(ta && i >= o.Obj().TypedArrayData().Len()) {
				return intv(i), nil
			}
		}
		return value.Smi(-1), nil
	})
	def("lastIndexOf", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if n == 0 {
			return value.Smi(-1), nil
		}
		from := float64(n - 1)
		if len(a) > 1 {
			f, err := ignition.ToInt(ctx, iso, a[1])
			if err != nil {
				return V{}, err
			}
			if f >= 0 {
				from = min(f, from)
			} else {
				from = float64(n) + f
			}
		}
		x := arg(a, 0)
		ta := o.Kind() == value.KindObject && o.Obj().TypedArrayData() != nil
		for i := int(max(from, -1)); i >= 0; i-- {
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return V{}, err
			}
			if ok && value.StrictEqual(v, x) && !(ta && i >= o.Obj().TypedArrayData().Len()) {
				return intv(i), nil
			}
		}
		return value.Smi(-1), nil
	})
	def("includes", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if n == 0 {
			return boolv(false), nil
		}
		from, err := iso.relIndex(ctx, arg(a, 1), n, 0)
		if err != nil {
			return V{}, err
		}
		x := arg(a, 0)
		l, _ := dense(o)
		for i := from; i < n; i++ {
			var v V
			if i < len(l) {
				v = l[i]
			} else if v, err = ignition.GetIdx(ctx, iso, o, i); err == nil {
				err = iso.poll(ctx, i)
			}
			if err != nil {
				return V{}, err
			}
			if value.SameValueZero(v, x) {
				return boolv(true), nil
			}
		}
		return boolv(false), nil
	})
	def("at", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if f < 0 {
			f += float64(n)
		}
		if f < 0 || f >= float64(n) {
			return V{}, nil
		}
		v, _, err := iso.elem(ctx, o, int(f))
		return v, err
	})
	def("join", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		sep := ","
		if s := arg(a, 0); s.Kind() != kindUndef {
			var err error
			if sep, err = ignition.ToStr(ctx, iso, s); err != nil {
				return V{}, err
			}
		}
		return iso.join(ctx, o, n, sep, func(v V) (string, error) { return ignition.ToStr(ctx, iso, v) })
	})
	return names, m, length
}

func identity(o V) any {
	switch o.Kind() {
	case value.KindArray:
		return o.Arr()
	case value.KindFunction:
		return o.Fn()
	}
	return o.Obj()
}

// present lists the elements below n of an array that is mostly holes.
func (iso *Isolate) present(o V, n int) (l []int, sparse bool) {
	if o.Kind() != value.KindArray || o.Arr().Proto != iso.arrProto || iso.IndexedProtos(o.Arr().Proto) || n <= 2*len(o.Arr().Elements)+1000 {
		return nil, false
	}
	if o.Arr().Slow {
		for _, k := range o.Arr().Props.OwnKeys(true) {
			if i, ok := value.ParseIndex(k); ok && i < n {
				if d := o.Arr().Props.GetOwnDescriptor(k); n < 1<<24 && (d.Get.Kind() != value.KindUndefined || d.Set.Kind() != value.KindUndefined || d.Value.IsObject()) {
					return nil, false // may change the array as it is read
				}
				l = append(l, i)
			}
		}
		return l, true
	}
	for i := range min(n, len(o.Arr().Elements)) {
		if o.Arr().Elements[i].Kind() != value.KindHole {
			l = append(l, i)
		}
	}
	return l, true
}

func (iso *Isolate) join(ctx Ctx, o V, n int, sep string, conv func(V) (string, error)) (V, error) {
	return iso.joinWith(ctx, o, n, sep, false, conv)
}

// joinWith is join; every says that conv is wanted for strings as well.
func (iso *Isolate) joinWith(ctx Ctx, o V, n int, sep string, every bool, conv func(V) (string, error)) (V, error) {
	id := identity(o)
	for _, x := range iso.joining {
		if x == id {
			return str(""), nil
		}
	}
	if err := iso.CheckDepth(); err != nil {
		return V{}, err
	}
	iso.joining = append(iso.joining, id)
	depth := len(iso.joining)
	defer func() { iso.joining = iso.joining[:depth-1] }()
	if n > 1 && (n-1)*len(sep) > 1<<29 {
		return V{}, iso.throw("RangeError", "Invalid string length")
	}
	var b strings.Builder
	wide := !value.IsASCII(sep)
	present, sparse := iso.present(o, n)
	at := 0 // separators written
	for k := 0; ; k++ {
		i := k
		if sparse {
			if i = n - 1; k < len(present) {
				i = present[k]
			}
		}
		if i < n && len(sep) > 0 {
			if b.Len()+(i-at)*len(sep) > maxStringLen {
				return V{}, iso.throw("RangeError", "Invalid string length")
			}
			b.WriteString(strings.Repeat(sep, i-at))
			at = i
		}
		if k >= n || sparse && k >= len(present) {
			break
		}
		var v V
		var err error
		if o.Kind() == value.KindObject && o.Obj().Exotic && o.Obj().TypedArrayData() == nil {
			if v, err = ignition.GetIdx(ctx, iso, o, i); err == nil {
				err = iso.poll(ctx, i)
			}
		} else {
			v, _, err = iso.elem(ctx, o, i)
		}
		if err != nil {
			return V{}, err
		}
		switch v.Kind() {
		case value.KindUndefined, value.KindNull:
			continue
		case value.KindString:
			if every {
				break
			}
			b.WriteString(v.Str())
			wide = wide || !v.StrASCII()
			if b.Len() > 1<<29 {
				return V{}, iso.throw("RangeError", "Invalid string length")
			}
			continue
		}
		s, err := conv(v)
		if err != nil {
			return V{}, err
		}
		wide = wide || !value.IsASCII(s)
		b.WriteString(s)
		if b.Len() > 1<<29 {
			return V{}, iso.throw("RangeError", "Invalid string length")
		}
	}
	if wide {
		// Halves of a surrogate pair may have met.
		return str(value.DecodeUTF16(value.EncodeUTF16(b.String()))), nil
	}
	return str(b.String()), nil
}

// maxSort is the most elements that are copied out of an object at once.
const maxSort = 1 << 27

// sortList sorts l stably; less may fail.
func sortList(l []V, cmp func(a, b V) (float64, error)) ([]V, error) {
	n := len(l)
	src, dst := append([]V(nil), l...), make([]V, n)
	const run = 8
	for lo := 0; lo < n; lo += run {
		hi := min(lo+run, n)
		for i := lo + 1; i < hi; i++ {
			x := src[i]
			j := i
			for ; j > lo; j-- {
				c, err := cmp(src[j-1], x)
				if err != nil {
					return nil, err
				}
				if c <= 0 {
					break
				}
				src[j] = src[j-1]
			}
			src[j] = x
		}
	}
	for w := run; w < n; w *= 2 {
		for lo := 0; lo < n; lo += 2 * w {
			mid, hi := min(lo+w, n), min(lo+2*w, n)
			i, j, k := lo, mid, lo
			for i < mid && j < hi {
				c, err := cmp(src[i], src[j])
				if err != nil {
					return nil, err
				}
				if c <= 0 {
					dst[k] = src[i]
					i++
				} else {
					dst[k] = src[j]
					j++
				}
				k++
			}
			k += copy(dst[k:], src[i:mid])
			copy(dst[k:], src[j:hi])
		}
		src, dst = dst, src
	}
	return src, nil
}

// sortValues sorts the way Array.prototype.sort does, undefined last.
func (iso *Isolate) sortValues(ctx Ctx, l []V, fn V) ([]V, error) {
	vals := l[:0:0]
	undef := 0
	smis := true
	for _, v := range l {
		if v.Kind() == kindUndef {
			undef++
			continue
		}
		smis = smis && v.Kind() == value.KindString
		vals = append(vals, v)
	}
	var err error
	if fn.Kind() != kindUndef {
		args := make([]V, 2)
		vals, err = sortList(vals, func(a, b V) (float64, error) {
			args[0], args[1] = a, b
			r, err := iso.Call(ctx, fn, V{}, args)
			if err != nil {
				return 0, err
			}
			var n float64
			if r.Kind() == value.KindSmi {
				n = float64(r.Int())
			} else {
				var err error
				n, err = ignition.ToNumber(ctx, iso, r)
				if err != nil {
					return 0, err
				}
			}
			// SortCompare: a NaN compare result is +0, so the order stays stable.
			if math.IsNaN(n) {
				return 0, nil
			}
			return n, nil
		})
	} else if smis {
		vals, err = sortList(vals, func(a, b V) (float64, error) {
			return float64(value.CompareStrings(a.Str(), b.Str())), nil
		})
	} else {
		keys, order := make([]string, len(vals)), make([]V, len(vals))
		for i, v := range vals {
			s, err := ignition.ToStr(ctx, iso, v)
			if err != nil {
				return nil, err
			}
			keys[i], order[i] = s, value.Smi(int32(i))
		}
		if order, err = sortList(order, func(a, b V) (float64, error) {
			return float64(value.CompareStrings(keys[a.Int()], keys[b.Int()])), nil
		}); err == nil {
			out := make([]V, len(vals))
			for i, k := range order {
				out[i] = vals[k.Int()]
			}
			vals = out
		}
	}
	if err != nil {
		return nil, err
	}
	for ; undef > 0; undef-- {
		vals = append(vals, V{})
	}
	return vals, nil
}

func (iso *Isolate) checkCompare(fn V) error {
	if fn.Kind() != kindUndef && !fn.IsCallable() {
		return iso.typeError("The comparison function must be either a function or undefined: %s", ignition.Describe2(fn))
	}
	return nil
}

func (iso *Isolate) installArray() {
	p := iso.arrProto
	call := func(ctx Ctx, nt V, a []V) (V, error) {
		proto, err := ignition.ProtoFromCtor(ctx, iso, nt, p)
		if err != nil {
			return V{}, err
		}
		if len(a) == 1 && (a[0].Kind() == value.KindSmi || a[0].Kind() == value.KindNumber) {
			f := a[0].ToNumber()
			if f < 0 || f > math.MaxUint32 || f != math.Trunc(f) {
				return V{}, iso.throw("RangeError", "Invalid array length")
			}
			return value.FromArray(value.NewArrayLen(int(f), proto)), nil
		}
		return value.FromArray(value.NewArray(append([]V(nil), a...), proto)), nil
	}
	ctor := iso.ctor("Array", 1, p, func(ctx Ctx, _ V, a []V) (V, error) { return call(ctx, V{}, a) }, call)
	iso.intr["Array"] = value.FromFunc(ctor)
	iso.species(ctor)
	c := ctor.Own(iso.shapes)
	iso.method(c, "isArray", 1, func(_ Ctx, _ V, a []V) (V, error) {
		b, err := iso.isArray(arg(a, 0))
		return boolv(b), err
	}).Fn().Quick = func(_ V, a []V) (V, bool) {
		if len(a) == 0 || a[0].Kind() == value.KindObject {
			return V{}, false
		}
		return boolv(a[0].Kind() == value.KindArray), true
	}
	// create makes the result of from and of.
	create := func(ctx Ctx, this V, args ...V) (V, bool, error) {
		if !this.IsConstructor() || this.Kind() == value.KindFunction && this.Fn() == ctor {
			if len(args) > 0 {
				r, err := iso.newArrayLen(int(args[0].ToNumber()))
				return r, true, err
			}
			return iso.array(nil), true, nil
		}
		r, err := iso.Construct(ctx, this, args, V{})
		return r, false, err
	}
	iso.method(c, "from", 1, func(ctx Ctx, this V, a []V) (V, error) {
		items, fn, thisArg := arg(a, 0), arg(a, 1), arg(a, 2)
		if fn.Kind() != kindUndef {
			if err := iso.callable(fn); err != nil {
				return V{}, err
			}
		}
		mapv := func(v V, i int) (V, error) {
			if fn.Kind() == kindUndef {
				return v, nil
			}
			return iso.Call(ctx, fn, thisArg, []V{v, intv(i)})
		}
		if items.IsNullish() {
			return V{}, iso.typeError("%s is not iterable", items.ToString())
		}
		m, err := ignition.IteratorMethod(ctx, iso, items, "%Array%.from")
		if err != nil {
			return V{}, err
		}
		if m.Kind() != kindUndef {
			r, plain, err := create(ctx, this)
			if err != nil {
				return V{}, err
			}
			i := 0
			add := func(v V) error {
				v, err := mapv(v, i)
				if err != nil {
					return err
				}
				err = iso.put(ctx, r, plain, i, v)
				i++
				return err
			}
			if items.Kind() == value.KindArray && iso.PlainArrayIteration(items.Arr()) {
				err = ignition.Iterate(ctx, iso, items, add)
			} else {
				var it, next V
				if it, err = iso.Call(ctx, m, items, nil); err != nil {
					return V{}, err
				}
				if !it.IsObject() {
					return V{}, iso.typeError("Result of the Symbol.iterator method is not an object")
				}
				if next, err = ignition.GetV(ctx, iso, it, "next"); err != nil {
					return V{}, err
				}
				err = ignition.IterateFrom(ctx, iso, it, next, add)
			}
			if err != nil {
				return V{}, err
			}
			return r, iso.setLength(ctx, r, i)
		}
		o, _ := ignition.ToObj(iso, items)
		n, err := ignition.LengthOf(ctx, iso, o)
		if err != nil {
			return V{}, err
		}
		r, plain, err := create(ctx, this, intv(n))
		if err != nil {
			return V{}, err
		}
		for i := 0; i < n; i++ {
			v, err := ignition.GetIdx(ctx, iso, o, i)
			if err == nil {
				err = iso.poll(ctx, i)
			}
			if err != nil {
				return V{}, err
			}
			if v, err = mapv(v, i); err != nil {
				return V{}, err
			}
			if err = iso.put(ctx, r, plain, i, v); err != nil {
				return V{}, err
			}
		}
		return r, iso.setLength(ctx, r, n)
	})
	iso.selfHosted(c, "fromAsync", 1, `async function fromAsync(items, mapfn = undefined, thisArg = undefined) {
  const map = mapfn !== undefined;
  if (map && typeof mapfn != "function") throw new TypeError(String(mapfn) + " is not a function");
  const ctor = isCtor(this) ? this : Array;
  let am = items[Symbol.asyncIterator], sm;
  if (am === undefined || am === null) { am = undefined; sm = items[Symbol.iterator]; }
  if (am !== undefined || (sm !== undefined && sm !== null)) {
    const a = new ctor();
    let i = 0;
    for await (let v of (am !== undefined ? { [Symbol.asyncIterator]: () => call(am, items) } : { [Symbol.iterator]: () => call(sm, items) })) {
      if (map) v = await call(mapfn, thisArg, v, i);
      define(a, i, v);
      i++;
    }
    a.length = i;
    return a;
  }
  const o = Object(items), n = toLength(o.length), a = new ctor(n);
  for (let i = 0; i < n; i++) {
    let v = await o[i];
    if (map) v = await call(mapfn, thisArg, v, i);
    define(a, i, v);
  }
  a.length = n;
  return a;
}`)
	iso.method(c, "of", 0, func(ctx Ctx, this V, a []V) (V, error) {
		r, plain, err := create(ctx, this, intv(len(a)))
		if err != nil {
			return V{}, err
		}
		for i, v := range a {
			if err := iso.put(ctx, r, plain, i, v); err != nil {
				return V{}, err
			}
		}
		return r, iso.setLength(ctx, r, len(a))
	})

	// Array.prototype
	recv := func(ctx Ctx, this V, name string) (V, int, error) {
		if this.Kind() == value.KindArray {
			return this, this.Arr().Len(), nil
		}
		if this.IsNullish() && name == "sort" {
			return V{}, 0, iso.typeError("Cannot convert undefined or null to object")
		}
		if this.IsNullish() {
			return V{}, 0, iso.typeError("Array.prototype.%s called on null or undefined", name)
		}
		o, _ := ignition.ToObj(iso, this)
		n, err := ignition.LengthOf(ctx, iso, o)
		return o, n, err
	}
	def := func(name string, n int, f listFn) V {
		return iso.method(p, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			o, l, err := recv(ctx, this, name)
			if err != nil {
				return V{}, err
			}
			if name == "join" && l > 1<<32-1 {
				return V{}, iso.typeError("Invalid array length")
			}
			prev := iso.typedReaders
			iso.typedReaders = false
			defer func() { iso.typedReaders = prev }()
			return f(ctx, o, l, a)
		})
	}
	names, readers, lens := iso.readers()
	for _, n := range names {
		def(n, lens[n], readers[n])
	}
	iso.intr["ArrayJoin"], _ = p.Get("join")
	iso.method(p, "concat", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if this.IsNullish() {
			return V{}, iso.typeError("Array.prototype.concat called on null or undefined")
		}
		o, _ := ignition.ToObj(iso, this)
		r, plain, err := iso.speciesArray(ctx, o, 0)
		if err != nil {
			return V{}, err
		}
		n := 0
		for i := -1; i < len(a); i++ {
			e := o
			if i >= 0 {
				e = a[i]
			}
			spread := false
			if e.IsObject() {
				s, err := ignition.GetV(ctx, iso, e, value.SymIsConcatSpreadable.Key)
				if err != nil {
					return V{}, err
				}
				if s.Kind() != kindUndef {
					spread = s.Truthy()
				} else if spread, err = iso.isArray(e); err != nil {
					return V{}, err
				}
			}
			if !spread {
				if n >= maxLen {
					return V{}, iso.typeError("Invalid array length")
				}
				if r.Kind() == value.KindArray && n >= math.MaxUint32 {
					return V{}, iso.throw("RangeError", "Invalid array length")
				}
				if err := iso.put(ctx, r, plain, n, e); err != nil {
					return V{}, err
				}
				n++
				continue
			}
			if l, ok := dense(e); ok && plain && !r.Arr().Slow && n == len(r.Arr().Elements) {
				r.Arr().Elements = append(r.Arr().Elements, l...)
				n += len(l)
				continue
			}
			m, err := ignition.LengthOf(ctx, iso, e)
			if err != nil {
				return V{}, err
			}
			if n+m > maxLen {
				return V{}, iso.typeError("Invalid array length")
			}
			err = iso.eachPresent(ctx, e, 0, m, func(j int, v V) error {
				if r.Kind() == value.KindArray && n+j >= math.MaxUint32 {
					return iso.throw("RangeError", "Invalid array length")
				}
				return iso.put(ctx, r, plain, n+j, v)
			})
			if err != nil {
				return V{}, err
			}
			n += m
		}
		if r.Kind() == value.KindArray && n > math.MaxUint32 {
			n = math.MaxUint32
		}
		return r, iso.setLength(ctx, r, n)
	})
	def("copyWithin", 2, func(ctx Ctx, o V, n int, a []V) (V, error) {
		to, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		from, err := iso.relIndex(ctx, arg(a, 1), n, 0)
		if err != nil {
			return V{}, err
		}
		end, err := iso.relIndex(ctx, arg(a, 2), n, n)
		if err != nil {
			return V{}, err
		}
		return o, iso.moveElems(ctx, o, from, to, min(end-from, n-to))
	})
	def("fill", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		from, err := iso.relIndex(ctx, arg(a, 1), n, 0)
		if err != nil {
			return V{}, err
		}
		to, err := iso.relIndex(ctx, arg(a, 2), n, n)
		if err != nil {
			return V{}, err
		}
		for i := from; i < to; i++ {
			if err := iso.poll(ctx, i); err != nil {
				return V{}, err
			}
			if err := iso.setElem(ctx, o, i, arg(a, 0)); err != nil {
				return V{}, err
			}
		}
		return o, nil
	})
	def("map", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		fn := arg(a, 0)
		if err := iso.callable(fn); err != nil {
			return V{}, err
		}
		r, plain, err := iso.speciesArray(ctx, o, n)
		if err != nil {
			return V{}, err
		}
		args := make([]V, 3)
		for i := 0; i < n; i++ {
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return V{}, err
			}
			if !ok {
				continue
			}
			args[0], args[1], args[2] = v, intv(i), o
			if v, err = iso.Call(ctx, fn, arg(a, 1), args); err != nil {
				return V{}, err
			}
			if err = iso.put(ctx, r, plain, i, v); err != nil {
				return V{}, err
			}
		}
		return r, nil
	})
	def("filter", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		fn := arg(a, 0)
		if err := iso.callable(fn); err != nil {
			return V{}, err
		}
		r, plain, err := iso.speciesArray(ctx, o, 0)
		if err != nil {
			return V{}, err
		}
		args := make([]V, 3)
		to := 0
		for i := 0; i < n; i++ {
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return V{}, err
			}
			if !ok {
				continue
			}
			args[0], args[1], args[2] = v, intv(i), o
			t, err := iso.Call(ctx, fn, arg(a, 1), args)
			if err != nil {
				return V{}, err
			}
			if t.Truthy() {
				if err = iso.put(ctx, r, plain, to, v); err != nil {
					return V{}, err
				}
				to++
			}
		}
		return r, nil
	})
	var flatten func(ctx Ctx, r V, plain bool, o V, n, at int, depth float64, fn, thisArg V) (int, error)
	flatten = func(ctx Ctx, r V, plain bool, o V, n, at int, depth float64, fn, thisArg V) (int, error) {
		if err := iso.CheckDepth(); err != nil {
			return 0, err
		}
		iso.depth++
		iso.slots += iso.minFrame()
		defer func() { iso.depth--; iso.slots -= iso.minFrame() }()
		for i := 0; i < n; i++ {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			v, ok, err := iso.elem(ctx, o, i)
			if err != nil {
				return 0, err
			}
			if !ok {
				continue
			}
			if fn.Kind() != kindUndef {
				if v, err = iso.Call(ctx, fn, thisArg, []V{v, intv(i), o}); err != nil {
					return 0, err
				}
			}
			arr := false
			if depth > 0 {
				if arr, err = iso.isArray(v); err != nil {
					return 0, err
				}
			}
			if arr {
				m, err := ignition.LengthOf(ctx, iso, v)
				if err != nil {
					return 0, err
				}
				if at, err = flatten(ctx, r, plain, v, m, at, depth-1, V{}, V{}); err != nil {
					return 0, err
				}
				continue
			}
			if err = iso.put(ctx, r, plain, at, v); err != nil {
				return 0, err
			}
			at++
		}
		return at, nil
	}
	def("flat", 0, func(ctx Ctx, o V, n int, a []V) (V, error) {
		depth := 1.0
		if d := arg(a, 0); d.Kind() != kindUndef {
			var err error
			if depth, err = ignition.ToInt(ctx, iso, d); err != nil {
				return V{}, err
			}
		}
		r, plain, err := iso.speciesArray(ctx, o, 0)
		if err != nil {
			return V{}, err
		}
		_, err = flatten(ctx, r, plain, o, n, 0, depth, V{}, V{})
		return r, err
	})
	def("flatMap", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if !arg(a, 0).IsCallable() {
			return V{}, iso.typeError("flatMap mapper function is not callable")
		}
		r, plain, err := iso.speciesArray(ctx, o, 0)
		if err != nil {
			return V{}, err
		}
		_, err = flatten(ctx, r, plain, o, n, 0, 1, a[0], arg(a, 1))
		return r, err
	})
	def("pop", 0, func(ctx Ctx, o V, n int, _ []V) (V, error) {
		if o.Kind() == value.KindArray && o.Arr().Plain() && n > 0 && n == len(o.Arr().Elements) && o.Arr().Elements[n-1].Kind() != value.KindHole {
			v := o.Arr().Elements[n-1]
			o.Arr().Elements[n-1] = V{}
			o.Arr().Elements = o.Arr().Elements[:n-1]
			o.Arr().Extra = 0
			return v, nil
		}
		if n == 0 {
			return V{}, iso.setLength(ctx, o, 0)
		}
		v, err := ignition.GetIdx(ctx, iso, o, n-1)
		if err != nil {
			return V{}, err
		}
		if err = iso.deleteElem(ctx, o, n-1); err != nil {
			return V{}, err
		}
		return v, iso.setLength(ctx, o, n-1)
	})
	def("push", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if o.Kind() == value.KindArray && o.Arr().Plain() && n == len(o.Arr().Elements) && !iso.IndexedProtos(o.Arr().Proto) {
			o.Arr().Elements = append(o.Arr().Elements, a...)
			return intv(n + len(a)), nil
		}
		if n+len(a) > maxLen {
			return V{}, iso.typeError("Pushing %d elements on an array-like of length %d is disallowed by ECMA-262", len(a), n)
		}
		for i, v := range a {
			if err := iso.setElem(ctx, o, n+i, v); err != nil {
				return V{}, err
			}
		}
		return intv(n + len(a)), iso.setLength(ctx, o, n+len(a))
	})
	def("reverse", 0, func(ctx Ctx, o V, n int, _ []V) (V, error) {
		if l, ok := dense(o); ok {
			for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
				l[i], l[j] = l[j], l[i]
			}
			return o, nil
		}
		if ta := o.Obj(); ta != nil && ta.TypedArrayData() != nil && n > ta.TypedArrayData().Len() {
			return V{}, iso.typeError("Cannot delete property '%d' of %s", n-1, ignition.Describe(o))
		}
		for i := 0; i < n/2; i++ {
			j := n - 1 - i
			x, okx, err := iso.elem(ctx, o, i)
			if err != nil {
				return V{}, err
			}
			y, oky, err := iso.elem(ctx, o, j)
			if err != nil {
				return V{}, err
			}
			if oky {
				err = iso.setElem(ctx, o, i, y)
			} else if okx {
				err = iso.deleteElem(ctx, o, i)
			}
			if err != nil {
				return V{}, err
			}
			if okx {
				err = iso.setElem(ctx, o, j, x)
			} else if oky {
				err = iso.deleteElem(ctx, o, j)
			}
			if err != nil {
				return V{}, err
			}
		}
		return o, nil
	})
	def("shift", 0, func(ctx Ctx, o V, n int, _ []V) (V, error) {
		if n == 0 {
			return V{}, iso.setLength(ctx, o, 0)
		}
		if iso.packed(o) {
			l := o.Arr().Elements
			v := l[0]
			if v.Kind() == value.KindHole {
				v = V{}
			}
			l[0] = V{}
			// Moving the start along makes a queue's shift cheap; the space is
			// reclaimed when the array next grows.
			o.Arr().Elements = l[1:]
			return v, nil
		}
		v, err := ignition.GetIdx(ctx, iso, o, 0)
		if err != nil {
			return V{}, err
		}
		if err = iso.moveElems(ctx, o, 1, 0, n-1); err != nil {
			return V{}, err
		}
		if err = iso.deleteElem(ctx, o, n-1); err != nil {
			return V{}, err
		}
		return v, iso.setLength(ctx, o, n-1)
	})
	def("unshift", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if iso.packed(o) {
			o.Arr().Unshift(a)
			return intv(n + len(a)), nil
		}
		if len(a) > 0 {
			if n+len(a) > maxLen {
				return V{}, iso.typeError("Invalid array length")
			}
			if err := iso.moveElems(ctx, o, 0, len(a), n); err != nil {
				return V{}, err
			}
			for i, v := range a {
				if err := iso.setElem(ctx, o, i, v); err != nil {
					return V{}, err
				}
			}
		}
		return intv(n + len(a)), iso.setLength(ctx, o, n+len(a))
	})
	def("slice", 2, func(ctx Ctx, o V, n int, a []V) (V, error) {
		from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		to, err := iso.relIndex(ctx, arg(a, 1), n, n)
		if err != nil {
			return V{}, err
		}
		cnt := max(to-from, 0)
		r, plain, err := iso.speciesArray(ctx, o, cnt)
		if err != nil {
			return V{}, err
		}
		if l, ok := dense(o); ok && plain && from+cnt <= len(l) {
			r.Arr().Elements = append([]V(nil), l[from:from+cnt]...)
			return r, nil
		}
		if err = iso.eachPresent(ctx, o, from, from+cnt, func(i int, v V) error { return iso.put(ctx, r, plain, i-from, v) }); err != nil {
			return V{}, err
		}
		return r, iso.setLength(ctx, r, cnt)
	})
	def("sort", 1, func(ctx Ctx, o V, n int, a []V) (V, error) {
		if n > maxSort && o.Kind() != value.KindArray {
			return V{}, iso.throw("RangeError", "Invalid array length")
		}
		var l []V
		if err := iso.eachPresent(ctx, o, 0, n, func(_ int, v V) error { l = append(l, v); return nil }); err != nil {
			return V{}, err
		}
		l, err := iso.sortValues(ctx, l, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if d, ok := dense(o); ok && len(d) == len(l) && len(d) == n {
			copy(d, l)
			return o, nil
		}
		for i, v := range l {
			if err := iso.setElem(ctx, o, i, v); err != nil {
				return V{}, err
			}
		}
		for i := len(l); i < n; i++ {
			if err := iso.poll(ctx, i); err != nil {
				return V{}, err
			}
			if err := iso.deleteElem(ctx, o, i); err != nil {
				return V{}, err
			}
		}
		return o, nil
	})
	// The comparison function is checked before the length is read.
	sorted, _ := p.Get("sort")
	inner := sorted.Fn().Native
	sorted.Fn().Native = func(ctx Ctx, this V, a []V) (V, error) {
		if err := iso.checkCompare(arg(a, 0)); err != nil {
			return V{}, err
		}
		return inner(ctx, this, a)
	}
	splice := func(ctx Ctx, n int, a []V) (start, del int, items []V, err error) {
		if start, err = iso.relIndex(ctx, arg(a, 0), n, 0); err != nil {
			return
		}
		switch len(a) {
		case 0:
		case 1:
			del = n - start
		default:
			var f float64
			if f, err = ignition.ToInt(ctx, iso, a[1]); err != nil {
				return
			}
			del = int(min(max(f, 0), float64(n-start)))
			items = a[2:]
		}
		if n+len(items)-del > maxLen {
			err = iso.typeError("Invalid array length")
		}
		return
	}
	def("splice", 2, func(ctx Ctx, o V, n int, a []V) (V, error) {
		start, del, items, err := splice(ctx, n, a)
		if err != nil {
			return V{}, err
		}
		r, plain, err := iso.speciesArray(ctx, o, del)
		if err != nil {
			return V{}, err
		}
		if l, ok := dense(o); ok && plain && len(l) == n && (len(items) <= del || !iso.IndexedProtos(o.Arr().Proto)) {
			r.Arr().Elements = append([]V(nil), l[start:start+del]...)
			if d := len(items) - del; d <= 0 {
				copy(l[start:], items)
				copy(l[start+len(items):], l[start+del:])
				clear(l[n+d:])
				o.Arr().Elements = l[:n+d]
			} else {
				l = append(l, make([]V, d)...)
				copy(l[start+len(items):], l[start+del:n])
				copy(l[start:], items)
				o.Arr().Elements = l
			}
			return r, nil
		}
		if err = iso.eachPresent(ctx, o, start, start+del, func(i int, v V) error { return iso.put(ctx, r, plain, i-start, v) }); err != nil {
			return V{}, err
		}
		if err = iso.setLength(ctx, r, del); err != nil {
			return V{}, err
		}
		if len(items) != del {
			if err = iso.moveElems(ctx, o, start+del, start+len(items), n-start-del); err != nil {
				return V{}, err
			}
			for i := n; i > n-del+len(items); i-- {
				if err = iso.poll(ctx, i); err == nil {
					err = iso.deleteElem(ctx, o, i-1)
				}
				if err != nil {
					return V{}, err
				}
			}
		}
		for i, v := range items {
			if err = iso.setElem(ctx, o, start+i, v); err != nil {
				return V{}, err
			}
		}
		return r, iso.setLength(ctx, o, n-del+len(items))
	})
	// copyOf reads the n elements of o but for the one at skip.
	copyOf := func(ctx Ctx, o V, n, skip int) ([]V, error) {
		if n > maxSort {
			return nil, iso.throw("RangeError", "Invalid array length")
		}
		if l, ok := dense(o); ok && len(l) == n {
			return append([]V(nil), l...), nil
		}
		l := make([]V, 0, min(n, 1<<16))
		for i := 0; i < n; i++ {
			if i == skip {
				l = append(l, V{})
				continue
			}
			v, err := ignition.GetIdx(ctx, iso, o, i)
			if err == nil {
				err = iso.poll(ctx, i)
			}
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		return l, nil
	}
	def("toReversed", 0, func(ctx Ctx, o V, n int, _ []V) (V, error) {
		if n > maxSort {
			return V{}, iso.throw("RangeError", "Invalid array length")
		}
		l := make([]V, 0, min(n, 1<<16))
		for i := n - 1; i >= 0; i-- {
			v, err := ignition.GetIdx(ctx, iso, o, i)
			if err == nil {
				err = iso.poll(ctx, i)
			}
			if err != nil {
				return V{}, err
			}
			l = append(l, v)
		}
		return iso.array(l), nil
	})
	iso.method(p, "toSorted", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if err := iso.checkCompare(arg(a, 0)); err != nil {
			return V{}, err
		}
		o, n, err := recv(ctx, this, "toSorted")
		if err != nil {
			return V{}, err
		}
		l, err := copyOf(ctx, o, n, -1)
		if err == nil {
			l, err = iso.sortValues(ctx, l, arg(a, 0))
		}
		return iso.array(l), err
	})
	def("toSpliced", 2, func(ctx Ctx, o V, n int, a []V) (V, error) {
		start, del, items, err := splice(ctx, n, a)
		if err != nil {
			return V{}, err
		}
		if n-del+len(items) > math.MaxUint32 {
			return V{}, iso.throw("RangeError", "Invalid array length")
		}
		var l []V
		for i := 0; i < n; i++ {
			if i == start {
				l = append(l, items...)
				i += del
				if i >= n {
					break
				}
			}
			v, err := ignition.GetIdx(ctx, iso, o, i)
			if err == nil {
				err = iso.poll(ctx, i)
			}
			if err != nil {
				return V{}, err
			}
			l = append(l, v)
		}
		if start >= n {
			l = append(l, items...)
		}
		return iso.array(l), nil
	})
	def("with", 2, func(ctx Ctx, o V, n int, a []V) (V, error) {
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if f < 0 {
			f += float64(n)
		}
		if f < 0 || f >= float64(n) {
			return V{}, iso.throw("RangeError", "Invalid index : %s", value.NumberToString(f))
		}
		l, err := copyOf(ctx, o, n, int(f))
		if err != nil {
			return V{}, err
		}
		l[int(f)] = arg(a, 1)
		return iso.array(l), nil
	})
	iso.method(p, "toLocaleString", 0, func(ctx Ctx, this V, a []V) (V, error) {
		o, n, err := recv(ctx, this, "toLocaleString")
		if err != nil {
			return V{}, err
		}
		return iso.joinWith(ctx, o, n, ",", true, func(v V) (string, error) {
			r, err := iso.invoke(ctx, v, "toLocaleString", arg(a, 0), arg(a, 1))
			if err != nil {
				return "", err
			}
			return ignition.ToStr(ctx, iso, r)
		})
	})
	iso.intr["ArrayToString"] = iso.method(p, "toString", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if this.IsNullish() {
			return V{}, iso.typeError("Array.prototype.toString called on null or undefined")
		}
		o, _ := ignition.ToObj(iso, this)
		j, err := ignition.GetV(ctx, iso, o, "join")
		if err != nil {
			return V{}, err
		}
		if !j.IsCallable() {
			return iso.objectToString(ctx, o, nil)
		}
		return iso.Call(ctx, j, o, nil)
	})

	// Iterators
	iter := func(kind iterKind) nativeFn {
		return func(_ Ctx, this V, _ []V) (V, error) {
			if this.IsNullish() {
				return V{}, iso.typeError("Array.prototype.%s called on null or undefined", kind)
			}
			o, _ := ignition.ToObj(iso, this)
			return iso.newArrayIter(o, kind), nil
		}
	}
	iso.method(p, "entries", 0, iter(iterEntries))
	iso.method(p, "keys", 0, iter(iterKeys))
	v := iso.method(p, "values", 0, iter(iterValues))
	iso.arrayValues = v.Fn()
	p.Define(value.SymIterator.Key, v, value.HiddenFlags)
	ip := iso.shapes.ArrayIterProto
	iso.arrayIterNext = iso.method(ip, "next", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		var it *arrayIter
		if this.Kind() == value.KindObject {
			it, _ = this.Obj().Data.(*arrayIter)
		}
		if it == nil {
			return V{}, iso.incompatible("Array Iterator.prototype.next", this)
		}
		if it.done {
			return ignition.IterResult(iso, V{}, true), nil
		}
		i := it.i // before the length, whose getter may call next too
		var n int
		if o := it.o; o.Kind() == value.KindArray {
			n = o.Arr().Len()
		} else if o.Kind() == value.KindObject && o.Obj().TypedArrayData() != nil {
			var ok bool
			if n, ok = o.Obj().TypedArrayData().Bounds(); !ok {
				return V{}, iso.typeError("Cannot perform Array Iterator.prototype.next on a detached or out-of-bounds ArrayBuffer")
			}
		} else {
			var err error
			if n, err = ignition.LengthOf(ctx, iso, o); err != nil {
				return V{}, err
			}
		}
		if i >= n {
			it.done, it.o = true, V{}
			return ignition.IterResult(iso, V{}, true), nil
		}
		it.i = i + 1
		if it.kind == iterKeys {
			return ignition.IterResult(iso, intv(i), false), nil
		}
		v, err := ignition.GetIdx(ctx, iso, it.o, i)
		if err != nil {
			return V{}, err
		}
		if it.kind == iterEntries {
			v = iso.array([]V{intv(i), v})
		}
		return ignition.IterResult(iso, v, false), nil
	}).Fn()
	iso.tag(ip, "Array Iterator")

	u := iso.newObj(nil)
	for _, k := range []string{"at", "copyWithin", "entries", "fill", "find", "findIndex", "findLast", "findLastIndex", "flat", "flatMap", "includes", "keys", "toReversed", "toSorted", "toSpliced", "values"} {
		u.Define(k, boolv(true), value.DefaultFlags)
	}
	p.Define(value.SymUnscopables.Key, value.FromObject(u), value.Configurable)
}

type iterKind uint8

const (
	iterValues iterKind = iota
	iterKeys
	iterEntries
)

func (k iterKind) String() string { return [...]string{"values", "keys", "entries"}[k] }

type arrayIter struct {
	o    V
	i    int
	kind iterKind
	done bool
}

func (iso *Isolate) newArrayIter(o V, kind iterKind) V {
	it := iso.newObj(iso.shapes.ArrayIterProto)
	it.Data = &arrayIter{o: o, kind: kind}
	return value.FromObject(it)
}

// eachPresent calls f with the elements of o in [from, to) that exist. Large
// sparse arrays are walked by their keys.
func (iso *Isolate) eachPresent(ctx Ctx, o V, from, to int, f func(i int, v V) error) error {
	if to-from > 1<<17 && o.IsObject() && !(o.Kind() == value.KindObject && o.Obj().Exotic) {
		if o.Kind() != value.KindArray || o.Arr().Slow || o.Arr().Extra > len(o.Arr().Elements) {
			var at []int
			seen := map[int]bool{}
			for p := o; p.IsObject(); {
				keys, err := ignition.OwnKeys(ctx, iso, p)
				if err != nil {
					return err
				}
				for _, k := range keys {
					if i, ok := parseIndex(k); ok && i >= from && i < to && !seen[i] {
						seen[i] = true
						at = append(at, i)
					}
				}
				if p, err = ignition.GetProto(ctx, iso, p); err != nil {
					return err
				}
			}
			slices.Sort(at)
			for _, i := range at {
				v, ok, err := iso.elem(ctx, o, i)
				if err != nil {
					return err
				}
				if ok {
					if err := f(i, v); err != nil {
						return err
					}
				}
			}
			return nil
		}
	}
	for i := from; i < to; i++ {
		v, ok, err := iso.elem(ctx, o, i)
		if err != nil {
			return err
		}
		if ok {
			if err := f(i, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseIndex(k string) (int, bool) {
	if i, ok := value.ParseIndex(k); ok {
		return i, true
	}
	if k == "" || k[0] < '1' || k[0] > '9' || len(k) > 16 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
		n = n*10 + int(k[i]-'0')
	}
	return n, true
}

// moveElems moves n elements of o, holes included.
func (iso *Isolate) moveElems(ctx Ctx, o V, from, to, n int) error {
	if n <= 0 {
		return nil
	}
	if l, ok := dense(o); ok && from+n <= len(l) && to+n <= len(l) {
		copy(l[to:to+n], append([]V(nil), l[from:from+n]...))
		return nil
	}
	for j := 0; j < n; j++ {
		i := j
		if from < to {
			i = n - 1 - j
		}
		v, ok, err := iso.elem(ctx, o, from+i)
		if err != nil {
			return err
		}
		if ok {
			err = iso.setElem(ctx, o, to+i, v)
		} else {
			err = iso.deleteElem(ctx, o, to+i)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
