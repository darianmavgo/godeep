package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"godeep/kernel/input"
)

// Config sets up a Host.
type Config struct {
	Transport Transport
	// Go starts a goroutine accounted to the driver's process (its
	// Proc.Go); false if it couldn't.
	Go func(fn func(ctx context.Context)) bool
	// Setup runs before HCI Reset: vendor commands (the BCM4387's calibration and regulatory
	// data, its address from the device tree). nil: none.
	Setup func(ctx context.Context, h *Host) error
	// Logf reports what happens (the kernel log); nil: nothing.
	Logf func(format string, args ...any)
	// Name is what lsdev shows for the controller ("BCM4387", "hci0").
	Name string
}

// cmdTimeout bounds every HCI command; the BCM4387's slowest (calibration
// chunks) answer within milliseconds.
const cmdTimeout = 5 * time.Second

// Host is one controller's Bluetooth host. Run drives it; the other
// methods may be called from any goroutine while Run runs.
type Host struct {
	cfg Config
	run context.Context // Run's; set before anything else starts

	cmdMu sync.Mutex // one HCI command at a time

	mu        sync.Mutex
	waiters   []*waiter
	conns     map[uint16]*Conn
	addr      Addr
	version   string
	le, bredr *pool         // the controller's ACL buffers (the same pool if LE shares BR/EDR's)
	aclWake   chan struct{} // closed and replaced when credits return
	state     string
	err       error
	adv       map[Addr]*Adv
	advCh     chan struct{} // closed and replaced when h.adv updates
	scanning  int           // Scan calls running
	bonds     map[Addr]*Bond
	store     BondStore
	mice      map[Addr]*hidSource // stable per device across reconnects
	work      chan func(ctx context.Context)
	hold      int           // Pair/Connect calls keeping autoconnect off the initiator
	holdDone  chan struct{} // closed when hold drops to 0
	initMu    sync.Mutex    // one LE Create Connection at a time
	cancelIni context.CancelFunc
	resolving string                    // the bonds in the controller's resolving list ("" none)
	classic   bool                      // BR/EDR is on (initBREDR)
	bpair     map[[6]byte]*bredrPairing // classic pairings in progress
	paging    map[[6]byte]int           // classic devices createConn is paging
	stats     struct{ evts, acl, aclOut, dropped int }

	powerMu sync.Mutex       // one SetPower at a time
	off     bool             // turned off by the person
	offHold func()           // lets autoconnect go on
	parked  map[[6]byte]bool // disconnected by the person: not autoconnected
}

// NewHost makes a host for cfg's transport; Run starts it.
func NewHost(cfg Config) *Host {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.Name == "" {
		cfg.Name = "hci"
	}
	return &Host{
		cfg:     cfg,
		conns:   map[uint16]*Conn{},
		adv:     map[Addr]*Adv{},
		bonds:   map[Addr]*Bond{},
		mice:    map[Addr]*hidSource{},
		bpair:   map[[6]byte]*bredrPairing{},
		paging:  map[[6]byte]int{},
		aclWake: make(chan struct{}),
		advCh:   make(chan struct{}),
		work:    make(chan func(context.Context), 64),
		state:   "starting",
	}
}

type waiter struct {
	match func(event) bool
	c     chan event
}

// Run reads the controller, initializes it, then keeps bonded devices
// connected until ctx ends or the transport fails.
func (h *Host) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	h.mu.Lock()
	h.run = ctx
	h.mu.Unlock()
	rxErr := make(chan error, 1)
	if !h.cfg.Go(func(context.Context) { rxErr <- h.readLoop(ctx) }) {
		return errors.New("bluetooth: can't start the reader")
	}
	if !h.cfg.Go(func(context.Context) { h.workLoop(ctx) }) {
		return errors.New("bluetooth: can't start the worker")
	}
	if err := h.init(ctx); err != nil {
		h.setState("failed: "+err.Error(), err)
		return err
	}
	h.setState("ready", nil)
	if !h.cfg.Go(func(context.Context) { h.keeper(ctx) }) {
		return errors.New("bluetooth: can't start autoconnect")
	}
	select {
	case err := <-rxErr:
		h.setState("stopped: "+err.Error(), err)
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Host) setState(s string, err error) {
	h.mu.Lock()
	h.state, h.err = s, err
	h.mu.Unlock()
	h.cfg.Logf("bluetooth: %s", s)
}

