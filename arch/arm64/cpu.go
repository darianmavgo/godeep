//go:build godeep && arm64

// Package arm64 provides bare-metal ARMv8-A / Apple Silicon CPU primitives
// (EL1 exception vectors, synchronous fault -> Go panic, per-core IRQ stacks
// and dispatch, async preemption/profiling hook, cache maintenance, and
// generic timer access) for GOOS=godeep GOARCH=arm64.
package arm64

import (
	"math"
	_ "os/signal"
	"runtime/godeep"
	"syscall"
	"unsafe"
)

// IRQ_SIGNAL is relayed via os/signal.Relay when an IRQ needs goroutine handling.
const IRQ_SIGNAL = syscall.Signal(0x20)

// Return values (low 2 bits) and flags (bits 2+) for IRQHandlerFlags.
const (
	IRQContinue uint32 = 0 // fall through to default relay + mask
	IRQRelay    uint32 = 1 // relay IRQ_SIGNAL and keep IRQs unmasked
	IRQHandled  uint32 = 2 // completely handled inside exception; no relay

	IRQFlagTick    uint32 = godeep.IRQTick << 2    // periodic timer tick
	IRQFlagPreempt uint32 = godeep.IRQPreempt << 2 // preemption IPI
)

const (
	vecTableLoad = 0x58000052 // ldr x18, #8
	vecTableJump = 0xd61f0240 // br x18
	refFreq      = int64(1e9)

	maxIRQCPUs   = 64
	irqStackSize = 4096
)

// CPU represents the boot ARM64 core and its generic timer conversion.
type CPU struct {
	TimerMultiplier float64
	TimerOffset     int64
}

// FaultPanics, when true, turns EL1 synchronous faults taken in a Go goroutine
// (data/instruction aborts, alignment faults, undefined instructions) into a
// Go panic in that goroutine via runtime.godeepFault.
var FaultPanics bool

// IRQHandler, if set (and IRQHandlerFlags is nil), runs inside the IRQ
// exception on the core that took it. Returning true relays IRQ_SIGNAL while
// keeping IRQs unmasked; returning false means the interrupt was fully handled.
var IRQHandler func() bool

// IRQHandlerFlags, if set, takes precedence over IRQHandler and returns
// (IRQRelay|IRQHandled) ORed with optional IRQFlagTick / IRQFlagPreempt flags.
var IRQHandlerFlags func() uint32

// SystemExceptionHandler handles fatal/non-goroutine exceptions.
var SystemExceptionHandler = DefaultExceptionHandler

var isThrowing bool

// DefaultExceptionHandler reports the EL and faulting PC before halting/panicking.
func DefaultExceptionHandler(pc uintptr) {
	if isThrowing {
		if godeep.Exit != nil {
			godeep.Exit(1)
		}
		exit(1)
	}
	isThrowing = true
	print("EL", int(read_el()&0b1100)>>2, " exception at pc=", pc, "\n")
	panic("unhandled CPU exception")
}

// defined in cpu_arm64.s
func exit(int32)
func set_vbar(addr uint64)
func set_tpidr(addr uint64)
func irq_stack_base() uint64
func read_el() uint64
func handleException()
func handleInterrupt()
func faultPanic()
func irq_enable()
func irq_disable()
func wfi()
func cache_enable()
func cache_disable()
func cache_line_size() uint64
func cache_clean_data(start, end, line uint64)
func cache_invalidate_data(start, end, line uint64)
func icache_invalidate_range(start, end, line uint64)
func read_cntfrq() uint32
func read_cntpct() uint64
func write_cntptval(val uint32, enable bool)

type exceptionHandler func()

func (fn exceptionHandler) vector() uint64 {
	return **((**uint64)(unsafe.Pointer(&fn)))
}

// CoreIRQStackTop returns the 16-byte-aligned top of the private IRQ stack for
// core slot (0..63), suitable for writing to TPIDR_EL1 during secondary bring-up.
func CoreIRQStackTop(slot int) uint64 {
	if slot < 0 || slot >= maxIRQCPUs {
		slot = 0
	}
	return (irq_stack_base() + uint64(slot+1)*irqStackSize) &^ 15
}

// SetCoreIRQStack installs slot's private IRQ stack top in TPIDR_EL1 on the
// calling core.
func SetCoreIRQStack(slot int) {
	set_tpidr(CoreIRQStackTop(slot))
}

// Init installs runtime Exit/Idle defaults, core 0's IRQ stack, and the EL1
// exception vector table.
func (cpu *CPU) Init() {
	godeep.Exit = exit
	godeep.Idle = cpu.DefaultIdleGovernor
	SetCoreIRQStack(0)
	cpu.initVectorTable()
}

