//go:build godeep && arm64 && applem1

package applem1

import (
	"fmt"
	"runtime/godeep"
	"sync/atomic"

	"godeep/kernel/fdt"
)

// heap2Mapped is set by hwinit0 when it mapped the heap's second range.
var heap2Mapped bool

// addHeap2 lets the Go heap use its second range (godeep.bigheap), if hwinit0
// mapped it and the device tree says nothing else has it. It returns the boot
// line about it, "" without the boot argument.
func addHeap2(root *fdt.Node) string {
	if !bootArg(root, bigHeapArg) {
		return ""
	}
	if s := memoryProblem(root, HEAP2_START, HEAP2_END); s != "" {
		return "WARNING: " + bigHeapArg + ": the heap stays at 4 GB: " + s
	}
	if !heap2Mapped {
		return "WARNING: " + bigHeapArg + ": the heap stays at 4 GB: the framebuffer or the GPU has the second range"
	}
	godeep.HeapMoreEnd = HEAP2_END
	atomic.StoreUintptr(&godeep.HeapMore, HEAP2_START)
	return fmt.Sprintf("Go heap 8 GB (%s)", bigHeapArg)
}
