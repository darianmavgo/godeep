// Copyright 2010 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import (
	"internal/runtime/atomic"
	"runtime/godeep"
	"unsafe"
)

// heapRange is the range of RAM the break is in: 0 for the first,
// i for godeep.HeapMore[i-1]. memlock guards it.
var heapRange uint32

// blocLimit is where that range ends.
func blocLimit() uintptr {
	if heapRange > 0 {
		return godeep.HeapMore[heapRange-1].End
	}
	if godeep.BlocMax > 0 {
		return godeep.BlocMax
	}
	return uintptr(g0.stack.lo)
}

func sbrk(n uintptr) unsafe.Pointer {
	// Plan 9 sbrk from /sys/src/libc/9sys/sbrk.c
	bl := bloc
	n = memRound(n)
	if bl+n > blocMax {
		limit := blocLimit()
		if bl+n > limit || bl+n < bl {
			return nil
		}
		memclrNoHeapPointers(unsafe.Pointer(bl), n)
		blocMax = bl + n
	}
	bloc += n
	return unsafe.Pointer(bl)
}

// sbrkMore moves the break to the board's next range of RAM
// (godeep.HeapMore) once the one it is in can't hold a request, and reports
// whether it did. What is left of that one goes on the free list. The heap
// needs no contiguous addresses: its arenas are found through a map.
//
// memlock must be held.
//
//go:systemstack
func sbrkMore() bool {
	if heapRange >= atomic.Load(&godeep.HeapMoreN) {
		return false
	}
	limit := blocLimit() &^ (physPageSize - 1)
	rest := bloc
	bloc = memRound(godeep.HeapMore[heapRange].Start)
	blocMax = bloc
	heapRange++
	if rest < limit {
		memFree(unsafe.Pointer(rest), limit-rest) // clears it too
	}
	return true
}
