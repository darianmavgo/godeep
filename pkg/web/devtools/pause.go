package devtools

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
)

// While a script of the page has stopped, the goroutine that has the page stays in the
// script, and does there what the clients ask for (V8's v8-debugger.cc, and blink's
// main_thread_debugger.cc for the loop).

// Idler is a Target that has something of its own to do while a script has stopped.
// Idle returns soon.
type Idler interface{ Idle() }

// Pauser is a Target whose pages' scripts can't always stop: not while they keep the
// goroutine that the clients need.
type Pauser interface{ CanPause(*content.Page) bool }

// shared is what the sessions of one page have in common. The page holds it as long
// as there are any.
type shared struct {
	page     *content.Page
	sessions []*Session
	engines  atomic.Pointer[[]*engine] // that of the page first, once it has one, and those of its frames
	wake     chan struct{}             // a command waits

	at      *engine      // whose script runs or has stopped, else that of the page
	d       *v8.Debugger // of at, while an agent is on
	agents  []*debugger  // those that are on
	active  int          // of them want breakpoints
	depth   int          // of stacks through awaits
	paused  bool
	first   bool // it is at the beginning of a script (V8's instrumentation pause)
	pauses  bool // and is to stop after that
	goes    bool // on
	ctx     context.Context
	next    bool // at the next call
	toPlace *v8.Breakpoint
	toFrame *ignition.CallInfo // nil: in any
	ends    []func(any, error) // terminateExecution

	// The tab may show another page while a script of this one runs or has stopped. mu
	// is held by the goroutine of the page while it is in here, and for the change.
	mu   sync.Mutex
	held int         // how often that goroutine is in here
	busy atomic.Bool // it is
	left atomic.Bool // nothing here is to be used any more
}

// engine is that of the page, or of a page in a frame of it.
type engine struct {
	page *content.Page
	rt   *js.Runtime // the page's, which has none any more once it has ended
	iso  *v8.Isolate
	d    *v8.Debugger // while an agent is on
	gone bool
}

func (h *shared) all() []*engine {
	if l := h.engines.Load(); l != nil {
		return *l
	}
	return nil
}

func (h *shared) ask(what v8.Ask) {
	for _, e := range h.all() {
		e.iso.Ask(what)
	}
}

// in has h be about e until the result is called.
func (h *shared) in(e *engine) func() {
	was := h.at
	h.at, h.d = e, e.d
	return func() {
		if e.gone {
			e.close()
		}
		if h.at = was; was == nil || was.gone {
			h.at, h.d = nil, nil
			if l := h.all(); len(l) > 0 {
				h.at = l[0]
			}
		}
		if h.at != nil {
			h.d = h.at.d
		}
	}
}

func (e *engine) close() {
	if e.d != nil {
		e.d.Close()
		e.d = nil
	}
	e.iso.OnAsk(v8.AskCommands, nil)
	e.iso.OnAsk(v8.AskPause, nil)
}

// running is the engine whose script runs, or nil. Of several it is that of a frame, as
// nobody knows which of them called the other.
func (h *shared) running() *engine {
	for _, e := range slices.Backward(h.all()) {
		if e.d != nil && e.d.CanPause() {
			return e
		}
	}
	return nil
}

// enter begins what the page's goroutine does here, unless the tab has left the page.
func (h *shared) enter() bool {
	if h.held == 0 {
		h.mu.Lock()
		if h.left.Load() {
			h.mu.Unlock()
			return false
		}
		h.busy.Store(true)
	}
	h.held++
	return true
}

func (h *shared) exit() {
	if h.held--; h.held > 0 {
		return
	}
	h.busy.Store(false)
	if h.left.Load() && !h.paused {
		for _, e := range h.all() {
			e.iso.Unask(v8.AskEnd)
		}
	}
	h.mu.Unlock()
}

// apart does fn, which waits for something, without keeping others out.
func (h *shared) apart(fn func()) {
	n := h.held
	h.held = 0
	h.mu.Unlock()
	fn()
	h.mu.Lock()
	h.held = n
}

// Leaves tells s that the tab doesn't show p any more. A script of it that has stopped, or
// that a client runs, ends. The tab calls it from any goroutine, before Shows. With nil it
// is for whatever page s is with.
func (s *Session) Leaves(p *content.Page) {
	for _, c := range s.same() {
		c.leaves(p)
	}
}

