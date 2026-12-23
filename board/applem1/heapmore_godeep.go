//go:build godeep && arm64 && applem1

package applem1

import (
	"fmt"
	"runtime"
	"runtime/godeep"
	"sync/atomic"

	"godeep/kernel/fdt"
)

var (
	heapMem   fdt.EarlyMemory // the tree's memory, from Hwinit0 on
	heapMemOK bool            // it is complete

	heapMore  [maxHeapRanges]fdt.EarlyRange // the heap's further ranges
	heapMoreN int
)

// findHeapMore picks the heap's further ranges, before the page tables are
// built (they are write-back in them).
func findHeapMore() {
	if !heapMemOK || hasEarlyArg(earlyBootargs, smallHeapArg) {
		return
	}
	taken := [...]fdt.EarlyRange{
		{Base: RAM_START, Size: EXEC_BASE + EXEC_SIZE - RAM_START},
		{Base: GOBOOT_START, Size: GOBOOT_END - GOBOOT_START},
		{Base: earlyFBBase, Size: earlyFBSize},
	}
	heapMore, heapMoreN = heapRanges(&heapMem, taken[:], RAM_START)
	for _, r := range heapMore[:heapMoreN] {
		blog("heap: ")
		blogHex(r.Base)
		blog(" size ")
		blogHex(r.Size)
		blog("\n")
	}
}

// giveHeapMore lets the heap use them, once they are mapped.
func giveHeapMore() {
	for i, r := range heapMore[:heapMoreN] {
		godeep.HeapMore[i] = godeep.HeapRange{Start: uintptr(r.Base), End: uintptr(r.Base + r.Size)}
	}
	atomic.StoreUint32(&godeep.HeapMoreN, uint32(heapMoreN))
}

// heapInfo is the boot line about the heap's size.
func heapInfo() string {
	s := fmt.Sprintf("Go heap %.1f GB in %d ranges", float64(runtime.MemSize())/(1<<30), 1+heapMoreN)
	if !heapMemOK {
		s = "WARNING: " + s + ": the device tree's memory could not be read whole"
	}
	return s
}
