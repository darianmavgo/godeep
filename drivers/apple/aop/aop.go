// Package aop drives the Always-On Processor of Apple Silicon Macs
// ("apple,t6000-aop"), after Asahi Linux's drivers/soc/apple/aop.rs: the
// coprocessor that owns the built-in microphones and the light, lid-angle
// and motion sensors.
//
// Bring-up, as recorded from Linux on this Mac (testdata/linuxref/
// 20261202-215842-boot/rtkit/aop.boot.trace):
//
//  1. map godeep's DMA window in the AOP's DART, with the firmware's
//     regions if the boot loader lists them;
//  2. patch the firmware's boot arguments in its memory (SRAM);
//  3. set CPU_CONTROL RUN, send the RTKit wake message, boot RTKit;
//  4. start endpoints 0x20..0x2e, each an AFK ring-buffer link (afk.go);
//  5. the firmware announces its services ("las", "als", "accel",
//     "aop-audio", ...), each a channel of an endpoint.
//
// After that a sensor sends reports by itself, or once its report interval
// is set. One goroutine (run) owns every endpoint's buffers and pointers;
// Call hands it requests.
package aop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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
	Compatible = "apple,t6000-aop"

	firstEndpoint = 0x20
	lastEndpoint  = 0x2e

	// IOVABase is where godeep's DMA window sits in the AOP's bus space,
	// above the firmware (0x20000..0x30000 on M1 Pro).
	IOVABase = 0x1000_0000

	BootTimeout = 5 * time.Second
	CallTimeout = 2 * time.Second

	// in SRAM: where the boot arguments are and how long
	bootargsOffset = 0x22c
	bootargsSize   = 0x230

	maxCalls = 8 // in flight on one endpoint, as Linux
)

// bootArgs are Linux's values for the t6000. "nCal" keeps the firmware's
// own value, as Aurora's newer driver does for this chip: on the M2, 0
// keeps the firmware from announcing its motion sensors.
var bootArgs = map[uint32]uint64{
	fourcc("EC0p"): 0x020000,
	fourcc("alig"): 64,
	fourcc("AOPt"): 0,
}

// Service is one the firmware announced.
type Service struct {
	Name     string
	Endpoint uint8
	Channel  uint32
}

// Report is the last data a service sent by itself.
type Report struct {
	Count uint64
	At    time.Time
	Data  []byte
}

// AOP is the published service.
type AOP struct {
	calls  chan *call
	rtInfo func() rtkit.Info
	darts  []mmio.Regs
	logf   func(string, ...any)
	// message kinds logged as unknown; run's goroutine only
	unknown map[[3]int]bool

	mu       sync.Mutex
	services []Service
	reports  map[Service]Report
	notes    []string
	changed  chan struct{} // closed and replaced when services change
}

type call struct {
	svc     Service
	subtype uint16
	data    []byte
	reply   chan result // buffered: the owner never waits
}

type result struct {
	code uint32
	data []byte
	err  error
}

// endpoint is the owner goroutine's state for one AFK link.
type endpoint struct {
	id      uint8
	send    func(context.Context, uint64) error
	buf     *dma.Buffer
	rx, tx  ring
	haveRX  bool
	haveTX  bool
	started bool
	seq     uint16
	pending [maxCalls]*call // by tag-1
	dead    error
}

type inbound struct {
	ep *endpoint
	v  uint64
}

