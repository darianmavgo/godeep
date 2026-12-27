package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// CompatibleBase is the generic Apple Silicon DCP compatible string.
const (
	CompatibleBase = "apple,dcp"
	DefaultDARTBus = 0x2000_0000 // where godeep's DMA window appears to the DCP
	BootTimeout    = 3 * time.Second
)

// afterTimeout is how long a display waits for FDTConfig.After.
const afterTimeout = 3 * time.Second

// pmpSettle delays waking internal dcp0 briefly after PMP becomes ready so
// the PMP memory/fabric transition does not race early DCP firmware init.
const pmpSettle = 50 * time.Millisecond

// FDTConfig holds board-resolved hardware resources for an Apple DCP node.
type FDTConfig struct {
	Mode        image.Point
	CPU         uint64
	Mailbox     uint64
	DART        uint64
	DARTStream  int
	Fixed       []dart.Region // firmware, its data and the framebuffer, at the bus addresses iBoot gave them
	Power       []pmgr.Domain
	MailboxIRQs []int
	Trace       bool // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)

	// For IOMFB (iomfb.go).
	Firmware    string        // apple,firmware-version ("13.5.0")
	Compat      string        // apple,firmware-compat
	NotchHeight int           // apple,notch-height: panel rows beside the notch
	Panel       Panel         // the built-in panel (absent on dcpext)
	DispRegs    []dart.Region // disp-0..3 then the bw-scratch page (Phys, Size; Bus unset), indexed as the firmware's map_reg asks
	BWScratch   uint64        // physical address of the bandwidth scratch register (apple,bw-scratch)
	ClockHz     uint64        // the disp0 clock (get_frequency)
	Display     DARTUse       // the display pipe's DART (display-subsystem): where swap surfaces live
	PIODMA      DARTUse       // the piodma child's DART stream
	Boot        BootFB        // iBoot's whole-panel framebuffer (m1n1's simplefb sits NotchHeight rows into it)
	External    bool          // dcpext: no built-in panel; the display comes and goes
	After       string        // the device that sets the memory's speed (the PMP): let it take over first ("": none)
	Restart     bool          // restart the firmware's processor if it is silent (shell enable dcp-restart)
	NoRetry     bool          // disable automatic single restart on internal dcp0 no-HELLO (godeep.nodcpretry)
	IOMFB       bool          // bring IOMFB up at boot (default; godeep.noiomfb: only by shell dcp up)

	Counter func() uint64        // the counter the firmware's crash reports are timed with (nil: not logged)
	OnCrash func(message string) // told of the crash report of firmware that is silent or crashed (nil: nobody)
}

// Panel is the built-in display's node (dcp/panel).
type Panel struct {
	WidthMM, HeightMM, MaxBrightness int
	EDRCeiling                       uint32 // x1000 headroom ceiling from EDRPotentialHeadroom (0: SDR only)
	MiniLED                          bool
}

// DARTUse is a DART stream a part of the display uses, and the regions the
// boot loader left mapped there (kept when godeep takes the stream over).
type DARTUse struct {
	Base   uint64
	Stream int
	Fixed  []dart.Region
}

// BootFB is iBoot's framebuffer: the whole panel, notch rows included.
// Bus is its address in the display DART (iommu-addresses); Pix is the
// CPU's view (nil if the board couldn't map it). Width/Height/Stride
// describe the panel-sized image at its start; Format is the simplefb
// format string.
type BootFB struct {
	Phys, Bus, Size uint64
	Width, Height   int
	Stride          int
	Format          string
	Pix             []byte
}

