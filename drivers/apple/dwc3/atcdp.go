package dwc3

import (
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/pmgr"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// The Type-C PHY with all four lanes carrying DisplayPort. The HDMI port of
// the MacBook Pros is one of these, wired to a DisplayPort-to-HDMI converter
// (Linux's phy-apple-atc.c, mode DP: atcphy_configure, atcphy_enable_dp_aux,
// atcphy_dp_configure). Which way the lanes point, how fast they run and
// when is the display coprocessor's decision.

const (
	auspllFreqDescA     = 0x2080
	auspllFreqDescB     = 0x2084
	auspllFreqDescC     = 0x2088
	auspllClkoutMaster  = 0x2200
	auspllClkoutDiv     = 0x2208
	auspllBGR           = 0x2214
	auspllClkoutDTCVreg = 0x2220
	auspllFreqCfg       = 0x2224
	ausTXCal            = 0x0a20 // bits 23:20: the calibration the PHY measured
	cmnShmStatus        = 0x0a74 // bit 0: ready for commands
	pllCommonCtrl       = 0x1028
	txDPCtrl0           = 0x7000
	dpPCLKStat          = 0x7044 // bit 3: AUSPLL locked

	auxCtrl     = 0x0000 // in the lpdptx window
	auxLDOCtrl  = 0x0008
	auxMargin   = 0x000c
	auxShmCtrl0 = 0x0204
	auxShmCtrl1 = 0x0208
	auxControl  = 0x4000

	auxSleepSmall = 1 << 0
	auxSleepBig   = 1 << 1
	auxClampEn    = 1 << 2
	auxPowerDown  = 1 << 4

	crossbarDP    = 0x14 | 0x100<<5 | 1<<17 // protocol, one PMA's setting, both PMAs
	apbReq        = 1 << 0
	apbAck        = 1 << 1
	apbUnk28      = 1 << 28
	apbCmdMask    = 0x1ffffff << 3
	lockTimeout   = 10 * time.Millisecond
	dpStatePoll   = 10 * time.Millisecond
	dpPMABytReset = 1 << 0
	dpMACDiv20    = 1 << 1

	txaLDOClk        = 0x24 // in a lane's transmit block
	ldoBypassSmallOV = 1 << 8
	ldoBypassSmall   = 1 << 9
	ldoBypassBigOV   = 1 << 10
	ldoBypassBig     = 1 << 11
	ldoSmallOV       = 1 << 12
	ldoSmall         = 1 << 13
	ldoBigOV         = 1 << 14
	ldoBig           = 1 << 15
)

// dpRate is the PLL and lane setting of one link rate (dp_lr_config).
type dpRate struct {
	countTarget, fracDen, fracNum, pclkDiv, lfclk, vclkDiv uint32
	vregBypass, ldoBypass, div2                            bool
}

var dpRates = map[int]dpRate{ // MHz per lane
	1620: {0x21c, 0, 0, 0x13, 5, 2, true, true, true},
	2700: {0x1c2, 0x3ffe, 0x1fff, 9, 5, 2, true, true, false},
	5400: {0x1c2, 0x3ffe, 0x1fff, 4, 5, 0, true, true, false},
	8100: {0x2a3, 0x3ffc, 0x2ffd, 4, 6, 0, false, false, false},
}

// DPConfig is a PHY that only ever carries DisplayPort.
type DPConfig struct {
	Core, LPDPTX, AXI2AF, Pipe uint64
	Power                      []pmgr.Domain
	T                          Tunables // AXI2AF, CommonA, CommonB and LaneDP
}

// DPConfigFromFDT reads a Type-C PHY node's registers and tunables.
func DPConfigFromFDT(n *fdt.Node) (DPConfig, error) {
	var c DPConfig
	reg, names := n.Reg(), n.Strings("reg-names")
	for i, name := range names {
		if i >= len(reg) {
			break
		}
		switch name {
		case "core":
			c.Core = reg[i].Base
		case "lpdptx":
			c.LPDPTX = reg[i].Base
		case "axi2af":
			c.AXI2AF = reg[i].Base
		case "pipehandler":
			c.Pipe = reg[i].Base
		}
	}
	if c.Core == 0 || c.LPDPTX == 0 || c.AXI2AF == 0 || c.Pipe == 0 {
		return c, fmt.Errorf("atc: %s: registers %v", n.Path, names)
	}
	for _, x := range []struct {
		name string
		dst  *[]Tunable
	}{{"axi2af", &c.T.AXI2AF}, {"common-a", &c.T.CommonA}, {"common-b", &c.T.CommonB},
		{"lane0-dp", &c.T.LaneDP[0]}, {"lane1-dp", &c.T.LaneDP[1]}} {
		ts, ok := readTunable(n, x.name)
		if !ok {
			return c, fmt.Errorf("atc: %s has no apple,tunable-%s", n.Path, x.name)
		}
		*x.dst = ts
	}
	var err error
	c.Power, err = pmgr.FromFDT(n)
	return c, err
}

// DPPHY is that PHY. One goroutine owns it at a time.
type DPPHY struct {
	atc
	aux  mmio.Regs
	rate int // MHz; 0: not set
}

// NewDPPHY maps the PHY; its power domains must be on.
func NewDPPHY(c DPConfig, regs func(uint64) mmio.Regs) *DPPHY {
	t := c.T
	return &DPPHY{atc: atc{core: regs(c.Core), axi2af: regs(c.AXI2AF), pipe: regs(c.Pipe), t: &t}, aux: regs(c.LPDPTX)}
}

// On brings the PHY from any state to DisplayPort on four lanes, with the
// AUX channel running and no link rate.
func (p *DPPHY) On() error {
	p.auxOff()
	p.powerOff()
	p.pipeDummy()
	if err := p.wake(); err != nil {
		return err
	}
	c := p.core
	apply(c, p.t.CommonA)
	apply(p.axi2af, p.t.AXI2AF)
	apply(c, p.t.CommonB)
	apply(c, p.t.LaneDP[0])
	apply(c, p.t.LaneDP[1])
	p.postTunable()
	p.auxOn()
	mmio.Modify(c, CIO3PLL_CLK_CTRL, 0, 1<<1) // PCLK
	mmio.Modify(c, CIO3PLL_CLK_CTRL, 0, 1<<5) // REFCLK
	mmio.Modify(c, ACIOPHY_LANE_MODE, laneModeMask, laneDP|laneDP<<3|laneDP<<6|laneDP<<9)
	mmio.Modify(c, ACIOPHY_CROSSBAR, crossbarMask, crossbarDP)
	mmio.Modify(c, ATCPHY_MISC, MISC_LANE_SWAP, 0)
	for _, off := range []uint64{LN0_RX_PMAFSM, LN1_RX_PMAFSM} {
		mmio.Modify(c, off, 0, PMAFSM_PCS_OV)
		udelay()
		mmio.Modify(c, off, PMAFSM_PCS_REQ, 0)
	}
	mmio.Modify(c, ATCPHY_POWER_CTRL, 0, POWER_PHY_RESET_N)
	p.rate = 0
	return nil
}

// Off stops the AUX channel and puts the PHY to sleep.
func (p *DPPHY) Off() {
	p.auxOff()
	p.powerOff()
	p.rate = 0
}

func (p *DPPHY) auxOn() {
	c, x := p.core, p.aux
	mmio.Modify(c, txDPCtrl0, 0, 1<<2)           // lane reset off
	mmio.Modify(c, txDPCtrl0, 0, 1<<3)           // and its override on
	mmio.Modify(c, txDPCtrl0, 7<<10, 1<<10)      // DPRX PCLK: select, enable
	mmio.Modify(c, txDPCtrl0, 0, 1<<15)          //
	mmio.Modify(c, txDPCtrl0, 7<<4, 1<<4)        // DPTX PCLK1
	mmio.Modify(c, txDPCtrl0, 0, 1<<13)          //
	mmio.Modify(c, txDPCtrl0, 7<<7, 1<<7)        // DPTX PCLK2
	mmio.Modify(c, txDPCtrl0, 0, 1<<14)          //
	mmio.Modify(c, pllCommonCtrl, 0, 1<<24)      // wait for the common block before leaving reset
	mmio.Modify(x, auxControl, 0, auxClampEn)    // the AUX pads: power, then unclamp
	mmio.Modify(x, auxControl, 0, auxSleepSmall) //
	udelay()
	mmio.Modify(x, auxControl, 0, auxSleepBig)
	udelay()
	mmio.Modify(x, auxControl, auxClampEn, 0)
	mmio.Modify(x, auxControl, auxPowerDown, 0)
	mmio.Modify(x, auxControl, 1<<10, 0)         // termination code: MSB
	mmio.Modify(x, auxControl, 0x1f<<5, 0x16<<5) // and the rest
	mmio.Modify(x, auxLDOCtrl, 0, 0x1c00)        //
	mmio.Modify(x, auxShmCtrl1, 7<<20, 5<<20)    // PMA adjust
	mmio.Modify(x, auxShmCtrl1, 0, 1<<19)        //
	mmio.Modify(x, auxMargin, 1<<5, 0)           //
	mmio.Modify(x, auxCtrl, 1<<4, 0)             // power down off
	mmio.Modify(x, auxShmCtrl0, 0, 1<<15)        //
	mmio.Modify(x, auxCtrl, 0xf<<22, 3<<22)      // receive offset
	mmio.Modify(x, auxMargin, 0x1f<<6, 12<<6)    // transmit swing
}

func (p *DPPHY) auxOff() {
	c, x := p.core, p.aux
	mmio.Modify(x, auxControl, 0, auxPowerDown)
	mmio.Modify(x, auxCtrl, 0, 1<<4)
	mmio.Modify(x, auxControl, 0, auxClampEn)
	mmio.Modify(x, auxControl, auxSleepSmall, 0)
	udelay()
	mmio.Modify(x, auxControl, auxSleepBig, 0)
	udelay()
	for _, b := range []uint32{1 << 2, 1 << 15, 1 << 13, 1 << 14} {
		mmio.Modify(c, txDPCtrl0, b, 0)
	}
}

// SetRate programs the PLL and both lane pairs for a link rate in MHz per
// lane.
func (p *DPPHY) SetRate(mhz int) error {
	r, ok := dpRates[mhz]
	if !ok {
		return fmt.Errorf("atc: no link rate of %d MHz", mhz)
	}
	if p.rate == mhz {
		return nil
	}
	c := p.core
	if err := waitBits(c, cmnShmStatus, 1, 1, dpStatePoll); err != nil {
		return fmt.Errorf("atc: PHY not ready for a link rate: %w", err)
	}
	p.rate = 0
	mmio.Modify(c, auspllFreqCfg, 3, 0)
	// A: count target, no half or reverse divider, KI 8e3, KP 8e7, no scaling
	mmio.Modify(c, auspllFreqDescA, 0x3ff, r.countTarget)
	mmio.Modify(c, auspllFreqDescA, 1<<10|7<<11, 0)
	mmio.Modify(c, auspllFreqDescA, 0xf<<14|0xf<<18, 8<<14|3<<18)
	mmio.Modify(c, auspllFreqDescA, 0xf<<22|0xf<<26, 8<<22|7<<26)
	mmio.Modify(c, auspllFreqDescA, 3<<30, 0)
	mmio.Modify(c, auspllFreqDescB, 0x3fff, r.fracDen)
	mmio.Modify(c, auspllFreqDescB, 0x3fff<<14, r.fracNum<<14)
	// C: no spread spectrum, then the dividers
	mmio.Modify(c, auspllFreqDescC, 0xff|1<<8, 0)
	mmio.Modify(c, auspllFreqDescC, 0x1f<<9, r.pclkDiv<<9)
	mmio.Modify(c, auspllFreqDescC, 3<<14, 1<<14)
	mmio.Modify(c, auspllFreqDescC, 0xf<<16, r.lfclk<<16)
	mmio.Modify(c, auspllFreqDescC, 3<<20, r.vclkDiv<<20)
	mmio.Modify(c, auspllFreqDescC, 0, 1<<22)
	mmio.Modify(c, auspllClkoutDiv, 0x1f<<16, 7<<16)
	setBit(c, auspllClkoutDTCVreg, 1<<7, r.vregBypass)
	mmio.Modify(c, auspllBGR, 0, 1)
	for _, b := range []uint32{1 << 2, 1 << 4, 1 << 6} { // PCLK, PCLK2, reference outputs
		mmio.Modify(c, auspllClkoutMaster, 0, b)
	}
	if err := p.pllCommand(0); err != nil {
		return err
	}
	if err := waitBits(c, dpPCLKStat, 1<<3, 1<<3, lockTimeout); err != nil {
		return fmt.Errorf("atc: PLL did not lock at %d MHz: %w", mhz, err)
	}
	if err := p.pllCommand(0x2800); err != nil {
		return err
	}
	p.lane(0xd000, 0xb000, 0x9000, r)
	p.lane(0x14000, 0x12000, 0x10000, r)
	mmio.Modify(c, txDPCtrl0, dpPMABytReset, 0)
	mmio.Modify(c, txDPCtrl0, dpMACDiv20, 0)
	p.rate = mhz
	return nil
}

func setBit(r mmio.Regs, off uint64, bit uint32, on bool) {
	if on {
		mmio.Modify(r, off, 0, bit)
	} else {
		mmio.Modify(r, off, bit, 0)
	}
}

func (p *DPPHY) pllCommand(cmd uint32) error {
	c := p.core
	mmio.Modify(c, AUSPLL_APB_CMD_OVERRIDE, apbCmdMask, cmd<<3|apbReq|apbUnk28)
	err := waitBits(c, AUSPLL_APB_CMD_OVERRIDE, apbAck, apbAck, lockTimeout)
	mmio.Modify(c, AUSPLL_APB_CMD_OVERRIDE, apbReq, 0)
	if err != nil {
		return errors.New("atc: the PLL did not take a command")
	}
	return nil
}

// laneBlock is one of a lane's register blocks.
type laneBlock int

const (
	rx laneBlock = iota
	tx
	rxTop
)

// laneStep is one write of the lane sequence: first the field, then (as a
// second write, in this order) the override bit that makes it count.
type laneStep struct {
	block      laneBlock
	off        uint64
	clear, set uint32
	ov         uint32
	wait       bool
}

// laneSteps is atcphy_dp_configure_lane as a table. cal is the transmit
// calibration code the PHY measured.
func laneSteps(r dpRate, cal uint32) []laneStep {
	on := func(block laneBlock, off uint64, bit, ov uint32, wait bool) laneStep {
		return laneStep{block, off, 0, bit, ov, wait}
	}
	off := func(block laneBlock, o uint64, bits, ov uint32) laneStep {
		return laneStep{block, o, bits, 0, ov, false}
	}
	when := func(b bool, block laneBlock, o uint64, bit, ov uint32) laneStep {
		if b {
			return on(block, o, bit, ov, false)
		}
		return off(block, o, bit, ov)
	}
	s := []laneStep{
		on(tx, txaLDOClk, ldoSmall, ldoSmallOV, true),
		on(tx, txaLDOClk, ldoBig, ldoBigOV, true),
	}
	for _, b := range [][2]uint32{{ldoBypassSmall, ldoBypassSmallOV}, {ldoBypassBig, ldoBypassBigOV}} {
		if r.ldoBypass {
			s = append(s, on(tx, txaLDOClk, b[0], b[1], true))
		} else {
			s = append(s, laneStep{tx, txaLDOClk, b[0] | b[1], 0, 0, true})
		}
	}
	return append(s,
		// byte clock reset synchronizer: selected, enabled, not cleared
		on(tx, 0x00, 1<<6, 0, false),
		on(tx, 0x00, 1<<3, 1<<2, false),
		off(tx, 0x00, 1<<5, 1<<4),
		when(r.div2, tx, 0x04, 1<<9, 1<<8),
		on(tx, 0x04, 1<<23, 1<<22, false), // clock
		off(tx, 0x04, 1<<11, 1<<10),       // divider out of reset
		// impedance: base, calibration code as a thermometer, no margins
		laneStep{tx, 0x08, 0xf << 20, 0xf << 20, 1 << 19, false},
		laneStep{tx, 0x08, 0x3ffff << 1, (1<<cal - 1) << 1, 1 << 0, false},
		off(tx, 0x10, 0x3ffff<<1, 1<<0),
		off(tx, 0x10, 1<<20, 1<<19),
		off(tx, 0x14, 0x3ff<<1, 1<<0),
		off(tx, 0x14, 1<<12, 1<<11),
		off(tx, 0x14, 1<<14, 1<<13),
		off(tx, 0x14, 0x3f<<16, 1<<15),
		off(tx, 0x14, 1<<23, 1<<22),
		off(tx, 0x14, 1<<25, 1<<24),
		off(tx, 0x08, 1<<30, 1<<29), // not high impedance

		laneStep{rx, 0x04, 1 << 30, 0, 1 << 29, true}, // div20 reset pulse
		on(rx, 0x04, 1<<30, 0, false),
		on(rx, 0x30, 1<<24, 1<<25, false), // byte clock reset synchronizer
		laneStep{rx, 0x48, 0x1f << 25, cal << 25, 1 << 30, false},
		laneStep{rx, 0x54, 7 << 25, 3 << 25, 0, false}, // clock delay
		off(rx, 0x28, 0x1f<<27, 0),                     // regulator adjust, its override in another register
		on(rx, 0x34, 1<<15, 0, false),
		off(rx, 0x48, 1<<21, 1<<22), // no receive termination
		off(rx, 0x54, 1<<21, 1<<22), // no test mode
		// voltage reference, with a boost pulse
		on(rx, 0x60, 1<<30, 1<<31, false),
		laneStep{rx, 0x60, 3 << 28, 3 << 28, 0, false},
		laneStep{rx, 0x60, 3 << 13, 2 << 13, 1 << 15, false},
		laneStep{rx, 0x60, 0x1f << 7, 0x18 << 7, 1 << 12, false},
		on(rx, 0x60, 1<<18, 1<<19, false),
		on(rx, 0x60, 1<<16, 1<<17, true),
		laneStep{rx, 0x60, 1 << 16, 0, 1 << 17, true},
		off(rx, 0x34, 1<<0, 1<<1), // no pre- or post-emphasis, no bias
		off(rx, 0x34, 1<<2, 1<<3),
		off(rx, 0x30, 1<<30, 1<<31),
		off(rx, 0x48, 1<<23, 1<<24),
		on(rxTop, 0xf0, 1, 0, false),
		when(r.div2, rx, 0x54, 1<<28, 1<<29),
		off(rx, 0x54, 1<<30, 1<<31),
		off(rx, 0x30, 1<<28, 1<<29),
		// margins and codes to zero
		off(rx, 0x4c, 0x1f<<15, 1<<20),
		off(rx, 0x4c, 1<<21, 1<<22),
		off(rx, 0x4c, 0xf<<23, 1<<27),
		off(rx, 0x4c, 3<<28, 1<<30),
		off(rx, 0x50, 0xf<<0, 1<<4),
		off(rx, 0x50, 3<<5, 1<<7),
		off(rx, 0x50, 7<<8, 1<<11),
		off(rx, 0x50, 3<<12, 1<<14),
		off(rx, 0x50, 3<<15, 1<<17),
		off(rx, 0x50, 0xf<<18, 1<<22),
		on(rx, 0x2c, 1<<25, 1<<26, true), // regulator: small, big, adjust
		on(rx, 0x2c, 1<<23, 1<<24, true),
		laneStep{rx, 0x28, 0x1f << 27, 0xa << 27, 0, false},
		on(rx, 0x34, 1<<15, 0, true),
		on(rx, 0x54, 1<<23, 1<<24, true), // transmitter, then its clock
		on(rx, 0x00, 1<<20, 1<<21, false),
		off(rx, 0x30, 1<<22, 1<<23),
	)
}

// lane configures one lane pair; tx, rxShm and rxTopBase are its blocks.
func (p *DPPHY) lane(txShm, rxShm, rxTopBase uint64, r dpRate) {
	base := [...]uint64{rx: rxShm, tx: txShm, rxTop: rxTopBase}
	cal := p.core.Read32(ausTXCal) >> 20 & 0xf
	for _, s := range laneSteps(r, cal) {
		at := base[s.block] + s.off
		mmio.Modify(p.core, at, s.clear, s.set)
		if s.ov != 0 {
			mmio.Modify(p.core, at, 0, s.ov)
		}
		if s.wait {
			udelay()
		}
	}
}
