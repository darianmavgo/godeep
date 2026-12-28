package v8

import (
	"bytes"
	"math"
	"strconv"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// The JavaScript interface of WebAssembly, with V8's messages
// (wasm-js.cc). Promise integration (Suspending, promising) and 64-bit
// addresses are left out, as sites look whether they are there.

// installWasm defines WebAssembly. iso.global has the class errors for a
// moment, since that is where ctor defines what it makes.
func (iso *Isolate) installWasm() {
	wa := iso.newObj(iso.objProto)
	iso.global.Define("WebAssembly", value.FromObject(wa), value.HiddenFlags)
	fn := func(o *value.Object, name string, n int, f nativeFn) {
		o.Define(name, iso.fn(name, n, f), value.DefaultFlags)
	}
	class := func(name string, n int, make func(ctx Ctx, who string, nt V, a []V) (V, error)) *value.Object {
		who, proto := "WebAssembly."+name+"()", iso.newObj(iso.objProto)
		c := iso.ctor(name, n, proto, func(Ctx, V, []V) (V, error) {
			return V{}, iso.typeError("%s: WebAssembly.%s must be invoked with 'new'", who, name)
		}, func(ctx Ctx, nt V, a []V) (V, error) { return make(ctx, who, nt, a) })
		iso.moveTo(wa, name)
		iso.wasmProtos[name] = proto
		iso.wasmProtos["class "+name] = c.Own(iso.shapes)
		return proto
	}

	fn(wa, "compile", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		return iso.wasmPromise(ctx, func() (V, error) {
			m, err := iso.moduleOf(ctx, "WebAssembly.compile()", arg(a, 0), true)
			if err != nil {
				return V{}, err
			}
			return iso.newModule(iso.wasmProtos["Module"], m), nil
		})
	})
	fn(wa, "validate", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		const who = "WebAssembly.validate()"
		b, err := iso.wasmBytes(who, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		m, err := iso.compileWasm(ctx, who, b)
		if err != nil {
			return boolv(false), nil
		}
		m.compiled.Close(ctx)
		return boolv(true), nil
	})
	fn(wa, "instantiate", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		const who = "WebAssembly.instantiate()"
		src, imports := arg(a, 0), arg(a, 1)
		m := wasmData[*wasmModule](src)
		p := iso.newPromise()
		res, rej := iso.resolvers(p)
		settle := func(ctx Ctx, v V, err error) error {
			if err == nil {
				res(ctx, v)
				return nil
			}
			x, ok := ignition.ToException(ctx, iso, err)
			if !ok {
				return err
			}
			rej(ctx, x)
			return nil
		}
		var err error
		switch {
		case m == nil && bytesOf(src) == nil:
			err = iso.typeError("%s: Argument 0 must be a buffer source or a WebAssembly.Module object", who)
		case imports.Kind() != kindUndef && !imports.IsObject():
			err = iso.typeError("%s: Argument 1 must be an object", who)
		case m == nil:
			m, err = iso.moduleOf(ctx, who, src, true)
		}
		if err != nil {
			return value.FromObject(p), settle(ctx, V{}, err)
		}
		start := func(ctx Ctx) {
			i, err := iso.newInstance(ctx, who, iso.wasmProtos["Instance"], m, imports)
			if err != nil || wasmData[*wasmModule](src) != nil {
				_ = settle(ctx, i, err)
				return
			}
			o := iso.newObj(iso.objProto)
			o.Define("module", iso.newModule(iso.wasmProtos["Module"], m), value.DefaultFlags)
			o.Define("instance", i, value.DefaultFlags)
			_ = settle(ctx, value.FromObject(o), nil)
		}
		if wasmData[*wasmModule](src) != nil {
			start(ctx)
		} else { // compiling takes a job of its own
			iso.microtasks = append(iso.microtasks, start)
		}
		return value.FromObject(p), nil
	})

	// Module
	class("Module", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		m, err := iso.moduleOf(ctx, who, arg(a, 0), false)
		if err != nil {
			return V{}, err
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Module"])
		if err != nil {
			return V{}, err
		}
		o.Data = m
		return value.FromObject(o), nil
	})
	mod := iso.wasmProtos["class Module"]
	ofModule := func(name string, n int, f func(ctx Ctx, who string, m *wasmModule, a []V) (V, error)) {
		who := "WebAssembly.Module." + name + "()"
		fn(mod, name, n, func(ctx Ctx, _ V, a []V) (V, error) {
			m := wasmData[*wasmModule](arg(a, 0))
			if m == nil {
				return V{}, iso.typeError("%s: Argument 0 must be a WebAssembly.Module", who)
			}
			return f(ctx, who, m, a)
		})
	}
	describe := func(kv ...string) V {
		o := iso.newObj(iso.objProto)
		for i := 0; i < len(kv); i += 2 {
			o.Define(kv[i], str(kv[i+1]), value.DefaultFlags)
		}
		return value.FromObject(o)
	}
	ofModule("imports", 1, func(_ Ctx, _ string, m *wasmModule, _ []V) (V, error) {
		l := make([]V, len(m.m.Imports))
		for i, im := range m.m.Imports {
			l[i] = describe("module", im.Module, "name", im.Name, "kind", im.Kind.String())
		}
		return iso.array(l), nil
	})
	ofModule("exports", 1, func(_ Ctx, _ string, m *wasmModule, _ []V) (V, error) {
		l := make([]V, len(m.m.Exports))
		for i, e := range m.m.Exports {
			l[i] = describe("name", e.Name, "kind", e.Kind.String())
		}
		return iso.array(l), nil
	})
	ofModule("customSections", 2, func(ctx Ctx, who string, m *wasmModule, a []V) (V, error) {
		if arg(a, 1).Kind() == kindUndef {
			return V{}, iso.typeError("%s: Argument 1 is required", who)
		}
		name, err := ignition.ToStr(ctx, iso, a[1])
		if err != nil {
			return V{}, err
		}
		var l []V
		for _, c := range m.m.Customs {
			if c.Name == name {
				l = append(l, value.FromObject(iso.newBuffer(append([]byte{}, c.Data...))))
			}
		}
		return iso.array(l), nil
	})

	// Instance
	p := class("Instance", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		m := wasmData[*wasmModule](arg(a, 0))
		if m == nil {
			return V{}, iso.typeError("%s: Argument 0 must be a WebAssembly.Module", who)
		}
		if i := arg(a, 1); i.Kind() != kindUndef && !i.IsObject() {
			return V{}, iso.typeError("%s: Argument 1 must be an object", who)
		}
		proto, err := ignition.ProtoFromCtor(ctx, iso, nt, iso.wasmProtos["Instance"])
		if err != nil {
			return V{}, err
		}
		return iso.newInstance(ctx, who, proto, m, arg(a, 1))
	})
	get := func(p *value.Object, name string, f nativeFn, set nativeFn) {
		acc := &value.Accessor{Get: iso.fn("get "+name, 0, f)}
		if set != nil {
			acc.Set = iso.fn("set "+name, 1, set)
		}
		p.Define(name, value.FromAccessor(acc), value.Enumerable|value.Configurable|value.AccessorProp)
	}
	get(p, "exports", func(_ Ctx, this V, _ []V) (V, error) {
		i := wasmData[*wasmInstance](this)
		if i == nil {
			return V{}, iso.receiver("WebAssembly.Instance.exports()", "Instance")
		}
		return i.exports, nil
	}, nil)

	iso.installTable(class, fn, get)
	iso.installMemory(class, fn, get)
	iso.installGlobal(class, fn, get)
	iso.installTag(class, fn, get, wa)
	for _, n := range []string{"CompileError", "LinkError", "RuntimeError"} {
		iso.defineError(n, 1, iso.newObj(iso.errProto), nil)
		iso.moveTo(wa, n)
	}
	for _, n := range []string{"Module", "Instance", "Table", "Memory", "Global", "Tag", "Exception"} {
		iso.tag(iso.wasmProtos[n], "WebAssembly."+n)
	}
	iso.tag(wa, "WebAssembly")
}

