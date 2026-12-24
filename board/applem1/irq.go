//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	mbits "math/bits"
	"os"
	"os/signal"
	"runtime"
	"runtime/godeep"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"godeep/arch/arm64"
	"godeep/drivers/apple/aic"
	"godeep/kernel/irq"
	"godeep/kernel/proc"
)

// Interrupts as exceptions on the Mac (after Linux's irq-apple-aic.c).
//
// Three sources, all taken at EL1 (or at EL2 with godeep.el2) on the core's own IRQ stack:
//
//   - IRQ: the AIC2. It picks any core that has IRQs unmasked; reading the
//     event register acknowledges one interrupt and masks its line. irqTop
//     records the line; the "irq" kernel thread hands it to the bridge, and
//     the driver's line.Done() unmasks it.
//   - FIQ: the core's virtual timer (hardwired, not through the AIC). EL2
//     must let it through (VM_TMR_FIQ_ENA_EL2: entry_arm64.s, smp_arm64.s).
//     With godeep.el2 the kernel is at EL2 and its CNTV is EL2's own virtual
//     timer (CNTHV), which FIQs with no enable; VM_TMR_FIQ_ENA_EL2 is 0.
//     It is the 10 ms timeslice tick while the core is busy and the wake-up
//     deadline while it sleeps.
//   - FIQ: Apple's fast IPIs, for godeep.Wake and godeep.Preempt.
//
// The boot starts by polling (interrupts, devices.go), which needs none of
// this. Once the watchdog is armed, so that a mistake here resets the Mac
// instead of hanging it, irqUp switches over. Each core then turns its
// interrupts on from its idle loop (irqCoreOn), after checking, still
// masked, that its timer and IPI really raise a FIQ; a core where they
// don't stays in the WFE idle loop. irqPolicy is the crash guard.

const (
	irqStableAfter = 3 * time.Second
	irqWatchdog    = 10 * time.Second // go ahead without the watchdog after this
	irqSweep       = 100 * time.Millisecond
	tickHz         = 100

	isrFIQ  = 1 << 6
	isrIRQ  = 1 << 7
	isrSErr = 1 << 8

	serrorStill = 1 << 63 // coreSError, with the syndrome
	serrorSeen  = 1 << 62

	aicMaxDies  = 2
	aicMaxWords = 4096 / 32
)

// A core's interrupt state (coreIRQ).
const (
	coreOff     = iota // masked: WFE idle, woken by SEV
	coreOn             // unmasked: WFI idle, woken by timer and IPI
	coreNoTimer        // its timer raised no FIQ: stays off
	coreNoIPI          // its IPI raised no FIQ: stays off
)

var (
	irqReady atomic.Bool // irqUp ran: cores may turn their interrupts on
	aicEvent uint64      // the AIC2's event register
	aicDies  int
	aicWords int

	pendingIRQ  [aicMaxDies][aicMaxWords]uint32 // lines irqTop acknowledged
	coreIRQ     [maxCPUs]uint32
	coreInIdle  [maxCPUs]uint32 // inside idleWFI's masked window
	corePreempt [maxCPUs]uint32 // godeep.Preempt's request
	profHz      atomic.Int32
	tickAt      [maxCPUs]uint64 // when the core's next tick is due (cntvct); only the core uses it
	tickLeft    [maxCPUs]uint64 // what was left of it when the core went idle

	cntIRQ     [maxCPUs]uint32 // AIC interrupts taken as exceptions
	cntTick    [maxCPUs]uint32 // timeslice ticks
	cntTimer   [maxCPUs]uint32 // idle deadlines
	cntIPI     [maxCPUs]uint32
	cntUnknown [maxCPUs]uint32 // exceptions with no source found, still pending
	cntGone    [maxCPUs]uint32 // exceptions whose source was gone on arrival
	cntWFI     [maxCPUs][wfiEnds]uint32
	coreL2C    [maxCPUs][3]uint64 // L2C_ERR_STS, _ADR, _INF then; before coreSError
	coreSError [maxCPUs]uint64    // an SError pending when the core's interrupts went on
	serrorBusy atomic.Bool        // arm64.TakeSError is one core at a time
	cntSwept   atomic.Uint32      // events the fallback sweep found
	irqWhy     atomic.Pointer[string]
)

// What ended an idleWFI (cntWFI).
const (
	wfiFlagged  = iota // woken before it slept
	wfiPast            // the deadline had passed
	wfiDeadline        // slept to the deadline
	wfiIRQ             // an AIC interrupt was pending
	wfiIPI             // an IPI was pending
	wfiFIQ             // another FIQ was pending
	wfiSError          // an SError was pending
	wfiNothing         // WFI returned with nothing pending
	wfiEnds
)

