// Package share gives each tab its share of the processor. In Chromium a tab is
// a process, and the system runs those of tabs that nobody sees with what the
// others leave. Here all tabs are goroutines of one program, and Go's scheduler
// treats them alike. So the scripts of tabs behind take breaks when there are
// more of them than processors to spare.
//
// A script looks from time to time whether its context has ended. Context makes
// it take its breaks there: nothing is held meanwhile, and a tab that is shown
// goes on at once.
package share

import (
	"context"
	"runtime"
	"sync/atomic"
	"time"
)

const (
	slice = 4 * time.Millisecond   // a script runs that long between breaks
	nap   = 10 * time.Millisecond  // the longest sleep before it looks again
	rest  = 200 * time.Millisecond // the longest break
)

// Processors are what all tabs share.
type Processors struct {
	scripts atomic.Int32 // of tabs behind that run now
	groups  atomic.Int32 // tabs behind that have any
	starts  atomic.Int32 // engines that Begin lets start now
	n       func() int
}

// All are the processors of the computer.
var All = &Processors{n: func() int { return runtime.GOMAXPROCS(0) }}

// Only are n processors, for tests.
func Only(n int) *Processors { return &Processors{n: func() int { return n }} }

// spare is how many processors tabs behind may fill: three quarters. Of a
// single one they get a quarter of the time.
func (c *Processors) spare() float64 {
	n := c.n()
	if n <= 1 {
		return 0.25
	}
	return float64(n - max(1, n/4))
}

// Group is a tab, or the tabs that can reach each other's windows, with their
// frames and workers.
type Group struct {
	cpus   *Processors
	behind atomic.Bool
	mu     chan struct{} // held while the counts change
	n      int32         // scripts that run
	count  atomic.Int32  // n, for others
	rested atomic.Int64

	memory *Memory
	failed atomic.Pointer[error]
	onFail func(error)
}

// New makes a group that is shown.
func New(cpus *Processors) *Group {
	return &Group{cpus: cpus, mu: make(chan struct{}, 1)}
}

// Apart is a group with the same processors and memory as g, for scripts that go on
// when those of g have ended, or nil if g is.
func (g *Group) Apart() *Group {
	if g == nil {
		return nil
	}
	o := New(g.cpus)
	o.memory = g.memory
	return o
}

func (g *Group) add(d int32) {
	g.mu <- struct{}{}
	defer func() { <-g.mu }()
	was := g.n
	g.n += d
	g.count.Store(g.n)
	if g.behind.Load() {
		g.tell(was, g.n)
	}
}

// tell changes what the processors know of g from was scripts to is.
func (g *Group) tell(was, is int32) {
	g.cpus.scripts.Add(is - was)
	if was == 0 && is > 0 {
		g.cpus.groups.Add(1)
	} else if was > 0 && is == 0 {
		g.cpus.groups.Add(-1)
	}
}

// SetBehind says whether nobody sees the group. Any goroutine may.
func (g *Group) SetBehind(behind bool) {
	if g == nil {
		return
	}
	g.mu <- struct{}{}
	defer func() { <-g.mu }()
	if g.behind.Load() == behind {
		return
	}
	g.behind.Store(behind)
	if behind {
		g.tell(0, g.n)
	} else {
		g.tell(g.n, 0)
	}
}

// Behind is what SetBehind was last told.
func (g *Group) Behind() bool { return g != nil && g.behind.Load() }

// Rested is how long scripts of g have slept for others, all together.
func (g *Group) Rested() time.Duration { return time.Duration(g.rested.Load()) }

// part is how much of the time a script of g may run now, up to 1. Groups have
// equal shares, however many scripts they run.
func (g *Group) part() float64 {
	if !g.behind.Load() {
		return 1
	}
	spare := g.cpus.spare()
	all, groups, own := float64(g.cpus.scripts.Load()), float64(g.cpus.groups.Load()), float64(g.count.Load())
	if all <= spare || groups < 1 || own < 1 {
		return 1
	}
	return min(1, spare/groups/own)
}

// Begin waits until a script engine of the context's group may start, and done
// is to be called when it has. A start is long work without breaks, and a page
// may ask for any number of workers at once. Their starts leave processors to
// what is shown: those of a tab behind take a third of the spare ones.
func Begin(ctx context.Context) (done func()) {
	g := From(ctx)
	if g == nil {
		return func() {}
	}
	c := g.cpus
	for ctx.Err() == nil {
		most := c.spare()
		if g.behind.Load() {
			most /= 3
		}
		now := c.starts.Load()
		if now >= max(1, int32(most)) {
			time.Sleep(nap / 5)
		} else if c.starts.CompareAndSwap(now, now+1) {
			return func() { c.starts.Add(-1) }
		}
	}
	return func() {}
}

type key struct{}

// With returns a context whose scripts belong to g, and those of all contexts
// made of it.
func With(ctx context.Context, g *Group) context.Context { return context.WithValue(ctx, key{}, g) }

// From is the group of ctx, or nil.
func From(ctx context.Context) *Group {
	g, _ := ctx.Value(key{}).(*Group)
	return g
}

// Runner is a goroutine that runs scripts of a group, one task after the other.
// Only that goroutine may use it.
type Runner struct {
	// Size, if set, gives the bytes that the scripts of the goroutine hold.
	Size func() uint64

	g     *Group
	round uint32 // of the memory's
	depth int
	since time.Time // the last break
}

// Runner returns one for a goroutine of g, or nil without a group.
func (g *Group) Runner() *Runner {
	if g == nil {
		return nil
	}
	r := &Runner{g: g}
	if g.memory != nil {
		r.round = g.memory.round.Load()
	}
	return r
}

// Context is ctx for a task that begins now, and end is to be called when it is
// over. A task may begin within another.
func (r *Runner) Context(ctx context.Context) (_ context.Context, end func()) {
	if r == nil {
		return ctx, func() {}
	}
	if r.depth++; r.depth == 1 {
		r.g.add(1)
	}
	return &paced{ctx, r}, func() {
		if r.depth--; r.depth == 0 {
			r.g.add(-1)
		}
	}
}

// paced is a context that takes a break, and looks at the memory, when a script
// asks if it has ended.
type paced struct {
	context.Context
	r *Runner
}

func (c *paced) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	c.r.checkMemory()
	if c.r.g.behind.Load() {
		c.r.pause(c.Context)
		if err := c.Context.Err(); err != nil {
			return err
		}
	}
	return c.r.g.Failed()
}

func (r *Runner) pause(ctx context.Context) {
	now := time.Now()
	ran := now.Sub(r.since)
	if ran < slice {
		return
	}
	part := r.g.part()
	if part >= 1 {
		r.since = now
		return
	}
	// It may have waited for its next task meanwhile, which counts for nothing.
	left := min(time.Duration(float64(min(ran, 4*slice))*(1/part-1)), rest)
	for left > 0 && r.g.behind.Load() && ctx.Err() == nil && r.g.Failed() == nil {
		d := min(left, nap)
		time.Sleep(d)
		r.g.rested.Add(int64(d))
		left -= d
	}
	r.since = time.Now()
}
