// Package ave drives the M1 Pro's video encoder ("apple,t6000-ave", Apple's
// AVE), after omacom/linux-aurora's driver: H.264 from 8-bit 4:2:0 pictures
// at constant quality, key and P pictures. The encoder is a coprocessor
// whose firmware (6070.11.1) the boot loader leaves in memory; the driver
// starts it for each video and talks to it through rings in shared memory.
// Between videos the encoder has no power: only that proves that it no
// longer writes to the last video's memory.
//
// The firmware can do more (HEVC, B pictures, bit rates), but not with
// commands anyone has worked out and checked on this chip.
package ave

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"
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

// Compatible is the encoder's device tree name.
const Compatible = "apple,t6000-ave"

// Mailbox registers.
const (
	DOORBELL    = 0x0c
	MBOX_STATUS = 0x10 // bit 0: the firmware wrote; write it back to clear
	SCRATCH     = 0x18 // eight words
	READY       = SCRATCH + 12
	CODEC_IDLE  = 0x38 // not 0: the codec's clocks are gated
)

// Coprocessor registers.
const (
	VCBAR         = 0x50000 // set by the boot loader; any write stops the start
	TIMEBASE_FREQ = 0x160020
	TIMEBASE      = 0x178000
	CTRL          = 0x400044
	STATUS        = 0x400048
	BOOT_ARG      = 0x400400 // 0 after a power loss
	KEEP_MAPPINGS = 0x400808

	CTRL_RUN = 1 << 4
)

const (
	bootMagic  = 0x08042006
	bootDevice = 14
	deviceType = 11
	bootArg    = 0x400

	textSize = 0xd0000
	dataSize = 0x128000
	textCRC  = 0x460c7a7c // with the loader's link to DATA zeroed
	textLink = 0x423c     // 8 bytes: where DATA is

	// Bus addresses: the firmware at 0, then a power register page it
	// reads, then godeep's DMA window.
	powerAt  = 0x0f00_0000
	iovaBase = 0x1000_0000

	powerTries = 3
)

// errSilent is a firmware that doesn't answer its start, which happens once
// in a few dozen starts (Linux's driver sees it too). A power cycle helps.
var errSilent = errors.New("the firmware is silent")

// Config is what the device tree says.
type Config struct {
	Mbox, Coproc, PowerPage uint64
	Power                   []pmgr.Domain // parents first
	Own                     []pmgr.Domain // those only it uses, parents first
	DARTs                   []dart.Stream
	Tunables                []dart.Tunable
	Firmware                [2]dart.Region // TEXT, DATA
	TextCRC, DataCRC        uint32         // as the boot loader left them
}

// ConfigFromFDT reads the encoder's node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg, names := n.Reg(), n.Strings("reg-names")
	for i, name := range names {
		if i >= len(reg) {
			break
		}
		switch name {
		case "mailbox":
			c.Mbox = reg[i].Base
		case "coproc":
			c.Coproc = reg[i].Base
		case "pmgr":
			c.PowerPage = reg[i].Base
		}
	}
	if c.Mbox == 0 || c.Coproc == 0 || c.PowerPage == 0 || c.PowerPage%dart.PageSize != 0 {
		return c, fmt.Errorf("ave: %s lacks its register windows", n.Path)
	}
	var ok bool
	c.DARTs = dart.Streams(n)
	if c.Tunables, ok = dart.T6000FromFDT(n); !ok || len(c.DARTs) != 2 {
		return c, fmt.Errorf("ave: %d DARTs in front of the encoder, want two %s", len(c.DARTs), dart.T6000Compatible)
	}
	fw, err := dart.FixedRegions(n)
	if err != nil {
		return c, err
	}
	if len(fw) != 2 {
		return c, fmt.Errorf("ave: the boot loader handed over %d pieces of firmware, want 2", len(fw))
	}
	c.Firmware = [2]dart.Region(fw)
	if t, d := fw[0], fw[1]; t.Size != textSize || d.Size != dataSize || t.Bus != 0 || d.Bus != textSize {
		return c, fmt.Errorf("ave: unknown firmware: %#x bytes at %#x, %#x at %#x", t.Size, t.Bus, d.Size, d.Bus)
	}
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	chosen := root.Find("/chosen")
	for name, to := range map[string]*uint32{"text": &c.TextCRC, "data": &c.DataCRC} {
		if chosen == nil {
			break
		}
		s := chosen.Strings("aurora,ave-" + name + "-crc32")
		if len(s) != 1 {
			return c, fmt.Errorf("ave: no checksum of the firmware's %s from the boot loader", name)
		}
		v, err := strconv.ParseUint(s[0], 16, 32)
		if err != nil {
			return c, err
		}
		*to = uint32(v)
	}
	if c.Power, err = pmgr.FromFDT(n); err != nil {
		return c, err
	}
	listed, err := pmgr.Listed(n)
	if err != nil {
		return c, err
	}
	for _, d := range c.Power {
		if slices.ContainsFunc(listed, func(l pmgr.Domain) bool { return l.Addr == d.Addr }) {
			c.Own = append(c.Own, d)
		}
	}
	if len(c.Own) == 0 {
		return c, errors.New("ave: no power domain")
	}
	return c, nil
}

