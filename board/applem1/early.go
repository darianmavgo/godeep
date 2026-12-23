//go:build godeep && arm64 && applem1

package applem1

import (
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"

	"godeep/drivers/simplefb"
	"godeep/kernel/fdt"
	"godeep/kernel/pstore"
)

// Boot stages, drawn as numbered squares along the top of m1n1's framebuffer
// until the console takes over the screen. On a frozen screen, the last
// square is the last stage reached:
//
//	(none)  godeep never reached Go code: entry, relocation, EL drop or the
//	        early identity map (entry_arm64.s), or no framebuffer in the tree
//	1 blue   Hwinit0: Go code runs, device tree read, framebuffer mapped
//	2 green  final page tables live (kernel/pgtable)
//	3 yellow Hwinit1: CPU, caches and timers initialized
//	4 purple Go runtime up (heap, goroutines): the board is being set up
//
// An exception from stage 1 until the console exists paints the screen red
// with ESR/ELR/FAR and the stage (simplefb.Early.Fault).
const (
	StageGo = iota + 1
	StageTables
	StageHwinit1
	StageRuntime
)

// Early vector table and fault stack: free space above
// arch/arm64's vectors (RamStart), below the boot tables
// (RamStart+0x4000/0x8000) that cpuinit builds.
const (
	earlyVectors = 0x800  // RamStart offset (entry_arm64.s)
	faultStack   = 0x4000 // RamStart offset, top (early_arm64.s)
	bootL2       = 0x8000 // RamStart offset (entry_arm64.s)
)

var (
	screen      simplefb.Early
	bootStage   int
	uartBase    uint64 // PL011 or Apple s5l-uart (godeep.uart / m1n1 HV)
	uartIsApple bool
	uartReady   bool // mapped (final tables live)

	// written by earlyFault (early_arm64.s)
	faultESR, faultELR, faultFAR, faultDepth uint64
)

// defined in early_arm64.s
func earlyFault()
func read_esr() uint64
func read_far() uint64
func tables_sync()

// testFaultAt is set by "godeep.testfault=N" in /chosen/bootargs: reaching
// stage N then reads an unmapped address, to check the fault screen
// (make native BOOTARGS=godeep.testfault=N). 0: off.
var testFaultAt int

// earlyBootargs is /chosen/bootargs, a slice of the device-tree copy
// (which stays in place), from Hwinit0 on.
var earlyBootargs []byte

// earlySpinLo, earlySpinHi: the lowest and highest cpu-release-addr in the
// tree (m1n1's spin table), 0 if none; mmu.go maps those pages cacheable.
var earlySpinLo, earlySpinHi uint64

// earlyFBBase, earlyFBSize: m1n1's framebuffer, 0 if none. mmu.go maps
// those pages write-back (fbCacheable) instead of Normal non-cacheable.
var earlyFBBase, earlyFBSize uint64

// earlyWB is the GPU reserved memory m1n1 left write-back (UAT handoff,
// page tables, calibration blobs). mmu.go maps those pages write-back.
var (
	earlyWB  [fdt.MaxEarlyWB]fdt.EarlyRange
	earlyNWB int
)

// runtimeEnv is godeep.Env: GODEBUG=..., GOTRACEBACK=... among the boot
// arguments become the runtime's environment (bootenv.go).
func runtimeEnv() []string { return bootEnv(string(earlyBootargs)) }

// testFaultAddr is above both the boot tables and the final tables' Limit.
const testFaultAddr = 0x3ff_dead_0000

// stage records and draws boot stage n.
//
//go:nosplit
func stage(n int) {
	bootStage = n
	blog("stage ")
	blogDec(uint64(n))
	blog("\n")
	screen.Mark(n)
	if screen.Valid() {
		_, y := screen.MarkOrigin(n)
		cleanFBSpan(y, y+screen.MarkSize())
	}
	if n == testFaultAt {
		read64(testFaultAddr)
	}
}

// parseTestFault finds godeep.testfault=N (one digit) without allocating.
func parseTestFault(args []byte) int {
	const key = "godeep.testfault="
	for i := 0; i+len(key) < len(args); i++ {
		if (i == 0 || args[i-1] == ' ') && string(args[i:i+len(key)]) == key {
			if d := args[i+len(key)]; d >= '1' && d <= '9' {
				return int(d - '0')
			}
		}
	}
	return 0
}

// hasEarlyArg reports whether key appears as a whitespace-delimited word in
// args without allocating.
func hasEarlyArg(args []byte, key string) bool {
	for i := 0; i+len(key) <= len(args); i++ {
		if (i == 0 || args[i-1] == ' ') && (i+len(key) == len(args) || args[i+len(key)] == ' ') &&
			string(args[i:i+len(key)]) == key {
			return true
		}
	}
	return false
}

