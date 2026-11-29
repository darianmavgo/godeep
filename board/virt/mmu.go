//go:build godeep && arm64 && !applem1

package virt

import (
	"runtime"
	"runtime/godeep"
	"unsafe"

	"godeep/kernel/pgtable"
)

// godeep's MMU setup: 4-level, 48-bit identity-mapped tables from
// kernel/pgtable. Runs in Hwinit0 before the Go runtime exists, on cpuinit's
// early 4 GB identity map: no allocation (pt is static, physMem is zero-size).

type physMem struct{}

var pm physMem

func (*physMem) Read64(a uint64) uint64     { return read64(a) }
func (*physMem) Write64(a uint64, v uint64) { write64(a, v) }

var pt pgtable.Builder

// defined in mmu_arm64.s
func read64(addr uint64) uint64
func write64(addr uint64, v uint64)
func fp_enable()
func mmu_switch(ttbr0 uint64)

const tableArena = 0x4000 // tables from RamStart+16 KB up to the kernel text

//go:linkname hwinit0 runtime/godeep.Hwinit0
func hwinit0() {
	fp_enable()
	e, ok := scanEarly()
	if ok && e.UART != 0 {
		UART0.Base = uintptr(e.UART) // for check's messages
	}

	// Size Go heap, NormalExec JIT pool, and DMA/pstore from /memory when the
	// VM provides more than the 4 GB default (e.g. Parallels Pro 8-10+ GB).
	if ok && e.MemBase == DRAM_BASE && e.MemSize >= 4<<30 {
		memEnd := (e.MemBase + e.MemSize) &^ 0xfff
		DMA_BASE = memEnd - DMA_SIZE
		PSTORE_BASE = DMA_BASE + DMA_SIZE - PSTORE_SIZE
		if e.MemSize >= 6<<30 {
			EXEC_SIZE = 0x2000_0000 // 512 MB JIT code pool on >= 6 GB VMs
		}
		EXEC_BASE = DMA_BASE - EXEC_SIZE
		ramSize = EXEC_BASE - DRAM_BASE
	}
	// g0's boot stack lives in static BSS (below sbrk's start), so set BlocMax
	// explicitly to the end of the Go heap region.
	godeep.BlocMax = uintptr(DRAM_BASE + ramSize)

	ramStart, ramEnd := runtime.MemRegion()
	textStart, textEnd := runtime.TextRegion()
	textEnd = (textEnd + 0xfff) &^ 0xfff

	pt = pgtable.Builder{Mem: &pm, ArenaNext: ramStart + tableArena, ArenaEnd: textStart &^ 0xfff, Limit: 1 << 39}
	// A framebuffer below RAM (Parallels' GOP at 512 MB) as Normal
	// non-cacheable: as Device, Go's unaligned and vector stores fault.
	// Regions go in address order. First the nil guard: page 0 must fault.
	check(pt.Add(0, pgtable.NilGuard, pgtable.Unmapped))
	if ok && e.HasFB && e.FB.Size > 0 && e.FB.Base >= pgtable.NilGuard && e.FB.Base+e.FB.Size <= ramStart {
		check(pt.Add(e.FB.Base&^0xfff, (e.FB.Base+e.FB.Size+0xfff)&^0xfff, pgtable.NormalNC))
	}
	check(pt.Add(ramStart, textEnd, pgtable.NormalExec)) // vectors + kernel code
	check(pt.Add(textEnd, ramEnd, pgtable.Normal))       // Go heap, stack
	check(pt.Add(EXEC_BASE, EXEC_BASE+EXEC_SIZE, pgtable.NormalExec))
	check(pt.Add(DMA_BASE, DMA_BASE+DMA_SIZE, pgtable.Normal))
	root, err := pt.Build()
	check(err)
	mmu_switch(root) // cpuinit already turned the MMU on with an early 4 GB map

	// If DMA_BASE moved above 4 GB, relocate the DTB out of the Go heap (at
	// FDT_COPY_BASE) into the top-of-RAM DMA region before Go allocates heap.
	if bootFDT == FDT_COPY_BASE && DMA_BASE != FDT_COPY_BASE {
		src := (*[FDT_RESERVE]byte)(unsafe.Pointer(uintptr(FDT_COPY_BASE)))
		size := uint32(src[4])<<24 | uint32(src[5])<<16 | uint32(src[6])<<8 | uint32(src[7])
		if size > 0 && size <= FDT_RESERVE {
			dst := (*[FDT_RESERVE]byte)(unsafe.Pointer(uintptr(DMA_BASE)))
			for i := uint32(0); i < size; i++ {
				dst[i] = src[i]
			}
			bootFDT = DMA_BASE
		}
	}
}

// check halts with a message on the UART (it works with the MMU off). No
// allocation: this runs before the heap exists.
func check(err error) {
	if err == nil {
		return
	}
	for _, s := range [...]string{"godeep: MMU setup failed: ", err.Error(), "\r\n"} {
		for i := 0; i < len(s); i++ {
			UART0.Tx(s[i])
		}
	}
	for {
	}
}
