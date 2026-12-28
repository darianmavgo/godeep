package v8

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// How the functions of modules stop, after V8's src/wasm/wasm-debug.cc and
// ExecuteWasmDebugBreaks: wasmbin's debug.go makes the copies that can.

// wasmDebug is what the store has for it.
type wasmDebug struct {
	host   string // the module of the engine's functions
	lives  []*wasmLive
	copies []*wasmCopy
	byName map[string]*wasmCopy
	at     *wasmStop // the function that has called the engine
}

// wasmStops is what an instance has whose functions can stop.
type wasmStops struct {
	*wasmbin.Stops
	id        uint32
	on, entry api.MutableGlobal
	copies    map[int]*wasmCopy
	ready     bool // the table has the engine's function
	broken    bool // something of it can't be had
}

// wasmCopy is the copy of a function that can stop.
type wasmCopy struct {
	*wasmbin.Copy
	live          *wasmLive
	fn            int // among the module's own
	mod           api.Module
	bits          []api.MutableGlobal
	active, saved api.MutableGlobal
	traps         api.MutableGlobal
	kept          map[int]api.Global
	calls         []wasmCall // of it that go on, but for the last
	set           *wasmCall  // the last, if saved is 0
}

// wasmCall is a call of a copy: its number, and what its values were when it called the next.
type wasmCall struct {
	id     uint32
	values map[int][2]uint64
}

// wasmStop is a call of a copy, and where in it.
type wasmStop struct {
	*wasmCopy
	id uint32
	at int
}

// smallWasm is the size of modules whose functions always go on in their copies while there is
// a Debugger, so that a script they have called can step out into them.
const smallWasm = 1 << 16

// wide is what a global of any type has.
func wide(g api.Global) [2]uint64 {
	if x, ok := g.(interface{ Get128() (lo, hi uint64) }); ok {
		lo, hi := x.Get128()
		return [2]uint64{lo, hi}
	}
	return [2]uint64{g.Get()}
}

func global(m api.Module, i int) api.Global { return m.ExportedGlobal(wasmbin.HiddenName(i)) }

func mutable(m api.Module, i int) api.MutableGlobal {
	g, _ := global(m, i).(api.MutableGlobal)
	return g
}

// debugWasm makes the functions of modules that the copies call.
func (iso *Isolate) debugWasm(ctx Ctx) (*wasmDebug, error) {
	w := iso.wasmStore()
	if w.debug != nil {
		return w.debug, nil
	}
	d := &wasmDebug{host: w.name(), byName: map[string]*wasmCopy{}}
	two := []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}
	hb := w.rt.NewHostModuleBuilder(d.host)
	for name, fn := range map[string]func(ctx Ctx, a, b uint32) error{
		"enter": func(ctx Ctx, live, fn uint32) error { iso.copyWasm(ctx, d.lives[live], int(fn)); return nil },
		"stop":  func(ctx Ctx, id, site uint32) error { return iso.wasmStopped(ctx, d.copies[id], int(site)) },
		"again": func(_ Ctx, id, _ uint32) error { d.copies[id].again(); return nil },
	} {
		hb.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, _ api.Module, stack []uint64) {
			defer func() {
				if r := recover(); r != nil {
					if r != errWasmThrow {
						w.panicked = r
					}
					panic(errWasmThrow)
				}
			}()
			if err := fn(ctx, uint32(stack[0]), uint32(stack[1])); err != nil {
				w.pending = err
				panic(errWasmThrow)
			}
		}), two, nil).Export(name)
	}
	if _, err := hb.Instantiate(ctx); err != nil {
		return nil, err
	}
	w.debug = d
	return d, nil
}

// stoppable has x, whose module has these stops, be one that can stop.
func (iso *Isolate) stoppable(ctx Ctx, x *wasmLive, mod api.Module, s *wasmbin.Stops) {
	d, err := iso.debugWasm(ctx)
	if err != nil {
		return
	}
	x.stops = &wasmStops{Stops: s, id: uint32(len(d.lives)), on: mutable(mod, int(s.On)), entry: mutable(mod, int(s.Entry)), copies: map[int]*wasmCopy{}}
	x.mod = mod
	d.lives = append(d.lives, x)
	if iso.dbg != nil {
		iso.dbg.tuneWasm()
	}
}