var wfiNames = [wfiEnds]string{"flagged", "past", "deadline", "irq", "ipi", "other fiq", "serror", "nothing"}

// defined in irq_arm64.s
func write_cntv_tval(ticks uint64)
func write_cntv_ctl(ctl uint64)
func read_cntv_ctl() uint64
func write_cntp_ctl(ctl uint64)
func read_isr() uint64
func l2c_err_clear() (sts, adr, inf uint64)
func read_ipi_sr() uint64
func ack_ipi()
func send_ipi_local(v uint64)
func send_ipi_global(v uint64)
func pmu_fiq_off()
func daif_mask_irq()
func daif_unmask_irq()
func wfi()

func setIRQWhy(s string) { irqWhy.Store(&s) }

// irqThread is the "irq" kernel thread: it polls the AIC, then (if the
// policy allows) switches to exceptions and dispatches what they record.
func irqThread(a *aic.AIC, b *irq.Bridge, event uint64, exceptions bool, why string) {
	dispatch := func(kind, id int) {
		if kind == aic.EventIRQ {
			b.Dispatch(id)
		}
	}
	if exceptions && (a.NrDie > aicMaxDies || a.MaxIRQ > aicMaxWords*32) {
		exceptions, why = false, fmt.Sprintf("%d dies of %d lines: more than irqTop records", a.NrDie, a.MaxIRQ)
	}
	if exceptions && (bootEL != 2 || bootE2H != 1) {
		exceptions, why = false, "not entered at EL2 with VHE: the timer FIQ was not let through"
	}
	for start := time.Now(); !exceptions || (watchdog.Load() == nil && time.Since(start) < irqWatchdog); {
		if !exceptions {
			setIRQWhy("polled: " + why)
		}
		a.Drain(dispatch)
		time.Sleep(IRQPoll)
	}
	if err := probeFIQ(); err != nil {
		blog("aic: " + err.Error() + "; polling\n")
		setIRQWhy("polled: " + err.Error())
		for {
			a.Drain(dispatch)
			time.Sleep(IRQPoll)
		}
	}

	c := make(chan os.Signal, 1)
	signal.Notify(c, arm64.IRQ_SIGNAL)
	aicEvent, aicDies, aicWords = event, a.NrDie, a.MaxIRQ/32
	blog(irqMarkOn + "\n")
	godeep.SetProfiler = func(hz int32) { profHz.Store(hz) }
	arm64.IRQHandlerFlags = irqTop
	irqReady.Store(true)
	godeep.Preempt = sendPreempt
	for i := range maxCPUs { // out of WFE, into irqCoreOn
		wake(uint64(i))
	}

	// The sweep is a safety net: were an interrupt not delivered as an
	// exception, its driver would still get it, and cntSwept would say so.
	sweep := time.NewTicker(irqSweep)
	on, stable := time.Now(), false
	for {
		select {
		case <-c:
		case <-sweep.C:
			n, _ := a.Drain(dispatch)
			cntSwept.Add(uint32(n))
			if !stable && time.Since(on) >= irqStableAfter {
				stable = true
				blog(irqMarkStable + " (" + irqSummary() + ")\n")
			}
		}
		for die := range aicDies {
			for w := range aicWords {
				for v := atomic.SwapUint32(&pendingIRQ[die][w], 0); v != 0; v &= v - 1 {
					b.Dispatch(die<<24 | (32*w + mbits.TrailingZeros32(v)))
				}
			}
		}
	}
}

// probeFIQ touches Apple's per-core interrupt registers once from a
// goroutine, where a fault is a panic this catches; in the idle loop and the
// exception it would stop the kernel.
func probeFIQ() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the per-core interrupt registers fault: %v", r)
		}
	}()
	read_ipi_sr()
	ack_ipi()
	pmu_fiq_off()
	return nil
}