// earlyScreen runs first in Hwinit0, on cpuinit's identity map (which covers
// godeep's RAM and DMA regions, so the device-tree copy is readable). It finds
// the framebuffer and maps it into the boot tables so stage marks and the
// fault screen work before the final tables exist.
func earlyScreen() {
	if bootFDT == 0 {
		blog("fdt: none from the loader (or not valid)\n")
		return
	}
	hdr := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(bootFDT))), 8)
	size := uint32(hdr[4])<<24 | uint32(hdr[5])<<16 | uint32(hdr[6])<<8 | uint32(hdr[7])
	blog("fdt: ")
	blogDec(uint64(size))
	blog(" bytes\n")
	if size > FDT_RESERVE {
		blog("fdt: too big\n")
		return
	}
	e := fdt.ScanEarly(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(bootFDT))), size))
	if e.UART != 0 {
		uartBase = e.UART
	} else if e.AppleUART != 0 && hasEarlyArg(e.Bootargs, "godeep.uart") {
		uartBase = e.AppleUART
		uartIsApple = true
	}
	heapMemOK = fdt.ScanMemory(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(bootFDT))), size), &heapMem)
	testFaultAt = parseTestFault(e.Bootargs)
	earlyBootargs = e.Bootargs
	earlySpinLo, earlySpinHi = e.SpinLo, e.SpinHi
	earlyNWB = copy(earlyWB[:], e.WB[:e.NWB])
	if earlyNWB > 0 {
		blog("uat: ")
		blogDec(uint64(earlyNWB))
		blog(" write-back\n")
	}
	if len(e.Bootargs) > 0 {
		blog("bootargs: ")
		blog(unsafe.String(unsafe.SliceData(e.Bootargs), len(e.Bootargs)))
		blog("\n")
	}
	if !e.HasFB {
		blog("fb: none in the tree\n")
		return
	}
	earlyFBBase, earlyFBSize = e.FB.Base, e.FB.Size
	blog("fb: ")
	blogHex(e.FB.Base)
	blog(" size ")
	blogHex(e.FB.Size)
	blog(" ")
	blogDec(uint64(e.FB.Width))
	blog("x")
	blogDec(uint64(e.FB.Height))
	blog(" stride ")
	blogDec(uint64(e.FB.Stride))
	blog(" ")
	blog(unsafe.String(unsafe.SliceData(e.FB.Format), len(e.FB.Format)))
	blog("\n")
	if !mapEarly(e.FB.Base, e.FB.Size) {
		blog("fb: outside the RAM it can be mapped from\n")
		return
	}
	pix := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(e.FB.Base))), e.FB.Size)
	s, ok := simplefb.NewEarly(pix, int(e.FB.Width), int(e.FB.Height), int(e.FB.Stride), e.FB.Format)
	if !ok {
		blog("fb: format or geometry not supported\n")
		return
	}
	screen = s
	// what was logged before there was a screen, then the previous boot's
	if text, _, ok := pstore.BootLogText(bootlogHalf(BOOTLOG_CUR)); ok {
		screenLog(unsafe.String(unsafe.SliceData(text), len(text)), false)
	}
	screenPrevLog()
	stage(StageGo)
}

// mapEarly adds [base, base+size) to cpuinit's boot tables as 32 MB Normal
// non-cacheable blocks (as the final tables map it, mmu.go). Only blocks
// under the same L1 entry as RAM, outside godeep's own region and not yet mapped.
func mapEarly(base, size uint64) bool {
	const (
		block   = 32 << 20
		ncBlock = 1<<54 | 1<<53 | 1<<10 | 2<<8 | 2<<2 | 1 // UXN PXN AF outer-shareable MAIR[2] block
	)
	if size == 0 || base < DRAM_BASE || base+size > DRAM_BASE+DRAM_SIZE ||
		base>>36 != RAM_START>>36 || (base+size-1)>>36 != RAM_START>>36 {
		return false
	}
	l2 := uint64(RAM_START + bootL2)
	for g := base &^ (block - 1); g < base+size; g += block {
		if g < DMA_BASE+DMA_SIZE && g+block > RAM_START {
			return false // overlaps godeep's own region: the tree is wrong
		}
		slot := l2 + (g>>25&2047)*8
		if read64(slot) == 0 {
			write64(slot, g|ncBlock)
		}
	}
	tables_sync()
	return true
}

// earlyFaultGo paints the fault screen (called by earlyFault on its own stack).
//
//go:nosplit
func earlyFaultGo() {
	screen.Fault(bootStage, faultESR, faultELR, faultFAR)
	cleanFBSpan(0, screen.Height)
}

// lateFault replaces arch/arm64's exception handler (from Hwinit1): until the
// console exists, a fault would otherwise print to nowhere.
func lateFault(pc uintptr) {
	stopWatchdog()
	if console == nil && atomic.AddUint64(&faultDepth, 1) == 1 {
		screen.Fault(bootStage, read_esr(), uint64(pc), read_far())
		cleanFBSpan(0, screen.Height)
	}
	arm64.DefaultExceptionHandler(pc)
}

// uartPut writes to the PL011 or the Apple s5l-uart
// (when godeep.uart is set, e.g. under m1n1's hypervisor), so the console is
// mirrored to the serial port.
// nosplit: the boot log calls it from Hwinit0 (no goroutine yet).
//
//go:nosplit
func uartPut(c byte) {
	if !uartReady {
		return
	}
	if uartIsApple {
		utrstat := (*uint32)(unsafe.Pointer(uintptr(uartBase + 0x10)))
		utxh := (*uint32)(unsafe.Pointer(uintptr(uartBase + 0x20)))
		if c == '\n' {
			for i := 0; i < 100000 && atomic.LoadUint32(utrstat)&(1<<1|1<<2) == 0; i++ {
			}
			atomic.StoreUint32(utxh, '\r')
		}
		for i := 0; i < 100000 && atomic.LoadUint32(utrstat)&(1<<1|1<<2) == 0; i++ {
		}
		atomic.StoreUint32(utxh, uint32(c))
		return
	}
	fr := (*uint32)(unsafe.Pointer(uintptr(uartBase + 0x18)))
	dr := (*uint32)(unsafe.Pointer(uintptr(uartBase)))
	if c == '\n' {
		for atomic.LoadUint32(fr)&(1<<5) != 0 { // TXFF
		}
		atomic.StoreUint32(dr, '\r')
	}
	for atomic.LoadUint32(fr)&(1<<5) != 0 {
	}
	atomic.StoreUint32(dr, uint32(c))
}
