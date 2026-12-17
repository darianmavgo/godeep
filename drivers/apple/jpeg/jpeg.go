// Package jpeg drives the M1 Pro's two JPEG encoders ("apple,t6000-jpeg"),
// after the Linux driver in omacom/linux-aurora and m1n1's register map
// (MIT). They have no firmware: a job is a list of register writes, and an
// interrupt ends it. They take full-range 8-bit 4:2:0 and 4:2:2 and write
// whole baseline JPEG files. Nobody has worked out the decoding half.
package jpeg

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
const Compatible = "apple,t6000-jpeg"

const (
	hwrevMask = 0xffff0fff
	hwrev     = 0x0d0013

	iovaBase   = 0x1000_0000
	jobTimeout = 2 * time.Second
	resetWait  = 10 * time.Millisecond
	pollEvery  = 4 * time.Millisecond // in case an interrupt gets lost
)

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
	tun, ok := dart.T6000FromFDT(n)
	if len(s) == 0 || !ok {
		return c, fmt.Errorf("jpeg: no %s in front of the engine", dart.T6000Compatible)
	}
	c.DART, c.Stream, c.Tunables = s[0].Base, s[0].Stream, tun
	var err error
	if c.Power, err = pmgr.FromFDT(n); err == nil && len(c.Power) == 0 {
		err = errors.New("jpeg: no power domain")
	}
	return c, err
}

// Encoder is one engine's service.
type Encoder struct {
	r     mmio.Regs
	dart  mmio.Regs
	alloc *dma.Allocator
	line  *irq.Line
	jobs  chan *job
	id    uint32

	seen  []sample // owned by run: this job's
	began time.Time

	encodes, interrupts, polled atomic.Uint64
	broken                      atomic.Pointer[string]
}

// job is one encode for Run's goroutine.
type job struct {
	writes []write
	room   int
	size   int        // out
	done   chan error // buffered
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
			return errors.New("jpeg: no configuration, registers or DMA memory")
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("jpeg: power domain %s: %w", p.Name, err)
			}
		}
		e := &Encoder{r: regs(d.Reg[0].Base), jobs: make(chan *job), alloc: d.DMA.Translated(iovaBase),
			dart: regs(cfg.DART)}
		e.r.Write32(MODE, MODE_IDENTIFY) // opens the id register
		if e.id = e.r.Read32(HWREV); e.id&hwrevMask != hwrev {
			return fmt.Errorf("jpeg: unknown engine, id %#x", e.id)
		}
		base, size := d.DMA.Region()
		tables, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), iovaBase)
		if err != nil {
			return err
		}
		if !dart.Locked(e.dart) {
			dart.Tune(e.dart, cfg.Tunables)
		}
		if err := dart.Attach(e.dart, cfg.Stream, tables); err != nil {
			tables.Free()
			return err
		}
		defer func() {
			if e.line != nil {
				e.line.Release()
			}
			if e.broken.Load() != nil { // it may still use memory: keep it all
				return
			}
			e.r.Write32(MAIN_RUN, 0)
			e.r.Write32(IRQ_MASK, 0)
			dart.Detach(e.dart, cfg.Stream)
			tables.Free()
		}()
		if err := e.reset(); err != nil {
			return err
		}
		e.r.Write32(IRQ_MASK, 0) // the reset turned them on
		if d.Bridge != nil && d.IRQ0() >= 0 {
			if e.line, err = d.Bridge.Request(d.IRQ0(), d.Name); err != nil {
				return err
			}
		}
		d.Ready(e)
		return e.run(ctx)
	}}
}

// reset stops whatever the engine does. The registers outside the control
// block may be touched only once MODE has opened them.
func (e *Encoder) reset() error {
	r := e.r
	r.Write32(MODE, MODE_RESET)
	r.Write32(MODE, MODE_SETUP)
	r.Write32(MAIN_RUN, 0)
	for _, w := range reset(0) {
		r.Write32(w.off, w.v)
	}
	r.Write32(MODE, MODE_OPEN)
	if err := e.wait(COMMAND, 0); err != nil {
		return err
	}
	r.Write32(RST_INTERVAL, 1)
	if err := e.wait(RST_INTERVAL, 1); err != nil {
		return err
	}
	r.Write32(RST_INTERVAL, 0)
	r.Write32(MODE, MODE_IDLE)
	return nil
}

func (e *Encoder) wait(off uint64, want uint32) error {
	for t0 := time.Now(); ; {
		v := e.r.Read32(off)
		if v == want {
			return nil
		}
		if time.Since(t0) > resetWait {
			return fmt.Errorf("jpeg: reset: register %#x stays %#x", off, v)
		}
	}
}