// irqCoreOn turns this core's interrupts on (from idle, on g0). It masks
// every FIQ source it doesn't handle, then checks the two it needs.
//
//go:nosplit
func irqCoreOn(core int) {
	daif_mask_irq()
	if read_isr()&isrSErr != 0 {
		for !serrorBusy.CompareAndSwap(false, true) {
		}
		l2c := &coreL2C[core]
		l2c[0], l2c[1], l2c[2] = l2c_err_clear()
		esr := arm64.TakeSError()
		serrorBusy.Store(false)
		if read_isr()&isrSErr != 0 {
			esr |= serrorStill
		}
		atomic.StoreUint64(&coreSError[core], esr|serrorSeen)
	}
	write_cntp_ctl(0)
	write_cntv_ctl(0)
	pmu_fiq_off()
	ack_ipi()

	write_cntv_tval(24) // 1 µs
	write_cntv_ctl(1)
	ok := fiqPending()
	write_cntv_ctl(0)
	if !ok {
		atomic.StoreUint32(&coreIRQ[core], coreNoTimer)
		return
	}
	self := affinity(read_mpidr())
	sendIPI(self, self)
	ok = fiqPending() && read_ipi_sr()&1 != 0
	ack_ipi()
	if !ok {
		atomic.StoreUint32(&coreIRQ[core], coreNoIPI)
		return
	}
	atomic.StoreUint32(&coreIRQ[core], coreOn)
	armTick(core)
	daif_unmask_irq()
}

// fiqPending waits up to 100 µs for a (masked) FIQ to show in ISR_EL1.
//
//go:nosplit
func fiqPending() bool {
	for end := read_cntvct() + read_cntfrq()/10000; read_cntvct() < end; {
		if read_isr()&isrFIQ != 0 {
			return true
		}
	}
	return false
}

//go:nosplit
func sendIPI(from, to uint64) {
	if v, local := ipiTarget(from, to); local {
		send_ipi_local(v)
	} else {
		send_ipi_global(v)
	}
}

// sendPreempt is godeep.Preempt: the target's next exception, this IPI or
// its tick, preempts what it runs.
//
//go:nosplit
func sendPreempt(procid uint64) {
	if procid >= maxCPUs {
		return
	}
	atomic.StoreUint32(&corePreempt[procid], 1)
	if atomic.LoadUint32(&coreIRQ[procid]) == coreOn {
		sendIPI(affinity(read_mpidr()), smpMPIDR[procid])
	}
}

// armTick arms this core's timer for its next timeslice tick (faster while
// the CPU profiler samples).
//
//go:nosplit
func armTick(core int) {
	whole := tickIntervalTicks()
	tickAt[core] = read_cntvct() + whole
	write_cntv_tval(whole)
	write_cntv_ctl(1)
}

//go:nosplit
func tickIntervalTicks() uint64 {
	return read_cntfrq() / uint64(min(max(int64(profHz.Load()), tickHz), 1000))
}

// pauseTick stops this core's tick while it idles, and resumeTick goes on
// with what was left of it. So ticks count the time that the core is busy: if
// each wake-up began a new one, work that takes less than a tick would never
// be sampled, and the CPU profile would miss it. Call both with interrupts
// masked.
//
//go:nosplit
func pauseTick(core int) {
	left := uint64(0)
	if now := read_cntvct(); tickAt[core] > now {
		left = tickAt[core] - now
	}
	tickLeft[core] = left
	write_cntv_ctl(0)
}

//go:nosplit
func resumeTick(core int) {
	left, whole := tickLeft[core], tickIntervalTicks()
	if left == 0 || left > whole {
		left = whole
	}
	tickAt[core] = read_cntvct() + left
	write_cntv_tval(left)
	write_cntv_ctl(1)
}

// irqTop runs inside the exception (arm64.IRQHandlerFlags) on the core that
// took it: no allocation, no locks, nothing that could grow the stack.
//
//go:nosplit
func irqTop() uint32 {
	core := coreIndex()
	res, flags, known := arm64.IRQHandled, uint32(0), false
	if read_ipi_sr()&1 != 0 {
		ack_ipi()
		atomic.AddUint32(&cntIPI[core], 1)
		known = true
	}
	if read_cntv_ctl()&7 == 5 { // enabled, not masked, fired
		known = true
		if atomic.LoadUint32(&coreInIdle[core]) != 0 {
			write_cntv_ctl(0)
			atomic.AddUint32(&cntTimer[core], 1)
		} else {
			armTick(core)
			atomic.AddUint32(&cntTick[core], 1)
			flags |= arm64.IRQFlagTick
		}
	}
	if atomic.SwapUint32(&corePreempt[core], 0) != 0 {
		flags |= arm64.IRQFlagPreempt
	}
	if read_isr()&isrIRQ != 0 {
		known = true // another core may win the event: not an error
		for {
			e := atomic.LoadUint32((*uint32)(unsafe.Pointer(uintptr(aicEvent))))
			if e == 0 {
				break
			}
			die, n := int(e>>24), int(e&0xffff)
			if e>>16&0xff == aic.EventIRQ && die < aicMaxDies && n < aicMaxWords*32 {
				atomic.OrUint32(&pendingIRQ[die][n/32], 1<<(n%32))
				atomic.AddUint32(&cntIRQ[core], 1)
				res = arm64.IRQRelay
			}
		}
	}
	if !known {
		// idleWFI turns the timer off after its deadline; the FIQ it had
		// raised may still be delivered.
		if read_isr()&isrFIQ != 0 {
			atomic.AddUint32(&cntUnknown[core], 1)
		} else {
			atomic.AddUint32(&cntGone[core], 1)
		}
	}
	return res | flags
}

