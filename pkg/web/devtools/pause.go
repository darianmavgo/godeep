package devtools

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"godeep/pkg/web/content"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ignition"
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
	iso      atomic.Pointer[v8.Isolate] // once the page has one
	wake     chan struct{}              // a command waits

	d       *v8.Debugger // while an agent is on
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
	if iso := h.iso.Load(); iso != nil && h.left.Load() && !h.paused {
		iso.Unask(v8.AskEnd)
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
	if iso := h.iso.Load(); iso != nil {
		if h.busy.Load() {
			iso.Ask(v8.AskEnd)
		}
		iso.Ask(v8.AskCommands)
	}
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
		if iso := h.iso.Load(); iso != nil {
			iso.OnAsk(v8.AskCommands, nil)
			iso.OnAsk(v8.AskPause, nil)
		}
	}
}

// engine is told of the page's engine.
func (h *shared) engine(iso *v8.Isolate) {
	if h.iso.Load() == iso {
		return
	}
	iso.OnAsk(v8.AskCommands, h.interrupt)
	iso.OnAsk(v8.AskPause, func(ctx context.Context) error {
		if !h.enter() {
			return nil
		}
		defer h.exit()
		if h.d == nil || h.paused || !h.d.CanPause() {
			return nil
		}
		return h.d.PauseNow(ctx, v8.ForAsked)
	})
	h.iso.Store(iso)
	h.chain()
}

// order is a command, or something else to do, that waits for the page.
type order struct {
	fn      func(*content.Page)
	hurries bool // a running script doesn't keep it from being done
}

// hurried are the commands that interrupt a script (blink's ShouldInterruptForMethod).
var hurried = map[string]bool{
	"Debugger.getPossibleBreakpoints": true, "Debugger.getScriptSource": true, "Debugger.getStackTrace": true,
	"Debugger.pause": true, "Debugger.removeBreakpoint": true, "Debugger.resume": true, "Debugger.setBreakpoint": true,
	"Debugger.setBreakpointByUrl": true, "Debugger.setBreakpointsActive": true, "Emulation.setScriptExecutionDisabled": true,
	"Performance.getMetrics": true, "Runtime.terminateExecution": true,
}

// give has the page's goroutine run fn after what it was given before.
func (s *Session) give(fn func(*content.Page), hurries bool) {
	s.queueMu.Lock()
	s.queue = append(s.queue, order{fn, hurries})
	s.queueMu.Unlock()
	if h := s.shared.Load(); h != nil {
		select {
		case h.wake <- struct{}{}:
		default:
		}
		if iso := h.iso.Load(); iso != nil && hurries {
			iso.Ask(v8.AskCommands)
		}
	}
	s.target.Do(func(p *content.Page) {
		s.show(p)
		if h := s.shared.Load(); h != nil {
			if !h.enter() {
				return
			}
			defer h.exit()
		}
		for s.one(p, false) {
		}
	})
}

// one does the first thing that waits, of those that hurry if that is set.
func (s *Session) one(p *content.Page, hurry bool) bool {
	s.queueMu.Lock()
	i := slices.IndexFunc(s.queue, func(o order) bool { return o.hurries || !hurry })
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

func (h *shared) each(hurry bool) (did bool) {
	for _, s := range slices.Clone(h.sessions) {
		if s.shared.Load() == h && s.one(h.page, hurry) {
			did = true
		}
	}
	return did
}

// interrupt does what can't wait for the script that runs.
func (h *shared) interrupt(context.Context) error {
	if !h.enter() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.d != nil {
			h.d.Close()
			h.d = nil
		}
		iso := h.iso.Load()
		iso.OnAsk(v8.AskCommands, nil)
		iso.OnAsk(v8.AskPause, nil)
		return nil
	}
	defer h.exit()
	if !h.paused {
		for h.each(true) {
		}
	}
	return nil
}