func (s *Session) leaves(p *content.Page) {
	h := s.shared.Load()
	if h == nil || p != nil && h.page != p {
		return
	}
	h.left.Store(true)
	if h.busy.Load() {
		h.ask(v8.AskEnd)
	}
	h.ask(v8.AskCommands)
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// join has s be one of the page's sessions, and leave no more.
func (s *Session) join(p *content.Page) {
	s.leave()
	if p == nil {
		return
	}
	h, _ := p.Tools.(*shared)
	if h == nil {
		h = &shared{page: p, wake: make(chan struct{}, 1)}
		p.Tools = h
	}
	h.sessions = append(h.sessions, s)
	s.shared.Store(h)
}

func (s *Session) leave() {
	h := s.shared.Swap(nil)
	if h == nil {
		return
	}
	h.sessions = slices.DeleteFunc(h.sessions, func(x *Session) bool { return x == s })
	h.chain()
	if len(h.sessions) == 0 {
		h.page.Tools = nil
		if h.left.Load() { // interrupt does the rest
			return
		}
		for _, e := range h.all() {
			e.iso.OnAsk(v8.AskCommands, nil)
			e.iso.OnAsk(v8.AskPause, nil)
		}
	}
}

// come is told of the engine of p, which is the page or one in a frame of it.
func (h *shared) come(p *content.Page) *engine {
	l := h.all()
	if i := slices.IndexFunc(l, func(e *engine) bool { return e.page == p }); i >= 0 {
		return l[i]
	}
	iso := p.Runtime.V8()
	e := &engine{page: p, rt: p.Runtime, iso: iso}
	iso.OnAsk(v8.AskCommands, h.interrupt)
	iso.OnAsk(v8.AskPause, func(ctx context.Context) error {
		if !h.enter() {
			return nil
		}
		defer h.exit()
		defer h.in(e)()
		if h.d == nil || h.paused || !h.d.CanPause() {
			return nil
		}
		return h.d.PauseNow(ctx, v8.ForAsked)
	})
	if l = append(slices.Clone(l), e); len(l) == 1 {
		h.at = e
	}
	h.engines.Store(&l)
	h.chain()
	if len(h.agents) > 0 {
		h.debug(e)
		h.agents[0].exceptions()
		h.activate(0)
	}
	return e
}

// goes is told that the page in a frame is about to go.
func (h *shared) goesAway(p *content.Page) {
	l := h.all()
	i := slices.IndexFunc(l, func(e *engine) bool { return e.page == p })
	if i <= 0 {
		return
	}
	e := l[i]
	l = slices.Delete(slices.Clone(l), i, i+1)
	h.engines.Store(&l)
	if e.gone = true; h.at != e {
		e.close()
	} else if h.paused {
		h.goes = true
	}
}

// debug begins with the debugger of e.
func (h *shared) debug(e *engine) {
	e.d = e.iso.Debug()
	e.d.On = v8.Debugged{
		Paused:   func(ctx context.Context, p *v8.Pause) { h.stopped(ctx, e, p) },
		Compiled: func(s *v8.Script) { h.parsed(e, s, false) },
		Failed:   func(s *v8.Script) { h.parsed(e, s, true) },
		Refused:  func(err error) { e.rt.SayRefused(err) },
		Skips:    h.skips, Ignored: h.ignored, Enters: h.enters,
		Begins: func(ctx context.Context, id int) v8.After { return h.begins(ctx, e, id) },
	}
	if h.at == e {
		h.d = e.d
	}
}

// each engine's debugger, while an agent is on.
func (h *shared) debuggers(do func(*v8.Debugger)) {
	for _, e := range h.all() {
		if e.d != nil {
			do(e.d)
		}
	}
}

func (h *shared) removeBreakpoint(id int) {
	h.debuggers(func(d *v8.Debugger) { d.RemoveBreakpoint(id) })
}

// order is a command, or something else to do, that waits for the page.
type order struct {
	fn      func(*content.Page)
	hurries bool // a running script doesn't keep it from being done
	turn    int64
}

var turns atomic.Int64 // of orders, as they came

// hurried are the commands that interrupt a script (blink's ShouldInterruptForMethod).
var hurried = map[string]bool{
	"Debugger.getPossibleBreakpoints": true, "Debugger.getScriptSource": true, "Debugger.getStackTrace": true,
	"Debugger.pause": true, "Debugger.removeBreakpoint": true, "Debugger.resume": true, "Debugger.setBreakpoint": true,
	"Debugger.setBreakpointByUrl": true, "Debugger.setBreakpointsActive": true, "Emulation.setScriptExecutionDisabled": true,
	"Page.stopLoading": true, "Performance.getMetrics": true, "Runtime.terminateExecution": true,
}

// give has the page's goroutine run fn after what it was given before.
func (s *Session) give(fn func(*content.Page), hurries bool) {
	s.queueMu.Lock()
	s.queue = append(s.queue, order{fn, hurries, turns.Add(1)})
	s.queueMu.Unlock()
	if h := s.shared.Load(); h != nil {
		select {
		case h.wake <- struct{}{}:
		default:
		}
		if hurries {
			h.ask(v8.AskCommands)
		}
	}
	s.target.Do(s.serve)
}

// serve does what waits, for the page that the tab has.
func (s *Session) serve(p *content.Page) {
	for _, c := range s.same() { // or else what one of them asked for before s would come after
		c.show(p)
	}
	if h := s.shared.Load(); h != nil {
		if !h.enter() {
			return
		}
		defer h.exit()
		for s.shared.Load() == h && h.each(false) {
		}
	}
	for s.one(p, false) { // without a page, or with another one now
	}
}

// waitsAtMost is how long commands wait for the page that a client has asked for.
const waitsAtMost = 3 * time.Second

// keepsFor keeps what the client asks for now for the page that comes instead of the one
// shown, as Chromium does from the answer to Page.navigate until the page is there
// (DevToolsSession::SuspendSendingMessagesToAgent). resumes ends that, as does the page.
func (s *Session) keepsFor() {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.waits != nil {
		s.waits.Stop()
	}
	s.waits = time.AfterFunc(waitsAtMost, s.resumes)
}

// awaitsFrame keeps what the client asks for now until the document of a frame is there that
// it is about to hear of: in Chromium the one before is there until then. frameHere ends that.
func (s *Session) awaitsFrame(frame string) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if w := s.coming[frame]; w != nil {
		w.over.Stop()
	}
	if s.coming == nil {
		s.coming = map[string]*frameWait{}
	}
	w := &frameWait{}
	w.over = time.AfterFunc(waitsAtMost, func() { s.frameCame(frame, w) })
	s.coming[frame] = w
}