type (
	wasmClass  = func(name string, n int, make func(ctx Ctx, who string, nt V, a []V) (V, error)) *value.Object
	wasmFn     = func(o *value.Object, name string, n int, f nativeFn)
	wasmGetSet = func(p *value.Object, name string, get, set nativeFn)
)

// moveTo makes a global that was just defined a property of o.
func (iso *Isolate) moveTo(o *value.Object, name string) {
	v, _ := iso.global.Get(name)
	iso.global.Delete(name)
	o.Define(name, v, value.HiddenFlags)
}

func (iso *Isolate) receiver(who, class string) error {
	return iso.typeError("%s: Receiver is not a WebAssembly.%s", who, class)
}

func wasmData[T any](v V) (t T) {
	if v.Kind() == value.KindObject {
		t, _ = v.Obj().Data.(T)
	}
	return t
}

// bytesOf returns the bytes of a buffer or of a view of one, and nil for
// another value.
func bytesOf(v V) []byte {
	if v.Kind() != value.KindObject {
		return nil
	}
	cut := func(b *value.JSArrayBuffer, off, n int, ok bool) []byte {
		if !ok || b == nil || b.Detached || off+n > len(b.Data) {
			return []byte{}
		}
		return append([]byte{}, b.Data[off:off+n]...)
	}
	o := v.Obj()
	if b := o.ArrayBufferData(); b != nil {
		return cut(b, 0, len(b.Data), true)
	}
	if t := o.TypedArrayData(); t != nil {
		n, ok := t.Bounds()
		return cut(t.Buffer, t.ByteOffset, n*t.BytesPerElement, ok)
	}
	if d := o.DataViewData(); d != nil {
		n, ok := d.Bounds()
		return cut(d.Buffer, d.ByteOffset, n, ok)
	}
	return nil
}

