package applem1

import (
	"fmt"

	"godeep/kernel/fdt"
)

// smallHeapArg in /chosen/bootargs keeps the Go heap in its first 4 GB
// (RAM_START in mem.go). Without it the heap also gets all other RAM that
// the boot loader reports as usable and that nothing has reserved.
const smallHeapArg = "godeep.heap4g"

// maxHeapRanges is how many further ranges of RAM the heap can have
// (runtime/godeep.HeapMore).
const maxHeapRanges = 8

const (
	heapBlock    = 32 << 20  // a level 2 block of the page tables
	minHeapRange = 128 << 20 // a Go arena (64 MB) fits, wherever it starts
)

// heapRanges is the RAM the heap can have beside godeep's own regions: what
// m offers, minus what it reserves and minus taken. Ranges above first come
// first, so the RAM at the bottom, where the boot loaders ran, is used last.
// They are whole page-table blocks, and small pieces are left out. It
// doesn't allocate: it runs in Hwinit0.
func heapRanges(m *fdt.EarlyMemory, taken []fdt.EarlyRange, first uint64) (out [maxHeapRanges]fdt.EarlyRange, n int) {
	for _, above := range [2]bool{true, false} {
		for _, u := range m.Usable[:m.NUsable] {
			for at, end := u.Base, u.Base+u.Size; at < end; {
				lo, hi := nextFree(m, taken, at, end)
				at = hi
				lo = (lo + heapBlock - 1) &^ (heapBlock - 1)
				hi &^= heapBlock - 1
				if lo >= first != above || hi < lo+minHeapRange || n == len(out) {
					continue
				}
				out[n] = fdt.EarlyRange{Base: lo, Size: hi - lo}
				n++
			}
		}
	}
	return out, n
}

// nextFree is the first piece of [at, end) that nothing has, [end, end) if
// there is none.
func nextFree(m *fdt.EarlyMemory, taken []fdt.EarlyRange, at, end uint64) (lo, hi uint64) {
	lo, hi = at, end
	for moved := true; moved; { // past everything that covers lo
		moved = false
		for _, s := range [2][]fdt.EarlyRange{m.Reserved[:m.NReserved], taken} {
			for _, r := range s {
				if r.Base <= lo && lo < r.Base+r.Size {
					lo, moved = r.Base+r.Size, true
				}
			}
		}
	}
	if lo >= end {
		return end, end
	}
	for _, s := range [2][]fdt.EarlyRange{m.Reserved[:m.NReserved], taken} { // up to the next one
		for _, r := range s {
			if r.Size != 0 && r.Base > lo && r.Base < hi {
				hi = r.Base
			}
		}
	}
	return lo, hi
}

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
