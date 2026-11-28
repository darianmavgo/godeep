//go:build godeep && arm64 && !applem1

// Package virt is the godeep board for QEMU's arm64 `virt` machine. On Apple
// Silicon it runs under Hypervisor.framework (-accel hvf) at native speed.
//
// TamaGo ships generic arm64 support (boot, MMU, exceptions, generic timer)
// but no board for QEMU virt, so this package supplies the board hooks the
// TamaGo runtime links against: RAM layout, Hwinit1, Nanotime, Printk and the
// RNG.
package virt

import (
	"runtime/godeep"
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"
)

// QEMU virt memory map (hw/arm/virt.c).
const (
	PL011_BASE        = 0x09000000 // UART0
	PL031_BASE        = 0x09010000 // RTC
	PL061_BASE        = 0x09030000 // GPIO (power button on line 3)
	VIRTIO_MMIO_BASE  = 0x0a000000
	VIRTIO_MMIO_SLOTS = 32
	DRAM_BASE         = 0x40000000
	PCIE_ECAM         = 0x40_1000_0000 // highmem ECAM (QEMU virt default)
	PCIE_MMIO         = 0x10000000     // 32-bit memory window
	PCIE_MMIO_SIZE    = 0x2eff0000

	// GIC interrupt IDs: SPIs start at 32 (hw/arm/virt.c irqmap).
	UART0_IRQ  = 32 + 1
	RTC_IRQ    = 32 + 2
	GPIO_IRQ   = 32 + 7
	VIRTIO_IRQ = 32 + 16 // + slot
)

// CPU is the boot core. (TamaGo has no arm64 SMP bring-up yet: one core.)
var CPU = &arm64.CPU{
	// required before Init()
	TimerOffset: 1,
}

// UART0 is the serial console.
var UART0 = &PL011{Base: PL011_BASE}

// Init runs early in runtime setup (after the MMU is on, before main).
//
//go:linkname Init runtime/godeep.Hwinit1
func Init() {
	scanTree() // device addresses from the boot device tree (early.go)
	CPU.Init()
	CPU.EnableCache()
	// The hypervisor programs CNTFRQ; just derive the ns multiplier from it.
	CPU.InitGenericTimers()
	UART0.Init()
	// A fault in a goroutine (nil pointer, bad address) panics in that
	// goroutine, so p.Go's recover kills its process, not the kernel
	// (docs/UnderstandingGoRoutineFailure.md). Needs bin/tamago-go.
	arm64.FaultPanics = true

	// The DMA region is mapped as normal memory by mmu.go (Hwinit0).

	// Wall clock from the PL031 RTC (seconds since 1970), before any Go
	// timer exists: SetTime shifts the monotonic clock too. Not every
	// machine has one (Parallels: an access to a missing device stops the VM).
	if rtcBase != 0 {
		CPU.SetTime(int64(atomic.LoadUint32((*uint32)(unsafe.Pointer(uintptr(rtcBase))))) * 1e9)
	}

	// Sleep instead of spinning when the scheduler is idle.
	initIdle()
	godeep.Idle = idle

	// Executable code pool for wazero's ARM64 JIT compiler (mapped NormalExec in mmu.go).
	arm64.InitExecPool(EXEC_BASE, EXEC_SIZE)

	// Power off through PSCI instead of parking the core, so QEMU exits.
	godeep.Exit = func(int32) {
		psciPowerOff()
		for {
		}
	}
}

//go:linkname nanotime runtime/godeep.Nanotime
func nanotime() int64 {
	return CPU.GetTime()
}
