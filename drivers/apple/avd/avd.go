// Package avd drives the M1 Pro's video decoder ("apple,t6000-avd"), after
// Linux's driver (the Asahi Linux Contributors, Eileen Yoon). A small ARM
// core in the engine runs an open firmware (fw/, MIT) that passes its
// interrupts on; the instructions for each picture go straight into the
// video processor's queue. H.264, H.265 and VP9, progressive 4:2:0, 8 and
// 10 bits. Pictures are in cached memory: the decoder is cache-coherent.
package avd

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
)

// Compatible is the decoder's device tree name.
const Compatible = "apple,t6000-avd"

//go:embed fw/avd-fw-v3-t0.bin
var firmware []byte

// The register windows, in device tree order.
const (
	winCode = iota
	winSRAM
	winMbox
	winCtrl
	windows
)

const (
	// The ARM core's window.
	RUN_CTRL        = 0x08
	MBOX_IRQ_ENABLE = 0x48
	MBOX_IRQ_CLR    = 0x4c
	MBOX1_STATUS    = 0x5c
	MBOX1_RETRIEVE  = 0x64
	FLAG0_SET       = 0x90
	FLAG0_CLR       = 0x98

	RUN             = 1 << 0
	STOP            = 1<<1 | 1<<2 | 1<<3
	MBOX_ENABLE     = 1 << 0
	MBOX1_NOT_EMPTY = 1 << 3

	// What the firmware sends.
	msgDebug  = 0x10000
	msgPPDone = 0x1000
	msgVPDone = 0x100

	// The engine's window: a queue (VP) parses, the pixel processor (PP)
	// draws.
	VERSION      = 0x000
	VP_QUEUE     = 0x00c // + 4 per queue, as the next three
	QUEUE_SIZE   = 0x034
	QUEUE_LEVEL  = 0x05c
	VP_IRQ_MASK  = 0x0fc
	PP_SUBMIT    = 0x030
	PP_IRQ_MASK  = 0x120
	FIFO_ADDR    = 0x150
	FIFO_MASK    = 0x18c
	FIFO_CACHE   = 0x1c8
	FIFO_XFER    = 0x204
	VP_STATUS    = 0x1000 // + 0x100 per queue, 8 words
	vpIRQs       = 1<<0 | 1<<1 | 1<<2
	ppIRQs       = 1<<0 | 1<<2
	hevcQueue    = 0 // the first of four
	h264Queue    = 4
	vp9Queue     = 8 // the only one
	fifoSlotMask = 15

	iovaBase   = 0x1000_0000   // the queue between VP and PP, then what else isn't a picture
	cachedBase = 0x1_0000_0000 // picture buffers: this and the 4 GB after it
	fifoBytes  = 12 << 20
	bootWait   = 50 * time.Millisecond
	jobTimeout = 500 * time.Millisecond
)

// Config is what the device tree says about the decoder's surroundings.
type Config struct {
	Power    []pmgr.Domain // parents first; the last is the decoder's own
	DART     uint64
	Stream   int
	Tunables []dart.Tunable // the DART's
}

// ConfigFromFDT reads the decoder's node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	s := dart.Streams(n)
	tun, ok := dart.T8110FromFDT(n)
	if len(s) == 0 || !ok {
		return c, fmt.Errorf("avd: no %s in front of the decoder", dart.T8110Compatible)
	}
	c.DART, c.Stream, c.Tunables = s[0].Base, s[0].Stream, tun
	var err error
	if c.Power, err = pmgr.FromFDT(n); err == nil && len(c.Power) == 0 {
		err = errors.New("avd: no power domain")
	}
	return c, err
}

// Codec is the decoder's service.
type Codec struct {
	mbox, ctrl, code, power mmio.Regs

	stream int
	mapMu  sync.Mutex // the DART and its tables
	dart   *dart.T8110
	tables *dart.Tables
	places space         // where the picture buffers are, for the decoder
	low    space         // and the others
	kept   []*dma.Buffer // mapped when the decoder got stuck
	alloc  *dma.Allocator
	line   *irq.Line
	fifo   *dma.Buffer
	jobs   chan *job
	logf   func(string, ...any)

	version                     uint32
	pictures, interrupts, reset atomic.Uint64
	strays                      atomic.Uint64 // messages while nothing ran
	spills                      atomic.Uint64 // buffers it has written past the end of
	busy                        atomic.Int64  // ns
	broken                      atomic.Pointer[string]
}

// job is one picture for Run's goroutine: the header's segment, then one
// per slice or tile.
type job struct {
	queue    uint64
	draws    int // what the pixel processor is told to do: 1, or the tiles
	segments [][]uint32
	done     chan error // buffered
}

// errStuck marks a decoder that couldn't be reset: it may still use its
// memory, which must not be freed.
var errStuck = errors.New("the decoder can't be stopped")

