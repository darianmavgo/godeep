//go:build godeep && arm64 && goboot

// Package goboot is the board GoBoot (cmd/goboot) runs on: the M1 Pro
// (t6000, J316sAP) straight after iBoot, or after a previous loader stage
// (m1n1 or GoBoot) that chainloaded it. It is the only GoBoot code that
// uses unsafe or assembly: the boot_args entry, EL2/VHE, the MMU, physical
// memory access and (later phases) chickens, SMP, SPRR and the hypervisor.
//
// Unlike board/applem1, GoBoot stays at EL2 (m1n1 does too): Apple cores
// fix HCR_EL2.E2H at 1, so the runtime's _EL1 system register accesses go to
// the EL2 registers, and EL1 is left free for a hypervisor guest.
// cmd/goboot/README.md describes the whole boot path.
package goboot

import _ "unsafe"

// Memory map (16 GB model; DRAM starts at 1 TB). GoBoot runs at +10 GB,
// above where iBoot puts the kernelcache, boot_args and the ADT
// (top_of_kernel_data, near the bottom) and clear of godeep's own region
// (board/applem1 mem.go: +4 GB to +8.75 GB), so the kernel GoBoot boots
// can relocate itself without overwriting GoBoot's spin tables. The entry
// code checks the region against boot_args before it moves there.
const (
	DRAM_BASE = 0x100_0000_0000

	RAM_START = DRAM_BASE + 0x2_8000_0000 // +10 GB
	RAM_SIZE  = 0x3000_0000               // 768 MB for the Go runtime (704 MB heap after 64 MB arena align)
	DMA_BASE  = RAM_START + RAM_SIZE      // non-cacheable buffers (NVMe, USB: later phases)
	DMA_SIZE  = 0x400_0000                // 64 MB
	RAM_END   = DMA_BASE + DMA_SIZE       // end of GoBoot's region (832 MB total, inside one 1 GB block)

	// The start of the DMA region holds a copy of boot_args, made by the
	// entry code before the MMU is on (bootargs.MaxSize bytes, page
	// rounded), and where the image was loaded (LOADINFO).
	BOOTARGS_COPY = DMA_BASE
	LOADINFO      = DMA_BASE + 0x1000 // u64 boot_args address, u64 load address of the Image, u64 EL, u64 E2H

	// The last 8 KB of the region is GoBoot's boot log, in kernel/pstore's
	// BootLog format: the previous boot's half, then this one's. godeep
	// can show it after GoBoot hands over.
	BOOTLOG_PREV = RAM_END - 0x2000
	BOOTLOG_CUR  = RAM_END - 0x1000
)

//go:linkname ramStart runtime/godeep.RamStart
var ramStart uint64 = RAM_START

//go:linkname ramSize runtime/godeep.RamSize
var ramSize uint64 = RAM_SIZE

//go:linkname ramStackOffset runtime/godeep.RamStackOffset
var ramStackOffset uint64 = 0x100
