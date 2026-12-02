// Package uart drives the Apple Silicon Samsung-derived debug UART
// ("apple,s5l-uart", e.g. serial@39b200000 on M1 Pro), after Linux's
// samsung_tty.c and m1n1's uart.c.
//
// On a standalone Mac the debug UART is wired to Apple's debug-USB pins;
// under m1n1's hypervisor, m1n1 traps accesses to this window and forwards
// them to the dev host as a USB serial port (/dev/ttyACM1).
//
// The driver preserves m1n1's baud rate setup, turns on its power domains
// (when provided), ensures TX/RX are enabled, and either feeds received
// bytes to a console channel (like drivers/arm/pl011) or exposes a net.Conn
// wrapper (Conn) for serial SSH (docs/os/SSHServer.md §2.3).
package uart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
)

// Compatible is the device-tree compatible string for Apple's Samsung UART.
const Compatible = "apple,s5l-uart"

// Register offsets (Apple s5l-uart, 32-bit aligned MMIO).
const (
	ULCON    = 0x00 // line control (0x03 = 8N1)
	UCON     = 0x04 // control
	UFCON    = 0x08 // FIFO control
	UMCON    = 0x0c // modem control
	UTRSTAT  = 0x10 // TX/RX status (interrupt status bits are W1C)
	UERSTAT  = 0x14 // error status
	UFSTAT   = 0x18 // FIFO status
	UMSTAT   = 0x1c // modem status
	UTXH     = 0x20 // transmit holding register
	URXH     = 0x24 // receive holding register
	UBRDIV   = 0x28 // baud rate divisor
	UFRACVAL = 0x2c // fractional baud rate value

	// UCON bits.
	UCON_RX_MASK     = 0x3 << 0
	UCON_RX_IRQ_POLL = 0x1 << 0
	UCON_TX_MASK     = 0x3 << 2
	UCON_TX_IRQ_POLL = 0x1 << 2
	UCON_RX_TOUT_EN  = 1 << 7
	UCON_RX_TOUT_INT = 1 << 11
	UCON_RX_THR_INT  = 1 << 12
	UCON_TX_THR_INT  = 1 << 13

	// UFCON bits.
	UFCON_FIFO_EN     = 1 << 0
	UFCON_RX_FIFO_RST = 1 << 1
	UFCON_TX_FIFO_RST = 1 << 2

	// UTRSTAT bits.
	UTRSTAT_RX_READY     = 1 << 0
	UTRSTAT_TX_BUF_EMPTY = 1 << 1
	UTRSTAT_TX_EMPTY     = 1 << 2
	UTRSTAT_RX_THRESH    = 1 << 4 // W1C
	UTRSTAT_TX_THRESH    = 1 << 5 // W1C
	UTRSTAT_RX_TIMEOUT   = 1 << 9 // W1C

	// UFSTAT bits (Apple s5l-uart layout).
	UFSTAT_RX_CNT_MASK = 0xf
	UFSTAT_TX_CNT_MASK = 0xf << 4
	UFSTAT_RX_FULL     = 1 << 8
	UFSTAT_TX_FULL     = 1 << 9

	// PollInterval is how often RX is polled when no interrupt line is wired.
	PollInterval = 5 * time.Millisecond

	txSpinLimit = 100_000
)

// Config is what the board resolves from the device tree.
type Config struct {
	Power []pmgr.Domain
	In    chan<- byte // optional console input channel
	IRQ   int         // optional AIC interrupt ID (0 = polled)
}

// ConfigFromFDT resolves power domains for an apple,s5l-uart node.
func ConfigFromFDT(n *fdt.Node) (Config, error) {
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return Config{}, err
	}
	return Config{Power: doms}, nil
}

// Port wraps the raw UART register window for low-level TX/RX operations.
type Port struct {
	r mmio.Regs
}

