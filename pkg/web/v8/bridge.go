package v8

import (
	"context"
	"errors"
	"sync"
	"weak"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Bridge lets the scripts of two Isolates use each other's objects, as those
// of pages of one origin in each other's frames do. An object that goes over
// it is stood for by one that does everything to the original, in the Isolate
// of that. The two have to run on one goroutine.
type Bridge struct {
	iso  [2]*Isolate
	have [2]map[V]standIn // what stands in one of them for objects of the other
	syms [2]map[*value.Symbol]*value.Symbol
	due  [2]bool // its microtasks are to run after the other's
	gone bool

	// Arg, if set, may put another object of the Isolate to in the place of v,
	// an argument that a script of the other one calls f of to with.
	Arg func(ctx context.Context, to int, f, v V) (V, bool)

	// Lend, if set, may give a function of the other Isolate to call in the
	// place of f of home, which a script calls on this, an object of its own.
	Lend func(home int, f, this V) (V, bool)

	// Same, if set, may give the function of the other Isolate that does there what
	// f of home does.
	Same func(home int, f V) (V, bool)

	// Window, if set, gives what the scripts of the Isolate to have for the
	// window number tag of the tab, which v stands for; see Front.Tag.
	Window func(to, tag int, v V) V

	ids   [2]map[uint64]V // the objects that something stands for
	count uint64
	dead  *graves
}

// graves are the numbers of the stand-ins that have been collected. What the
// garbage collector calls holds on to these alone, for anything of the Bridge
// would keep both Isolates.
type graves struct {
	mu  sync.Mutex
	ids [2][]uint64
}

func (g *graves) add(to int, id uint64) {
	g.mu.Lock()
	g.ids[to] = append(g.ids[to], id)
	g.mu.Unlock()
}

// standIn is one that Pair has made, or a weak pointer to one.
type standIn struct {
	fixed V
	made  weak.Pointer[value.Object]
}

// NewBridge connects two Isolates, which are called 0 and 1.
func NewBridge(a, b *Isolate) *Bridge {
	br := &Bridge{iso: [2]*Isolate{a, b}, dead: &graves{}}
	for i := range br.have {
		br.ids[i] = map[uint64]V{}
		br.have[i], br.syms[i] = map[V]standIn{}, map[*value.Symbol]*value.Symbol{}
	}
	return br
}

// Close cuts the two off from each other.
func (b *Bridge) Close() {
	b.gone, b.have, b.ids = true, [2]map[V]standIn{{}, {}}, [2]map[uint64]V{{}, {}}
}

// Pair makes x of the Isolate to what stands there for v of the other one.
func (b *Bridge) Pair(to int, x, v V) {
	b.have[to][v] = standIn{fixed: x}
	b.have[1-to][x] = standIn{fixed: v}
}

// Into is v, which belongs to the other Isolate, as the Isolate to sees it.
func (b *Bridge) Into(to int, v V) V {
	if v.Kind() == value.KindSymbol {
		return value.FromSymbol(b.symbol(to, v.Sym()))
	}
	if !v.IsObject() {
		return v
	}
	if v.Kind() == value.KindObject {
		if p := v.Obj().ProxyData(); p != nil {
			if f, _ := p.Far.(*far); f != nil && f.b == b && f.home == to {
				return f.real
			}
		}
	}
	b.forget(to)
	if s, ok := b.have[to][v]; ok {
		if s.fixed.IsObject() {
			return s.fixed
		}
		if o := s.made.Value(); o != nil {
			return b.window(to, v, value.FromObject(o))
		}
	}
	made := b.StandIn(to, v)
	if !b.gone {
		b.have[to][v] = standIn{made: weak.Make(made.Obj())}
		b.count++
		id, dead := b.count, b.dead
		b.ids[to][id] = v
		value.OnCollect(made, func() { dead.add(to, id) })
	}
	return b.window(to, v, made)
}

func (b *Bridge) window(to int, v, made V) V {
	if b.Window != nil && !b.gone {
		if f := FrontOf(v); f != nil && f.Tag != 0 {
			return b.Window(to, f.Tag, made)
		}
	}
	return made
}

// realOf is the object that v stands for, and the Isolate that has it.
func (iso *Isolate) realOf(v V) (V, *Isolate) {
	for range 8 {
		if v.Kind() != value.KindObject {
			break
		}
		p := v.Obj().ProxyData()
		if p == nil {
			break
		}
		switch f := p.Far.(type) {
		case *far:
			v, iso = f.real, f.b.iso[f.home]
			continue
		case *Front:
			v = f.at
			continue
		}
		break
	}
	return v, iso
}

// Thrown is err for the one who reports it: an error of another page's is
// that, and not the object that stands for it here.
func (iso *Isolate) Thrown(err error) (error, *Isolate) {
	var je *ignition.JSException
	if errors.As(err, &je) {
		if v, home := iso.realOf(je.Val); v != je.Val {
			return &ignition.JSException{Val: v}, home
		}
	}
	return err, iso
}

// callOn calls f, which a script has taken from somewhere, on this. A built-in of
// this page only knows objects of its own: one that this stands for is for the
// same built-in of the page that has it.
func (iso *Isolate) callOn(ctx Ctx, f, this V, args []V) (V, error) {
	at := this
	if w := FrontOf(at); w != nil {
		var err error
		if at, err = w.real(ctx); err != nil {
			return value.Undefined(), err
		}
	}
	if at.Kind() == value.KindObject && f.Kind() == value.KindFunction {
		if p := at.Obj().ProxyData(); p != nil {
			if o, _ := p.Far.(*far); o != nil && o.b.Same != nil && !o.b.gone && o.b.iso[1-o.home] == iso {
				if own, ok := o.b.Same(1-o.home, f); ok {
					f = o.b.Into(1-o.home, own)
				}
			}
		}
	}
	return iso.Call(ctx, f, this, args)
}

// StandIn makes another object that stands in the Isolate to for v of the other
// one. Scripts are to see the one that Into gives.
func (b *Bridge) StandIn(to int, v V) V {
	iso := b.iso[to]
	o := iso.newObj(nil)
	o.Exotic = true
	target := value.FromObject(iso.newObj(iso.objProto))
	if v.Kind() == value.KindArray { // for Array.isArray
		target = iso.array(nil)
	}
	o.Data = &value.JSProxy{Target: target, Handler: target, Callable: v.IsCallable(), Ctor: v.IsConstructor(), Far: &far{b, 1 - to, v}}
	return value.FromObject(o)
}

// Real is the object of the other Isolate that v stands for in the Isolate to.
func (b *Bridge) Real(to int, v V) (V, bool) {
	if v.Kind() == value.KindObject {
		if p := v.Obj().ProxyData(); p != nil {
			if f, _ := p.Far.(*far); f != nil && f.b == b && f.home != to {
				return f.real, true
			}
		}
	}
	return v, false
}

// forget lets go of what nothing stands for any more.
func (b *Bridge) forget(to int) {
	b.dead.mu.Lock()
	ids := b.dead.ids[to]
	b.dead.ids[to] = nil
	b.dead.mu.Unlock()
	for _, id := range ids {
		v := b.ids[to][id]
		delete(b.ids[to], id)
		if s, ok := b.have[to][v]; ok && !s.fixed.IsObject() && s.made.Value() == nil {
			delete(b.have[to], v)
		}
	}
}

func (b *Bridge) symbol(to int, s *value.Symbol) *value.Symbol {
	for _, k := range value.WellKnownSymbols {
		if k == s {
			return s
		}
	}
	if t := b.syms[to][s]; t != nil {
		return t
	}
	iso := b.iso[to]
	var t *value.Symbol
	if s.Registered {
		t = iso.symFor[s.Desc]
	}
	if t == nil {
		iso.symbolID++
		t = &value.Symbol{ID: iso.symbolID, NoDesc: s.NoDesc, Desc: s.Desc, Registered: s.Registered, Key: value.SymbolKeyPrefix + indexKey(int(iso.symbolID))}
		if s.Registered {
			iso.symFor[s.Desc] = t
		}
	}
	b.syms[to][s], b.syms[1-to][t] = t, s
	return t
}

func (b *Bridge) key(to int, k string) string {
	if !value.IsSymbolKey(k) {
		return k
	}
	s := b.iso[1-to].shapes.Symbols[k]
	if s == nil { // a well-known one
		return k
	}
	t := b.symbol(to, s)
	b.iso[to].shapes.Symbols[t.Key] = t
	return t.Key
}

func (b *Bridge) desc(to int, d Desc) Desc {
	d.Value, d.Get, d.Set = b.Into(to, d.Value), b.Into(to, d.Get), b.Into(to, d.Set)
	return d
}

// entry is where the scripts of another Isolate have come in.
type entry struct {
	from *Isolate
	up   *entry             // where scripts had come into that one, or nil
	at   *ignition.CallInfo // what ran there
	base *ignition.CallInfo // and here
}

// Asks is the Isolate whose page's script has the host's own do what they do now:
// iso, or another one that has set or called something of it directly.
func (iso *Isolate) Asks() *Isolate {
	for at, c, e := iso, iso.top, iso.came; ; at, c, e = e.from, e.at, e.up {
		for ; c != nil && (e == nil || c != e.base); c = c.Up {
			if b, ok := c.Fn.Bytecode.(*ignition.BytecodeArray); ok && !b.Internal() {
				return at
			}
		}
		if e == nil {
			return at
		}
	}
}

// Desc describes a property.
type Desc = ignition.Desc

// far is an object of the Isolate home, as the other one sees it.
type far struct {
	b    *Bridge
	home int
	real V
}

// over does something in the Isolate that the object is of. What a script
// throws there is thrown here.
func (f *far) over(ctx Ctx, do func(home *Isolate) error) error {
	b := f.b
	here, home := b.iso[1-f.home], b.iso[f.home]
	if b.gone {
		return here.typeError("The object belongs to a frame that is gone")
	}
	if err := here.Descend(); err != nil {
		return err
	}
	defer here.Ascend()
	first := home.depth == 0
	was := home.came
	home.came = &entry{from: here, up: here.came, at: here.top, base: home.top}
	home.visits++
	defer here.stepsTo(home)()
	defer func() { home.visits, home.came = home.visits-1, was }()
	err := func() (err error) {
		if first {
			defer home.contain(0, &err)
		}
		return do(home)
	}()
	if first && len(home.microtasks) > 0 && !b.due[f.home] {
		b.due[f.home] = true
		here.EnqueueMicrotask(func(ctx Ctx) {
			if b.due[f.home] = false; !b.gone {
				_ = home.DrainMicrotasks(ctx)
			}
		})
	}
	if e, ok := err.(*ignition.JSException); ok {
		return &ignition.JSException{Val: b.Into(1-f.home, e.Val)}
	}
	return err
}

func (f *far) Get(ctx Ctx, key string, recv V) (v V, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		v, err = ignition.Get(ctx, h, f.real, f.b.key(f.home, key), f.b.Into(f.home, recv))
		return
	})
	return f.b.Into(1-f.home, v), err
}

