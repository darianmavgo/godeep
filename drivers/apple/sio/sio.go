// Package sio drives the Apple Silicon Smart I/O (SIO) DMA coprocessor
// ("apple,t6000-sio" / "apple,sio", e.g. sio@39bc00000 on M1 Pro), after
// Asahi Linux's drivers/dma/apple-sio.c.
//
// SIO runs Apple's RTKit firmware behind a DART IOMMU and provides general
// peripheral DMA channels (audio, DisplayPort, SPI, UART). Applications open
// a channel, configure its peripheral parameters, and issue DMA transfers
// whose descriptors live in DART-mapped DMA memory.
package sio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// Compatible strings for Apple SIO.
const (
	Compatible     = "apple,t6000-sio"
	CompatibleBase = "apple,sio"

	Endpoint = 0x20
	IOVABase = 0x1000_0000

	BootTimeout = 3 * time.Second
	CmdTimeout  = 500 * time.Millisecond
)

// SIO RTKit protocol message types (Asahi Linux drivers/dma/apple-sio.c).
const (
	MsgGetParam   uint8 = 2
	MsgSetParam   uint8 = 3
	MsgStart      uint8 = 5
	MsgSetup      uint8 = 6
	MsgConfigure  uint8 = 7
	MsgIssue      uint8 = 8
	MsgTerminate  uint8 = 9
	MsgComplete   uint8 = 10
	MsgAck        uint8 = 101
	MsgNack       uint8 = 102
	MsgAsyncError uint8 = 103
)

// Well-known SIO parameter IDs.
const (
	ParamNChan   uint8 = 0x0d
	ParamFIFO    uint8 = 0x10
	ParamTimeout uint8 = 0x11
	ParamLimit   uint8 = 0x12
	ParamDepth   uint8 = 0x13
)

// PackMsg encodes a 64-bit SIO RTKit message.
func PackMsg(typ, ch, tag, param uint8, data uint32) uint64 {
	return uint64(typ) | uint64(ch)<<8 | uint64(tag)<<16 | uint64(param)<<24 | uint64(data)<<32
}

// UnpackMsg decodes a 64-bit SIO RTKit message.
func UnpackMsg(v uint64) (typ, ch, tag, param uint8, data uint32) {
	return uint8(v), uint8(v >> 8), uint8(v >> 16), uint8(v >> 24), uint32(v >> 32)
}

// Config is what the board resolves from the device tree.
type Config struct {
	CPU, Mailbox uint64
	DART         uint64
	DARTStream   int
	Power        []pmgr.Domain
	MailboxIRQs  []int
	Trace        bool // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)
}

// Completion reports the result of an issued DMA transfer on a channel.
type Completion struct {
	Channel uint8
	Tag     uint8
	Bytes   uint32
	Err     error
}

// ChannelConfig holds per-channel peripheral FIFO configuration.
type ChannelConfig struct {
	FIFO    uint32
	Timeout uint32
	Limit   uint32
	Depth   uint32
}

// SIO is the published Smart I/O DMA controller service.
type SIO struct {
	mu       sync.Mutex
	send     func(context.Context, uint64) error
	recv     <-chan uint64
	replies  chan uint64
	pumping  atomic.Bool
	alloc    *dma.Allocator
	rtInfo   func() rtkit.Info
	dartRegs mmio.Regs

	tag      uint8
	nchan    int
	chMu     sync.Mutex
	chans    map[uint8]chan Completion
	issued   atomic.Uint64
	finished atomic.Uint64
	errs     atomic.Uint64
}