// Encoder is the published service.
type Encoder struct {
	cfg    Config
	regs   func(uint64) mmio.Regs
	clean  func(addr, size uint64)
	pmp    atomic.Pointer[speeder]
	mbox   mmio.Regs
	cpu    mmio.Regs
	darts  []mmio.Regs
	tables *dart.Tables
	alloc  *dma.Allocator
	line   *irq.Line
	logf   func(string, ...any)
	jobs   chan *job

	// The rest is run's.
	data    []uint32 // DATA as the boot loader left it; nil before the first video
	started bool     // DATA is no longer that
	powered bool     // its registers may be touched
	slow    error    // why the last video ran without its speed request
	link    *link    // nil: the firmware isn't running
	session *session
	clients uint32

	interrupts, polls, pictures, videos, starts, recoveries atomic.Uint64
	broken                                                  atomic.Pointer[string]
	hangs                                                   int           // the firmware was given up this often since a video last ended well
	patience                                                time.Duration // for a picture
}

// speeder is the PMP's driver, which raises the memory and the fabric for
// the encoder; without it videos only take longer.
type speeder interface {
	DeviceSpeed(label string, on bool) error
}

func (e *Encoder) speedUp(on bool) {
	p := e.pmp.Load()
	if p == nil {
		e.slow = errors.New("no PMP")
		return
	}
	if err := (*p).DeviceSpeed("pmp-venc-sys", on); on || err != nil {
		e.slow = err
	}
}

// job is work for run's goroutine.
type job struct {
	do   func() error
	done chan error // buffered
}

// Driver returns the driver; regs maps a register window, clean writes the
// cached lines of memory back and drops them (the firmware's is mapped
// write-back).
func Driver(regs func(base uint64) mmio.Regs, clean func(addr, size uint64)) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if err, ok := d.Config.(error); ok {
			return err
		}
		c, ok := d.Config.(Config)
		if !ok || d.DMA == nil {
			return errors.New("ave: no configuration or DMA memory")
		}
		e := &Encoder{cfg: c, regs: regs, clean: clean, mbox: regs(c.Mbox), cpu: regs(c.Coproc), jobs: make(chan *job), logf: d.Logf,
			alloc: d.DMA.Translated(iovaBase)}
		base, size := d.DMA.Region()
		var err error
		if e.tables, err = dart.Build(d.DMA, base, size&^(dart.PageSize-1), iovaBase); err != nil {
			return err
		}
		if err = e.tables.MapRegions(c.Firmware[:]); err == nil {
			err = e.tables.Map(c.PowerPage, dart.PageSize, powerAt)
		}
		if err != nil {
			e.tables.Free()
			return err
		}
		defer func() {
			if e.line != nil {
				e.line.Release()
			}
			if e.broken.Load() != nil { // it may still use memory: keep it all
				return
			}
			e.tables.Free() // the DARTs have no power
		}()
		if d.Bridge != nil && d.IRQ0() >= 0 {
			if e.line, err = d.Bridge.Request(d.IRQ0(), d.Name); err != nil {
				return err
			}
		}
		d.Proc.Go(func(ctx context.Context) {
			if s, err := d.Lookup(ctx, "pmp"); err == nil {
				if p, ok := s.(speeder); ok {
					e.pmp.Store(&p)
				}
			}
		})
		d.Ready(e)
		return e.run(ctx)
	}}
}

// prepare is the first video's: it checks the encoder and its firmware and
// takes its power, so that every start begins alike. Not at boot: a mistake
// here can reset the Mac, and then the log must be on the disk.
func (e *Encoder) prepare() error {
	e.step("power")
	for _, p := range e.cfg.Power {
		if _, err := pmgr.On(context.Background(), e.regs(p.Addr)); err != nil { // within pmgr.Timeout
			return fmt.Errorf("ave: power domain %s: %w", p.Name, err)
		}
	}
	e.step("coprocessor")
	if v := e.cpu.Read32(CTRL); v != 0 {
		return fmt.Errorf("ave: the coprocessor runs already (control %#x)", v)
	}
	e.step("firmware")
	if err := e.readFirmware(); err != nil {
		return err
	}
	e.step("power off")
	return e.powerOff()
}