// idleWFI sleeps this core until `end` (nanotime), an IPI or an interrupt.
// Everything is masked from the check of the wake flag to the WFI, which a
// pending interrupt ends even so: no wake-up is lost in between. wake reads
// coreInIdle after it sets the flag; this sets coreInIdle before it reads it.
//
//go:nosplit
func idleWFI(core int, end int64) {
	daif_mask_irq()
	atomic.StoreUint32(&coreInIdle[core], 1)
	pauseTick(core)
	why := wfiFlagged
	if atomic.SwapUint32(&smpWoken[core], 0) == 0 {
		why = wfiPast
		if d := end - nanotime(); d > 0 {
			write_cntv_tval(uint64(d)*read_cntfrq()/1e9 + 1)
			write_cntv_ctl(1)
			wfi()
			// All still masked: the registers say what ended the sleep.
			isr := read_isr()
			switch {
			case read_cntv_ctl()&7 == 5:
				why = wfiDeadline
				atomic.AddUint32(&cntTimer[core], 1)
			case isr&isrIRQ != 0:
				why = wfiIRQ
			case read_ipi_sr()&1 != 0:
				why = wfiIPI
			case isr&isrFIQ != 0:
				why = wfiFIQ
			case isr&isrSErr != 0:
				why = wfiSError
			default:
				why = wfiNothing
			}
			if why >= wfiSError {
				wfe() // WFI won't sleep: at least wait for the event stream
			}
			write_cntv_ctl(0)
		}
	}
	atomic.AddUint32(&cntWFI[core][why], 1)
	atomic.StoreUint32(&coreInIdle[core], 0)
	resumeTick(core)
	daif_unmask_irq()
}

// irqSummary says how interrupts are delivered, in one line.
func irqSummary() string {
	if !irqReady.Load() {
		if p := irqWhy.Load(); p != nil {
			return *p
		}
		return "polled until the watchdog is armed"
	}
	n := max(1, int(atomic.LoadUint32(&smpN)))
	on, bad := 0, ""
	for i := range min(n, maxCPUs) {
		switch atomic.LoadUint32(&coreIRQ[i]) {
		case coreOn:
			on++
		case coreNoTimer:
			bad += fmt.Sprintf(", core %d: timer raises no FIQ", i)
		case coreNoIPI:
			bad += fmt.Sprintf(", core %d: IPI raises no FIQ", i)
		}
	}
	return fmt.Sprintf("exceptions on %d of %d cores%s", on, n, bad)
}

func readWFIEnds() (c [maxCPUs][wfiEnds]uint32) {
	for i := range c {
		for w := range c[i] {
			c[i][w] = atomic.LoadUint32(&cntWFI[i][w])
		}
	}
	return c
}

type irqCounts struct{ irq, tick, timer, ipi, unknown, gone, sleeps uint64 }

func readIRQCounts() (c irqCounts) {
	for i := range maxCPUs {
		c.irq += uint64(atomic.LoadUint32(&cntIRQ[i]))
		c.tick += uint64(atomic.LoadUint32(&cntTick[i]))
		c.timer += uint64(atomic.LoadUint32(&cntTimer[i]))
		c.ipi += uint64(atomic.LoadUint32(&cntIPI[i]))
		c.unknown += uint64(atomic.LoadUint32(&cntUnknown[i]))
		c.gone += uint64(atomic.LoadUint32(&cntGone[i]))
	}
	c.sleeps = idleWakes.Load()
	return c
}

