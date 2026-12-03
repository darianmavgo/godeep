// Package sio drives the Apple Silicon Smart I/O (SIO) DMA coprocessor
// ("apple,t6000-sio" / "apple,sio", sio@39bc00000 on M1 Pro), after Asahi
// Linux's drivers/dma/apple-sio.c.
//
// SIO runs Apple's RTKit firmware behind two DARTs and moves data for
// peripherals (audio, DisplayPort audio, SPI, UART). iBoot leaves its
// firmware in memory but not running; m1n1 records where the firmware
// expects to see it (reserved-memory nodes with iommu-addresses). Bring-up,
// as Linux does it and as recorded on this Mac (testdata/linuxref/
// 20261202-215842-boot/rtkit/sio.boot.trace):
//
//  1. map the firmware's regions in every SIO DART at their fixed bus
//     addresses, beside godeep's DMA window;
//  2. set CPU_CONTROL RUN; the firmware sends HELLO by itself (no wake
//     message first, unlike the SMC, which iBoot leaves running);
//  3. RTKit boot, start endpoint 0x20;
//  4. MsgStart, answered by MsgStarted (data: SIO protocol version);
//  5. every apple,sio-firmware-params key/value as MsgSetup;
//  6. a 4 KB shared buffer: MsgSetup param 1 = its bus address >> 12,
//     param 2 = its size.
//
// DMA transfers (Linux's configure/issue/report with descriptors in the
// shared buffer) are not implemented: nothing in godeep uses SIO yet.
package sio

import (
	"context"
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
	// IOVABase is where godeep's DMA window sits in SIO's bus space, above
	// the firmware's fixed regions (0x30000..0x318000 on M1 Pro).
	IOVABase = 0x1000_0000

	BootTimeout = 3 * time.Second
	CmdTimeout  = 100 * time.Millisecond // Linux's SIO_CALL_TIMEOUT_MS

	ShmemSize = 0x1000
)

// SIO message types (apple-sio.c).
const (
	MsgStart     uint8 = 0x02
	MsgSetup     uint8 = 0x03
	MsgConfigure uint8 = 0x05
	MsgIssue     uint8 = 0x06
	MsgTerminate uint8 = 0x08
	MsgAck       uint8 = 0x65
	MsgNack      uint8 = 0x66
	MsgStarted   uint8 = 0x67 // the reply to MsgStart: data is the protocol version
	MsgReport    uint8 = 0x68
)

// Shared-buffer parameters of MsgSetup.
const (
	ParamShmemPage uint8 = 1 // bus address >> 12
	ParamShmemSize uint8 = 2
)

// ntags: tag 0 is never used, so 1..15.
const ntags = 16

// Msg is one SIO message on endpoint 0x20: data in bits 63:32, param
// 31:24, type 23:16, tag 13:8, and ep 7:0 (a channel, or the high byte of
// a setup key).
type Msg struct {
	EP, Tag, Type, Param uint8
	Data                 uint32
}

// Pack encodes m.
func (m Msg) Pack() uint64 {
	return uint64(m.Data)<<32 | uint64(m.Param)<<24 | uint64(m.Type)<<16 | uint64(m.Tag&0x3f)<<8 | uint64(m.EP)
}

// Unpack decodes a message.
func Unpack(v uint64) Msg {
	return Msg{EP: uint8(v), Tag: uint8(v>>8) & 0x3f, Type: uint8(v >> 16), Param: uint8(v >> 24), Data: uint32(v >> 32)}
}

// SetupMsg is the MsgSetup for an apple,sio-firmware-params key: its low
// byte goes in param, the rest in ep.
func SetupMsg(key, value uint32) Msg {
	return Msg{EP: uint8(key >> 8), Type: MsgSetup, Param: uint8(key), Data: value}
}

// DART is one IOMMU in front of SIO.
type DART struct {
	Base   uint64
	Stream int
}

// Region is a firmware region: physical memory the firmware expects at Bus.
type Region struct {
	Phys, Bus, Size uint64
}

// Param is one apple,sio-firmware-params pair.
type Param struct{ Key, Value uint32 }

// Config is what the board resolves from the device tree.
type Config struct {
	CPU, Mailbox uint64
	DARTs        []DART
	Firmware     []Region
	Params       []Param
	Power        []pmgr.Domain
	MailboxIRQs  []int
	Trace        bool // godeep.rtkittrace: every mailbox message to the kernel log (Device.Logf)
}

