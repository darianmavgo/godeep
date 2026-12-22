// Package pmp drives the Power Management Processor of Apple Silicon Macs
// ("apple,t6000-pmp-v2"), after Asahi Linux's drivers/soc/apple/pmp.rs and
// drivers/pmdomain/apple/pmp-report.c: the coprocessor that sets the speed
// of the memory and the fabric from what the devices report.
//
//  1. mark every reporting device as in use, so nothing is slowed down
//     under a driver that doesn't report;
//  2. map godeep's DMA window and the firmware's register ranges in the
//     PMP's DART, patch its boot arguments, start it, boot RTKit;
//  3. answer its requests on endpoint 0x20 for memory, the register table
//     and the board's tunables;
//  4. it then acknowledges changes of the report's target word in its
//     actual word.
//
// The firmware goes on running and using its memory when the driver ends:
// Linux never stops it, and neither does godeep. A second start in one boot
// is refused.
package pmp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

const (
	Compatible = "apple,t6000-pmp-v2"

	endpointID = 0x20
	// IOVABase is where godeep's DMA window sits in the PMP's bus space,
	// below the register ranges (pioBase).
	IOVABase = 0x1000_0000

	BootTimeout  = 5 * time.Second
	ReadyTimeout = 3 * time.Second
	ackTimeout   = 50 * time.Millisecond // as Linux

	// the report block on t600x
	repStatus = 0x10 // bit 0: the firmware answers
	repTarget = 0xf80
	repActual = 0x1000
	repUpdate = 0x107c0 // writes to repTarget
	repReady  = 1
)

// PMP is the published service.
type PMP struct {
	report  mmio.Regs64
	entries []Entry
	rtInfo  func() rtkit.Info
	darts   []mmio.Regs

	mu       sync.Mutex // the report block, and what follows
	allocs   int
	bytes    int
	tunables []string // given to the firmware
	missing  []string // asked for and not in the device tree
	values   int      // registrations in all
	notes    []string

	floor     *floor // where fast memory is asked for (nil: floorErr)
	floorErr  error
	speeds    map[string]Speed
	floorWord uint64 // asked for last
}

// Driver serves apple,t6000-pmp-v2. The board passes a Config.
func Driver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("pmp: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("pmp: no DMA region")
		}
		cpu := regs(c.CPU)
		if asc.CPURunning(cpu) {
			return errors.New("pmp: the firmware is already running; it can be started once a boot")
		}
		base, size := d.DMA.Region()
		if IOVABase+uint64(size) > pioBase {
			return fmt.Errorf("pmp: the DMA region (%#x bytes) reaches the register ranges", size)
		}
		dt, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), IOVABase)
		if err != nil {
			return fmt.Errorf("pmp: dart: %w", err)
		}
		// until the firmware runs, a failure gives everything back
		started := false
		defer func() {
			if !started {
				dt.Free()
			}
		}()
		for i, r := range c.PIO {
			if err := dt.Map(r.Base, int(r.Size), pioBus(i)); err != nil {
				return fmt.Errorf("pmp: %w", err)
			}
		}
		p := &PMP{report: regs(c.Report), entries: c.Entries, floor: c.floor, floorErr: c.floorErr, speeds: c.speeds}
		for _, x := range c.DARTs {
			r := regs(x.Base)
			if err := dart.Attach(r, x.Stream, dt); err != nil {
				return fmt.Errorf("pmp: dart %#x: %w", x.Base, err)
			}
			p.darts = append(p.darts, r)
		}
		args := map[uint32]uint64{}
		for k, v := range c.BootArgs {
			args[asc.FourCC(k)] = v
		}
		if err := asc.PatchBootArgs(regs(c.SRAM), c.SRAMSize, args, d.Logf); err != nil {
			return err
		}
		p.report.Write64(repUpdate, p.report.Read64(repTarget)|p.all())

		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "pmp mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		alloc := d.DMA.Translated(IOVABase)
		rk := rtkit.New("pmp", mb, alloc, dma.Bus{})
		rk.RetainBuffers()
		rk.SetSyslog(func(l string) { d.Logf("fw: %s", l) })
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
			}
		})
		p.rtInfo = rk.Info

		bctx, cancel := context.WithTimeout(ctx, BootTimeout)
		defer cancel()
		started = true
		asc.StartCPU(cpu)
		if err := rk.Wake(bctx); err != nil {
			return fmt.Errorf("pmp: firmware: %w (%s)%s", err, mb.Diag(), p.faults())
		}
		recv, send, err := rk.Endpoint(bctx, endpointID)
		if err != nil {
			return fmt.Errorf("pmp: endpoint %#x: %w", endpointID, err)
		}
		fw := &firmware{p: p, c: c, alloc: alloc, bufs: map[uint64]*dma.Buffer{}, logf: d.Logf}
		// Ready once the firmware has taken the memory's and the fabric's
		// speed over, about 130 ms in: the displays wait for that (as under
		// Linux, where this is long over before they start). It asks for
		// memory and values until then, so this loop goes on.
		began := time.Now()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		waiting := tick.C
		for {
			select {
			case <-waiting:
				p.mu.Lock()
				up := p.report.Read64(repStatus)&repReady != 0
				p.mu.Unlock()
				took := time.Since(began).Round(time.Millisecond)
				if !up && took < ReadyTimeout {
					continue
				}
				if up {
					d.Logf("the firmware took over after %v", took)
				} else {
					d.Logf("the firmware never said it is ready in %v", took)
				}
				waiting = nil
				tick.Stop()
				d.Ready(p)
			case m, ok := <-recv:
				if !ok {
					return errors.New("pmp: rtkit stopped")
				}
				r, err := fw.handle(m)
				if err != nil {
					// as Linux: say so and leave the request unanswered
					p.note("request %#016x: %v", m, err)
					d.Logf("request %#016x: %v", m, err)
					continue
				}
				if err := send(ctx, r); err != nil {
					return fmt.Errorf("pmp: %w", err)
				}
			case <-ctx.Done():
				return nil
			}
		}
	}}
}