type frameWait struct{ over *time.Timer }

func (s *Session) frameHere(frame string) { s.frameCame(frame, nil) }

// frameCame is frameHere, for one wait if of is not nil.
func (s *Session) frameCame(frame string, of *frameWait) {
	s.queueMu.Lock()
	w := s.coming[frame]
	if w == nil || of != nil && of != w {
		s.queueMu.Unlock()
		return
	}
	w.over.Stop()
	delete(s.coming, frame)
	waits := len(s.queue) > 0
	s.queueMu.Unlock()
	if waits {
		s.target.Do(s.serve)
	}
}

func (s *Session) resumes() {
	s.queueMu.Lock()
	if s.waits != nil {
		s.waits.Stop()
		s.waits = nil
	}
	waits := len(s.queue) > 0 // also since the page before was left with it
	s.queueMu.Unlock()
	if waits {
		s.target.Do(s.serve)
	}
}

// one does the first thing that waits, of those that hurry if that is set.
func (s *Session) one(p *content.Page, hurry bool) bool {
	s.queueMu.Lock()
	i := s.first(hurry)
	if i < 0 {
		s.queueMu.Unlock()
		return false
	}
	o := s.queue[i]
	s.queue = slices.Delete(s.queue, i, i+1)
	s.queueMu.Unlock()
	o.fn(p)
	return true
}

// first is the place in the queue of what one does, or -1. The caller has queueMu.
func (s *Session) first(hurry bool) int {
	return slices.IndexFunc(s.queue, func(o order) bool { return o.hurries || !hurry && s.waits == nil && len(s.coming) == 0 })
}

// each does the first thing that waits in any of the sessions: they have one page, which does
// what it is asked for in the order in which that came, whoever asks.
func (h *shared) each(hurry bool) bool {
	var next *Session
	least := int64(math.MaxInt64)
	for _, s := range h.sessions {
		s.queueMu.Lock()
		if i := s.first(hurry); i >= 0 && s.queue[i].turn < least {
			next, least = s, s.queue[i].turn
		}
		s.queueMu.Unlock()
	}
	return next != nil && next.one(h.page, hurry)
}

// interrupt does what can't wait for the script that runs.
func (h *shared) interrupt(context.Context) error {
	if !h.enter() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, e := range h.all() {
			e.close()
		}
		h.d = nil
		return nil
	}
	defer h.exit()
	if !h.paused {
		for h.each(true) {
		}
	}
	return nil
}

