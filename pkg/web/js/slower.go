package js

import (
	"sync"
	"time"

	"godeep/pkg/web/v8"
)

// Slower makes what a page does take as much longer as the processor of a device is slower
// (Emulation.setCPUThrottlingRate). Chromium has a thread that stops the page's for most of
// the time (ThreadCPUThrottler); here a script itself stops now and then, so that it finds
// the time gone too. A page and those in its frames, which take turns, have one together.
type Slower struct {
	rate  float64
	depth int
	since time.Time     // from when on the work hasn't been made up for
	owed  time.Duration // sleep that was too short to be worth it, or less than none

	mu    sync.Mutex // guards these two, which the timer looks at
	runs  *v8.Isolate
	timer *time.Timer
}

const (
	slowEvery = 2 * time.Millisecond // of work, then a script stops
	slowLeast = time.Millisecond
	slowMost  = 5 * time.Second // that a page is kept waiting at once
)

// SetRate makes it so many times slower; 1 is as it is.
func (s *Slower) SetRate(rate float64) { s.rate, s.owed = rate, 0 }

func nothing() {}

// Begin is told that work begins, with the scripts of iso, which may be nil. What it
// returns is called at the end.
func (s *Slower) Begin(iso *v8.Isolate) (end func()) {
	if s == nil || s.rate <= 1 {
		return nothing
	}
	if s.depth++; s.depth == 1 {
		s.since = time.Now()
	}
	if iso != nil {
		iso.OnAsk(v8.AskSlow, func(v8.Ctx) error { s.rest(); return nil })
	}
	was := s.asks(iso)
	return func() {
		s.asks(was)
		if s.depth--; s.depth == 0 {
			s.rest()
		}
	}
}

// asks has the scripts of iso stop from now on, and returns those that did.
func (s *Slower) asks(iso *v8.Isolate) (was *v8.Isolate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, s.runs = s.runs, iso
	switch {
	case iso == nil && s.timer != nil:
		s.timer.Stop()
		s.timer = nil
	case iso != nil && s.timer == nil:
		s.timer = time.AfterFunc(slowEvery, s.look)
	}
	return was
}

func (s *Slower) look() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil && s.runs != nil {
		s.runs.Ask(v8.AskSlow)
		s.timer.Reset(slowEvery)
	}
}

// rest makes up for the work since the last time.
func (s *Slower) rest() {
	now := time.Now()
	s.owed += min(slowMost, time.Duration(float64(now.Sub(s.since))*max(0, s.rate-1)))
	if s.owed >= slowLeast {
		time.Sleep(s.owed)
		s.owed -= time.Since(now)
	}
	s.since = time.Now()
}

// Waited says that the time until now was no work: the debugger had stopped the script.
func (s *Slower) Waited() {
	if s != nil {
		s.since = time.Now()
	}
}