// tuneWasm says which modules run in copies, and whether those ask where they begin.
func (d *Debugger) tuneWasm() {
	w := d.iso.wasm
	if w == nil || w.debug == nil {
		return
	}
	open := d.iso.dbg == d
	entry := open && (d.step == StepInto || d.nextCall || d.asked || d.awaitedRuns)
	for _, x := range w.debug.lives {
		s := x.stops
		if s.broken {
			continue
		}
		first := open && d.scripts[x.src] != nil && slices.ContainsFunc(d.scripts[x.src].breaks, func(b *Breakpoint) bool { return b.first })
		on := open && (d.careful || first || len(x.src.Wasm.Raw) < smallWasm)
		if on && !s.ready {
			s.ready = true
			if _, err := w.side(d.iso.Context(), x, func(name string) []byte { return x.src.Wasm.Engine(s.Stops, "M", w.debug.host, name, s.id) }); err != nil {
				s.broken, on = true, false
			}
		}
		set(s.on, on)
		set(s.entry, entry || first)
	}
	for _, y := range w.debug.copies {
		set(y.traps, open && (d.Caught || d.Uncaught))
	}
}

func set(g api.MutableGlobal, on bool) {
	v := uint64(0)
	if on {
		v = 1
	}
	if g.Get() != v {
		g.Set(v)
	}
}

// side starts a module of the engine's own that uses the parts of x.
func (w *wasmStore) side(ctx Ctx, x *wasmLive, bin func(name string) []byte) (api.Module, error) {
	c, err := w.compile(ctx, bin(w.name()))
	if err != nil {
		return nil, err
	}
	return w.start(ctx, c, map[string]api.Module{"M": x.mod})
}

// copyWasm makes the copy of own function fn of x, which the module goes on in.
func (iso *Isolate) copyWasm(ctx Ctx, x *wasmLive, fn int) {
	w := iso.wasm
	id := len(w.debug.copies)
	for _, plain := range []bool{false, true} {
		var c *wasmbin.Copy
		var name string
		var err error
		mod, serr := w.side(ctx, x, func(n string) []byte {
			name = n
			if c, err = x.src.Wasm.CopyOf(x.stops.Stops, fn, "M", w.debug.host, n, uint32(id), plain); err != nil {
				return nil
			}
			return c.Bin
		})
		if err != nil || serr != nil {
			continue
		}
		y := &wasmCopy{Copy: c, live: x, fn: fn, mod: mod, active: mutable(mod, c.Active), saved: mutable(mod, c.Saved), traps: mutable(mod, c.Traps), kept: map[int]api.Global{}}
		c.Bin = nil
		for i := range len(c.Sites)/32 + 1 {
			y.bits = append(y.bits, mutable(mod, c.Bits+i))
		}
		for _, i := range c.Kept {
			y.kept[i] = global(mod, i)
		}
		w.debug.copies = append(w.debug.copies, y)
		w.debug.byName[name] = y
		x.stops.copies[fn] = y
		for _, i := range c.Refs {
			if g := mod.ExportedGlobal(wasmbin.RefName(int(i))); g != nil {
				if f := w.byFn[iso.wasmPart(x, wasmbin.Func, i, wasmbin.HiddenName(int(i))).Fn()]; f != nil {
					w.byRef[g.Get()] = f
				}
			}
		}
		if iso.dbg != nil {
			iso.dbg.setBits(y, false)
			set(y.traps, iso.dbg.Caught || iso.dbg.Uncaught)
		}
		return
	}
	x.stops.broken = true
	set(x.stops.on, false)
}

// setBits has y stop where there are breakpoints, or everywhere.
func (d *Debugger) setBits(y *wasmCopy, all bool) {
	bits := make([]uint32, len(y.bits))
	if s := d.scripts[y.live.src]; s != nil {
		for _, b := range s.breaks {
			if i, ok := slices.BinarySearch(y.Sites, b.At); ok && !b.first {
				bits[i/32] |= 1 << (i % 32)
			}
		}
	}
	for i, g := range y.bits {
		if all {
			bits[i] = 1<<32 - 1
		}
		if g.Get() != uint64(bits[i]) {
			g.Set(uint64(bits[i]))
		}
	}
}