// SIO is the published Smart I/O service.
type SIO struct {
	mu    sync.Mutex // one call at a time
	send  func(context.Context, uint64) error
	recv  <-chan uint64
	tag   uint8
	alloc *dma.Allocator
	shmem *dma.Buffer

	rtInfo   func() rtkit.Info
	darts    []mmio.Regs
	version  uint32
	reports  atomic.Uint64
	unknown  atomic.Uint64
	lastWarn atomic.Pointer[string]
}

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
		if alloc == nil {
			return errors.New("sio: no DMA region")
		}
		if len(c.DARTs) == 0 {
			return errors.New("sio: no DART in the device tree")
		}
		// One set of tables for every DART: godeep's DMA window plus the
		// firmware's regions. Without the firmware's, the coprocessor
		// can't fetch its own code once its DART points at our tables.
		base, size := alloc.Region()
		dt, err := dart.Build(alloc, base, size&^(dart.PageSize-1), IOVABase)
		if err != nil {
			return fmt.Errorf("sio: dart build: %w", err)
		}
		defer dt.Free()
		for _, r := range c.Firmware {
			if err := dt.Map(r.Phys, int(r.Size), r.Bus); err != nil {
				return fmt.Errorf("sio: firmware region %#x at bus %#x: %w", r.Phys, r.Bus, err)
			}
		}
		var darts []mmio.Regs
		for _, x := range c.DARTs {
			r := regs(x.Base)
			if err := dart.Attach(r, x.Stream, dt); err != nil {
				return fmt.Errorf("sio: dart %#x: %w", x.Base, err)
			}
			darts = append(darts, r)
		}
		alloc = alloc.Translated(IOVABase)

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
		bctx, cancel := context.WithTimeout(ctx, BootTimeout)
		defer cancel()
		cpu := regs(c.CPU)
		if asc.CPURunning(cpu) {
			// Not how iBoot leaves it on this Mac, but a warm restart
			// of the driver would: ask the running firmware over.
			err = rk.Wake(bctx)
		} else {
			asc.StartCPU(cpu)
			err = rk.Boot(bctx)
		}
		if err != nil {
			return fmt.Errorf("sio: firmware: %w (%s)%s", err, mb.Diag(), dartFaults(darts))
		}
		s, err := Start(bctx, rk, alloc, c.Params)
		if err != nil {
			return fmt.Errorf("%w (%s)%s", err, mb.Diag(), dartFaults(darts))
		}
		defer s.shmem.Free()
		s.darts = darts
		d.Ready(s)
		for { // nothing calls SIO after bring-up: count what it sends
			select {
			case <-ctx.Done():
				return nil
			case v, ok := <-s.recv:
				if !ok {
					return errors.New("sio: endpoint closed")
				}
				if Unpack(v).Type == MsgReport {
					s.reports.Add(1)
				} else {
					s.warn(v)
				}
			}
		}
	}}
}

func dartFaults(darts []mmio.Regs) string {
	var out string
	for i, r := range darts {
		if f := dart.Fault(r); f != "" {
			out += fmt.Sprintf("; DART %d %s", i, f)
		}
	}
	return out
}

// Start opens endpoint 0x20 on booted firmware and runs SIO's own
// bring-up: MsgStart, the firmware parameters, the shared buffer.
func Start(ctx context.Context, rk *rtkit.RTKit, alloc *dma.Allocator, params []Param) (*SIO, error) {
	recv, send, err := rk.Endpoint(ctx, Endpoint)
	if err != nil {
		return nil, err
	}
	s := &SIO{send: send, recv: recv, alloc: alloc, rtInfo: rk.Info}
	r, err := s.call(ctx, Msg{Type: MsgStart})
	if err != nil {
		return nil, fmt.Errorf("sio: start: %w", err)
	}
	s.version = r.Data
	for _, p := range params {
		if _, err := s.call(ctx, SetupMsg(p.Key, p.Value)); err != nil {
			return nil, fmt.Errorf("sio: parameter %#x = %#x: %w", p.Key, p.Value, err)
		}
	}
	if s.shmem, err = alloc.Alloc(ShmemSize, dart.PageSize); err != nil {
		return nil, fmt.Errorf("sio: shared buffer: %w", err)
	}
	if _, err := s.call(ctx, Msg{Type: MsgSetup, Param: ParamShmemPage, Data: uint32(s.shmem.Bus >> 12)}); err != nil {
		s.shmem.Free()
		return nil, fmt.Errorf("sio: shared buffer at %#x: %w", s.shmem.Bus, err)
	}
	if _, err := s.call(ctx, Msg{Type: MsgSetup, Param: ParamShmemSize, Data: ShmemSize}); err != nil {
		s.shmem.Free()
		return nil, fmt.Errorf("sio: shared buffer size: %w", err)
	}
	return s, nil
}

// call sends m with the next tag and waits for its ACK (or, for
// MsgStart, MsgStarted). A NACK is an error. Reports and unknown messages
// that arrive meanwhile are counted.
func (s *SIO) call(ctx context.Context, m Msg) (Msg, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tag = s.tag%(ntags-1) + 1
	m.Tag = s.tag
	ctx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()
	if err := s.send(ctx, m.Pack()); err != nil {
		return Msg{}, err
	}
	for {
		select {
		case v, ok := <-s.recv:
			if !ok {
				return Msg{}, errors.New("sio: endpoint closed")
			}
			r := Unpack(v)
			switch {
			case r.Type == MsgReport:
				s.reports.Add(1)
			case r.Tag != m.Tag:
				s.warn(v)
			case r.Type == MsgAck, r.Type == MsgStarted:
				return r, nil
			case r.Type == MsgNack:
				return r, fmt.Errorf("sio: NACK for %#016x (data %#x)", m.Pack(), r.Data)
			default:
				s.warn(v)
			}
		case <-ctx.Done():
			return Msg{}, fmt.Errorf("sio: %#016x: %w", m.Pack(), ctx.Err())
		}
	}
}

func (s *SIO) warn(v uint64) {
	s.unknown.Add(1)
	w := fmt.Sprintf("unexpected message %#016x", v)
	s.lastWarn.Store(&w)
}

// Version is the SIO protocol version MsgStarted reported.
func (s *SIO) Version() uint32 { return s.version }

// Devices reports SIO status for lsdev.
func (s *SIO) Devices() []string {
	in := s.rtInfo()
	out := []string{fmt.Sprintf("RTKit v%d, SIO protocol v%d, shared buffer at bus %#x; reports %d, unexpected %d",
		in.Version, s.version, s.shmem.Bus, s.reports.Load(), s.unknown.Load())}
	if w := s.lastWarn.Load(); w != nil {
		out = append(out, *w)
	}
	if f := dartFaults(s.darts); f != "" {
		out = append(out, f[2:])
	}
	return out
}