// loop does what the clients ask for until the script is to go on. Before a script begins
// it does only what hurries (InspectorTaskRunner::ProcessInterruptingTasks).
func (h *shared) loop(ctx context.Context) {
	var idle Idler
	for _, s := range h.sessions {
		if i, ok := s.target.(Idler); ok {
			idle = i
		}
	}
	for h.goes = false; !h.goes && ctx.Err() == nil && !h.left.Load(); {
		if h.each(h.first) {
			continue
		}
		if idle != nil {
			h.apart(idle.Idle)
			continue
		}
		h.apart(func() {
			select {
			case <-h.wake:
			case <-ctx.Done():
			}
		})
	}
	if h.goes = false; h.left.Load() {
		h.ask(v8.AskEnd)
	}
}

// attach has a be told of the page's scripts from now on.
func (h *shared) attach(a *debugger) {
	for _, e := range h.all() {
		if e.d == nil {
			h.debug(e)
		}
	}
	h.agents = append(h.agents, a)
	h.activate(0)
}

func (h *shared) detach(a *debugger) {
	h.agents = slices.DeleteFunc(h.agents, func(x *debugger) bool { return x == a })
	if h.left.Load() {
		return
	}
	if h.paused {
		if h.first {
			h.quitFirst()
		} else if !h.accepts() {
			h.goes = true
		}
	}
	if len(h.agents) == 0 {
		h.clearTo()
		h.next, h.active, h.d = false, 0, nil
		for _, e := range h.all() {
			if e.d != nil {
				e.d.Close()
				e.d = nil
			}
		}
	}
}

// chain has the engine keep the chains of calls that the longest wish needs.
func (h *shared) chain() {
	if h.left.Load() {
		return
	}
	n, id := 0, ""
	for _, s := range h.sessions {
		if s.debug != nil {
			n, id = max(n, s.debug.depth), s.debug.id()
		}
	}
	for _, e := range h.all() {
		e.iso.Debugger = id
		e.iso.KeepChains(n)
		if n > 0 {
			e.iso.LimitChains(-1, e.rt.StackLimit())
		}
	}
}

func (h *shared) activate(n int) {
	h.active += n
	h.debuggers(func(d *v8.Debugger) {
		d.Off = h.active == 0
		d.Tune()
	})
}

func (h *shared) accepts() bool {
	return slices.ContainsFunc(h.agents, func(a *debugger) bool {
		p, ok := a.s.target.(Pauser)
		return !a.skipAll && (!ok || p.CanPause(h.page))
	})
}

func (h *shared) parsed(e *engine, s *v8.Script, failed bool) {
	if !h.enter() {
		return
	}
	defer h.exit()
	defer h.in(e)()
	for _, a := range slices.Clone(h.agents) {
		a.parsed(s, failed)
	}
}

func (h *shared) skips(s *v8.Script, line, column int) bool {
	if !h.enter() {
		return false
	}
	defer h.exit()
	p := v8.Spot{Line: line, Column: column}
	return len(h.agents) > 0 && !slices.ContainsFunc(h.agents, func(a *debugger) bool { return !a.skips(s, p) })
}

func (h *shared) ignored(s *v8.Script, from, to v8.Spot) bool {
	if !h.enter() {
		return false
	}
	defer h.exit()
	return len(h.agents) > 0 && !slices.ContainsFunc(h.agents, func(a *debugger) bool { return !a.ignores(s, from, to) })
}

func (h *shared) enters(s *v8.Script, from, to v8.Spot) bool {
	if !h.enter() {
		return false
	}
	defer h.exit()
	return slices.ContainsFunc(h.agents, func(a *debugger) bool { return within(a.enter[s.ID], from, to) })
}

// stopped is V8Debugger::handleProgramBreak.
func (h *shared) stopped(ctx context.Context, e *engine, p *v8.Pause) {
	if !h.enter() {
		return
	}
	defer h.exit()
	if h.paused {
		return
	}
	defer h.in(e)()
	if h.next {
		h.next = false
		h.debuggers(func(d *v8.Debugger) { d.StopAtCall(false) })
		// Why is with who asked for it: "other" isn't added (V8's kAgent).
	}
	if !h.accepts() {
		return
	}
	if b := h.toPlace; b != nil && len(p.Hit) == 1 && p.Hit[0] == b.ID && h.toFrame != nil {
		if c := h.d.Frames()[0].Call; c.Up != h.toFrame.Up || c.Fn != h.toFrame.Fn {
			return
		}
	}
	h.debuggers(func(d *v8.Debugger) {
		if d != h.d {
			d.Still()
		}
	})
	h.clearTo()
	h.paused, h.ctx = true, ctx
	for _, o := range h.all() {
		o.rt.Behind(e.rt)
	}
	for _, a := range slices.Clone(h.agents) {
		if !a.skipAll {
			a.stopped(p)
		}
	}
	goOn := h.still(ctx)
	h.loop(ctx)
	goOn()
	h.paused, h.ctx = false, nil
	h.waited()
	if h.left.Load() {
		return
	}
	for _, a := range slices.Clone(h.agents) {
		a.why = nil
		a.s.Event("Debugger.resumed", nil)
	}
}