// resetWasm is for when the breakpoints of a module have changed.
func (d *Debugger) resetWasm(s *Script) {
	if w := d.iso.wasm; w != nil && w.debug != nil {
		for _, y := range w.debug.copies {
			if y.live.src == s {
				d.setBits(y, slices.Contains(d.floodedWasm, y))
			}
		}
	}
	d.Tune()
	d.tuneWasm()
}

// again is told that y calls itself, before the values of the call that did are lost.
func (y *wasmCopy) again() {
	last := y.last(true)
	y.calls = append(slices.DeleteFunc(y.calls, func(c wasmCall) bool { return c.id >= last.id }), last)
}

// last is the last call that goes on.
func (y *wasmCopy) last(values bool) (c wasmCall) {
	if c.id = uint32(y.saved.Get()); c.id == 0 && y.set != nil {
		return *y.set
	}
	if values {
		c.values = y.values()
	}
	return c
}

func (y *wasmCopy) values() map[int][2]uint64 {
	m := make(map[int][2]uint64, len(y.kept))
	for i, g := range y.kept {
		m[i] = wide(g)
	}
	return m
}

// valuesOf are those of a call, or nil.
func (y *wasmCopy) valuesOf(id uint32) map[int][2]uint64 {
	if id == y.last(false).id {
		return y.last(true).values
	}
	for _, c := range y.calls {
		if c.id == id {
			return c.values
		}
	}
	return nil
}

// aside keeps what the copies know while a script runs that somebody has typed.
func (w *wasmStore) aside() (back func()) {
	type state struct {
		y     *wasmCopy
		last  wasmCall
		calls []wasmCall
	}
	var l []state
	for _, y := range w.debug.copies {
		if y.active.Get() > 0 {
			l = append(l, state{y, y.last(true), slices.Clone(y.calls)})
		}
	}
	return func() {
		for _, s := range l {
			s.y.calls, s.y.set = s.calls, &s.last
			s.y.saved.Set(0)
		}
	}
}

// settle is for after a trap, which copies are not told of: runs still go on.
func (w *wasmStore) settle(runs []wasmRun) {
	n := map[*wasmCopy]uint64{}
	for _, r := range runs {
		for _, f := range r.frames() {
			if y := w.debug.byName[f.Module]; y != nil {
				n[y]++
			}
		}
	}
	for _, y := range w.debug.copies {
		if y.active.Get() != n[y] {
			y.active.Set(n[y])
		}
	}
}

func (r *wasmRun) frames() []experimental.Frame {
	k, _ := r.call.(experimental.Walker)
	switch {
	case k == nil:
		return nil
	case r.over:
		return k.Trapped()
	}
	return k.Frames()
}

// atReturn is IsAtReturn.
func (p *wasmStop) atReturn() bool {
	m := p.live.src.Wasm
	return m.Raw[p.at] == 0x0f || p.at == m.Inspect().Bodies[p.fn].To-1
}

func (d *Debugger) ignoredWasm(y *wasmCopy) bool {
	if d.On.Ignored == nil {
		return false
	}
	b := y.live.src.Wasm.Inspect().Bodies[y.fn]
	return d.On.Ignored(y.live.src, Spot{Column: b.From}, Spot{Column: b.To})
}

