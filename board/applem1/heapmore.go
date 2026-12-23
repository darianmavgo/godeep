package applem1

import (
	"fmt"

	"godeep/kernel/fdt"
)

// bigHeapArg in /chosen/bootargs gives the Go heap its second range of RAM
// (HEAP2_START in mem.go), 8 GB in all instead of 4.
const bigHeapArg = "godeep.bigheap"

// memoryProblem says why godeep can't have [lo, hi) for itself: it isn't all
// RAM the boot loader reported as usable, or it overlaps a reserved range.
// "" means it can.
func memoryProblem(root *fdt.Node, lo, hi uint64) string {
	inside := false
	root.Walk(func(n *fdt.Node) {
		if n.Parent == root && len(n.Name) >= 6 && n.Name[:6] == "memory" {
			for _, r := range n.Reg() {
				if lo >= r.Base && hi <= r.Base+r.Size {
					inside = true
				}
			}
		}
	})
	if !inside {
		return fmt.Sprintf("%#x-%#x is outside the usable RAM the boot loader reported", lo, hi)
	}
	if rm := root.Find("/reserved-memory"); rm != nil {
		for _, c := range rm.Children {
			for _, r := range c.Reg() {
				if r.Base < hi && r.Base+r.Size > lo {
					return fmt.Sprintf("%#x-%#x overlaps reserved %s", lo, hi, c.Name)
				}
			}
		}
	}
	return ""
}
