package applem1

import (
	"strings"
	"testing"
)

const ms = int64(1e6)

// a two-core state: P0 running goroutine 7 on core 0, P1 idle with core
// 1's M asleep and its idle loop turning
func twoCores(now int64) *watchState {
	s := &watchState{Now: now, GOMAXPROCS: 2, NP: 2, NM: 2, Cores: 2, Retakes: 1}
	s.P[0] = watchP{ID: 0, Status: pRunning, Tick: 5, M: 0}
	s.P[1] = watchP{ID: 1, Status: pIdle, M: -1}
	s.M[0] = watchM{ID: 0, Core: 0, P: 0, HasG: true, G: watchG{ID: 7, Status: gRunning, StartPC: 0x1234}}
	s.M[1] = watchM{ID: 1, Core: 1, P: -1, Blocked: true}
	s.Beat[1] = now
	return s
}

func run(w *watcher, s *watchState) string { return string(w.check(s)) }

// the symbol table, for 0x1234 only (pure lookup: no runtime involved)
func init() {
	watchFuncName = func(pc uintptr) string {
		if pc == 0x1234 {
			return "main.spin"
		}
		return ""
	}
}

func TestWatchNamesFallBackToPCs(t *testing.T) {
	var b watchBuf
	writeG(&b, &watchG{ID: 3, Status: gWaiting, Wait: 7, StartPC: 0xbeef, AtPC: 0x1234})
	if got := string(b.bytes()); got != "goroutine 3 (0xbeef) waiting [wait 7] at main.spin" {
		t.Fatal(got)
	}
}

func TestWatchQuietWhenHealthy(t *testing.T) {
	var w watcher
	for i := int64(0); i < 40; i++ {
		s := twoCores(i * 250 * ms)
		s.P[0].Tick = uint32(i) // schedules every snapshot
		s.Retakes = uint64(i)
		if r := run(&w, s); r != "" {
			t.Fatalf("at %dms: %q", i*250, r)
		}
	}
}

