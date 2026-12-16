package dma

import "unsafe"

// Cached returns a zeroed buffer in ordinary cached memory: the Go heap,
// which the bare-metal boards map one to one onto physical memory. It is
// only for devices that snoop the CPU's caches (the device tree says
// dma-coherent) and needs its own mapping in the device's IOMMU, at Bus,
// which the caller fills in. The CPU reads it many times faster than an
// Allocator's uncached memory. There is no Free: keep the buffer while the
// device may use it, then drop it.
func Cached(size, align int) *Buffer {
	size = int(alignUp(uint64(size), uint64(align)))
	b := make([]byte, size+align)
	at := uint64(uintptr(unsafe.Pointer(&b[0])))
	off := int(alignUp(at, uint64(align)) - at)
	return &Buffer{Phys: at + uint64(off), Bytes: b[off : off+size : off+size], size: size}
}