func (iso *Isolate) wasmBytes(who string, v V) ([]byte, error) {
	b := bytesOf(v)
	if b == nil {
		return nil, iso.typeError("%s: Argument 0 must be a buffer source", who)
	}
	return b, nil
}

func (iso *Isolate) moduleOf(ctx Ctx, who string, v V, later bool) (*wasmModule, error) {
	url := iso.wasmURL
	iso.wasmURL = ""
	b, err := iso.wasmBytes(who, v)
	if err != nil {
		return nil, err
	}
	m, err := iso.compileWasm(ctx, who, bytes.Clone(b)) // scripts can write to it
	if err == nil {
		iso.wasmScript(m, url, later)
	}
	return m, err
}

func (iso *Isolate) newModule(proto *value.Object, m *wasmModule) V {
	o := iso.newObj(proto)
	o.Data = m
	return value.FromObject(o)
}

func (iso *Isolate) newInstance(ctx Ctx, who string, proto *value.Object, m *wasmModule, imports V) (V, error) {
	ex, err := iso.instantiate(ctx, who, m, imports)
	if err != nil {
		return V{}, err
	}
	o := iso.newObj(proto)
	o.Data = &wasmInstance{exports: ex}
	return value.FromObject(o), nil
}

// wasmPromise returns a promise of what f returns.
func (iso *Isolate) wasmPromise(ctx Ctx, f func() (V, error)) (V, error) {
	o := iso.newPromise()
	res, rej := iso.resolvers(o)
	v, err := f()
	if err != nil {
		x, ok := ignition.ToException(ctx, iso, err)
		if !ok {
			return V{}, err
		}
		rej(ctx, x)
	} else {
		res(ctx, v)
	}
	return value.FromObject(o), nil
}

// uint32Arg is EnforceUint32; what names the value in messages.
func (iso *Isolate) uint32Arg(ctx Ctx, who, what string, v V) (uint64, error) {
	f, err := ignition.ToNumber(ctx, iso, v)
	switch {
	case err != nil:
		return 0, err
	case math.IsNaN(f) || math.IsInf(f, 0):
		return 0, iso.typeError("%s: %s must be convertible to a valid number", who, what)
	case f < 0:
		return 0, iso.typeError("%s: %s must be non-negative", who, what)
	case f > math.MaxUint32:
		return 0, iso.typeError("%s: %s must be in the unsigned long range", who, what)
	}
	return uint64(f), nil
}

