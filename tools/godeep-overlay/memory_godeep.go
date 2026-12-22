//go:build godeep

package memory // import "modernc.org/memory"

import (
	"sync"
	"unsafe"
)

const pageSizeLog = 16

// canCarve is false on GOOS=godeep because mappings are backed by Go heap
// slices rather than OS VMAs.
const canCarve = false

// canDecommit is false on GOOS=godeep (no madvise).
const canDecommit = false

var (
	osPageSize      = 4096
	osPageMask      = osPageSize - 1
	mmapGranularity = pageSize

	godeepMapMu sync.Mutex
	godeepMaps  = map[uintptr][]byte{}
)

func unmap(addr uintptr, size int) error {
	godeepMapMu.Lock()
	delete(godeepMaps, addr)
	godeepMapMu.Unlock()
	return nil
}

// mmap allocates a pageSize-aligned region from the Go heap and pins it until unmap.
func mmap(size int) (uintptr, int, error) {
	size = roundup(size, pageSize)
	buf := make([]byte, size+pageSize)
	base := uintptr(unsafe.Pointer(&buf[0]))
	p := (base + uintptr(pageMask)) &^ uintptr(pageMask)
	godeepMapMu.Lock()
	godeepMaps[p] = buf
	godeepMapMu.Unlock()
	return p, size, nil
}

func decommit(uintptr, int) {}

func recommit(uintptr, int) error { return nil }
