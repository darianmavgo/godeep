package brcmfmac

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"time"
)

// Firmware download layout and ARM control, after Asahi Linux's brcmfmac
// (chip.c: brcmf_chip_tcm_rambase, brcmf_chip_tcm_ramsize,
// brcmf_chip_disable_arm, brcmf_chip_ai_resetcore, cr4_set_active; pcie.c:
// brcmf_pcie_download_fw_nvram, brcmf_pcie_add_random_seed). BAR2 maps
// the backplane from address 0, so a RAM address is also its BAR2 offset.

const (
	armcr4Cap      = 0x04
	armcr4BankIdx  = 0x40
	armcr4BankInfo = 0x44
	armcr4TCBANB   = 0xf  // bits 3:0
	armcr4TCBBNB   = 0xf0 // bits 7:4
	armcr4BSZMask  = 0x7f
	armcr4BSZMult  = 8192
	armcr4Blk1K    = 0x200

	ioctlCPUHalt  = 0x0020 // ARMCR4_BCMA_IOCTL_CPUHALT
	d11PhyClockEn = 0x0004
	d11PhyReset   = 0x0008

	randomSeedMagic  = 0xfeedc0de
	randomSeedLength = 0x100
	blHeapStartGap   = 0x1000
	blHeapSize       = 0x10000
)

// ramBase is where the chip's RAM sits on the backplane (rambase); the
// chips Apple uses, from Linux's table.
func ramBase(chip uint16) (uint32, bool) {
	switch chip {
	case 0x4377:
		return 0x170000, true
	case 0x4378:
		return 0x352000, true
	case 0x4387:
		return 0x740000, true
	case 0x4388:
		return 0x200000, true
	}
	return 0, false
}

// needsSeed: Linux's WCC_SEED chips (Apple firmware expects 256 random
// bytes below the NVRAM, or it doesn't come up).
func needsSeed(chip uint16) bool {
	switch chip {
	case 0x4355, 0x4364, 0x4377, 0x4378, 0x4387, 0x4388:
		return true
	}
	return false
}

// cr4RAMSize sums the ARM CR4's TCM banks (brcmf_chip_tcm_ramsize).
func (w *Device) cr4RAMSize(cr4 Core) uint32 {
	capr := w.bp.Read32(cr4.Base + armcr4Cap)
	banks := capr&armcr4TCBANB + (capr&armcr4TCBBNB)>>4
	var size uint32
	for i := uint32(0); i < banks; i++ {
		w.bp.Write32(cr4.Base+armcr4BankIdx, i)
		info := w.bp.Read32(cr4.Base + armcr4BankInfo)
		blk := uint32(armcr4BSZMult)
		if info&armcr4Blk1K != 0 {
			blk >>= 3
		}
		size += (info&armcr4BSZMask + 1) * blk
	}
	return size
}

// coreDisable is brcmf_chip_ai_coredisable.
func (w *Device) coreDisable(c Core, prereset, reset uint32) {
	b := w.bp
	if b.Read32(c.WrapBase+AI_RESETCTRL)&AI_RESET_ACTIVE == 0 {
		b.Write32(c.WrapBase+AI_IOCTRL, prereset|AI_IOCTRL_FGC|AI_IOCTRL_CLOCK)
		b.Read32(c.WrapBase + AI_IOCTRL)
		b.Write32(c.WrapBase+AI_RESETCTRL, AI_RESET_ACTIVE)
		time.Sleep(20 * time.Microsecond)
		for deadline := time.Now().Add(300 * time.Microsecond); b.Read32(c.WrapBase+AI_RESETCTRL) != AI_RESET_ACTIVE && time.Now().Before(deadline); {
		}
	}
	b.Write32(c.WrapBase+AI_IOCTRL, reset|AI_IOCTRL_FGC|AI_IOCTRL_CLOCK)
	b.Read32(c.WrapBase + AI_IOCTRL)
}

// resetCore is brcmf_chip_ai_resetcore.
func (w *Device) resetCore(c Core, prereset, reset, postreset uint32) {
	b := w.bp
	w.coreDisable(c, prereset, reset)
	for n := 0; b.Read32(c.WrapBase+AI_RESETCTRL)&AI_RESET_ACTIVE != 0 && n <= 50; n++ {
		b.Write32(c.WrapBase+AI_RESETCTRL, 0)
		time.Sleep(50 * time.Microsecond)
	}
	b.Write32(c.WrapBase+AI_IOCTRL, postreset|AI_IOCTRL_CLOCK)
	b.Read32(c.WrapBase + AI_IOCTRL)
}

// setPassive halts the ARM (out of reset, CPUHALT set, so its RAM can be
// written) and disables the D11 cores, leaving the firmware to enable them
// ("releasing reset ourselves breaks BCM4387 in weird ways").
func (w *Device) setPassive(arm Core) {
	halt := w.bp.Read32(arm.WrapBase+AI_IOCTRL) & ioctlCPUHalt
	w.resetCore(arm, halt, ioctlCPUHalt, ioctlCPUHalt)
	for _, c := range w.cores {
		if c.ID == CoreD11 && c.WrapBase != 0 {
			w.coreDisable(c, d11PhyReset|d11PhyClockEn, d11PhyClockEn)
		}
	}
}

// setActive writes the reset vector at backplane address 0 and lets the
// ARM run (brcmf_pcie_buscore_activate + cr4/ca7_set_active).
func (w *Device) setActive(arm Core, rstvec uint32) {
	w.tcm.Write32(0, rstvec)
	w.resetCore(arm, ioctlCPUHalt, 0, 0)
}

// seedFooter is the rTLV random seed placed below the NVRAM, which ends at
// top: the 8-byte footer {length, magic} just below top, the random bytes
// below that. It returns the new top (where the seed starts).
func seedFooter(top uint32) (footerAt uint32, footer [8]byte, seedAt uint32) {
	binary.LittleEndian.PutUint32(footer[0:], randomSeedLength)
	binary.LittleEndian.PutUint32(footer[4:], randomSeedMagic)
	return top - 8, footer, top - 8 - randomSeedLength
}

// layout is where everything goes in the chip's RAM.
type layout struct {
	ramBase, ramSize uint32
	nvramAt          uint32 // ramBase+ramSize-len(nvram)
	seed             bool
}

func (w *Device) ramLayout(arm Core, tcmSize uint64) (layout, error) {
	base, ok := ramBase(w.chip.ID)
	if !ok {
		return layout{}, fmt.Errorf("brcmfmac: RAM base unknown for %s", w.chip)
	}
	if arm.ID != CoreARMCR4 {
		return layout{}, fmt.Errorf("brcmfmac: %s: only the ARM CR4 RAM layout is implemented", w.chip)
	}
	size := w.cr4RAMSize(arm)
	if size == 0 || size > 32<<20 {
		return layout{}, fmt.Errorf("brcmfmac: %s: RAM size %#x from the CR4 banks", w.chip, size)
	}
	if uint64(base)+uint64(size) > tcmSize {
		return layout{}, fmt.Errorf("brcmfmac: RAM %#x+%#x past the BAR2 window (%#x)", base, size, tcmSize)
	}
	return layout{ramBase: base, ramSize: size, seed: needsSeed(w.chip.ID)}, nil
}

func randomSeed() ([]byte, error) {
	b := make([]byte, randomSeedLength)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("brcmfmac: random seed: %w", err)
	}
	return b, nil
}
