//go:build godeep && arm64 && applem1

package applem1

import (
	"runtime"
	"runtime/godeep"
	"unsafe"

	"godeep/kernel/pgtable"
)

// MMU setup (Hwinit0), as board/virt but for RAM above 1 TB. DRAM outside
// godeep's region (firmware, m1n1, carve-outs) is mapped Normal
// Non-cacheable. The firmware framebuffer is the exception: its pages are
// write-back, so console scrolling copies cache lines instead of
// uncached DRAM. The board cleans those lines (bootlog.go) for the display.

type physMem struct{}

var pm physMem

func (*physMem) Read64(a uint64) uint64     { return read64(a) }
func (*physMem) Write64(a uint64, v uint64) { write64(a, v) }

var pt pgtable.Builder

// ptRoot is the kernel's translation table root (probe smp walks it).
var ptRoot uint64

// defined in mmu_arm64.s
func read64(addr uint64) uint64
func write64(addr uint64, v uint64)
func fp_enable()
func mmu_switch(ttbr0 uint64)
func tlbi_all_os()
func tlbi_asid_os(asid uint64)
func tlbi_page_os(asid, va uint64)

// agxTLBFlush broadcasts ARMv8.4-A outer-shareable TLB invalidations that the
// Apple GPU's UAT listens to (Asahi: drm/asahi/mem.rs).
// With godeep.el2 they are issued at EL2 with TGE=1, so they name the
// EL2&0 regime, as on Asahi Linux (also at EL2); not yet tested with the GPU.
func agxTLBFlush(asid uint8, addr, size uint64) {
	if size == 0 {
		return
	}
	const uatPage = 16384
	// Full-VM flush or large ranges (>64 pages = 1 MB): invalidate the whole ASID.
	if addr == 0 && size >= 1<<38 || size > 64*uatPage {
		tlbi_asid_os(uint64(asid))
		return
	}
	start := addr &^ (uatPage - 1)
	end := (addr + size + uatPage - 1) &^ (uatPage - 1)
	for va := start; va < end; va += uatPage {
		tlbi_page_os(uint64(asid), va)
	}
}

// granule is the page size: entry_arm64.s's boot tables have it too, and
// the other cores take TCR from the boot core. The cores read ahead from
// memory only with Apple's own 16 KB pages.
const granule = pgtable.Granule16K

const tableArena = 0xc000 // above the boot tables (early.go)

// l3TableArena holds translation tables in .noptrbss when godeep.l3pages
// expands the 4 GB Go heap into 16 KB L3 page descriptors (128 L3 tables =
// 2 MiB, plus L1/L2 and boundary L3 tables; 256 tables = 4 MiB + 16 KB
// alignment slack).
const l3ArenaTables = 256

var l3TableArena [(l3ArenaTables + 1) * (16 << 10)]byte

//go:linkname hwinit0 runtime/godeep.Hwinit0
func hwinit0() {
	fp_enable()
	godeep.Env = runtimeEnv
	blog("\nhwinit0\n") // after the entry code's letters (bootlog.go)
	if bootVHE == 1 {
		blog("el2vhe: kernel at EL2, HCR_EL2.E2H=1 TGE=1 (godeep.el2)\n")
	}
	earlyScreen() // stage 1, and the fault screen from here on

	ramStart, ramEnd := runtime.MemRegion()
	textStart, textEnd := runtime.TextRegion()
	textEnd = (textEnd + granule.Size() - 1) &^ (granule.Size() - 1)

	l3Pages := hasEarlyArg(earlyBootargs, "godeep.l3pages")
	arenaNext := ramStart + tableArena
	arenaEnd := textStart &^ (granule.Size() - 1)
	if l3Pages {
		base := uint64(uintptr(unsafe.Pointer(&l3TableArena[0])))
		arenaNext = (base + granule.Size() - 1) &^ (granule.Size() - 1)
		arenaEnd = (base + uint64(len(l3TableArena))) &^ (granule.Size() - 1)
	}

	pt = pgtable.Builder{Mem: &pm, Granule: granule, ArenaNext: arenaNext, ArenaEnd: arenaEnd, Limit: 1 << 41}
	blog("tables: ")
	if l3Pages {
		blog("l3pages ")
	}
	check("nil guard", pt.Add(0, pgtable.NilGuard, pgtable.Unmapped)) // page 0 must fault (pgtable.NilGuard)
	// firmware, m1n1, U-Boot. m1n1's spin table and the GPU's UAT regions
	// are write-back, as m1n1 and Linux map them: a Normal-NC load of the
	// spin table reset the Mac (12-04 21:22), and the same load of the
	// UAT handoff is the 12-01 GPU reset.
	mapBelowRAM(ramStart)
	check("text", pt.Add(ramStart, textEnd, pgtable.NormalExec))
	if l3Pages {
		check("RAM", pt.AddPages(textEnd, ramEnd, pgtable.Normal))
	} else {
		check("RAM", pt.Add(textEnd, ramEnd, pgtable.Normal))
	}
	// Non-cacheable: the USB controllers' DMA isn't cache-coherent (the
	// tree marks only PCIe dma-coherent), so the CPU must not cache what
	// they read and write.
	check("DMA", pt.Add(DMA_BASE, DMA_BASE+DMA_SIZE, pgtable.NormalNC))
	check("EXEC", pt.Add(EXEC_BASE, EXEC_BASE+EXEC_SIZE, pgtable.NormalExec))
	var mappedWB bool
	if hasEarlyArg(earlyBootargs, bigHeapArg) && !heap2Taken() {
		mappedWB = mapAbove(EXEC_BASE+EXEC_SIZE, HEAP2_START)
		check("heap2", pt.Add(HEAP2_START, HEAP2_END, pgtable.Normal))
		mappedWB = mapAbove(HEAP2_END, DRAM_BASE+DRAM_SIZE) || mappedWB
		heap2Mapped = true
	} else {
		mappedWB = mapAbove(EXEC_BASE+EXEC_SIZE, DRAM_BASE+DRAM_SIZE)
	}
	root, err := pt.Build()
	check("build", err)
	ptRoot = root
	blog("built, switching\n")
	mmu_switch(root)
	fbCacheable = mappedWB    // cleans after this; before it the framebuffer is still non-cacheable
	uartReady = uartBase != 0 // below Limit, so mapped as Device
	stage(StageTables)
}