// Drivers returns device drivers for both t6000 and generic Apple SIO strings.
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
			return errors.New("sio: no configuration from the board")
		}
		for _, p := range c.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("sio: power domain %s: %w", p.Name, err)
			}
		}
		alloc := d.DMA
		var dartRegs mmio.Regs
		if c.DART != 0 && alloc != nil {
			dartRegs = regs(c.DART)
			base, size := alloc.Region()
			dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
			if err != nil {
				return fmt.Errorf("sio: dart build: %w", err)
			}
			defer dt.Free()
			if err := dart.Attach(dartRegs, c.DARTStream, dt); err != nil {
				return fmt.Errorf("sio: dart attach: %w", err)
			}
			alloc = alloc.Translated(IOVABase)
		}
		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "sio mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("sio", mb, alloc, nil)
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Kill()
			}
		})
		asc.StartCPU(regs(c.CPU))
		s, err := Start(ctx, rk, alloc)
		if err != nil {
			return fmt.Errorf("%w (%s)", err, mb.Diag())
		}
		s.dartRegs = dartRegs
		s.pumping.Store(true)
		d.Proc.Go(s.Pump)
		d.Ready(s)
		<-ctx.Done()
		return nil
	}}
}

// Start wakes SIO's RTKit firmware, opens Endpoint 0x20, starts SIO, and
// queries the channel count.
func Start(ctx context.Context, rk *rtkit.RTKit, alloc *dma.Allocator) (*SIO, error) {
	bctx, cancel := context.WithTimeout(ctx, BootTimeout)
	defer cancel()
	if err := rk.Wake(bctx); err != nil {
		return nil, fmt.Errorf("sio: firmware: %w", err)
	}
	recv, send, err := rk.Endpoint(bctx, Endpoint)
	if err != nil {
		return nil, err
	}
	s := &SIO{
		send:    send,
		recv:    recv,
		replies: make(chan uint64, 16),
		alloc:   alloc,
		rtInfo:  rk.Info,
		chans:   make(map[uint8]chan Completion),
	}
	if _, err := s.rpc(bctx, MsgStart, 0, 0, 0); err != nil {
		return nil, fmt.Errorf("sio: start: %w", err)
	}
	if n, err := s.GetParam(bctx, 0, ParamNChan); err == nil && n > 0 && n <= 128 {
		s.nchan = int(n)
	}
	return s, nil
}

