//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"fmt"
	"math/bits"
	"runtime"
	"runtime/godeep"
	"sync/atomic"
	"time"

	"godeep/kernel/dev"
)

// Idle. A core whose interrupts are on (irq.go) sleeps in WFI until its
// timer deadline, an IPI (godeep.Wake) or a device interrupt. Before that,
// and on a core where they can't be turned on, it sleeps in WFE, woken by SEV
// and by the generic timer's event stream: CNTKCTL_EL1.EVNTEN makes the
// counter send a wake-up event every time one of its bits flips (Linux turns
// it on for every arm64 CPU, M1 included), about every 0.7 ms, or 1,500
// wake-ups a second to check the deadline. Under software emulation WFE may
// not sleep.

const (
	// Upper bound on one idle call, so the runtime re-checks regularly.
	maxIdle = int64(time.Second)
	// In WFI nothing else turns the idle loop, and the hang monitor
	// (smpwatch) lives on it.
	maxIdleWFI = watchEvery

	cntkctlEVNTEN  = 1 << 2
	cntkctlEVNTDIR = 1 << 3
	cntkctlEVNTI   = 0xf << 4

	idleCompatible = "godeep,wfe-idle"
)

// defined in idle_arm64.s
func read_cntfrq() uint64
func read_cntvct() uint64
func read_cntkctl() uint64
func write_cntkctl(v uint64)
func wfe()

var (
	evntPeriod uint64 // event stream period, counter ticks
	idleBase   uint64 // counter when idle accounting started
	idleTicks  atomic.Uint64
	// per core (dev.CPULoad), indexed like smpWoken
	coreIdleTicks [maxCPUs]uint64
	coreIdleFrom  [maxCPUs]uint64 // counter when the idling in progress began, or 0
	idleWakes     atomic.Uint64
)

// initIdle turns on the event stream, about one event per millisecond or
// faster, and installs the idle hook.
func initIdle() {
	// An event every 2^(EVNTI+1) ticks; pick the largest period <= 1 ms.
	n := bits.Len64(read_cntfrq()/1000) - 2
	n = max(0, min(n, 15))
	write_cntkctl(read_cntkctl()&^(cntkctlEVNTI|cntkctlEVNTDIR) | uint64(n)<<4 | cntkctlEVNTEN)
	evntPeriod = 1 << (n + 1)
	idleBase = read_cntvct()
	godeep.Idle = idle
}

// idle is the runtime's idle hook (godeep.Idle). until == 0 means "no timer
// pending": sleep maxIdle. With one core nothing but a timer can make a
// goroutine runnable while it idles in WFE; with several, godeep.Wake
// (smp.go) also ends the sleep. It may return early: the runtime checks again.
func idle(until int64) {
	end := nanotime() + maxIdle
	if until > 0 && until < end {
		end = until
	}
	c0 := read_cntvct()
	var n uint64
	core := coreIndex()
	atomic.StoreUint64(&coreIdleFrom[core], c0)
	woken := &smpWoken[core]
	retake := godeep.Retake
	if atomic.LoadUint32(&coreIRQ[core]) == coreOff && irqReady.Load() {
		irqCoreOn(core)
	}
	if atomic.LoadUint32(&coreIRQ[core]) == coreOn {
		if retake != nil { // for a core still without its own tick
			retake()
		}
		now := nanotime()
		smpBeatAndWatch(core, now)
		idleWFI(core, min(end, now+maxIdleWFI))
		d := read_cntvct() - c0
		idleTicks.Add(d)
		atomic.StoreUint64(&coreIdleFrom[core], 0)
		atomic.AddUint64(&coreIdleTicks[core], d)
		idleWakes.Add(1)
		return
	}
	for nanotime() < end {
		if atomic.SwapUint32(woken, 0) != 0 {
			break // godeep.Wake: there's work for this core
		}
		// No timer interrupt here: every idle core does sysmon's
		// timeslice check (throttled to 1 ms inside); a goroutine marked
		// yields at its next loop back-edge (GOEXPERIMENT=preemptibleloops)
		if retake != nil {
			retake()
		}
		smpBeatAndWatch(core, nanotime())
		wfe()
		n++
	}
	d := read_cntvct() - c0
	idleTicks.Add(d)
	atomic.StoreUint64(&coreIdleFrom[core], 0)
	atomic.AddUint64(&coreIdleTicks[core], d)
	idleWakes.Add(n)
}

// CPUIdle is each core's time in the idle loop since boot (dev.CPULoad).
func (idleStats) CPUIdle() []time.Duration {
	n := max(1, int(atomic.LoadUint32(&smpN)))
	freq := read_cntfrq()
	out := make([]time.Duration, min(n, maxCPUs))
	for i := range out {
		t := atomic.LoadUint64(&coreIdleTicks[i])
		from := atomic.LoadUint64(&coreIdleFrom[i])
		for again := atomic.LoadUint64(&coreIdleTicks[i]); again != t; again = atomic.LoadUint64(&coreIdleTicks[i]) {
			t, from = again, atomic.LoadUint64(&coreIdleFrom[i]) // it woke meanwhile
		}
		if now := read_cntvct(); from != 0 && now > from {
			t += now - from // what it is sleeping right now
		}
		out[i] = time.Duration(t/freq*1e9 + t%freq*1e9/freq)
	}
	return out
}

// idleStats is lsdev's view of the idle loop. If WFE didn't sleep, the
// wake-up rate would be in the millions per second, not ~1,500.
type idleStats struct{}

func (idleStats) Devices() []string {
	total := read_cntvct() - idleBase
	if total == 0 || evntPeriod == 0 {
		return []string{"not started"}
	}
	freq := read_cntfrq()
	secs := float64(total) / float64(freq)
	info := SMPInfo()
	if st := smpSteps(); st != "" {
		info += "; not running Go yet: " + st
	}
	return []string{info, "interrupts: " + irqSummary(), fmt.Sprintf("WFI, or WFE + event stream every %v: %.1f%% idle (all cores), %.0f wake-ups/s",
		time.Duration(evntPeriod*uint64(time.Second)/freq).Round(time.Microsecond),
		100*float64(idleTicks.Load())/float64(total)/float64(max(1, runtime.GOMAXPROCS(0))), float64(idleWakes.Load())/secs)}
}

// smpStableAfter is how long the cores must run before SMP counts as
// stable for the next boot's crash-loop guard (smpPolicy).
const smpStableAfter = 20 * time.Second

func runIdleStats(ctx context.Context, d *dev.Device) error {
	d.Ready(dev.Lister(idleStats{}))
	// Once the cores run: after a while, two garbage collections (each
	// stops the world on every core), then mark SMP stable in the boot
	// log. A boot that dies before this leaves the next one on one core.
	select {
	case <-smpUp:
	case <-ctx.Done():
		return nil
	}
	t := time.NewTimer(smpStableAfter)
	select {
	case <-t.C:
	case <-ctx.Done():
		t.Stop()
		return nil
	}
	runtime.GC()
	runtime.GC()
	running := 0
	for i := 1; i < int(atomic.LoadUint32(&smpN)) && i < maxCPUs; i++ {
		if atomic.LoadUint32(&smpStep[i]) >= 5 {
			running++
		}
	}
	msg := fmt.Sprintf("%s (%s; %d other cores ran Go; 2 GCs across them)", smpMarkStable, SMPInfo(), running)
	blog(msg + "\n")
	d.Logf("%s", msg)
	<-ctx.Done()
	return nil
}