// NewPort wraps r as a Samsung/Apple UART.
func NewPort(r mmio.Regs) *Port { return &Port{r: r} }

// Init ensures RX and TX are enabled in UCON without altering baud rate or
// line settings configured by m1n1.
func (p *Port) Init() {
	ucon := p.r.Read32(UCON)
	want := ucon
	if want&UCON_RX_MASK == 0 {
		want |= UCON_RX_IRQ_POLL
	}
	if want&UCON_TX_MASK == 0 {
		want |= UCON_TX_IRQ_POLL
	}
	if want != ucon {
		p.r.Write32(UCON, want)
	}
}

// TXReady reports whether the transmitter can accept another byte.
func (p *Port) TXReady() bool {
	if p.r.Read32(UFCON)&UFCON_FIFO_EN != 0 {
		return p.r.Read32(UFSTAT)&UFSTAT_TX_FULL == 0
	}
	return p.r.Read32(UTRSTAT)&(UTRSTAT_TX_BUF_EMPTY|UTRSTAT_TX_EMPTY) != 0
}

// HasRX reports whether at least one received byte is waiting.
func (p *Port) HasRX() bool {
	if p.r.Read32(UTRSTAT)&UTRSTAT_RX_READY != 0 {
		return true
	}
	if p.r.Read32(UFCON)&UFCON_FIFO_EN != 0 {
		return p.r.Read32(UFSTAT)&(UFSTAT_RX_FULL|UFSTAT_RX_CNT_MASK) != 0
	}
	return false
}

// PutByte waits up to txSpinLimit polls for TX space and writes b.
// Returns false if the transmitter remained full.
func (p *Port) PutByte(b byte) bool {
	for i := 0; i < txSpinLimit; i++ {
		if p.TXReady() {
			p.r.Write32(UTXH, uint32(b))
			return true
		}
	}
	return false
}

// GetByte reads one byte if available.
func (p *Port) GetByte() (byte, bool) {
	if !p.HasRX() {
		return 0, false
	}
	return byte(p.r.Read32(URXH)), true
}

// Service is the published UART driver service. It implements dev.Lister and
// io.Writer, and can hand out a serial net.Conn via Conn().
type Service struct {
	port *Port
	mode string

	txMu    sync.Mutex
	rxCh    chan byte // used by Conn when no console channel is set
	rxBytes atomic.Uint64
	txBytes atomic.Uint64
	dropped atomic.Uint64
	txFull  atomic.Uint64
}

// Write transmits p over the UART.
func (s *Service) Write(p []byte) (int, error) {
	s.txMu.Lock()
	defer s.txMu.Unlock()
	for i, b := range p {
		if !s.port.PutByte(b) {
			s.txFull.Add(1)
			return i, errors.New("uart: tx timeout")
		}
		s.txBytes.Add(1)
	}
	return len(p), nil
}

// Devices reports status for lsdev.
func (s *Service) Devices() []string {
	return []string{fmt.Sprintf("Apple s5l-uart (%s): rx %d bytes (%d dropped), tx %d bytes",
		s.mode, s.rxBytes.Load(), s.dropped.Load(), s.txBytes.Load())}
}

// Conn returns a net.Conn backed by this UART's TX/RX streams (suitable for
// ssh.NewServerConn over a serial line).
func (s *Service) Conn(ctx context.Context) net.Conn {
	cctx, cancel := context.WithCancel(ctx)
	return &serialConn{svc: s, ctx: cctx, cancel: cancel}
}