// wasmStopped is Runtime_WasmDebugBreak.
func (iso *Isolate) wasmStopped(ctx Ctx, y *wasmCopy, site int) error {
	d := iso.dbg
	if d == nil || d.inside > 0 || iso.checks != nil {
		return nil
	}
	c, w := iso.top, iso.wasm
	at := &wasmStop{y, y.last(false).id, y.Sites[site]}
	was := w.debug.at
	w.debug.at = at
	defer func() { w.debug.at = was }()
	s := y.live.src

	pause := false
	x := d.script(s)
	for _, b := range slices.Clone(x.breaks) {
		if !b.first {
			continue
		}
		x.breaks = slices.DeleteFunc(x.breaks, func(o *Breakpoint) bool { return o == b })
		d.tuneWasm()
		if d.Off || d.On.Begins == nil {
			continue
		}
		after := d.halt(c, func() After { return d.On.Begins(ctx, b.ID) })
		if d.restart != nil && iso.dbg == d {
			return d.restarts()
		}
		switch after {
		case AfterNone:
			return iso.Check(ctx)
		case AfterPause:
			pause = true
		}
		if iso.dbg != d {
			return nil
		}
	}

	if d.guarded && site == 0 {
		last := d.step
		d.clearStepping()
		at.at = s.Wasm.Inspect().Bodies[y.fn].From
		if err := d.pause(ctx, c, &Pause{Why: ForAsked}, last); err != nil || iso.dbg != d {
			return err
		}
		at.at = y.Sites[site]
	}

	d.muted, d.mutedWasm = nil, nil
	var hit []int
	has := false
	if !d.Off {
		for _, b := range slices.Clone(x.breaks) {
			if b.At != at.at || b.first {
				continue
			}
			has = true
			if b.Condition == "" || d.holds(ctx, c, b.Condition) {
				hit = append(hit, b.ID)
			}
			if iso.dbg != d {
				return nil
			}
		}
	}
	mute := func() {
		if has && len(hit) == 0 && iso.dbg == d {
			d.mutedWasm = &wasmPlace{src: s, at: at.at}
		}
	}
	steps := d.step == StepInto || d.stepWasm != nil && d.stepWasm.wasmCopy == y && d.stepWasm.id == at.id
	asked := d.nextCall || d.awaitedRuns || d.asked
	ignored := (steps || asked && len(hit) == 0) && d.ignoredWasm(y)
	if len(hit) > 0 || pause || asked && !ignored {
		last, why := d.step, Reasons(0)
		if d.asked || pause {
			why = ForAsked
		}
		d.clearStepping()
		err := d.pause(ctx, c, &Pause{Hit: hit, Why: why}, last)
		mute()
		return err
	}
	if n := d.next; n != StepNone { // On.Begins wants a step
		d.next = StepNone
		d.prepare(c, n)
		return nil
	}
	if !steps || ignored {
		mute()
		return nil
	}
	step := d.step
	d.clearStepping()
	mute()
	if step != StepOut && d.On.Skips != nil && d.On.Skips(s, 0, at.at) {
		d.prepare(c, step)
		return nil
	}
	err := d.pause(ctx, c, &Pause{}, step)
	mute()
	return err
}

// trapped tells the Debugger of an error of the function that a script has called last, while
// what was running can still be looked at.
func (iso *Isolate) trapped(ctx Ctx, err error) error {
	d, w := iso.dbg, iso.wasm
	e, ok := err.(*ignition.JSException)
	if !ok || d == nil || d.inside > 0 || e.Told || len(w.runs) == 0 || !w.runs[len(w.runs)-1].over {
		return err
	}
	c := w.runs[len(w.runs)-1].c
	l := d.wasmStops(c)
	if len(l) == 0 || c != iso.top {
		return err
	}
	if w.debug != nil {
		was := w.debug.at
		w.debug.at = l[0]
		defer func() { w.debug.at = was }()
	}
	e.Told = true
	if m := d.mutedWasm; !(m != nil && l[0] != nil && m.src == l[0].live.src && m.at == l[0].at || l[0] == nil && d.mutesWasm(ctx, c)) {
		if err := d.exception(ctx, c, e, nil, false); err != nil {
			return err
		}
	}
	d.clearWasm()
	d.onThrow(c)
	return err
}

// mutesWasm is for a function that can't stop: whether there are only breakpoints whose
// conditions don't hold where it is.
func (d *Debugger) mutesWasm(ctx Ctx, c *ignition.CallInfo) bool {
	sites, _ := d.iso.wasmSites(c)
	x := d.scripts[sites[0].wasm.src]
	if x == nil {
		return false
	}
	has := false
	for _, b := range slices.Clone(x.breaks) {
		if b.At == sites[0].wasm.at && !b.first {
			if has = true; b.Condition == "" || d.holds(ctx, c, b.Condition) {
				return false
			}
		}
	}
	return has
}

// floodWasm is FloodWithBreakpoints: a step goes on in the call p.
func (d *Debugger) floodWasm(p *wasmStop) {
	d.stepWasm = p
	d.floodedWasm = append(d.floodedWasm, p.wasmCopy)
	d.setBits(p.wasmCopy, true)
}

func (d *Debugger) clearWasm() {
	l := d.floodedWasm
	d.floodedWasm, d.stepWasm = nil, nil
	for _, y := range l {
		d.setBits(y, false)
	}
}