func TestWatchNoSchedulingPoint(t *testing.T) {
	var w watcher
	var got string
	for i := int64(0); i <= 12; i++ {
		s := twoCores(i * 250 * ms)
		s.P[0].Preempt = true
		got += run(&w, s)
	}
	if strings.Count(got, "HANG") != 1 {
		t.Fatalf("want one report, got %q", got)
	}
	for _, want := range []string{"no scheduling point for 2000ms", "P0 on core 0 (M0)", "goroutine 7 (main.spin) running", "asked to yield", "Retake last ran"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	s := twoCores(13 * 250 * ms)
	s.P[0].Tick++
	if r := run(&w, s); !strings.Contains(r, "P0 scheduled again after") {
		t.Fatalf("recovery: %q", r)
	}
}

func TestWatchStopTheWorldStuck(t *testing.T) {
	var w watcher
	var got string
	for i := int64(0); i <= 9; i++ {
		s := twoCores(i * 250 * ms)
		s.P[0].Tick = uint32(i) // keep rule 2 quiet: only STW here
		s.GCWaiting, s.StopWait = true, 1
		s.P[1].Status = pGCStop
		got += run(&w, s)
	}
	if !strings.Contains(got, "HANG stop-the-world not done after 2000ms: still waiting for 1 of 2 Ps") ||
		!strings.Contains(got, "  P0 on core 0 (M0): goroutine 7") || strings.Contains(got, "P1") {
		t.Fatalf("report:\n%s", got)
	}
	if r := run(&w, twoCores(10*250*ms)); !strings.Contains(r, "stop-the-world finished after 2500ms") {
		t.Fatalf("recovery: %q", r)
	}
}

func TestWatchSafePointStuck(t *testing.T) {
	stuck := func(i int64) *watchState {
		s := twoCores(i * 250 * ms)
		s.P[0].Tick = uint32(i) // only the safe-point rule here
		s.SafeWait = 1
		return s
	}
	var w watcher
	var got string
	for i := int64(0); i <= 12; i++ {
		s := stuck(i)
		s.P[1].SafePoint = true
		got += run(&w, s)
	}
	if strings.Count(got, "HANG") != 1 ||
		!strings.Contains(got, "HANG safe-point round (GC mark termination) not done after 2000ms: still waiting for 1 of 2 Ps") ||
		!strings.Contains(got, "  idle P1 (no M)") || strings.Contains(got, "P0") {
		t.Fatalf("report:\n%s", got)
	}
	if r := run(&w, twoCores(13*250*ms)); !strings.Contains(r, "safe-point round finished after 3250ms") {
		t.Fatalf("recovery: %q", r)
	}

	// every P ran it, yet the round waits
	w, got = watcher{}, ""
	for i := int64(0); i <= 8; i++ {
		got += run(&w, stuck(i))
	}
	if !strings.Contains(got, "every P has run it") {
		t.Fatalf("report:\n%s", got)
	}

	// a new round in each GC cycle is no hang
	w = watcher{}
	for i := int64(0); i <= 40; i++ {
		s := stuck(i)
		s.GCCycles = uint32(i)
		if r := run(&w, s); r != "" {
			t.Fatalf("busy GC reported: %q", r)
		}
	}
}

func TestWatchLostWakeup(t *testing.T) {
	var w watcher
	var got string
	for i := int64(0); i <= 4; i++ {
		s := twoCores(i * 250 * ms)
		s.P[0].Tick = uint32(i)
		s.GlobalRunQ, s.NPIdle = 3, 1
		got += run(&w, s)
	}
	if !strings.Contains(got, "HANG 3 runnable goroutines waited 1000ms with 1 idle Ps and no spinning M") {
		t.Fatalf("report: %q", got)
	}
	s := twoCores(5 * 250 * ms)
	s.GlobalRunQ, s.NPIdle, s.NMSpinning = 3, 1, 1 // someone is looking now
	if r := run(&w, s); !strings.Contains(r, "picked up after") {
		t.Fatalf("recovery: %q", r)
	}
}

func TestWatchSilentCore(t *testing.T) {
	var w watcher
	var got string
	for i := int64(0); i <= 10; i++ {
		s := twoCores(i * 250 * ms)
		s.P[0].Tick = uint32(i)
		s.Beat[1] = 1 // turned once, then never again
		got += run(&w, s)
	}
	if !strings.Contains(got, "HANG core 1: its M1 sleeps, but the core left its idle loop") {
		t.Fatalf("report: %q", got)
	}
	if r := run(&w, twoCores(11*250*ms)); !strings.Contains(r, "core 1 idle loop turning again") {
		t.Fatalf("recovery: %q", r)
	}
}

// It runs inside the runtime's semasleep: no allocation, ever.
func TestWatchDoesNotAllocate(t *testing.T) {
	var w watcher
	s := twoCores(0)
	s.GCWaiting, s.StopWait, s.GlobalRunQ, s.NPIdle = true, 1, 2, 1
	s.SafeWait, s.P[1].SafePoint = 1, true
	i := int64(0)
	allocs := testing.AllocsPerRun(100, func() {
		i++
		s.Now = i * 500 * ms
		w.check(s)
		w.status(s)
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per check", allocs)
	}
}

func TestWatchStatus(t *testing.T) {
	var w watcher
	s := twoCores(3000 * ms)
	s.Beat[1] = 2990 * ms
	s.Cores, s.Step[2] = 3, 3 // a parked core (godeep.smp.hold)
	got := string(w.status(s))
	for _, want := range []string{"smp watch: GOMAXPROCS 2", "core 2: no M (alive, waiting for an M)", "core 0: P0 goroutine 7 (main.spin) running", "core 1: idle; idle loop 10ms ago"} {
		if !strings.Contains(got, want) {
			t.Errorf("status lacks %q:\n%s", want, got)
		}
	}
}

func TestWatchBufTruncates(t *testing.T) {
	var b watchBuf
	for i := 0; i < 1000; i++ {
		b.s("0123456789")
		b.u(1234567890)
	}
	if b.n != len(b.b) {
		t.Fatalf("n = %d, want %d", b.n, len(b.b))
	}
}
