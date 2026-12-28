package v8

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/big"
	"runtime"
	"slices"
	"strings"
	"time"
	"weak"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// bufCharge is a backing store counted against the mock allocator limit.
type bufCharge struct {
	b weak.Pointer[value.JSArrayBuffer]
	n int
}

// SetArrayBufferLimit makes ArrayBuffer backing stores share a byte budget,
// as V8's --mock-arraybuffer-allocator-limit does. Stores of 64 bytes or
// less stay on the heap and are not counted.
func (iso *Isolate) SetArrayBufferLimit(n int) { iso.bufferLimit = n }

func (iso *Isolate) liveBuffers() int {
	live := iso.bufCharges[:0]
	total := 0
	for _, c := range iso.bufCharges {
		b := c.b.Value()
		if b == nil || b.Detached {
			continue
		}
		live = append(live, c)
		total += c.n
	}
	clear(iso.bufCharges[len(live):])
	iso.bufCharges = live
	return total
}

// bufferRoom reports whether n more backing-store bytes fit the budget.
func (iso *Isolate) bufferRoom(n int) bool {
	if iso.bufferLimit <= 0 || n <= 64 {
		return true
	}
	if n > iso.bufferLimit {
		return false
	}
	if iso.liveBuffers()+n <= iso.bufferLimit {
		return true
	}
	runtime.GC()
	return iso.liveBuffers()+n <= iso.bufferLimit
}

func (iso *Isolate) rechargeBuffer(b *value.JSArrayBuffer) {
	if iso.bufferLimit <= 0 {
		return
	}
	for i, c := range iso.bufCharges {
		if c.b.Value() == b {
			if len(b.Data) <= 64 {
				iso.bufCharges[i].n = 0
			} else {
				iso.bufCharges[i].n = len(b.Data)
			}
			return
		}
	}
	iso.chargeBuffer(b)
}

func (iso *Isolate) chargeBuffer(b *value.JSArrayBuffer) {
	if iso.bufferLimit <= 0 || b == nil || len(b.Data) <= 64 {
		return
	}
	iso.bufCharges = append(iso.bufCharges, bufCharge{weak.Make(b), len(b.Data)})
}

const maxBuffer = 1 << 31 // bytes of one ArrayBuffer

var typedKinds = []struct {
	name string
	size int
}{
	{"Uint8Array", 1}, {"Int8Array", 1}, {"Uint16Array", 2}, {"Int16Array", 2}, {"Uint32Array", 4}, {"Int32Array", 4},
	{"Float16Array", 2}, {"Float32Array", 4}, {"Float64Array", 8}, {"Uint8ClampedArray", 1}, {"BigUint64Array", 8}, {"BigInt64Array", 8},
}

func typedSize(kind string) int {
	for _, k := range typedKinds {
		if k.name == kind {
			return k.size
		}
	}
	return 1
}

func (iso *Isolate) newBuffer(data []byte) *value.Object {
	o := iso.newObj(iso.abProto)
	b := &value.JSArrayBuffer{Data: data, MaxByteLength: len(data)}
	o.Data = b
	iso.chargeBuffer(b)
	return o
}

func typedOf(v V) *value.JSTypedArray {
	if v.Kind() == value.KindObject {
		return v.Obj().TypedArrayData()
	}
	return nil
}

func bufferOf(v V, shared bool) *value.JSArrayBuffer {
	if v.Kind() == value.KindObject && v.Obj().ArrayBufferData() != nil && v.Obj().ArrayBufferData().Shared == shared {
		return v.Obj().ArrayBufferData()
	}
	return nil
}

// allocBytes makes n zero bytes with room for limit.
func (iso *Isolate) allocBytes(n, limit int) ([]byte, error) {
	if n > maxBuffer || limit > maxBuffer || !iso.bufferRoom(n) {
		return nil, iso.throw("RangeError", "Array buffer allocation failed")
	}
	if limit > n && limit > 1<<24 {
		limit = n // grown by copying
	}
	return make([]byte, n, max(n, limit)), nil
}

func resizeBytes(b []byte, n int) []byte {
	if n <= cap(b) {
		old := len(b)
		b = b[:n]
		if n > old {
			clear(b[old:])
		}
		return b
	}
	return append(make([]byte, 0, n), b...)[:n]
}

func (iso *Isolate) installTyped() {
	iso.installBuffers()
	iso.installTypedArrays()
	iso.installDataView()
	iso.installAtomics()
}