// prepareWasm is PrepareStep for a function of a module that has stopped.
func (d *Debugger) prepareWasm(c *ignition.CallInfo, step Step) {
	var p *wasmStop
	if w := d.iso.wasm.debug; w != nil {
		p = w.at
	}
	d.step = step
	if p != nil && step != StepOut && !p.atReturn() {
		if step == StepOver {
			d.target = d.count(c)
		}
		d.floodWasm(p)
	} else if l := d.wasmStops(c); len(l) == 0 || !d.outTo(l[1:]) {
		d.stepOut(c)
	} else {
		d.target = d.count(c) - 1
	}
	d.Tune()
}

// outTo has a step stop in the first of these calls that can.
func (d *Debugger) outTo(l []*wasmStop) bool {
	for _, p := range l {
		if p != nil && !d.ignoredWasm(p.wasmCopy) {
			d.floodWasm(p)
			return true
		}
	}
	return false
}

// wasmStops are the calls of functions of modules in c; those that can't stop are nil.
func (d *Debugger) wasmStops(c *ignition.CallInfo) (l []*wasmStop) {
	sites, _ := d.iso.wasmSites(c)
	for _, s := range sites {
		l = append(l, s.wasm.stop)
	}
	return l
}

// setWasm is SetBreakpoint in a module.
func (d *Debugger) setWasm(s *Script, at int, condition string) *Breakpoint {
	x := s.Wasm.Inspect()
	i := slices.IndexFunc(x.Bodies, func(b wasmbin.Body) bool { return at >= b.From && at < b.To })
	if i < 0 {
		return nil
	}
	l := x.Breakable(i)
	n, _ := slices.BinarySearch(l, at)
	if n == len(l) {
		return nil
	}
	return d.addWasm(s, &Breakpoint{At: l[n], Condition: condition})
}

func (d *Debugger) addWasm(s *Script, b *Breakpoint) *Breakpoint {
	d.iso.numbers.breakpoint++
	b.ID, b.Script = d.iso.numbers.breakpoint, s
	x := d.script(s)
	x.breaks = append(x.breaks, b)
	d.resetWasm(s)
	return b
}

// values are the function's local variables, and what is on its stack.
func (p *wasmPlace) values() (locals, stack []wasmHeld) {
	if p.stop == nil {
		return nil, nil
	}
	m := p.stop.valuesOf(p.stop.id)
	if m == nil {
		return nil, nil
	}
	held := func(l []wasmbin.Value) (to []wasmHeld) {
		for _, v := range l {
			if v.Global >= 0 {
				to = append(to, wasmHeld{v.Type, m[v.Global]})
			} else {
				to = append(to, wasmHeld{t: v.Type})
			}
		}
		return to
	}
	return held(p.stop.Locals), held(p.stop.Stack(p.at, p.calls))
}

type wasmHeld struct {
	t wasmbin.ValType
	x [2]uint64
}

// held is a value for the tools.
func (in *Inspector) held(h wasmHeld) V {
	var v V
	switch h.t {
	case wasmbin.V128:
		var b [16]byte
		binary.LittleEndian.PutUint64(b[:], h.x[0])
		binary.LittleEndian.PutUint64(b[8:], h.x[1])
		u := func(i int) uint32 { return binary.LittleEndian.Uint32(b[4*i:]) }
		v = str(fmt.Sprintf("i32x4 0x%08X 0x%08X 0x%08X 0x%08X", u(0), u(1), u(2), u(3)))
	default:
		var err error
		if v, err = in.fromWasm(in.Context(), h.t, h.x[0]); err != nil {
			v = value.Undefined()
		}
	}
	return in.wasmValue(h.t, v)
}

// own are the objects with the function's local variables and its stack, or none if it can't
// tell.
func (p *wasmPlace) own(in *Inspector) (locals, stack V, ok bool) {
	l, s := p.values()
	if p.stop == nil || l == nil && len(p.stop.Locals) > 0 {
		return V{}, V{}, false
	}
	x := p.src.Wasm.Inspect()
	a, b := in.wasmNamed("Locals"), value.NewObject(in.shapes, nil)
	for i, h := range l {
		v := in.held(h)
		if name := x.Local(p.fn, uint32(i)); !a.HasOwn(name) {
			a.Define(name, v, value.Enumerable)
		}
		a.Define(strconv.Itoa(i), v, 0)
	}
	for i, h := range s {
		b.Define(strconv.Itoa(i), in.held(h), value.Enumerable)
	}
	return value.FromObject(a), value.FromObject(b), true
}
