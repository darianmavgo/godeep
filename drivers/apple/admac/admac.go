// Package admac drives the Apple Silicon Audio DMA Controller
// ("apple,t6000-admac" / "apple,admac"), after Asahi Linux's
// drivers/dma/apple-admac.c.
//
// Even channels (0, 2, 4, ...) stream PCM samples from memory to MCA TX;
// odd channels (1, 3, 5, ...) capture samples from MCA RX to memory. Each
// channel has a 4-slot descriptor ring fed by four sequential 32-bit writes
// to REG_DESC_WRITE and a matching report ring read via REG_REPORT_READ.
package admac

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible strings for Apple ADMAC.
const (
	Compatible     = "apple,t6000-admac"
	CompatibleBase = "apple,admac"

	IOVABase = 0x1000_0000
)

// Register offsets (Asahi Linux drivers/dma/apple-admac.c).
const (
	REG_TX_EN     = 0x0000 // W1S: bit (ch/2)
	REG_TX_EN_CLR = 0x0004 // W1C
	REG_RX_EN     = 0x0008 // W1S: bit (ch/2)
	REG_RX_EN_CLR = 0x000c // W1C

	REG_TX_INTSTATE_BASE = 0x0030 // + 4 * irqIndex
	REG_RX_INTSTATE_BASE = 0x0040 // + 4 * irqIndex

	CHAN_BASE   = 0x8000
	CHAN_STRIDE = 0x0200

	REG_CHAN_CTL         = 0x0000
	CHAN_CTL_RESET_RINGS = 1 << 0
	CHAN_CTL_RST_RESIDUE = 1 << 1

	REG_CHAN_INTSTATUS  = 0x0010 // W1C
	REG_CHAN_INTMASK    = 0x0020 // + 4 * irqIndex
	INT_DESC_DONE       = 1 << 0
	INT_DESC_EMPTY      = 1 << 1
	INT_REPORT_FULL     = 1 << 2
	INT_DESC_RING_ERROR = 1 << 3

	REG_BUS_WIDTH        = 0x0040
	BUS_WIDTH_WORD_16BIT = 1 << 0
	BUS_WIDTH_WORD_32BIT = 2 << 0
	BUS_WIDTH_FRAME_2    = 1 << 4
	BUS_WIDTH_FRAME_4    = 2 << 4

	REG_RESIDUE     = 0x0064
	REG_DESC_RING   = 0x0070
	REG_REPORT_RING = 0x0074
	RING_EMPTY      = 1 << 8
	RING_FULL       = 1 << 9

	REG_DESC_WRITE  = 0x0080
	REG_REPORT_READ = 0x0090

	FLAG_DESC_NOTIFY = 1 << 16
)

// Config is what the board resolves from the device tree.
type Config struct {
	NChannels  int
	DART       uint64
	DARTStream int
	Power      []pmgr.Domain
}

// ConfigFromFDT resolves an apple,t6000-admac node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	c := Config{NChannels: 24}
	if v := n.U32s("apple,nchannels"); len(v) == 1 && v[0] > 0 && v[0] <= 64 {
		c.NChannels = int(v[0])
	}
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil && len(iommus) > 0 {
		if dr := iommus[0].Node.Reg(); len(dr) > 0 {
			c.DART = dr[0].Base
			if len(iommus[0].Args) > 0 {
				c.DARTStream = int(iommus[0].Args[0])
			}
		}
	}
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	return c, nil
}

// Report is one completion report popped from REG_REPORT_READ.
type Report struct {
	Count uint32
	Flags uint32
	ID    uint8
}

// Controller owns the ADMAC MMIO block.
type Controller struct {
	mu       sync.Mutex
	r        mmio.Regs
	nchan    int
	alloc    *dma.Allocator
	dartRegs mmio.Regs
	active   uint64 // bitmask of enabled channels
	submits  atomic.Uint64
	reports  atomic.Uint64
}

// New wraps an ADMAC register window.
func New(r mmio.Regs, nchan int, alloc *dma.Allocator) *Controller {
	if nchan <= 0 {
		nchan = 24
	}
	return &Controller{r: r, nchan: nchan, alloc: alloc}
}

func chanOff(ch int, reg uint64) uint64 {
	return CHAN_BASE + uint64(ch)*CHAN_STRIDE + reg
}

func (c *Controller) validChan(ch int) error {
	if ch < 0 || ch >= c.nchan {
		return fmt.Errorf("admac: channel %d out of range [0,%d)", ch, c.nchan)
	}
	return nil
}

// ResetChannel stops channel ch and resets its descriptor/report rings.
func (c *Controller) ResetChannel(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	c.stopLocked(ch)
	c.r.Write32(chanOff(ch, REG_CHAN_CTL), CHAN_CTL_RESET_RINGS|CHAN_CTL_RST_RESIDUE)
	c.r.Write32(chanOff(ch, REG_CHAN_CTL), 0)
	c.r.Write32(chanOff(ch, REG_CHAN_INTSTATUS), 0xffffffff)
	return nil
}

