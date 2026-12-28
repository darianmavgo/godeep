// Package prores drives the M1 Pro's ProRes engine ("apple,t6000-prores"),
// after the Linux driver and m1n1's experiment (MIT). The engine has no
// firmware: jobs are descriptors in a DMA ring, a head register hands them
// over, and an interrupt and a tail report them done. It encodes every
// ProRes profile and decodes 4:2:2 and 4:4:4 frames.
package prores

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
	"github.com/darianmavgo/puremedia/prores"
)

// Compatible is the engine's device tree name.
const Compatible = "apple,t6000-prores"

// Registers.
const (
	ID          = 0x00
	MODE        = 0x08
	IRQ_ENABLE  = 0x0c
	IRQ_STATUS  = 0x10 // write 1 to clear
	ST0         = 0x14
	ST1         = 0x18 // bits 31:16: the last finished decode's id
	ST2         = 0x1c
	DETAIL      = 0x3c
	RING_SIZE   = 0x100
	RING_LO     = 0x104
	RING_HI     = 0x108
	RING_HEAD   = 0x10c
	RING_TAIL   = 0x110
	STATS0      = 0x278 // low, high, capacity
	STATS1      = 0x358
	QUANT_LUMA  = 0x800 // + 0x80 per bank
	QUANT_CHROM = 0x1000
	DC_SCALE    = 0x1800

	MODE_RUN  = 0xd
	IRQ_DONE  = 1 << 0
	IRQ_ERROR = 1 << 1

	iovaBase   = 0x1000_0000
	statsBytes = 2 << 20
	jobTimeout = time.Second
	pollEvery  = 4 * time.Millisecond // in case an interrupt gets lost
)

// tunables are the settings the engine needs before its first job, in
// order, as offset, mask and value: m1n1's proxyclient/experiments/prores.py (MIT, the Asahi Linux
// Contributors).
var tunables = [][3]uint32{
	{0x118, 0x07ff07ff, 0x00000600}, {0x148, 0x00000001, 0x00000001},
	{0x160, 0x800f3fff, 0x800a04ff}, {0x164, 0x07ff07ff, 0x07800080},
	{0x170, 0x800f3fff, 0x800404ff}, {0x174, 0x07ff07ff, 0x06000080},
	{0x180, 0x800f3fff, 0x800504ff}, {0x184, 0x07ff07ff, 0x06800080},
	{0x190, 0x800f3fff, 0x800004ff}, {0x194, 0x000000ff, 0x00000040},
	{0x1a0, 0x800f3fff, 0x800104ff}, {0x1a4, 0x000000ff, 0x00000080},
	{0x1b0, 0x800f3fff, 0x800204ff}, {0x1b4, 0x000000ff, 0x00000040},
	{0x1c0, 0x800f3fff, 0x800304ff}, {0x1c4, 0x000000ff, 0x00000040},
	{0x1d0, 0xbc00ff86, 0xa4000786}, {0x1d4, 0x000000ff, 0x00000020},
	{0x1d8, 0x000000ff, 0x000000ff}, {0x1dc, 0x00ffffff, 0x00928170},
	{0x270, 0x800f3fff, 0x800b08ff}, {0x274, 0x07ff07ff, 0x07000080},
	{0x280, 0xffffffc0, 0x00180000}, {0x290, 0x800f3fff, 0x800004ff},
	{0x294, 0x000000ff, 0x00000080}, {0x2a0, 0x800f3fff, 0x800104ff},
	{0x2a4, 0x000000ff, 0x00000080}, {0x2b0, 0x800f3fff, 0x800204ff},
	{0x2b4, 0x000000ff, 0x00000040}, {0x2c0, 0x800f3fff, 0x800304ff},
	{0x2c4, 0x000000ff, 0x00000040}, {0x2d0, 0x802ff04c, 0x80070040},
	{0x2d4, 0x00000001, 0x00000000}, {0x2d8, 0xffff0003, 0x00ff0003},
	{0x2e0, 0x07ff07ff, 0x06000040}, {0x2f8, 0x802ff04c, 0x80081040},
	{0x2fc, 0x00000001, 0x00000000}, {0x300, 0xffff0003, 0x00ff0003},
	{0x308, 0x07ff07ff, 0x06400040}, {0x320, 0x802ff04c, 0x80092040},
	{0x324, 0x00000001, 0x00000000}, {0x328, 0xffff0003, 0x00ff0003},
	{0x330, 0x07ff07ff, 0x06800040}, {0x350, 0x800f3fff, 0x800b08ff},
	{0x354, 0x07ff07ff, 0x076000a0}, {0x360, 0xffffffc0, 0x00180000},
	{0x370, 0x800f3fff, 0x800604ff}, {0x374, 0x07ff07ff, 0x06c000a0},
}