// step logs what the first start does next.
func (e *Encoder) step(what string) {
	if e.starts.Load() == 0 {
		e.logf("first use: %s", what)
	}
}

// readFirmware checks that the firmware is the version these commands are
// for and that it hasn't run, and keeps a copy of its DATA for restarts.
func (e *Encoder) readFirmware() error {
	read := func(r dart.Region) ([]uint32, []byte) {
		m, w, b := e.regs(r.Phys), make([]uint32, r.Size/4), command(make([]byte, r.Size))
		for i := range w {
			w[i] = m.Read32(4 * uint64(i))
			b.p32(4*i, w[i])
		}
		return w, b
	}
	_, text := read(e.cfg.Firmware[0])
	if sum := crc32.ChecksumIEEE(text); sum != e.cfg.TextCRC {
		return fmt.Errorf("ave: the firmware's code changed since the boot loader (checksum %08x, was %08x)", sum, e.cfg.TextCRC)
	}
	clear(text[textLink : textLink+8])
	if sum := crc32.ChecksumIEEE(text); sum != textCRC {
		return fmt.Errorf("ave: unknown firmware (checksum %08x, want %08x)", sum, uint32(textCRC))
	}
	words, data := read(e.cfg.Firmware[1])
	if sum := crc32.ChecksumIEEE(data); sum != e.cfg.DataCRC {
		return fmt.Errorf("ave: the firmware has run since the boot loader (data checksum %08x, was %08x)", sum, e.cfg.DataCRC)
	}
	e.data = words
	return nil
}

// attach puts both DARTs' stream for the encoder on our tables and turns
// all others off, as Linux does.
func (e *Encoder) attach() error {
	e.darts = nil
	for _, s := range e.cfg.DARTs {
		r := e.regs(s.Base)
		if dart.Locked(r) {
			return dart.ErrLocked
		}
		dart.Tune(r, e.cfg.Tunables)
		for i := 0; i < 16; i++ {
			if err := dart.Detach(r, i); err != nil {
				return err
			}
		}
		if err := dart.Attach(r, s.Stream, e.tables); err != nil {
			return err
		}
		e.darts = append(e.darts, r)
	}
	return nil
}

// clock is the coprocessor's, in microseconds.
func (e *Encoder) clock() uint64 {
	for {
		hi := e.cpu.Read32(TIMEBASE + 4)
		lo := e.cpu.Read32(TIMEBASE)
		if e.cpu.Read32(TIMEBASE+4) != hi {
			continue
		}
		mhz := uint64(e.cpu.Read32(TIMEBASE_FREQ))
		if mhz == 0 {
			mhz = 24
		}
		return (uint64(hi)<<32 | uint64(lo)) / mhz
	}
}

// run owns the encoder.
func (e *Encoder) run(ctx context.Context) error {
	var fired <-chan struct{}
	if e.line != nil {
		fired = e.line.C
	}
	for {
		select {
		case <-ctx.Done():
			if e.session == nil || e.broken.Load() != nil {
				return nil
			}
			if err := e.session.close(e); err != nil {
				return e.fail(err)
			}
			return nil
		case <-fired: // the firmware speaks between commands
			if !e.powered {
				e.line.Done()
				continue
			}
			if st := e.mbox.Read32(MBOX_STATUS); st != 0 {
				e.mbox.Write32(MBOX_STATUS, st)
			}
			e.line.Done()
			for e.link != nil && e.broken.Load() == nil {
				more, err := e.link.poll()
				if err != nil {
					e.fail(err)
				}
				if !more {
					break
				}
			}
		case j := <-e.jobs:
			if s := e.broken.Load(); s != nil {
				if err := e.recover(); err != nil {
					j.done <- fmt.Errorf("ave: the encoder is stuck until the next boot (%w): %s", err, *s)
					continue
				}
			}
			j.done <- j.do()
		}
	}
}

// fail gives the encoder up: its firmware may still use its memory, which
// must not be freed.
func (e *Encoder) fail(err error) error {
	s := err.Error()
	if e.broken.CompareAndSwap(nil, &s) && e.patience == 0 { // TestWords has its own list
		e.logf("stuck: %s", s)
	}
	return err
}

