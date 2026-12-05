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
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// CompatibleBase is the generic Apple Silicon DCP compatible string.
const (
	CompatibleBase = "apple,dcp"
	DefaultDARTBus = 0x2000_0000
	BootTimeout    = 3 * time.Second
)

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
	return c, nil
}

// Devices reports DCP status for lsdev.
func (d *DCP) Devices() []string {
	out := []string{
		fmt.Sprintf("Apple DCP %dx%d, %d planes, swaps %d",
			d.cfg.Mode.X, d.cfg.Mode.Y, d.cfg.MaxPlanes, d.swapSeq.Load()),
	}
	if d.cfg.DARTRegs != nil {
		if f := dart.Fault(d.cfg.DARTRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// epMailbox bridges a single RTKit application endpoint to rtkit.Mailbox.
type epMailbox struct {
	ep   uint8
	send func(context.Context, uint64) error
	recv chan rtkit.Message
}

func (m *epMailbox) Send(ctx context.Context, msg rtkit.Message) error {
	return m.send(ctx, msg.Data)
}

func (m *epMailbox) Recv() <-chan rtkit.Message { return m.recv }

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
		for _, p := range c.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("dcp: power domain %s: %w", p.Name, err)
			}
		}

		alloc := d.DMA
		var dartRegs mmio.Regs
		if c.DART != 0 {
			dartRegs = regs(c.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), DefaultDARTBus)
			if err != nil {
				return fmt.Errorf("dcp: dart build: %w", err)
			}
			defer dt.Free()
			// Without these the running firmware loses its code and data
			// and the screen its framebuffer the moment the DART switches.
			if err := dt.MapRegions(c.Fixed); err != nil {
				return fmt.Errorf("dcp: %w", err)
			}
			// iBoot locks this DART: then iBoot's own L1 table takes ours.
			mem := func(pa uint64) mmio.Regs { return regs(pa) }
			if err := dart.AttachAny(dartRegs, mem, c.DARTStream, dt); err != nil {
				return fmt.Errorf("dcp: dart attach: %w", err)
			}
			alloc = alloc.Translated(DefaultDARTBus)
		}

		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "dcp mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("dcp", mb, alloc, nil)
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
			}
		})
		asc.StartCPU(regs(c.CPU))

		bctx, cancel := context.WithTimeout(ctx, BootTimeout)
		err := rk.Wake(bctx)
		if err != nil {
			cancel()
			return fmt.Errorf("dcp: firmware: %w (%s)", err, mb.Diag())
		}
		epRecv, epSend, err := rk.Endpoint(bctx, DefaultDisplayEP)
		cancel()
		if err != nil {
			return fmt.Errorf("dcp: endpoint: %w", err)
		}

		bridge := &epMailbox{ep: DefaultDisplayEP, send: epSend, recv: make(chan rtkit.Message, 16)}
		d.Proc.Go(func(ctx context.Context) {
			for {
				select {
				case <-ctx.Done():
					return
				case v, ok := <-epRecv:
					if !ok {
						return
					}
					select {
					case bridge.recv <- rtkit.Message{EP: DefaultDisplayEP, Data: v}:
					case <-ctx.Done():
						return
					}
				}
			}
		})

		drv, err := New(Config{
			Mode:       c.Mode,
			MaxPlanes:  DefaultMaxPlanes,
			DisplayEP:  DefaultDisplayEP,
			DARTRegs:   dartRegs,
			DARTStream: c.DARTStream,
			DARTBus:    DefaultDARTBus,
		}, bridge, alloc, nil)
		if err != nil {
			return err
		}
		defer drv.Close()

		d.Ready(drv)
		_ = drv.Run(ctx)
		return nil
	}}
}