// still has the page's listeners and callbacks wait until goOn is called, which is also for
// those that the tools have left meanwhile: they close while a script is paused.
func (h *shared) still(ctx context.Context) (goOn func()) {
	var all []*engine
	tell := func(e *engine, on bool) {
		if e.d == nil {
			e.rt.Still(ctx, on)
			return
		}
		e.d.Unbroken(func() { e.rt.Still(ctx, on) })
	}
	for _, e := range h.all() {
		if e.d != nil && !e.gone {
			all = append(all, e)
			tell(e, true)
		}
	}
	return func() {
		for _, e := range all {
			tell(e, false)
		}
	}
}

// begins is V8Debugger::BreakOnInstrumentation.
func (h *shared) begins(ctx context.Context, e *engine, id int) v8.After {
	if !h.enter() {
		return v8.AfterNone
	}
	defer h.exit()
	if h.paused || !h.accepts() {
		return v8.AfterNone
	}
	defer h.in(e)()
	h.paused, h.first, h.pauses, h.ctx = true, true, false, ctx
	for _, a := range slices.Clone(h.agents) {
		if !a.skipAll {
			a.begins(id)
		}
	}
	goOn := h.still(ctx)
	h.loop(ctx)
	goOn()
	h.paused, h.first, h.ctx = false, false, nil
	h.waited()
	if h.left.Load() {
		return v8.AfterNone
	}
	for _, a := range slices.Clone(h.agents) {
		a.s.Event("Debugger.resumed", nil)
	}
	switch {
	case !h.accepts():
		return v8.AfterNone
	case h.pauses:
		return v8.AfterPause
	}
	return v8.AfterBreaks
}

func (h *shared) quitFirst() {
	if !slices.ContainsFunc(h.agents, func(a *debugger) bool { return a.waits }) {
		h.goes = true
	}
}

// goOn has the script go on.
func (h *shared) goOn(end bool) {
	if !h.paused {
		return
	}
	if h.first {
		h.quitFirst()
	} else {
		h.goes = true
	}
	if end && !h.at.iso.Terminate(func() {}) {
		h.at.iso.Ask(v8.AskEnd)
	}
}

func (h *shared) clearTo() {
	if h.toPlace != nil {
		h.removeBreakpoint(h.toPlace.ID)
		h.toPlace, h.toFrame = nil, nil
	}
}

// atNextCall has the next function that a script calls stop, or no longer.
func (h *shared) atNextCall(on bool) {
	if h.paused || h.next == on {
		return
	}
	h.next = on
	h.debuggers(func(d *v8.Debugger) { d.StopAtCall(on) })
}

// BreakProgram stops the script that runs now, for a reason of the protocol's, such as
// DOM or EventListener. data is what is told with it.
func (s *Session) BreakProgram(reason string, data any) {
	a := s.debug
	if a == nil || a.h == nil || !a.h.enter() {
		return
	}
	defer a.h.exit()
	was, h := a.why, a.h
	e := h.running()
	if a.skipAll || h.paused || e == nil {
		return
	}
	defer h.in(e)()
	a.why = []because{{reason, data}}
	iso := e.iso
	if err := h.d.PauseNow(iso.Context(), 0); err != nil && strings.Contains(err.Error(), v8.Terminated.Error()) {
		iso.Ask(v8.AskEnd)
	}
	if a.h != h {
		return
	}
	if a.why = was; len(was) > 0 {
		h.atNextCall(true)
	}
}

// SchedulePause has the next function that a script calls stop, for that reason.
// CancelPause takes that back.
func (s *Session) SchedulePause(reason string, data any) {
	a := s.debug
	if a == nil || a.h == nil || a.h.paused || a.skipAll || !a.active {
		return
	}
	if len(a.why) == 0 {
		a.h.atNextCall(true)
	}
	a.why = append(a.why, because{reason, data})
}

func (s *Session) CancelPause() {
	a := s.debug
	if a == nil || a.h == nil || a.h.paused || a.skipAll || !a.active {
		return
	}
	if len(a.why) == 1 {
		a.h.atNextCall(false)
	}
	a.why = a.why[:max(len(a.why)-1, 0)]
}

// waited is told that the page has stood still, which is no work for a slower processor.
func (h *shared) waited() {
	if h.page != nil && h.page.Runtime != nil {
		h.page.Runtime.Slower.Waited()
	}
}