// Driver returns the driver; regs maps a register window.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if err, ok := d.Config.(error); ok {
			return err
		}
		cfg, ok := d.Config.(Config)
		if !ok || len(d.Reg) < windows || len(d.IRQ) < 2 || d.Bridge == nil || d.DMA == nil {
			return errors.New("avd: no configuration, registers, interrupt or DMA memory")
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("avd: power domain %s: %w", p.Name, err)
			}
		}
		// The decoder sees its own buffers only: the memory they are from is
		// every driver's.
		fifo, err := d.DMA.Alloc(fifoBytes+spill, dart.PageSize)
		if err != nil {
			return err
		}
		mark(fifo.Bytes[fifoBytes:])
		fifo.Bus = iovaBase
		tables, err := dart.Build(d.DMA, fifo.Phys, fifo.Size(), fifo.Bus)
		if err != nil {
			fifo.Free()
			return err
		}
		c := &Codec{places: space{from: cachedBase, to: cachedBase + 4<<30}, low: space{from: iovaBase + uint64(fifo.Size()) + guard, to: cachedBase},
			fifo: fifo, mbox: regs(d.Reg[winMbox].Base), ctrl: regs(d.Reg[winCtrl].Base), code: regs(d.Reg[winCode].Base),
			power: regs(cfg.Power[len(cfg.Power)-1].Addr), stream: cfg.Stream, tables: tables, logf: d.Logf,
			alloc: d.DMA, jobs: make(chan *job),
			dart: &dart.T8110{Regs: regs(cfg.DART), Tunables: cfg.Tunables}}
		if err := c.dart.Attach(cfg.Stream, tables); err != nil {
			tables.Free()
			fifo.Free()
			return err
		}
		defer func() {
			if c.line != nil {
				c.line.Release()
			}
			if c.broken.Load() != nil {
				return
			}
			c.mbox.Write32(MBOX_IRQ_ENABLE, 0)
			c.mbox.Write32(RUN_CTRL, STOP)
			c.mbox.Write32(FLAG0_CLR, 1)
			c.dart.Detach(cfg.Stream)
			tables.Free()
			c.checkSpill("its queue", fifo.Bytes[fifoBytes:])
			fifo.Free()
		}()
		if err := c.boot(ctx); err != nil {
			return err
		}
		if c.line, err = d.Bridge.Request(d.IRQ[1], d.Name); err != nil {
			return err
		}
		c.version = c.ctrl.Read32(VERSION)
		d.Ready(c)
		return c.run(ctx)
	}}
}

// boot loads the firmware and waits until it runs.
func (c *Codec) boot(ctx context.Context) error {
	for i := 0; i+4 <= len(firmware); i += 4 {
		c.code.Write32(uint64(i), binary.LittleEndian.Uint32(firmware[i:]))
	}
	c.mbox.Write32(MBOX1_STATUS, MBOX_ENABLE)
	c.mbox.Write32(MBOX_IRQ_ENABLE, MBOX1_NOT_EMPTY)
	c.mbox.Write32(RUN_CTRL, RUN)
	for t0 := time.Now(); c.mbox.Read32(FLAG0_SET) != 1; time.Sleep(50 * time.Microsecond) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Since(t0) > bootWait {
			return fmt.Errorf("avd: the firmware didn't start in %v (flag %#x, run %#x)", bootWait, c.mbox.Read32(FLAG0_SET), c.mbox.Read32(RUN_CTRL))
		}
	}
	return nil
}

// run owns the decoder: one picture at a time.
func (c *Codec) run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.line.C: // nothing is running: a leftover
			c.message()
			c.strays.Add(1)
			c.line.Done()
		case j := <-c.jobs:
			t0 := time.Now()
			err := c.do(j)
			c.busy.Add(int64(time.Since(t0)))
			if err != nil {
				err = c.recover(ctx, err)
			} else {
				c.pictures.Add(1)
			}
			j.done <- err
			if errors.Is(err, errStuck) {
				return err
			}
		}
	}
}

func (c *Codec) message() uint32 {
	m := c.mbox.Read32(MBOX1_RETRIEVE)
	c.mbox.Write32(MBOX_IRQ_CLR, MBOX1_NOT_EMPTY)
	c.interrupts.Add(1)
	return m
}

