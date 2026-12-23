//go:build godeep && arm64 && applem1

// Package applem1 is the godeep board for this MacBook Pro (14-inch 2021,
// Apple M1 Pro, t6000, J316sAP), booted by m1n1 (directly or via U-Boot).
// See docs/mac/TargetMyMac.md. First milestone: output only. The shell's
// startup commands are typed by the board (autorun) and drawn on the
// framebuffer m1n1 leaves set up; there's no keyboard driver yet.
package applem1

import _ "unsafe"

// Memory map (16 GB model). DRAM starts at 1 TB. godeep uses a region well
// inside it: away from iBoot/m1n1/U-Boot at the bottom and the framebuffer
// and firmware carve-outs at the top. Boot checks it against the device
// tree's usable memory (devices.go). The kernel is linked at TEXT_START and
// relocates itself there from wherever the loader puts it (entry_arm64.s).
const (
	DRAM_BASE = 0x100_0000_0000
	DRAM_SIZE = 0x4_0000_0000 // 16 GB

	RAM_START = DRAM_BASE + 0x1_0000_0000 // +4 GB
	RAM_SIZE  = 0x1_0000_0000             // 4 GB for the Go runtime
	DMA_BASE  = RAM_START + RAM_SIZE      // DMA region right above it
	DMA_SIZE  = 0x2000_0000               // 512 MB
	EXEC_BASE = DMA_BASE + DMA_SIZE       // NormalExec JIT code pool
	EXEC_SIZE = 0x1000_0000               // 256 MB

	// A second range for the Go heap (heapmore.go), used with godeep.bigheap:
	// above GoBoot, whose memory ends at +10.8 GB, and below the lowest of the
	// firmware's reserved ranges at the top (0x103_d9e6_0000 on this Mac).
	HEAP2_START = DRAM_BASE + 0x2_C000_0000 // +11 GB
	HEAP2_END   = DRAM_BASE + 0x3_C000_0000 // +15 GB

	wdtBase = 0x2_922b_0000 // soc/watchdog, armed by entry_arm64.s

	// The boot device tree is copied to the start of the DMA region.
	FDT_RESERVE = 0x200000

	// The last MB of the DMA region keeps the console record across a
	// watchdog reset (kernel/pstore), if iBoot and m1n1 leave that RAM
	// alone: a fixed physical address every boot, checked by a magic and
	// size before it's trusted.
	PSTORE_SIZE = 0x100000
	PSTORE_BASE = DMA_BASE + DMA_SIZE - PSTORE_SIZE

	// Its first 8 KB hold the boot log (bootlog.go, kernel/pstore
	// BootLog*): the previous boot's half, then this boot's, written from
	// the first instruction of entry_arm64.s on (BOOTLOG_* there). The
	// console record (pstore.Ring) gets the rest.
	BOOTLOG_PREV = PSTORE_BASE
	BOOTLOG_CUR  = PSTORE_BASE + 0x1000
	BOOTLOG_SIZE = 0x2000

	// Then the SMP hang monitor's log (smpwatch_godeep.go), in the same
	// format: the previous boot's half, then this boot's. The console
	// record starts after it.
	SMPLOG_PREV = PSTORE_BASE + BOOTLOG_SIZE
	SMPLOG_CUR  = SMPLOG_PREV + 0x1000
	PSTORE_RING = PSTORE_BASE + 0x4000
)

//go:linkname ramStart runtime/godeep.RamStart
var ramStart uint64 = RAM_START

//go:linkname ramSize runtime/godeep.RamSize
var ramSize uint64 = RAM_SIZE

//go:linkname ramStackOffset runtime/godeep.RamStackOffset
var ramStackOffset uint64 = 0x100
