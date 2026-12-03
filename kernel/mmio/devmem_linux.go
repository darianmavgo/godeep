//go:build linux

package mmio

import (
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// DevMem is a register window mapped from Linux's /dev/mem: the same
// single 32- and 64-bit atomic accesses as Window, for running a godeep
// driver against the real device from Linux userspace (tools/omarchy/gosmc
// on Omarchy, with Linux's own driver unbound). O_SYNC makes the mapping
// Device memory on arm64. Needs root, CONFIG_DEVMEM, and either
// CONFIG_IO_STRICT_DEVMEM off or the region released by its Linux driver.
type DevMem struct {
	Base uint64 // physical address of offset 0
	mem  []byte // the mapping, from the page holding Base
	skew uint64 // Base's offset within that page
	size uint64
}

// MapDevMem maps size bytes of physical address space at base.
func MapDevMem(base, size uint64) (*DevMem, error) {
	f, err := os.OpenFile("/dev/mem", os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	page := uint64(os.Getpagesize())
	start := base &^ (page - 1)
	skew := base - start
	n := (skew + size + page - 1) &^ (page - 1)
	mem, err := syscall.Mmap(int(f.Fd()), int64(start), int(n), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("mmap /dev/mem %#x+%#x: %w", base, size, err)
	}
	return &DevMem{Base: base, mem: mem, skew: skew, size: size}, nil
}

// Close unmaps the window.
func (d *DevMem) Close() error { return syscall.Munmap(d.mem) }

func (d *DevMem) at(off, width uint64) unsafe.Pointer {
	if off%width != 0 || off+width > d.size {
		panic(fmt.Sprintf("mmio: %d-byte access at %#x outside window %#x+%#x", width, off, d.Base, d.size))
	}
	return unsafe.Pointer(&d.mem[d.skew+off])
}

func (d *DevMem) Read32(off uint64) uint32     { return atomic.LoadUint32((*uint32)(d.at(off, 4))) }
func (d *DevMem) Write32(off uint64, v uint32) { atomic.StoreUint32((*uint32)(d.at(off, 4)), v) }
func (d *DevMem) Read64(off uint64) uint64     { return atomic.LoadUint64((*uint64)(d.at(off, 8))) }
func (d *DevMem) Write64(off uint64, v uint64) { atomic.StoreUint64((*uint64)(d.at(off, 8)), v) }

var _ Regs64 = (*DevMem)(nil)