// Driver serves apple,t6000-aop. The board passes a Config.
func Driver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("aop: no configuration from the board")
		}
		if d.DMA == nil {
			return errors.New("aop: no DMA region")
		}
		if len(c.DARTs) == 0 {
			return errors.New("aop: no DART in the device tree")
		}
		base, size := d.DMA.Region()
		dt, err := dart.Build(d.DMA, base, size&^(dart.PageSize-1), IOVABase)
		if err != nil {
			return fmt.Errorf("aop: dart: %w", err)
		}
		if err := dt.MapRegions(c.Firmware); err != nil {
			dt.Free()
			return fmt.Errorf("aop: %w", err)
		}
		for _, r := range c.Skipped {
			d.Logf("not mapped (past the DART's 36 bits, as on Linux): %#x+%#x", r.Bus, r.Size)
		}
		cpu := regs(c.CPU)
		// Deferred calls run last to first: the firmware is stopped before
		// its tables and buffers go away, since it writes sensor reports
		// into them on its own.
		defer dt.Free()
		a := &AOP{calls: make(chan *call), logf: d.Logf, reports: map[Service]Report{}, unknown: map[[3]int]bool{}, changed: make(chan struct{})}
		for _, x := range c.DARTs {
			r := regs(x.Base)
			if err := dart.Attach(r, x.Stream, dt); err != nil {
				return fmt.Errorf("aop: dart %#x: %w", x.Base, err)
			}
			a.darts = append(a.darts, r)
		}
		defer asc.StopCPU(cpu)
		alloc := d.DMA.Translated(IOVABase)

		if asc.CPURunning(cpu) {
			d.Logf("firmware already running: boot arguments left alone")
		} else if err := patchSRAM(regs(c.SRAM), c.SRAMSize, d.Logf); err != nil {
			return err
		}

		mb := asc.New(regs(c.Mailbox))
		if c.Trace {
			mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
		}
		line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "aop mailbox")
		d.Proc.Go(func(ctx context.Context) { mb.Run(ctx, line) })
		rk := rtkit.New("aop", mb, alloc, dma.Bus{})
		rk.SetSyslog(func(l string) { d.Logf("fw: %s", l) })
		d.Proc.Go(func(ctx context.Context) {
			if err := rk.Run(ctx); err != nil && ctx.Err() == nil {
				d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
			}
		})
		a.rtInfo = rk.Info

		bctx, cancel := context.WithTimeout(ctx, BootTimeout)
		defer cancel()
		asc.StartCPU(cpu)
		if err := rk.Wake(bctx); err != nil {
			return fmt.Errorf("aop: firmware: %w (%s)%s", err, mb.Diag(), a.faults())
		}

		in := make(chan inbound, 64)
		var eps []*endpoint
		defer func() {
			asc.StopCPU(cpu)
			for _, ep := range eps {
				if ep.buf != nil {
					ep.buf.Free()
				}
			}
		}()
		for _, id := range rk.Info().Endpoints {
			if id < firstEndpoint || id > lastEndpoint {
				continue
			}
			recv, send, err := rk.Endpoint(bctx, id)
			if err != nil {
				return fmt.Errorf("aop: endpoint %#x: %w", id, err)
			}
			ep := &endpoint{id: id, send: send}
			eps = append(eps, ep)
			d.Proc.Go(func(ctx context.Context) {
				for {
					select {
					case v, ok := <-recv:
						if !ok {
							return
						}
						select {
						case in <- inbound{ep, v}:
						case <-ctx.Done():
							return
						}
					case <-ctx.Done():
						return
					}
				}
			})
			if err := send(bctx, message(opInit, 0)); err != nil {
				return fmt.Errorf("aop: endpoint %#x: %w", id, err)
			}
		}
		if len(eps) == 0 {
			return fmt.Errorf("aop: the firmware has no endpoint in %#x..%#x", firstEndpoint, lastEndpoint)
		}
		d.Proc.Go(func(ctx context.Context) { a.sensors(ctx, c) })
		d.Ready(a)
		return a.run(ctx, in, eps, alloc)
	}}
}

// patchSRAM changes the firmware's boot arguments where they lie, writing
// only the words that differ.
func patchSRAM(sram mmio.Regs, size uint64, logf func(string, ...any)) error {
	off, n := uint64(sram.Read32(bootargsOffset)), uint64(sram.Read32(bootargsSize))
	if n == 0 || n > 0x10000 || off+n > size {
		return fmt.Errorf("aop: implausible boot arguments: %#x bytes at %#x of %#x", n, off, size)
	}
	lo, hi := off&^3, (off+n+3)&^3
	raw := make([]byte, hi-lo)
	for i := range len(raw) / 4 {
		le.PutUint32(raw[4*i:], sram.Read32(lo+uint64(4*i)))
	}
	old := slices.Clone(raw)
	found, err := patchArgs(raw[off-lo:off-lo+n], bootArgs)
	if err != nil {
		return err
	}
	for i := 0; i < len(raw); i += 4 {
		if v := le.Uint32(raw[i:]); v != le.Uint32(old[i:]) {
			sram.Write32(lo+uint64(i), v)
		}
	}
	logf("boot arguments: %#x bytes at %#x, %d of %d keys set", n, off, len(found), len(bootArgs))
	return nil
}

