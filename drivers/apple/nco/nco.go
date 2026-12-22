// Package nco drives the Apple Silicon numerically controlled oscillator
// ("apple,t6000-nco" / "apple,nco"), after Asahi Linux's clk-apple-nco.c.
//
// The MCA's bit clock is one channel of this block. The parent is the
// fixed clock-ref-nco (1.068 GHz on this Mac). A speaker playback at
// 48 kHz with a 256-cycle frame needs a 12.288 MHz bit clock.
package nco

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible strings. The device tree lists the SoC-specific one first;
// godeep binds on that exact string.
const (
	Compatible     = "apple,t6000-nco"
	CompatibleBase = "apple,nco"

	ChannelStride = 0x4000
	ChannelRegs   = 20

	ParentHzJ316 = 1_068_000_000
	BCLK48x256   = 12_288_000
)

const (
	regCtrl    = 0
	ctrlEn     = 1 << 31
	regDiv     = 4
	regInc1    = 8
	regInc2    = 12
	regAcc     = 16
	accInit    = 1 << 31
	lfsrPoly   = 0xa01
	lfsrInit   = 0x7ff
	lfsrLen    = 11
	lfsrPeriod = (1 << lfsrLen) - 1
	coarseOff  = 2
)

// lfsrFwd[i] is the Galois LFSR state Asahi uses as the coarse divisor
// for divisor index i. Index 0 is the special case 0.
var lfsrFwd, lfsrInv = lfsrTables()

func lfsrTables() (fwd, inv [1 << lfsrLen]uint16) {
	state := uint32(lfsrInit)
	for i := lfsrPeriod; i > 0; i-- {
		if state&1 != 0 {
			state = (state >> 1) ^ (lfsrPoly >> 1)
		} else {
			state >>= 1
		}
		fwd[i] = uint16(state)
		inv[state] = uint16(i)
	}
	return fwd, inv
}

// DivReg encodes an integer divisor the way REG_DIV wants it: the low two
// bits are div%4, and bits [12:2] are the LFSR state of (div/4 - 2).
// ok is false when the coarse part is outside the table.
func DivReg(div int) (reg uint32, ok bool) {
	coarse := div / 4
	if coarse < coarseOff || coarse >= coarseOff+(1<<lfsrLen) {
		return 0, false
	}
	field := uint32(lfsrFwd[coarse-coarseOff])
	return field<<2 | uint32(div%4), true
}

// DivOf is the inverse of DivReg, for tests.
func DivOf(reg uint32) int {
	coarse := int(lfsrInv[(reg>>2)&lfsrPeriod]) + coarseOff
	return coarse*4 + int(reg&3)
}

// Rate is the register program for one channel: integer divisor 2*parent/rate,
// and the two accumulator increments. inc2 is written even when it wraps,
// which is what the Linux driver does for 12.288 MHz from 1.068 GHz.
func Rate(parent, rate uint64) (div, inc1, inc2 uint32, err error) {
	if rate == 0 || parent == 0 {
		return 0, 0, 0, errors.New("nco: zero rate")
	}
	d := 2 * parent / rate
	reg, ok := DivReg(int(d))
	if !ok {
		return 0, 0, 0, fmt.Errorf("nco: divisor %d out of range", d)
	}
	inc1 = uint32(2*parent - d*rate)
	inc2 = uint32(int32(int64(inc1) - int64(rate)))
	return reg, inc1, inc2, nil
}

// Channels is how many channels a register window of regSize bytes holds.
func Channels(regSize uint64) int {
	if regSize < ChannelRegs {
		return 0
	}
	return int((regSize-ChannelRegs)/ChannelStride) + 1
}

// Config is what the board resolves from the device tree.
type Config struct {
	Channels int
	ParentHz uint64
	Power    []pmgr.Domain
}

