//go:build godeep && arm64 && !applem1

package virt

import (
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"
)

// Interrupt flow across all cores.
//
// Device interrupts (SPIs) are routed to the boot core. All cores run with
// IRQs unmasked on private per-core IRQ stacks (TPIDR_EL1), handling:
//   - wakeSGI (SGI 0): wakes a parked/netpoll core and sets coreWoken[self].
//   - preemptSGI (SGI 1): triggers async goroutine preemption via runtime.
//   - VTIMER_IRQ (PPI 27): while idle, wakes WFI; while active, re-arms the
//     per-core tick timer and drives timeslice preemption + CPU profiling.

// pendingIRQ is the set of SPI lines irqTop masked and recorded (1024 lines).
var pendingIRQ [32]uint32

// bootMPIDR is the boot core's affinity, for GICD_IROUTER (Aff3 at 39:32,
// Aff2..0 at 23:0; never IRM, bit 31, which MPIDR's RES1 bit 31 would set).
var bootMPIDR uint64

const (
	wakeSGI    = 0 // wake a core from WFI (godeep.Wake)
	preemptSGI = 1 // request async preemption on a running core (godeep.Preempt)
)

// coreWoken is set per core when irqTop acknowledges a wake-up SGI on a core
// whose IRQs are unmasked. idle() checks this flag after masking IRQs so no
// wake-up arriving between semasleep/netpoll and WFI is ever lost.
var coreWoken [maxCPUs]uint32

// coreInIdle is 1 while the core is inside idle()'s masked WFI window.
var coreInIdle [maxCPUs]uint32

// irqReady is true once NewBoard has installed IRQHandlerFlags and unmasked IRQs.
var irqReady atomic.Bool

// profHz holds the active CPU profiling sample rate (0 when profiling is off).
var profHz atomic.Int32

// defined in irq_arm64.s
func icc_iar0() uint64
func icc_eoir0(id uint64)
func read_mpidr() uint64
func icc_sgi0r(v uint64)
func daif_mask_irq()
func daif_unmask_irq()

//go:nosplit
func affinity(mpidr uint64) uint64 { return mpidr&0xffffff | (mpidr>>32&0xff)<<32 }

func w64(addr uint64, v uint64) {
	atomic.StoreUint64((*uint64)(unsafe.Pointer(uintptr(addr))), v)
}

// tickIntervalTicks returns the active per-core virtual timer period in counter ticks.
// Normal active execution uses 100 Hz (10 ms) for timeslice preemption; when CPU
// profiling is enabled, matches profHz (clamped to [100, 1000] Hz).
//
//go:nosplit
func tickIntervalTicks() uint64 {
	freq := read_cntfrq()
	hz := int64(profHz.Load())
	if hz < 100 {
		hz = 100
	} else if hz > 1000 {
		hz = 1000
	}
	t := freq / uint64(hz)
	if t < 1000 {
		t = 1000
	}
	return t
}

// armTick arms this core's virtual timer for the next active tick.
//
//go:nosplit
func armTick(core int) {
	whole := tickIntervalTicks()
	tickAt[core] = read_cntvct() + whole
	write_cntv_tval(whole)
	write_cntv_ctl(1)
}

var (
	tickAt   [maxCPUs]uint64 // when the core's next tick is due (cntvct); only the core uses it
	tickLeft [maxCPUs]uint64 // what was left of it when the core went idle
)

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

func setProfiler(hz int32) {
	profHz.Store(hz)
}

// irqTop runs inside the IRQ exception (arm64.IRQHandlerFlags) on the core
// that took it, on that core's private IRQ stack: no allocation, no locks,
// no calls that could grow the stack.
//
//go:nosplit
func irqTop() uint32 {
	relay := false
	var flags uint32
	self := coreIndex(affinity(read_mpidr()))
	for {
		id := icc_iar0() & 0xffffff
		if id >= 1020 { // spurious: nothing more pending
			res := arm64.IRQHandled
			if relay {
				res = arm64.IRQRelay
			}
			return res | flags
		}
		switch {
		case id == VTIMER_IRQ:
			if atomic.LoadUint32(&coreInIdle[self]) != 0 {
				write_cntv_ctl(0) // idle governor wake-up: deassert it
				atomic.AddUint32(&cntTimer[self], 1)
			} else {
				armTick(int(self)) // re-arm active preemption / profiling tick
				atomic.AddUint32(&cntTick[self], 1)
				if !macSched { // godeep.macsched: no tick preemption, as on the Mac
					flags |= arm64.IRQFlagTick
				}
			}
		case id == wakeSGI:
			atomic.StoreUint32(&coreWoken[self], 1)
			atomic.AddUint32(&cntSGI[self], 1)
		case id == preemptSGI:
			atomic.AddUint32(&cntPreempt[self], 1)
			flags |= arm64.IRQFlagPreempt
		case id >= 32:
			bank, bit := id/32, uint32(1)<<(id%32)
			atomic.StoreUint32((*uint32)(unsafe.Pointer(uintptr(GICD_BASE+gicdICENABLER+4*bank))), bit)
			atomic.OrUint32(&pendingIRQ[bank], bit)
			relay = true
		}
		icc_eoir0(id)
	}
}

// drainLocal acknowledges pending local interrupts before NewBoard unmasks IRQs.
//
//go:nosplit
func drainLocal() {
	for {
		id := icc_iar0() & 0xffffff
		if id >= 1020 {
			return
		}
		self := coreIndex(affinity(read_mpidr()))
		if id == VTIMER_IRQ {
			write_cntv_ctl(0)
			atomic.AddUint32(&cntTimer[self], 1)
		} else if id == wakeSGI {
			atomic.AddUint32(&cntSGI[self], 1)
		}
		icc_eoir0(id)
	}
}