func (iso *Isolate) installBuffers() {
	for _, shared := range []bool{false, true} {
		p, name := iso.abProto, "ArrayBuffer"
		if shared {
			p, name = iso.sabProto, "SharedArrayBuffer"
		}
		c := iso.ctor(name, 1, p, nil, func(ctx Ctx, nt V, a []V) (V, error) {
			n, err := ignition.ToIndex(ctx, iso, arg(a, 0), "Array buffer allocation failed")
			if err != nil {
				return V{}, err
			}
			b := &value.JSArrayBuffer{Shared: shared, MaxByteLength: n}
			if opts := arg(a, 1); opts.IsObject() {
				m, err := ignition.GetV(ctx, iso, opts, "maxByteLength")
				if err != nil {
					return V{}, err
				}
				if m.Kind() != kindUndef {
					if b.MaxByteLength, err = ignition.ToIndex(ctx, iso, m, "Invalid array buffer max length"); err != nil {
						return V{}, err
					}
					b.Growable = true
				}
			}
			if n > b.MaxByteLength {
				return V{}, iso.throw("RangeError", "Invalid array buffer max length")
			}
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			if b.Data, err = iso.allocBytes(n, b.MaxByteLength); err != nil {
				return V{}, err
			}
			iso.chargeBuffer(b)
			o.Data = b
			return value.FromObject(o), nil
		})
		iso.species(c)
		iso.tag(p, name)
		this := func(m string, v V) (*value.JSArrayBuffer, error) {
			if b := bufferOf(v, shared); b != nil {
				return b, nil
			}
			return nil, iso.incompatible(name+".prototype."+m, v)
		}
		get := func(key string, f func(b *value.JSArrayBuffer) V) {
			iso.getter(p, key, key, func(_ Ctx, t V, _ []V) (V, error) {
				b, err := this(key, t)
				if err != nil {
					return V{}, err
				}
				return f(b), nil
			})
		}
		get("byteLength", func(b *value.JSArrayBuffer) V { return intv(len(b.Data)) })
		get("maxByteLength", func(b *value.JSArrayBuffer) V {
			if b.Detached {
				return value.Smi(0)
			}
			return intv(max(b.MaxByteLength, len(b.Data)))
		})
		resize, flag := "resize", "resizable"
		if shared {
			resize, flag = "grow", "growable"
		}
		get(flag, func(b *value.JSArrayBuffer) V { return boolv(b.Growable) })
		full := name + ".prototype." + resize
		iso.method(p, resize, 1, func(ctx Ctx, t V, a []V) (V, error) {
			b, err := this(resize, t)
			if err != nil {
				return V{}, err
			}
			if !b.Growable {
				return V{}, iso.incompatible(full, t)
			}
			n, err := ignition.ToIndex(ctx, iso, arg(a, 0), full+": Invalid length parameter")
			if err != nil {
				return V{}, err
			}
			if b.Detached {
				return V{}, iso.typeError("Cannot perform %s on a detached ArrayBuffer", full)
			}
			if n > b.MaxByteLength || shared && n < len(b.Data) {
				return V{}, iso.throw("RangeError", "%s: Invalid length parameter", full)
			}
			if b.Resize != nil {
				return V{}, b.Resize(n)
			}
			if n > maxBuffer || n > len(b.Data) && !iso.bufferRoom(n-len(b.Data)) {
				return V{}, iso.throw("RangeError", "Array buffer allocation failed")
			}
			b.Data = resizeBytes(b.Data, n)
			iso.rechargeBuffer(b)
			return V{}, nil
		})
		iso.method(p, "slice", 2, func(ctx Ctx, t V, a []V) (V, error) {
			full := name + ".prototype.slice"
			b, err := this("slice", t)
			if err != nil {
				return V{}, err
			}
			if b.Detached {
				return V{}, iso.typeError("Cannot perform %s on a detached ArrayBuffer", full)
			}
			n := len(b.Data)
			from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
			if err != nil {
				return V{}, err
			}
			to, err := iso.relIndex(ctx, arg(a, 1), n, n)
			if err != nil {
				return V{}, err
			}
			l := max(to-from, 0)
			k, err := iso.speciesCtor(ctx, t)
			if err != nil {
				return V{}, err
			}
			if k.Kind() == kindUndef {
				k = value.FromFunc(c)
			}
			r, err := iso.Construct(ctx, k, []V{intv(l)}, V{})
			if err != nil {
				return V{}, err
			}
			d := bufferOf(r, shared)
			switch {
			case d == nil:
				return V{}, iso.incompatible(full, r)
			case d.Detached:
				return V{}, iso.typeError("Cannot perform %s on a detached ArrayBuffer", full)
			case d == b:
				return V{}, iso.typeError("%s subclass returned this from species constructor", name)
			case len(d.Data) < l:
				return V{}, iso.typeError("Derived %s constructor created a buffer which was too small", name)
			case b.Detached:
				return V{}, iso.typeError("Cannot perform %s on a detached ArrayBuffer", full)
			}
			if from < len(b.Data) {
				copy(d.Data, b.Data[from:min(from+l, len(b.Data))])
			}
			return r, nil
		})
		if shared {
			continue
		}
		iso.method(c.Own(iso.shapes), "isView", 1, func(_ Ctx, _ V, a []V) (V, error) {
			v := arg(a, 0)
			return boolv(v.Kind() == value.KindObject && (v.Obj().TypedArrayData() != nil || v.Obj().DataViewData() != nil)), nil
		})
		get("detached", func(b *value.JSArrayBuffer) V { return boolv(b.Detached) })
		for _, m := range []string{"transfer", "transferToFixedLength"} {
			iso.method(p, m, 0, func(ctx Ctx, t V, a []V) (V, error) {
				b, err := this(m, t)
				if err != nil {
					return V{}, err
				}
				n := len(b.Data)
				if x := arg(a, 0); x.Kind() != kindUndef {
					if n, err = ignition.ToIndex(ctx, iso, x, "Array buffer allocation failed"); err != nil {
						return V{}, err
					}
				}
				if b.Detached {
					return V{}, iso.typeError("Cannot perform ArrayBuffer.prototype.%s on a detached ArrayBuffer", m)
				}
				if b.Immutable {
					return V{}, iso.typeError("Cannot perform ArrayBuffer.prototype.%s on an immutable ArrayBuffer", m)
				}
				if b.Resize != nil {
					return V{}, iso.typeError("Cannot perform ArrayBuffer.prototype.%s on a non-detachable ArrayBuffer", m)
				}
				keep := m == "transfer" && b.Growable
				if keep && n > b.MaxByteLength {
					return V{}, iso.throw("RangeError", "Invalid array buffer length")
				}
				if n > maxBuffer {
					return V{}, iso.throw("RangeError", "Array buffer allocation failed")
				}
				// The source is detached by the transfer, so its bytes are free.
				was := b.Detached
				b.Detached = true
				room := iso.bufferRoom(n)
				b.Detached = was
				if !room {
					return V{}, iso.throw("RangeError", "Array buffer allocation failed")
				}
				o := iso.newBuffer(resizeBytes(b.Data, n))
				if keep {
					o.ArrayBufferData().Growable, o.ArrayBufferData().MaxByteLength = true, b.MaxByteLength
				}
				b.Data, b.Detached = nil, true
				return value.FromObject(o), nil
			})
		}
	}
}

// validTyped checks that v is a typed array in bounds of its buffer.
func (iso *Isolate) validTyped(v V, name string) (*value.JSTypedArray, int, error) {
	ta := typedOf(v)
	if ta == nil {
		return nil, 0, iso.typeError("this is not a typed array.")
	}
	n, ok := ta.Bounds()
	if !ok {
		if ta.Buffer.Detached {
			return nil, 0, iso.typeError("Cannot perform %s on a detached ArrayBuffer", name)
		}
		return nil, 0, iso.typeError("Cannot perform %s on a detached or out-of-bounds ArrayBuffer", name)
	}
	return ta, n, nil
}

func (iso *Isolate) newTyped(kind string, proto *value.Object, n int) (*value.Object, error) {
	size := typedSize(kind)
	if n > maxBuffer/size {
		if n > 1<<32 {
			return nil, iso.throw("RangeError", "Invalid typed array length: %d", n)
		}
		return nil, iso.throw("RangeError", "Array buffer allocation failed")
	}
	if iso.bufferLimit > 0 && n*size > iso.bufferLimit {
		return nil, iso.throw("RangeError", "Invalid typed array length: %d", n)
	}
	if !iso.bufferRoom(n * size) {
		return nil, iso.throw("RangeError", "Array buffer allocation failed")
	}
	o := iso.newObj(proto)
	b := iso.newBuffer(make([]byte, n*size))
	o.Exotic = true
	o.Data = &value.JSTypedArray{Kind: kind, Buffer: b.ArrayBufferData(), BufferObj: b, Length: n, BytesPerElement: size}
	return o, nil
}

// createTyped calls a typed array constructor and checks the result.
func (iso *Isolate) createTyped(ctx Ctx, c V, name string, want int, args ...V) (V, *value.JSTypedArray, error) {
	r, err := iso.Construct(ctx, c, args, V{})
	if err != nil {
		return V{}, nil, err
	}
	ta, n, err := iso.validTyped(r, name)
	if err != nil {
		return V{}, nil, err
	}
	if want >= 0 && ta.Buffer.Immutable {
		return V{}, nil, iso.typeError("Cannot perform %s on an immutable ArrayBuffer", name)
	}
	if n < want {
		return V{}, nil, iso.typeError("Derived TypedArray constructor created an array which was too small")
	}
	return r, ta, nil
}

// speciesTyped implements TypedArraySpeciesCreate.
func (iso *Isolate) speciesTyped(ctx Ctx, o V, name string, want int, args ...V) (V, *value.JSTypedArray, error) {
	ta := typedOf(o)
	c, err := iso.speciesCtor(ctx, o)
	if err != nil {
		return V{}, nil, err
	}
	if c.Kind() == kindUndef {
		c = iso.intr[ta.Kind]
	}
	r, d, err := iso.createTyped(ctx, c, name, want, args...)
	if err == nil && d.IsBig() != ta.IsBig() {
		err = iso.typeError("Content type %s does not match", d.Kind)
	}
	return r, d, err
}

func copyTyped(d *value.JSTypedArray, di int, s *value.JSTypedArray, si, n int) {
	same := d.Kind == s.Kind || d.BytesPerElement == 1 && s.BytesPerElement == 1 && d.Kind != "Uint8ClampedArray"
	if same {
		z := d.BytesPerElement
		copy(d.Buffer.Data[d.ByteOffset+di*z:d.ByteOffset+(di+n)*z], s.Buffer.Data[s.ByteOffset+si*z:s.ByteOffset+(si+n)*z])
		return
	}
	if d.Buffer == s.Buffer {
		b := &value.JSArrayBuffer{Data: slices.Clone(s.Buffer.Data)}
		c := *s
		c.Buffer = b
		s = &c
	}
	for i := 0; i < n; i++ {
		d.SetElement(di+i, s.GetElement(si+i))
	}
}

