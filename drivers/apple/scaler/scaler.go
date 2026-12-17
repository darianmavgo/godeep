// Package scaler drives the M1 Pro's image scaler and colour converter
// ("apple,t6000-scaler", Apple's MSR), after the Linux driver in
// omacom/linux-aurora. It has no firmware: a job is a list of register
// writes, and an interrupt ends it. It converts between BGRA, NV12 and P010
// at the same size; how its scaling filters are set isn't known yet.
package scaler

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
)

// Compatible is the engine's device tree name.
const Compatible = "apple,t6000-scaler"

const (
	iovaBase   = 0x1000_0000
	jobTimeout = 500 * time.Millisecond
	idleWait   = 10 * time.Millisecond
	pollEvery  = 4 * time.Millisecond // in case an interrupt gets lost
)

// Config is what the device tree says about the engine's surroundings.
type Config struct {
	Power    []pmgr.Domain // parents first
	DART     uint64
	Streams  []int
	Tunables []dart.Tunable // the DART's
}

// ConfigFromFDT reads the engine's node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	s := dart.Streams(n)
	tun, ok := dart.T8110FromFDT(n)
	if len(s) == 0 || !ok {
		return c, fmt.Errorf("scaler: no %s in front of the engine", dart.T8110Compatible)
	}
	c.DART, c.Tunables = s[0].Base, tun
	for _, x := range s {
		if x.Base != c.DART {
			return c, errors.New("scaler: behind more than one DART")
		}
		c.Streams = append(c.Streams, x.Stream)
	}
	var err error
	if c.Power, err = pmgr.FromFDT(n); err == nil && len(c.Power) == 0 {
		err = errors.New("scaler: no power domain")
	}
	return c, err
}

// Scaler is the engine's service.
type Scaler struct {
	r     mmio.Regs
	dart  *dart.T8110
	alloc *dma.Allocator
	line  *irq.Line
	jobs  chan *job
	id    uint32
	next  uint32 // owned by run: the last job's number

	converted, interrupts, polled atomic.Uint64
	broken                        atomic.Pointer[string]
}

// job is one conversion for Run's goroutine.
type job struct {
	src, dst *surface
	m        *csc
	done     chan error // buffered
}

// errStuck marks an engine that couldn't be reset: it may still use its
// buffers, which must not be freed.
var errStuck = errors.New("the engine can't be stopped")

// Driver returns the driver; regs maps a register window.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if err, ok := d.Config.(error); ok {
			return err
		}
		cfg, ok := d.Config.(Config)
		if !ok || len(d.Reg) == 0 || d.DMA == nil {
			return errors.New("scaler: no configuration, registers or DMA memory")
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("scaler: power domain %s: %w", p.Name, err)
			}
		}
		s := &Scaler{r: regs(d.Reg[0].Base), jobs: make(chan *job), alloc: d.DMA.Translated(iovaBase),
			dart: &dart.T8110{Regs: regs(cfg.DART), Tunables: cfg.Tunables}}
		s.id = s.r.Read32(HW_VERSION)
		s.r.Write32(IRQ_ENABLE, 0)
		base, size := d.DMA.Region()
		tables, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), iovaBase)
		if err != nil {
			return err
		}
		if err := s.dart.Attach(cfg.Streams[0], tables); err != nil {
			tables.Free()
			return err
		}
		defer func() {
			if s.line != nil {
				s.line.Release()
			}
			if s.broken.Load() != nil { // it may still use memory: keep it all
				return
			}
			s.r.Write32(IRQ_ENABLE, 0)
			for _, x := range cfg.Streams {
				s.dart.Detach(x)
			}
			tables.Free()
		}()
		for _, x := range cfg.Streams[1:] {
			if err := s.dart.Share(x, tables); err != nil {
				return err
			}
		}
		if d.Bridge != nil && d.IRQ0() >= 0 {
			if s.line, err = d.Bridge.Request(d.IRQ0(), d.Name); err != nil {
				return err
			}
		}
		if err := s.reset(); err != nil {
			return err
		}
		d.Ready(s)
		return s.run(ctx)
	}}
}

// reset readies the engine after power-up or a failed job. No register may
// be read while the reset is held.
func (s *Scaler) reset() error {
	if err := s.idle(); err != nil {
		return err
	}
	s.r.Write32(RESET, 1)
	s.r.Write32(RESET, 0)
	if err := s.idle(); err != nil {
		return err
	}
	s.r.Write32(IRQ_STATUS, s.r.Read32(IRQ_STATUS))
	s.r.Write32(IRQ_ENABLE, IRQ_DONE|IRQ_ERRORS)
	return nil
}

func (s *Scaler) idle() error {
	for t0 := time.Now(); s.r.Read32(IS_RUNNING)&1 != 0; {
		if time.Since(t0) > idleWait {
			return fmt.Errorf("scaler: the engine doesn't go idle: %s", s.state())
		}
	}
	return nil
}