// Config is what the device tree says about the engine's surroundings.
type Config struct {
	Power    []pmgr.Domain // parents first
	DART     uint64
	Stream   int
	Tunables []dart.Tunable // the DART's
}

// ConfigFromFDT reads the engine's node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	s := dart.Streams(n)
	tun, ok := dart.T8110FromFDT(n)
	if len(s) == 0 || !ok {
		return c, fmt.Errorf("prores: no %s in front of the engine", dart.T8110Compatible)
	}
	c.DART, c.Stream, c.Tunables = s[0].Base, s[0].Stream, tun
	var err error
	c.Power, err = pmgr.FromFDT(n)
	return c, err
}

// Codec is the engine's service.
type Codec struct {
	r     mmio.Regs
	dart  *dart.T8110
	alloc *dma.Allocator
	line  *irq.Line
	jobs  chan *job
	ring  *dma.Buffer
	stats *dma.Buffer
	id    uint32

	// owned by Run's goroutine
	head   uint32
	nextID uint16

	encodes, decodes, interrupts, polled atomic.Uint64
	broken                               atomic.Pointer[string]
}

// job is one descriptor for Run's goroutine.
type job struct {
	build func(id uint16) ([]byte, error)
	dec   bool
	done  chan error // buffered
}

// errStuck marks a job the engine may still be working on: its buffers must
// not be freed.
var errStuck = errors.New("the engine never finished the job")

// Driver returns the driver; regs maps a register window.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if err, ok := d.Config.(error); ok {
			return err
		}
		cfg, ok := d.Config.(Config)
		if !ok || len(d.Reg) == 0 || d.DMA == nil {
			return errors.New("prores: no configuration, registers or DMA memory")
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("prores: power domain %s: %w", p.Name, err)
			}
		}
		base, size := d.DMA.Region()
		tables, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), iovaBase)
		if err != nil {
			return err
		}
		c := &Codec{r: regs(d.Reg[0].Base), jobs: make(chan *job), alloc: d.DMA.Translated(iovaBase),
			dart: &dart.T8110{Regs: regs(cfg.DART), Tunables: cfg.Tunables}}
		if err := c.dart.Attach(cfg.Stream, tables); err != nil {
			tables.Free()
			return err
		}
		// After a stuck job the engine may still use memory: keep it all.
		defer func() {
			c.r.Write32(IRQ_ENABLE, 0)
			c.r.Write32(MODE, 0)
			if c.line != nil {
				c.line.Release()
			}
			if c.broken.Load() != nil {
				return
			}
			c.dart.Detach(cfg.Stream)
			tables.Free()
			for _, b := range []*dma.Buffer{c.ring, c.stats} {
				if b != nil {
					b.Free()
				}
			}
		}()
		if c.ring, err = c.alloc.Alloc(ringBytes, dart.PageSize); err != nil {
			return err
		}
		if c.stats, err = c.alloc.Alloc(statsBytes, dart.PageSize); err != nil {
			return err
		}
		if d.Bridge != nil && d.IRQ0() >= 0 {
			if c.line, err = d.Bridge.Request(d.IRQ0(), d.Name); err != nil {
				return err
			}
		}
		if err := c.start(); err != nil {
			return err
		}
		d.Ready(c)
		return c.run(ctx)
	}}
}

