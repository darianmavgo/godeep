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
	"strings"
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

	REG_TX_SRAM_SIZE = 0x0094
	REG_RX_SRAM_SIZE = 0x0098
	SRAM_BLOCK       = 2048

	CHAN_BASE   = 0x8000
	CHAN_STRIDE = 0x0200

	REG_CHAN_CTL         = 0x0000
	CHAN_CTL_RESET_RINGS = 1 << 0

	REG_CHAN_INTSTATUS = 0x0010 // W1C, + 4 * irqIndex
	REG_CHAN_INTMASK   = 0x0020 // + 4 * irqIndex
	STATUS_DESC_DONE   = 1 << 0
	STATUS_ERR         = 1 << 6

	REG_BUS_WIDTH        = 0x0040
	BUS_WIDTH_WORD_16BIT = 1 << 0
	BUS_WIDTH_WORD_32BIT = 2 << 0
	BUS_WIDTH_FRAME_2    = 1 << 4
	BUS_WIDTH_FRAME_4    = 2 << 4

	REG_CHAN_SRAM_CARVEOUT = 0x0050 // 31:16 size, 15:0 base
	REG_CHAN_FIFOCTL       = 0x0054

	REG_RESIDUE     = 0x0064
	REG_DESC_RING   = 0x0070
	REG_REPORT_RING = 0x0074
	RING_EMPTY      = 1 << 8
	RING_FULL       = 1 << 9

	FLAG_DESC_NOTIFY = 1 << 16
)

// DescWriteOff is the descriptor FIFO for channel ch. It is not inside
// the per-channel window: even and odd channels have separate pages.
func DescWriteOff(ch int) uint64 {
	return 0x10000 + uint64(ch/2)*4 + uint64(ch&1)*0x4000
}

// ReportReadOff is the report FIFO matching DescWriteOff.
func ReportReadOff(ch int) uint64 {
	return 0x10100 + uint64(ch/2)*4 + uint64(ch&1)*0x4000
}

// FIFOControl is the FIFO limit and threshold for a word of wordBytes.
// A 4-byte sample is limit 0xc0 and threshold 0x60.
func FIFOControl(wordBytes int) uint32 {
	return uint32(0x30*wordBytes)<<16 | uint32(0x18*wordBytes)
}

// ErrRingFull is Submit when the four-slot descriptor ring is full.
var ErrRingFull = errors.New("admac: descriptor ring full")

// Config is what the board resolves from the device tree.
type Config struct {
	NChannels int
	DARTs     []dart.Stream
	Power     []pmgr.Domain
	Reset     uint64 // power domain register whose reset the audio blocks share, or 0
}

// ConfigFromFDT resolves an apple,t6000-admac node. dma-channels wins
// over the older apple,nchannels property. Every iommus entry is kept:
// this Mac lists two DARTs, both stream 2.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	c := Config{NChannels: 24}
	if v := n.U32s("dma-channels"); len(v) == 1 && v[0] > 0 && v[0] <= 64 {
		c.NChannels = int(v[0])
	} else if v := n.U32s("apple,nchannels"); len(v) == 1 && v[0] > 0 && v[0] <= 64 {
		c.NChannels = int(v[0])
	}
	c.DARTs = dart.Streams(n)
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	refs, err := n.Refs("resets", "#reset-cells")
	if err != nil {
		return c, fmt.Errorf("admac: resets: %w", err)
	}
	if len(refs) > 0 {
		if c.Reset, err = pmgr.Address(refs[0].Node); err != nil {
			return c, err
		}
	}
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
	mu        sync.Mutex
	r         mmio.Regs
	nchan     int
	alloc     *dma.Allocator
	darts     []mmio.Regs
	active    uint64 // bitmask of enabled channels
	submits   atomic.Uint64
	reports   atomic.Uint64
	markSub   uint64 // counts at the last ResetChannel, for this playback
	markRep   uint64
	errLogged uint64 // bitmask: already logged a report error on this channel
	log       func(string, ...any)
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
	c.markSub = c.submits.Load()
	c.markRep = c.reports.Load()
	c.errLogged &^= 1 << uint(ch)
	c.r.Write32(chanOff(ch, REG_CHAN_CTL), CHAN_CTL_RESET_RINGS)
	c.r.Write32(chanOff(ch, REG_CHAN_CTL), 0)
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
	// The other bits stay: capture channels come up with 0xf00 set, and
	// without it most samples are lost (boot 8, 2026-12-15).
	const mask = 0xf | 0xf<<4
	keep := c.r.Read32(chanOff(ch, REG_BUS_WIDTH)) &^ mask
	c.r.Write32(chanOff(ch, REG_BUS_WIDTH), keep|v)
	c.r.Write32(chanOff(ch, REG_CHAN_FIFOCTL), FIFOControl(wordBits/8))
	return nil
}