func (f *far) Set(ctx Ctx, key string, val, recv V) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.Set(ctx, h, f.real, f.b.key(f.home, key), f.b.Into(f.home, val), f.b.Into(f.home, recv))
		return
	})
	return
}

func (f *far) Has(ctx Ctx, key string) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.Has(ctx, h, f.real, f.b.key(f.home, key))
		return
	})
	return
}

func (f *far) Delete(ctx Ctx, key string) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.Delete(ctx, h, f.real, f.b.key(f.home, key))
		return
	})
	return
}

func (f *far) GetOwn(ctx Ctx, key string) (d *Desc, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		d, err = ignition.GetOwn(ctx, h, f.real, f.b.key(f.home, key))
		return
	})
	if d != nil {
		c := f.b.desc(1-f.home, *d)
		d = &c
	}
	return
}

func (f *far) Define(ctx Ctx, key string, d Desc) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.DefineOwn(ctx, h, f.real, f.b.key(f.home, key), f.b.desc(f.home, d))
		return
	})
	return
}

func (f *far) OwnKeys(ctx Ctx) (keys []string, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		keys, err = ignition.OwnKeys(ctx, h, f.real)
		return
	})
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = f.b.key(1-f.home, k)
	}
	return out, err
}

func (f *far) Proto(ctx Ctx) (v V, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		v, err = ignition.GetProto(ctx, h, f.real)
		return
	})
	return f.b.Into(1-f.home, v), err
}