// Driver returns the Apple UART driver. Node.Config may be Config, chan<- byte,
// nil (TX + Conn mode only), or an error from board resolution.
func Driver(regs func(base uint64) mmio.Regs) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if len(d.Reg) == 0 {
			return errors.New("uart: no registers")
		}
		var cfg Config
		switch c := d.Config.(type) {
		case Config:
			cfg = c
		case chan<- byte:
			cfg.In = c
		case error:
			return c
		case nil:
		default:
			return fmt.Errorf("uart: unexpected config %T", d.Config)
		}
		for _, p := range cfg.Power {
			if _, err := pmgr.On(ctx, regs(p.Addr)); err != nil {
				return fmt.Errorf("uart: power domain %s: %w", p.Name, err)
			}
		}
		r := regs(d.Reg[0].Base)
		port := NewPort(r)
		port.Init()

		var line *irq.Line
		mode := "polled"
		if cfg.IRQ != 0 && d.Bridge != nil {
			if l, err := d.Bridge.Request(cfg.IRQ, "apple-uart"); err == nil {
				line = l
				defer line.Release()
				mode = fmt.Sprintf("irq %d", cfg.IRQ)
			}
		}

		svc := &Service{
			port: port,
			mode: mode,
			rxCh: make(chan byte, 512),
		}
		out := cfg.In
		if out == nil {
			out = svc.rxCh
		}
		d.Ready(svc)

		drain := func() {
			for port.HasRX() {
				b, ok := port.GetByte()
				if !ok {
					break
				}
				select {
				case out <- b:
					svc.rxBytes.Add(1)
				default:
					svc.dropped.Add(1)
				}
			}
			// Acknowledge W1C RX interrupt flags without read-modify-write.
			if line != nil {
				r.Write32(UTRSTAT, UTRSTAT_RX_THRESH|UTRSTAT_RX_TIMEOUT)
			}
		}

		if line != nil {
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-line.C:
					drain()
					line.Done()
				}
			}
		}

		t := time.NewTicker(PollInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
				drain()
			}
		}
	}}
}

type serialAddr string

func (a serialAddr) Network() string { return "serial" }
func (a serialAddr) String() string  { return string(a) }

// serialConn adapts Service to net.Conn for serial SSH (docs/os/SSHServer.md).
type serialConn struct {
	svc    *Service
	ctx    context.Context
	cancel context.CancelFunc

	dlMu          sync.Mutex
	readDeadline  time.Time
	writeDeadline time.Time
}

func (c *serialConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	c.dlMu.Lock()
	dl := c.readDeadline
	c.dlMu.Unlock()

	var timer <-chan time.Time
	if !dl.IsZero() {
		d := time.Until(dl)
		if d <= 0 {
			return 0, osTimeoutError{}
		}
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}

	select {
	case v := <-c.svc.rxCh:
		b[0] = v
		n := 1
		for n < len(b) {
			select {
			case v := <-c.svc.rxCh:
				b[n] = v
				n++
			default:
				return n, nil
			}
		}
		return n, nil
	case <-timer:
		return 0, osTimeoutError{}
	case <-c.ctx.Done():
		return 0, io.EOF
	}
}

func (c *serialConn) Write(b []byte) (int, error) {
	select {
	case <-c.ctx.Done():
		return 0, net.ErrClosed
	default:
	}
	return c.svc.Write(b)
}

func (c *serialConn) Close() error                       { c.cancel(); return nil }
func (c *serialConn) LocalAddr() net.Addr                { return serialAddr("apple-uart") }
func (c *serialConn) RemoteAddr() net.Addr               { return serialAddr("serial-peer") }
func (c *serialConn) SetDeadline(t time.Time) error      { c.SetReadDeadline(t); return c.SetWriteDeadline(t) }
func (c *serialConn) SetReadDeadline(t time.Time) error  { c.dlMu.Lock(); c.readDeadline = t; c.dlMu.Unlock(); return nil }
func (c *serialConn) SetWriteDeadline(t time.Time) error { c.dlMu.Lock(); c.writeDeadline = t; c.dlMu.Unlock(); return nil }

type osTimeoutError struct{}

func (osTimeoutError) Error() string   { return "uart: i/o timeout" }
func (osTimeoutError) Timeout() bool   { return true }
func (osTimeoutError) Temporary() bool { return true }