// wasmLimits reads initial and maximum of a descriptor.
func (iso *Isolate) wasmLimits(ctx Ctx, who string, d V, upper, upperMax uint64) (l wasmbin.Limits, err error) {
	v, err := ignition.GetV(ctx, iso, d, "address")
	if err != nil {
		return l, err
	}
	if v.Kind() != kindUndef {
		s, err := ignition.ToStr(ctx, iso, v)
		if err != nil {
			return l, err
		}
		if s != "i32" {
			return l, iso.typeError("%s: Unknown address type '%s'; pass 'i32' or 'i64'", who, s)
		}
	}
	read := func(name string, lower, upper uint64) (uint64, bool, error) {
		v, err := ignition.GetV(ctx, iso, d, name)
		if err != nil || v.Kind() == kindUndef {
			return 0, false, err
		}
		n, err := iso.uint32Arg(ctx, who, "Property '"+name+"'", v)
		switch {
		case err != nil:
			return 0, false, err
		case n < lower: // V8 writes the bound in hexadecimal
			return 0, false, iso.throw("RangeError", "%s: Property '%s': value %d is below the lower bound %x", who, name, n, lower)
		case n > upper:
			return 0, false, iso.throw("RangeError", "%s: Property '%s': value %d is above the upper bound %d", who, name, n, upper)
		}
		return n, true, nil
	}
	var has bool
	if l.Min, has, err = read("initial", 0, upper); err != nil {
		return l, err
	}
	if !has {
		return l, iso.typeError("%s: Property 'initial' is required", who)
	}
	l.Max, l.HasMax, err = read("maximum", l.Min, upperMax)
	return l, err
}

func (iso *Isolate) wasmTypeOf(ctx Ctx, v V) (wasmbin.ValType, error) {
	s, err := ignition.ToStr(ctx, iso, v)
	return map[string]wasmbin.ValType{
		"i32": wasmbin.I32, "i64": wasmbin.I64, "f32": wasmbin.F32, "f64": wasmbin.F64,
		"v128": wasmbin.V128, "anyfunc": wasmbin.FuncRef, "externref": wasmbin.ExternRef,
	}[s], err
}

// defaultRef is what a new place of type t holds.
func defaultRef(t wasmbin.ValType) V {
	if t == wasmbin.ExternRef {
		return V{}
	}
	return value.Null()
}

