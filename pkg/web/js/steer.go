package js

import (
	"sync"
	"time"
)

// Steering is a clock that stands still until the developer tools let time pass, and then
// jumps from timer to timer (Chromium's AutoAdvancingVirtualTimeDomain). The pages of a tab
// share one. Any goroutine may use it.
type Steering struct {
	mu      sync.Mutex
	now     time.Time     // where the clock is, or was at freed
	ahead   time.Duration // of the date before now
	freed   time.Time     // since when it goes like any other, if it does
	halted  bool
	waits   bool // for requests
	fence   time.Time
	expired func()
	resumed chan struct{} // closed once time passes

	open    int       // requests
	coming  int       // pages
	soon    time.Time // until then something may begin for which time is to wait
	most    int       // tasks before time passes anyway, 0 for any number
	tasks   int
	starved bool
}

// requestTime is how much later it is at least once a request is over that has begun.
const requestTime = 10 * time.Millisecond

// NewSteering returns a clock that is halted, for the pages of a tab. date is what it
// shows; if zero, that of the computer.
func NewSteering(date time.Time) *Steering {
	now := time.Now()
	s := &Steering{now: now, halted: true, resumed: make(chan struct{})}
	if !date.IsZero() {
		s.ahead = date.Sub(now.Round(0))
	}
	return s
}

// Halt stops the clock.
func (s *Steering) Halt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.halt()
}

func (s *Steering) halt() {
	if !s.halted {
		s.halted, s.resumed = true, make(chan struct{})
	}
	s.fence, s.expired = s.now, nil
}

// Go lets time pass, by budget at most unless that is 0; expired is told of its end, on the
// goroutine of a page. With waits, time stands still while there are requests, and without a
// budget it goes no further than it might before. After most tasks without a rest it passes
// anyway, unless that is 0.
func (s *Steering) Go(budget time.Duration, waits bool, most int, expired func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waits, s.expired = waits, nil; !waits {
		s.fence = time.Time{}
	}
	if budget > 0 {
		s.fence, s.expired = s.now.Add(budget), expired
	}
	if most > 0 {
		s.most, s.tasks = most, 0
	}
	if s.halted {
		s.halted = false
		close(s.resumed)
	}
}

// Free makes it a clock like any other, from where it is.
func (s *Steering) Free() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.freed.IsZero() {
		return
	}
	if s.freed = time.Now(); s.halted {
		s.halted = false
		close(s.resumed)
	}
	s.fence, s.expired = time.Time{}, nil
}

func (s *Steering) at() time.Time {
	if s.freed.IsZero() {
		return s.now
	}
	return s.now.Add(time.Since(s.freed))
}

// Now is where the clock is.
func (s *Steering) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at()
}

// Date is the date that it shows.
func (s *Steering) Date() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at().Round(0).Add(s.ahead)
}

// Steers reports whether the clock needs Pass to go on.
func (s *Steering) Steers() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.freed.IsZero()
}

// Halted reports whether time stands still until the tools say otherwise.
func (s *Steering) Halted() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.halted
}

// Resumed is closed once time passes.
func (s *Steering) Resumed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resumed
}

// Request says that a request begins. The func says that it is over.
func (s *Steering) Request() (over func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open++
	begun := s.now
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.open--
		s.soon = time.Now().Add(followTime) // the page hears of it
		s.jump(begun.Add(requestTime))
	})
}

// followTime is how long it may take from one thing that time waits for to the next.
const followTime = 5 * time.Millisecond

// Soon says that a page is about to be asked for.
func (s *Steering) Soon() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.soon = time.Now().Add(4 * followTime)
}

// Coming says that a page is on its way to the window, which time waits for too. The func
// says that it is there, or won't be.
func (s *Steering) Coming() (over func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coming++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.coming--
	})
}

// Open is how many requests are under way.
func (s *Steering) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

// jump moves the clock to t, but not beyond the fence and never back.
func (s *Steering) jump(t time.Time) bool {
	if !s.freed.IsZero() {
		return false
	}
	if !s.fence.IsZero() && t.After(s.fence) {
		t = s.fence
	}
	if !t.After(s.now) {
		return false
	}
	s.now = t
	return true
}

// Over halts the clock if it has reached the end of its budget, which it also does by
// requests that follow each other without a rest, and reports whether it has just done so.
func (s *Steering) Over() bool {
	s.mu.Lock()
	tell := s.expired
	if tell == nil || s.now.Before(s.fence) {
		s.mu.Unlock()
		return false
	}
	s.halt()
	s.mu.Unlock()
	tell()
	return true
}

// Pass is told that the pages have nothing to do before next, if it isn't zero, and whether
// they wait for something. It reports whether what is due by now can run, and whether that
// is the last before the clock has halted.
func (s *Steering) Pass(next time.Time, busy bool) (passed, last bool) {
	s.mu.Lock()
	s.starved = false
	if s.halted || !s.freed.IsZero() || s.waits && (busy || s.open+s.coming > 0 || time.Now().Before(s.soon)) {
		s.mu.Unlock()
		return false, false
	}
	end := s.expired != nil && (next.IsZero() || !next.Before(s.fence))
	if end {
		next = s.fence
	}
	if next.IsZero() || !s.jump(next) && !end {
		s.mu.Unlock()
		return false, false
	}
	s.tasks = 0
	tell := s.expired
	if end {
		s.halt()
	}
	s.mu.Unlock()
	if end && tell != nil {
		tell()
	}
	return true, end
}

// ran is told of each task, and reports whether time has to pass before the next one.
func (s *Steering) ran() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tasks++; s.most > 0 && s.tasks >= s.most && !s.halted {
		s.starved = true
	}
	return s.starved
}

// Starved reports whether time is to pass although there is something to do.
func (s *Steering) Starved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starved
}

// steered is s as the clock of a page that started at start.
type steered struct {
	s     *Steering
	start time.Time
}

func (c steered) Now() time.Duration { return c.s.Now().Sub(c.start) }

// Steer has r go by s from now on.
func (r *Runtime) Steer(s *Steering) {
	c, ok := r.clock.(wallClock)
	if old, again := r.clock.(steered); again {
		c, ok = wallClock{old.start}, old.s != s
	}
	if ok && s != nil {
		r.clock, r.steer = steered{s, c.start}, s
		r.v8iso.Clock = s.Date
	}
}

// SteerDate has the dates of r be those of s, and nothing else: r is a worker.
func (r *Runtime) SteerDate(s *Steering) {
	if s != nil {
		r.v8iso.Clock = s.Date
	}
}

// NextDue is when the next timer is due that isn't yet, and whether one is by now.
func (r *Runtime) NextDue() (next time.Time, now bool) {
	c, ok := r.clock.(steered)
	if !ok {
		return time.Time{}, false
	}
	at := c.Now()
	first := time.Duration(-1)
	for _, t := range r.timers {
		if t.due <= at {
			now = true
		} else if first < 0 || t.due < first {
			first = t.due
		}
	}
	if first >= 0 {
		next = c.start.Add(first)
	}
	return next, now
}

// Waits is how much work of Begin is under way.
func (r *Runtime) Waits() int { return r.pending }

// RunDue runs what is due. With last, the clock has halted, and only what was there before
// that runs.
func (r *Runtime) RunDue(last bool) {
	if last {
		r.lastSeq = r.timerSeq
		defer func() { r.lastSeq = 0 }()
	}
	r.runDue()
}
