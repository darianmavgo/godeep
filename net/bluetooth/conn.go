package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

// L2CAP fixed channels on LE.
const (
	cidATT       = 0x0004
	cidSignaling = 0x0005
	cidSMP       = 0x0006
)

// Conn is an LE connection where this host is central.
type Conn struct {
	h      *Host
	Handle uint16
	Peer   Addr
	Own    Addr

	att    chan []byte // ATT responses for the client
	smp    chan []byte // SMP PDUs
	closed chan struct{}

	bredr    bool // a BR/EDR (classic) ACL link, not LE
	inFlight int  // ACL packets the controller holds for us (h.mu)

	mu        sync.Mutex
	reason    byte
	encrypted bool
	interval  uint16 // in 1.25 ms
	rx        []byte // L2CAP PDU being reassembled
	rxWant    int
	notify    map[uint16]func(value []byte)
	attMu     sync.Mutex // one ATT request at a time
	mtu       int
	hid       string        // what HOGP set up, for lsdev
	battery   int           // percent, -1 unknown
	encOn     chan struct{} // closed when encryption comes on

	// BR/EDR: L2CAP channels and HID (l2cap.go, hidp.go)
	chans            map[uint16]*Chan
	sigID            byte
	sigWait          map[byte]chan []byte
	hidCtrl, hidIntr *Chan
	hidIn            func(report []byte)
	hidStarted       bool
	hidUp            chan struct{} // closed when HID reports flow
}

func newConn(h *Host, handle uint16) *Conn {
	return &Conn{
		h:       h,
		Handle:  handle,
		att:     make(chan []byte, 8),
		smp:     make(chan []byte, 8),
		closed:  make(chan struct{}),
		encOn:   make(chan struct{}),
		hidUp:   make(chan struct{}),
		mtu:     23,
		battery: -1,
	}
}

func (c *Conn) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := fmt.Sprintf("%s (%s) handle %#x, interval %.2f ms", c.Peer, c.Peer.TypeName(), c.Handle, float64(c.interval)*1.25)
	if c.bredr {
		s = fmt.Sprintf("%s (BR/EDR) handle %#x", c.Peer, c.Handle)
	}
	if c.encrypted {
		s += ", encrypted"
	}
	if c.hid != "" {
		s += ", " + c.hid
	}
	if c.battery >= 0 {
		s += fmt.Sprintf(", battery %d%%", c.battery)
	}
	return s
}

// Encrypted reports whether the link is encrypted.
func (c *Conn) Encrypted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.encrypted
}

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.closed }

func (c *Conn) closeWith(reason byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.closed:
	default:
		c.reason = reason
		close(c.closed)
		for _, ch := range c.chans {
			ch.dropLocked()
		}
	}
}

// Err is why the connection ended (nil while it's up).
func (c *Conn) Err() error {
	select {
	case <-c.closed:
		c.mu.Lock()
		defer c.mu.Unlock()
		return fmt.Errorf("bluetooth: %s disconnected: %s", c.Peer, statusText(c.reason))
	default:
		return nil
	}
}

// Disconnect ends the connection.
func (c *Conn) Disconnect(ctx context.Context) error {
	p := make([]byte, 3)
	binary.LittleEndian.PutUint16(p, c.Handle)
	p[2] = errRemoteUser
	_, err := c.h.Command(ctx, OpDisconnect, p)
	return err
}

func (h *Host) connComplete(p []byte) {
	// Subevent, status, handle(2), role, peer type, peer(6), then for the
	// enhanced event two more addresses (12), interval(2), ...
	if len(p) < 19 {
		return
	}
	status := p[1]
	if status != 0 {
		return
	}
	enhanced := p[0] == leEnhConnComplete
	c := newConn(h, binary.LittleEndian.Uint16(p[2:])&0x0fff)
	c.Peer.Random = p[5]&1 == 1
	copy(c.Peer.B[:], p[6:12])
	off := 12
	if enhanced {
		off += 12
	}
	if len(p) >= off+2 {
		c.interval = binary.LittleEndian.Uint16(p[off:])
	}
	h.mu.Lock()
	c.Own = h.addr
	h.conns[c.Handle] = c
	h.mu.Unlock()
	h.cfg.Logf("bluetooth: connected to %s (handle %#x)", c.Peer, c.Handle)
}

