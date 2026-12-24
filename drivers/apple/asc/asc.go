// Package asc drives an Apple ASC: a coprocessor (ANS2 for the SSD, the
// SMC, ...) with a CPU control register and a mailbox that carries RTKit
// messages, after m1n1's asc.c. Polled: a goroutine drains the
// coprocessor-to-AP queue every PollFast while messages flow and every
// PollIdle otherwise, until AIC2 interrupts exist.
package asc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/kernel/irq"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// CPU control (the ASC's first register window).
const (
	CPU_CONTROL = 0x44
	CPU_RUN     = 1 << 4
	CPU_STATUS  = 0x48 // idle, stopped, interrupts (asahilinux.org/docs/hw/soc/asc, unconfirmed)
)

// Mailbox registers (the ASC window + 0x8000, or the mailbox node's own).
const (
	A2I_CONTROL = 0x110
	A2I_SEND0   = 0x800
	A2I_SEND1   = 0x808
	I2A_CONTROL = 0x114
	I2A_RECV0   = 0x830
	I2A_RECV1   = 0x838

	CONTROL_FULL  = 1 << 16
	CONTROL_EMPTY = 1 << 17

	// The M3 mailbox (apple,m3-mailbox-v2: ACIO's Cortex-M3) has the same
	// queues at other offsets (Linux's apple_mbox_m3_hw).
	M3_A2I_CONTROL = 0x50
	M3_A2I_SEND0   = 0x60
	M3_A2I_SEND1   = 0x68
	M3_I2A_CONTROL = 0x80
	M3_I2A_RECV0   = 0xa0
	M3_I2A_RECV1   = 0xa8

	PollFast    = time.Millisecond
	PollIdle    = 20 * time.Millisecond
	SendTimeout = 200 * time.Millisecond
)

// CPURunning, StartCPU and StopCPU work on the CPU control window.
func CPURunning(cpu mmio.Regs) bool { return cpu.Read32(CPU_CONTROL)&CPU_RUN != 0 }
func StartCPU(cpu mmio.Regs)        { cpu.Write32(CPU_CONTROL, cpu.Read32(CPU_CONTROL)|CPU_RUN) }
func StopCPU(cpu mmio.Regs)         { cpu.Write32(CPU_CONTROL, cpu.Read32(CPU_CONTROL)&^CPU_RUN) }

// layout is where a mailbox variant keeps its queues.
type layout struct{ a2iControl, a2iSend0, a2iSend1, i2aControl, i2aRecv0, i2aRecv1 uint64 }

var (
	ascLayout = layout{A2I_CONTROL, A2I_SEND0, A2I_SEND1, I2A_CONTROL, I2A_RECV0, I2A_RECV1}
	m3Layout  = layout{M3_A2I_CONTROL, M3_A2I_SEND0, M3_A2I_SEND1, M3_I2A_CONTROL, M3_I2A_RECV0, M3_I2A_RECV1}
)

// Mailbox is an rtkit.Mailbox over the ASC's registers.
type Mailbox struct {
	r    mmio.Regs64
	l    layout
	mu   sync.Mutex // one sender at a time
	recv chan rtkit.Message

	Sent, Received atomic.Uint64
	dead           atomic.Bool // drain found the registers reading 0 (Err)

	tmu   sync.Mutex
	start time.Time
	trace [traceLen]traced // the last messages each way, oldest first once full
	tn    int              // messages traced so far

	stream atomic.Pointer[func(string)] // SetTrace: every message, as it happens
}

// SetTrace sends every message from now on to fn, one line each in
// Trace's format (bootarg godeep.rtkittrace: the drivers pass Device.Logf,
// so the whole exchange reaches dmesg and godeep/log.txt, to compare with
// Linux's: tools/linuxref rtkitdiff). nil stops it. Call it before Run.
func (m *Mailbox) SetTrace(fn func(line string)) {
	if fn == nil {
		m.stream.Store(nil)
		return
	}
	m.stream.Store(&fn)
}

func (t traced) String() string {
	dir := "<"
	if t.out {
		dir = ">"
	}
	return fmt.Sprintf("+%v %s ep %#02x %#016x", t.at.Round(time.Millisecond), dir, t.ep, t.data)
}

// traceLen is how many recent messages Diag shows: enough to see where a
// handshake stopped (HELLO, a few EPMAP pages, power states).
const traceLen = 16

type traced struct {
	at   time.Duration // since the first message
	out  bool          // AP to coprocessor
	ep   uint8
	data uint64
}

func (m *Mailbox) record(out bool, msg rtkit.Message) {
	m.tmu.Lock()
	defer m.tmu.Unlock()
	now := time.Now()
	if m.tn == 0 {
		m.start = now
	}
	t := traced{now.Sub(m.start), out, msg.EP, msg.Data}
	m.trace[m.tn%traceLen] = t
	m.tn++
	if fn := m.stream.Load(); fn != nil {
		(*fn)(t.String()) // under tmu: lines stay in order
	}
}

// Trace returns the last messages, oldest first, one per line:
// "+12ms > ep 0x00 0x0020000000000000" (">" is AP to coprocessor).
func (m *Mailbox) Trace() []string {
	m.tmu.Lock()
	defer m.tmu.Unlock()
	n := min(m.tn, traceLen)
	out := make([]string, 0, n)
	for i := m.tn - n; i < m.tn; i++ {
		out = append(out, m.trace[i%traceLen].String())
	}
	return out
}

