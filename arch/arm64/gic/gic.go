//go:build godeep && arm64

// Package gic implements a clean ARM Generic Interrupt Controller v3 driver
// for GOOS=godeep GOARCH=arm64 (QEMU virt and Parallels Desktop).
package gic

import (
	"sync/atomic"
	"time"
	"unsafe"
)

const (
	gicdCTLR       = 0x0000
	gicdTYPER      = 0x0004
	gicdIGROUPR    = 0x0080
	gicdISENABLER  = 0x0100
	gicdICENABLER  = 0x0180
	gicdICPENDR    = 0x0280
	gicdIROUTER    = 0x6100

	ctlrEnableGrp0 = 1 << 0
	ctlrARES       = 1 << 4
	ctlrARENS      = 1 << 5

	gicrWAKER            = 0x0014
	wakerProcessorSleep  = 1 << 1
	wakerChildrenAsleep  = 1 << 2
	gicrSGIBase          = 0x10000
	gicrIGROUPR          = gicrSGIBase + 0x0080
)

const (
	FirstSGI = 0
	FirstPPI = 16
	FirstSPI = 32
	FirstSIN = 1020
	Spurious = 1023
)

// GIC is a GICv3 Distributor + Redistributor instance.
type GIC struct {
	GICD  uint64
	GICR  uint64
	mpidr uint64
}

// defined in gic_arm64.s
func write_icc_sre_el1(val uint64)
func write_icc_igrpen0_el1(val uint64)
func write_icc_pmr_el1(val uint64)
func read_mpidr_el1() uint64

func r32(addr uint64) uint32    { return atomic.LoadUint32((*uint32)(unsafe.Pointer(uintptr(addr)))) }
func w32(addr uint64, v uint32) { atomic.StoreUint32((*uint32)(unsafe.Pointer(uintptr(addr))), v) }
func w64(addr uint64, v uint64) { atomic.StoreUint64((*uint64)(unsafe.Pointer(uintptr(addr))), v) }

// Init wakes the redistributor, resets all interrupt lines, and enables Group 0
// system-register delivery on the boot core.
func (hw *GIC) Init() {
	if hw.GICD == 0 || hw.GICR == 0 {
		panic("gic: invalid base addresses")
	}

	w32(hw.GICR+gicrWAKER, r32(hw.GICR+gicrWAKER)&^wakerProcessorSleep)
	deadline := time.Now().Add(time.Second)
	for r32(hw.GICR+gicrWAKER)&wakerChildrenAsleep != 0 {
		if time.Now().After(deadline) {
			panic("gic: could not wake GICR")
		}
	}

	itLines := (r32(hw.GICD+gicdTYPER) & 0x1f) + 1
	for n := uint64(0); n < uint64(itLines); n++ {
		w32(hw.GICD+gicdICENABLER+4*n, 0xffffffff)
		w32(hw.GICD+gicdICPENDR+4*n, 0xffffffff)
	}

	write_icc_sre_el1(1)
	write_icc_pmr_el1(0xff)
	write_icc_igrpen0_el1(1)
	w32(hw.GICD+gicdCTLR, r32(hw.GICD+gicdCTLR)|ctlrEnableGrp0|ctlrARENS|ctlrARES)
	hw.mpidr = read_mpidr_el1()
}

// EnableInterrupt enables interrupt line id (writes only its W1S bit).
func (hw *GIC) EnableInterrupt(id int) {
	if hw.GICD == 0 {
		return
	}
	bank := uint64(id / 32)
	bit := uint32(1) << (id % 32)
	if id < FirstSPI {
		w32(hw.GICR+gicrIGROUPR+4*bank, r32(hw.GICR+gicrIGROUPR+4*bank)&^bit)
		w32(hw.GICR+gicrSGIBase+gicdISENABLER+4*bank, bit)
		return
	}
	w64(hw.GICD+gicdIROUTER+8*uint64(id), hw.mpidr)
	w32(hw.GICD+gicdIGROUPR+4*bank, r32(hw.GICD+gicdIGROUPR+4*bank)&^bit)
	w32(hw.GICD+gicdISENABLER+4*bank, bit)
}

// DisableInterrupt disables interrupt line id (writes only its W1C bit).
func (hw *GIC) DisableInterrupt(id int) {
	if hw.GICD == 0 {
		return
	}
	bank := uint64(id / 32)
	bit := uint32(1) << (id % 32)
	if id < FirstSPI {
		w32(hw.GICR+gicrSGIBase+gicdICENABLER+4*bank, bit)
		return
	}
	w32(hw.GICD+gicdICENABLER+4*bank, bit)
}