// ConfigureBus sets the channel word and frame size (e.g. 32-bit stereo).
func (c *Controller) ConfigureBus(ch int, wordBits, frameWords int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	var v uint32
	switch wordBits {
	case 16:
		v |= BUS_WIDTH_WORD_16BIT
	case 32:
		v |= BUS_WIDTH_WORD_32BIT
	default:
		return fmt.Errorf("admac: unsupported word size %d", wordBits)
	}
	switch frameWords {
	case 1:
	case 2:
		v |= BUS_WIDTH_FRAME_2
	case 4:
		v |= BUS_WIDTH_FRAME_4
	default:
		return fmt.Errorf("admac: unsupported frame words %d", frameWords)
	}
	c.r.Write32(chanOff(ch, REG_BUS_WIDTH), v)
	return nil
}

// Submit pushes one DMA buffer descriptor into channel ch's ring.
func (c *Controller) Submit(ch int, busAddr uint64, length uint32, id uint8, notify bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	if c.r.Read32(chanOff(ch, REG_DESC_RING))&RING_FULL != 0 {
		return errors.New("admac: descriptor ring full")
	}
	flags := uint32(id)
	if notify {
		flags |= FLAG_DESC_NOTIFY
	}
	w := chanOff(ch, REG_DESC_WRITE)
	c.r.Write32(w, uint32(busAddr))
	c.r.Write32(w, uint32(busAddr>>32))
	c.r.Write32(w, length)
	c.r.Write32(w, flags)
	c.submits.Add(1)
	return nil
}

// PollReport reads one completion report from channel ch if available.
func (c *Controller) PollReport(ch int) (Report, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return Report{}, false, err
	}
	if c.r.Read32(chanOff(ch, REG_REPORT_RING))&RING_EMPTY != 0 {
		return Report{}, false, nil
	}
	rr := chanOff(ch, REG_REPORT_READ)
	count := c.r.Read32(rr)
	_ = c.r.Read32(rr)
	_ = c.r.Read32(rr)
	flags := c.r.Read32(rr)
	c.reports.Add(1)
	return Report{Count: count, Flags: flags, ID: uint8(flags & 0xff)}, true, nil
}

// Start enables channel ch (single-bit W1S write to REG_TX_EN or REG_RX_EN).
func (c *Controller) Start(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	bit := uint32(1) << uint(ch/2)
	if ch%2 == 0 {
		c.r.Write32(REG_TX_EN, bit)
	} else {
		c.r.Write32(REG_RX_EN, bit)
	}
	c.active |= 1 << uint(ch)
	return nil
}

// Stop disables channel ch (single-bit W1C write to REG_TX_EN_CLR or REG_RX_EN_CLR).
func (c *Controller) Stop(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	c.stopLocked(ch)
	return nil
}

func (c *Controller) stopLocked(ch int) {
	bit := uint32(1) << uint(ch/2)
	if ch%2 == 0 {
		c.r.Write32(REG_TX_EN_CLR, bit)
	} else {
		c.r.Write32(REG_RX_EN_CLR, bit)
	}
	c.active &^= 1 << uint(ch)
}

// Allocator returns the DART-translated DMA allocator for audio buffers.
func (c *Controller) Allocator() *dma.Allocator { return c.alloc }

// Channels returns the channel count.
func (c *Controller) Channels() int { return c.nchan }

// Devices reports ADMAC status for lsdev.
func (c *Controller) Devices() []string {
	c.mu.Lock()
	active := c.active
	c.mu.Unlock()
	out := []string{
		fmt.Sprintf("%d channels (active mask %#x); submits %d, reports %d",
			c.nchan, active, c.submits.Load(), c.reports.Load()),
	}
	if c.dartRegs != nil {
		if f := dart.Fault(c.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns device drivers for both t6000 and generic Apple ADMAC strings.
func Drivers(regs func(base uint64) mmio.Regs) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("admac: no registers")
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case error:
			return c
		case nil:
			cfg.NChannels = 24
		default:
			return fmt.Errorf("admac: unexpected config %T", d.Config)
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("admac: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var dartRegs mmio.Regs
		if cfg.DART != 0 && alloc != nil {
			dartRegs = regs(cfg.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("admac: dart build: %w", err)
			}
			defer dt.Free()
			if err := dart.Attach(dartRegs, cfg.DARTStream, dt); err != nil {
				return fmt.Errorf("admac: dart attach: %w", err)
			}
			alloc = alloc.Translated(IOVABase)
		}
		ctl := New(regs(d.Reg[0].Base), cfg.NChannels, alloc)
		ctl.dartRegs = dartRegs
		d.Ready(ctl)
		<-ctx.Done()
		// Stop every active channel cleanly on shutdown.
		for ch := 0; ch < ctl.nchan; ch++ {
			_ = ctl.Stop(ch)
		}
		return nil
	}}
}
