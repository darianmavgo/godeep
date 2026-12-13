//go:build godeep && arm64 && goboot

package goboot

import (
	"runtime"

	"godeep/kernel/dma"
)

// DMA is the allocator for drivers' buffers: the Normal-NC region from
// DMA_FREE up to BOOTLOG_PREV (the start of DMA_BASE holds boot_args,
// LOADINFO and the SMP tables; the top 8 KB holds the persistent boot log).
func DMA() *dma.Allocator {
	return dma.New(dma.Region{Base: DMA_FREE, Mem: Phys(DMA_FREE, BOOTLOG_PREV-DMA_FREE)})
}

// Jump leaves GoBoot: interrupts off, [clean, clean+n) cleaned and
// invalidated from the data cache, the instruction cache invalidated, MMU
// and caches off, then entry(x0) at EL2. It never returns. Secondary cores
// must already be parked where the next stage expects them.
func Jump(entry, x0, clean, n uint64) {
	blog("\njump\n")
	jump(entry, x0, clean, n)
}

func jump(entry, x0, clean, n uint64)

// Clean cleans and invalidates [addr, addr+n) from the data cache to
// memory, for data the next stage reads with its MMU off (RAM is mapped
// write-back).
func Clean(addr, n uint64) { clean_range(addr, n) }

func clean_range(addr, n uint64)

// Parked is the memory GoBoot still uses after it hands off to a kernel:
// its code (the secondaries spin in smp_arm64.s) and the start of the DMA
// region (reset page, CPU programs, spin tables, secondary stacks). kboot
// reserves both.
func Parked() [][2]uint64 {
	ramStart, _ := runtime.MemRegion()
	_, textEnd := runtime.TextRegion()
	return [][2]uint64{
		{ramStart &^ 0x3fff, (textEnd + 0x3fff) &^ 0x3fff},
		{DMA_BASE, DMA_FREE},
	}
}

// CoreMPIDR is the MPIDR core idx wrote to its spin table when it came up.
func CoreMPIDR(idx int) uint64 { return read64(SpinTable(idx) + SpinMPIDR) }