// connect makes an LE connection to peer, or, with peer nil, to whichever
// device on the controller's accept list advertises first. It waits until
// ctx ends; then it cancels the attempt.
func (h *Host) connect(ctx context.Context, peer *Addr) (*Conn, error) {
	h.initMu.Lock()
	defer h.initMu.Unlock()
	p := make([]byte, 25)
	binary.LittleEndian.PutUint16(p[0:], 0x0060) // scan interval 60 ms
	binary.LittleEndian.PutUint16(p[2:], 0x0030) // window 30 ms
	if peer == nil {
		p[4] = 1 // the accept list
	} else {
		p[5] = peer.typeByte()
		copy(p[6:12], peer.B[:])
	}
	p[12] = 0                                // own address: public
	binary.LittleEndian.PutUint16(p[13:], 6) // interval 7.5 ms
	binary.LittleEndian.PutUint16(p[15:], 9) // .. 11.25 ms
	binary.LittleEndian.PutUint16(p[17:], 44)
	binary.LittleEndian.PutUint16(p[19:], 216) // supervision 2.16 s
	w := h.expect(func(e event) bool {
		return e.code == evLEMeta && len(e.params) >= 2 && (e.params[0] == leConnComplete || e.params[0] == leEnhConnComplete)
	})
	if _, err := h.Command(ctx, OpLECreateConn, p); err != nil {
		h.unexpect(w)
		return nil, err
	}
	e, err := h.wait(ctx, w, 0)
	if err != nil {
		// Cancel; the controller then reports the attempt complete with
		// Unknown Connection, or a connection that raced the cancel.
		w = h.expect(func(e event) bool {
			return e.code == evLEMeta && len(e.params) >= 2 && (e.params[0] == leConnComplete || e.params[0] == leEnhConnComplete)
		})
		cctx, cancel := h.background()
		defer cancel()
		if _, cerr := h.Command(cctx, OpLECreateConnCancel, nil); cerr != nil {
			h.unexpect(w)
			return nil, err
		}
		e2, werr := h.wait(cctx, w, cmdTimeout)
		if werr == nil && e2.params[1] == 0 {
			// it connected after all: hang up
			if c := h.conn(binary.LittleEndian.Uint16(e2.params[2:]) & 0x0fff); c != nil {
				c.Disconnect(cctx)
			}
		}
		return nil, err
	}
	if e.params[1] != 0 {
		return nil, &StatusError{Status: e.params[1]}
	}
	c := h.conn(binary.LittleEndian.Uint16(e.params[2:]) & 0x0fff)
	if c == nil {
		return nil, errors.New("bluetooth: connection vanished")
	}
	return c, nil
}

func (h *Host) conn(handle uint16) *Conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conns[handle]
}

// connTo is the open connection to peer, or nil.
func (h *Host) connTo(peer Addr) *Conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		if c.Peer.B == peer.B {
			return c
		}
	}
	return nil
}

// reassemble collects ACL fragments into an L2CAP PDU; it returns the PDU
// when complete.
func (c *Conn) reassemble(pb uint16, frag []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pb == 1 { // continuing
		if c.rx == nil {
			return nil
		}
		c.rx = append(c.rx, frag...)
	} else {
		if len(frag) < 4 {
			c.rx = nil
			return nil
		}
		c.rxWant = 4 + int(binary.LittleEndian.Uint16(frag))
		c.rx = append([]byte(nil), frag...)
	}
	if len(c.rx) < c.rxWant {
		return nil
	}
	pdu := c.rx[:c.rxWant]
	c.rx = nil
	return pdu
}