func (a *AOP) faults() string {
	var out string
	for i, r := range a.darts {
		if f := dart.Fault(r); f != "" {
			out += fmt.Sprintf("; DART %d %s", i, f)
		}
	}
	return out
}

// run owns the endpoints until ctx ends. A protocol error stops only its
// endpoint.
func (a *AOP) run(ctx context.Context, in <-chan inbound, eps []*endpoint, alloc *dma.Allocator) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-in:
			if m.ep.dead != nil {
				continue
			}
			if err := a.handle(ctx, m.ep, m.v, alloc); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				m.ep.fail(err)
				a.note("endpoint %#x stopped: %v%s", m.ep.id, err, a.faults())
			}
		case c := <-a.calls:
			i := slices.IndexFunc(eps, func(e *endpoint) bool { return e.id == c.svc.Endpoint })
			if i < 0 {
				c.reply <- result{err: fmt.Errorf("aop: no endpoint %#x", c.svc.Endpoint)}
			} else if err := eps[i].call(ctx, c); err != nil {
				c.reply <- result{err: err}
			}
		}
	}
}

func (a *AOP) note(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	a.logf("%s", s)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.notes = append(a.notes, s); len(a.notes) > 16 {
		a.notes = a.notes[1:]
	}
}

func (e *endpoint) fail(err error) {
	e.dead = err
	for i, c := range e.pending {
		if c != nil {
			c.reply <- result{err: err}
			e.pending[i] = nil
		}
	}
}

func (a *AOP) handle(ctx context.Context, e *endpoint, v uint64, alloc *dma.Allocator) error {
	switch op := opcode(v); op {
	case opInit:
		return e.send(ctx, message(opInitAck, 0))
	case opGetBuf:
		if e.buf != nil {
			return errors.New("a second buffer request")
		}
		b, err := alloc.Alloc(bufSize(v), dart.PageSize)
		if err != nil {
			return err
		}
		clear(b.Bytes)
		e.buf = b
		return e.send(ctx, message(opGetBufAck, b.Bus))
	case opInitTX, opInitRX:
		if e.buf == nil {
			return errors.New("ring before its buffer")
		}
		off, total := ringPlace(v)
		if off+4 > len(e.buf.Bytes) {
			return fmt.Errorf("ring at %#x of %#x", off, len(e.buf.Bytes))
		}
		r, err := newRing(off, total, int(e.buf.Load32(off)), len(e.buf.Bytes))
		if err != nil {
			return err
		}
		if op == opInitTX {
			e.tx, e.haveTX = r, true
		} else {
			e.rx, e.haveRX = r, true
		}
		if e.haveTX && e.haveRX && !e.started {
			e.started = true
			return e.send(ctx, message(opStart, 0))
		}
	case opRecv:
		if !e.haveRX {
			return errors.New("data before its ring")
		}
		return a.receive(e)
	case opStartAck, opInitUnknown, opShutdownAck:
	default:
		a.note("endpoint %#x: unknown message %#016x", e.id, v)
	}
	return nil
}

// receive empties e's receive ring.
func (a *AOP) receive(e *endpoint) error {
	data := e.buf.Bytes[e.rx.data() : e.rx.data()+e.rx.size]
	rptr := int(e.buf.Load32(e.rx.rptr()))
	for rptr != int(e.buf.Load32(e.rx.wptr())) {
		f, next, err := e.rx.next(data, rptr)
		if err != nil {
			return err
		}
		rptr = next
		e.buf.Store32(e.rx.rptr(), uint32(rptr))
		m, err := decodeEPIC(f.body)
		if err != nil {
			return err
		}
		a.message(e, f.channel, m)
	}
	return nil
}

