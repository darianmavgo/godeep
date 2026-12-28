package js

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// Sampler looks at regular times at which functions of a page's scripts run, and adds
// that to the profiles that are being recorded. It goes on from page to page.
type Sampler struct {
	every time.Duration
	asked atomic.Int64 // when, in Unix nanoseconds; 0: answered

	mu       sync.Mutex
	rt       *Runtime
	timer    *time.Timer
	profiles []*v8.Profile
	missed   []time.Time // looks without an answer: nothing ran, or it was slow to answer
}

func NewSampler() *Sampler { return &Sampler{every: time.Millisecond} }

// Every sets how often it looks, unless it does so already.
func (s *Sampler) Every(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.profiles) == 0 {
		s.every = d
	}
}

// On goes over to the scripts of r, which may be nil. Only the goroutine of the page may
// ask, as for Start and Stop.
func (s *Sampler) On(r *Runtime) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rt != nil && s.rt != r {
		s.rt.v8iso.OnAsk(v8.AskSample, nil)
	}
	if s.rt = r; r != nil && len(s.profiles) > 0 {
		r.v8iso.OnAsk(v8.AskSample, s.take)
	}
}

// take is called by the engine, between two steps of a script.
func (s *Sampler) take(context.Context) error {
	if s.asked.Swap(0) == 0 {
		return nil // too late: nothing ran then
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest(s.rt.busySince())
	for _, p := range s.profiles {
		p.Take(s.rt.v8iso)
	}
	return nil
}

// rest adds the looks before a time, when no script ran. Those after it are left out: the
// next one that is answered stands for them.
func (s *Sampler) rest(before time.Time) {
	for _, at := range s.missed {
		if at.Before(before) {
			for _, p := range s.profiles {
				p.Rest(at, false)
			}
		}
	}
	s.missed = s.missed[:0]
}

// busySince is when the task that runs began.
func (r *Runtime) busySince() time.Time {
	now := time.Now()
	if r.tasks > 0 {
		return now.Add(r.taskAt - r.clock.Now())
	}
	return now
}

// Start begins a profile.
func (s *Sampler) Start() *v8.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest(time.Now())
	p := v8.NewProfile()
	if s.profiles = append(s.profiles, p); len(s.profiles) == 1 {
		if s.rt != nil {
			s.rt.v8iso.OnAsk(v8.AskSample, s.take)
		}
		s.timer = time.AfterFunc(s.every, s.look)
	}
	if s.rt != nil {
		for _, o := range s.profiles {
			o.Note(s.rt.v8iso)
		}
	}
	return p
}

// Stop ends p.
func (s *Sampler) Stop(p *v8.Profile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest(time.Now())
	if s.profiles = slices.DeleteFunc(s.profiles, func(o *v8.Profile) bool { return o == p }); len(s.profiles) == 0 && s.timer != nil {
		s.timer.Stop()
		s.timer = nil
		if s.asked.Store(0); s.rt != nil {
			s.rt.v8iso.OnAsk(v8.AskSample, nil)
		}
	}
}

func (s *Sampler) look() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer == nil {
		return
	}
	if at := s.asked.Swap(time.Now().UnixNano()); at != 0 { // no script has run since
		s.missed = append(s.missed, time.Unix(0, at))
	}
	if s.rt != nil {
		s.rt.v8iso.Ask(v8.AskSample)
	}
	s.timer.Reset(s.every)
}

// OnProfile has f told of console.profile and profileEnd, with the functions that run
// then; f may be nil.
func (r *Runtime) OnProfile(f func(begin bool, title string, at []v8.Frame)) {
	if !r.hasInternal {
		return
	}
	if f == nil {
		r.callInternal("__onProfile", value.Null())
		return
	}
	r.callInternal("__onProfile", value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 1 {
			f(a[0].Truthy(), a[1].ToString(), r.v8iso.PageFrames(1))
		}
		return value.Undefined(), nil
	}))
}

// OnStamp has f told of console.timeStamp; f may be nil.
func (r *Runtime) OnStamp(f func(title string)) {
	if !r.hasInternal {
		return
	}
	if f == nil {
		r.callInternal("__onStamp", value.Null())
		return
	}
	r.callInternal("__onStamp", value.FromNative(func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 {
			f(a[0].ToString())
		}
		return value.Undefined(), nil
	}))
}