// start programs the engine. The ring goes in before MODE runs it, or it
// would fetch jobs from address 0.
func (c *Codec) start() error {
	r := c.r
	c.id = r.Read32(ID)
	r.Write32(MODE, 0)
	r.Write32(IRQ_ENABLE, 0)
	for _, t := range tunables {
		o := uint64(t[0])
		r.Write32(o, r.Read32(o)&^t[1]|t[2])
	}
	r.Write32(RING_HEAD, 0)
	r.Write32(RING_TAIL, 0)
	r.Write32(RING_SIZE, ringBytes)
	r.Write32(RING_LO, uint32(c.ring.Bus))
	r.Write32(RING_HI, uint32(c.ring.Bus>>32))
	for _, s := range []uint64{STATS0, STATS1} {
		r.Write32(s, uint32(c.stats.Bus)&^0x3f)
		r.Write32(s+4, uint32(c.stats.Bus>>32)&0x3ff)
		if n := r.Read32(s + 8); n > statsBytes {
			return fmt.Errorf("prores: the engine wants %#x bytes for statistics, it has %#x", n, statsBytes)
		}
	}
	r.Write32(MODE, MODE_RUN)
	for b := range lumaMatrices {
		for i := 0; i < 32; i++ {
			o := uint64(0x80*b + 4*i)
			r.Write32(QUANT_LUMA+o, matrixWord(lumaMatrices[b], i))
			r.Write32(QUANT_CHROM+o, matrixWord(chromaMatrices[b], i))
		}
	}
	for i := 0; i < 112; i++ {
		r.Write32(DC_SCALE+4*uint64(i), dcScaleWord(i))
	}
	r.Write32(IRQ_STATUS, r.Read32(IRQ_STATUS))
	r.Write32(IRQ_ENABLE, IRQ_DONE|IRQ_ERROR)
	c.nextID = 1
	return nil
}

// run owns the engine: one job at a time.
func (c *Codec) run(ctx context.Context) error {
	var fired <-chan struct{}
	if c.line != nil {
		fired = c.line.C
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-fired: // nothing is running: a leftover
			c.r.Write32(IRQ_STATUS, c.r.Read32(IRQ_STATUS))
			c.line.Done()
		case j := <-c.jobs:
			err := c.do(j, fired)
			j.done <- err
			if errors.Is(err, errStuck) {
				return err
			}
		}
	}
}

// do hands j to the engine and waits for it. It doesn't watch a context:
// the engine can't be stopped, and a job takes milliseconds, jobTimeout at
// most.
func (c *Codec) do(j *job, fired <-chan struct{}) error {
	id := c.nextID
	d, err := j.build(id)
	if err != nil {
		return err
	}
	if j.dec {
		if c.nextID++; c.nextID == 0 {
			c.nextID = 1
		}
	}
	c.r.Write32(IRQ_STATUS, IRQ_DONE|IRQ_ERROR)
	at := int(c.head & (ringLap - 1))
	copy(c.ring.Bytes, d[copy(c.ring.Bytes[at:], d):])
	c.head = advance(c.head, len(d))
	c.r.Write32(RING_HEAD, c.head)

	finished := func() (bool, error) {
		st := c.r.Read32(IRQ_STATUS)
		if st&(IRQ_DONE|IRQ_ERROR) == 0 {
			return false, nil
		}
		if st&IRQ_ERROR != 0 {
			err := fmt.Errorf("prores: the engine refused the job: %s", c.state())
			c.r.Write32(IRQ_STATUS, st)
			return true, err
		}
		c.r.Write32(IRQ_STATUS, st)
		if c.r.Read32(RING_TAIL)&(2*ringLap-1) != c.head {
			return false, nil
		}
		return !j.dec || uint16(c.r.Read32(ST1)>>16) == id, nil
	}
	end := time.NewTimer(jobTimeout)
	defer end.Stop()
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	for {
		select {
		case <-fired:
			ok, err := finished()
			c.line.Done()
			c.interrupts.Add(1)
			if ok {
				return c.count(j, err)
			}
		case <-poll.C:
			if ok, err := finished(); ok {
				c.polled.Add(1)
				return c.count(j, err)
			}
		case <-end.C:
			s := c.state()
			c.broken.Store(&s)
			return fmt.Errorf("prores: %w: %s", errStuck, s)
		}
	}
}

func (c *Codec) count(j *job, err error) error {
	if err == nil {
		if j.dec {
			c.decodes.Add(1)
		} else {
			c.encodes.Add(1)
		}
	}
	return err
}