// SelfTest (dev.SelfTester, selftest TestAIC) measures the live
// machine: every running core must have its interrupts on, and each source
// must have been seen to fire.
func (idleStats) SelfTest(ctx context.Context) (string, error) {
	sleep := func(d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	n := max(1, int(atomic.LoadUint32(&smpN)))
	on := func() (c int) {
		for i := range min(n, maxCPUs) {
			if atomic.LoadUint32(&coreIRQ[i]) == coreOn {
				c++
			}
		}
		return c
	}
	want := n - mbits.OnesCount32(atomic.LoadUint32(&smpDead))
	for start := time.Now(); on() < want && time.Since(start) < irqWatchdog+5*time.Second; {
		if err := sleep(50 * time.Millisecond); err != nil {
			return "", err
		}
	}
	if got := on(); got < want {
		return "", fmt.Errorf("interrupts are on for %d of %d cores (%s)", got, want, irqSummary())
	}
	out := []string{irqSummary()}
	for i := range min(n, maxCPUs) {
		if e := atomic.LoadUint64(&coreSError[i]); e != 0 {
			out = append(out, fmt.Sprintf("core %d had an SError pending: ESR %#x, L2C_ERR_STS/ADR/INF %#x; still pending after it was taken: %v", i, e&(1<<62-1), coreL2C[i], e&serrorStill != 0))
		}
	}

	// timer: how late a 1 ms sleep ends
	before := readIRQCounts()
	late := make([]time.Duration, 300)
	for i := range late {
		t0 := time.Now()
		if err := sleep(time.Millisecond); err != nil {
			return "", err
		}
		late[i] = time.Since(t0) - time.Millisecond
	}
	slices.Sort(late)
	timer := readIRQCounts()
	out = append(out, fmt.Sprintf("1 ms sleeps end late by: median %v, p99 %v, max %v", late[150], late[296], late[299]))

	// tick: a busy core is interrupted
	spin := time.Now()
	for time.Since(spin) < 100*time.Millisecond {
	}
	busy := readIRQCounts()

	// IPI: hand-offs between goroutines, each side asleep in between
	ping, pong := make(chan struct{}), make(chan time.Time)
	const rounds = 200
	done := make(chan struct{})
	proc.Kthread("irqprobe", func() { // ends when ping closes
		defer close(done)
		for range ping {
			pong <- time.Now()
		}
	})
	hand := make([]time.Duration, 0, rounds)
	for range rounds {
		if err := sleep(200 * time.Microsecond); err != nil {
			close(ping)
			return "", err
		}
		t0 := time.Now()
		ping <- struct{}{}
		hand = append(hand, (<-pong).Sub(t0))
	}
	close(ping)
	<-done
	slices.Sort(hand)
	runtime.GC() // stops the world: preemption IPIs
	ipi := readIRQCounts()
	out = append(out, fmt.Sprintf("goroutine hand-off: median %v, p99 %v", hand[rounds/2], hand[rounds*99/100]))

	// idle: wake-ups per second, all cores, and what ended each sleep
	wfi0 := readWFIEnds()
	if err := sleep(time.Second); err != nil {
		return "", err
	}
	end := readIRQCounts()
	wfi1 := readWFIEnds()
	for i := range min(n, maxCPUs) {
		line := ""
		for w, name := range wfiNames {
			if d := wfi1[i][w] - wfi0[i][w]; d > 0 {
				line += fmt.Sprintf(" %s %d", name, d)
			}
		}
		out = append(out, fmt.Sprintf("core %d, 1 s idle:%s", i, line))
	}
	out = append(out, fmt.Sprintf("idle wake-ups: %d/s on all cores (WFE idle: about 1,500/s each)", end.sleeps-ipi.sleeps),
		fmt.Sprintf("since boot: %d AIC IRQs, %d ticks, %d idle deadlines, %d IPIs, %d unknown, %d gone on arrival; %d found by the sweep",
			end.irq, end.tick, end.timer, end.ipi, end.unknown, end.gone, cntSwept.Load()))

	var bad []string
	if end.irq == 0 {
		bad = append(bad, "no AIC interrupt arrived as an exception")
	}
	if timer.timer == before.timer {
		bad = append(bad, "no idle deadline fired")
	}
	if busy.tick == timer.tick {
		bad = append(bad, "no tick on a core busy for 100 ms")
	}
	if n > 1 && ipi.ipi == before.ipi {
		bad = append(bad, "no IPI arrived")
	}
	if end.unknown > 1000 {
		bad = append(bad, "an unknown source keeps firing")
	}
	if per := (end.sleeps - ipi.sleeps) / uint64(n); per > 10000 {
		bad = append(bad, fmt.Sprintf("idle cores don't sleep: %d wake-ups/s each", per))
	}
	if len(bad) > 0 {
		return "", errors.New(strings.Join(bad, "; ") + "\n" + strings.Join(out, "\n"))
	}
	return strings.Join(out, "\n"), nil
}