// ConfigFromFDT resolves an apple,t6000-dcp node's ASC CPU/mailbox registers,
// DART IOMMU stream, power domains, and mailbox IRQs.
func ConfigFromFDT(n *fdt.Node, mode image.Point) (FDTConfig, error) {
	c := FDTConfig{Mode: mode}
	if c.Mode.X <= 0 || c.Mode.Y <= 0 {
		c.Mode = image.Pt(3456, 2234) // M1 Pro 16" XDR default
	}
	reg := n.Reg()
	if len(reg) == 0 {
		return c, fmt.Errorf("dcp: %s has no registers", n.Path)
	}
	c.CPU = reg[0].Base
	if mb, err := n.Refs("mboxes", "#mbox-cells"); err == nil && len(mb) > 0 && len(mb[0].Node.Reg()) > 0 {
		c.Mailbox = mb[0].Node.Reg()[0].Base
		c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	} else {
		c.Mailbox = c.CPU + 0x8000
		c.MailboxIRQs, _ = aic.IRQs(n)
	}
	if iommus, err := n.Refs("iommus", "#iommu-cells"); err == nil && len(iommus) > 0 {
		if dr := iommus[0].Node.Reg(); len(dr) > 0 {
			c.DART = dr[0].Base
			if len(iommus[0].Args) > 0 {
				c.DARTStream = int(iommus[0].Args[0])
			}
		}
	}
	fixed, err := dart.FixedRegions(n)
	if err != nil {
		return c, err
	}
	c.Fixed = fixed
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return c, err
	}
	c.Power = doms
	iomfbFromFDT(n, &c)
	return c, nil
}

// Drivers returns device drivers for both t6000 and generic Apple DCP strings.
func Drivers(regs func(base uint64) mmio.Regs64) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(FDTConfig)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("dcp: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("dcp: no DMA allocator")
		}
		disp, release, err := boot(ctx, d, c, regs, "dcp")
		if err != nil {
			return err
		}
		defer release()
		st := disp.status
		st.pending.Store(c.IOMFB)
		d.Ready(st)
		if c.IOMFB { // at boot unless godeep.noiomfb
			if err := disp.Up(ctx); err != nil {
				d.Logf("iomfb: %v", err)
			}
			st.pending.Store(false)
		}
		<-ctx.Done()
		return nil
	}}
}