// ConfigFromFDT resolves an NCO node. The parent rate comes from the
// fixed clock its "clocks" property names.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	if len(reg) == 0 {
		return c, fmt.Errorf("nco: %s has no registers", n.Path)
	}
	c.Channels = Channels(reg[0].Size)
	if c.Channels < 1 {
		return c, fmt.Errorf("nco: %s register window is %d bytes", n.Path, reg[0].Size)
	}
	clks, err := n.Refs("clocks", "#clock-cells")
	if err != nil || len(clks) == 0 {
		return c, fmt.Errorf("nco: %s has no parent clock", n.Path)
	}
	freq := clks[0].Node.U32s("clock-frequency")
	if len(freq) != 1 || freq[0] == 0 {
		return c, fmt.Errorf("nco: %s parent has no clock-frequency", clks[0].Node.Path)
	}
	c.ParentHz = uint64(freq[0])
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// Controller owns one NCO register window.
type Controller struct {
	mu       sync.Mutex
	r        mmio.Regs
	n        int
	parentHz uint64
	log      func(string, ...any) // kernel log; nil in tests
}

// New wraps an NCO window. parentHz is its fixed parent clock.
func New(r mmio.Regs, channels int, parentHz uint64) *Controller {
	if channels < 1 {
		channels = 1
	}
	return &Controller{r: r, n: channels, parentHz: parentHz}
}

// ParentHz is the fixed parent clock.
func (c *Controller) ParentHz() uint64 { return c.parentHz }

func (c *Controller) off(ch int) (uint64, error) {
	if ch < 0 || ch >= c.n {
		return 0, fmt.Errorf("nco: channel %d out of range [0,%d)", ch, c.n)
	}
	return uint64(ch) * ChannelStride, nil
}

// SetRate programs channel ch for rate Hz and enables it. The channel is
// disabled while the divisor is written, then left running: a cold boot
// does not have it enabled already.
func (c *Controller) SetRate(ch int, rate uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	base, err := c.off(ch)
	if err != nil {
		return err
	}
	div, inc1, inc2, err := Rate(c.parentHz, rate)
	if err != nil {
		return err
	}
	ctrl := c.r.Read32(base+regCtrl) &^ ctrlEn
	c.r.Write32(base+regCtrl, ctrl)
	c.r.Write32(base+regDiv, div)
	c.r.Write32(base+regInc1, inc1)
	c.r.Write32(base+regInc2, inc2)
	c.r.Write32(base+regAcc, accInit)
	c.r.Write32(base+regCtrl, ctrl|ctrlEn)
	c.say("ch %d: %d Hz from parent %d Hz, div wrote %#x read %#x (divisor %d), inc1 %#x inc2 %#x, ctrl %#x",
		ch, rate, c.parentHz, div, c.r.Read32(base+regDiv), DivOf(div), inc1, inc2, c.r.Read32(base+regCtrl))
	return nil
}

// Disable stops channel ch. The divisor registers are left as they are.
func (c *Controller) Disable(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	base, err := c.off(ch)
	if err != nil {
		return err
	}
	c.r.Write32(base+regCtrl, c.r.Read32(base+regCtrl)&^ctrlEn)
	c.say("ch %d off, ctrl %#x", ch, c.r.Read32(base+regCtrl))
	return nil
}

func (c *Controller) say(format string, args ...any) {
	if c.log != nil {
		c.log(format, args...)
	}
}

// Control is channel ch's control register: bits 21:20 are set while it
// runs (seen on Linux), about 0.1 ms after SetRate.
func (c *Controller) Control(ch int) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	base, err := c.off(ch)
	if err != nil {
		return 0
	}
	return c.r.Read32(base + regCtrl)
}

// Devices reports the block for lsdev.
func (c *Controller) Devices() []string {
	return []string{fmt.Sprintf("%d channels, parent %d Hz", c.n, c.parentHz)}
}

// Drivers returns device drivers for the t6000 and generic compatible strings.
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("nco: no registers")
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case error:
			return c
		case nil:
			cfg.Channels = Channels(d.Reg[0].Size)
			cfg.ParentHz = ParentHzJ316
		default:
			return fmt.Errorf("nco: unexpected config %T", d.Config)
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("nco: power domain %s: %w", p.Name, err)
			}
		}
		if cfg.Channels < 1 {
			cfg.Channels = Channels(d.Reg[0].Size)
		}
		if cfg.ParentHz == 0 {
			return errors.New("nco: parent clock frequency is unknown")
		}
		ctl := New(regs(d.Reg[0].Base), cfg.Channels, cfg.ParentHz)
		ctl.log = d.Logf
		d.Logf("%d channels, parent %d Hz, off until play", cfg.Channels, cfg.ParentHz)
		d.Ready(ctl)
		<-ctx.Done()
		return nil
	}}
}
