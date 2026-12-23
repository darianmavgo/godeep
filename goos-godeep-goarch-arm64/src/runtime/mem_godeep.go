// Copyright 2010 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import (
	"internal/runtime/atomic"
	"runtime/godeep"
	"unsafe"
)

func sbrk(n uintptr) unsafe.Pointer {
	// Plan 9 sbrk from /sys/src/libc/9sys/sbrk.c
	bl := bloc
	n = memRound(n)
	if bl+n > blocMax {
		limit := uintptr(g0.stack.lo)
		if godeep.BlocMax > 0 {
			limit = godeep.BlocMax
		}
		if more := atomic.Loaduintptr(&godeep.HeapMore); more != 0 && bl >= more {
			limit = godeep.HeapMoreEnd // sbrkMore moved the break there
		}
		if bl+n > limit || bl+n < bl {
			return nil
		}
		memclrNoHeapPointers(unsafe.Pointer(bl), n)
		blocMax = bl + n
	}
	bloc += n
	return unsafe.Pointer(bl)
}

// sbrkMore moves the break to the board's second range of RAM
// (godeep.HeapMore) once the first can't hold a request, and reports whether
// it did. What is left of the first range goes on the free list. The heap
// needs no contiguous addresses: its arenas are found through a map.
//
// memlock must be held.
//
//go:systemstack
func sbrkMore() bool {
	more := memRound(atomic.Loaduintptr(&godeep.HeapMore))
	if more == 0 || bloc >= more || godeep.HeapMoreEnd <= more {
		return false
	}
	limit := uintptr(g0.stack.lo)
	if godeep.BlocMax > 0 {
		limit = godeep.BlocMax
	}
	limit &^= physPageSize - 1
	rest := bloc
	bloc, blocMax = more, more
	if rest < limit {
		memFree(unsafe.Pointer(rest), limit-rest) // clears it too
	}
	return true
}
