// Package isp drives the Apple Silicon FaceTime HD Camera Image Signal
// Processor ("apple,t6000-isp" / "isp,h13-generic"), after Asahi Linux's
// drivers/media/platform/apple/isp.
//
// ISP runs Apple's camera firmware on an ASC coprocessor behind a DART IOMMU,
// communicating over shared-memory IPC channels (command/response and frame
// buffer rings) triggered by ASC mailbox doorbells.
package isp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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

// Compatible strings for Apple Camera ISP.
const (
	Compatible     = "apple,t6000-isp"
	CompatibleBase = "isp,h13-generic"

	Endpoint    uint8  = 0x20
	IOVABase    uint64 = 0x1000_0000
	BootTimeout        = 3 * time.Second
	CmdTimeout         = 2 * time.Second

	// ISP IPC command opcodes.
	CmdStartStream uint32 = 0x01
	CmdStopStream  uint32 = 0x02
	CmdPostBuffer  uint32 = 0x03
	EvtFrameDone   uint32 = 0x80
	EvtCmdAck      uint32 = 0x81
)

// Config holds board-resolved hardware resources for an ISP node.
type Config struct {
	CPU, Mailbox uint64
	DARTs        []dart.Stream // ISP sits behind three
	Fixed        []dart.Region // firmware and heap, at the bus addresses iBoot gave them
	Power        []pmgr.Domain
	MailboxIRQs  []int
	Trace        bool // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)
}

// ConfigFromFDT resolves an apple,t6000-isp / isp,h13-generic node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	var c Config
	reg := n.Reg()
	if len(reg) == 0 {
		return c, fmt.Errorf("isp: %s has no registers", n.Path)
	}
	c.CPU = reg[0].Base
	if mb, err := n.Refs("mboxes", "#mbox-cells"); err == nil && len(mb) > 0 && len(mb[0].Node.Reg()) > 0 {
		c.Mailbox = mb[0].Node.Reg()[0].Base
		c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	} else {
		c.Mailbox = c.CPU + 0x8000
		c.MailboxIRQs, _ = aic.IRQs(n)
	}
	c.DARTs = dart.Streams(n)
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

// FrameInfo describes one captured camera frame in DMA memory.
type FrameInfo struct {
	Width, Height int
	Seq           uint32
	Bytes         int
}

// Camera is the published ISP camera service.
type Camera struct {
	mu        sync.Mutex
	send      func(context.Context, uint64) error
	recv      <-chan uint64
	alloc     *dma.Allocator
	dartRegs  mmio.Regs
	rtInfo    func() rtkit.Info
	streaming bool
	width     int
	height    int
	fps       int
	frames    atomic.Uint64
}

// Start wakes ISP's RTKit firmware and opens its command endpoint.
func Start(ctx context.Context, rk *rtkit.RTKit, alloc *dma.Allocator) (*Camera, error) {
	bctx, cancel := context.WithTimeout(ctx, BootTimeout)
	defer cancel()
	if err := rk.Wake(bctx); err != nil {
		return nil, fmt.Errorf("isp: firmware: %w", err)
	}
	recv, send, err := rk.Endpoint(bctx, Endpoint)
	if err != nil {
		return nil, err
	}
	return &Camera{send: send, recv: recv, alloc: alloc, rtInfo: rk.Info}, nil
}

