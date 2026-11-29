//go:build godeep && arm64 && !applem1

package virt

import _ "unsafe"

// RAM starts at 0x40000000 on QEMU virt and Parallels Desktop. The kernel image
// is linked at RamStart+0x10000 (see TEXT_START in the Makefile); page tables
// live at RamStart+0x4000..0x10000.
//
//go:linkname ramStart runtime/godeep.RamStart
var ramStart uint64 = DRAM_BASE

// Default 4 GB layout (QEMU -m 4G / ELF boot with no DTB). When a DTB provides
// a larger /memory node (e.g. Parallels 8-10+ GB), hwinit0() expands ramSize,
// EXEC_BASE/EXEC_SIZE, DMA_BASE, and PSTORE_BASE dynamically before the Go
// runtime initializes its heap.
//
//go:linkname ramSize runtime/godeep.RamSize
var ramSize uint64 = 0xd0000000 // 3.25 GB default

const (
	// FDT_COPY_BASE is where entry_arm64.s places its initial copy of the boot
	// DTB (inside the first 4 GB, always valid RAM). If total RAM > 4 GB,
	// hwinit0() relocates the DTB to DMA_BASE after enabling the full page table.
	FDT_COPY_BASE = DRAM_BASE + 0xe0000000

	// The first 2 MB of the DMA region hold the boot device tree.
	FDT_RESERVE = 0x200000 // 2 MB

	// The last 1 MB of the DMA region keeps the console record across resets.
	PSTORE_SIZE = 0x100000
)

// Executable JIT code pool and DMA region: RAM outside the Go heap.
// Updated dynamically by hwinit0() from /memory when total RAM > 4 GB.
var (
	EXEC_BASE   uint64 = DRAM_BASE + 0xd0000000
	EXEC_SIZE   uint64 = 0x10000000 // 256 MB (512 MB when RAM >= 6 GB)
	DMA_BASE    uint64 = DRAM_BASE + 0xe0000000
	DMA_SIZE    uint64 = 0x20000000 // 512 MB
	PSTORE_BASE uint64 = DRAM_BASE + 0xe0000000 + 0x20000000 - PSTORE_SIZE
)

//go:linkname ramStackOffset runtime/godeep.RamStackOffset
var ramStackOffset uint64 = 0x100
