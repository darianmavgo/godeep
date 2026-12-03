// Package brcmfmac is the Broadcom BCM4387 FullMAC Wi-Fi driver (PCI
// 14e4:4433) on the M1 Pro, after Linux brcmfmac. Capability status is in
// README.md.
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

	// EROM descriptors (Linux brcmfmac chip.c DMP_*). The low four bits
	// give the type; an address descriptor's slave type is bits 6-7 and
	// its size type bits 4-5.
	eromValid      = 0x1
	eromTypeMask   = 0xf
	eromEmpty      = 0x0
	eromComponent  = 0x1
	eromMasterPort = 0x3
	eromAddress    = 0x5 // | eromAD64
	eromEOT        = 0xf
	eromAD64       = 0x8
	eromSlaveType  = 0xc0
	eromSlave      = 0x00
	eromSWrap      = 0x80
	eromMWrap      = 0xc0
	eromSizeType   = 0x30
	eromSize8K     = 0x10
	eromSizeDesc   = 0x30
	eromNumMWrap   = 0x0007_c000 // in the component's second word
	eromNumSWrap   = 0x00f8_0000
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
	return parseEROM(b.Read32, eromPtr)
}

// parseEROM walks an EROM table the way Linux's brcmf_chip_dmp_erom_scan
// does: invalid and empty words are skipped, a component is two words, and
// its address descriptors give the core's registers (first slave port) and
// its wrapper (master wrapper if the core has one, else slave wrapper).
func parseEROM(read func(uint32) uint32, p uint32) []Core {
	var cores []Core
	next := func() uint32 { v := read(p); p += 4; return v }
	for steps := 0; steps < 1024; steps++ {
		ent := next()
		typ := ent & eromTypeMask
		if typ == eromEOT {
			break
		}
		if ent&eromValid == 0 || typ != eromComponent {
			continue
		}
		cib := next()
		if cib&eromTypeMask != eromComponent {
			break // Linux: -EFAULT
		}
		c := Core{ID: uint16(ent >> 8 & 0xfff), Rev: uint8(cib >> 24)}
		wrap := uint32(eromSWrap)
		if cib&eromNumMWrap != 0 {
			wrap = eromMWrap
		}
		for ; steps < 1024; steps++ {
			ent = read(p)
			typ = ent & eromTypeMask
			if typ == eromMasterPort {
				p += 4
				continue
			}
			if typ&^eromAD64 != eromAddress {
				break // the next component or the end: leave it for the outer loop
			}
			p += 4
			if ent&eromAD64 != 0 {
				p += 4 // upper 32 bits of the base
			}
			if ent&eromSizeType == eromSizeDesc {
				if sz := next(); sz&eromAD64 != 0 {
					p += 4
				}
			}
			if ent&eromSizeType > eromSize8K {
				continue // registers are 4 or 8 KB regions (Linux)
			}
			addr := ent & 0xffff_f000
			switch ent & eromSlaveType {
			case eromSlave:
				if c.Base == 0 {
					c.Base = addr
				}
			case wrap:
				if c.WrapBase == 0 {
					c.WrapBase = addr
				}
			}
		}
		cores = append(cores, c)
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