func (iso *Isolate) installTable(class wasmClass, fn wasmFn, get wasmGetSet) {
	p := class("Table", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		d := arg(a, 0)
		if !d.IsObject() {
			return V{}, iso.typeError("%s: Argument 0 must be a table descriptor", who)
		}
		e, err := ignition.GetV(ctx, iso, d, "element")
		if err != nil {
			return V{}, err
		}
		t, err := iso.wasmTypeOf(ctx, e)
		if err != nil {
			return V{}, err
		}
		if !t.IsRef() {
			return V{}, iso.typeError("%s: Descriptor property 'element' must be a WebAssembly reference type", who)
		}
		l, err := iso.wasmLimits(ctx, who, d, wasmMaxTable, math.MaxUint64)
		if err != nil {
			return V{}, err
		}
		w, init := iso.wasmStore(), defaultRef(t)
		if l.Min > 0 && arg(a, 1).Kind() != kindUndef {
			init = a[1]
		}
		r, why, err := iso.refTo(ctx, t, init)
		if err != nil {
			return V{}, err
		}
		if why != "" {
			return V{}, iso.typeError("%s: Argument 2 must be undefined or a value of type compatible with the type of the new table: %s.", who, why)
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Table"])
		if err != nil {
			return V{}, err
		}
		// It grows to its first size, which fills it.
		x, err := w.newTable(ctx, t, wasmbin.Limits{Max: l.Max, HasMax: l.HasMax})
		if err != nil {
			return V{}, iso.throw("RangeError", "%s: %s", who, err)
		}
		x.grow(uint32(l.Min), r)
		x.self, o.Data = o, x
		return value.FromObject(o), nil
	})
	method := func(name string, f func(ctx Ctx, who string, t *wasmTable, a []V) (V, error)) nativeFn {
		who := "WebAssembly.Table." + name + "()"
		return func(ctx Ctx, this V, a []V) (V, error) {
			t := wasmData[*wasmTable](this)
			if t == nil {
				return V{}, iso.receiver(who, "Table")
			}
			if err := iso.wasm.open(ctx, t); err != nil {
				return V{}, err
			}
			return f(ctx, who, t, a)
		}
	}
	at := func(ctx Ctx, who string, t *wasmTable, v V) (uint32, error) {
		i, err := iso.uint32Arg(ctx, who, "Argument 0", v)
		if err != nil {
			return 0, err
		}
		if n := t.len(); i >= uint64(n) {
			return 0, iso.throw("RangeError", "%s: invalid address %d in %s table of size %d", who, i, t.elem, n)
		}
		return uint32(i), nil
	}
	get(p, "length", method("length", func(_ Ctx, _ string, t *wasmTable, _ []V) (V, error) { return intv(int(t.len())), nil }), nil)
	fn(p, "grow", 1, method("grow", func(ctx Ctx, who string, t *wasmTable, a []V) (V, error) {
		n, err := iso.uint32Arg(ctx, who, "Argument 0", arg(a, 0))
		if err != nil {
			return V{}, err
		}
		init := defaultRef(t.elem)
		if len(a) > 1 {
			init = a[1]
		}
		r, why, err := iso.refTo(ctx, t.elem, init)
		if err != nil {
			return V{}, err
		}
		if why != "" {
			return V{}, iso.typeError("%s: Argument 1 is invalid: %s", who, why)
		}
		old, ok := t.grow(uint32(n), r)
		if !ok {
			return V{}, iso.throw("RangeError", "%s: failed to grow table by %d", who, n)
		}
		return intv(int(old)), nil
	}))
	fn(p, "set", 1, method("set", func(ctx Ctx, who string, t *wasmTable, a []V) (V, error) {
		i, err := at(ctx, who, t, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		v := defaultRef(t.elem)
		if len(a) > 1 {
			v = a[1]
		}
		r, why, err := iso.refTo(ctx, t.elem, v)
		if err != nil {
			return V{}, err
		}
		if why != "" {
			return V{}, iso.typeError("%s: Argument 1 is invalid for table: %s", who, why)
		}
		t.ops.put(i, r)
		return V{}, nil
	}))
	fn(p, "get", 1, method("get", func(ctx Ctx, who string, t *wasmTable, a []V) (V, error) {
		i, err := at(ctx, who, t, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return iso.fromWasm(ctx, t.elem, t.get(i))
	}))
}

func (iso *Isolate) installMemory(class wasmClass, fn wasmFn, get wasmGetSet) {
	p := class("Memory", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		d := arg(a, 0)
		if !d.IsObject() {
			return V{}, iso.typeError("%s: Argument 0 must be a memory descriptor", who)
		}
		l, err := iso.wasmLimits(ctx, who, d, wasmMaxPages, wasmMaxPages)
		if err != nil {
			return V{}, err
		}
		s, err := ignition.GetV(ctx, iso, d, "shared")
		if err != nil {
			return V{}, err
		}
		if l.Shared = s.Truthy(); l.Shared && !l.HasMax {
			return V{}, iso.typeError("%s: If shared is true, maximum property should be defined.", who)
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Memory"])
		if err != nil {
			return V{}, err
		}
		// A shared memory has room for its largest size from the start.
		need := l.Min
		if l.Shared {
			need = l.Max
		}
		m := (*wasmMemory)(nil)
		if iso.wasmRoom(need) {
			m, err = iso.wasmStore().newMemory(ctx, l)
		}
		if m == nil || err != nil {
			return V{}, iso.throw("RangeError", "%s: could not allocate memory", who)
		}
		m.self, o.Data = o, m
		return value.FromObject(o), nil
	})
	method := func(who string, f func(ctx Ctx, m *wasmMemory, a []V) (V, error)) nativeFn {
		return func(ctx Ctx, this V, a []V) (V, error) {
			m := wasmData[*wasmMemory](this)
			if m == nil {
				return V{}, iso.receiver(who, "Memory")
			}
			return f(ctx, m, a)
		}
	}
	const grow = "WebAssembly.Memory.grow()"
	fn(p, "grow", 1, method(grow, func(ctx Ctx, m *wasmMemory, a []V) (V, error) {
		n, err := iso.uint32Arg(ctx, grow, "Argument 0", arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if uint64(m.mem.Size()/wasmPage)+n > m.maxPages() {
			return V{}, iso.throw("RangeError", "%s: Maximum memory size exceeded", grow)
		}
		old, ok := uint32(0), false
		if m.limits.Shared || iso.wasmRoom(n) {
			old, ok = m.grow(n)
		}
		if !ok {
			return V{}, iso.throw("RangeError", "%s: Unable to grow instance memory", grow)
		}
		// Also growing by nothing makes a new buffer.
		if m.buf != nil && !m.limits.Shared && !m.buf.ArrayBufferData().Growable {
			b := m.buf.ArrayBufferData()
			b.Data, b.Detached = nil, true
			iso.wasm.drop(m)
		}
		iso.wasm.fresh()
		return intv(int(old)), nil
	}))
	get(p, "buffer", method("WebAssembly.Memory.buffer", func(_ Ctx, m *wasmMemory, _ []V) (V, error) {
		return value.FromObject(iso.wasmBuffer(m, m.buf != nil && m.buf.ArrayBufferData().Growable)), nil
	}), nil)
	fn(p, "toFixedLengthBuffer", 0, method("WebAssembly.Memory.toFixedLengthBuffer()", func(_ Ctx, m *wasmMemory, _ []V) (V, error) {
		return value.FromObject(iso.wasmBuffer(m, false)), nil
	}))
	const resizable = "WebAssembly.Memory.toResizableBuffer()"
	fn(p, "toResizableBuffer", 0, method(resizable, func(_ Ctx, m *wasmMemory, _ []V) (V, error) {
		if !m.limits.HasMax {
			return V{}, iso.typeError("%s: Memory must have a maximum", resizable)
		}
		return value.FromObject(iso.wasmBuffer(m, true)), nil
	}))
}

// wasmRoom reports whether there is room for so many pages.
func (iso *Isolate) wasmRoom(pages uint64) bool {
	return pages < wasmMaxPages && iso.bufferRoom(int(pages)*wasmPage)
}

func (iso *Isolate) installGlobal(class wasmClass, fn wasmFn, get wasmGetSet) {
	p := class("Global", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		d := arg(a, 0)
		if !d.IsObject() {
			return V{}, iso.typeError("%s: Argument 0 must be a global descriptor", who)
		}
		mutable, err := ignition.GetV(ctx, iso, d, "mutable")
		if err != nil {
			return V{}, err
		}
		tv, err := ignition.GetV(ctx, iso, d, "value")
		if err != nil {
			return V{}, err
		}
		t, err := iso.wasmTypeOf(ctx, tv)
		if err != nil {
			return V{}, err
		}
		if t == "" {
			return V{}, iso.typeError("%s: Descriptor property 'value' must be a WebAssembly type", who)
		}
		if t == wasmbin.V128 {
			return V{}, iso.typeError("%s: A global of type 'v128' cannot be created in JavaScript", who)
		}
		w, init := iso.wasmStore(), arg(a, 1)
		var x uint64
		switch {
		case t.IsRef():
			if len(a) < 2 {
				init = defaultRef(t)
			}
			var why string
			if x, why, err = iso.refTo(ctx, t, init); err == nil && why != "" {
				err = iso.typeError("%s: %s", who, why)
			}
		case init.Kind() != kindUndef:
			x, err = iso.toWasm(ctx, t, init)
		}
		if err != nil {
			return V{}, err
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Global"])
		if err != nil {
			return V{}, err
		}
		g, err := w.newGlobal(ctx, t, mutable.Truthy(), x)
		if err != nil {
			return V{}, iso.throw("RangeError", "%s: %s", who, err)
		}
		if t.IsRef() && !g.mutable {
			g.fixed = &init
		}
		g.self, o.Data = o, g
		return value.FromObject(o), nil
	})
	read := func(who string) nativeFn {
		return func(ctx Ctx, this V, _ []V) (V, error) {
			g := wasmData[*wasmGlobal](this)
			if g == nil {
				return V{}, iso.receiver(who, "Global")
			}
			if g.t == wasmbin.V128 {
				return V{}, iso.typeError("%s: Can't get the value of s128 WebAssembly.Global", who)
			}
			return iso.globalValue(ctx, g)
		}
	}
	fn(p, "valueOf", 0, read("WebAssembly.Global.valueOf()"))
	const set = "set WebAssembly.Global.value)" // as V8 has it
	get(p, "value", read("get WebAssembly.Global.value)"), func(ctx Ctx, this V, a []V) (V, error) {
		g := wasmData[*wasmGlobal](this)
		switch {
		case g == nil:
			return V{}, iso.receiver(set, "Global")
		case !g.mutable:
			return V{}, iso.typeError("%s: Can't set the value of an immutable global.", set)
		case g.t == wasmbin.V128:
			return V{}, iso.typeError("%s: Can't set the value of s128 WebAssembly.Global", set)
		}
		var x uint64
		var err error
		if g.t.IsRef() {
			var why string
			if x, why, err = iso.refTo(ctx, g.t, arg(a, 0)); err == nil && why != "" {
				err = iso.typeError("%s: %s", set, why)
			}
		} else {
			x, err = iso.toWasm(ctx, g.t, arg(a, 0))
		}
		if err != nil {
			return V{}, err
		}
		g.set(x)
		return V{}, nil
	})
}

func (iso *Isolate) installTag(class wasmClass, fn wasmFn, get wasmGetSet, wa *value.Object) {
	class("Tag", 1, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		d := arg(a, 0)
		if !d.IsObject() {
			return V{}, iso.typeError("%s: Argument 0 must be a tag type", who)
		}
		pv, err := ignition.GetV(ctx, iso, d, "parameters")
		if err != nil {
			return V{}, err
		}
		if !pv.IsObject() {
			return V{}, iso.typeError("%s: Argument 0 must be a tag type with 'parameters'", who)
		}
		n, err := iso.listLength(ctx, pv)
		if err != nil {
			return V{}, err
		}
		if n < 0 {
			return V{}, iso.typeError("%s: Argument 0 contains parameters without 'length'", who)
		}
		if n > 1000 {
			return V{}, iso.typeError("%s: Argument 0 contains too many parameters", who)
		}
		var t wasmbin.FuncType
		for i := range n {
			x, err := ignition.GetV(ctx, iso, pv, strconv.Itoa(i))
			if err != nil {
				return V{}, err
			}
			vt, err := iso.wasmTypeOf(ctx, x)
			if err != nil {
				return V{}, err
			}
			if vt == "" {
				return V{}, iso.typeError("%s: Argument 0 parameter type at index #%d must be a value type", who, i)
			}
			t.Params = append(t.Params, vt)
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Tag"])
		if err != nil {
			return V{}, err
		}
		o.Data = &wasmTag{t: t, self: o}
		return value.FromObject(o), nil
	})
	js := iso.newObj(iso.wasmProtos["Tag"])
	jsTag := &wasmTag{t: wasmbin.FuncType{Params: []wasmbin.ValType{wasmbin.ExternRef}}, self: js}
	js.Data = jsTag
	wa.Define("JSTag", value.FromObject(js), value.HiddenFlags)

	p := class("Exception", 2, func(ctx Ctx, who string, nt V, a []V) (V, error) {
		tag := wasmData[*wasmTag](arg(a, 0))
		if tag == nil {
			return V{}, iso.typeError("%s: Argument 0 must be a WebAssembly tag", who)
		}
		if tag == jsTag {
			return V{}, iso.typeError("%s: Argument 0 cannot be WebAssembly.JSTag", who)
		}
		l := arg(a, 1)
		if !l.IsObject() {
			return V{}, iso.typeError("%s: Exception values must be an iterable object", who)
		}
		n, err := iso.listLength(ctx, l)
		if err != nil {
			return V{}, err
		}
		if n < 0 {
			return V{}, iso.typeError("%s: Exception values argument has no length", who)
		}
		if n != len(tag.t.Params) {
			return V{}, iso.typeError("%s: Number of exception values does not match signature length", who)
		}
		e := &wasmException{tag: tag}
		for i, t := range tag.t.Params {
			x, err := ignition.GetV(ctx, iso, l, strconv.Itoa(i))
			if err != nil {
				return V{}, err
			}
			switch {
			case t == wasmbin.V128:
				return V{}, iso.typeError("%s: Invalid type v128", who)
			case t.IsRef():
				_, why, err := iso.refTo(ctx, t, x)
				if err != nil {
					return V{}, err
				}
				if why != "" {
					return V{}, iso.typeError("%s: %s", who, why)
				}
			default:
				bits, err := iso.toWasm(ctx, t, x)
				if err != nil {
					return V{}, err
				}
				if x, err = iso.fromWasm(ctx, t, bits); err != nil {
					return V{}, err
				}
			}
			e.args = append(e.args, x)
		}
		trace := false
		if opt := arg(a, 2); opt.IsObject() {
			v, err := ignition.GetV(ctx, iso, opt, "traceStack")
			if err != nil {
				return V{}, err
			}
			trace = v.Truthy()
		} else if !opt.IsNullish() {
			return V{}, iso.typeError("%s: Argument 2 is not an object", who)
		}
		o, err := iso.newFrom(ctx, nt, iso.wasmProtos["Exception"])
		if err != nil {
			return V{}, err
		}
		if trace {
			err := iso.throw("Error", "")
			if x, ok := ignition.ToException(ctx, iso, err); ok {
				if e.stack, err = ignition.GetV(ctx, iso, x, "stack"); err != nil {
					return V{}, err
				}
			}
		}
		o.Data = e
		return value.FromObject(o), nil
	})
	method := func(name string, f func(ctx Ctx, who string, e *wasmException, a []V) (V, error)) nativeFn {
		who := "WebAssembly.Exception." + name + "()"
		return func(ctx Ctx, this V, a []V) (V, error) {
			e := wasmData[*wasmException](this)
			if e == nil {
				return V{}, iso.receiver(who, "Exception")
			}
			return f(ctx, who, e, a)
		}
	}
	tagArg := func(who string, a []V) (*wasmTag, error) {
		t := wasmData[*wasmTag](arg(a, 0))
		if t == nil {
			return nil, iso.typeError("%s: Argument 0 must be a WebAssembly.Tag", who)
		}
		return t, nil
	}
	fn(p, "getArg", 2, method("getArg", func(ctx Ctx, who string, e *wasmException, a []V) (V, error) {
		t, err := tagArg(who, a)
		if err != nil {
			return V{}, err
		}
		i, err := iso.uint32Arg(ctx, who, "Index", arg(a, 1))
		switch {
		case err != nil:
			return V{}, err
		case t != e.tag:
			return V{}, iso.typeError("%s: First argument does not match the exception tag", who)
		case i >= uint64(len(e.args)):
			return V{}, iso.throw("RangeError", "%s: Index out of range", who)
		}
		return e.args[i], nil
	}))
	fn(p, "is", 1, method("is", func(_ Ctx, who string, e *wasmException, a []V) (V, error) {
		t, err := tagArg(who, a)
		return boolv(t != nil && t == e.tag), err
	}))
	get(p, "stack", method("stack", func(_ Ctx, _ string, e *wasmException, _ []V) (V, error) { return e.stack, nil }), nil)
}

// listLength reads the length property of v, or returns -1 if there is none.
func (iso *Isolate) listLength(ctx Ctx, v V) (int, error) {
	l, err := ignition.GetV(ctx, iso, v, "length")
	if err != nil || l.Kind() == kindUndef {
		return -1, err
	}
	f, err := ignition.ToNumber(ctx, iso, l)
	if err != nil || !(f >= 0 && f < math.MaxUint32) {
		return -1, err
	}
	return int(f), nil
}

// CloneWasmModule returns another object for the module v.
func (iso *Isolate) CloneWasmModule(v V) V {
	return iso.newModule(iso.wasmProtos["Module"], wasmData[*wasmModule](v))
}

// WasmModuleBytes returns a copy of the binary that the module v was made of.
func WasmModuleBytes(v V) []byte { return append([]byte{}, wasmData[*wasmModule](v).m.Raw...) }
