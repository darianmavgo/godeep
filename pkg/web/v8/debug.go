package v8

import (
	"math"
	"slices"
	"sort"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// The debugger's part of the engine, after V8's src/debug/debug.cc: the names of its
// functions are in the comments. A place where code is to stop has another
// instruction there, so code without one runs as ever; while there is one, or a step
// goes on, functions aren't optimized.

// Step is how to go on.
type Step int8

const (
	StepNone Step = iota - 1
	StepOut
	StepOver
	StepInto
)

// Reasons are why a script stops, other than breakpoints.
type Reasons uint8

const (
	ForStatement Reasons = 1 << iota // debugger
	ForStep
	ForAsked // PauseNext or PauseNow
	ForException
	ForRejection // in a promise
	ForAssert
)

// Pause is a script that has stopped.
type Pause struct {
	Hit       []int // breakpoints
	Why       Reasons
	Exception V
	Uncaught  bool
}

// Debugged is told of what happens. All of it is on the script's goroutine.
type Debugged struct {
	// Paused returns when the script is to go on.
	Paused func(ctx Ctx, p *Pause)
	// Compiled is a new script.
	Compiled func(s *Script)
	// Failed is one with a mistake, that will never run.
	Failed func(s *Script)
	// Refused is the error of a breakpoint's condition. It may be nil.
	Refused func(err error)
	// Skips reports whether steps don't stop at a place, and Ignored whether they
	// don't stop anywhere in a function. Both may be nil.
	Skips   func(s *Script, line, column int) bool
	Ignored func(s *Script, from, to Spot) bool
	// Enters reports whether a step over a call stops in the function after all.
	Enters func(s *Script, from, to Spot) bool
	// Begins is told of a breakpoint that SetFirst has set, and says what comes next.
	Begins func(ctx Ctx, id int) After
}

// After is how a script goes on that has stopped at its beginning.
type After uint8

const (
	AfterBreaks After = iota // stop if there is another breakpoint
	AfterNone                // don't stop
	AfterPause               // stop
)

// Spot is a line and a column in a script, from 0.
type Spot struct{ Line, Column int }

// Before reports whether p comes before q.
func (p Spot) Before(q Spot) bool {
	return p.Line < q.Line || p.Line == q.Line && p.Column < q.Column
}

// Breakpoint is one that is set.
type Breakpoint struct {
	ID        int
	Script    *Script
	At        int
	Condition string
	first     bool
	in        *ignition.DebugInfo
	pcs       []int
}

// BreakAt is a place where a breakpoint can be.
type BreakAt struct {
	Spot
	Kind ignition.BreakKind
}

type debugScript struct {
	info   *ignition.DebugInfo
	failed bool
	found  map[*ignition.BytecodeArray]*ignition.DebugInfo
	ignore map[*ignition.DebugInfo]bool
	breaks []*Breakpoint
}

// Debugger is what an Isolate has while somebody debugs its scripts.
type Debugger struct {
	// Owner is for who uses it.
	Owner    any
	On       Debugged
	Caught   bool // stop at exceptions that a script catches
	Uncaught bool
	// Off turns all breakpoints and debugger statements off.
	Off bool

	iso     *Isolate
	cfg     TierConfig
	careful bool
	guarded bool // asked is for the next stack check of a module's function
	scripts map[*Script]*debugScript
	natives map[*value.Function]*stopped
	inside  int // the debugger runs something itself
	quiet   int // see Quietly
	next    Step
	enters  bool // a step over calls asks On.Enters
	restart *ignition.CallInfo
	at      *ignition.CallInfo // the innermost function of the page that has stopped, or nil

	// thread_local_ of V8's.
	step         Step
	target       int
	lastCount    int
	lastStmt     int
	lastPC       int
	toReturn     bool
	muted        *ignition.DebugInfo
	mutedWasm    *wasmPlace
	stepWasm     *wasmStop // the call that a step goes on in
	floodedWasm  []*wasmCopy
	mutedAt      int
	ignoreInto   *value.Function
	nextCall     bool
	intoTask     bool  // m_pauseOnAsyncCall
	awaited      *Task // to stop in
	awaitedRuns  bool
	asked        bool
	flooded      []*ignition.BytecodeArray
	suspended    *ignition.CallInfo
	suspendedFor *value.JSPromise
	functions    []counted // see Number

	// outer has the promises that others have been resolved to, until those are told of it by
	// a job (promise_handled_by_symbol).
	outer map[*value.JSPromise]*value.JSPromise
}

// Debug makes the scripts of iso ones that can be debugged, or returns what does.
func (iso *Isolate) Debug() *Debugger {
	if iso.dbg == nil {
		d := &Debugger{iso: iso, cfg: iso.cfg, scripts: map[*Script]*debugScript{}, step: StepNone, next: StepNone}
		d.clearStepping()
		iso.dbg = d
		iso.listen()
		iso.tellChains()
		iso.cfg.SparkplugThreshold = 0 // every function gets a copy of its code
	}
	return iso.dbg
}

// Debugging is the Debugger there is, or nil.
func (iso *Isolate) Debugging() *Debugger { return iso.dbg }

// Close ends it all.
func (d *Debugger) Close() {
	d.clearStepping()
	for ba := range d.stops() {
		ba.Restore()
	}
	l := d.scripts
	d.scripts = nil
	d.offNative(0)
	if d.iso.dbg == d {
		d.iso.dbg, d.iso.cfg = nil, d.cfg
		for s := range l {
			if s.Wasm != nil {
				d.resetWasm(s)
			}
		}
		d.tuneWasm()
		d.iso.listen()
		d.iso.tellChains()
	}
}

func (d *Debugger) stops() map[*ignition.BytecodeArray]bool {
	m := map[*ignition.BytecodeArray]bool{}
	for _, s := range d.scripts {
		for ba := range s.found {
			m[ba] = true
		}
	}
	return m
}

// Still ends the step that is on its way: another page's script has stopped.
func (d *Debugger) Still() {
	if d.step != StepNone || d.asked || d.nextCall || len(d.flooded) > 0 {
		d.clearStepping()
		d.Tune()
	}
}

// stepsTo has a step into a call go on in home, whose function is called now, until that
// returns.
func (iso *Isolate) stepsTo(home *Isolate) func() {
	d, to := iso.dbg, home.dbg
	if d == nil || to == nil || d.step < StepInto || d.inside > 0 || to.step != StepNone {
		return func() {}
	}
	to.step = StepInto
	to.Tune()
	return func() {
		if d.step >= StepInto && to.step == StepInto {
			to.clearStepping()
			to.Tune()
		}
	}
}

// Tune has functions optimized or not, as is needed now.
func (d *Debugger) Tune() {
	defer d.tuneWasm()
	on := d.Caught || d.Uncaught || d.step != StepNone || d.nextCall || d.awaitedRuns || d.asked || d.suspended != nil || d.at != nil
	if !on && !d.Off {
		for _, s := range d.scripts {
			on = on || len(s.breaks) > 0
		}
		on = on || len(d.natives) > 0
	}
	if on == d.careful {
		return
	}
	d.careful = on
	c := &d.iso.cfg
	c.MaglevThreshold, c.TurboshaftThreshold = d.cfg.MaglevThreshold, d.cfg.TurboshaftThreshold
	if on {
		c.MaglevThreshold, c.TurboshaftThreshold = math.MaxInt, math.MaxInt
	}
}

func (d *Debugger) script(s *Script) *debugScript {
	x := d.scripts[s]
	if x == nil {
		x = &debugScript{found: map[*ignition.BytecodeArray]*ignition.DebugInfo{}, ignore: map[*ignition.DebugInfo]bool{}}
		d.scripts[s] = x
	}
	return x
}

func (d *Debugger) tree(s *Script) *ignition.DebugInfo {
	if s.Wasm != nil {
		return nil
	}
	x := d.script(s)
	if x.info == nil && !x.failed {
		if x.info = ignition.DebugScript(s); x.info == nil {
			x.failed = true
		} else {
			x.info.Prepare()
		}
	}
	return x.info
}

// info is what there is to know of ba, or nil. Once it is known, ba has its breakpoints.
func (d *Debugger) info(ba *ignition.BytecodeArray) *ignition.DebugInfo {
	if ba == nil || ba.Src() == nil || ba.Src().Internal {
		return nil
	}
	x := d.script(ba.Src())
	i, ok := x.found[ba]
	if !ok {
		if t := d.tree(ba.Src()); t != nil {
			i = t.Find(ba)
		}
		x.found[ba] = i
		d.apply(x, ba)
	}
	return i
}

func codeOf(c *ignition.CallInfo) *ignition.BytecodeArray {
	if c == nil || c.Fn == nil {
		return nil
	}
	ba, _ := c.Fn.Bytecode.(*ignition.BytecodeArray)
	return ba
}

// count is how many functions of scripts run (CurrentFrameCount).
func (d *Debugger) count(c *ignition.CallInfo) (n int) {
	for ; c != nil; c = c.Up {
		if codeOf(c) != nil {
			n++
		} else if d.iso.wasm != nil {
			l, _ := d.iso.wasmSites(c)
			n += len(l)
		}
	}
	return n
}

// ignored is IsBlackboxed.
func (d *Debugger) ignored(ba *ignition.BytecodeArray) bool {
	i := d.info(ba)
	if i == nil {
		return true
	}
	if d.On.Ignored == nil {
		return false
	}
	x := d.script(ba.Src())
	y, ok := x.ignore[i]
	if !ok {
		y = d.On.Ignored(ba.Src(), placeAt(ba.Src(), i.From), placeAt(ba.Src(), i.To))
		x.ignore[i] = y
	}
	return y
}

// ForgetIgnored is for when On.Ignored would say something else.
func (d *Debugger) ForgetIgnored() {
	for _, s := range d.scripts {
		clear(s.ignore)
	}
}

func placeAt(s *Script, at int) Spot {
	if s.Wasm != nil {
		return Spot{Column: at}
	}
	line, col := s.Own(max(0, min(at, len(s.Text))))
	return Spot{line - 1, col - 1}
}

// PlaceOf is the line and column of an offset in s.
func PlaceOf(s *Script, at int) Spot { return placeAt(s, at) }

// offsetOf is Script::GetSourceOffset. If clamp isn't set, places outside have none.
func offsetOf(s *Script, p Spot, clamp bool) (int, bool) {
	line, col := s.Start()
	if line, col = p.Line-line, p.Column-col; line != 0 {
		col = p.Column
	}
	if line < 0 {
		return 0, clamp
	}
	from := 0
	for i := 0; i < line; i++ {
		next := ast.LineEnd(s.Text, from)
		if next < 0 {
			return len(s.Text), clamp
		}
		from = next
	}
	if col < 0 {
		return from, clamp
	}
	to, last := ast.LineEnd(s.Text, from), false
	if to < 0 {
		to, last = len(s.Text), true
	} else {
		to--
		if to > from && s.Text[to] == '\n' && s.Text[to-1] == '\r' {
			to--
		}
	}
	text := s.Text[from:to]
	if n := value.UTF16Len(text); col > n {
		return to, clamp || !last
	}
	return from + len(value.UTF16Slice(text, 0, col)), true
}

// OffsetOf is where p is in the text of s, if it is there.
func OffsetOf(s *Script, p Spot) (int, bool) { return offsetOf(s, p, false) }

// --- Breakpoints ---

// innermost is FindInnermostContainingFunctionInfo.
func innermost(i *ignition.DebugInfo, at int) *ignition.DebugInfo {
	i.Prepare()
	for _, k := range i.Kids() {
		if k.To > k.Start && k.Start <= at && at < k.To {
			if x := innermost(k, at); x != k || !k.Part() {
				return x
			}
			break // V8 has one function for a static block and the class's other fields
		}
	}
	return i
}

func settable(i *ignition.DebugInfo) (l []ignition.Break) {
	i.Prepare()
	for _, b := range i.Breaks {
		if b.Kind != ignition.BreakSuspend && !(b.Kind == ignition.BreakReturn && i.Part()) {
			l = append(l, b)
		}
	}
	return l
}

// breakable is FindBreakablePosition.
func breakable(i *ignition.DebugInfo, at int) int {
	l := settable(i)
	for n, b := range l {
		if at <= b.At {
			for _, c := range l[n:] {
				if c.At == at {
					return at
				}
			}
			return b.At
		}
	}
	if len(l) == 0 && i.Part() {
		return -1
	}
	if len(l) == 0 {
		return i.From
	}
	return l[len(l)-1].At
}

// within are the functions in i that begin before to and end after from, i among them.
func within(i *ignition.DebugInfo, from, to int) (l []*ignition.DebugInfo) {
	i.Prepare()
	l = append(l, i)
	for _, k := range i.Kids() {
		if k.To > k.Start && k.Start < to && from <= k.To { // an arrow function returns there
			l = append(l, within(k, from, to)...)
		}
	}
	return l
}

// closest is FindClosestSharedFunctionInfoFromPosition: any function of the script
// (top) may have the place, also one around i.
func closest(top, i *ignition.DebugInfo, at int) *ignition.DebugInfo {
	best, found := breakable(i, at), i
	if best < at {
		best = i.To + 1
	}
	for _, k := range i.Kids() {
		if b := breakable(k, at); k.Part() && b >= at && b < best {
			best, found = b, k
		}
	}
	if best == at {
		return found
	}
	for _, k := range within(top, at, best) {
		if b := breakable(k, at); b >= at && b < best {
			best, found = b, k
		}
		if best == at {
			break
		}
	}
	return found
}

// SetBreakpoint sets one at p, or at the next place that can have one. It is nil if
// there is none.
func (d *Debugger) SetBreakpoint(s *Script, p Spot, condition string) *Breakpoint {
	if s.Wasm != nil {
		return d.setWasm(s, p.Column, condition)
	}
	at, ok := offsetOf(s, p, false)
	i := d.tree(s)
	if !ok || i == nil {
		return nil
	}
	i = closest(i, innermost(i, at), at)
	return d.set(s, i, breakable(i, at), condition)
}

// SetFunctionBreakpoint sets one where fn begins.
func (d *Debugger) SetFunctionBreakpoint(fn *value.Function, condition string) *Breakpoint {
	if w := d.iso.wasm; w != nil && w.byFn[fn] != nil {
		if x, i := w.lives[w.byFn[fn].id.module], int(w.byFn[fn].id.index); x != nil && i >= x.src.Wasm.Imported(wasmbin.Func) {
			return d.setWasm(x.src, x.src.Wasm.Inspect().Bodies[i-x.src.Wasm.Imported(wasmbin.Func)].From, condition)
		}
	}
	if foreign(fn) {
		return d.onNative(fn, condition)
	}
	i := d.info(fn.Bytecode.(*ignition.BytecodeArray))
	if i == nil {
		return nil
	}
	return d.set(fn.Bytecode.(*ignition.BytecodeArray).Src(), i, breakable(i, 0), condition)
}

func (d *Debugger) set(s *Script, i *ignition.DebugInfo, at int, condition string) *Breakpoint {
	d.iso.numbers.breakpoint++
	b := &Breakpoint{ID: d.iso.numbers.breakpoint, Script: s, At: at, Condition: condition, in: i}
	for _, x := range settable(i) {
		if x.At == at {
			b.pcs = append(b.pcs, x.PC)
			break
		}
	}
	x := d.script(s)
	x.breaks = append(x.breaks, b)
	for ba, f := range x.found {
		if f == i && ba.Compiled != nil {
			d.apply(x, ba)
		}
	}
	d.Tune()
	return b
}

// SetFirst sets one that On.Begins is told of, before the script s does anything.
func (d *Debugger) SetFirst(s *Script) *Breakpoint {
	if s.Wasm != nil {
		return d.addWasm(s, &Breakpoint{first: true})
	}
	i := d.tree(s)
	if i == nil || len(settable(i)) == 0 {
		return nil
	}
	b := d.set(s, i, settable(i)[0].At, "")
	b.first = true
	return b
}

// Spot is where the breakpoint is.
func (b *Breakpoint) Place() Spot { return placeAt(b.Script, b.At) }

// RemoveBreakpoint takes one away.
func (d *Debugger) RemoveBreakpoint(id int) {
	d.offNative(id)
	for _, x := range d.scripts {
		n := slices.IndexFunc(x.breaks, func(b *Breakpoint) bool { return b.ID == id })
		if n < 0 {
			continue
		}
		b := x.breaks[n]
		x.breaks = slices.Delete(x.breaks, n, n+1)
		if b.Script.Wasm != nil {
			d.resetWasm(b.Script)
			continue
		}
		for ba, f := range x.found {
			if f == b.in && ba.Stops && !slices.Contains(d.flooded, ba) {
				for _, pc := range b.pcs {
					ba.Stop(pc, false)
				}
				d.apply(x, ba)
			}
		}
	}
	d.Tune()
}

// apply puts the breakpoints into the code of ba.
func (d *Debugger) apply(x *debugScript, ba *ignition.BytecodeArray) {
	for _, b := range x.breaks {
		if d.info(ba) == b.in {
			ba.Instrument()
			for _, pc := range b.pcs {
				ba.Stop(pc, true)
			}
		}
	}
}

// Breakable are the places from one to another where breakpoints can be.
func (d *Debugger) Breakable(s *Script, from Spot, to *Spot, one bool) (l []BreakAt, ok bool) {
	if s.Wasm != nil {
		return breakableWasm(s.Wasm, from, to)
	}
	i := d.tree(s)
	if i == nil {
		return nil, false
	}
	a, ok := offsetOf(s, from, true)
	if !ok {
		return nil, true
	}
	z := len(s.Text) + 1
	if to != nil {
		z, _ = offsetOf(s, *to, true)
	}
	if a >= z {
		return nil, true
	}
	fns := []*ignition.DebugInfo{innermost(i, a)}
	if !one {
		fns = within(i, a, z)
	}
	type at struct {
		ignition.Break
		n int
	}
	var all []at
	for _, f := range fns {
		for _, b := range settable(f) {
			if a <= b.At && b.At < z {
				all = append(all, at{b, len(all)})
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].At < all[j].At })
	for _, b := range all {
		x := BreakAt{placeAt(s, b.At), b.Kind}
		if n := len(l); n > 0 && l[n-1].Spot == x.Spot {
			if l[n-1].Kind == ignition.BreakStatement {
				l[n-1] = x
			}
			continue
		}
		l = append(l, x)
	}
	return l, true
}

// --- While scripts run ---

// enter is told of each function that starts or goes on, before its code is looked at.
func (d *Debugger) enter(c *ignition.CallInfo) {
	ba := codeOf(c)
	if ba == nil || ba.Internal() {
		return
	}
	if ba.Fast == nil {
		d.iso.baseline(ba)
	}
	if x := d.scripts[ba.Src()]; x != nil && len(x.breaks) > 0 {
		d.info(ba)
	}
	d.resumed(c)
	// PrepareStepIn
	into := d.step >= StepInto || d.nextCall || d.awaitedRuns || d.asked
	if !into && !d.enters || d.inside > 0 || d.ignored(ba) || c.Fn == d.ignoreInto || !into && !d.enter1(ba) {
		return
	}
	d.ignoreInto = nil
	d.flood(ba, false)
}

// enter1 is ShouldEnterFunction.
func (d *Debugger) enter1(ba *ignition.BytecodeArray) bool {
	i := d.info(ba)
	if i == nil || d.On.Enters == nil {
		return false
	}
	return d.On.Enters(ba.Src(), placeAt(ba.Src(), i.Start), placeAt(ba.Src(), i.To))
}

// resumed is told that a function that waited goes on (PrepareStepInSuspendedGenerator).
func (d *Debugger) resumed(c *ignition.CallInfo) {
	if d.suspended == c && d.inside == 0 {
		d.step, d.suspended = StepInto, nil
		d.tuneWasm()
	}
}

func (d *Debugger) compiled(s *Script) {
	if d.On.Compiled != nil && !s.Internal {
		d.On.Compiled(s)
	}
}

// flood is FloodWithOneShot.
func (d *Debugger) flood(ba *ignition.BytecodeArray, returns bool) {
	if d.ignored(ba) {
		return
	}
	ba.Instrument()
	for _, b := range d.info(ba).Breaks {
		if !returns || b.Kind == ignition.BreakReturn || b.Kind == ignition.BreakSuspend {
			ba.Stop(b.PC, true)
		}
	}
	d.flooded = append(d.flooded, ba)
}

func (d *Debugger) clearFlood() {
	d.clearWasm()
	l := d.flooded
	d.flooded = nil
	for _, ba := range l {
		if ba.Stops {
			for _, b := range d.info(ba).Breaks {
				ba.Stop(b.PC, false)
			}
			d.apply(d.script(ba.Src()), ba)
		}
	}
}

func (d *Debugger) clearStepping() {
	d.clearFlood()
	d.muted, d.mutedWasm, d.enters = nil, nil, false
	d.step, d.lastStmt, d.lastPC, d.ignoreInto = StepNone, -1, -1, nil
	d.guarded = false
	d.toReturn, d.lastCount, d.target, d.nextCall, d.asked = false, -1, -1, false, false
}

// StepNext says how the script goes on after the pause.
func (d *Debugger) StepNext(s Step, enters bool) { d.next, d.enters = s, enters }

// PauseNext stops the script at the next statement that it runs.
func (d *Debugger) PauseNext(on bool) {
	d.asked = on
	d.Tune()
}

// StopAtCall stops at the first statement of the next function that is called.
func (d *Debugger) StopAtCall(on bool) {
	d.nextCall = on
	d.Tune()
}

// Again has the function of f run from its start once the script goes on.
func (d *Debugger) Again(f *DebugFrame) { d.restart = f.Call }

func (d *Debugger) isTarget(n int, ba *ignition.BytecodeArray) bool {
	switch d.step {
	case StepNone:
		return false
	case StepInto:
		return true
	}
	return n <= d.target || d.enters && d.enter1(ba)
}

func breakAt(i *ignition.DebugInfo, pc int) *ignition.Break {
	for n := range i.Breaks {
		if i.Breaks[n].PC == pc {
			return &i.Breaks[n]
		}
	}
	return nil
}

// Stopped is Debug::Break and, at a debugger statement, Debug::HandleDebugBreak.
func (iso *Isolate) Stopped(ctx Ctx, c *ignition.CallInfo, statement bool) error {
	if iso.checks != nil {
		return iso.checks.stopped(c)
	}
	d := iso.dbg
	if d == nil || d.inside > 0 {
		return nil
	}
	ba := codeOf(c)
	i := d.info(ba)
	if i == nil {
		return nil
	}
	if statement {
		if d.Off || d.ignored(ba) || d.muted == i && slices.ContainsFunc(i.Breaks, func(b ignition.Break) bool {
			return b.At == d.mutedAt && b.PC == c.PC
		}) {
			return nil
		}
		last := d.step
		d.clearStepping()
		return d.pause(ctx, c, &Pause{Why: ForStatement}, last)
	}
	b := breakAt(i, c.PC)
	if b == nil {
		return nil
	}
	d.muted, d.mutedWasm = nil, nil
	var hit []int
	has, pause := false, false
	if !d.Off {
		for _, x := range slices.Clone(d.script(ba.Src()).breaks) {
			if x.in != i || x.At != b.At || !slices.Contains(x.pcs, c.PC) {
				continue
			}
			if x.first {
				if d.On.Begins == nil {
					continue
				}
				after := d.halt(c, func() After { return d.On.Begins(ctx, x.ID) })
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
				continue
			}
			has = true
			if x.Condition == "" || d.holds(ctx, c, x.Condition) {
				hit = append(hit, x.ID)
			}
			if iso.dbg != d {
				return nil
			}
		}
	}
	why := Reasons(0)
	if b.Kind == ignition.BreakDebugger {
		why = ForStatement
	}
	mute := func() {
		if b.Kind == ignition.BreakDebugger && iso.dbg == d {
			d.muted, d.mutedAt = i, b.At
		}
	}
	if len(hit) > 0 || d.nextCall || d.awaitedRuns || d.asked || pause {
		last := d.step
		if d.asked || pause {
			why |= ForAsked
		}
		d.clearStepping()
		err := d.pause(ctx, c, &Pause{Hit: hit, Why: why}, last)
		mute()
		return err
	}
	if s := d.next; s != StepNone { // On.Begins wants a step
		d.next = StepNone
		d.prepare(c, s)
		return nil
	}
	step, enters, n := d.step, d.enters, d.count(c)
	if d.toReturn {
		if n > d.target {
			return nil
		}
		d.clearStepping()
		d.prepare(c, StepOut)
		return nil
	}
	if ba.Part && b.Kind == ignition.BreakReturn && step != StepNone { // on with what it is a part of
		d.clearStepping()
		d.prepare(c, StepOut)
		return nil
	}
	stop := false
	switch step {
	case StepNone:
		if has {
			d.muted, d.mutedAt = i, b.At
		}
		return nil
	case StepOut:
		if !d.isTarget(n, ba) {
			return nil
		}
		stop = true
	default:
		if step == StepOver && !d.isTarget(n, ba) {
			return nil
		}
		if b.Kind == ignition.BreakSuspend {
			d.clearStepping()
			if c.Initial() {
				d.prepare(c, StepOut)
			} else {
				d.suspended = c
			}
			d.Tune()
			return nil
		}
		stop = b.Kind == ignition.BreakReturn || n == d.lastCount && d.lastPC == c.PC ||
			n != d.lastCount || d.lastStmt != b.Of
	}
	d.clearStepping()
	if d.enters = enters; !stop {
		d.prepare(c, step)
		return nil
	}
	if b.Kind != ignition.BreakDebugger && step != StepOut && d.On.Skips != nil {
		if p := placeAt(ba.Src(), b.At); d.On.Skips(ba.Src(), p.Line, p.Column) {
			d.prepare(c, step)
			return nil
		}
	}
	d.enters = false
	err := d.pause(ctx, c, &Pause{Why: why}, step)
	mute()
	return err
}

// holds evaluates a breakpoint's condition.
func (d *Debugger) holds(ctx Ctx, c *ignition.CallInfo, condition string) bool {
	was := d.at
	d.at = c // for the place that an error gets
	d.inside++
	defer func() { d.at = was; d.inside-- }()
	var f *DebugFrame
	if codeOf(c) != nil {
		f = d.frame(c)
	} else if l := d.Frames(); len(l) > 0 { // of a module
		f = l[0]
	} else {
		return false
	}
	v, err := f.Eval(ctx, condition, nil)
	if err != nil && d.On.Refused != nil && d.iso.Check(ctx) == nil {
		d.On.Refused(err)
	}
	return err == nil && v.Truthy()
}

// allIgnored reports whether all that runs is of scripts that the client skips
// (Debug::AllFramesOnStackAreBlackboxed).
func (d *Debugger) allIgnored(c *ignition.CallInfo) bool {
	for ; c != nil; c = c.Up {
		if ba := codeOf(c); ba != nil && !ba.Internal() && !d.ignored(ba) {
			return false
		}
	}
	return true
}

// PauseNow stops the script that runs, if any (Debug::HandleDebugBreak).
func (d *Debugger) PauseNow(ctx Ctx, why Reasons) error {
	c := d.top()
	if c == nil || d.inside > 0 || d.allIgnored(c) {
		return nil
	}
	last := d.step
	d.clearStepping()
	return d.pause(ctx, c, &Pause{Why: why}, last)
}

// Quietly runs fn, whose exceptions stop nothing.
func (d *Debugger) Quietly(fn func()) {
	d.quiet++
	defer func() { d.quiet-- }()
	fn()
}

// Unbroken runs fn, in which nothing stops (DisableBreak).
func (d *Debugger) Unbroken(fn func()) {
	d.inside++
	defer func() { d.inside-- }()
	fn()
}

// CanPause reports whether a script of the page runs.
func (d *Debugger) CanPause() bool {
	if d.inside == 0 {
		for c := d.iso.top; c != nil; c = c.Up {
			if ba := codeOf(c); ba != nil && !ba.Internal() && !d.ignored(ba) {
				return true
			}
		}
	}
	return false
}

func (d *Debugger) top() *ignition.CallInfo {
	for c := d.iso.top; c != nil; c = c.Up {
		if ba := codeOf(c); ba != nil && !ba.Internal() {
			return c
		}
	}
	return nil
}

// halt has fn run while c is the function that has stopped.
func (d *Debugger) halt(c *ignition.CallInfo, fn func() After) After {
	was := d.at
	d.at = c
	d.inside++
	top, depth, slots, realm := d.iso.top, d.iso.depth, d.iso.slots, d.iso.realm()
	defer func() {
		d.iso.top, d.iso.depth, d.iso.slots = top, depth, slots
		d.iso.EnterRealm(realm)
		d.inside--
		d.at = was
	}()
	return fn()
}

func (d *Debugger) pause(ctx Ctx, c *ignition.CallInfo, p *Pause, last Step) error {
	if d.On.Paused == nil {
		return nil
	}
	if last != StepNone || d.awaitedRuns {
		p.Why |= ForStep
	}
	d.intoTask, d.awaited, d.awaitedRuns = false, nil, false
	d.next, d.restart = StepNone, nil
	d.Tune()
	d.halt(c, func() After { d.On.Paused(ctx, p); return AfterNone })
	if d.iso.dbg != d {
		return d.iso.Check(ctx)
	}
	next := d.next
	if d.next = StepNone; next != StepNone {
		d.prepare(c, next)
	}
	if d.restart != nil {
		return d.restarts()
	}
	d.Tune()
	return d.iso.Check(ctx)
}

// restarts has the function run again that Again has named, and stop where it begins.
func (d *Debugger) restarts() error {
	r := d.restart
	d.restart, d.next = nil, StepNone
	d.clearStepping()
	d.step = StepInto
	d.flood(codeOf(r), false)
	d.Tune()
	return &ignition.Restart{Call: r}
}

// prepare is PrepareStep for the function that has stopped.
func (d *Debugger) prepare(c *ignition.CallInfo, step Step) {
	if codeOf(c) == nil {
		d.prepareWasm(c, step)
		return
	}
	d.step = step
	n := d.count(c)
	ba := codeOf(c)
	i := d.info(ba)
	b := i.At(c.PC)
	atReturn, suspends := false, false
	if x := breakAt(i, c.PC); x != nil {
		atReturn, suspends = x.Kind == ignition.BreakReturn, x.Kind == ignition.BreakSuspend
	}
	if atReturn || suspends && step == StepOut {
		if step == StepOut {
			d.ignoreInto = c.Fn
		}
		step, d.step = StepOut, StepInto
	}
	if step == StepOver && d.ignored(ba) {
		step = StepOut
	}
	d.lastStmt, d.lastPC, d.lastCount, d.suspended = i.From, c.PC, n, nil
	if b != nil {
		d.lastStmt = b.Of
	}
	switch step {
	case StepOut:
		d.lastStmt, d.lastPC, d.lastCount = -1, -1, -1
		if !atReturn && !suspends && !d.ignored(ba) {
			d.target, d.toReturn = n, true
			d.flood(ba, true)
			break
		}
		if ba.IsAsync && !ba.IsGenerator && c.Promise != nil {
			w, ok := c.Promise.Waiter.(*ignition.CallInfo)
			if l, many := c.Promise.Waiter.(waiters); many && len(l) == 1 {
				w, ok = l[0].(*ignition.CallInfo)
			}
			if ok {
				d.clearStepping()
				d.suspended = w
				break
			}
		}
		d.stepOut(c)
	case StepOver:
		d.target = n
		d.flood(ba, false)
	case StepInto:
		d.flood(ba, false)
	}
	d.Tune()
}

// stepOut has a step stop in what has called c.
func (d *Debugger) stepOut(c *ignition.CallInfo) {
	w := walk{d.iso, c, d.iso.came}
	for w.up(); w.c != nil; w.up() {
		y, of := codeOf(w.c), w.iso.dbg
		if of == nil {
			continue
		}
		if y == nil {
			if of == d && d.outTo(d.wasmStops(w.c)) {
				d.target = d.count(w.c)
				return
			}
			continue
		}
		if _, _, plain := w.c.Frame(); !plain || of.ignored(y) {
			continue
		}
		if of != d { // the step goes on in the page that has called this one's scripts
			step := d.step
			d.clearStepping()
			of.clearStepping()
			of.step = step
		}
		of.flood(y, false)
		of.target = of.count(w.c)
		of.Tune()
		return
	}
}

// The kinds of Isolate::CatchType.
const (
	notCaught = iota
	caughtHere
	caughtByAwait
	caughtByPromise
)

// predict is PredictExceptionCatchAtFrame.
func (d *Debugger) predict(c *ignition.CallInfo) int {
	ba := codeOf(c)
	if ba == nil {
		if c.Fn != nil && c.Fn.Bound == nil {
			return d.promising(c.Fn)
		}
		return notCaught
	}
	if i := d.info(ba); i != nil && c.Handled() && i.Catches(c.Handlers()) {
		return caughtHere
	}
	if ba.IsAsync {
		return caughtByAwait
	}
	return notCaught
}

// promising tells the built-in functions that make an exception a rejection.
func (d *Debugger) promising(fn *value.Function) int {
	c := d.iso.promiseCtor
	if fn == c {
		return caughtByPromise
	}
	switch fn.Name {
	case "all", "allSettled", "any", "race", "try":
		if v, ok := c.Own(d.iso.shapes).Get(fn.Name); ok && v.Kind() == value.KindFunction && v.Fn() == fn {
			return caughtByPromise
		}
	}
	return notCaught
}

// catcher says whether an exception, or the rejection of p, will be caught, and whether
// there is a function to show (Isolate::WalkCallStackAndPromiseTree). kind is who gets
// it first (PredictExceptionCatcher).
func (d *Debugger) catcher(p *value.JSPromise, rejection bool) (caught bool, kind int, shown bool) {
	follow := p != nil && p.State == value.PromisePending && (len(p.Reactions) > 0 || d.outer[p] != nil)
	job := d.iso.jobPromise
	see := false
	for x := d.iso.top; x != nil; x = x.Up {
		ba := codeOf(x)
		if ba != nil && ba.Internal() {
			if x.Up == d.iso.jobBase && ba.Name == "microtask" { // of queueMicrotask, where no promise is
				job = nil
			}
			continue
		}
		at := d.predict(x)
		if kind == notCaught {
			kind = at
		}
		here := false
		if !follow {
			calls := func() bool {
				i := d.info(ba)
				return i != nil && i.CallsCatch(x.PC)
			}
			switch at {
			case notCaught:
				here = rejection && calls()
			case caughtByAwait:
				here = rejection && calls()
				rejection = true
			case caughtByPromise:
				rejection = true
			case caughtHere:
				here = !rejection || ba.IsAsync || calls()
			}
		}
		if ba != nil {
			see = true
			shown = shown || !d.ignored(ba)
			if follow {
				break
			}
			if x.Up == d.iso.jobBase && x.Promise != nil && job == nil {
				job = x.Promise
			}
		}
		if here {
			return true, kind, shown
		}
	}
	if !follow {
		if p = job; p != nil && kind == notCaught {
			kind = caughtByPromise
		}
	}
	return see && p != nil && d.handled(p, &shown, 0), kind, shown
}

// handled is WalkPromiseTreeInternal.
func (d *Debugger) handled(p *value.JSPromise, shown *bool, depth int) bool {
	if p.State != value.PromisePending {
		return true
	}
	if depth > 1000 {
		return false
	}
	l, ok := p.Waiter.(waiters)
	if !ok && p.Waiter != nil {
		l = waiters{p.Waiter}
	}
	yes, no := false, false
	for _, w := range l {
		caught := false
		var next *value.JSPromise
		switch w := w.(type) {
		case *ignition.CallInfo:
			ba := codeOf(w)
			if ba == nil {
				continue
			}
			i := d.info(ba)
			caught, next = i != nil && w.Handled() && i.Catches(w.Handlers()), w.Promise
			*shown = *shown || !d.ignored(ba)
		case promiseLink:
			caught, next = w.caught, w.next
		default:
			continue
		}
		caught = caught || next != nil && d.handled(next, shown, depth+1)
		yes, no = yes || caught, no || !caught
	}
	if yes && !no {
		return true
	}
	next := d.outer[p]
	return next != nil && d.handled(next, shown, depth+1)
}

// leads notes that what becomes of p becomes of next.
func (d *Debugger) leads(p, next *value.JSPromise) {
	if d.outer == nil {
		d.outer = map[*value.JSPromise]*value.JSPromise{}
	}
	d.outer[p] = next
}

// Throws is Debug::OnThrow.
func (iso *Isolate) Throws(ctx Ctx, c *ignition.CallInfo, e *ignition.JSException) error {
	d := iso.dbg
	if iso.thrownFrom > 0 && e.Stack == nil && e.Code == codeOf(c) && !(e.Val.Kind() == value.KindObject && traceOf(e.Val.Obj()) != nil) {
		e.Stack = &trace{sites: iso.capture(iso.thrownFrom, 0, nil), led: iso.LedHere()}
	}
	if d == nil || d.inside > 0 || d.top() != c {
		if d != nil && d.inside == 0 {
			e.Told = false // it is told of when it reaches a function of the page
		}
		return nil
	}
	if err := d.exception(ctx, c, e, nil, false); err != nil {
		return err
	}
	d.onThrow(c)
	return nil
}

// rejects is Debug::OnPromiseReject. p is nil if it was rejected from the start.
func (d *Debugger) rejects(ctx Ctx, p *value.JSPromise, v V) error {
	c := d.top()
	if c == nil || d.inside > 0 {
		return nil
	}
	return d.exception(ctx, c, &ignition.JSException{Val: v}, p, true)
}

// exception is Debug::OnException.
func (d *Debugger) exception(ctx Ctx, c *ignition.CallInfo, e *ignition.JSException, of *value.JSPromise, rejection bool) error {
	if !d.Caught && !d.Uncaught || d.quiet > 0 {
		return nil
	}
	caught, kind, shown := d.catcher(of, rejection || e.Promised)
	if e.Promised {
		kind = caughtByPromise
	}
	caught = caught || e.At != nil && e.At.Source != nil && d.typed() // V8 has that of eval for caught there
	if !shown || caught && !d.Caught || !caught && !d.Uncaught {
		return nil
	}
	if i := d.info(codeOf(c)); i != nil && d.muted == i {
		if at := i.At(c.PC); at != nil && slices.ContainsFunc(i.Breaks, func(b ignition.Break) bool { return b.At == d.mutedAt && b.Of == at.Of }) {
			return nil
		}
	}
	p := &Pause{Why: ForException, Exception: e.Val, Uncaught: !caught}
	if rejection || kind == caughtByAwait || kind == caughtByPromise {
		p.Why = ForRejection
	}
	last, next := d.step, d.next
	err := d.pauseKeeping(ctx, c, p, last)
	if err == nil {
		d.next = next
	}
	return err
}

// typed reports whether what runs was typed at the console.
func (d *Debugger) typed() bool {
	c := d.iso.top
	for c != nil && c.Up != nil {
		c = c.Up
	}
	ba := codeOf(c)
	return ba != nil && ba.Src() != nil && ba.Src().Name == ""
}

// pauseKeeping is pause for an exception, which doesn't end a step by itself.
func (d *Debugger) pauseKeeping(ctx Ctx, c *ignition.CallInfo, p *Pause, last Step) error {
	d.clearStepping()
	return d.pause(ctx, c, p, StepNone)
}

// onThrow is PrepareStepOnThrow.
func (d *Debugger) onThrow(c *ignition.CallInfo) {
	if d.iso.dbg != d || d.step == StepNone {
		return
	}
	d.clearFlood()
	if d.toReturn {
		d.toReturn = false
		d.target--
	}
	n, found := d.count(c), false
	for x := c; x != nil; x = x.Up {
		ba := codeOf(x)
		if ba == nil {
			n -= d.count(x) - d.count(x.Up)
			continue
		}
		if found = found || x.Handled(); found && d.isTarget(n, ba) && !d.ignored(ba) {
			d.flood(ba, false)
			return
		}
		n--
	}
}

// Asserted is for a console.assert that has failed: it stops the script if exceptions do
// (V8Debugger::breakProgramOnAssert).
func (iso *Isolate) Asserted(ctx Ctx) error {
	if d := iso.dbg; d != nil && (d.Caught || d.Uncaught) {
		return d.PauseNow(ctx, ForAssert)
	}
	return nil
}
