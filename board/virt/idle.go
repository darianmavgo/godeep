//go:build godeep && arm64 && !applem1

package virt

import (
	"math"
	"runtime/godeep"
	"sync/atomic"

	"godeep/arch/arm64/gic"
)

// GICv3: default virt addresses unless the device tree
// says otherwise (Parallels Desktop; see early.go).
var (
	GICD_BASE uint64 = 0x08000000
	GICR_BASE uint64 = 0x080a0000
)

const (
	// Virtual timer PPI (INTID 27).
	VTIMER_IRQ = gic.FirstPPI + 11

	// Upper bound on one idle sleep (safety net; parked Ms and netpoll wake
	// immediately via targeted SGI or timer deadline).
	maxIdle = 1_000_000_000 // 1 s

	// godeep.macsched (board.go): idle sleeps at most this long, so
	// Retake runs about as often as on the Mac
	macSchedIdle = 1_000_000

	// Deadlines closer than 1/minWFI s (50 µs) aren't slept on: the
	// scheduler loops instead. Under Apple HVF, a WFI whose virtual timer
	// had already fired when it ran (armed for a few ticks) wasn't woken by
	// it.
	minWFI = 20_000
)

// GIC's initializer must stay constant (static data): Hwinit1 runs before
// dynamic package initialization, and scanTree updates the addresses.
var GIC = &gic.GIC{GICD: 0x08000000, GICR: 0x080a0000}

// defined in idle_arm64.s
func read_cntfrq() uint64
func write_cntv_tval(ticks uint64)
func write_cntv_ctl(ctl uint64)
func wfi()
func read_cntvct() uint64

// initIdle routes the virtual timer through the GIC. Interrupts stay masked
// in PSTATE until NewBoard installs IRQHandlerFlags.
func initIdle() {
	bootMPIDR = affinity(read_mpidr())
	CPU.DisableInterrupts()
	GIC.Init()
	GIC.EnableInterrupt(VTIMER_IRQ)
}

// idle is the runtime's idle hook (godeep.Idle): sleep the core until the next
// timer deadline or targeted wake SGI instead of spinning.
//
// While a core is running Go code, its virtual timer fires every 10 ms (or at
// profHz when CPU profiling is active) to drive async preemption and sigprof.
// On entering idle(), the active tick is replaced by the sleep deadline (up to
// maxIdle = 1 s) so idle cores do not take periodic ticks and stay near 0% CPU.
// macSched: godeep.macsched (board.go).
var macSched bool

func idle(until int64) {
	if macSched {
		// the Mac's idle loop runs sysmon's timeslice check on each WFE
		// wake-up (about every 0.7 ms): so does this, at most 1 ms apart
		if r := godeep.Retake; r != nil {
			r()
		}
		if end := nanotime() + macSchedIdle; until <= 0 || until > end {
			until = end
		}
	}
	self := affinity(read_mpidr())
	idx := coreIndex(self)
	atomic.AddUint32(&cntIdle[idx], 1)

	unmasked := irqReady.Load()
	if unmasked {
		daif_mask_irq()
		atomic.StoreUint32(&coreInIdle[idx], 1)
		pauseTick(int(idx)) // while checking wakeup/sleeping
		if atomic.SwapUint32(&coreWoken[idx], 0) != 0 {
			atomic.StoreUint32(&coreInIdle[idx], 0)
			resumeTick(int(idx))
			daif_unmask_irq()
			return
		}
	}

	d := int64(maxIdle)
	if until > 0 && until != math.MaxInt64 {
		d = until - nanotime()
		if d <= 0 {
			if unmasked {
				atomic.StoreUint32(&coreInIdle[idx], 0)
				resumeTick(int(idx))
				daif_unmask_irq()
			}
			return
		}
		d = min(d, maxIdle)
	}
	ticks := uint64(d) * read_cntfrq() / 1e9
	if ticks < read_cntfrq()/minWFI {
		if unmasked {
			atomic.StoreUint32(&coreInIdle[idx], 0)
			resumeTick(int(idx))
			daif_unmask_irq()
		}
		return
	}

	write_cntv_tval(ticks)
	write_cntv_ctl(1) // ENABLE, not IMASK
	t0 := read_cntvct()
	wfi()
	write_cntv_ctl(0) // deassert the timer interrupt immediately (critical for Apple HVF)
	atomic.AddUint64(&idleTicks[idx], read_cntvct()-t0)

	if unmasked {
		atomic.StoreUint32(&coreInIdle[idx], 0)
		resumeTick(int(idx)) // resume active preemption / profiling tick
		daif_unmask_irq()
	} else {
		drainLocal()
	}
}
