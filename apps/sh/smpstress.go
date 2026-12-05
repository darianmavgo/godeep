package sh

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/kernel/proc"
)

// testSMPStress drives the scheduler across every core the way SMP on the
// Mac (no timer interrupt; preemption by idle cores' Retake and loop
// back-edge checks, GOEXPERIMENT=preemptibleloops) is most likely to
// break, and fails with what broke:
//
//  1. ping-pong between goroutine pairs (one wake-up per message, across
//     cores): stalls if a wake-up (godeep.Wake) is lost;
//  2. stop-the-world with every core but one in a call-free loop: each
//     runtime.GC must reach the loops (back-edge preemption);
//  3. timers while those loops run: a sleeper must wake on time;
//  4. every core busy: how long a woken goroutine waits for a core. With
//     a timer interrupt (Parallels) about a 10 ms timeslice; without one
//     (the Mac) until a loop ends. Measured, not failed, below 2 s past
//     the loops' end.
//
// Then the runtime's own counts (runtime/metrics): scheduling latency and
// how long stopping the world took.
func testSMPStress(ctx context.Context, env Env) error {
	n := runtime.GOMAXPROCS(0)
	if n < 2 {
		return skipf("one core (GOMAXPROCS 1): nothing to stress")
	}
	if env.Table == nil {
		return skipf("no process table")
	}
	var result error
	child := env.Table.Spawn(ctx, 0, proc.Spec{
		Name: "selftest-smp",
		Main: func(ctx context.Context, p *proc.Proc) error {
			result = smpStress(ctx, p, n)
			return nil
		},
	})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("selftest-smp: %v", err)
	}
	return result
}

func smpStress(ctx context.Context, p *proc.Proc, n int) error {
	g := goer{p: p}
	var notes []string

	// 1. ping-pong
	const trips = 2000
	pairs := n
	var done atomic.Int64
	var wg sync.WaitGroup
	for range pairs {
		ping, pong := make(chan int), make(chan int)
		g.goWG(&wg, func() {
			for i := range trips {
				ping <- i
				<-pong
				done.Add(1)
			}
			close(ping)
		})
		g.goWG(&wg, func() {
			for v := range ping {
				pong <- v
			}
		})
	}
	t0 := time.Now()
	if g.refused {
		return errors.New("p.Go refused")
	}
	if !g.waitFor(ctx, &wg, 10*time.Second) {
		return fmt.Errorf("ping-pong stalled: %d of %d round trips after 10s (a lost wake-up between cores?)", done.Load(), pairs*trips)
	}
	pp := time.Since(t0)
	notes = append(notes, fmt.Sprintf("ping-pong: %d round trips on %d pairs in %v (%v each)", pairs*trips, pairs, pp.Round(time.Millisecond), (pp/time.Duration(pairs*trips)).Round(10*time.Nanosecond)))

	// 2 + 3: n-1 loops, GC and a sleeper alongside
	iters := loopRate()
	const busy = 600 * time.Millisecond
	loops := g.spin(n-1, iters*uint64(busy/time.Millisecond))
	var gcs []time.Duration
	for range 3 {
		g0 := time.Now()
		runtime.GC()
		gcs = append(gcs, time.Since(g0))
	}
	late := time.Duration(0)
	for range 10 {
		s0 := time.Now()
		time.Sleep(2 * time.Millisecond)
		late = max(late, time.Since(s0)-2*time.Millisecond)
	}
	if !g.waitFor(ctx, loops, 30*time.Second) {
		return fmt.Errorf("%d call-free loops of ~%v didn't finish in 30s", n-1, busy)
	}
	worst := max(gcs[0], gcs[1], gcs[2])
	notes = append(notes, fmt.Sprintf("GC with %d of %d cores looping: %v %v %v; 2ms sleeps late by up to %v", n-1, n,
		gcs[0].Round(time.Microsecond), gcs[1].Round(time.Microsecond), gcs[2].Round(time.Microsecond), late.Round(time.Microsecond)))
	if worst > time.Second {
		return fmt.Errorf("%s\nstop-the-world took %v with %d cores in loops: preemption doesn't reach a looping goroutine", strings.Join(notes, "\n"), worst, n-1)
	}
	if late > 250*time.Millisecond {
		return fmt.Errorf("%s\na 2ms sleep woke %v late while %d cores looped: timers on a busy core aren't run", strings.Join(notes, "\n"), late, n-1)
	}

	// 4. every core busy: wake-up latency
	const allBusy = 300 * time.Millisecond
	loops = g.spin(n, iters*uint64(allBusy/time.Millisecond))
	woke := make(chan time.Duration, 1)
	g.go1(func() { // made runnable now; how long until it runs?
		s0 := time.Now()
		time.Sleep(time.Millisecond)
		woke <- time.Since(s0) - time.Millisecond
	})
	var wait time.Duration
	select {
	case wait = <-woke:
	case <-time.After(allBusy + 2*time.Second):
		return fmt.Errorf("%s\nwith every core in a loop, a woken goroutine waited more than %v", strings.Join(notes, "\n"), allBusy+2*time.Second)
	case <-ctx.Done():
		return ctx.Err()
	}
	g.waitFor(ctx, loops, 30*time.Second)
	notes = append(notes, fmt.Sprintf("every core looping for %v: a woken goroutine waited %v for a core", allBusy, wait.Round(time.Microsecond)))
	notes = append(notes, schedLatencies()...)
	return passed{strings.Join(notes, "\n")}
}