func (f *far) SetProto(ctx Ctx, p V) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.SetProto(ctx, h, f.real, f.b.Into(f.home, p))
		return
	})
	return
}

func (f *far) IsExtensible(ctx Ctx) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.IsExtensible(ctx, h, f.real)
		return
	})
	return
}

func (f *far) PreventExtensions(ctx Ctx) (ok bool, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		ok, err = ignition.PreventExtensions(ctx, h, f.real)
		return
	})
	return
}

func (f *far) args(ctx Ctx, l []V) []V {
	out := make([]V, len(l))
	for i, v := range l {
		if f.b.Arg != nil && v.Kind() == value.KindObject {
			if x, ok := f.b.Arg(ctx, f.home, f.real, v); ok {
				out[i] = x
				continue
			}
		}
		out[i] = f.b.Into(f.home, v)
	}
	return out
}

func (f *far) Call(ctx Ctx, this V, args []V) (v V, err error) {
	if b := f.b; b.Lend != nil && !b.gone {
		if own, ok := b.Lend(f.home, f.real, this); ok {
			return b.iso[1-f.home].Call(ctx, own, this, args)
		}
	}
	err = f.over(ctx, func(h *Isolate) (err error) {
		v, err = h.Call(ctx, f.real, f.b.Into(f.home, this), f.args(ctx, args))
		return
	})
	return f.b.Into(1-f.home, v), err
}

