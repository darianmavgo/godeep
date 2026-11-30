// Package brcmfmac implements the PCIe driver foundation for the Broadcom
// BCM4387 Wi-Fi controller (PCI 14e4:4433, class 02:80:00) on the M1 Pro,
// after Linux's drivers/net/wireless/broadcom/brcm80211/brcmfmac.
//
// Layers implemented:
//   - PCIe BAR0 backplane windowing + ChipCommon ID & AXI/DMP EROM core enumeration
//   - AI wrapper core reset/release (ARM CA7/CR4, PCIe2, D11, SOCRAM)
//   - TRX firmware & Apple/Broadcom NVRAM text stripping/packing into TCM (BAR2)
//   - PCIe MsgBuf DMA ring transport (H2D/D2H control & data rings, IOCTL framing)
package brcmfmac

import (
	"fmt"
	"sync"

	"godeep/kernel/mmio"
)

// Backplane and PCI config constants (Linux brcmfmac/pcie.c & chip.c).
const (
	PCI_BAR0_WINDOW = 0x80

	ChipCommonBase  = 0x1800_0000
	CC_CHIPID       = 0x00
	CC_CAPABILITIES = 0x04
	CC_EROMPTR      = 0xfc

	// AXI/DMP core IDs.
	CoreChipCommon = 0x800
	CoreD11        = 0x812
	CoreSOCRAM     = 0x80e
	CorePCIe2      = 0x83c
	CoreARMCR4     = 0x83e
	CoreARMCA7     = 0x847
	CoreSysMem     = 0x849

	// AI wrapper registers (offset from Core.WrapBase).
	AI_IOCTRL    = 0x408
	AI_RESETCTRL = 0x800
	AI_RESETSTAT = 0x804

	AI_IOCTRL_FGC   = 0x0002
	AI_IOCTRL_CLOCK = 0x0001
	AI_RESET_ACTIVE = 0x0001

	// EROM entry descriptors.
	eromValid   = 0x1
	eromEnd     = 0xf
	eromType    = 0x6
	eromCI      = 0x0 // Component Identification
	eromAddr    = 0x4 // Address Descriptor
	eromADType  = 0x0000_0030
	eromADSlave = 0x0000_0000
	eromADWrapS = 0x0000_0020
	eromADWrapM = 0x0000_0030
	eromAD64    = 0x0000_0008
	eromSZMask  = 0x0000_00c0
	eromSZDesc  = 0x0000_00c0
)

// ConfigSpace is the PCI config-space accessor required for BAR0 windowing.
type ConfigSpace interface {
	ConfigRead32(reg uint64) uint32
	ConfigWrite32(reg uint64, v uint32)
}

// ChipInfo summarizes ChipCommon identification registers.
type ChipInfo struct {
	ID      uint16
	Rev     uint8
	Package uint8
	Cap     uint32
	EROMPtr uint32
}

func (c ChipInfo) String() string {
	return fmt.Sprintf("BCM%x rev %d pkg %d", c.ID, c.Rev, c.Package)
}

// Core describes one AXI/DMP core discovered from the chip's EROM.
type Core struct {
	ID       uint16
	Rev      uint8
	Base     uint32
	WrapBase uint32
}

// Backplane provides synchronized 32-bit access to Broadcom AXI backplane
// addresses via BAR0's movable 4 KB window.
type Backplane struct {
	mu     sync.Mutex
	cfg    ConfigSpace
	bar0   mmio.Regs
	window uint32
	hasWin bool
}

// NewBackplane wraps PCI config space and BAR0 MMIO registers.
func NewBackplane(cfg ConfigSpace, bar0 mmio.Regs) *Backplane {
	return &Backplane{cfg: cfg, bar0: bar0}
}

func (b *Backplane) setWindowLocked(addr uint32) {
	page := addr &^ 0xfff
	if !b.hasWin || b.window != page {
		b.cfg.ConfigWrite32(PCI_BAR0_WINDOW, page)
		b.window = page
		b.hasWin = true
	}
}

// Read32 reads a 32-bit backplane register at addr.
func (b *Backplane) Read32(addr uint32) uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setWindowLocked(addr)
	return b.bar0.Read32(uint64(addr & 0xfff))
}

// Write32 writes a 32-bit backplane register at addr.
func (b *Backplane) Write32(addr, val uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setWindowLocked(addr)
	b.bar0.Write32(uint64(addr&0xfff), val)
}

// ReadChipInfo reads ChipCommon ID, revision, package, capabilities, and EROM pointer.
func (b *Backplane) ReadChipInfo() ChipInfo {
	cid := b.Read32(ChipCommonBase + CC_CHIPID)
	return ChipInfo{
		ID:      uint16(cid & 0xffff),
		Rev:     uint8(cid >> 16 & 0xf),
		Package: uint8(cid >> 20 & 0xf),
		Cap:     b.Read32(ChipCommonBase + CC_CAPABILITIES),
		EROMPtr: b.Read32(ChipCommonBase + CC_EROMPTR),
	}
}

// EnumerateCores parses the DMP/AXI EROM table starting at eromPtr and returns
// all discovered cores (bounded to prevent runaway reads on bad hardware).
func (b *Backplane) EnumerateCores(eromPtr uint32) []Core {
	if eromPtr == 0 || eromPtr == 0xffffffff {
		return nil
	}
	var cores []Core
	p := eromPtr
	var cur *Core
	for steps := 0; steps < 512; steps++ {
		ent := b.Read32(p)
		p += 4
		if ent == eromEnd || ent&eromValid == 0 {
			break
		}
		switch ent & eromType {
		case eromCI:
			// Component ID spans two 32-bit entries (CIA, CIB).
			cib := b.Read32(p)
			p += 4
			coreID := uint16(ent >> 8 & 0xfff)
			rev := uint8(cib >> 24 & 0xff)
			cores = append(cores, Core{ID: coreID, Rev: rev})
			cur = &cores[len(cores)-1]
		case eromAddr:
			if cur == nil {
				continue
			}
			addr := ent & 0xffff_f000
			if ent&eromAD64 != 0 {
				p += 4 // skip upper 32 bits
			}
			if ent&eromSZMask == eromSZDesc {
				sz := b.Read32(p)
				p += 4
				if sz&eromAD64 != 0 {
					p += 4
				}
			}
			switch ent & eromADType {
			case eromADSlave:
				if cur.Base == 0 {
					cur.Base = addr
				}
			case eromADWrapS, eromADWrapM:
				if cur.WrapBase == 0 {
					cur.WrapBase = addr
				}
			}
		}
	}
	return cores
}

// ResetCore places a core into reset, enables clocks with FGC, releases reset,
// and clears FGC (Linux brcmf_chip_ai_resetcore).
func (b *Backplane) ResetCore(c Core) {
	if c.WrapBase == 0 {
		return
	}
	b.Write32(c.WrapBase+AI_IOCTRL, AI_IOCTRL_FGC|AI_IOCTRL_CLOCK)
	b.Write32(c.WrapBase+AI_RESETCTRL, AI_RESET_ACTIVE)
	_ = b.Read32(c.WrapBase + AI_RESETCTRL)
	b.Write32(c.WrapBase+AI_RESETCTRL, 0)
	_ = b.Read32(c.WrapBase + AI_RESETCTRL)
	b.Write32(c.WrapBase+AI_IOCTRL, AI_IOCTRL_CLOCK)
	_ = b.Read32(c.WrapBase + AI_IOCTRL)
}
