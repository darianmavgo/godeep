package value

import "reflect"

// Sizer adds up the memory that values reach. It counts a piece of memory once,
// however many ways lead there, and doesn't see what only closures of the host
// hold. Of a heap of n bytes it takes n/64 itself.
type Sizer struct {
	Bytes uint64
	seen  map[uintptr]*[pageBits / 64]uint64
	last  uintptr // the page asked for last, and its bits
	bits  *[pageBits / 64]uint64
	todo  [][]Value

	// Found is told of each thing that has a prototype, if it is set, with that.
	Found func(v Value, proto *Object)
	// Keyed is told of the entries of the weak map In, if that is set.
	Keyed func(k, v Value)
	In    *JSWeakMap
	// Closed says which functions are not looked into.
	Closed func(f *Function) bool
}

const (
	grain    = 16 // no two things with a pointer in them are closer
	pageSize = 1 << 14
	pageBits = pageSize / grain
)

func sizeOf[T any]() uint64 { return uint64(reflect.TypeFor[T]().Size()) }

var (
	objectSize   = sizeOf[Object]()
	arraySize    = sizeOf[Array]()
	functionSize = sizeOf[Function]()
	envSize      = sizeOf[Env]()
	valueSize    = sizeOf[Value]()
	entrySize    = sizeOf[JSMapEntry]() + sizeOf[mapKey]() + 12 // in the table and in the index
	propSize     = sizeOf[propEntry]() + 40
)

// Holder is the state of a built-in that holds values.
type Holder interface{ EachValue(yield func(Value)) }

func (s *Sizer) page(at uintptr) *[pageBits / 64]uint64 {
	p := at / pageSize
	if s.bits != nil && p == s.last {
		return s.bits
	}
	if s.seen == nil {
		s.seen = map[uintptr]*[pageBits / 64]uint64{}
	}
	b := s.seen[p]
	if b == nil {
		b = new([pageBits / 64]uint64)
		s.seen[p] = b
	}
	s.last, s.bits = p, b
	return b
}

// first reports whether what is at p is new, and counts its n bytes then.
func (s *Sizer) first(at uintptr, n uint64) bool {
	b, i := s.page(at), at%pageSize/grain
	if b[i/64]&(1<<(i%64)) != 0 {
		return false
	}
	b[i/64] |= 1 << (i % 64)
	s.Bytes += n
	return true
}

// memory counts those of the n bytes at p that are new.
func (s *Sizer) memory(at uintptr, n int) {
	if n < 4*grain {
		s.first(at, uint64(n))
		return
	}
	for end := at + uintptr(n); at < end; {
		b, i := s.page(at), at%pageSize/grain
		if i%64 == 0 && end-at >= 64*grain && b[i/64] == 0 {
			b[i/64] = ^uint64(0)
			s.Bytes += 64 * grain
			at += 64 * grain
			continue
		}
		if b[i/64]&(1<<(i%64)) == 0 {
			b[i/64] |= 1 << (i % 64)
			s.Bytes += grain
		}
		at += grain
	}
}

// String counts a string.
func (s *Sizer) String(v string) {
	if len(v) >= 4*grain {
		s.memory(reflect.ValueOf(v).Pointer(), len(v))
	} else {
		s.Bytes += uint64(len(v))
	}
}

// Buffer counts the bytes of an ArrayBuffer.
func (s *Sizer) Buffer(b *JSArrayBuffer) {
	if b == nil {
		return
	}
	b.Lock()
	defer b.Unlock()
	if cap(b.Data) > 0 {
		s.memory(reflect.ValueOf(&b.Data[:1][0]).Pointer(), cap(b.Data))
	}
}

// Values counts what the values of l reach, and not l itself.
func (s *Sizer) Values(l ...Value) {
	s.push(l)
	for len(s.todo) > 0 {
		n := len(s.todo) - 1
		l := s.todo[n]
		v := l[0]
		// A list that has ended goes first, so that a long chain needs no more
		// room than a short one.
		for l = l[1:]; len(l) > 0 && l[0].p == nil; l = l[1:] {
		}
		if len(l) == 0 {
			s.todo[n] = nil
			s.todo = s.todo[:n]
		} else {
			s.todo[n] = l
		}
		s.value(v)
	}
}

func (s *Sizer) push(l []Value) {
	for len(l) > 0 && l[0].p == nil {
		l = l[1:]
	}
	for len(l) > 0 && l[len(l)-1].p == nil {
		l = l[:len(l)-1]
	}
	if len(l) > 0 {
		s.todo = append(s.todo, l)
	}
}

func (s *Sizer) one(v Value) {
	if v.p != nil {
		s.todo = append(s.todo, []Value{v})
	}
}

func (s *Sizer) value(v Value) {
	if v.p == nil {
		return
	}
	switch p := v.p.self.(type) {
	case *strBox:
		if s.first(reflect.ValueOf(p).Pointer(), 32) {
			s.String(p.s)
		}
	case *Object:
		s.object(p)
	case *Array:
		s.array(p)
	case *Function:
		s.function(p)
	case *Accessor:
		if s.first(reflect.ValueOf(p).Pointer(), 48) {
			s.one(p.Get)
			s.one(p.Set)
		}
	case *Symbol:
		if s.first(reflect.ValueOf(p).Pointer(), 128) {
			s.weak(p.weak, v)
		}
	case *bigBox:
		if s.first(reflect.ValueOf(p).Pointer(), 48) {
			s.Bytes += uint64(p.n.BitLen() / 8)
		}
	}
}

