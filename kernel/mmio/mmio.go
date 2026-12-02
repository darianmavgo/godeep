// Package mmio is how drivers touch device registers.
//
// Drivers take a Regs, never raw pointers: on hardware it's a Window (single
// 32-bit atomic accesses, which hypervisors such as HVF and m1n1 can decode),
// and nothing else: register-level code is tested on real hardware only
// (Parallels or the Mac), never against a stand-in (CLAUDE.md, "No fake
// hardware").
package mmio

// Regs is a device's register window.
type Regs interface {
	Read32(off uint64) uint32
	Write32(off uint64, v uint32)
}

// ByteRegs is a register window that also allows single-byte reads (Window
// does). Use it only where 32-bit reads don't work.
type ByteRegs interface {
	Regs
	Read8(off uint64) uint8
}

// NarrowRegs is a register window with single 8- and 16-bit accesses, for
// devices whose registers are narrower than 32 bits and packed together
// (legacy virtio-pci: a 32-bit write to its 8-bit status register would
// also write the 16-bit queue-notify register beside it). Each access is
// one load or store of that width.
type NarrowRegs interface {
	Regs
	Read8(off uint64) uint8
	Store8(off uint64, v uint8)
	Read16(off uint64) uint16
	Write16(off uint64, v uint16)
}

// Regs64 is a register window that also allows single 64-bit accesses
// (Window does).
type Regs64 interface {
	Regs
	Read64(off uint64) uint64
	Write64(off uint64, v uint64)
}

// Shared is memory shared with a coprocessor (Apple's GPU firmware): 32-
// and 64-bit words plus single bytes, each access atomic on its own
// (Window).
type Shared interface {
	Regs64
	Read8(off uint64) uint8
	Write8(off uint64, v uint8)
}

// Modify is a read-modify-write for ordinary read/write registers only.
//
// Never use it on write-1-to-set / write-1-to-clear registers (interrupt
// enable/pending banks, AIC masks): writing back the bits you read changes
// every other line in the bank. Write the single bit instead.
func Modify(r Regs, off uint64, clear, set uint32) {
	r.Write32(off, r.Read32(off)&^clear|set)
}
