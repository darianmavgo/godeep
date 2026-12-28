package content

import (
	"context"
	"net/url"
	"time"

	"github.com/darianmavgo/gomium/web/js"
)

// steered reports whether the developer tools let time pass for p.
func (p *Page) steered() bool { return p.emu.Emulation != nil && p.emu.Time.Steers() }

// inTime runs fn, which the clock of p has to go for, now or once it does.
func (p *Page) inTime(fn func()) {
	if p.steered() && p.Runtime != nil {
		p.Runtime.After(0, fn)
		return
	}
	fn()
}

// inTime has the document at u, that is markup, come in only while its clock isn't halted:
// until then the page is empty. came is to be called once the page is in the window, unless
// ctx ends.
func (o *Options) inTime(ctx context.Context, u *url.URL, markup string) (came func()) {
	if o.Answer == nil && o.Incoming == nil || o.Emulation == nil || !o.Emulation.Time.Steers() {
		return func() {}
	}
	s := o.Emulation.Time
	came = s.Coming()
	context.AfterFunc(ctx, came)
	if o.IframeDepth > 0 { // the page around it waits for it
		came()
	}
	if !s.Halted() || o.Incoming == nil && XMLType(o.Header, u) != "" {
		return came
	}
	if o.Incoming == nil {
		o.Incoming = NewIncoming()
		o.Incoming.head, o.Incoming.res, o.Incoming.charset = o.Answer, o.Answer, o.Charset
		o.Incoming.body, o.Incoming.size, o.Incoming.ended = []byte(markup), len(markup), true
		o.AsyncImages = true // as for every page that comes in parts
	}
	in, spawn := o.Incoming, spawner(o.Spawn)
	in.hold, in.held = s, func() {
		spawn(func(context.Context) {
			select {
			case <-s.Resumed():
				in.tell()
			case <-ctx.Done():
			}
		})
	}
	return came
}

// startTime is how long the goroutine of a request may take to begin.
const startTime = 5 * time.Millisecond

// withFrames calls fn with p and the pages in its frames.
func (p *Page) withFrames(fn func(*Page)) {
	fn(p)
	for _, f := range p.frames {
		if f.page != nil {
			f.page.withFrames(fn)
		}
	}
}

// steer lets time pass once p and its frames have nothing to do before that, and runs what
// is due then. It reports whether there is more to do right away.
func (p *Page) steer() (more bool) {
	s := p.emu.Time
	if p.steers.came != nil {
		p.steers.came()
	}
	for begun := time.Now(); time.Since(begun) < tickBudget; {
		var next time.Time
		var busy, due bool
		waits := 0
		p.withFrames(func(q *Page) {
			if q.goesOn() {
				s.Soon()
			}
			for _, f := range q.frames {
				busy = busy || f.asked
			}
			if q.Runtime == nil {
				return
			}
			waits += q.Runtime.Waits()
			busy = busy || !q.loaded
			at, now := q.Runtime.NextDue()
			due = due || now || q.hasPosted()
			if !at.IsZero() && (next.IsZero() || at.Before(next)) {
				next = at
			}
		})
		over := s.Over()
		if !over && (s.Halted() || due && !s.Starved()) {
			return due && !s.Halted()
		}
		if waits > p.steers.waits {
			p.steers.since = time.Now()
		}
		p.steers.waits = waits
		if !over && waits > s.Open() && time.Since(p.steers.since) < startTime {
			return false // it began at this time, not at the one that comes
		}
		last := over
		if !over {
			var passed bool
			if passed, last = s.Pass(next, busy || waits > 0); !passed {
				return false
			}
		}
		var l []*js.Runtime
		p.withFrames(func(q *Page) {
			if q.Runtime != nil {
				l = append(l, q.Runtime)
			}
		})
		for _, r := range l {
			r.RunDue(last)
		}
		if len(l) == 0 {
			return false
		}
	}
	return true
}

// steers is what steer remembers.
type steers struct {
	came  func()    // says that the page is in the window (Emulation.inTime)
	waits int       // the work under way
	since time.Time // when it became more
}

// steerWait is when to call steer again.
func (p *Page) steerWait() time.Duration {
	if p.emu.Time.Halted() {
		return 0
	}
	return 2 * time.Millisecond
}
