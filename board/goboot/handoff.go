//go:build godeep && arm64 && goboot

package goboot

import (
	"godeep/kernel/dma"
)

// DMA is the allocator for drivers' buffers: the Normal-NC region from
// DMA_FREE to RAM_END (the start of DMA_BASE holds boot_args, LOADINFO and
// the SMP tables).
func DMA() *dma.Allocator {
	return dma.New(dma.Region{Base: DMA_FREE, Mem: Phys(DMA_FREE, RAM_END-DMA_FREE)})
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