// DefaultIdleGovernor sleeps in WFI only when no timer is pending.
func (cpu *CPU) DefaultIdleGovernor(pollUntil int64) {
	if pollUntil == math.MaxInt64 {
		wfi()
	}
}

func (cpu *CPU) CurrentEL() int {
	return int(read_el()&0b1100) >> 2
}

// EnableInterrupts unmasks IRQ and FIQ in PSTATE.DAIF.
func (cpu *CPU) EnableInterrupts() { irq_enable() }

// DisableInterrupts masks IRQ and FIQ in PSTATE.DAIF.
func (cpu *CPU) DisableInterrupts() { irq_disable() }

// WaitInterrupt executes WFI.
func (cpu *CPU) WaitInterrupt() { wfi() }

// EnableCache enables EL1 instruction and data caches.
func (cpu *CPU) EnableCache() { cache_enable() }

// DisableCache disables EL1 instruction and data caches.
func (cpu *CPU) DisableCache() { cache_disable() }

// CleanDataCache cleans the D-cache to PoC for [addr, addr+size).
func (cpu *CPU) CleanDataCache(addr uint64, size int) {
	if size <= 0 {
		return
	}
	line := cache_line_size()
	start := addr &^ (line - 1)
	cache_clean_data(start, addr+uint64(size), line)
}

// InvalidateDataCache invalidates the D-cache for [addr, addr+size).
func (cpu *CPU) InvalidateDataCache(addr uint64, size int) {
	if size <= 0 {
		return
	}
	line := cache_line_size()
	start := addr &^ (line - 1)
	cache_invalidate_data(start, addr+uint64(size), line)
}

// SyncCodeCache cleans D-cache to PoU and invalidates I-cache for [addr, addr+size).
func SyncCodeCache(addr uint64, size int) {
	if size <= 0 {
		return
	}
	line := cache_line_size()
	start := addr &^ (line - 1)
	icache_invalidate_range(start, addr+uint64(size), line)
}

// InitGenericTimers reads CNTFRQ_EL0 and initializes the nanosecond multiplier.
func (cpu *CPU) InitGenericTimers() {
	cpu.TimerMultiplier = float64(refFreq) / float64(read_cntfrq())
}

// Counter returns the physical counter CNTPCT_EL0.
func (cpu *CPU) Counter() uint64 { return read_cntpct() }

// GetTime returns system time in nanoseconds.
func (cpu *CPU) GetTime() int64 {
	return int64(float64(read_cntpct())*cpu.TimerMultiplier) + cpu.TimerOffset
}

// SetTime adjusts the wall-clock offset to match ns.
func (cpu *CPU) SetTime(ns int64) {
	if cpu.TimerMultiplier == 0 {
		return
	}
	cpu.TimerOffset = ns - int64(float64(read_cntpct())*cpu.TimerMultiplier)
}

// SErrors stay masked. One that is pending never clears by itself, and it
// ends every WFI at once.
var (
	serrorWanted uint8
	serrorESR    uint64
)

// defined in cpu_arm64.s
func handleSError()
func takeSError()

// TakeSError takes this core's pending SError and returns its syndrome
// (ESR_EL1), 0 if none was delivered. One core at a time, interrupts masked.
//
//go:nosplit
func TakeSError() uint64 {
	takeSError()
	return serrorESR
}

func systemException(pc uintptr) {
	SystemExceptionHandler(pc)
}

//go:nosplit
func callHandleIRQ(flags uint32, f *godeep.InterruptFrame) {
	godeep.HandleIRQ(flags, f)
}

//go:nosplit
func irqDispatch() uint32 {
	if IRQHandlerFlags != nil {
		return IRQHandlerFlags()
	}
	if IRQHandler == nil {
		return IRQContinue
	}
	if IRQHandler() {
		return IRQRelay
	}
	return IRQHandled
}

func addJump(addr uint64, fn exceptionHandler) {
	*(*uint32)(unsafe.Pointer(uintptr(addr))) = vecTableLoad
	*(*uint32)(unsafe.Pointer(uintptr(addr + 4))) = vecTableJump
	*(*uint64)(unsafe.Pointer(uintptr(addr + 8))) = fn.vector()
}

func addJumps(addr uint64) {
	addJump(addr+0x000, handleException) // Synchronous
	addJump(addr+0x080, handleInterrupt) // IRQ
	addJump(addr+0x100, handleInterrupt) // FIQ
	addJump(addr+0x180, handleSError)    // SError
}

//go:nosplit
func (cpu *CPU) initVectorTable() {
	// 2048-byte aligned table at RamStart (mapped NormalExec by board MMU).
	vectorTable := godeep.RamStart
	addJumps(vectorTable)         // Current EL with SP0
	addJumps(vectorTable + 0x200) // Current EL with SPx
	SyncCodeCache(vectorTable, 0x800)
	set_vbar(vectorTable)
}