// run owns the engine: one job at a time.
func (e *Encoder) run(ctx context.Context) error {
	var fired <-chan struct{}
	if e.line != nil {
		fired = e.line.C
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-fired: // nothing is running: a leftover
			e.r.Write32(INT_STATUS, 0)
			e.r.Write32(IRQ_MASK, 0)
			e.line.Done()
		case j := <-e.jobs:
			err := e.do(j, fired)
			if err == nil {
				e.encodes.Add(1)
			} else if rerr := e.reset(); rerr != nil {
				s := rerr.Error()
				e.broken.Store(&s)
				err = fmt.Errorf("%w; %w: %w", err, errStuck, rerr)
			} else {
				e.r.Write32(IRQ_MASK, 0)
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
func (e *Encoder) do(j *job, fired <-chan struct{}) error {
	if err := e.reset(); err != nil {
		return err
	}
	e.seen, e.began = e.seen[:0], time.Now()
	for _, w := range j.writes {
		e.r.Write32(w.off, w.v)
	}
	end := time.NewTimer(jobTimeout)
	defer end.Stop()
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	for {
		select {
		case <-fired:
			over, err := e.finish(j)
			e.line.Done()
			e.interrupts.Add(1)
			if over {
				return err
			}
		case <-poll.C:
			if over, err := e.finish(j); over {
				e.polled.Add(1)
				return err
			}
		case <-end.C:
			return fmt.Errorf("jpeg: a job didn't finish in %v: %s", jobTimeout, e.state()+e.history())
		}
	}
}

// sample is what the engine said during a job.
type sample struct {
	at                       time.Duration
	status, is, debug, bytes uint32
}

const maxSamples = 24

// history is what the engine said during the job, for an error.
func (e *Encoder) history() string {
	t := ""
	for _, s := range e.seen {
		t += fmt.Sprintf("\n  %v: status %#x int %#x debug %#x, %d bytes", s.at, s.status, s.is, s.debug, s.bytes)
	}
	return t
}

// finish looks whether the job is over, and if so quiets the engine in the
// order Apple's driver does.
func (e *Encoder) finish(j *job) (bool, error) {
	r := e.r
	r.Read32(CODEC_MODE)
	st, is := r.Read32(STATUS), r.Read32(INT_STATUS)
	debug := r.Read32(DEBUG_STATUS)
	if n := len(e.seen); n < maxSamples && (n == 0 || e.seen[n-1].status != st || e.seen[n-1].is != is || e.seen[n-1].debug != debug) {
		e.seen = append(e.seen, sample{time.Since(e.began), st, is, debug, r.Read32(COMPRESSED)})
	}
	if is&INT_DONE == 0 { // bits of STATUS_ERRORS alone don't say that it has stopped
		return false, nil
	}
	var err error
	if st&STATUS_ERRORS != 0 || st&STATUS_DONE == 0 {
		err = fmt.Errorf("jpeg: the engine refused the job: %s", e.state()+e.history())
	}
	r.Write32(INT_STATUS, 0)
	r.Write32(MAIN_RUN, 0)
	r.Write32(PREFETCH_READ, 0)
	r.Write32(PREFETCH_WRITE, 0)
	r.Write32(IRQ_MASK, 0)
	r.Read32(CORRUPTION)
	j.size = int(r.Read32(COMPRESSED))
	if err == nil && (j.size < 4 || j.size > j.room) {
		err = fmt.Errorf("jpeg: the engine says it wrote %d of %d bytes", j.size, j.room)
	}
	return true, err
}

// state is the engine's registers, for an error.
func (e *Encoder) state() string {
	s := fmt.Sprintf("status %#x int %#x debug %#x, %d bytes", e.r.Read32(STATUS), e.r.Read32(INT_STATUS),
		e.r.Read32(DEBUG_STATUS), e.r.Read32(COMPRESSED))
	if f := dart.Fault(e.dart); f != "" {
		s += "; DART " + f
	}
	return s
}

// Encode compresses p at quality 1 to 100 into a JPEG file.
func (e *Encoder) Encode(ctx context.Context, p *Picture, quality int) (_ []byte, err error) {
	l, err := p.layout()
	if err != nil {
		return nil, err
	}
	in, err := e.alloc.Alloc(l.size, dart.PageSize)
	if err != nil {
		return nil, err
	}
	out, err := e.alloc.Alloc(l.w*l.h*3+headerRoom, dart.PageSize)
	if err != nil {
		in.Free()
		return nil, err
	}
	defer func() {
		if !errors.Is(err, errStuck) {
			in.Free()
			out.Free()
		}
	}()
	l.store(in.Bytes, p)
	n, err := e.encode(ctx, &l, in, out, quality)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), out.Bytes[:n]...), nil
}

// encode runs one job on buffers that hold the picture already.
func (e *Encoder) encode(ctx context.Context, l *layout, in, out *dma.Buffer, quality int) (int, error) {
	if s := e.broken.Load(); s != nil {
		return 0, fmt.Errorf("jpeg: the engine is stuck: %s", *s)
	}
	w, err := encodeJob(l, in.Bus, out.Bus, len(out.Bytes), quality)
	if err != nil {
		return 0, err
	}
	clear(out.Bytes[:4]) // so a file that was never written is noticed
	j := &job{writes: w, room: len(out.Bytes), done: make(chan error, 1)}
	t := time.NewTimer(5 * time.Second)
	defer t.Stop()
	select {
	case e.jobs <- j:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-t.C:
		return 0, errors.New("jpeg: the engine's driver isn't running")
	}
	if err := <-j.done; err != nil { // within jobTimeout
		return 0, err
	}
	if out.Bytes[0] != 0xff || out.Bytes[1] != 0xd8 {
		return 0, fmt.Errorf("jpeg: the engine wrote no file (% x)", out.Bytes[:4])
	}
	return j.size, nil
}

// Devices is for lsdev.
func (e *Encoder) Devices() []string {
	s := fmt.Sprintf("JPEG encoder, id %#x: %d encoded, %d interrupts, %d found by polling",
		e.id, e.encodes.Load(), e.interrupts.Load(), e.polled.Load())
	if b := e.broken.Load(); b != nil {
		s += "; stuck: " + *b
	}
	return []string{s}
}