// readLoop is the only reader of the transport. It never sends (a send can
// wait for credits only it can return): replies that need sending go to
// the worker.
func (h *Host) readLoop(ctx context.Context) error {
	for {
		pkt, err := h.cfg.Transport.Recv(ctx)
		if err != nil {
			h.mu.Lock()
			for _, c := range h.conns {
				c.closeWith(errLocalHost)
			}
			h.conns = map[uint16]*Conn{}
			h.mu.Unlock()
			return err
		}
		if len(pkt) == 0 {
			continue
		}
		switch pkt[0] {
		case PktEvent:
			e, err := parseEvent(pkt)
			if err != nil {
				h.cfg.Logf("bluetooth: %v", err)
				continue
			}
			h.handleEvent(e)
		case PktACL:
			h.handleACL(pkt[1:])
		}
	}
}

// workLoop runs what the reader hands over, in order.
func (h *Host) workLoop(ctx context.Context) {
	for {
		select {
		case fn := <-h.work:
			fn(ctx)
		case <-ctx.Done():
			return
		}
	}
}

// later queues fn for the worker; when the queue is full it's dropped
// (counted), never blocking the reader.
func (h *Host) later(fn func(ctx context.Context)) {
	select {
	case h.work <- fn:
	default:
		h.mu.Lock()
		h.stats.dropped++
		h.mu.Unlock()
	}
}

func (h *Host) handleEvent(e event) {
	h.mu.Lock()
	h.stats.evts++
	h.mu.Unlock()
	switch e.code {
	case evNumCompleted:
		h.numCompleted(e.params)
	case evDisconnComplete:
		if len(e.params) >= 4 && e.params[0] == 0 {
			handle := binary.LittleEndian.Uint16(e.params[1:]) & 0x0fff
			h.mu.Lock()
			c := h.dropConnLocked(handle)
			h.mu.Unlock()
			if c != nil {
				c.closeWith(e.params[3])
				h.cfg.Logf("bluetooth: %s disconnected (%s)", c.Peer, statusText(e.params[3]))
			}
		}
	case evEncryptionChange, evEncryptionRefresh:
		if len(e.params) >= 3 {
			handle := binary.LittleEndian.Uint16(e.params[1:]) & 0x0fff
			on := e.params[0] == 0 && (e.code == evEncryptionRefresh || len(e.params) >= 4 && e.params[3] != 0)
			h.mu.Lock()
			if c := h.conns[handle]; c != nil {
				c.mu.Lock()
				c.encrypted = on
				if on {
					select {
					case <-c.encOn:
					default:
						close(c.encOn)
					}
				}
				c.mu.Unlock()
			}
			h.mu.Unlock()
		}
	case evHardwareError:
		h.cfg.Logf("bluetooth: controller hardware error %x", e.params)
	case evInquiryResult, evInquiryResultRSSI, evExtInquiryResult, evConnRequest, evConnComplete,
		evLinkKeyRequest, evIOCapRequest, evIOCapResponse, evUserConfirmRequest, evUserPasskeyRequest,
		evUserPasskeyNotify, evPINCodeRequest, evSimplePairingDone, evLinkKeyNotify:
		h.classicEvent(e)
	case evLEMeta:
		if len(e.params) > 0 {
			switch e.params[0] {
			case leAdvReport:
				h.advReports(e.params[1:])
			case leConnComplete, leEnhConnComplete:
				h.connComplete(e.params)
			}
		}
	}
	h.mu.Lock()
	for i, w := range h.waiters {
		if w.match(e) {
			h.waiters = append(h.waiters[:i], h.waiters[i+1:]...)
			w.c <- e
			break
		}
	}
	h.mu.Unlock()
}

// expect registers interest in the next event match accepts. Register
// before sending what causes it.
func (h *Host) expect(match func(event) bool) *waiter {
	w := &waiter{match: match, c: make(chan event, 1)}
	h.mu.Lock()
	h.waiters = append(h.waiters, w)
	h.mu.Unlock()
	return w
}

func (h *Host) unexpect(w *waiter) {
	h.mu.Lock()
	for i, x := range h.waiters {
		if x == w {
			h.waiters = append(h.waiters[:i], h.waiters[i+1:]...)
			break
		}
	}
	h.mu.Unlock()
}

func (h *Host) wait(ctx context.Context, w *waiter, timeout time.Duration) (event, error) {
	return h.waitOr(ctx, w, timeout, nil)
}

// waitOr is wait that also gives up when stop closes.
func (h *Host) waitOr(ctx context.Context, w *waiter, timeout time.Duration, stop <-chan struct{}) (event, error) {
	var tc <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		tc = t.C
	}
	select {
	case e := <-w.c:
		return e, nil
	case <-tc:
		h.unexpect(w)
		return event{}, errors.New("bluetooth: no answer from the controller")
	case <-stop:
		h.unexpect(w)
		return event{}, errors.New("bluetooth: stopped waiting")
	case <-ctx.Done():
		h.unexpect(w)
		return event{}, ctx.Err()
	}
}

