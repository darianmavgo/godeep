//go:build godeep && arm64 && applem1

package applem1

import (
	"runtime"
	"runtime/godeep"
	_ "unsafe"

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

const tableArena = 0x4000

//go:linkname hwinit0 runtime/godeep.Hwinit0
func hwinit0() {
	fp_enable()
	godeep.Env = runtimeEnv
	blog("\nhwinit0\n") // after the entry code's letters (bootlog.go)
	earlyScreen()       // stage 1, and the fault screen from here on

	ramStart, ramEnd := runtime.MemRegion()
	textStart, textEnd := runtime.TextRegion()
	textEnd = (textEnd + 0xfff) &^ 0xfff

	pt = pgtable.Builder{Mem: &pm, ArenaNext: ramStart + tableArena, ArenaEnd: textStart &^ 0xfff, Limit: 1 << 41}
	blog("tables: ")
	check("nil guard", pt.Add(0, pgtable.NilGuard, pgtable.Unmapped)) // page 0 must fault (pgtable.NilGuard)
	// firmware, m1n1, U-Boot. m1n1's spin table gets its own 4 KB pages,
	// write-back cacheable as m1n1 and Linux map it: a byte read of it
	// through the 1 GB Normal-NC block reset the Mac (12-04 21:22 probe).
	if lo, hi, ok := spinPages(ramStart); ok {
		if lo > DRAM_BASE {
			check("below spin table", pt.Add(DRAM_BASE, lo, pgtable.NormalNC))
		}
		check("spin table", pt.Add(lo, hi, pgtable.Normal))
		if hi < ramStart {
			check("above spin table", pt.Add(hi, ramStart, pgtable.NormalNC))
		}
	} else {
		check("below RAM", pt.Add(DRAM_BASE, ramStart, pgtable.NormalNC))
	}
	check("text", pt.Add(ramStart, textEnd, pgtable.NormalExec))
	check("RAM", pt.Add(textEnd, ramEnd, pgtable.Normal))
	// Non-cacheable: the USB controllers' DMA isn't cache-coherent (the
	// tree marks only PCIe dma-coherent), so the CPU must not cache what
	// they read and write.
	check("DMA", pt.Add(DMA_BASE, DMA_BASE+DMA_SIZE, pgtable.NormalNC))
	check("EXEC", pt.Add(EXEC_BASE, EXEC_BASE+EXEC_SIZE, pgtable.NormalExec))
	mappedWB := mapAboveExec(DRAM_BASE + DRAM_SIZE)
	root, err := pt.Build()
	check("build", err)
	ptRoot = root
	blog("built, switching\n")
	mmu_switch(root)
	fbCacheable = mappedWB    // cleans after this; before it the framebuffer is still non-cacheable
	uartReady = uartBase != 0 // below Limit, so mapped as Device
	stage(StageTables)
}

// mapAboveExec maps DRAM above the kernel. The framebuffer, if it sits
// there, is write-back; everything else stays Normal non-cacheable.
// mappedWB reports whether the framebuffer pages are write-back.
func mapAboveExec(dramEnd uint64) (mappedWB bool) {
	above := uint64(EXEC_BASE + EXEC_SIZE)
	spans, n := fbSpans(above, dramEnd, earlyFBBase, earlyFBSize)
	for i := 0; i < n; i++ {
		a := pgtable.NormalNC
		name := "above EXEC"
		if spans[i].wb {
			a = pgtable.Normal
			name = "framebuffer"
			mappedWB = true
		} else if n > 1 {
			name = "around framebuffer"
		}
		check(name, pt.Add(spans[i].start, spans[i].end, a))
	}
	return mappedWB
}

// spinPages is the page range holding every core's m1n1 spin table entry
// (cpu-release-addr-0x10 up to retval's end), if it lies below godeep's RAM.
func spinPages(ramStart uint64) (lo, hi uint64, ok bool) {
	if earlySpinLo == 0 {
		return 0, 0, false
	}
	lo = uint64(int64(earlySpinLo)+spinMPIDR) &^ 0xfff
	hi = (uint64(int64(earlySpinHi)+spinRetval+8) + 0xfff) &^ 0xfff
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