// do decodes one picture. It watches no context: a picture takes
// milliseconds, jobTimeout at most.
func (c *Codec) do(j *job) error {
	q := 4 * j.queue
	r := c.ctrl
	r.Write32(FIFO_ADDR, uint32(c.fifo.Bus>>8))
	r.Write32(FIFO_MASK, 0)
	r.Write32(FIFO_CACHE, 0)
	r.Write32(FIFO_XFER, 0)
	r.Write32(VP_IRQ_MASK+q, r.Read32(VP_IRQ_MASK+q)|vpIRQs)
	r.Write32(PP_IRQ_MASK, r.Read32(PP_IRQ_MASK)|ppIRQs)

	end := time.NewTimer(jobTimeout)
	defer end.Stop()
	t0 := time.Now()
	r.Write32(VP_QUEUE+q, opExec|execStart)
	for i, seg := range j.segments {
		for _, w := range seg {
			r.Write32(VP_QUEUE+q, w)
		}
		if i == 0 {
			continue
		}
		for size := r.Read32(QUEUE_SIZE + q); r.Read32(QUEUE_LEVEL+q) >= max(size/2, 1); time.Sleep(50 * time.Microsecond) {
			if time.Since(t0) > jobTimeout {
				return fmt.Errorf("avd: the queue stays full at slice %d: %s", i, c.state(j.queue))
			}
		}
		w := uint32(opExec)
		if i == len(j.segments)-1 {
			w |= execEnd
		}
		r.Write32(VP_QUEUE+q, w)
	}
	seen := ""
	for {
		select {
		case <-c.line.C:
			m := c.message()
			c.line.Done()
			switch {
			case m&msgDebug != 0:
				seen += fmt.Sprintf(" unexpected interrupt %d", m&^msgDebug)
			case m&msgPPDone != 0:
				return nil
			case m&msgVPDone != 0:
				r.Write32(PP_SUBMIT, opExec|execStart|fifoSlotMask)
				for i := 1; i < j.draws; i++ {
					r.Write32(PP_SUBMIT, opExec|fifoSlotMask)
				}
				seen += " parsed"
			default:
				seen += fmt.Sprintf(" error %#x", m)
			}
		case <-end.C:
			return fmt.Errorf("avd: a picture didn't finish in %v:%s; %s", jobTimeout, seen, c.state(j.queue))
		}
	}
}

// state is the engine's registers, for an error.
func (c *Codec) state(queue uint64) string {
	s := fmt.Sprintf("queue %d of %d, status", c.ctrl.Read32(QUEUE_LEVEL+4*queue), c.ctrl.Read32(QUEUE_SIZE+4*queue))
	for i := uint64(0); i < 8; i++ {
		s += fmt.Sprintf(" %#x", c.ctrl.Read32(VP_STATUS+queue<<8+4*i))
	}
	if f := c.dart.Fault(); f != "" {
		s += "; DART " + f
	}
	return s
}

// restart resets the decoder and starts its firmware again.
func (c *Codec) restart(ctx context.Context) error {
	c.mapMu.Lock() // the DART is in the same domain: nobody may use it meanwhile
	defer c.mapMu.Unlock()
	c.mbox.Write32(MBOX_IRQ_ENABLE, 0)
	if err := pmgr.Reset(ctx, c.power); err != nil {
		return err
	}
	if err := c.dart.Attach(c.stream, c.tables); err != nil {
		return err
	}
	return c.boot(ctx)
}

// recover resets the decoder after a failed picture. It returns cause, as
// errStuck if the reset failed.
func (c *Codec) recover(ctx context.Context, cause error) error {
	c.reset.Add(1)
	err := c.restart(ctx)
	if err == nil {
		return cause
	}
	s := fmt.Sprintf("%v; reset: %v", cause, err)
	c.broken.Store(&s)
	return fmt.Errorf("avd: %w: %s", errStuck, s)
}

// submit decodes one picture. Its buffers may be freed afterwards unless it
// returns errStuck.
func (c *Codec) submit(ctx context.Context, j *job) error {
	if s := c.broken.Load(); s != nil {
		return fmt.Errorf("avd: %w: %s", errStuck, *s)
	}
	j.done = make(chan error, 1)
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case c.jobs <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New("avd: the decoder's driver isn't running")
	}
	return <-j.done
}

// cached allocates a picture buffer.
func (c *Codec) cached(size int) (*dma.Buffer, error) {
	b := dma.Cached(size, dart.PageSize)
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	at, ok := c.places.take(uint64(b.Size()))
	if !ok {
		return nil, errors.New("avd: no addresses left for a picture")
	}
	b.Bus = at
	err := c.tables.Map(b.Phys, b.Size(), at)
	if err == nil {
		err = c.dart.Invalidate(c.stream)
	}
	if err != nil {
		// The address stays taken: what is mapped there isn't known.
		c.kept = append(c.kept, b)
		return nil, err
	}
	return b, nil
}

// release unmaps picture buffers; the garbage collector frees them.
func (c *Codec) release(bufs []*dma.Buffer) {
	if len(bufs) == 0 {
		return
	}
	c.mapMu.Lock()
	defer c.mapMu.Unlock()
	if c.broken.Load() != nil {
		c.kept = append(c.kept, bufs...) // the decoder may still write
		return
	}
	for _, b := range bufs {
		c.tables.Unmap(b.Size(), b.Bus)
	}
	if err := c.dart.Invalidate(c.stream); err != nil {
		c.kept = append(c.kept, bufs...)
		return
	}
	for _, b := range bufs {
		c.places.give(b.Bus)
	}
}

// Devices is for lsdev.
func (c *Codec) Devices() []string {
	s := fmt.Sprintf("video decoder, version %#x: H.264, H.265 and VP9, %d pictures, %d interrupts (%d stray), %d resets, %d buffers too small",
		c.version, c.pictures.Load(), c.interrupts.Load(), c.strays.Load(), c.reset.Load(), c.spills.Load())
	if n := spilt(c.fifo.Bytes[fifoBytes:]); n > 0 {
		s += fmt.Sprintf("; its queue is too small by %d bytes or more", n)
	}
	if b := c.broken.Load(); b != nil {
		s += "; stuck: " + *b
	}
	return []string{s}
}