// Command sends one HCI command and returns its Command Complete
// parameters after the status byte, or, for commands answered by Command
// Status, nil once the controller accepted it. A non-zero status is a
// *StatusError.
func (h *Host) Command(ctx context.Context, op uint16, params []byte) ([]byte, error) {
	h.cmdMu.Lock()
	defer h.cmdMu.Unlock()
	w := h.expect(func(e event) bool {
		o, _, ok := e.commandReply()
		return ok && o == op
	})
	if err := h.cfg.Transport.Send(ctx, command(op, params)); err != nil {
		h.unexpect(w)
		return nil, err
	}
	e, err := h.wait(ctx, w, cmdTimeout)
	if err != nil {
		return nil, fmt.Errorf("hci: command %#04x: %w", op, err)
	}
	_, ret, _ := e.commandReply()
	if e.code == evCommandStatus {
		if ret[0] != 0 {
			return nil, &StatusError{Op: op, Status: ret[0]}
		}
		return nil, nil
	}
	if len(ret) > 0 && ret[0] != 0 {
		return nil, &StatusError{Op: op, Status: ret[0]}
	}
	if len(ret) == 0 {
		return nil, nil
	}
	return ret[1:], nil
}

// init resets the controller and sets it up for LE central use.
func (h *Host) init(ctx context.Context) error {
	// Vendor setup first, as Linux runs a driver's setup before HCI Reset
	// (the BCM4387's calibration and address survive the reset).
	if h.cfg.Setup != nil {
		if err := h.cfg.Setup(ctx, h); err != nil {
			return err
		}
	}
	if _, err := h.Command(ctx, OpReset, nil); err != nil {
		return fmt.Errorf("reset: %w", err)
	}
	if v, err := h.Command(ctx, OpReadLocalVersion, nil); err == nil && len(v) >= 8 {
		h.mu.Lock()
		h.version = fmt.Sprintf("HCI %d.%d, LMP %d, manufacturer %d", v[0], binary.LittleEndian.Uint16(v[1:]), v[3], binary.LittleEndian.Uint16(v[4:]))
		h.mu.Unlock()
	}
	a, err := h.Command(ctx, OpReadBDAddr, nil)
	if err != nil {
		return fmt.Errorf("read address: %w", err)
	}
	if len(a) >= 6 {
		h.mu.Lock()
		copy(h.addr.B[:], a)
		h.mu.Unlock()
	}
	// Disconnection, Encryption Change, Hardware Error, Encryption Key
	// Refresh, LE Meta.
	mask := uint64(1)<<4 | 1<<7 | 1<<15 | 1<<47 | 1<<61
	if _, err := h.Command(ctx, OpSetEventMask, le64(mask)); err != nil {
		return fmt.Errorf("event mask: %w", err)
	}
	// LE: Connection Complete, Advertising Report, Connection Update
	// Complete, Read Remote Features Complete, Enhanced Connection Complete
	// (which carries the identity address of a peer the controller
	// resolved from its private address).
	if _, err := h.Command(ctx, OpLESetEventMask, le64(0x0f|1<<9)); err != nil {
		return fmt.Errorf("LE event mask: %w", err)
	}
	// A dual-mode controller runs LE for a host that says it supports it.
	h.Command(ctx, OpWriteLEHostSupport, []byte{1, 0})
	b, err := h.Command(ctx, OpLEReadBufferSize, nil)
	if err != nil {
		return fmt.Errorf("LE buffer size: %w", err)
	}
	n, count := 0, 0
	if len(b) >= 3 {
		n, count = int(binary.LittleEndian.Uint16(b)), int(b[2])
	}
	shared := n == 0 || count == 0
	if shared { // LE shares the BR/EDR buffers
		b, err := h.Command(ctx, OpReadBufferSize, nil)
		if err != nil || len(b) < 7 {
			return fmt.Errorf("buffer size: %v", err)
		}
		n, count = int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[3:]))
	}
	h.mu.Lock()
	h.le = &pool{size: n, credit: count}
	h.bredr = h.le
	h.mu.Unlock()
	h.cfg.Logf("bluetooth: %s at %s, %s; LE ACL %d x %d bytes", h.cfg.Name, h.Address(), h.version, count, n)
	if err := h.initBREDR(ctx, shared); err != nil {
		h.cfg.Logf("bluetooth: no BR/EDR (classic) support: %v", err)
	}
	return nil
}