func (f *far) Construct(ctx Ctx, args []V, newTarget V) (v V, err error) {
	err = f.over(ctx, func(h *Isolate) (err error) {
		v, err = h.Construct(ctx, f.real, f.args(ctx, args), f.b.Into(f.home, newTarget))
		return
	})
	return f.b.Into(1-f.home, v), err
}

// Front stands for one object after another: the window of a frame, which a
// script may keep while the frame goes from page to page.
type Front struct {
	iso  *Isolate
	self V
	at   V
	over *value.Object // its properties come before those of what it stands for
	Tag  int           // the number of the window in its tab, or 0
	wake V             // see Rest
}

// NewFront makes an object that stands for at.
func (iso *Isolate) NewFront(at V, over *value.Object) (V, *Front) {
	o := iso.newObj(nil)
	o.Exotic = true
	target := value.FromObject(iso.newObj(iso.objProto))
	f := &Front{iso: iso, at: at, over: over}
	o.Data = &value.JSProxy{Target: target, Handler: target, Far: f}
	f.self = value.FromObject(o)
	return f.self, f
}

// FrontOf is the Front that v is, or nil.
func FrontOf(v V) *Front {
	if v.Kind() != value.KindObject {
		return nil
	}
	p := v.Obj().ProxyData()
	if p == nil {
		return nil
	}
	f, _ := p.Far.(*Front)
	return f
}

// behind is what v stands for, if it is a Front or an object of another page.
func behind(v V) V {
	for range 8 {
		if v.Kind() != value.KindObject || v.Obj().ProxyData() == nil {
			break
		}
		switch f := v.Obj().ProxyData().Far.(type) {
		case *far:
			v = f.real
		case *Front:
			v = f.at
		default:
			return v
		}
	}
	return v
}

// Aim makes it stand for at.
func (f *Front) Aim(at V) { f.at, f.wake = at, value.Undefined() }

// Rest makes it stand for at, a plain object with the little that can be told
// without what it is to stand for. The function wake is called when a script
// wants more, and aims it.
func (f *Front) Rest(at, wake V) { f.at, f.wake = at, wake }

// Rests reports whether no script has wanted more yet.
func (f *Front) Rests() bool { return f.wake.IsCallable() }