func (iso *Isolate) installTypedArrays() {
	p := iso.taProto
	base := iso.ctor("TypedArray", 0, p, nil, func(Ctx, V, []V) (V, error) {
		return V{}, iso.typeError("Abstract class TypedArray not directly constructable")
	})
	base.Native = func(Ctx, V, []V) (V, error) {
		return V{}, iso.typeError("Abstract class TypedArray not directly constructable")
	}
	iso.global.Delete("TypedArray")
	iso.species(base)
	baseV := value.FromFunc(base)
	for _, k := range typedKinds {
		kp := iso.newObj(p)
		iso.taProtos[k.name] = kp
		f := iso.ctor(k.name, 3, kp, nil, func(ctx Ctx, nt V, a []V) (V, error) {
			return iso.constructTyped(ctx, k.name, k.size, kp, nt, a)
		})
		c := f.Own(iso.shapes)
		c.Proto = base.Own(iso.shapes)
		iso.intr[k.name] = value.FromFunc(f)
		c.Define("BYTES_PER_ELEMENT", intv(k.size), 0)
		kp.Define("BYTES_PER_ELEMENT", intv(k.size), 0)
	}
	bc := base.Own(iso.shapes)
	iso.method(bc, "of", 0, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsConstructor() {
			return V{}, iso.typeError("%s is not a constructor", ignition.Describe(this))
		}
		r, d, err := iso.createTyped(ctx, this, "%TypedArray%.of", len(a), intv(len(a)))
		if err != nil {
			return V{}, err
		}
		for i, v := range a {
			if err := ignition.SetTyped(ctx, iso, d, i, v); err != nil {
				return V{}, err
			}
		}
		return r, nil
	})
	iso.method(bc, "from", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if !this.IsConstructor() {
			return V{}, iso.typeError("%s is not a constructor", ignition.Describe(this))
		}
		fn := arg(a, 1)
		if fn.Kind() != kindUndef {
			if err := iso.callable(fn); err != nil {
				return V{}, err
			}
		}
		src := arg(a, 0)
		m, err := ignition.IteratorMethod(ctx, iso, src, "%TypedArray%.from")
		if err != nil {
			return V{}, err
		}
		var l []V
		if m.Kind() != kindUndef {
			l, err = iso.listWith(ctx, src, m)
		}
		if err != nil {
			return V{}, err
		}
		n := len(l)
		var o V
		if m.Kind() == kindUndef {
			if o, err = ignition.ToObj(iso, src); err != nil {
				return V{}, err
			}
			if n, err = ignition.LengthOf(ctx, iso, o); err != nil {
				return V{}, err
			}
		}
		r, d, err := iso.createTyped(ctx, this, "%TypedArray%.from", n, intv(n))
		if err != nil {
			return V{}, err
		}
		for i := 0; i < n; i++ {
			var v V
			if m.Kind() != kindUndef {
				v = l[i]
			} else if v, err = ignition.GetIdx(ctx, iso, o, i); err != nil {
				return V{}, err
			}
			if fn.Kind() != kindUndef {
				if v, err = iso.Call(ctx, fn, arg(a, 2), []V{v, intv(i)}); err != nil {
					return V{}, err
				}
			}
			if err := ignition.SetTyped(ctx, iso, d, i, v); err != nil {
				return V{}, err
			}
		}
		return r, nil
	})

	get := func(key string, f func(ta *value.JSTypedArray) V) {
		iso.getter(p, key, key, func(_ Ctx, this V, _ []V) (V, error) {
			ta := typedOf(this)
			if ta == nil {
				return V{}, iso.incompatible("get TypedArray.prototype."+key, this)
			}
			return f(ta), nil
		})
	}
	get("buffer", func(ta *value.JSTypedArray) V { return value.FromObject(ta.BufferObj) })
	get("byteLength", func(ta *value.JSTypedArray) V { return intv(ta.Len() * ta.BytesPerElement) })
	get("byteOffset", func(ta *value.JSTypedArray) V {
		if _, ok := ta.Bounds(); !ok {
			return value.Smi(0)
		}
		return intv(ta.ByteOffset)
	})
	get("length", func(ta *value.JSTypedArray) V { return intv(ta.Len()) })
	if _, a := p.Peek("length"); a != nil {
		a.Get.Fn().Quick = func(this V, _ []V) (V, bool) {
			if ta := typedOf(this); ta != nil {
				return intv(ta.Len()), true
			}
			return V{}, false
		}
	}
	iso.getter(p, value.SymToStringTag.Key, "[Symbol.toStringTag]", func(_ Ctx, this V, _ []V) (V, error) {
		if ta := typedOf(this); ta != nil {
			return str(ta.Kind), nil
		}
		return V{}, nil
	})
	def := func(name string, n int, f func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error)) V {
		full := "%TypedArray%.prototype." + name
		return iso.method(p, name, n, func(ctx Ctx, this V, a []V) (V, error) {
			ta, l, err := iso.validTyped(this, full)
			if err != nil {
				return V{}, err
			}
			return f(ctx, this, ta, l, a)
		})
	}
	names, readers, lens := iso.readers()
	for _, name := range names {
		f := readers[name]
		def(name, lens[name], func(ctx Ctx, this V, _ *value.JSTypedArray, n int, a []V) (V, error) {
			prev := iso.typedReaders
			iso.typedReaders = true
			defer func() { iso.typedReaders = prev }()
			return f(ctx, this, n, a)
		})
	}
	for _, k := range []iterKind{iterValues, iterKeys, iterEntries} {
		f := def(k.String(), 0, func(_ Ctx, this V, _ *value.JSTypedArray, _ int, _ []V) (V, error) {
			return iso.newArrayIter(this, k), nil
		})
		if k == iterValues {
			p.Define(value.SymIterator.Key, f, value.HiddenFlags)
		}
	}
	mutable := func(ta *value.JSTypedArray, name string) error {
		if ta.Buffer.Immutable {
			return iso.typeError("Cannot perform %%TypedArray%%.prototype.%s on an immutable ArrayBuffer", name)
		}
		return nil
	}
	convert := func(ctx Ctx, ta *value.JSTypedArray, v V) (V, error) {
		if ta.IsBig() {
			b, err := ignition.ToBig(ctx, iso, v)
			return value.FromBigInt(b), err
		}
		f, err := ignition.ToNumber(ctx, iso, v)
		return num(f), err
	}
	def("copyWithin", 2, func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		if err := mutable(ta, "copyWithin"); err != nil {
			return V{}, err
		}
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
		c := min(end-from, n-to)
		if c <= 0 {
			return this, nil
		}
		_, m, err := iso.validTyped(this, "%TypedArray%.prototype.copyWithin")
		if err != nil {
			return V{}, err
		}
		if c = min(c, m-from, m-to); c > 0 {
			copyTyped(ta, to, ta, from, c)
		}
		return this, nil
	})
	def("fill", 1, func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		if err := mutable(ta, "fill"); err != nil {
			return V{}, err
		}
		v, err := convert(ctx, ta, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		from, err := iso.relIndex(ctx, arg(a, 1), n, 0)
		if err != nil {
			return V{}, err
		}
		to, err := iso.relIndex(ctx, arg(a, 2), n, n)
		if err != nil {
			return V{}, err
		}
		_, m, err := iso.validTyped(this, "%TypedArray%.prototype.fill")
		if err != nil {
			return V{}, err
		}
		for to = min(to, m); from < to; from++ {
			ta.SetElement(from, v)
		}
		return this, nil
	})
	def("filter", 1, func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		if err := iso.callable(arg(a, 0)); err != nil {
			return V{}, err
		}
		var l []V
		for i := 0; i < n; i++ {
			v := ta.GetElement(i)
			r, err := iso.Call(ctx, a[0], arg(a, 1), []V{v, intv(i), this})
			if err != nil {
				return V{}, err
			}
			if r.Truthy() {
				l = append(l, v)
			}
		}
		r, d, err := iso.speciesTyped(ctx, this, "%TypedArray%.prototype.filter", len(l), intv(len(l)))
		if err != nil {
			return V{}, err
		}
		for i, v := range l {
			if err := ignition.SetTyped(ctx, iso, d, i, v); err != nil {
				return V{}, err
			}
		}
		return r, nil
	})
	def("map", 1, func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		if err := iso.callable(arg(a, 0)); err != nil {
			return V{}, err
		}
		r, d, err := iso.speciesTyped(ctx, this, "%TypedArray%.prototype.map", n, intv(n))
		if err != nil {
			return V{}, err
		}
		for i := 0; i < n; i++ {
			v, err := iso.Call(ctx, a[0], arg(a, 1), []V{ta.GetElement(i), intv(i), this})
			if err != nil {
				return V{}, err
			}
			if d.Buffer.Detached {
				return V{}, iso.typeError("Cannot perform %%TypedArray%%.prototype.map on a detached ArrayBuffer")
			}
			if d.Buffer == ta.Buffer {
				if l, ok := d.Bounds(); !ok || l < n {
					return V{}, iso.typeError("Cannot perform %%TypedArray%%.prototype.map on a detached ArrayBuffer")
				}
			}
			if err := ignition.SetTyped(ctx, iso, d, i, v); err != nil {
				return V{}, err
			}
		}
		return r, nil
	})
	def("reverse", 0, func(_ Ctx, this V, ta *value.JSTypedArray, n int, _ []V) (V, error) {
		if err := mutable(ta, "reverse"); err != nil {
			return V{}, err
		}
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			x, y := ta.GetElement(i), ta.GetElement(j)
			ta.SetElement(i, y)
			ta.SetElement(j, x)
		}
		return this, nil
	})
	iso.method(p, "set", 1, func(ctx Ctx, this V, a []V) (V, error) {
		ta := typedOf(this)
		if ta == nil {
			return V{}, iso.typeError("this is not a typed array.")
		}
		f, err := ignition.ToInt(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		if f < 0 {
			return V{}, iso.throw("RangeError", "offset is out of bounds")
		}
		_, n, err := iso.validTyped(this, "%TypedArray%.prototype.set")
		if err != nil {
			return V{}, err
		}
		if err := mutable(ta, "set"); err != nil {
			return V{}, err
		}
		if s := typedOf(arg(a, 0)); s != nil {
			_, m, err := iso.validTyped(a[0], "%TypedArray%.prototype.set")
			if err != nil {
				return V{}, err
			}
			if s.IsBig() != ta.IsBig() {
				return V{}, iso.typeError("Cannot mix BigInt and other types, use explicit conversions")
			}
			if float64(m)+f > float64(n) {
				return V{}, iso.throw("RangeError", "offset is out of bounds")
			}
			copyTyped(ta, int(f), s, 0, m)
			return V{}, nil
		}
		o, err := ignition.ToObj(iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		m, err := ignition.LengthOf(ctx, iso, o)
		if err != nil {
			return V{}, err
		}
		if float64(m)+f > float64(n) {
			return V{}, iso.throw("RangeError", "offset is out of bounds")
		}
		for i := 0; i < m; i++ {
			v, err := ignition.GetIdx(ctx, iso, o, i)
			if err != nil {
				return V{}, err
			}
			if err := ignition.SetTyped(ctx, iso, ta, int(f)+i, v); err != nil {
				return V{}, err
			}
		}
		return V{}, nil
	})
	def("slice", 2, func(ctx Ctx, this V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		const full = "%TypedArray%.prototype.slice"
		from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		to, err := iso.relIndex(ctx, arg(a, 1), n, n)
		if err != nil {
			return V{}, err
		}
		c := max(to-from, 0)
		r, d, err := iso.speciesTyped(ctx, this, full, c, intv(c))
		if err != nil || c == 0 {
			return r, err
		}
		_, m, err := iso.validTyped(this, full)
		if err != nil {
			return V{}, err
		}
		c = min(c, m-from, d.Len())
		if c <= 0 {
			return r, nil
		}
		if d.Kind == ta.Kind && d.Buffer == ta.Buffer {
			// Byte by byte, as the specification has it.
			z := ta.BytesPerElement
			b := ta.Buffer.Data
			for i := 0; i < c*z; i++ {
				b[d.ByteOffset+i] = b[ta.ByteOffset+from*z+i]
			}
			return r, nil
		}
		copyTyped(d, 0, ta, from, c)
		return r, nil
	})
	compare := func(ta *value.JSTypedArray) func(a, b V) float64 {
		if ta.IsBig() {
			return func(a, b V) float64 { return float64(a.Big().Cmp(b.Big())) }
		}
		return func(a, b V) float64 {
			x, y := a.ToNumber(), b.ToNumber()
			switch {
			case x != x:
				if y != y {
					return 0
				}
				return 1
			case y != y || x < y:
				return -1
			case x > y:
				return 1
			case x == 0 && y == 0 && math.Signbit(x) != math.Signbit(y):
				if math.Signbit(x) {
					return -1
				}
				return 1
			}
			return 0
		}
	}
	sorted := func(ctx Ctx, ta *value.JSTypedArray, n int, fn V) ([]V, error) {
		l := make([]V, n)
		for i := range l {
			l[i] = ta.GetElement(i)
		}
		if fn.Kind() == kindUndef {
			c := compare(ta)
			slices.SortStableFunc(l, func(a, b V) int { return int(c(a, b)) })
			return l, nil
		}
		return l, sortList(l, func(a, b V) (float64, error) {
			r, err := iso.Call(ctx, fn, V{}, []V{a, b})
			if err != nil {
				return 0, err
			}
			f, err := ignition.ToNumber(ctx, iso, r)
			if f != f {
				f = 0
			}
			return f, err
		})
	}
	iso.method(p, "sort", 1, func(ctx Ctx, this V, a []V) (V, error) {
		fn := arg(a, 0)
		if err := iso.checkCompare(fn); err != nil {
			return V{}, err
		}
		ta, n, err := iso.validTyped(this, "%TypedArray%.prototype.sort")
		if err != nil {
			return V{}, err
		}
		if err := mutable(ta, "sort"); err != nil {
			return V{}, err
		}
		l, err := sorted(ctx, ta, n, fn)
		for i, v := range l {
			ta.SetElement(i, v)
		}
		return this, err
	})
	iso.method(p, "toSorted", 1, func(ctx Ctx, this V, a []V) (V, error) {
		fn := arg(a, 0)
		if err := iso.checkCompare(fn); err != nil {
			return V{}, err
		}
		ta, n, err := iso.validTyped(this, "%TypedArray%.prototype.toSorted")
		if err != nil {
			return V{}, err
		}
		o, err := iso.newTyped(ta.Kind, iso.taProtos[ta.Kind], n)
		if err != nil {
			return V{}, err
		}
		l, err := sorted(ctx, ta, n, fn)
		for i, v := range l {
			o.TypedArrayData().SetElement(i, v)
		}
		return value.FromObject(o), err
	})
	def("toReversed", 0, func(_ Ctx, _ V, ta *value.JSTypedArray, n int, _ []V) (V, error) {
		o, err := iso.newTyped(ta.Kind, iso.taProtos[ta.Kind], n)
		if err != nil {
			return V{}, err
		}
		for i := 0; i < n; i++ {
			o.TypedArrayData().SetElement(i, ta.GetElement(n-1-i))
		}
		return value.FromObject(o), nil
	})
	def("with", 2, func(ctx Ctx, _ V, ta *value.JSTypedArray, n int, a []V) (V, error) {
		i, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if i < 0 {
			i += float64(n)
		}
		v, err := convert(ctx, ta, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		if i < 0 || i >= float64(ta.Len()) {
			return V{}, iso.throw("RangeError", "Invalid typed array index")
		}
		o, err := iso.newTyped(ta.Kind, iso.taProtos[ta.Kind], n)
		if err != nil {
			return V{}, err
		}
		m := min(n, ta.Len())
		copyTyped(o.TypedArrayData(), 0, ta, 0, m)
		if m < n { // the array shrank meanwhile: the rest reads as undefined
			rest, err := convert(ctx, ta, V{})
			if err != nil {
				return V{}, err
			}
			for j := m; j < n; j++ {
				o.TypedArrayData().SetElement(j, rest)
			}
		}
		o.TypedArrayData().SetElement(int(i), v)
		return value.FromObject(o), nil
	})
	iso.method(p, "subarray", 2, func(ctx Ctx, this V, a []V) (V, error) {
		ta := typedOf(this)
		if ta == nil {
			return V{}, iso.incompatible("%TypedArray%.prototype.subarray", this)
		}
		n := ta.Len()
		from, err := iso.relIndex(ctx, arg(a, 0), n, 0)
		if err != nil {
			return V{}, err
		}
		args := []V{value.FromObject(ta.BufferObj), intv(ta.ByteOffset + from*ta.BytesPerElement)}
		if arg(a, 1).Kind() != kindUndef || !ta.Track {
			to, err := iso.relIndex(ctx, arg(a, 1), n, n)
			if err != nil {
				return V{}, err
			}
			args = append(args, intv(max(to-from, 0)))
		}
		r, _, err := iso.speciesTyped(ctx, this, "%TypedArray%.prototype.subarray", -1, args...)
		return r, err
	})
	def("toLocaleString", 0, func(ctx Ctx, this V, _ *value.JSTypedArray, n int, a []V) (V, error) {
		return iso.join(ctx, this, n, ",", func(v V) (string, error) {
			r, err := iso.invoke(ctx, v, "toLocaleString", arg(a, 0), arg(a, 1))
			if err != nil {
				return "", err
			}
			return ignition.ToStr(ctx, iso, r)
		})
	})
	p.Define("toString", iso.intr["ArrayToString"], value.HiddenFlags)
	iso.intr["TypedArray"] = baseV
	iso.installBase64()
}

func (iso *Isolate) constructTyped(ctx Ctx, kind string, size int, def *value.Object, nt V, a []V) (V, error) {
	x := arg(a, 0)
	if !x.IsObject() {
		f, err := ignition.ToInt(ctx, iso, x)
		if err != nil {
			return V{}, err
		}
		if f < 0 || f > maxLen {
			return V{}, iso.throw("RangeError", "Invalid typed array length: %s", ignition.Describe2(x))
		}
		proto, err := ignition.ProtoFromCtor(ctx, iso, nt, def)
		if err != nil {
			return V{}, err
		}
		o, err := iso.newTyped(kind, proto, int(f))
		return value.FromObject(o), err
	}
	proto, err := ignition.ProtoFromCtor(ctx, iso, nt, def)
	if err != nil {
		return V{}, err
	}
	if x.Kind() == value.KindObject && x.Obj().ArrayBufferData() != nil {
		b := x.Obj().ArrayBufferData()
		off, err := ignition.ToIndex(ctx, iso, arg(a, 1), "Start offset is too large:")
		if err != nil {
			return V{}, err
		}
		if off%size != 0 {
			return V{}, iso.throw("RangeError", "start offset of %s should be a multiple of %d", kind, size)
		}
		n, track := 0, arg(a, 2).Kind() == kindUndef
		if !track {
			if n, err = ignition.ToIndex(ctx, iso, a[2], "Invalid typed array length: "+ignition.Describe2(a[2])); err != nil {
				return V{}, err
			}
		}
		if b.Detached {
			return V{}, iso.typeError("Cannot perform Construct on a detached ArrayBuffer")
		}
		l := len(b.Data)
		if track {
			if !b.Growable && l%size != 0 {
				return V{}, iso.throw("RangeError", "byte length of %s should be a multiple of %d", kind, size)
			}
			if off > l {
				return V{}, iso.throw("RangeError", "Start offset %d is outside the bounds of the buffer", off)
			}
			n = (l - off) / size
		} else if n > (l-off)/size || off > l {
			return V{}, iso.throw("RangeError", "Invalid typed array length: %d", n)
		}
		o := iso.newObj(proto)
		o.Exotic = true
		o.Data = &value.JSTypedArray{Kind: kind, Buffer: b, BufferObj: x.Obj(), ByteOffset: off, Length: n, BytesPerElement: size, Track: track && b.Growable}
		return value.FromObject(o), nil
	}
	if s := typedOf(x); s != nil {
		n, ok := s.Bounds()
		if !ok {
			return V{}, iso.typeError("Cannot perform Construct on a detached ArrayBuffer")
		}
		o, err := iso.newTyped(kind, proto, n)
		if err != nil {
			return V{}, err
		}
		if s.IsBig() != o.TypedArrayData().IsBig() {
			return V{}, iso.typeError("Cannot mix BigInt and other types, use explicit conversions")
		}
		copyTyped(o.TypedArrayData(), 0, s, 0, n)
		return value.FromObject(o), nil
	}
	m, err := ignition.IteratorMethod(ctx, iso, x, "TypedArray's constructor")
	if err != nil {
		return V{}, err
	}
	var l []V
	n := 0
	if m.Kind() != kindUndef {
		if l, err = iso.listWith(ctx, x, m); err != nil {
			return V{}, err
		}
		n = len(l)
	} else if n, err = ignition.LengthOf(ctx, iso, x); err != nil {
		return V{}, err
	}
	o, err := iso.newTyped(kind, proto, n)
	if err != nil {
		return V{}, err
	}
	for i := 0; i < n; i++ {
		var v V
		if m.Kind() != kindUndef {
			v = l[i]
		} else if v, err = ignition.GetIdx(ctx, iso, x, i); err != nil {
			return V{}, err
		}
		if err := ignition.SetTyped(ctx, iso, o.TypedArrayData(), i, v); err != nil {
			return V{}, err
		}
	}
	return value.FromObject(o), nil
}

const (
	b64Std = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	b64URL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

// fromBase64 decodes s into at most limit bytes and returns how many code
// units were read. What was decoded before an error is returned with it.
func (iso *Isolate) fromBase64(s, alphabet, last string, limit int) (read int, out []byte, err error) {
	bad := func(msg string) error { return iso.throw("SyntaxError", "%s", msg) }
	const badChar = "Found a character that cannot be part of a valid base64 string."
	u := value.UTF16(s)
	if limit == 0 {
		return 0, nil, nil
	}
	i := 0
	var chunk [4]byte
	k := 0
	spaceByte := func(c uint16) bool {
		return c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
	}
	space := func() {
		for i < len(u) && spaceByte(u[i]) {
			i++
		}
	}
	set := b64Std
	if alphabet == "base64url" {
		set = b64URL
	}
	valid := func(c uint16) bool {
		return c < 128 && strings.IndexByte(set, byte(c)) >= 0
	}
	finish := func(strict bool) error {
		n := uint32(chunk[0])<<18 | uint32(chunk[1])<<12
		if k == 3 {
			n |= uint32(chunk[2]) << 6
			if strict && n&0xff != 0 {
				return bad("The base64 input terminates with non-zero padding bits.")
			}
			out = append(out, byte(n>>16), byte(n>>8))
			return nil
		}
		if strict && n&0xffff != 0 {
			return bad("The base64 input terminates with non-zero padding bits.")
		}
		out = append(out, byte(n>>16))
		return nil
	}
	// full is the result when the output buffer has no room for another byte.
	// Trailing whitespace at the end of the string counts as read. Whitespace
	// followed by more input stops at the last written chunk. A character
	// immediately after that chunk that isn't base64, or that is alone, is a
	// syntax error.
	full := func() (int, []byte, error) {
		if i == len(u) {
			return len(u), out, nil
		}
		if valid(u[i]) && i+1 < len(u) {
			return read, out, nil
		}
		if !spaceByte(u[i]) {
			return read, out, bad(badChar)
		}
		j := i
		for j < len(u) && spaceByte(u[j]) {
			j++
		}
		if j == len(u) {
			return len(u), out, nil
		}
		return read, out, nil
	}
	for {
		space()
		if i >= len(u) {
			if k > 0 {
				if last == "stop-before-partial" {
					return read, out, nil
				}
				if last == "strict" || k == 1 {
					return read, out, bad("The base64 input terminates with a single character, excluding padding (=).")
				}
				if err := finish(false); err != nil {
					return read, out, err
				}
			}
			return len(u), out, nil
		}
		c := u[i]
		i++
		if c == '=' {
			if k < 2 {
				return read, out, bad(badChar)
			}
			space()
			if k == 2 {
				if i >= len(u) {
					if last == "stop-before-partial" {
						return read, out, nil
					}
					return read, out, bad("The base64 input terminates with a single character, excluding padding (=).")
				}
				if u[i] == '=' {
					i++
					space()
				} else {
					return read, out, bad(badChar)
				}
			}
			if i < len(u) {
				return read, out, bad(badChar)
			}
			if err := finish(last == "strict"); err != nil {
				return read, out, err
			}
			if len(out) >= limit {
				return full()
			}
			return len(u), out, nil
		}
		if !valid(c) {
			return read, out, bad(badChar)
		}
		d := strings.IndexByte(set, byte(c))
		rem := limit - len(out)
		if rem == 1 && k == 2 || rem == 2 && k == 3 {
			return read, out, nil
		}
		chunk[k] = byte(d)
		if k++; k == 4 {
			n := uint32(chunk[0])<<18 | uint32(chunk[1])<<12 | uint32(chunk[2])<<6 | uint32(chunk[3])
			out = append(out, byte(n>>16), byte(n>>8), byte(n))
			k, read = 0, i
			if len(out) == limit {
				return full()
			}
		}
	}
}

func (iso *Isolate) installBase64() {
	p := iso.taProtos["Uint8Array"]
	c := iso.intr["Uint8Array"].Fn().Own(iso.shapes)
	option := func(ctx Ctx, o V, key string, vals ...string) (string, error) {
		if o.Kind() == kindUndef {
			return vals[0], nil
		}
		v, err := ignition.GetV(ctx, iso, o, key)
		if err != nil || v.Kind() == kindUndef {
			return vals[0], err
		}
		if v.Kind() == value.KindString && slices.Contains(vals, v.Str()) {
			return v.Str(), nil
		}
		return "", iso.typeError("Invalid option : %s", key)
	}
	opts := func(v V) error {
		if v.Kind() != kindUndef && !v.IsObject() {
			return iso.typeError("Options argument must be an object")
		}
		return nil
	}
	strArg := func(name string, v V) error {
		if v.Kind() != value.KindString {
			return iso.typeError("Input must be a string")
		}
		return nil
	}
	decode := func(ctx Ctx, a []V, name string, limit int) (int, []byte, error, error) {
		if err := strArg(name, arg(a, 0)); err != nil {
			return 0, nil, nil, err
		}
		o := arg(a, 1)
		if err := opts(o); err != nil {
			return 0, nil, nil, err
		}
		al, err := option(ctx, o, "alphabet", "base64", "base64url")
		if err != nil {
			return 0, nil, nil, err
		}
		last, err := option(ctx, o, "lastChunkHandling", "loose", "strict", "stop-before-partial")
		if err != nil {
			return 0, nil, nil, err
		}
		n, b, bad := iso.fromBase64(a[0].Str(), al, last, limit)
		return n, b, bad, nil
	}
	unhex := func(s string, limit int) (int, []byte, error) {
		if str(s).StrLen()%2 != 0 {
			return 0, nil, iso.throw("SyntaxError", "Input string must contain hex characters in even length")
		}
		var out []byte
		for i := 0; i+1 < len(s) && len(out) < limit; i += 2 {
			var b [1]byte
			if _, err := hex.Decode(b[:], []byte(s[i:i+2])); err != nil {
				return i, out, iso.throw("SyntaxError", "Input string must contain hex characters in even length")
			}
			out = append(out, b[0])
		}
		return 2 * len(out), out, nil
	}
	fresh := func(b []byte) V {
		o, _ := iso.newTyped("Uint8Array", p, 0)
		bo := iso.newBuffer(b)
		o.TypedArrayData().Buffer, o.TypedArrayData().BufferObj, o.TypedArrayData().Length = bo.ArrayBufferData(), bo, len(b)
		return value.FromObject(o)
	}
	this := func(name string, v V) (*value.JSTypedArray, error) {
		if ta := typedOf(v); ta != nil && ta.Kind == "Uint8Array" {
			return ta, nil
		}
		return nil, iso.incompatible("Uint8Array.prototype."+name, v)
	}
	data := func(name string, v V) ([]byte, error) {
		ta, n, err := iso.validTyped(v, "Uint8Array.prototype."+name)
		if err != nil {
			return nil, err
		}
		return ta.Buffer.Data[ta.ByteOffset : ta.ByteOffset+n], nil
	}
	iso.method(c, "fromBase64", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		_, b, bad, err := decode(ctx, a, "Uint8Array.fromBase64", math.MaxInt)
		if err == nil {
			err = bad
		}
		if err != nil {
			return V{}, err
		}
		return fresh(b), nil
	})
	iso.method(c, "fromHex", 1, func(_ Ctx, _ V, a []V) (V, error) {
		if err := strArg("Uint8Array.fromHex", arg(a, 0)); err != nil {
			return V{}, err
		}
		_, b, err := unhex(a[0].Str(), math.MaxInt)
		if err != nil {
			return V{}, err
		}
		return fresh(b), nil
	})
	result := func(read, written int) V {
		o := iso.newObj(iso.objProto)
		o.Set("read", intv(read))
		o.Set("written", intv(written))
		return value.FromObject(o)
	}
	writable := func(name string, t V) ([]byte, error) {
		b, err := data(name, t)
		if err == nil && typedOf(t).Buffer.Immutable {
			err = iso.typeError("Cannot perform Uint8Array.prototype.%s on an immutable ArrayBuffer", name)
		}
		return b, err
	}
	iso.method(p, "setFromBase64", 1, func(ctx Ctx, t V, a []V) (V, error) {
		ta, err := this("setFromBase64", t)
		if err != nil {
			return V{}, err
		}
		n, b, bad, err := decode(ctx, a, "Uint8Array.prototype.setFromBase64", ta.Len())
		if err != nil {
			return V{}, err
		}
		dst, err := writable("setFromBase64", t)
		if err != nil {
			return V{}, err
		}
		copy(dst, b)
		return result(n, len(b)), bad
	})
	iso.method(p, "setFromHex", 1, func(_ Ctx, t V, a []V) (V, error) {
		if _, err := this("setFromHex", t); err != nil {
			return V{}, err
		}
		if err := strArg("Uint8Array.prototype.setFromHex", arg(a, 0)); err != nil {
			return V{}, err
		}
		dst, err := writable("setFromHex", t)
		if err != nil {
			return V{}, err
		}
		n, b, err := unhex(a[0].Str(), len(dst))
		copy(dst, b)
		return result(n, len(b)), err
	})
	iso.method(p, "toBase64", 0, func(ctx Ctx, t V, a []V) (V, error) {
		if _, err := this("toBase64", t); err != nil {
			return V{}, err
		}
		o := arg(a, 0)
		if err := opts(o); err != nil {
			return V{}, err
		}
		al, err := option(ctx, o, "alphabet", "base64", "base64url")
		if err != nil {
			return V{}, err
		}
		omit := false
		if o.Kind() != kindUndef {
			v, err := ignition.GetV(ctx, iso, o, "omitPadding")
			if err != nil {
				return V{}, err
			}
			omit = v.Truthy()
		}
		b, err := data("toBase64", t)
		if err != nil {
			return V{}, err
		}
		set := b64Std
		if al == "base64url" {
			set = b64URL
		}
		out := make([]byte, 0, (len(b)+2)/3*4)
		for ; len(b) >= 3; b = b[3:] {
			n := uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
			out = append(out, set[n>>18], set[n>>12&63], set[n>>6&63], set[n&63])
		}
		pad := "="
		switch len(b) {
		case 1:
			out = append(out, set[b[0]>>2], set[b[0]&3<<4])
			pad = "=="
		case 2:
			out = append(out, set[b[0]>>2], set[b[0]&3<<4|b[1]>>4], set[b[1]&15<<2])
		default:
			pad = ""
		}
		if !omit {
			out = append(out, pad...)
		}
		return str(string(out)), nil
	})
	iso.method(p, "toHex", 0, func(_ Ctx, t V, _ []V) (V, error) {
		if _, err := this("toHex", t); err != nil {
			return V{}, err
		}
		b, err := data("toHex", t)
		return str(hex.EncodeToString(b)), err
	})
}

// listWith returns the values of src, whose iterator method m is known.
func (iso *Isolate) listWith(ctx Ctx, src, m V) ([]V, error) {
	if src.Kind() == value.KindArray && iso.PlainArrayIteration(src.Arr()) {
		return ignition.List(ctx, iso, src)
	}
	it, err := iso.Call(ctx, m, src, nil)
	if err != nil {
		return nil, err
	}
	if !it.IsObject() {
		return nil, iso.typeError("Result of the Symbol.iterator method is not an object")
	}
	next, err := ignition.GetV(ctx, iso, it, "next")
	if err != nil {
		return nil, err
	}
	var l []V
	err = ignition.IterateFrom(ctx, iso, it, next, func(x V) error { l = append(l, x); return nil })
	return l, err
}

func (iso *Isolate) installDataView() {
	p := iso.dvProto
	iso.ctor("DataView", 1, p, nil, func(ctx Ctx, nt V, a []V) (V, error) {
		x := arg(a, 0)
		if x.Kind() != value.KindObject || x.Obj().ArrayBufferData() == nil {
			return V{}, iso.typeError("First argument to DataView constructor must be an ArrayBuffer")
		}
		b := x.Obj().ArrayBufferData()
		badOff := "Start offset " + ignition.Describe2(arg(a, 1)) + " is outside the bounds of the buffer"
		off, err := ignition.ToIndex(ctx, iso, arg(a, 1), badOff)
		if err != nil {
			return V{}, err
		}
		if b.Detached {
			return V{}, iso.typeError("Cannot perform DataView on a detached ArrayBuffer")
		}
		if off > len(b.Data) {
			return V{}, iso.throw("RangeError", "%s", badOff)
		}
		size := len(b.Data)
		n, track := size-off, arg(a, 2).Kind() == kindUndef
		if !track {
			f, err := ignition.ToNumber(ctx, iso, a[2])
			if err != nil {
				return V{}, err
			}
			a[2] = value.FromNumber(f)
		}
		badLen := "Invalid DataView length " + ignition.Describe2(arg(a, 2))
		if !track {
			if n, err = ignition.ToIndex(ctx, iso, a[2], badLen); err != nil {
				return V{}, err
			}
			if off+n > size {
				return V{}, iso.throw("RangeError", "%s", badLen)
			}
		}
		o, err := iso.newFrom(ctx, nt, p)
		if err != nil {
			return V{}, err
		}
		if b.Detached {
			return V{}, iso.typeError("Cannot perform DataView on a detached ArrayBuffer")
		}
		if off > len(b.Data) {
			return V{}, iso.throw("RangeError", "%s", badOff)
		}
		if !track && off+n > len(b.Data) {
			return V{}, iso.throw("RangeError", "%s", badLen)
		}
		o.Data = &value.JSDataView{Buffer: b, BufferObj: x.Obj(), ByteOffset: off, ByteLength: n, Track: track && b.Growable}
		return value.FromObject(o), nil
	})
	iso.tag(p, "DataView")
	this := func(name string, v V) (*value.JSDataView, error) {
		if v.Kind() == value.KindObject && v.Obj().DataViewData() != nil {
			return v.Obj().DataViewData(), nil
		}
		return nil, iso.incompatible("DataView.prototype."+name, v)
	}
	bounds := func(name string, d *value.JSDataView) (int, error) {
		n, ok := d.Bounds()
		if d.Buffer.Detached {
			return 0, iso.typeError("Cannot perform DataView.prototype.%s on a detached ArrayBuffer", name)
		}
		if !ok {
			return 0, iso.typeError("Invalid DataView accessor %s: out-of-bounds", name)
		}
		return n, nil
	}
	iso.getter(p, "buffer", "buffer", func(_ Ctx, t V, _ []V) (V, error) {
		d, err := this("buffer", t)
		if err != nil {
			return V{}, err
		}
		return value.FromObject(d.BufferObj), nil
	})
	iso.getter(p, "byteLength", "byteLength", func(_ Ctx, t V, _ []V) (V, error) {
		d, err := this("byte_length", t)
		if err != nil {
			return V{}, err
		}
		n, err := bounds("byteLength", d)
		return intv(n), err
	})
	iso.getter(p, "byteOffset", "byteOffset", func(_ Ctx, t V, _ []V) (V, error) {
		d, err := this("byte_offset", t)
		if err != nil {
			return V{}, err
		}
		_, err = bounds("byteOffset", d)
		return intv(d.ByteOffset), err
	})
	const outside = "Offset is outside the bounds of the DataView"
	for _, k := range typedKinds {
		if k.name == "Uint8ClampedArray" {
			continue
		}
		short := strings.TrimSuffix(k.name, "Array")
		run := func(ctx Ctx, t V, a []V, set bool, name string) (V, error) {
			d, err := this(name, t)
			if err != nil {
				return V{}, err
			}
			if set && d.Buffer.Immutable {
				return V{}, iso.typeError("Cannot perform DataView.prototype.%s on an immutable ArrayBuffer", name)
			}
			i, err := ignition.ToIndex(ctx, iso, arg(a, 0), outside)
			if err != nil {
				return V{}, err
			}
			cell := value.JSTypedArray{Kind: k.name, Buffer: &value.JSArrayBuffer{Data: make([]byte, k.size)}, Length: 1, BytesPerElement: k.size}
			little := arg(a, 1).Truthy()
			if set {
				little = arg(a, 2).Truthy()
				if err := ignition.SetTyped(ctx, iso, &cell, 0, arg(a, 1)); err != nil {
					return V{}, err
				}
			}
			n, err := bounds(name, d)
			if err != nil {
				return V{}, err
			}
			if i+k.size > n {
				return V{}, iso.throw("RangeError", outside)
			}
			b := d.Buffer.Data[d.ByteOffset+i : d.ByteOffset+i+k.size]
			tmp := cell.Buffer.Data
			if set {
				if !little {
					slices.Reverse(tmp)
				}
				copy(b, tmp)
				return V{}, nil
			}
			copy(tmp, b)
			if !little {
				slices.Reverse(tmp)
			}
			return cell.GetElement(0), nil
		}
		iso.method(p, "get"+short, 1, func(ctx Ctx, t V, a []V) (V, error) { return run(ctx, t, a, false, "get"+short) })
		iso.method(p, "set"+short, 2, func(ctx Ctx, t V, a []V) (V, error) { return run(ctx, t, a, true, "set"+short) })
	}
}

// waiter is a pending Atomics.waitAsync.
type waiter struct {
	id      uint64
	buf     *value.JSArrayBuffer
	at      int
	until   time.Time // zero: no timeout
	resolve func(Ctx, V)
}

// expireWaiters settles the waits whose time is up.
func (iso *Isolate) expireWaiters(ctx Ctx) {
	iso.settleShared(ctx)
	left := iso.waiters[:0]
	for _, w := range iso.waiters {
		if !w.until.IsZero() && !time.Now().Before(w.until) {
			dropAsync(w)
			w.resolve(ctx, str("timed-out"))
		} else {
			left = append(left, w)
		}
	}
	clear(iso.waiters[len(left):])
	iso.waiters = left
}

func (iso *Isolate) installAtomics() {
	o := iso.newObj(iso.objProto)
	iso.global.Define("Atomics", value.FromObject(o), value.HiddenFlags)
	iso.tag(o, "Atomics")
	// check validates the array and index of an atomic operation.
	check := func(ctx Ctx, a []V, wait bool, name string) (*value.JSTypedArray, int, error) {
		v := arg(a, 0)
		ta := typedOf(v)
		if wait {
			if ta == nil || ta.Kind != "Int32Array" && ta.Kind != "BigInt64Array" {
				return nil, 0, iso.typeError("%s is not an int32 or BigInt64 typed array.", ignition.Describe(v))
			}
		} else if ta == nil || strings.HasPrefix(ta.Kind, "Float") || ta.Kind == "Uint8ClampedArray" {
			return nil, 0, iso.typeError("%s is not an integer typed array.", ignition.Describe(v))
		}
		_, n, err := iso.validTyped(v, name)
		if err != nil {
			return nil, 0, err
		}
		i, err := ignition.ToIndex(ctx, iso, arg(a, 1), "Invalid atomic access index")
		if err == nil && i >= n {
			err = iso.throw("RangeError", "Invalid atomic access index")
		}
		return ta, i, err
	}
	conv := func(ctx Ctx, ta *value.JSTypedArray, v V) (V, error) {
		if ta.IsBig() {
			b, err := ignition.ToBig(ctx, iso, v)
			return value.FromBigInt(b), err
		}
		f, err := ignition.ToInt(ctx, iso, v)
		return num(f), err
	}
	recheck := func(ta *value.JSTypedArray, name string) error {
		if _, ok := ta.Bounds(); !ok {
			return iso.typeError("Cannot perform %s on a detached ArrayBuffer", name)
		}
		return nil
	}
	rmw := func(name string, f func(a, b uint64) uint64) {
		full := "Atomics." + name
		iso.method(o, name, 3, func(ctx Ctx, _ V, a []V) (V, error) {
			ta, i, err := check(ctx, a, false, full)
			if err != nil {
				return V{}, err
			}
			v, err := conv(ctx, ta, arg(a, 2))
			if err != nil {
				return V{}, err
			}
			if err := recheck(ta, full); err != nil {
				return V{}, err
			}
			old := ta.Update(i, func(old V) (V, bool) { return fromBits(ta, f(toBits(ta, old), toBits(ta, v))), true })
			if name == "store" {
				return v, nil
			}
			return old, nil
		})
	}
	rmw("add", func(a, b uint64) uint64 { return a + b })
	rmw("and", func(a, b uint64) uint64 { return a & b })
	iso.method(o, "compareExchange", 4, func(ctx Ctx, _ V, a []V) (V, error) {
		ta, i, err := check(ctx, a, false, "Atomics.compareExchange")
		if err != nil {
			return V{}, err
		}
		want, err := conv(ctx, ta, arg(a, 2))
		if err != nil {
			return V{}, err
		}
		v, err := conv(ctx, ta, arg(a, 3))
		if err != nil {
			return V{}, err
		}
		if err := recheck(ta, "Atomics.compareExchange"); err != nil {
			return V{}, err
		}
		mask := uint64(math.MaxUint64) >> (64 - 8*ta.BytesPerElement)
		return ta.Update(i, func(old V) (V, bool) { return v, toBits(ta, old)&mask == toBits(ta, want)&mask }), nil
	})
	rmw("exchange", func(_, b uint64) uint64 { return b })
	iso.method(o, "isLockFree", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		return boolv(f == 1 || f == 2 || f == 4 || f == 8), err
	})
	iso.method(o, "load", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		ta, i, err := check(ctx, a, false, "Atomics.load")
		if err != nil {
			return V{}, err
		}
		if err := recheck(ta, "Atomics.load"); err != nil {
			return V{}, err
		}
		return ta.Update(i, func(old V) (V, bool) { return old, false }), nil
	})
	iso.method(o, "notify", 3, func(ctx Ctx, _ V, a []V) (V, error) {
		ta, i, err := check(ctx, a, true, "Atomics.notify")
		if err != nil {
			return V{}, err
		}
		n := math.Inf(1)
		if c := arg(a, 2); c.Kind() != kindUndef {
			if n, err = ignition.ToInt(ctx, iso, c); err != nil {
				return V{}, err
			}
		}
		at := ta.ByteOffset + i*ta.BytesPerElement
		woken := notifyShared(iso, ctx, ta.Buffer, at, n)
		return num(float64(woken)), nil
	})
	rmw("or", func(a, b uint64) uint64 { return a | b })
	rmw("store", func(_, b uint64) uint64 { return b })
	rmw("sub", func(a, b uint64) uint64 { return a - b })
	iso.method(o, "pause", 0, func(_ Ctx, _ V, a []V) (V, error) {
		if v := arg(a, 0); v.Kind() != kindUndef && !(v.IsNumeric() && v.ToNumber() == math.Trunc(v.ToNumber())) {
			return V{}, iso.typeError("Atomics.pause argument must be undefined or an integer")
		}
		return V{}, nil
	})
	// waitArgs does the steps that wait and waitAsync share.
	waitArgs := func(ctx Ctx, a []V, name string) (ta *value.JSTypedArray, i int, v V, t float64, err error) {
		if x := typedOf(arg(a, 0)); x != nil && !x.Buffer.Shared && (x.Kind == "Int32Array" || x.Kind == "BigInt64Array") {
			err = iso.typeError("%s is not a shared typed array.", ignition.Describe(a[0]))
			return
		}
		if ta, i, err = check(ctx, a, true, name); err != nil {
			return
		}
		if v, err = conv(ctx, ta, arg(a, 2)); err != nil {
			return
		}
		t = math.Inf(1)
		if x := arg(a, 3); x.Kind() != kindUndef {
			if t, err = ignition.ToNumber(ctx, iso, x); t != t {
				t = math.Inf(1)
			}
		}
		return
	}
	iso.method(o, "waitAsync", 4, func(ctx Ctx, _ V, a []V) (V, error) {
		ta, i, v, t, err := waitArgs(ctx, a, "Atomics.waitAsync")
		if err != nil {
			return V{}, err
		}
		res, async := V{}, false
		ta.Buffer.Lock()
		same := sharedBits(ta, i) == toBits(ta, v)
		if !same {
			ta.Buffer.Unlock()
			res = str("not-equal")
		} else if t <= 0 {
			ta.Buffer.Unlock()
			res = str("timed-out")
		} else {
			p := iso.newPromise()
			resolve, _ := iso.resolvers(p)
			w := waiter{id: iso.nextWait, buf: ta.Buffer, at: ta.ByteOffset + i*ta.BytesPerElement, resolve: resolve}
			iso.nextWait++
			if t < 1e12 {
				w.until = time.Now().Add(time.Duration(t * float64(time.Millisecond)))
			}
			iso.waiters = append(iso.waiters, w)
			addAsync(iso, w)
			ta.Buffer.Unlock()
			res, async = value.FromObject(p), true
		}
		r := iso.newObj(iso.objProto)
		r.Set("async", boolv(async))
		r.Set("value", res)
		return value.FromObject(r), nil
	})
	iso.method(o, "wait", 4, func(ctx Ctx, _ V, a []V) (V, error) {
		ta, i, v, t, err := waitArgs(ctx, a, "Atomics.wait")
		if err != nil {
			return V{}, err
		}
		if iso.noBlock {
			return V{}, iso.typeError("Atomics.wait cannot be called in this context")
		}
		return waitShared(ctx, iso, ta, i, v, t)
	})
	rmw("xor", func(a, b uint64) uint64 { return a ^ b })
}

func toBits(ta *value.JSTypedArray, v V) uint64 {
	if ta.IsBig() {
		var b [8]byte
		c := value.JSTypedArray{Kind: ta.Kind, Buffer: &value.JSArrayBuffer{Data: b[:]}, Length: 1, BytesPerElement: 8}
		c.SetElement(0, v)
		return binary.LittleEndian.Uint64(c.Buffer.Data)
	}
	return uint64(int64(value.ToInt32(v.ToNumber())))
}

func fromBits(ta *value.JSTypedArray, u uint64) V {
	if ta.IsBig() {
		return value.FromBigInt(new(big.Int).SetUint64(u))
	}
	return value.Smi(int32(u))
}

// NewArrayBuffer returns an ArrayBuffer over data.
func (iso *Isolate) NewArrayBuffer(data []byte) V { return value.FromObject(iso.newBuffer(data)) }