// pool is a set of the controller's ACL buffers: one credit per packet
// in flight. h.mu guards it.
type pool struct {
	size, credit int
}

func le64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

// Address is the controller's public address.
func (h *Host) Address() Addr {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.addr
}

func (h *Host) numCompleted(p []byte) {
	if len(p) < 1 {
		return
	}
	n := int(p[0])
	if len(p) < 1+4*n {
		return
	}
	h.mu.Lock()
	for i := 0; i < n; i++ {
		handle := binary.LittleEndian.Uint16(p[1+4*i:]) & 0x0fff
		done := int(binary.LittleEndian.Uint16(p[1+4*i+2:]))
		if c := h.conns[handle]; c != nil {
			done = min(done, c.inFlight) // a gone connection's were reclaimed
			c.inFlight -= done
			h.poolOf(c).credit += done
		}
	}
	close(h.aclWake)
	h.aclWake = make(chan struct{})
	h.mu.Unlock()
}

// sendACL sends one L2CAP PDU on handle, in controller-sized fragments,
// waiting for buffer credits.
func (h *Host) sendACL(ctx context.Context, handle uint16, pdu []byte) error {
	first := true
	for first || len(pdu) > 0 {
		h.mu.Lock()
		c := h.conns[handle]
		if c == nil {
			h.mu.Unlock()
			return fmt.Errorf("bluetooth: connection %#x is gone", handle)
		}
		pl := h.poolOf(c)
		for pl.credit == 0 {
			wake := h.aclWake
			h.mu.Unlock()
			select {
			case <-wake:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
				return errors.New("bluetooth: controller returned no ACL buffers")
			}
			h.mu.Lock()
			if h.conns[handle] != c {
				h.mu.Unlock()
				return fmt.Errorf("bluetooth: connection %#x is gone", handle)
			}
		}
		pl.credit--
		c.inFlight++
		max := pl.size
		h.stats.aclOut++
		h.mu.Unlock()
		n := len(pdu)
		if n > max {
			n = max
		}
		pb := uint16(0x0000) // first non-flushable (LE)
		if c.bredr {
			pb = 0x2000 // first automatically flushable (BR/EDR)
		}
		if !first {
			pb = 0x1000 // continuing
		}
		p := make([]byte, 5+n)
		p[0] = PktACL
		binary.LittleEndian.PutUint16(p[1:], handle|pb)
		binary.LittleEndian.PutUint16(p[3:], uint16(n))
		copy(p[5:], pdu[:n])
		if err := h.cfg.Transport.Send(ctx, p); err != nil {
			return err
		}
		pdu = pdu[n:]
		first = false
	}
	return nil
}

func (h *Host) handleACL(p []byte) {
	if len(p) < 4 {
		return
	}
	hdr := binary.LittleEndian.Uint16(p)
	handle, pb := hdr&0x0fff, hdr>>12&3
	n := int(binary.LittleEndian.Uint16(p[2:]))
	if len(p) < 4+n {
		return
	}
	h.mu.Lock()
	h.stats.acl++
	c := h.conns[handle]
	h.mu.Unlock()
	if c == nil {
		return
	}
	if pdu := c.reassemble(pb, p[4:4+n]); pdu != nil {
		c.l2cap(pdu)
	}
}

// poolOf is the buffer pool c's packets use. h.mu held.
func (h *Host) poolOf(c *Conn) *pool {
	if c.bredr {
		return h.bredr
	}
	return h.le
}

// dropConn forgets a connection, giving back the buffers its packets held
// (the controller frees them on disconnection). h.mu held.
func (h *Host) dropConnLocked(handle uint16) *Conn {
	c := h.conns[handle]
	if c == nil {
		return nil
	}
	delete(h.conns, handle)
	h.poolOf(c).credit += c.inFlight
	c.inFlight = 0
	close(h.aclWake)
	h.aclWake = make(chan struct{})
	return c
}

// Devices is the controller's lsdev line and one line per connection.
func (h *Host) Devices() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	line := fmt.Sprintf("Bluetooth %s %s: %s", h.cfg.Name, h.addr, h.state)
	if h.version != "" {
		line += "; " + h.version
	}
	line += fmt.Sprintf("; %d bonded, %d connected; events %d, ACL in %d out %d", len(h.bonds), len(h.conns), h.stats.evts, h.stats.acl, h.stats.aclOut)
	if h.stats.dropped > 0 {
		line += fmt.Sprintf(", %d dropped", h.stats.dropped)
	}
	if s, ok := h.cfg.Transport.(fmt.Stringer); ok {
		line += "; " + s.String()
	}
	lines := []string{line}
	var cs []*Conn
	for _, c := range h.conns {
		cs = append(cs, c)
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Handle < cs[j].Handle })
	for _, c := range cs {
		lines = append(lines, "  "+c.String())
	}
	return lines
}