// real is what it stands for.
func (f *Front) real(ctx Ctx) (V, error) {
	if f.wake.IsCallable() {
		wake := f.wake
		f.wake = value.Undefined()
		if _, err := f.iso.Call(ctx, wake, value.Undefined(), nil); err != nil {
			return f.at, err
		}
	}
	return f.at, nil
}

func (f *Front) recv(v V) V {
	if v == f.self {
		return f.at
	}
	return v
}

func (f *Front) Get(ctx Ctx, key string, recv V) (V, error) {
	if f.over != nil {
		if v, ok := f.over.Get(key); ok {
			return v, nil
		}
	}
	if f.wake.IsCallable() && f.at.Obj().HasOwn(key) {
		return ignition.Get(ctx, f.iso, f.at, key, f.at)
	}
	at, err := f.real(ctx)
	if err != nil {
		return value.Undefined(), err
	}
	v, err := ignition.Get(ctx, f.iso, at, key, f.recv(recv))
	if in := f.iso.realm(); in != nil && (key == "parent" || key == "top") && v.Kind() == value.KindObject && v.Obj() == f.iso.shapes.Main.State.(*realmState).global {
		return value.FromObject(f.iso.global), err // a frame has the window of the world that asks above it
	}
	return v, err
}

func (f *Front) Set(ctx Ctx, key string, val, recv V) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.Set(ctx, f.iso, at, key, val, f.recv(recv))
}

func (f *Front) Has(ctx Ctx, key string) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.Has(ctx, f.iso, at, key)
}

func (f *Front) Delete(ctx Ctx, key string) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.Delete(ctx, f.iso, at, key)
}

func (f *Front) GetOwn(ctx Ctx, key string) (*Desc, error) {
	at, err := f.real(ctx)
	if err != nil {
		return nil, err
	}
	return ignition.GetOwn(ctx, f.iso, at, key)
}

func (f *Front) Define(ctx Ctx, key string, d Desc) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.DefineOwn(ctx, f.iso, at, key, d)
}

func (f *Front) OwnKeys(ctx Ctx) ([]string, error) {
	at, err := f.real(ctx)
	if err != nil {
		return nil, err
	}
	return ignition.OwnKeys(ctx, f.iso, at)
}

func (f *Front) Proto(ctx Ctx) (V, error) {
	at, err := f.real(ctx)
	if err != nil {
		return value.Undefined(), err
	}
	return ignition.GetProto(ctx, f.iso, at)
}

func (f *Front) SetProto(ctx Ctx, p V) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.SetProto(ctx, f.iso, at, p)
}

func (f *Front) IsExtensible(ctx Ctx) (bool, error) {
	return ignition.IsExtensible(ctx, f.iso, f.at)
}

func (f *Front) PreventExtensions(ctx Ctx) (bool, error) {
	at, err := f.real(ctx)
	if err != nil {
		return false, err
	}
	return ignition.PreventExtensions(ctx, f.iso, at)
}

func (f *Front) Call(ctx Ctx, this V, args []V) (V, error) {
	return f.iso.Call(ctx, f.at, this, args)
}

func (f *Front) Construct(ctx Ctx, args []V, newTarget V) (V, error) {
	return f.iso.Construct(ctx, f.at, args, newTarget)
}

// IsFar reports whether v stands for an object of another Isolate.
func IsFar(v V) bool {
	if v.Kind() != value.KindObject {
		return false
	}
	p := v.Obj().ProxyData()
	if p == nil {
		return false
	}
	switch f := p.Far.(type) {
	case *far:
		return true
	case *Front:
		return IsFar(f.at)
	}
	return false
}

// ForHome is the Isolate that at, of another page's scripts, belongs to, and v
// as that one sees it. It is nil if at is one of this Isolate.
func (iso *Isolate) ForHome(at, v V) (home *Isolate, _ V) {
	for range 8 {
		if at.Kind() != value.KindObject || at.Obj().ProxyData() == nil {
			break
		}
		switch f := at.Obj().ProxyData().Far.(type) {
		case *far:
			home, v, at = f.b.iso[f.home], f.b.Into(f.home, v), f.real // which may be of a third page
			continue
		case *Front:
			at = f.at
			continue
		}
		break
	}
	return home, v
}
