//go:build godeep && arm64

package arm64

import (
	"errors"
	"runtime/godeep"
	"sync"
	"unsafe"
)

// ExecPool manages page-aligned executable code segments inside a board's
// NormalExec MMU region, providing W->RX cache coherency via SyncCodeCache.
type ExecPool struct {
	mu   sync.Mutex
	base uint64
	size uint64
	free []execExtent
}

type execExtent struct {
	addr uint64
	size uint64
}

const execPageSize = 4096

var (
	errExecOOM   = errors.New("arm64: executable code pool exhausted")
	errExecRange = errors.New("arm64: slice outside executable code pool")
)

// InitExecPool initializes the global executable code pool over [base, base+size)
// (which the board's MMU must map as pgtable.NormalExec) and wires it into
// runtime/godeep.{AllocExec,ProtectExec,FreeExec}.
func InitExecPool(base, size uint64) *ExecPool {
	p := &ExecPool{
		base: base,
		size: size,
		free: []execExtent{{addr: base, size: size}},
	}
	godeep.AllocExec = p.Alloc
	godeep.ProtectExec = p.Protect
	godeep.FreeExec = p.Free
	return p
}

// Alloc allocates a 4 KB page-aligned executable segment of at least size bytes.
func (p *ExecPool) Alloc(size int) ([]byte, error) {
	if size <= 0 {
		return nil, errExecRange
	}
	need := (uint64(size) + execPageSize - 1) &^ (execPageSize - 1)

	p.mu.Lock()
	var addr uint64
	found := false
	for i := range p.free {
		if p.free[i].size >= need {
			addr = p.free[i].addr
			if p.free[i].size == need {
				p.free = append(p.free[:i], p.free[i+1:]...)
			} else {
				p.free[i].addr += need
				p.free[i].size -= need
			}
			found = true
			break
		}
	}
	p.mu.Unlock()

	if !found {
		return nil, errExecOOM
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(addr))), need)
	clear(buf)
	return buf[:size], nil
}

// Protect cleans D-cache to PoU and invalidates I-cache across all cores in
// the inner-shareable domain so newly written machine code can be executed.
func (p *ExecPool) Protect(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	addr := uint64(uintptr(unsafe.Pointer(&b[0])))
	if addr < p.base || addr+uint64(len(b)) > p.base+p.size {
		return errExecRange
	}
	SyncCodeCache(addr, len(b))
	return nil
}

// Free returns a previously allocated segment to the pool and coalesces
// adjacent free extents.
func (p *ExecPool) Free(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	addr := uint64(uintptr(unsafe.Pointer(&b[0])))
	span := (uint64(cap(b)) + execPageSize - 1) &^ (execPageSize - 1)
	if addr < p.base || addr+span > p.base+p.size || addr&(execPageSize-1) != 0 {
		return errExecRange
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	ext := execExtent{addr: addr, size: span}
	idx := 0
	for idx < len(p.free) && p.free[idx].addr < ext.addr {
		idx++
	}
	p.free = append(p.free, execExtent{})
	copy(p.free[idx+1:], p.free[idx:])
	p.free[idx] = ext

	// Coalesce with next extent.
	if idx+1 < len(p.free) && p.free[idx].addr+p.free[idx].size == p.free[idx+1].addr {
		p.free[idx].size += p.free[idx+1].size
		p.free = append(p.free[:idx+1], p.free[idx+2:]...)
	}
	// Coalesce with previous extent.
	if idx > 0 && p.free[idx-1].addr+p.free[idx-1].size == p.free[idx].addr {
		p.free[idx-1].size += p.free[idx].size
		p.free = append(p.free[:idx], p.free[idx+1:]...)
	}
	return nil
}