// boot powers a display coprocessor, gives it godeep's DART tables and
// starts its firmware. release frees the tables, once nothing uses them.
func boot(ctx context.Context, d *dev.Device, c FDTConfig, regs func(base uint64) mmio.Regs64, name string) (disp *display, release func(), err error) {
	if !c.External {
		d.Logf("firmware at first: %s", c.probe(regs))
	}
	if c.After != "" {
		// The PMP takes the memory's and the fabric's speed over about
		// 130 ms after its start. With the display brought up meanwhile, the
		// panel's firmware crashed at about that moment in 4 of some 30 boots
		// of 2026-12-16 ("pcc firmware ... isr_inbox0_not_empty"). Linux has
		// the PMP up long before. The screen doesn't depend on it, though.
		t0 := time.Now()
		wctx, cancel := context.WithTimeout(ctx, afterTimeout)
		_, err := d.Lookup(wctx, c.After)
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err != nil {
			d.Logf("going on without %s after %v: %v", c.After, time.Since(t0).Round(time.Millisecond), err)
		} else {
			d.Logf("waited %v for %s", time.Since(t0).Round(time.Millisecond), c.After)
			if !c.External {
				time.Sleep(pmpSettle)
			}
		}
	}
	if !c.External {
		d.Logf("firmware before its wake-up: %s", c.probe(regs))
	}
	for _, p := range c.Power {
		if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
			return nil, nil, fmt.Errorf("dcp: power domain %s: %w", p.Name, err)
		}
	}

	alloc := d.DMA
	raw := d.DMA
	var dartRegs mmio.Regs
	var tables *dart.Tables
	free := func() {
		if tables != nil {
			tables.Free()
		}
	}
	attached := false // from then on running firmware may use the tables
	defer func() {
		if err != nil && !attached {
			free()
		}
	}()
	if c.DART != 0 {
		if len(c.Fixed) == 0 {
			return nil, nil, errors.New("dcp: no fixed memory-region mappings in device tree (bootloader did not record DCP regions)")
		}
		dartRegs = regs(c.DART)
		base, size := alloc.Region()
		dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), DefaultDARTBus)
		if err != nil {
			return nil, nil, fmt.Errorf("dcp: dart build: %w", err)
		}
		tables = dt
		// Without these the running firmware loses its code and data
		// and the screen its framebuffer the moment the DART switches.
		if err := dt.MapRegions(c.Fixed); err != nil {
			return nil, nil, fmt.Errorf("dcp: %w", err)
		}
		// iBoot locks this DART: then iBoot's own L1 table takes ours.
		mem := func(pa uint64) mmio.Regs { return regs(pa) }
		if err := dart.AttachAny(dartRegs, mem, c.DARTStream, dt); err != nil {
			return nil, nil, fmt.Errorf("dcp: dart attach: %w", err)
		}
		attached = true
		alloc = alloc.Translated(DefaultDARTBus)
	}

	mb := asc.New(regs(c.Mailbox))
	if c.Trace {
		mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
	}
	line := asc.RecvLine(d.Bridge, c.MailboxIRQs, name+" mailbox")
	d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
	// The DART maps godeep's whole DMA window at DefaultDARTBus, so a
	// buffer's device address is its bus address: the IOReport and
	// syslog buffers the firmware asks for at boot (Linux's trace:
	// endpoint 4 wants 4 pages, endpoint 2 wants 3).
	rk := rtkit.New(name, mb, alloc, dma.Bus{})
	rk.SetCrashReader(func(iova uint64, n int) []byte { return readFixed(c.Fixed, regs, iova, n) })
	rk.RetainBuffers() // the firmware outlives a driver that ends
	logf := d.LogQueue()
	rk.SetSyslog(func(l string) { logf("fw: %s", l) })
	d.Proc.Go(func(ctx context.Context) {
		if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
			c.tellCrash(regs)
			d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
		}
	})
	asc.StartCPU(regs(c.CPU))

	wake := func() error {
		ctx, cancel := context.WithTimeout(ctx, BootTimeout)
		defer cancel()
		return rk.Wake(ctx)
	}
	if err = wake(); err != nil {
		d.Logf("firmware silent: %s", c.probe(regs))
		c.tellCrash(regs)
		for _, l := range c.crash(regs).Lines {
			logf("fw: crash: %s", l)
		}
		if (c.Restart || (!c.External && !c.NoRetry)) && ctx.Err() == nil {
			if err = restartCPU(ctx, regs(c.CPU)); err == nil {
				err = wake()
			}
			d.Logf("firmware after a restart of its processor (error: %v): %s", err, c.probe(regs))
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("dcp: firmware: %w (%s)", err, mb.Diag())
	}
	disp = newDisplay(c, d, logf, rk, raw, alloc, regs, tables, dartRegs)
	disp.status = &Status{rk: rk, dart: dartRegs, disp: disp}
	return disp, free, nil
}

// readFixed reads the firmware's own memory (what iBoot left mapped) at one
// of its addresses. Firmware 13.5 names its crash report with a window in
// the upper half: 0x1f000248000 is 0x248000 in its data region (as Linux
// resolves it).
func readFixed(fixed []dart.Region, regs func(uint64) mmio.Regs64, iova uint64, n int) []byte {
	pa, n := fixedAt(fixed, iova&0xffff_ffff, n)
	if n == 0 {
		return nil
	}
	r, b := regs(pa), make([]byte, 0, n)
	for off := 0; off < n; off += 4 {
		b = le.AppendUint32(b, r.Read32(uint64(off)))
	}
	return b
}

// fixedAt is the physical address of a bus address, and how many of n
// bytes follow it in its region, in whole words.
func fixedAt(fixed []dart.Region, bus uint64, n int) (pa uint64, have int) {
	for _, f := range fixed {
		if bus >= f.Bus && bus < f.Bus+f.Size {
			return f.Phys + bus - f.Bus, int(min(uint64(n), f.Bus+f.Size-bus)) &^ 3
		}
	}
	return 0, 0
}