// Pump routes incoming RTKit messages to waiting RPCs or channel completion queues.
func (s *SIO) Pump(ctx context.Context) {
	s.pumping.Store(true)
	for {
		select {
		case <-ctx.Done():
			return
		case v, ok := <-s.recv:
			if !ok {
				return
			}
			typ, ch, tag, _, data := UnpackMsg(v)
			switch typ {
			case MsgComplete:
				s.finished.Add(1)
				s.deliver(Completion{Channel: ch, Tag: tag, Bytes: data})
			case MsgAsyncError:
				s.errs.Add(1)
				s.deliver(Completion{Channel: ch, Tag: tag, Err: fmt.Errorf("sio: ch %d async error %#x", ch, data)})
			default:
				select {
				case s.replies <- v:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

func (s *SIO) deliver(c Completion) {
	s.chMu.Lock()
	ch := s.chans[c.Channel]
	s.chMu.Unlock()
	if ch != nil {
		select {
		case ch <- c:
		default:
		}
	}
}

func (s *SIO) rpc(ctx context.Context, typ, ch, param uint8, data uint32) (uint32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tag++
	tag := s.tag
	ctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	if err := s.send(ctx, PackMsg(typ, ch, tag, param, data)); err != nil {
		return 0, err
	}
	in := s.recv
	if s.pumping.Load() {
		in = s.replies
	}
	for {
		select {
		case v := <-in:
			rtyp, rch, rtag, _, rdata := UnpackMsg(v)
			if rtyp == MsgComplete {
				s.finished.Add(1)
				s.deliver(Completion{Channel: rch, Tag: rtag, Bytes: rdata})
				continue
			}
			if rtyp == MsgAsyncError {
				s.errs.Add(1)
				s.deliver(Completion{Channel: rch, Tag: rtag, Err: fmt.Errorf("sio: ch %d async error %#x", rch, rdata)})
				continue
			}
			if rtag != tag {
				continue
			}
			if rtyp == MsgNack {
				return 0, fmt.Errorf("sio: nack on msg %d ch %d (code %#x)", typ, ch, rdata)
			}
			if rtyp == MsgAck {
				return rdata, nil
			}
		case <-ctx.Done():
			return 0, fmt.Errorf("sio: msg %d ch %d: %w", typ, ch, ctx.Err())
		}
	}
}

// GetParam reads a global or per-channel firmware parameter.
func (s *SIO) GetParam(ctx context.Context, ch, param uint8) (uint32, error) {
	return s.rpc(ctx, MsgGetParam, ch, param, 0)
}

// SetParam writes a per-channel firmware parameter.
func (s *SIO) SetParam(ctx context.Context, ch, param uint8, val uint32) error {
	_, err := s.rpc(ctx, MsgSetParam, ch, param, val)
	return err
}

// OpenChannel initializes an SIO DMA channel, configures its parameters, and
// returns its completion notification channel.
func (s *SIO) OpenChannel(ctx context.Context, ch uint8, cfg ChannelConfig) (<-chan Completion, error) {
	c := make(chan Completion, 16)
	s.chMu.Lock()
	s.chans[ch] = c
	s.chMu.Unlock()
	if _, err := s.rpc(ctx, MsgSetup, ch, 0, 0); err != nil {
		return nil, err
	}
	if cfg.FIFO != 0 {
		if err := s.SetParam(ctx, ch, ParamFIFO, cfg.FIFO); err != nil {
			return nil, err
		}
	}
	if cfg.Timeout != 0 {
		if err := s.SetParam(ctx, ch, ParamTimeout, cfg.Timeout); err != nil {
			return nil, err
		}
	}
	if cfg.Limit != 0 {
		if err := s.SetParam(ctx, ch, ParamLimit, cfg.Limit); err != nil {
			return nil, err
		}
	}
	if cfg.Depth != 0 {
		if err := s.SetParam(ctx, ch, ParamDepth, cfg.Depth); err != nil {
			return nil, err
		}
	}
	if _, err := s.rpc(ctx, MsgConfigure, ch, 0, 0); err != nil {
		return nil, err
	}
	return c, nil
}

// Issue submits a DMA transfer on ch for buf (length n bytes, mapped at buf.Bus).
// Returns the descriptor buffer (which the caller frees after completion) and
// the firmware transfer tag.
func (s *SIO) Issue(ctx context.Context, ch uint8, buf *dma.Buffer, n uint32) (*dma.Buffer, error) {
	if s.alloc == nil {
		return nil, errors.New("sio: no DMA allocator")
	}
	desc, err := s.alloc.Alloc(64, 64)
	if err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint64(desc.Bytes[0:], buf.Bus)
	binary.LittleEndian.PutUint32(desc.Bytes[8:], n)
	if _, err := s.rpc(ctx, MsgIssue, ch, 0, uint32(desc.Bus)); err != nil {
		desc.Free()
		return nil, err
	}
	s.issued.Add(1)
	return desc, nil
}

// Terminate aborts any active transfers on channel ch.
func (s *SIO) Terminate(ctx context.Context, ch uint8) error {
	_, err := s.rpc(ctx, MsgTerminate, ch, 0, 0)
	return err
}

// Channels returns the channel count reported by firmware.
func (s *SIO) Channels() int { return s.nchan }

// Devices reports SIO status for lsdev.
func (s *SIO) Devices() []string {
	in := s.rtInfo()
	out := []string{
		fmt.Sprintf("RTKit v%d, %d DMA channels; issued %d, completed %d, errors %d",
			in.Version, s.nchan, s.issued.Load(), s.finished.Load(), s.errs.Load()),
	}
	if s.dartRegs != nil {
		if f := dart.Fault(s.dartRegs); f != "" {
			out = append(out, "DART fault: "+f)
		}
	}
	return out
}