var loopSink atomic.Uint64

// loop runs a call-free loop: only a back-edge preemption check
// (preemptibleloops) or an interrupt can take its core.
func loop(n uint64) uint64 {
	x := uint64(1)
	for i := uint64(0); i < n; i++ {
		x = x*6364136223846793005 + 1442695040888963407
	}
	return x
}

// loopRate is loop iterations per millisecond on this core.
func loopRate() uint64 {
	const n = 1 << 22
	t := time.Now()
	loopSink.Add(loop(n))
	d := max(time.Since(t), time.Microsecond)
	return max(1, uint64(n*int64(time.Millisecond)/int64(d)))
}

// goer starts the stress's goroutines in its Proc (p.Go).
type goer struct {
	p       *proc.Proc
	refused bool
}

func (g *goer) go1(fn func()) {
	if !g.p.Go(func(context.Context) { fn() }) {
		g.refused = true
	}
}

func (g *goer) goWG(wg *sync.WaitGroup, fn func()) {
	wg.Add(1)
	if !g.p.Go(func(context.Context) { defer wg.Done(); fn() }) {
		wg.Done()
		g.refused = true
	}
}

func (g *goer) spin(k int, iters uint64) *sync.WaitGroup {
	var wg sync.WaitGroup
	for range k {
		g.goWG(&wg, func() { loopSink.Add(loop(iters)) })
	}
	return &wg
}

func (g *goer) waitFor(ctx context.Context, wg *sync.WaitGroup, d time.Duration) bool {
	c := make(chan struct{})
	g.go1(func() { wg.Wait(); close(c) })
	select {
	case <-c:
		return true
	case <-time.After(d):
		return false
	case <-ctx.Done():
		return false
	}
}

// schedLatencies: the runtime's own scheduler measurements since boot.
func schedLatencies() []string {
	names := []string{"/sched/latencies:seconds", "/sched/pauses/stopping/gc:seconds", "/sched/pauses/total/gc:seconds"}
	samples := make([]metrics.Sample, len(names))
	for i, n := range names {
		samples[i].Name = n
	}
	metrics.Read(samples)
	var out []string
	for _, s := range samples {
		if s.Value.Kind() != metrics.KindFloat64Histogram {
			continue
		}
		h := s.Value.Float64Histogram()
		var total, acc uint64
		for _, c := range h.Counts {
			total += c
		}
		if total == 0 {
			continue
		}
		var p99, maxv float64
		for i, c := range h.Counts {
			if c == 0 {
				continue
			}
			hi := h.Buckets[i+1]
			if hi > 1e9 {
				hi = h.Buckets[i]
			}
			acc += c
			if p99 == 0 && acc*100 >= total*99 {
				p99 = hi
			}
			maxv = hi
		}
		out = append(out, fmt.Sprintf("%s: %d samples, p99 <= %v, max <= %v", s.Name, total,
			time.Duration(p99*1e9).Round(time.Microsecond), time.Duration(maxv*1e9).Round(time.Microsecond)))
	}
	return out
}
