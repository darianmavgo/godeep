package trace

import (
	"slices"
	"sync"
	"time"

	"godeep/board/clock"
)

// Work is what a page's time goes to, for the Performance monitor.
type Work int

const (
	Other   Work = iota // of a task
	Command             // of the developer tools, with the scripts that they run
	Script
	Style
	Layout
	works
)

// Totals are what a Meter has counted.
type Totals struct {
	Layouts, Styles int
	Took            [works]time.Duration // each without the others that went on in it
	Compiling       time.Duration        // of scripts, which is a part of the others
}

// Task is the time of everything.
func (t *Totals) Task() (d time.Duration) {
	for _, w := range t.Took {
		d += w
	}
	return d
}

// Meter adds up what the pages of a tab do while someone wants to know.
type Meter struct {
	mu    sync.Mutex
	users int
	all   Totals
}

// Measure has the work of the pages counted until stop is called.
func (s *Slot) Measure() (m *Meter, stop func()) {
	m = &s.meter
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users++
	s.measured.Store(true)
	return m, sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.users--
		s.measured.Store(m.users > 0)
	})
}

// Totals are those up to now, but for what p, which may be nil, does right now: that is
// in it up to here if p's goroutine asks.
func (m *Meter) Totals(p *Page) Totals {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p != nil && len(p.working.of) > 0 {
		p.working.turn(m)
	}
	return m.all
}

// Compiled counts the compiling of a script.
func (p *Page) Compiled(took time.Duration) {
	if p.Measured() {
		m := &p.slot.meter
		m.mu.Lock()
		m.all.Compiling += took
		m.mu.Unlock()
	}
}

// working is what a page and its frames are at: each is a part of the one before it. The
// Meter's mu guards it, as a frame that loads works beside the page.
type working struct {
	of    []begun
	since time.Time
	last  int
}

type begun struct {
	what Work
	nr   int
}

// turn counts the time since the last one for the innermost work. m is locked.
func (w *working) turn(m *Meter) {
	now := clock.Now()
	if n := len(w.of); n > 0 {
		m.all.Took[w.of[n-1].what] += now.Sub(w.since)
	}
	w.since = now
}

// Measured reports whether the work of the page is counted now. That of workers isn't.
func (p *Page) Measured() bool { return p != nil && p.in == nil && p.slot.measured.Load() }

// Work is the begin of some; the function that it returns ends it, and with it what
// has begun since. done says that it is one more layout, or of the styles.
func (p *Page) Work(what Work) (end func(done bool)) {
	if !p.Measured() {
		return func(bool) {}
	}
	m, w := &p.slot.meter, p.working
	m.mu.Lock()
	defer m.mu.Unlock()
	w.turn(m)
	if n := len(w.of); n > 0 && (what == Other || what == Script && w.of[n-1].what == Command) {
		what = w.of[n-1].what
	}
	w.last++
	nr := w.last
	w.of = append(w.of, begun{what, nr})
	return func(done bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		n := slices.IndexFunc(w.of, func(b begun) bool { return b.nr == nr })
		if n < 0 {
			return
		}
		w.turn(m)
		w.of = w.of[:n]
		if done {
			switch what {
			case Style:
				m.all.Styles++
			case Layout:
				m.all.Layouts++
			}
		}
	}
}