// maxHangs is how many videos in a row may end with stuck firmware before
// the encoder is left alone until the next boot.
const maxHangs = 3

// recover stops firmware that was given up and takes the encoder's power.
// Without power nothing of it can use its memory any more, so that is freed,
// and the next video starts the firmware again. The video that was open is
// lost.
func (e *Encoder) recover() error {
	if e.link == nil {
		return errors.New("it never started")
	}
	if !e.powered {
		return errors.New("it lost its power")
	}
	if e.hangs >= maxHangs {
		return fmt.Errorf("%d times in a row", e.hangs)
	}
	e.hangs++
	ipc := e.link.ipc
	e.cpu.Write32(CTRL, 0)
	time.Sleep(20 * time.Millisecond) // what the engines have under way
	if err := e.stopCPU(); err != nil {
		return err
	}
	ipc.Free()
	if s := e.session; s != nil {
		s.b.free()
		e.session = nil
	}
	e.recoveries.Add(1)
	e.broken.Store(nil)
	if e.patience == 0 {
		e.logf("stopped the stuck firmware; the next video starts it again")
	}
	return nil
}

// ask has run's goroutine call do.
func (e *Encoder) ask(ctx context.Context, do func() error) error {
	j := &job{do: do, done: make(chan error, 1)}
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	select {
	case e.jobs <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return errors.New("ave: the encoder's driver isn't running")
	}
	return <-j.done // every step has a time limit
}

// boot starts the firmware.
func (e *Encoder) boot() error {
	if e.data == nil {
		if err := e.prepare(); err != nil {
			return e.fail(err)
		}
	}
	ipc, err := e.alloc.Alloc(ipcSize, pageSize)
	if err != nil {
		return err
	}
	for try := 1; ; try++ {
		e.step("power and DARTs on")
		if err := e.powerOn(); err != nil {
			return e.fail(err)
		}
		e.step("start")
		e.link = &link{e: e, ipc: ipc, lent: map[int]int{}, unacked: map[int]bool{}, want: map[uint16]bool{}}
		if err = e.start(e.link); err == nil {
			e.starts.Add(1)
			return nil
		}
		if !errors.Is(err, errNoHello) || try == powerTries {
			return e.fail(err)
		}
		e.logf("start %d: %v; trying again after a power cycle", try, err)
		if serr := e.stopCPU(); serr != nil {
			return e.fail(fmt.Errorf("%w; %w", err, serr))
		}
	}
}

var errNoHello = fmt.Errorf("no hello: %w", errSilent)

// start runs the firmware once, up to its configuration.
func (e *Encoder) start(l *link) error {
	if v := e.cpu.Read32(CTRL); v != 0 {
		return fmt.Errorf("ave: the coprocessor isn't stopped (control %#x)", v)
	}
	if st := e.mbox.Read32(MBOX_STATUS); st != 0 {
		e.mbox.Write32(MBOX_STATUS, st)
	}
	for i := uint64(0); i < 8; i++ {
		e.mbox.Write32(SCRATCH+4*i, 0)
	}
	e.mbox.Write32(CODEC_IDLE, 0)
	if v := e.mbox.Read32(CODEC_IDLE); v != 0 {
		return fmt.Errorf("ave: the codec's clocks stay gated (%#x)", v)
	}
	if e.started {
		m := e.regs(e.cfg.Firmware[1].Phys)
		for i, v := range e.data {
			m.Write32(4*uint64(i), v)
		}
		e.clean(e.cfg.Firmware[1].Phys, e.cfg.Firmware[1].Size)
	}
	clear(l.ipc.Bytes)
	e.mbox.Write32(SCRATCH, bootMagic)
	e.mbox.Write32(SCRATCH+4, 0)
	e.mbox.Write32(SCRATCH+8, bootDevice)
	for i, r := range e.darts {
		if err := dart.Invalidate(r, e.cfg.DARTs[i].Stream); err != nil {
			return err
		}
	}
	e.started = true
	e.cpu.Write32(KEEP_MAPPINGS, 1)
	e.cpu.Write32(CTRL, 0)
	e.cpu.Write32(BOOT_ARG, bootArg)
	e.cpu.Write32(CTRL, CTRL_RUN)
	for t0 := time.Now(); e.mbox.Read32(MBOX_STATUS)&1 == 0; time.Sleep(50 * time.Microsecond) {
		if time.Since(t0) > replyTimeout {
			return fmt.Errorf("ave: %w: %s", errNoHello, e.state())
		}
	}
	var h [4]uint32
	for i := range h {
		h[i] = e.mbox.Read32(SCRATCH + 4*uint64(i))
	}
	if err := l.connect(h); err != nil {
		return err
	}
	return l.scalar("configuration", cmdConfig, configSize, 0, 0, subGlobal, func(c command) {
		c.p8(0x41, 1)
		c.p64(0x48, powerAt)
	})
}