// mapBelowRAM maps [DRAM_BASE, ramStart). The spin table and any GPU
// write-back regions that sit there get write-back pages; the rest
// stays Normal non-cacheable.
func mapBelowRAM(ramStart uint64) {
	holes, n := earlyHoles()
	if lo, hi, ok := spinPages(ramStart); ok && n < len(holes) {
		holes[n] = wbHole{lo, hi - lo}
		n++
	}
	addWBWindow(DRAM_BASE, ramStart, holes[:n], "below RAM", "spin table")
}

// mapAbove maps [above, dramEnd), DRAM above the kernel. The framebuffer and the GPU's
// UAT regions, if they sit there, are write-back; everything else stays
// Normal non-cacheable. mappedWB reports whether the framebuffer pages
// are write-back (the console then cleans the lines it writes).
func mapAbove(above, dramEnd uint64) (mappedWB bool) {
	holes, n := earlyHoles()
	if earlyFBSize != 0 && n < len(holes) {
		holes[n] = wbHole{earlyFBBase, earlyFBSize}
		n++
	}
	fbLo := earlyFBBase &^ (holePage - 1)
	fbHi := (earlyFBBase + earlyFBSize + holePage - 1) &^ (holePage - 1)
	spans, ns := carveWB(above, dramEnd, holes[:n])
	for i := 0; i < ns; i++ {
		a := pgtable.NormalNC
		name := "above EXEC"
		if spans[i].wb {
			a = pgtable.Normal
			if earlyFBSize != 0 && spans[i].start < fbHi && spans[i].end > fbLo {
				name = "framebuffer"
				mappedWB = true
			} else {
				name = "uat"
			}
		} else if ns > 1 {
			name = "around framebuffer"
		}
		check(name, pt.Add(spans[i].start, spans[i].end, a))
	}
	return mappedWB
}

// heap2Taken reports whether the framebuffer or the GPU's memory reaches into
// the heap's second range. board.go checks the whole tree before the heap may
// use the range; this only keeps the map of those two as it is.
func heap2Taken() bool {
	holes, n := earlyHoles()
	if earlyFBSize != 0 && n < len(holes) {
		holes[n] = wbHole{earlyFBBase, earlyFBSize}
		n++
	}
	for _, h := range holes[:n] {
		if h.base < HEAP2_END && h.base+h.size > HEAP2_START {
			return true
		}
	}
	return false
}

// earlyHoles is the GPU reserved memory ScanEarly found, as write-back holes.
func earlyHoles() (h [maxWBHoles]wbHole, n int) {
	for i := 0; i < earlyNWB && n < len(h); i++ {
		h[n] = wbHole{earlyWB[i].Base, earlyWB[i].Size}
		n++
	}
	return h, n
}

// addWBWindow maps [lo, hi) Normal non-cacheable, with holes write-back.
// wbName is the boot-log label of a write-back span.
func addWBWindow(lo, hi uint64, holes []wbHole, ncName, wbName string) {
	spans, n := carveWB(lo, hi, holes)
	for i := 0; i < n; i++ {
		a := pgtable.NormalNC
		name := ncName
		if spans[i].wb {
			a = pgtable.Normal
			name = wbName
		}
		check(name, pt.Add(spans[i].start, spans[i].end, a))
	}
}

// spinPages is the page range holding every core's m1n1 spin table entry
// (cpu-release-addr-0x10 up to retval's end), if it lies below godeep's RAM.
func spinPages(ramStart uint64) (lo, hi uint64, ok bool) {
	if earlySpinLo == 0 {
		return 0, 0, false
	}
	lo = uint64(int64(earlySpinLo)+spinMPIDR) &^ (holePage - 1)
	hi = (uint64(int64(earlySpinHi)+spinRetval+8) + holePage - 1) &^ (holePage - 1)
	return lo, hi, lo >= DRAM_BASE && hi <= ramStart && hi-lo <= 1<<20
}

// check: no console exists this early on the Mac. Stop here; the screen
// shows stage 1 and the boot log says which step failed.
func check(what string, err error) {
	if err != nil {
		blog("FAILED: ")
		blog(what)
		blog("\n")
		for {
		}
	}
}