var _ rtkit.Mailbox = (*Mailbox)(nil)

// New returns the mailbox; Run must be running for Recv to deliver.
func New(r mmio.Regs64) *Mailbox {
	return &Mailbox{r: r, l: ascLayout, recv: make(chan rtkit.Message, 64)}
}

// NewM3 is New for an M3 mailbox (apple,m3-mailbox-v2), polled: its
// interrupt enables are left as they are.
func NewM3(r mmio.Regs64) *Mailbox {
	return &Mailbox{r: r, l: m3Layout, recv: make(chan rtkit.Message, 64)}
}

// Send waits for room in the AP-to-coprocessor queue and posts m: the
// payload, then the endpoint word, which sends it.
func (m *Mailbox) Send(ctx context.Context, msg rtkit.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	deadline := time.Now().Add(SendTimeout)
	for m.r.Read32(m.l.a2iControl)&CONTROL_FULL != 0 {
		if time.Now().After(deadline) {
			return errors.New("asc: mailbox full")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(10 * time.Microsecond)
	}
	m.r.Write64(m.l.a2iSend0, msg.Data)
	m.r.Write64(m.l.a2iSend1, uint64(msg.EP))
	m.Sent.Add(1)
	m.record(true, msg)
	return nil
}

func (m *Mailbox) Recv() <-chan rtkit.Message { return m.recv }

// Diag describes the mailbox for a failed boot: messages each way, the
// two queues' control registers (bit 16 full, bit 17 empty) and the last
// messages exchanged (Trace), so one photo or log line shows where the
// handshake stopped.
func (m *Mailbox) Diag() string {
	d := fmt.Sprintf("mailbox sent %d, received %d, a2i %#x, i2a %#x",
		m.Sent.Load(), m.Received.Load(), m.r.Read32(m.l.a2iControl), m.r.Read32(m.l.i2aControl))
	if err := m.Err(); err != nil {
		return d + "; " + err.Error()
	}
	if t := m.Trace(); len(t) > 0 {
		d += "; last: " + strings.Join(t, ", ")
	}
	return d
}

// Run drains the coprocessor-to-AP queue until ctx is done: when line
// (the mailbox's recv-not-empty interrupt) fires, or by polling if line is
// nil. With a line it still checks every PollIdle, in case an edge is lost.
func (m *Mailbox) Run(ctx context.Context, line *irq.Line) {
	if line != nil {
		defer line.Release()
		t := time.NewTicker(PollIdle)
		defer t.Stop()
		line.Done() // unmask
		for {
			select {
			case <-ctx.Done():
				return
			case <-line.C:
			case <-t.C:
			}
			if !m.drain(ctx) {
				return
			}
			line.Done()
		}
	}
	idle := 0
	for {
		before := m.Received.Load()
		if !m.drain(ctx) {
			return
		}
		got := m.Received.Load() != before
		wait := PollFast
		if got {
			idle = 0
		} else if idle++; idle > 100 {
			wait = PollIdle
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// RecvLine requests the mailbox's recv-not-empty interrupt (the fourth of
// its "interrupts": send-empty, send-not-empty, recv-empty,
// recv-not-empty) from the board's bridge; nil means poll.
func RecvLine(b *irq.Bridge, irqs []int, name string) *irq.Line {
	if b == nil || len(irqs) < 4 {
		return nil
	}
	l, err := b.Request(irqs[3], name)
	if err != nil {
		return nil
	}
	return l
}

// errDead is a mailbox whose registers read all zeros: a live queue
// always shows its empty or full bit, so these aren't a mailbox (a wrong
// address) or the block is powered off.
var errDead = errors.New("asc: mailbox registers read 0 (not a mailbox at this address, or its power domain is off)")

// drain hands every queued message to Recv; false if ctx ended or the
// mailbox is dead (Err).
func (m *Mailbox) drain(ctx context.Context) bool {
	for {
		ctl := m.r.Read32(m.l.i2aControl)
		if ctl&CONTROL_EMPTY != 0 {
			return true
		}
		d := m.r.Read64(m.l.i2aRecv0)
		ep := uint8(m.r.Read64(m.l.i2aRecv1))
		if ctl == 0 && ep == 0 && d == 0 && m.r.Read32(m.l.a2iControl) == 0 {
			// The 12-04 native boot read 1.7 million of these in 3 s from
			// the ISP (no ASC mailbox there) and starved the only core.
			m.dead.Store(true)
			return false
		}
		msg := rtkit.Message{EP: ep, Data: d}
		m.record(false, msg) // read from the queue: traced even if never delivered
		select {
		case m.recv <- msg:
			m.Received.Add(1)
		case <-ctx.Done():
			return false
		}
	}
}

// Err is non-nil once Run has found the mailbox dead: its registers read
// all zeros.
func (m *Mailbox) Err() error {
	if m.dead.Load() {
		return errDead
	}
	return nil
}

// SendNow posts a message without waiting on other goroutines (for the
// last act before power goes: no locks, no timers). It gives up after
// about a second of a full queue.
func (m *Mailbox) SendNow(msg rtkit.Message) bool {
	for i := 0; m.r.Read32(m.l.a2iControl)&CONTROL_FULL != 0; i++ {
		if i > 1e7 {
			return false
		}
	}
	m.r.Write64(m.l.a2iSend0, msg.Data)
	m.r.Write64(m.l.a2iSend1, uint64(msg.EP))
	return true
}