// powerOn turns the encoder's domains on and sets its DARTs up again.
func (e *Encoder) powerOn() error {
	for _, d := range e.cfg.Own {
		if _, err := pmgr.On(context.Background(), e.regs(d.Addr)); err != nil { // within pmgr.Timeout
			return fmt.Errorf("ave: power domain %s: %w", d.Name, err)
		}
	}
	e.powered = true
	e.speedUp(true)
	if v := e.cpu.Read32(BOOT_ARG); v != 0 {
		return fmt.Errorf("ave: the coprocessor never lost its power (boot argument %#x)", v)
	}
	return e.attach()
}

func (e *Encoder) powerOff() error {
	e.powered = false
	for i := len(e.cfg.Own) - 1; i >= 0; i-- {
		d := e.cfg.Own[i]
		if err := pmgr.Off(context.Background(), e.regs(d.Addr), d); err != nil {
			return err
		}
	}
	e.speedUp(false)
	return nil
}

// stopCPU stops the coprocessor and turns the encoder off.
func (e *Encoder) stopCPU() error {
	e.cpu.Write32(CTRL, 0)
	for t0 := time.Now(); e.cpu.Read32(CTRL) != 0; time.Sleep(100 * time.Microsecond) {
		if time.Since(t0) > replyTimeout {
			return errors.New("ave: the coprocessor doesn't stop")
		}
	}
	if err := e.powerOff(); err != nil {
		return err
	}
	if e.link.heap != nil {
		e.link.heap.Free()
	}
	e.link = nil
	return nil
}

// halt ends the firmware, which confirms in the first scratch word, and
// then takes the encoder's power. Afterwards its memory may be freed.
func (e *Encoder) halt() error {
	e.mbox.Write32(SCRATCH, 0)
	if err := e.link.scalar("halt", cmdHalt, scalarSize, 0, 0, subGlobal, nil); err != nil {
		return err
	}
	for t0 := time.Now(); e.mbox.Read32(SCRATCH) != bootMagic; time.Sleep(100 * time.Microsecond) {
		if time.Since(t0) > replyTimeout {
			return fmt.Errorf("ave: the firmware doesn't confirm its halt: %s", e.state())
		}
	}
	ipc := e.link.ipc
	if err := e.stopCPU(); err != nil {
		return err
	}
	ipc.Free()
	return nil
}

// state is the hardware's, for an error.
func (e *Encoder) state() string {
	if !e.powered {
		return "the encoder has no power"
	}
	s := fmt.Sprintf("status %#x control %#x boot argument %#x code base %#x%08x, mailbox %#x", e.cpu.Read32(STATUS),
		e.cpu.Read32(CTRL), e.cpu.Read32(BOOT_ARG), e.cpu.Read32(VCBAR+4), e.cpu.Read32(VCBAR), e.mbox.Read32(MBOX_STATUS))
	for i := uint64(0); i < 4; i++ {
		s += fmt.Sprintf(" %#x", e.mbox.Read32(SCRATCH+4*i))
	}
	for i, r := range e.darts {
		if f := dart.Fault(r); f != "" {
			s += fmt.Sprintf("; DART %d: %s", i, f)
		}
	}
	if l := e.link; l != nil {
		s += fmt.Sprintf("; %d commands not taken, %d answers due", len(l.unacked), len(l.want))
		if len(l.lines) > 0 {
			s += "; the firmware's log: " + strings.Join(l.lines, " | ")
		}
	}
	return s
}

// Devices is for lsdev.
func (e *Encoder) Devices() []string {
	s := fmt.Sprintf("H.264/HEVC encoder: %d videos, %d pictures, firmware started %d times, %d interrupts, %d timed polls",
		e.videos.Load(), e.pictures.Load(), e.starts.Load(), e.interrupts.Load(), e.polls.Load())
	if n := e.recoveries.Load(); n > 0 {
		s += fmt.Sprintf(", restarted %d times after it got stuck", n)
	}
	if b := e.broken.Load(); b != nil {
		s += "; stuck: " + *b
	}
	return []string{s}
}