// InputSources are the HID devices (mice) this host has ever connected,
// so inputd subscribes once and keeps the source across reconnects.
func (h *Host) InputSources() []input.Source {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []input.Source
	for _, m := range h.mice {
		out = append(out, m)
	}
	return out
}

// ConnSnap is one connection as the tray shows it. Battery is -1 when the
// device has not reported a level.
type ConnSnap struct {
	Addr    string
	Name    string
	Battery int
}

// DeviceSnap is a paired device. Battery is -1 when it isn't known.
type DeviceSnap struct {
	Addr, Name string
	Connected  bool
	Battery    int
}

// HostSnap is a copy of the host for the tray. Taking it does not send a
// command to the controller. Status remains the text the bt command prints.
type HostSnap struct {
	State string
	Off   bool
	Bonds []string
	Devs  []DeviceSnap // the paired devices, connected ones first
	Conns []ConnSnap
}

// Snapshot copies the host's state, bonds, and connections.
func (h *Host) Snapshot() HostSnap {
	h.mu.Lock()
	snap := HostSnap{State: h.state, Off: h.off}
	for a, b := range h.bonds {
		if b == nil {
			continue
		}
		d := DeviceSnap{Addr: b.Addr, Name: b.Name, Battery: -1}
		for _, c := range h.conns {
			if c != nil && c.Peer.B == a.B {
				d.Connected, d.Battery = true, c.Battery()
			}
		}
		snap.Devs = append(snap.Devs, d)
		if b.Name != "" {
			snap.Bonds = append(snap.Bonds, b.Name)
		} else if b.Addr != "" {
			snap.Bonds = append(snap.Bonds, b.Addr)
		}
	}
	type named struct {
		c    *Conn
		name string
	}
	var cs []named
	for _, c := range h.conns {
		if c == nil {
			continue
		}
		name := c.Peer.String()
		if b := h.bonds[c.Peer]; b != nil && b.Name != "" {
			name = b.Name
		}
		cs = append(cs, named{c, name})
	}
	h.mu.Unlock()
	sort.Strings(snap.Bonds)
	sort.Slice(snap.Devs, func(i, j int) bool {
		a, b := snap.Devs[i], snap.Devs[j]
		if a.Connected != b.Connected {
			return a.Connected
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Addr < b.Addr
	})
	sort.Slice(cs, func(i, j int) bool { return cs[i].c.Handle < cs[j].c.Handle })
	for _, p := range cs {
		snap.Conns = append(snap.Conns, ConnSnap{Addr: p.c.Peer.String(), Name: p.name, Battery: p.c.Battery()})
	}
	return snap
}

// Name is the controller's display name ("BCM4387", "hci0").
func (h *Host) Name() string { return h.cfg.Name }

// AdvNotify returns a channel closed the next time a scan records an
// advertising or inquiry report.
func (h *Host) AdvNotify() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.advCh == nil {
		h.advCh = make(chan struct{})
	}
	return h.advCh
}

// advChangedLocked wakes anyone waiting on AdvNotify. h.mu held.
func (h *Host) advChangedLocked() {
	if h.advCh != nil {
		close(h.advCh)
	}
	h.advCh = make(chan struct{})
}

// Status describes the host for the bt command.
func (h *Host) Status() string {
	var b strings.Builder
	for _, l := range h.Devices() {
		b.WriteString(l + "\n")
	}
	h.mu.Lock()
	var bonds []*Bond
	up := map[string]bool{}
	for _, bd := range h.bonds {
		bonds = append(bonds, bd)
	}
	for _, c := range h.conns {
		up[c.Peer.String()] = true
	}
	h.mu.Unlock()
	sort.Slice(bonds, func(i, j int) bool { return bonds[i].Addr < bonds[j].Addr })
	for _, bd := range bonds {
		note := ""
		if !bd.Classic() && !up[strings.ToUpper(bd.Addr)] {
			note = " (move it to connect)"
		}
		fmt.Fprintf(&b, "bonded: %s %s %s%s\n", bd.Addr, bd.AddrType, bd.Name, note)
	}
	return b.String()
}

// background is for cleanup that must outlive a caller's cancelled ctx
// (cancelling a connection attempt) but not the host.
func (h *Host) background() (context.Context, context.CancelFunc) {
	h.mu.Lock()
	base := h.run
	h.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, cmdTimeout)
}