// l2cap routes a complete PDU by channel. It runs on the reader.
func (c *Conn) l2cap(pdu []byte) {
	cid := binary.LittleEndian.Uint16(pdu[2:])
	payload := pdu[4:]
	if c.bredr {
		if cid == cidBREDRSignaling {
			c.signalingBREDR(payload)
			return
		}
		c.mu.Lock()
		ch := c.chans[cid]
		c.mu.Unlock()
		if ch == nil {
			return
		}
		if ch.onData != nil {
			ch.onData(payload)
			return
		}
		select {
		case ch.rx <- append([]byte(nil), payload...):
		default:
		}
		return
	}
	switch cid {
	case cidATT:
		c.attIn(payload)
	case cidSMP:
		select {
		case c.smp <- append([]byte(nil), payload...):
		default:
		}
	case cidSignaling:
		c.signaling(payload)
	}
}

// send sends payload on a fixed channel.
func (c *Conn) send(ctx context.Context, cid uint16, payload []byte) error {
	if err := c.Err(); err != nil {
		return err
	}
	pdu := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint16(pdu, uint16(len(payload)))
	binary.LittleEndian.PutUint16(pdu[2:], cid)
	copy(pdu[4:], payload)
	return c.h.sendACL(ctx, c.Handle, pdu)
}

// signaling answers the LE signaling channel: a peripheral's request for
// other connection parameters is accepted (mice ask for a longer interval
// or latency to save battery), anything else is rejected.
func (c *Conn) signaling(p []byte) {
	if len(p) < 4 {
		return
	}
	code, id := p[0], p[1]
	n := int(binary.LittleEndian.Uint16(p[2:]))
	if len(p) < 4+n {
		return
	}
	data := p[4 : 4+n]
	switch code {
	case 0x12: // Connection Parameter Update Request
		if len(data) < 8 {
			return
		}
		params := append([]byte(nil), data[:8]...)
		c.h.later(func(ctx context.Context) {
			c.send(ctx, cidSignaling, []byte{0x13, id, 2, 0, 0, 0}) // accepted
			u := make([]byte, 14)
			binary.LittleEndian.PutUint16(u, c.Handle)
			copy(u[2:10], params) // min, max, latency, timeout
			c.h.Command(ctx, OpLEConnUpdate, u)
		})
	case 0x01, 0x13: // Command Reject, a response: nothing to do
	default:
		c.h.later(func(ctx context.Context) {
			c.send(ctx, cidSignaling, []byte{0x01, id, 2, 0, 0, 0}) // command not understood
		})
	}
}

// Battery is the device's battery level in percent (-1: unknown).
func (c *Conn) Battery() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.battery
}

// Encrypt starts encryption with ltk (ediv and rand 0 for LE Secure
// Connections keys) and waits for the controller to report it on.
func (c *Conn) Encrypt(ctx context.Context, ltk [16]byte, ediv uint16, rand uint64) error {
	p := make([]byte, 28)
	binary.LittleEndian.PutUint16(p, c.Handle)
	binary.LittleEndian.PutUint64(p[2:], rand)
	binary.LittleEndian.PutUint16(p[10:], ediv)
	copy(p[12:], ltk[:])
	w := c.h.expect(func(e event) bool {
		return (e.code == evEncryptionChange || e.code == evEncryptionRefresh) && len(e.params) >= 3 &&
			binary.LittleEndian.Uint16(e.params[1:])&0x0fff == c.Handle
	})
	if _, err := c.h.Command(ctx, OpLEStartEncryption, p); err != nil {
		c.h.unexpect(w)
		return err
	}
	select {
	case <-c.closed:
		c.h.unexpect(w)
		return c.Err()
	default:
	}
	e, err := c.h.wait(ctx, w, 10*time.Second)
	if err != nil {
		return err
	}
	if e.params[0] != 0 {
		return &StatusError{Status: e.params[0]}
	}
	if e.code == evEncryptionChange && (len(e.params) < 4 || e.params[3] == 0) {
		return errors.New("bluetooth: encryption stayed off")
	}
	return nil
}