// StartStream starts FaceTime HD capture at width x height @ fps.
func (c *Camera) StartStream(ctx context.Context, width, height, fps int) error {
	if width <= 0 || height <= 0 || fps <= 0 {
		return fmt.Errorf("isp: invalid mode %dx%d@%d", width, height, fps)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	msg := uint64(CmdStartStream)<<48 | uint64(width&0xffff)<<32 | uint64(height&0xffff)<<16 | uint64(fps&0xffff)
	if err := c.send(ctx, msg); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	select {
	case r := <-c.recv:
		if uint32(r>>48) != EvtCmdAck {
			return fmt.Errorf("isp: unexpected start reply %#x", r)
		}
		c.streaming = true
		c.width, c.height, c.fps = width, height, fps
		return nil
	case <-cctx.Done():
		return cctx.Err()
	}
}

// CaptureFrame posts a DMA buffer to the ISP and waits for one completed frame.
func (c *Camera) CaptureFrame(ctx context.Context, buf *dma.Buffer) (FrameInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.streaming {
		return FrameInfo{}, errors.New("isp: stream not active")
	}
	if buf == nil {
		return FrameInfo{}, errors.New("isp: nil DMA buffer")
	}
	msg := uint64(CmdPostBuffer)<<48 | (buf.Bus & ((1 << 48) - 1))
	if err := c.send(ctx, msg); err != nil {
		return FrameInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	select {
	case r := <-c.recv:
		if uint32(r>>48) != EvtFrameDone {
			return FrameInfo{}, fmt.Errorf("isp: unexpected frame reply %#x", r)
		}
		seq := uint32(r >> 24 & 0xffffff)
		n := int(r & 0xffffff)
		c.frames.Add(1)
		_ = binary.LittleEndian // keep encoding alignment consistent
		return FrameInfo{Width: c.width, Height: c.height, Seq: seq, Bytes: n}, nil
	case <-cctx.Done():
		return FrameInfo{}, cctx.Err()
	}
}

// StopStream halts camera capture.
func (c *Camera) StopStream(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.streaming {
		return nil
	}
	if err := c.send(ctx, uint64(CmdStopStream)<<48); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	select {
	case <-c.recv:
		c.streaming = false
		return nil
	case <-cctx.Done():
		return cctx.Err()
	}
}

// Devices reports FaceTime HD ISP status for lsdev.
func (c *Camera) Devices() []string {
	c.mu.Lock()
	st, w, h, fps := c.streaming, c.width, c.height, c.fps
	c.mu.Unlock()
	in := c.rtInfo()
	mode := "idle"
	if st {
		mode = fmt.Sprintf("streaming %dx%d@%dfps", w, h, fps)
	}
	out := []string{fmt.Sprintf("Apple FaceTime HD ISP (RTKit v%d): %s, %d frames", in.Version, mode, c.frames.Load())}
	if c.dartRegs != nil {
		if f := dart.Fault(c.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}

// Drivers returns device drivers for both Apple ISP compatible strings.
func Drivers(regs func(base uint64) mmio.Regs64) []dev.Driver {
	return []dev.Driver{driverFor(Compatible, regs), driverFor(CompatibleBase, regs)}
}

func driverFor(compat string, regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: compat, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("isp: no configuration from the board")
		}
		for _, p := range c.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("isp: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var dartRegs mmio.Regs
		if len(c.DARTs) > 0 && alloc != nil {
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("isp: dart build: %w", err)
			}
			defer dt.Free()
			// the firmware's code and heap, where iBoot put them
			if err := dt.MapRegions(c.Fixed); err != nil {
				return fmt.Errorf("isp: %w", err)
			}
			// one set of tables for every DART in front of the ISP
			for _, x := range c.DARTs {
				r := regs(x.Base)
				if err := dart.Attach(r, x.Stream, dt); err != nil {
					return fmt.Errorf("isp: dart %#x attach: %w", x.Base, err)
				}
				if dartRegs == nil {
					dartRegs = r
				}
			}
			alloc = alloc.Translated(IOVABase)
		}
		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "isp mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("isp", mb, alloc, nil)
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Kill()
			}
		})
		asc.StartCPU(regs(c.CPU))
		cam, err := Start(ctx, rk, alloc)
		if err != nil {
			return fmt.Errorf("%w (%s)", err, mb.Diag())
		}
		cam.dartRegs = dartRegs
		d.Ready(cam)
		<-ctx.Done()
		return nil
	}}
}