func (a *AOP) message(e *endpoint, channel uint32, m epic) {
	switch {
	case m.category == catReport && m.subtype == subAnnounce:
		name, ch, err := decodeAnnounce(m.data)
		if err != nil {
			a.note("endpoint %#x: %v", e.id, err)
			return
		}
		a.mu.Lock()
		a.services = append(a.services, Service{Name: name, Endpoint: e.id, Channel: ch})
		close(a.changed)
		a.changed = make(chan struct{})
		a.mu.Unlock()
		a.logf("service %q: endpoint %#x channel %d", name, e.id, ch)
	case m.category == catReport && (m.subtype == subHIDReport || m.subtype == subGyroReport || m.subtype == subAccelReport):
		a.report(e.id, channel, m.data)
	case m.category == catReply && (m.subtype == subRetcode || m.subtype == subRetPayload || m.subtype == subString):
		i := int(m.tag) - 1
		if i < 0 || i >= maxCalls || e.pending[i] == nil || len(m.data) < 4 {
			a.note("endpoint %#x: reply with tag %d, %d bytes: nobody asked", e.id, m.tag, len(m.data))
			return
		}
		e.pending[i].reply <- result{code: le.Uint32(m.data), data: m.data[4:]}
		e.pending[i] = nil
	default:
		// once per kind: a sensor sends 50 a second
		if k := [3]int{int(e.id), int(m.category), int(m.subtype)}; a.unknown[k] {
			return
		} else {
			a.unknown[k] = true
		}
		a.note("endpoint %#x channel %d: category %#x subtype %#x, %d bytes", e.id, channel, m.category, m.subtype, len(m.data))
	}
}

func (a *AOP) report(ep uint8, channel uint32, data []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Service{Endpoint: ep, Channel: channel}
	for _, x := range a.services {
		if x.Endpoint == ep && x.Channel == channel {
			s = x
		}
	}
	a.reports[s] = Report{Count: a.reports[s].Count + 1, At: time.Now(), Data: data}
}

// call sends c on e; its reply arrives in message.
func (e *endpoint) call(ctx context.Context, c *call) error {
	if e.dead != nil {
		return e.dead
	}
	if !e.started {
		return fmt.Errorf("aop: endpoint %#x has no rings yet", e.id)
	}
	tag := slices.Index(e.pending[:], nil)
	if tag < 0 {
		return fmt.Errorf("aop: %d calls in flight on endpoint %#x", maxCalls, e.id)
	}
	m := epic{seq: e.seq, category: catNotify, subtype: c.subtype, tag: uint16(tag + 1), data: c.data}
	data := e.buf.Bytes[e.tx.data() : e.tx.data()+e.tx.size]
	w, err := e.tx.put(data, int(e.buf.Load32(e.tx.rptr())), int(e.buf.Load32(e.tx.wptr())), frame{channel: c.svc.Channel, body: m.encode()})
	if err != nil {
		return err
	}
	e.buf.Store32(e.tx.wptr(), uint32(w))
	e.seq++
	e.pending[tag] = c
	if err := e.send(ctx, message(opSend, uint64(w))); err != nil {
		e.pending[tag] = nil
		return err
	}
	return nil
}

// Call asks a service something and waits for its answer: the firmware's
// return code (0: done) and any data.
func (a *AOP) Call(ctx context.Context, s Service, subtype uint16, data []byte) (code uint32, reply []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	c := &call{svc: s, subtype: subtype, data: data, reply: make(chan result, 1)}
	select {
	case a.calls <- c:
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
	select {
	case r := <-c.reply:
		return r.code, r.data, r.err
	case <-ctx.Done():
		return 0, nil, fmt.Errorf("aop: %s: no answer to %#x: %w", s.Name, subtype, ctx.Err())
	}
}

func property(tag uint32, value []byte) []byte {
	b := make([]byte, 8, 8+len(value))
	le.PutUint32(b[4:], tag)
	return append(b, value...)
}

// GetProperty and SetProperty are the sensors' properties (aop_als.rs).
func (a *AOP) GetProperty(ctx context.Context, s Service, tag uint32) (uint32, []byte, error) {
	return a.Call(ctx, s, subGetProperty, property(tag, nil))
}

func (a *AOP) SetProperty(ctx context.Context, s Service, tag uint32, value []byte) (uint32, error) {
	code, _, err := a.Call(ctx, s, subSetProperty, property(tag, value))
	return code, err
}

// Find waits for a service by name.
func (a *AOP) Find(ctx context.Context, name string) (Service, error) {
	for {
		a.mu.Lock()
		for _, s := range a.services {
			if s.Name == name {
				a.mu.Unlock()
				return s, nil
			}
		}
		ch := a.changed
		a.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return Service{}, fmt.Errorf("aop: no service %q: %w", name, ctx.Err())
		}
	}
}