// loop does what the clients ask for until the script is to go on.
func (h *shared) loop(ctx context.Context) {
	var idle Idler
	for _, s := range h.sessions {
		if i, ok := s.target.(Idler); ok {
			idle = i
		}
	}
	for h.goes = false; !h.goes && ctx.Err() == nil && !h.left.Load(); {
		if h.each(false) {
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
		h.iso.Load().Ask(v8.AskEnd)
	}
}

// attach has a be told of the page's scripts from now on.
func (h *shared) attach(a *debugger, iso *v8.Isolate) {
	if h.d == nil {
		h.d = iso.Debug()
		h.d.On = v8.Debugged{Paused: h.stopped, Compiled: h.parsed, Failed: h.failed, Skips: h.skips, Ignored: h.ignored, Enters: h.enters, Begins: h.begins}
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
	if len(h.agents) == 0 && h.d != nil {
		h.clearTo()
		h.next, h.active = false, 0
		h.d.Close()
		h.d = nil
	}
}

// chain has the engine keep the chains of calls that the longest wish needs.
func (h *shared) chain() {
	iso := h.iso.Load()
	if iso == nil || h.left.Load() {
		return
	}
	n := 0
	for _, s := range h.sessions {
		if s.debug != nil {
			n = max(n, s.debug.depth)
		}
	}
	iso.KeepChains(n)
	if rt := h.page.Runtime; n > 0 && rt != nil { // a page that has ended has none
		iso.LimitChains(-1, rt.StackLimit())
	}
}

func (h *shared) activate(n int) {
	h.active += n
	h.d.Off = h.active == 0
	h.d.Tune()
}

func (h *shared) accepts() bool {
	return slices.ContainsFunc(h.agents, func(a *debugger) bool {
		p, ok := a.s.target.(Pauser)
		return !a.skipAll && (!ok || p.CanPause(h.page))
	})
}

func (h *shared) parsed(s *v8.Script) {
	if !h.enter() {
		return
	}
	defer h.exit()
	for _, a := range slices.Clone(h.agents) {
		a.parsed(s, false)
	}
}

func (h *shared) failed(s *v8.Script) {
	if !h.enter() {
		return
	}
	defer h.exit()
	for _, a := range slices.Clone(h.agents) {
		a.parsed(s, true)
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
func (h *shared) stopped(ctx context.Context, p *v8.Pause) {
	if !h.enter() {
		return
	}
	defer h.exit()
	if h.paused {
		return
	}
	if h.next {
		h.next = false
		h.d.StopAtCall(false)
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
	h.clearTo()
	h.paused, h.ctx = true, ctx
	for _, a := range slices.Clone(h.agents) {
		if !a.skipAll {
			a.stopped(p)
		}
	}
	h.loop(ctx)
	h.paused, h.ctx = false, nil
	if h.left.Load() {
		return
	}
	for _, a := range slices.Clone(h.agents) {
		a.why = nil
		a.s.Event("Debugger.resumed", nil)
	}
}

// begins is V8Debugger::BreakOnInstrumentation.
func (h *shared) begins(ctx context.Context, id int) v8.After {
	if !h.enter() {
		return v8.AfterNone
	}
	defer h.exit()
	if h.paused || !h.accepts() {
		return v8.AfterNone
	}
	h.paused, h.first, h.pauses, h.ctx = true, true, false, ctx
	for _, a := range slices.Clone(h.agents) {
		if !a.skipAll {
			a.begins(id)
		}
	}
	h.loop(ctx)
	h.paused, h.first, h.ctx = false, false, nil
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
	if end {
		h.iso.Load().Ask(v8.AskEnd)
	}
}

func (h *shared) clearTo() {
	if h.toPlace != nil {
		h.d.RemoveBreakpoint(h.toPlace.ID)
		h.toPlace, h.toFrame = nil, nil
	}
}

// atNextCall has the next function that a script calls stop, or no longer.
func (h *shared) atNextCall(on bool) {
	if h.paused || h.next == on {
		return
	}
	h.next = on
	h.d.StopAtCall(on)
}

// BreakProgram stops the script that runs now, for a reason of the protocol's, such as
// DOM or EventListener. data is what is told with it.
func (s *Session) BreakProgram(reason string, data any) {
	a := s.debug
	if a == nil || a.h == nil || !a.h.enter() {
		return
	}
	defer a.h.exit()
	if a.skipAll || a.h.paused || !a.h.d.CanPause() {
		return
	}
	was, h := a.why, a.h
	a.why = []because{{reason, data}}
	iso := h.iso.Load()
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
