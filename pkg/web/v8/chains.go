package v8

import (
	"slices"

	"godeep/pkg/web/v8/ignition"
)

// Chains of calls through promises, awaits and timers, for developer tools (V8's
// AsyncStackTrace and the async tasks of v8-debugger.cc).

// Chain is the stack of a call that something runs later for.
type Chain struct {
	Description string
	sites       []callSite // resolved by Frames
	frames      []Frame
	iso         *Isolate
	parent      *Chain
	id          int // once somebody was told of it
	uses        int // nobody can use it any more at 0
	away        string
}

// Frames are the functions that ran.
func (c *Chain) Frames() []Frame {
	if c.sites != nil {
		c.frames, c.sites = c.iso.framesOf(c.sites), nil
	}
	return c.frames
}

// Away is the debugger that knows more of c by its ID, if that is another one.
func (c *Chain) Away() string { return c.away }

// Parent is the chain that led to this one, or nil.
func (c *Chain) Parent() *Chain { return c.parent.alive() }

func (c *Chain) alive() *Chain {
	if c == nil || c.uses == 0 {
		return nil
	}
	return c
}

func (c *Chain) drop() {
	if c == nil {
		return
	}
	if c.uses--; c.uses == 0 {
		c.sites, c.frames, c.parent = nil, nil, nil
	}
}

func (c *Chain) empty() bool { return c.away == "" && len(c.sites) == 0 && len(c.frames) == 0 }

// ID is a number by which Chain finds it again.
func (c *Chain) ID() int {
	if c.id == 0 && c.iso.chains != nil {
		c.iso.numbers.chain++
		c.id = c.iso.numbers.chain
	}
	return c.id
}

const (
	keptChains = 8 << 10 // kMaxAsyncTaskStacks
	chainStack = 200     // functions in each
)

// chains is what an Isolate has while somebody wants them.
type chains struct {
	depth, most, size int
	all               []*Chain // the oldest first
	now               []running
}

type running struct {
	task *Task
	at   *Chain
}

// Task is something that runs later. A nil one is nothing anybody wants to know of.
type Task struct {
	at     *Chain
	repeat bool
}

// KeepChains has stacks remember up to depth calls that led to them; 0 is none.
func (iso *Isolate) KeepChains(depth int) {
	defer iso.tellChains()
	switch {
	case depth <= 0:
		iso.chains = nil
	case iso.chains == nil:
		iso.chains = &chains{depth: depth, most: keptChains, size: chainStack}
	default:
		iso.chains.depth = depth
	}
}

// ChainDepth is what KeepChains was told.
func (iso *Isolate) ChainDepth() int {
	if iso.chains == nil {
		return 0
	}
	return iso.chains.depth
}

// LimitChains sets how many are kept at all, and how many functions are in each.
func (iso *Isolate) LimitChains(most, size int) {
	if x := iso.chains; x != nil {
		if size >= 0 {
			x.size = size
		}
		if most >= 0 {
			x.most = 0
			x.collect()
			x.most = most
		}
	}
}

// CurrentChain is what led to the task that runs, or nil.
func (iso *Isolate) CurrentChain() *Chain {
	if x := iso.chains; x != nil && len(x.now) > 0 {
		return x.now[len(x.now)-1].at.alive()
	}
	return nil
}

// LedHere is the parent of a stack that is taken now (asyncParentFor).
func (iso *Isolate) LedHere() *Chain {
	c := iso.CurrentChain()
	if c != nil && c.empty() {
		c = c.Parent()
	}
	return c
}

// Chain finds one by its ID.
func (iso *Isolate) Chain(id int) *Chain {
	if x := iso.chains; x != nil && id > 0 {
		for _, c := range x.all {
			if c.id == id && c.away == "" {
				return c
			}
		}
		for _, r := range x.now {
			if r.at != nil && r.at.id == id && r.at.away == "" {
				return r.at
			}
		}
	}
	return nil
}

func (x *chains) collect() {
	if len(x.all) <= x.most {
		return
	}
	n := len(x.all) - (x.most+1)/2
	for _, c := range x.all[:n] {
		c.drop()
	}
	x.all = append([]*Chain(nil), x.all[n:]...)
}

func (iso *Isolate) capChain(name string) *Chain {
	x := iso.chains
	if x == nil {
		return nil
	}
	sites := iso.captureRunning(x.size)
	for i := range sites {
		sites[i].this = V{}
	}
	parent := iso.LedHere()
	var c *Chain
	switch {
	case len(sites) > 0 || parent != nil && name != "" && parent.Description != name:
		c = &Chain{Description: name, sites: sites, iso: iso, parent: parent}
	case parent != nil:
		c = parent
	default:
		return nil
	}
	c.uses++
	x.all = append(x.all, c)
	x.collect()
	return c.alive()
}

// Schedule tells of something with that name that a script has asked for and that runs
// later, once or, with repeat, more often. The result is for Run.
func (iso *Isolate) Schedule(name string, repeat bool) *Task {
	if iso.chains == nil && iso.dbg == nil {
		return nil
	}
	t := &Task{at: iso.capChain(name), repeat: repeat}
	if d := iso.dbg; d != nil {
		d.candidate(t)
	}
	return t
}

// Run does fn, which is what t was for.
func (iso *Isolate) Run(t *Task, fn func()) {
	if t == nil {
		fn()
		return
	}
	defer iso.finish(t)
	iso.start(t)
	fn()
}

func (iso *Isolate) start(t *Task) {
	if t == nil {
		return
	}
	if x := iso.chains; x != nil {
		at := t.at.alive()
		if at != nil {
			at.uses++
		}
		x.now = append(x.now, running{t, at})
	}
	if d := iso.dbg; d != nil && d.awaited == t {
		d.awaitedRuns = true
		d.Tune()
	}
}

