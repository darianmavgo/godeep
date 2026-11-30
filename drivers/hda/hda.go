// Package hda implements a portable Intel High Definition Audio (HDA)
// controller driver (PCI class 04:03:00) for godeep.
package hda

import (
	"context"
	"fmt"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/mmio"
)

const Compatible = "pciclass,040300"

// Intel HDA MMIO register offsets (Intel HDA Specification Rev 1.0a §3.3).
const (
	regGCAP     = 0x00 // Global Capabilities (16-bit) + VMIN/VMAJ (16-bit)
	regGCTL     = 0x08 // Global Control (bit 0 = CRST)
	regWAKEEN   = 0x0C // Wake Enable (16-bit) + STATESTS (16-bit at 0x0E)
	regINTCTL   = 0x20 // Interrupt Control
	regCORBCTL  = 0x4C // CORB Control
	regRIRBCTL  = 0x5C // RIRB Control
)

const gctlCRST = 1 << 0

// Controller is a live Intel HDA audio device.
type Controller struct {
	regs     mmio.Regs
	major    uint8
	minor    uint8
	outStr   int
	inStr    int
	codecs   uint16
}

// Description implements dev.Describer for `lsdev`.
func (c *Controller) Description() string {
	return fmt.Sprintf("Intel HDA v%d.%d, %d out / %d in streams, codecs=0x%04x",
		c.major, c.minor, c.outStr, c.inStr, c.codecs)
}

// Driver returns a dev.Driver for PCI class 04:03:00 (Intel HD Audio).
func Driver(window func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{
		Compatible: Compatible,
		Run: func(ctx context.Context, d *dev.Device) error {
			if len(d.Node.Reg) == 0 || d.Node.Reg[0].Base == 0 {
				return fmt.Errorf("hda: missing BAR0")
			}
			regs := window(d.Node.Reg[0].Base)
			c, err := Init(ctx, regs)
			if err != nil {
				return err
			}
			d.Ready(c)
			<-ctx.Done()
			return nil
		},
	}
}

// Init resets the HDA controller, brings it out of reset, and reads capabilities
// and attached codec state status.
func Init(ctx context.Context, regs mmio.Regs) (*Controller, error) {
	// Assert reset (CRST = 0).
	regs.Write32(regGCTL, regs.Read32(regGCTL)&^gctlCRST)
	deadline := time.Now().Add(50 * time.Millisecond)
	for regs.Read32(regGCTL)&gctlCRST != 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// Deassert reset (CRST = 1).
	regs.Write32(regGCTL, regs.Read32(regGCTL)|gctlCRST)
	deadline = time.Now().Add(100 * time.Millisecond)
	for regs.Read32(regGCTL)&gctlCRST == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("hda: controller reset timed out")
		}
		time.Sleep(time.Millisecond)
	}

	// Wait briefly for codecs to report presence in STATESTS.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Millisecond):
	}

	gcapVer := regs.Read32(regGCAP)
	gcap := uint16(gcapVer & 0xffff)
	minor := uint8((gcapVer >> 16) & 0xff)
	major := uint8((gcapVer >> 24) & 0xff)
	outStr := int((gcap >> 12) & 0xf)
	inStr := int((gcap >> 8) & 0xf)
	codecs := uint16((regs.Read32(regWAKEEN) >> 16) & 0x7fff)

	return &Controller{
		regs:   regs,
		major:  major,
		minor:  minor,
		outStr: outStr,
		inStr:  inStr,
		codecs: codecs,
	}, nil
}