// Services lists what the firmware announced so far.
func (a *AOP) Services() []Service {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.services)
}

// Last is the service's newest report.
func (a *AOP) Last(name string) (Report, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for s, r := range a.reports {
		if s.Name == name {
			return r, true
		}
	}
	return Report{}, false
}

const (
	propInterval = 0   // microseconds between reports
	propName     = 0xf // the chip's name
)

func cstring(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// lidAngle decodes a "las" report: degrees in byte 1.
func lidAngle(d []byte) (int, bool) {
	if len(d) < 2 {
		return 0, false
	}
	return int(d[1]), true
}

// lux decodes an "als" report of the VD6286 ("Redbird"), this Mac's sensor.
func lux(d []byte) (float64, bool) {
	const at = 0x28
	if len(d) < at+4 {
		return 0, false
	}
	v := float64(math.Float32frombits(le.Uint32(d[at:])))
	return v, !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

// LidAngle is the lid's opening angle in degrees.
func (a *AOP) LidAngle() (int, bool) {
	r, ok := a.Last("las")
	if !ok {
		return 0, false
	}
	return lidAngle(r.Data)
}

// Lux is the ambient light.
func (a *AOP) Lux() (float64, bool) {
	r, ok := a.Last("als")
	if !ok {
		return 0, false
	}
	return lux(r.Data)
}

// Devices is lsdev's view.
func (a *AOP) Devices() []string {
	in := a.rtInfo()
	out := []string{fmt.Sprintf("RTKit v%d, endpoints %#x", in.Version, in.Endpoints)}
	if v, ok := a.LidAngle(); ok {
		out = append(out, fmt.Sprintf("lid angle %d°", v))
	}
	if v, ok := a.Lux(); ok {
		out = append(out, fmt.Sprintf("light %.1f lux", v))
	}
	if v, ok := a.Acceleration(); ok {
		out = append(out, fmt.Sprintf("acceleration %.2f m/s² (%.2f %.2f %.2f)", length(v), v[0], v[1], v[2]))
	}
	if v, ok := a.Rotation(); ok {
		out = append(out, fmt.Sprintf("rotation %.3f rad/s (%.3f %.3f %.3f)", length(v), v[0], v[1], v[2]))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.services {
		l := fmt.Sprintf("%s: endpoint %#x channel %d", s.Name, s.Endpoint, s.Channel)
		if r, ok := a.reports[s]; ok {
			l += fmt.Sprintf(", %d reports, last %s ago: % x", r.Count, time.Since(r.At).Round(time.Millisecond), r.Data[:min(len(r.Data), 64)])
		}
		out = append(out, l)
	}
	out = append(out, a.notes...)
	if f := a.faults(); f != "" {
		out = append(out, f[2:])
	}
	return out
}

// SelfTest (dev.SelfTester, selftest TestAOP) passes when the firmware has
// announced its services and the sensors' live reports make sense: an angle
// a lid can have, light, gravity, and next to no rotation.
func (a *AOP) SelfTest(ctx context.Context) (string, error) {
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := a.Find(fctx, "las"); err != nil {
		return "", fmt.Errorf("%w\n%s", err, strings.Join(a.Devices(), "\n"))
	}
	for {
		v, ok := a.LidAngle()
		if ok && v > 0 && v <= 180 {
			break
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-fctx.Done():
			return "", fmt.Errorf("no plausible lid angle (%d°, reported %v)\n%s", v, ok, strings.Join(a.Devices(), "\n"))
		}
	}
	var err error
	for until := time.Now().Add(sensorsFirstWait); ; {
		if err = a.checkSensors(); err == nil || time.Now().After(until) || ctx.Err() != nil {
			break
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	if err != nil {
		return "", fmt.Errorf("%w\n%s", err, strings.Join(a.Devices(), "\n"))
	}
	return strings.Join(a.Devices(), "\n"), nil
}