func (iso *Isolate) finish(t *Task) {
	if t == nil {
		return
	}
	if d := iso.dbg; d != nil && d.awaited == t {
		d.awaited, d.awaitedRuns = nil, false
		d.Tune()
	}
	// Somebody may have begun to listen only half way.
	if x := iso.chains; x != nil && len(x.now) > 0 && x.now[len(x.now)-1].task == t {
		x.now[len(x.now)-1].at.drop()
		x.now = x.now[:len(x.now)-1]
		if !t.repeat {
			t.at = nil
		}
	}
}

// thenTask tells of a script of the page that calls then, catch or finally
// (Isolate::OnPromiseThen).
func (iso *Isolate) thenTask() *Task {
	if iso.chains == nil {
		return nil
	}
	name := ""
	for c := iso.top; c != nil; c = c.Up {
		if c.Fn == nil {
			return nil
		}
		if c.Fn.Bytecode != nil {
			if name == "" || iso.hiddenFrame(c.Fn) {
				return nil
			}
			t := &Task{at: iso.capChain(name)}
			if d := iso.dbg; d != nil && !d.ignored(codeOf(c)) {
				d.candidate(t)
			}
			return t
		}
		switch c.Fn {
		case iso.intr["PromiseThen"].Fn():
			name = "Promise.then"
		case iso.intr["PromiseCatch"].Fn():
			name = "Promise.catch"
		case iso.intr["PromiseFinally"].Fn():
			name = "Promise.finally"
		default:
			return nil
		}
	}
	return nil
}

// awaitTask is for a function that waits, and doesn't run any more.
func (iso *Isolate) awaitTask() *Task {
	if iso.chains == nil {
		return nil
	}
	return &Task{at: iso.capChain("await")}
}

// ScheduleFor is Schedule for the browser's own function that the page has called, if it
// is one of names, and nil if the browser does something for itself.
func (iso *Isolate) ScheduleFor(repeat bool, names ...string) *Task {
	if iso.chains == nil && iso.dbg == nil {
		return nil
	}
	name := ""
	for c := iso.top; c != nil && c.Fn != nil; c = c.Up {
		if b, ok := c.Fn.Bytecode.(*ignition.BytecodeArray); ok && !b.Internal() {
			if slices.Contains(names, name) {
				return iso.Schedule(name, repeat)
			}
			return nil
		}
		name = (&callSite{fn: c.Fn}).name()
	}
	return nil
}

// candidate has a step into a function stop in t instead, if that is wanted.
func (d *Debugger) candidate(t *Task) {
	if d.intoTask {
		d.awaited, d.intoTask = t, false
		d.clearStepping()
		d.Tune()
	}
}

// StepIntoTask has the step that comes next stop in the first thing that a script asks to
// be run later, if that comes before a call.
func (d *Debugger) StepIntoTask(on bool) { d.intoTask = on }

// Sent is what led to a message, for whoever gets it: it stays as it is, so another
// Isolate can have it.
type Sent struct {
	at     *Chain
	pauses bool // where it is received
}

// Lead is Schedule for a message to another Isolate.
func (iso *Isolate) Lead(name string) *Sent {
	if iso.chains == nil {
		return nil
	}
	c := iso.capChain(name)
	if c == nil {
		return nil
	}
	return iso.sent(c.fixed(iso.chains.depth))
}

// sent has a step into a function stop where the message is received, if that is wanted.
func (iso *Isolate) sent(at *Chain) *Sent {
	s := &Sent{at: at}
	if d := iso.dbg; d != nil && d.intoTask {
		s.pauses, d.intoTask = true, false
		d.clearStepping()
		d.Tune()
	}
	return s
}

// LeadAway is Lead where Chromium only tells the receiver which debugger to ask
// (V8Debugger::storeCurrentStackTrace).
func (iso *Isolate) LeadAway(name string) *Sent {
	if iso.chains == nil || iso.Debugger == "" {
		return iso.Lead(name)
	}
	c := iso.capChain(name)
	if c == nil {
		return nil
	}
	if c.away == "" {
		c = &Chain{id: c.ID(), away: iso.Debugger, uses: 1}
	}
	return iso.sent(c)
}

// fixed copies c with up to depth that led to it.
func (c *Chain) fixed(depth int) *Chain {
	if c = c.alive(); c == nil || depth < 0 {
		return nil
	}
	if c.away != "" {
		return c
	}
	return &Chain{Description: c.Description, frames: c.Frames(), parent: c.parent.fixed(depth - 1), uses: 1}
}

// LedBy does fn, which s has led to.
func (iso *Isolate) LedBy(s *Sent, fn func()) {
	x := iso.chains
	if s == nil || x == nil {
		fn()
		return
	}
	var mine func(c *Chain) *Chain
	mine = func(c *Chain) *Chain {
		if c == nil {
			return nil
		}
		n := &Chain{Description: c.Description, frames: c.frames, iso: iso, parent: mine(c.parent), uses: 1, id: c.id, away: c.away}
		x.all = append(x.all, n)
		return n
	}
	t := &Task{at: mine(s.at)}
	x.collect()
	if d := iso.dbg; d != nil && s.pauses {
		d.awaited = t
	}
	iso.Run(t, fn)
}

// tellChains tells of the first who wants to know what led to a function, and of the last.
func (iso *Isolate) tellChains() {
	if on := iso.chains != nil || iso.dbg != nil; on != iso.chained {
		iso.chained = on
		if iso.OnChains != nil {
			iso.OnChains(on)
		}
	}
}