// firmware is the owner goroutine's state: what the firmware was given.
type firmware struct {
	p     *PMP
	c     Config
	alloc *dma.Allocator
	logf  func(string, ...any)

	table *dma.Buffer
	bufs  map[uint64]*dma.Buffer // by bus address
	value uint64                 // bus address of the buffer tunables go in
	sizes []uint32               // of registered values
}

func (f *firmware) handle(m uint64) (uint64, error) {
	op := opcode(m)
	arg := m & argMask
	switch op {
	case opIOVATable:
		if f.table != nil {
			return 0, errors.New("asked for the register table twice")
		}
		b, err := f.alloc.Alloc(pioTable*pioEntry, dart.PageSize)
		if err != nil {
			return 0, err
		}
		putPIO(b.Bytes, f.c.PIO)
		f.table = b
		return answer(op, b.Bus), nil
	case opMalloc:
		b, err := f.alloc.Alloc(max(int(m&mallocMask), 1), dart.PageSize)
		if err != nil {
			return 0, err
		}
		f.bufs[b.Bus] = b
		f.p.count(1, b.Size())
		return answer(op, b.Bus), nil
	case opFree:
		b := f.bufs[arg]
		if b == nil {
			return 0, errors.New("freed memory it doesn't have")
		}
		delete(f.bufs, arg)
		f.p.count(-1, -b.Size())
		b.Free()
		return answer(op, 0), nil
	case opSetBuf:
		b := f.bufs[arg]
		if b == nil || len(b.Bytes) < 8 {
			return 0, errors.New("no such buffer")
		}
		f.value = le.Uint64(b.Bytes)
		return answer(op, 0), nil
	case opRegisterIOReg:
		b := f.bufs[arg]
		if b == nil {
			return 0, errors.New("no such buffer")
		}
		name, size, err := ioreg(b.Bytes)
		if err != nil {
			return 0, err
		}
		if size == 0 {
			to := f.bufs[f.value]
			v, ok := f.c.Tunables[name]
			switch {
			case to == nil:
				return 0, fmt.Errorf("%q: no buffer for its value", name)
			case !ok:
				f.p.gave(name, false)
			case len(v) > len(to.Bytes):
				return 0, fmt.Errorf("%q: %d bytes don't fit in %d", name, len(v), len(to.Bytes))
			default:
				copy(to.Bytes, v)
				size = uint32(len(v))
				f.p.gave(name, true)
			}
		}
		f.sizes = append(f.sizes, size)
		f.p.registered(len(f.sizes))
		return answer(op, uint64(len(f.sizes))<<32|uint64(size)), nil
	case opSetIOReg:
		i := int(m & indexMask)
		if i >= len(f.sizes) {
			return 0, fmt.Errorf("no value %d of %d", i, len(f.sizes))
		}
		return answer(op, uint64(f.sizes[i])), nil
	case opUpdateIOReg:
		return answer(op, 0), nil
	}
	return 0, errors.New("unknown request")
}

