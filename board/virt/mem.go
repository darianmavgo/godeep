//go:build godeep && arm64 && !applem1

package virt

import _ "unsafe"

// RAM starts at 0x40000000 on QEMU virt. The kernel image is linked at
// RamStart+0x10000 (see TEXT_START in the Makefile); TamaGo's arm64 MMU
// keeps its page tables at RamStart+0x4000..0x10000.
//
//go:linkname ramStart runtime/godeep.RamStart
var ramStart uint64 = DRAM_BASE

// The Go heap gets the first 3.25 GB; the next 256 MB is the NormalExec JIT
// code pool (wazero ARM64 compiler); the last 512 MB of QEMU's -m 4G is the
// DMA region (outside the GC's reach), see DMA_BASE.
//
//go:linkname ramSize runtime/godeep.RamSize
var ramSize uint64 = 0xd0000000 // 3.25GB

// Executable JIT code pool and DMA region: RAM outside the Go heap.
const (
	EXEC_BASE = DRAM_BASE + 0xd0000000
	EXEC_SIZE = 0x10000000 // 256MB (mapped NormalExec by mmu.go)

	DMA_BASE = DRAM_BASE + 0xe0000000
	DMA_SIZE = 0x20000000 // 512MB

	// The boot device tree is copied to the start of the DMA region by
	// cpuinit (entry_arm64.s, FDT_COPY); the allocator gets the rest.
	FDT_RESERVE = 0x200000 // 2MB

	// The last MB of the DMA region keeps the console record across
	// resets (kernel/pstore): QEMU doesn't clear guest RAM on reset.
	PSTORE_SIZE = 0x100000
	PSTORE_BASE = DMA_BASE + DMA_SIZE - PSTORE_SIZE
)

//go:linkname ramStackOffset runtime/godeep.RamStackOffset
var ramStackOffset uint64 = 0x100
