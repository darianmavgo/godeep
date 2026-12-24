package share

import (
	"context"
	"errors"
	"runtime/metrics"
	"sync/atomic"
	"time"
)

// ErrMemory ends the scripts of a group that hold more than they may.
var ErrMemory = errors.New("Out of Memory")

// Memory keeps one group from taking the memory of all. Go doesn't know which
// goroutine a piece of memory belongs to. So once the whole program has more
// than one group may, each script that runs looks what it holds itself.
type Memory struct {
	limit uint64 // of one isolate, as V8 has it
	all   uint64 // of the program: beyond that, a group may have a third of it
	used  func() uint64
	round atomic.Uint32 // goes up when scripts are to look
	tight atomic.Bool   // there is more than all
}

// NewMemory limits each group to limit bytes, and to less when the program has
// more than all.
func NewMemory(limit, all uint64) *Memory { return &Memory{limit: limit, all: all, used: heapBytes} }

func heapBytes() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

const watchEvery = 50 * time.Millisecond

// Watch looks after the memory until ctx ends. It is to run on a goroutine of
// its own.
func (m *Memory) Watch(ctx context.Context) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for at := uint64(0); ; {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			at = m.look(at)
		}
	}
}

// look begins a round if the program has grown by a quarter since the one that
// began at at bytes, and returns when the last one did.
func (m *Memory) look(at uint64) uint64 {
	n := m.used()
	m.tight.Store(n > m.all)
	switch {
	case n < at/2 || n <= min(m.limit, m.all):
		return 0
	case n < at+at/4:
		return at
	}
	m.round.Add(1)
	return n
}

// Rounds is how often scripts were to look at what they hold.
func (m *Memory) Rounds() uint32 { return m.round.Load() }

// most is what a group may have now.
func (m *Memory) most() uint64 {
	if m.tight.Load() {
		return min(m.limit, m.all/3)
	}
	return m.limit
}

// Limit makes m look after the scripts of g. It is to be called before they run.
func (g *Group) Limit(m *Memory) { g.memory = m }

// Round is a number that changes when a script is to look at its context soon.
func (r *Runner) Round() *atomic.Uint32 {
	if r == nil || r.g.memory == nil {
		return nil
	}
	return &r.g.memory.round
}

// OnFail makes fn hear, once, why the scripts of g were ended. It is called on
// the goroutine of the script, and must not wait for that.
func (g *Group) OnFail(fn func(error)) { g.onFail = fn }

// Fail ends the scripts of g.
func (g *Group) Fail(err error) {
	if g.failed.CompareAndSwap(nil, &err) && g.onFail != nil {
		g.onFail(err)
	}
}

// Failed is why the scripts of g were ended, or nil.
func (g *Group) Failed() error {
	if g != nil {
		if e := g.failed.Load(); e != nil {
			return *e
		}
	}
	return nil
}

func (r *Runner) checkMemory() {
	m := r.g.memory
	if m == nil || r.Size == nil {
		return
	}
	n := m.round.Load()
	if n == r.round {
		return
	}
	r.round = n
	if r.Size() > m.most() {
		r.g.Fail(ErrMemory)
	}
}