func (s *Sizer) object(o *Object) {
	if o == nil || !s.first(reflect.ValueOf(o).Pointer(), objectSize) {
		return
	}
	if s.Found != nil && o.FnOwner == nil && o.ArrOwner == nil {
		s.Found(FromObject(o), o.Proto)
	}
	s.Bytes += uint64(cap(o.Slots)) * valueSize
	if o.Shape != nil && o.Shape.dict && s.first(reflect.ValueOf(o.Shape).Pointer(), sizeOf[Shape]()) {
		s.Bytes += uint64(cap(o.Shape.entries)) * propSize
		for _, e := range o.Shape.entries {
			s.Bytes += uint64(len(e.key))
		}
	}
	s.push(o.Slots)
	if o.Proto != nil {
		s.one(FromObject(o.Proto))
	}
	if o.FnOwner != nil {
		s.one(FromFunc(o.FnOwner))
	}
	if o.ArrOwner != nil {
		s.one(FromArray(o.ArrOwner))
	}
	s.weak(o.weak, FromObject(o))
	switch d := o.Data.(type) {
	case nil:
	case *JSMap:
		s.table(d)
	case *JSSet:
		s.table((*JSMap)(d))
	case *JSArrayBuffer:
		s.Buffer(d)
	case *JSTypedArray:
		s.Bytes += sizeOf[JSTypedArray]()
		s.Buffer(d.Buffer)
	case *JSDataView:
		s.Buffer(d.Buffer)
	case *JSPromise:
		s.promise(d)
	case *JSProxy:
		s.one(d.Target)
		s.one(d.Handler)
	case *Value:
		s.one(*d)
	case Holder:
		d.EachValue(s.one)
	}
}

func (s *Sizer) promise(p *JSPromise) {
	s.Bytes += sizeOf[JSPromise]() + uint64(cap(p.Reactions))*64 // each a closure
	s.one(p.Result)
	if h, ok := p.Waiter.(Holder); ok {
		h.EachValue(s.one)
	}
}

func (s *Sizer) table(m *JSMap) {
	if m.t == nil {
		return
	}
	s.Bytes += uint64(cap(m.t.entries)) * entrySize
	for _, e := range m.t.entries {
		s.value(e.Key)
		s.value(e.Value)
		if len(s.todo) > 1<<16 {
			s.Values()
		}
	}
}

func (s *Sizer) array(a *Array) {
	if !s.first(reflect.ValueOf(a).Pointer(), arraySize) {
		return
	}
	if s.Found != nil {
		s.Found(FromArray(a), a.Proto)
	}
	s.Bytes += uint64(cap(a.Elements)) * valueSize
	s.push(a.Elements)
	if a.Props != nil {
		s.one(FromObject(a.Props))
	}
	if a.Proto != nil {
		s.one(FromObject(a.Proto))
	}
	s.weak(a.weak, FromArray(a))
}

func (s *Sizer) function(f *Function) {
	if !s.first(reflect.ValueOf(f).Pointer(), functionSize) {
		return
	}
	if s.Found != nil {
		s.Found(FromFunc(f), f.proto())
	}
	if s.Closed == nil || !s.Closed(f) {
		s.Env(f.ClosureEnv)
	}
	if f.Props != nil {
		s.one(FromObject(f.Props))
	}
	if f.HomeObj != nil {
		s.one(FromObject(f.HomeObj))
	}
	if f.Fields != nil {
		s.one(FromFunc(f.Fields))
	}
	if b := f.Bound; b != nil {
		s.one(b.Target)
		s.one(b.This)
		s.push(b.Args)
	}
	s.weak(f.weak, FromFunc(f))
}

// proto is the prototype of f, or nil if it has the one that all have.
func (f *Function) proto() *Object {
	if f.Props == nil {
		return nil
	}
	return f.Props.Proto
}

// Env counts the variables of a scope and of those around it.
func (s *Sizer) Env(e *Env) {
	for ; e != nil && s.first(reflect.ValueOf(e).Pointer(), envSize); e = e.Parent {
		s.Bytes += uint64(cap(e.Slots)) * valueSize
		s.push(e.Slots)
		for _, v := range e.Dyn {
			s.one(v)
		}
		if e.With != nil {
			s.one(*e.With)
		}
	}
}

func (s *Sizer) weak(t *weakTable, of Value) {
	if t == nil {
		return
	}
	if s.In != nil {
		if i := t.find(s.In.id); i >= 0 {
			s.Keyed(of, t.list[i].val)
		}
	}
	s.Bytes += uint64(cap(t.list)) * sizeOf[weakEntry]()
	for _, e := range t.list {
		if e.in.Value() != nil {
			s.one(e.val)
		}
	}
}