func (p *PMP) count(n, size int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.allocs, p.bytes = p.allocs+n, p.bytes+size
}

func (p *PMP) gave(name string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ok {
		p.tunables = append(p.tunables, name)
	} else {
		p.missing = append(p.missing, name)
	}
}

func (p *PMP) registered(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.values = n
}

func (p *PMP) note(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.notes) < 16 {
		p.notes = append(p.notes, fmt.Sprintf(format, args...))
	}
}

func (p *PMP) faults() string {
	var s string
	for _, r := range p.darts {
		if f := dart.Fault(r); f != "" {
			s += "; " + f
		}
	}
	return s
}

// all is the report word with every device in use.
func (p *PMP) all() uint64 {
	var v uint64
	for _, e := range p.entries {
		v |= 1 << e.ID
	}
	return v
}

// poll waits for ok, which reads the report block.
func poll(ctx context.Context, d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); ; {
		if ok() {
			return true
		}
		if ctx.Err() != nil || time.Now().After(end) {
			return ok()
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// Use tells the PMP that a device is or isn't in use and waits until it
// has acted on it. It returns how long that took.
func (p *PMP) Use(ctx context.Context, id uint, on bool) (time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	bit := uint64(1) << id
	if p.all()&bit == 0 {
		return 0, fmt.Errorf("pmp: no device %#x", id)
	}
	v := p.report.Read64(repTarget) &^ bit
	if on {
		v |= bit
	}
	start := time.Now()
	p.report.Write64(repUpdate, v)
	if p.report.Read64(repStatus)&repReady == 0 {
		return 0, errors.New("pmp: the firmware isn't ready")
	}
	if !poll(ctx, ackTimeout, func() bool { return p.report.Read64(repActual)&bit != 0 == on }) {
		return 0, fmt.Errorf("pmp: device %#x: no acknowledgement: target %#x, actual %#x", id,
			p.report.Read64(repTarget), p.report.Read64(repActual))
	}
	return time.Since(start), nil
}

// Devices is lsdev's view.
func (p *PMP) Devices() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	in := p.rtInfo()
	out := []string{
		fmt.Sprintf("RTKit v%d, endpoints %#x", in.Version, in.Endpoints),
		fmt.Sprintf("report: status %#x target %#x actual %#x", p.report.Read64(repStatus), p.report.Read64(repTarget), p.report.Read64(repActual)),
		fmt.Sprintf("firmware holds %d buffers, %d KB; registered %d values; %d tunables given", p.allocs, p.bytes/1024, p.values, len(p.tunables)),
	}
	if p.floor != nil {
		out = append(out, fmt.Sprintf("memory for the processors: asked %#x at %#x, state %#x", p.floorWord, p.floor.entries, p.report.Read64(p.floor.state)))
	} else if p.floorErr != nil {
		out = append(out, p.floorErr.Error())
	}
	if len(p.missing) > 0 {
		out = append(out, fmt.Sprintf("tunables not in the device tree: %q", p.missing))
	}
	out = append(out, p.notes...)
	if f := p.faults(); f != "" {
		out = append(out, f[2:])
	}
	return out
}

// testEntry is the scaler: godeep has no driver for it, so nothing depends
// on what the PMP does for it.
const testEntry = "pmp-msr0"

// SelfTest (dev.SelfTester, selftest TestPMP) passes when the firmware
// says it is ready and acknowledges the scaler going out of and into use.
func (p *PMP) SelfTest(ctx context.Context) (string, error) {
	lines := func() string {
		s := ""
		for _, l := range p.Devices() {
			s += "\n" + l
		}
		return s
	}
	if !poll(ctx, ReadyTimeout, func() bool { return p.report.Read64(repStatus)&repReady != 0 }) {
		return "", fmt.Errorf("the firmware never said it is ready%s", lines())
	}
	for _, e := range p.entries {
		if e.Label != testEntry {
			continue
		}
		off, err := p.Use(ctx, e.ID, false)
		if err != nil {
			p.Use(ctx, e.ID, true)
			return "", fmt.Errorf("%s off: %w%s", e.Label, err, lines())
		}
		on, err := p.Use(ctx, e.ID, true)
		if err != nil {
			return "", fmt.Errorf("%s on: %w%s", e.Label, err, lines())
		}
		return fmt.Sprintf("%s: off acknowledged in %v, on in %v%s", e.Label, off, on, lines()), nil
	}
	return "", fmt.Errorf("no %s in the device tree%s", testEntry, lines())
}