// state is the engine's registers, for an error.
func (c *Codec) state() string {
	s := fmt.Sprintf("irq %#x head %#x (wrote %#x) tail %#x st %#x/%#x/%#x detail", c.r.Read32(IRQ_STATUS),
		c.r.Read32(RING_HEAD), c.head, c.r.Read32(RING_TAIL), c.r.Read32(ST0), c.r.Read32(ST1), c.r.Read32(ST2))
	for o := uint64(DETAIL); o <= 0x54; o += 4 {
		s += fmt.Sprintf(" %#x", c.r.Read32(o))
	}
	if f := c.dart.Fault(); f != "" {
		s += "; DART " + f
	}
	return s
}

// submit runs one job. The buffers it uses may be freed unless it returns
// errStuck; it returns only when the engine is through with them.
func (c *Codec) submit(ctx context.Context, j *job) error {
	if s := c.broken.Load(); s != nil {
		return fmt.Errorf("prores: the engine is stuck: %s", *s)
	}
	j.done = make(chan error, 1)
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case c.jobs <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New("prores: the engine's driver isn't running")
	}
	return <-j.done // within jobTimeout
}

// buffers allocates DMA memory; free gives it back unless err is errStuck.
func (c *Codec) buffers(sizes ...int) (b []*dma.Buffer, free func(err error), err error) {
	free = func(err error) {
		if errors.Is(err, errStuck) {
			return
		}
		for _, x := range b {
			x.Free()
		}
	}
	for _, n := range sizes {
		x, err := c.alloc.Alloc(n, dart.PageSize)
		if err != nil {
			free(nil)
			return nil, nil, err
		}
		b = append(b, x)
	}
	return b, free, nil
}

// Decode decodes one progressive ProRes frame to 10-bit samples.
func (c *Codec) Decode(ctx context.Context, frame []byte) (_ *prores.Image, err error) {
	h, err := checkFrame(frame)
	if err != nil {
		return nil, err
	}
	p, err := newPicture(h.Width, h.Height, h.Is444)
	if err != nil {
		return nil, err
	}
	b, free, err := c.buffers(h.Size, p.bytes())
	if err != nil {
		return nil, err
	}
	defer func() { free(err) }()
	copy(b[0].Bytes, frame[:h.Size])
	p.place(b[1].Bus)
	if err = c.submit(ctx, &job{dec: true, build: func(id uint16) ([]byte, error) {
		return decodeJob(&p, b[0].Bus, id), nil
	}}); err != nil {
		return nil, err
	}
	im := p.load(b[1].Bytes)
	im.Header = h
	return im, nil
}

// Encode encodes im with profile prof.
func (c *Codec) Encode(ctx context.Context, im *prores.Image, prof Profile) (_ []byte, err error) {
	p, err := newPicture(im.Width, im.Height, im.Is444)
	if err != nil {
		return nil, err
	}
	room := (im.Width+15)&^15*((im.Height+15)&^15)*3 + 64<<10
	if im.Is444 {
		room = room / 3 * 4
	}
	b, free, err := c.buffers(p.bytes(), room)
	if err != nil {
		return nil, err
	}
	defer func() { free(err) }()
	p.store(b[0].Bytes, im)
	p.place(b[0].Bus)
	if err = c.encode(ctx, &p, prof, b[1]); err != nil {
		return nil, err
	}
	return append([]byte(nil), b[1].Bytes[:be.Uint32(b[1].Bytes)]...), nil
}

// encode encodes p into out and checks that a frame came out.
func (c *Codec) encode(ctx context.Context, p *picture, prof Profile, out *dma.Buffer) error {
	clear(out.Bytes[:8]) // so a frame that was never written is noticed
	if err := c.submit(ctx, &job{build: func(uint16) ([]byte, error) {
		return encodeJob(p, prof, out.Bus, len(out.Bytes))
	}}); err != nil {
		return err
	}
	if n := be.Uint32(out.Bytes); string(out.Bytes[4:8]) != "icpf" || n < 8+0x94 || int(n) > len(out.Bytes) {
		return fmt.Errorf("prores: the engine wrote no frame (% x)", out.Bytes[:8])
	}
	return nil
}

// Devices is for lsdev.
func (c *Codec) Devices() []string {
	s := fmt.Sprintf("ProRes codec, id %#x: %d encoded, %d decoded, %d interrupts, %d found by polling",
		c.id, c.encodes.Load(), c.decodes.Load(), c.interrupts.Load(), c.polled.Load())
	if b := c.broken.Load(); b != nil {
		s += "; stuck: " + *b
	}
	return []string{s}
}
