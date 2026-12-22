package aop

import (
	"errors"
	"fmt"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/dart"
	"godeep/kernel/fdt"
)

// Config is what the board resolves from the device tree.
type Config struct {
	SRAM, SRAMSize uint64 // the AOP's memory: its boot arguments are in it
	CPU, Mailbox   uint64
	MailboxIRQs    []int
	DARTs          []dart.Stream
	// Firmware regions at their fixed bus addresses, if the boot loader
	// lists any. GoBoot doesn't; nor did the m1n1 under which Linux's
	// recorded boot on this Mac ran (testdata/linuxref/20261202-215842-boot,
	// no memory-region on the aop node), and the firmware started.
	Firmware []dart.Region
	Skipped  []dart.Region // beyond what the DART translates
	Trace    bool          // godeep.rtkittrace
	// The motion sensors' calibration, or why there is none.
	Accel, Gyro       []setting
	AccelErr, GyroErr error
}

// busLimit: the AOP's DART takes 36-bit bus addresses.
const busLimit = 1 << 36

// ConfigFromFDT resolves an apple,t6000-aop node: reg 0 is the AOP's
// memory, reg 1 its CPU control block.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	if len(reg) < 2 {
		return c, fmt.Errorf("aop: %s has %d register windows, not 2", n.Path, len(reg))
	}
	c.SRAM, c.SRAMSize, c.CPU = reg[0].Base, reg[0].Size, reg[1].Base
	mb, err := n.Refs("mboxes", "#mbox-cells")
	if err != nil || len(mb) == 0 || len(mb[0].Node.Reg()) == 0 {
		return c, fmt.Errorf("aop: %s: no mailbox (%v)", n.Path, err)
	}
	c.Mailbox = mb[0].Node.Reg()[0].Base
	c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	c.DARTs = dart.Streams(n)
	fw, err := dart.FixedRegions(n)
	if err != nil {
		return c, err
	}
	for _, r := range fw {
		// m1n1 also lists one region at its physical address, past the
		// DART's 36 bits; Linux can't map it either and runs without.
		if r.Bus+r.Size > busLimit {
			c.Skipped = append(c.Skipped, r)
		} else {
			c.Firmware = append(c.Firmware, r)
		}
	}
	c.AccelErr, c.GyroErr = errors.New("not in the device tree"), errors.New("not in the device tree")
	for _, x := range n.Children {
		switch {
		case x.Compatible("apple,aop-accel"):
			c.Accel, c.AccelErr = motionCal(x)
		case x.Compatible("apple,aop-gyro"):
			c.Gyro, c.GyroErr = motionCal(x)
		}
	}
	return c, nil
}