// run owns the engine: one job at a time.
func (s *Scaler) run(ctx context.Context) error {
	var fired <-chan struct{}
	if s.line != nil {
		fired = s.line.C
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-fired: // nothing is running: a leftover
			s.r.Write32(IRQ_STATUS, s.r.Read32(IRQ_STATUS))
			s.line.Done()
		case j := <-s.jobs:
			err := s.do(j, fired)
			if err == nil {
				s.converted.Add(1)
			} else if rerr := s.reset(); rerr != nil {
				text := rerr.Error()
				s.broken.Store(&text)
				err = fmt.Errorf("%w; %w: %w", err, errStuck, rerr)
			}
			j.done <- err
			if errors.Is(err, errStuck) {
				return err
			}
		}
	}
}

// do runs j. It watches no context: a job takes milliseconds, jobTimeout at
// most.
func (s *Scaler) do(j *job, fired <-chan struct{}) error {
	s.next++
	writes, err := convertJob(j.src, j.dst, j.m, s.next)
	if err != nil {
		return err
	}
	for _, w := range writes {
		s.r.Write32(w.off, w.v)
	}
	finished := func() (bool, error) {
		st := s.r.Read32(IRQ_STATUS)
		if st&(IRQ_DONE|IRQ_ERRORS) == 0 {
			return false, nil
		}
		var err error
		if st&IRQ_ERRORS != 0 {
			err = fmt.Errorf("scaler: the engine refused the job: %s", s.state())
		}
		s.r.Write32(IRQ_STATUS, st)
		return true, err
	}
	end := time.NewTimer(jobTimeout)
	defer end.Stop()
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	for {
		select {
		case <-fired:
			over, err := finished()
			s.line.Done()
			s.interrupts.Add(1)
			if over {
				return err
			}
		case <-poll.C:
			if over, err := finished(); over {
				s.polled.Add(1)
				return err
			}
		case <-end.C:
			return fmt.Errorf("scaler: a job didn't finish in %v: %s", jobTimeout, s.state())
		}
	}
}

// state is the engine's registers, for an error.
func (s *Scaler) state() string {
	t := fmt.Sprintf("running %#x status %#x debug %#x", s.r.Read32(IS_RUNNING), s.r.Read32(IRQ_STATUS), s.r.Read32(DEBUG_STATUS))
	if f := s.dart.Fault(); f != "" {
		t += "; DART " + f
	}
	return t
}

// work is a pair of surfaces of one size and their memory.
type work struct {
	src, dst surface
	in, out  *dma.Buffer
	m        *csc
}

func (s *Scaler) newWork(from, to Format, w, h int, c Color) (*work, error) {
	var k work
	var err error
	if k.src, err = newSurface(from, w, h); err != nil {
		return nil, err
	}
	if k.dst, err = newSurface(to, w, h); err != nil {
		return nil, err
	}
	if k.src.f.yuv != k.dst.f.yuv {
		m, err := newCSC(c, k.src.f.yuv)
		if err != nil {
			return nil, err
		}
		k.m = &m
	}
	if k.in, err = s.alloc.Alloc(k.src.size, dart.PageSize); err != nil {
		return nil, err
	}
	if k.out, err = s.alloc.Alloc(k.dst.size, dart.PageSize); err != nil {
		k.in.Free()
		return nil, err
	}
	k.src.bus, k.dst.bus = k.in.Bus, k.out.Bus
	return &k, nil
}

// free gives the memory back, unless err is errStuck.
func (k *work) free(err error) {
	if !errors.Is(err, errStuck) {
		k.in.Free()
		k.out.Free()
	}
}

func (s *Scaler) submit(ctx context.Context, k *work) error {
	if b := s.broken.Load(); b != nil {
		return fmt.Errorf("scaler: the engine is stuck: %s", *b)
	}
	j := &job{src: &k.src, dst: &k.dst, m: k.m, done: make(chan error, 1)}
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case s.jobs <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New("scaler: the engine's driver isn't running")
	}
	return <-j.done // within jobTimeout
}

// Convert fills dst with src in dst's format. Between YCbCr and RGB the
// YCbCr side's Color counts; RGB is full range.
func (s *Scaler) Convert(ctx context.Context, dst, src *Picture) (err error) {
	if dst.Width != src.Width || dst.Height != src.Height {
		return errors.New("scaler: the sizes must match")
	}
	c := src.Color
	if src.Format == BGRA {
		c = dst.Color
	}
	k, err := s.newWork(src.Format, dst.Format, src.Width, src.Height, c)
	if err != nil {
		return err
	}
	defer func() { k.free(err) }()
	if err := k.src.copyPicture(k.in.Bytes, src, false); err != nil {
		return err
	}
	if err := s.submit(ctx, k); err != nil {
		return err
	}
	return k.dst.copyPicture(k.out.Bytes, dst, true)
}

// Devices is for lsdev.
func (s *Scaler) Devices() []string {
	t := fmt.Sprintf("Scaler, id %#x: %d converted, %d interrupts, %d found by polling",
		s.id, s.converted.Load(), s.interrupts.Load(), s.polled.Load())
	if b := s.broken.Load(); b != nil {
		t += "; stuck: " + *b
	}
	return []string{t}
}