// UseSRAM gives channel ch a block of the controller's sample memory, which
// each direction has its own of. Channel k of a direction gets block k.
func (c *Controller) UseSRAM(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	size := c.r.Read32(REG_TX_SRAM_SIZE + uint64(ch%2)*4)
	base := uint32(ch/2) * SRAM_BLOCK
	if base+SRAM_BLOCK > size {
		return fmt.Errorf("admac: channel %d: no sample memory left (%d bytes)", ch, size)
	}
	c.r.Write32(chanOff(ch, REG_CHAN_SRAM_CARVEOUT), SRAM_BLOCK<<16|base)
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
		return ErrRingFull
	}
	// The hardware descriptor carries the notify flag only. id is unused:
	// the report words do not echo a caller-chosen id on this block.
	_ = id
	var flags uint32
	if notify {
		flags = FLAG_DESC_NOTIFY
	}
	w := DescWriteOff(ch)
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
	rr := ReportReadOff(ch)
	count := c.r.Read32(rr)
	_ = c.r.Read32(rr)
	_ = c.r.Read32(rr)
	flags := c.r.Read32(rr)
	n := c.reports.Add(1)
	if n == c.markRep+1 {
		c.say("ch %d first report: count %d flags %#x", ch, count, flags)
	}
	if flags&STATUS_ERR != 0 && c.errLogged&(1<<uint(ch)) == 0 {
		c.errLogged |= 1 << uint(ch)
		c.say("ch %d report error: count %d flags %#x", ch, count, flags)
	}
	return Report{Count: count, Flags: flags, ID: uint8(flags & 0xff)}, true, nil
}

// Start enables channel ch (single-bit W1S write to REG_TX_EN or REG_RX_EN).
func (c *Controller) Start(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	// Clear and unmask descriptor-done and error before the start bit,
	// or the block does not retire descriptors. irq index 0.
	const irq = STATUS_DESC_DONE | STATUS_ERR
	c.r.Write32(chanOff(ch, REG_CHAN_INTSTATUS), irq)
	c.r.Write32(chanOff(ch, REG_CHAN_INTMASK), irq)
	bit := uint32(1) << uint(ch/2)
	if ch%2 == 0 {
		c.r.Write32(REG_TX_EN, bit)
	} else {
		c.r.Write32(REG_RX_EN, bit)
	}
	c.active |= 1 << uint(ch)
	c.say("ch %d started", ch)
	return nil
}

// Stop disables channel ch (single-bit W1C write to REG_TX_EN_CLR or REG_RX_EN_CLR).
func (c *Controller) Stop(ch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return err
	}
	was := c.active&(1<<uint(ch)) != 0
	c.stopLocked(ch)
	if was {
		extra := ""
		if f := c.Fault(); f != "" {
			extra = "; " + f
		}
		c.say("ch %d stopped: submits %d, reports %d%s", ch, c.submits.Load()-c.markSub, c.reports.Load()-c.markRep, extra)
	}
	return nil
}

func (c *Controller) say(format string, args ...any) {
	if c.log != nil {
		c.log(format, args...)
	}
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

// CanSubmit reports whether channel ch has room for another descriptor.
func (c *Controller) CanSubmit(ch int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validChan(ch); err != nil {
		return false, err
	}
	return c.r.Read32(chanOff(ch, REG_DESC_RING))&RING_FULL == 0, nil
}

// Registers describes the controller and the given channels, for a test that
// failed. It leaves the FIFOs alone.
func (c *Controller) Registers(chs ...int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, o := range []uint64{0, 8, 0x28, REG_TX_SRAM_SIZE, REG_RX_SRAM_SIZE} {
		fmt.Fprintf(&b, "%x=%x ", o, c.r.Read32(o))
	}
	for _, ch := range chs {
		fmt.Fprintf(&b, "ch%d ", ch)
		for _, o := range []uint64{0, 0x40, 0x50, 0x54, 0x58, 0x5c, 0x60, 0x64, 0x70, 0x74} {
			fmt.Fprintf(&b, "%x=%x ", o, c.r.Read32(chanOff(ch, o)))
		}
	}
	return b.String()
}

// Allocator returns the DART-translated DMA allocator for audio buffers.
func (c *Controller) Allocator() *dma.Allocator { return c.alloc }

// Fault is the text of every attached DART's current fault, or "".
func (c *Controller) Fault() string {
	var b strings.Builder
	for i, r := range c.darts {
		if r == nil {
			continue
		}
		if f := dart.Fault(r); f != "" {
			if b.Len() > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "dart%d: %s", i, f)
		}
	}
	return b.String()
}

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
	if f := c.Fault(); f != "" {
		out = append(out, "DART fault: "+f)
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
		if cfg.Reset != 0 {
			// The I2S controller is in the same domain: its driver waits
			// for this one (mca.Config.After).
			if err := pmgr.Reset(ctx, regs(cfg.Reset)); err != nil {
				return fmt.Errorf("admac: reset: %w", err)
			}
		}
		alloc := d.DMA
		var darts []mmio.Regs
		if len(cfg.DARTs) > 0 && alloc != nil {
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("admac: dart build: %w", err)
			}
			defer dt.Free()
			for _, s := range cfg.DARTs {
				r := regs(s.Base)
				if err := dart.Attach(r, s.Stream, dt); err != nil {
					return fmt.Errorf("admac: dart %#x stream %d: %w", s.Base, s.Stream, err)
				}
				darts = append(darts, r)
			}
			alloc = alloc.Translated(IOVABase)
		}
		ctl := New(regs(d.Reg[0].Base), cfg.NChannels, alloc)
		ctl.darts = darts
		ctl.log = d.Logf
		d.Logf("%d channels, %d DARTs attached, idle", cfg.NChannels, len(darts))
		d.Ready(ctl)
		<-ctx.Done()
		// Stop every active channel cleanly on shutdown.
		for ch := 0; ch < ctl.nchan; ch++ {
			_ = ctl.Stop(ch)
		}
		return nil
	}}
}
