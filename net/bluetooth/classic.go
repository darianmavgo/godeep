package bluetooth

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// BR/EDR ("classic") Bluetooth: inquiry, ACL connections, Secure Simple
// Pairing and link keys. Classic HID devices (Apple's Magic Keyboard, game
// controllers, most keyboards and mice older than LE) need it. The L2CAP
// channels, SDP and HID over them are in l2cap.go, sdp.go and hidp.go.

// BR/EDR events.
const (
	evInquiryComplete    = 0x01
	evInquiryResult      = 0x02
	evConnComplete       = 0x03
	evConnRequest        = 0x04
	evAuthComplete       = 0x06
	evPINCodeRequest     = 0x16
	evLinkKeyRequest     = 0x17
	evLinkKeyNotify      = 0x18
	evInquiryResultRSSI  = 0x22
	evExtInquiryResult   = 0x2f
	evIOCapRequest       = 0x31
	evIOCapResponse      = 0x32
	evUserConfirmRequest = 0x33
	evUserPasskeyRequest = 0x34
	evSimplePairingDone  = 0x36
	evUserPasskeyNotify  = 0x3b
)

// BR/EDR commands.
const (
	OpInquiry             = 0x0401
	OpInquiryCancel       = 0x0402
	OpCreateConn          = 0x0405
	OpAcceptConn          = 0x0409
	OpRejectConn          = 0x040a
	OpLinkKeyReply        = 0x040b
	OpLinkKeyNegReply     = 0x040c
	OpPINCodeReply        = 0x040d
	OpPINCodeNegReply     = 0x040e
	OpAuthRequested       = 0x0411
	OpSetConnEncryption   = 0x0413
	OpIOCapReply          = 0x042b
	OpUserConfirmReply    = 0x042c
	OpUserConfirmNegReply = 0x042d
	OpUserPasskeyReply    = 0x042e
	OpUserPasskeyNegReply = 0x042f
	OpIOCapNegReply       = 0x0434
	OpWriteLocalName      = 0x0c13
	OpWriteScanEnable     = 0x0c1a
	OpWriteClassOfDevice  = 0x0c24
	OpWriteInquiryMode    = 0x0c45
	OpWriteSSPMode        = 0x0c56
	OpWriteSCHostSupport  = 0x0c7a
	OpReadLocalFeatures   = 0x1003
)

// eventMask is HCI Set Event Mask's value for these event codes (bit n is
// event n+1).
func eventMask(codes ...byte) uint64 {
	var m uint64
	for _, c := range codes {
		m |= 1 << (c - 1)
	}
	return m
}

// initBREDR turns on what classic devices need: Secure Simple Pairing,
// the events, page scan (bonded devices connect to us; a keyboard does
// when a key is pressed) and the BR/EDR buffers. shared: LE uses the
// BR/EDR buffers (the pool is already read).
func (h *Host) initBREDR(ctx context.Context, shared bool) error {
	f, err := h.Command(ctx, OpReadLocalFeatures, nil)
	if err != nil {
		return err
	}
	if len(f) >= 5 && f[4]&(1<<5) != 0 {
		return errors.New("the controller is LE only")
	}
	mask := eventMask(evDisconnComplete, evEncryptionChange, evHardwareError, evEncryptionRefresh, evLEMeta,
		evInquiryComplete, evInquiryResult, evConnComplete, evConnRequest, evAuthComplete,
		evPINCodeRequest, evLinkKeyRequest, evLinkKeyNotify, evInquiryResultRSSI, evExtInquiryResult,
		evIOCapRequest, evIOCapResponse, evUserConfirmRequest, evUserPasskeyRequest, evSimplePairingDone,
		evUserPasskeyNotify)
	if _, err := h.Command(ctx, OpSetEventMask, le64(mask)); err != nil {
		return fmt.Errorf("event mask: %w", err)
	}
	if _, err := h.Command(ctx, OpWriteSSPMode, []byte{1}); err != nil {
		return fmt.Errorf("simple pairing: %w", err)
	}
	h.Command(ctx, OpWriteSCHostSupport, []byte{1})                // P-256 link keys where both can
	h.Command(ctx, OpWriteInquiryMode, []byte{2})                  // extended results: names
	h.Command(ctx, OpWriteClassOfDevice, []byte{0x0c, 0x01, 0x00}) // computer, laptop
	name := make([]byte, 248)
	copy(name, "godeep")
	h.Command(ctx, OpWriteLocalName, name)
	if !shared {
		b, err := h.Command(ctx, OpReadBufferSize, nil)
		if err != nil || len(b) < 7 {
			return fmt.Errorf("buffer size: %v", err)
		}
		p := &pool{size: int(binary.LittleEndian.Uint16(b)), credit: int(binary.LittleEndian.Uint16(b[3:]))}
		h.mu.Lock()
		h.bredr = p
		h.mu.Unlock()
	}
	if _, err := h.Command(ctx, OpWriteScanEnable, []byte{0x02}); err != nil { // page scan, no inquiry scan
		return fmt.Errorf("page scan: %w", err)
	}
	h.mu.Lock()
	h.classic = true
	n, size := h.bredr.credit, h.bredr.size
	h.mu.Unlock()
	h.cfg.Logf("bluetooth: BR/EDR on (Secure Simple Pairing, page scan); ACL %d x %d bytes", n, size)
	return nil
}

// bredrPairing is a classic pairing in progress with one device.
type bredrPairing struct {
	agent    Agent
	remoteIO byte
	key      []byte
	keyType  byte
	status   byte // Simple Pairing Complete's
}

// Link key types (Link Key Notification) that a passkey or a compared
// number protected against a man in the middle.
func authenticatedKey(t byte) bool { return t == 0x05 || t == 0x08 }

// classicEvent handles BR/EDR events. It runs on the reader: anything that
// sends a command goes to the worker, anything that asks the user to a
// goroutine of its own.
func (h *Host) classicEvent(e event) {
	p := e.params
	addrAt := func(off int) (a Addr) {
		copy(a.B[:], p[off:off+6])
		return
	}
	switch e.code {
	case evInquiryResult, evInquiryResultRSSI, evExtInquiryResult:
		h.inquiryResults(e)
	case evConnRequest:
		if len(p) < 10 {
			return
		}
		a, linkType := addrAt(0), p[9]
		h.mu.Lock()
		ok := linkType == 1 && !h.off && !h.parked[a.B] && (h.bpair[a.B] != nil || h.classicBondLocked(a) != nil)
		h.mu.Unlock()
		h.later(func(ctx context.Context) {
			if ok {
				h.Command(ctx, OpAcceptConn, append(a.B[:], 0x01)) // stay peripheral
				return
			}
			h.Command(ctx, OpRejectConn, append(a.B[:], 0x0f)) // unacceptable address
		})
	case evConnComplete:
		if len(p) < 11 || p[0] != 0 || p[9] != 1 { // failed, or not ACL
			return
		}
		c := newConn(h, binary.LittleEndian.Uint16(p[1:])&0x0fff)
		c.bredr = true
		c.Peer = addrAt(3)
		c.encrypted = p[10] != 0
		if c.encrypted {
			close(c.encOn)
		}
		h.mu.Lock()
		c.Own = h.addr
		h.conns[c.Handle] = c
		_, pairing := h.bpair[c.Peer.B]
		ours := pairing || h.paging[c.Peer.B] > 0 // whoever paged it sets it up
		h.mu.Unlock()
		h.cfg.Logf("bluetooth: connected to %s (BR/EDR, handle %#x)", c.Peer, c.Handle)
		if !ours && !h.cfg.Go(func(ctx context.Context) { h.attachClassic(ctx, c, false) }) {
			h.later(func(ctx context.Context) { c.Disconnect(ctx) })
		}
	case evLinkKeyRequest:
		if len(p) < 6 {
			return
		}
		a := addrAt(0)
		h.mu.Lock()
		var key []byte
		if b := h.classicBondLocked(a); b != nil && h.bpair[a.B] == nil { // pairing asks for a new key
			key, _ = hex.DecodeString(b.LinkKey)
		}
		h.mu.Unlock()
		h.later(func(ctx context.Context) {
			if len(key) == 16 {
				h.Command(ctx, OpLinkKeyReply, append(a.B[:], key...))
				return
			}
			h.Command(ctx, OpLinkKeyNegReply, a.B[:])
		})
	case evIOCapRequest:
		if len(p) < 6 {
			return
		}
		a := addrAt(0)
		h.mu.Lock()
		pr := h.bpair[a.B]
		h.mu.Unlock()
		h.later(func(ctx context.Context) {
			if pr == nil {
				h.Command(ctx, OpIOCapNegReply, append(a.B[:], 0x18)) // pairing not allowed
				return
			}
			// DisplayYesNo with an agent, MITM protection + dedicated
			// bonding; else NoInputNoOutput, dedicated bonding.
			io, auth := byte(0x03), byte(0x02)
			if pr.agent != nil {
				io, auth = 0x01, 0x03
			}
			h.Command(ctx, OpIOCapReply, append(a.B[:], io, 0, auth))
		})
	case evIOCapResponse:
		if len(p) < 9 {
			return
		}
		h.mu.Lock()
		if pr := h.bpair[addrAt(0).B]; pr != nil {
			pr.remoteIO = p[6]
		}
		h.mu.Unlock()
	case evUserConfirmRequest:
		if len(p) < 10 {
			return
		}
		a, n := addrAt(0), binary.LittleEndian.Uint32(p[6:])
		h.mu.Lock()
		pr := h.bpair[a.B]
		h.mu.Unlock()
		h.userAnswer(a, func(ctx context.Context) (uint16, []byte) {
			if pr == nil {
				return OpUserConfirmNegReply, a.B[:]
			}
			if pr.agent == nil || pr.remoteIO == 0x03 { // Just Works
				return OpUserConfirmReply, a.B[:]
			}
			ok, err := pr.agent.Confirm(ctx, a, n)
			if err != nil || !ok {
				return OpUserConfirmNegReply, a.B[:]
			}
			return OpUserConfirmReply, a.B[:]
		})
	case evUserPasskeyRequest:
		if len(p) < 6 {
			return
		}
		a := addrAt(0)
		h.mu.Lock()
		pr := h.bpair[a.B]
		h.mu.Unlock()
		h.userAnswer(a, func(ctx context.Context) (uint16, []byte) {
			if pr == nil || pr.agent == nil {
				return OpUserPasskeyNegReply, a.B[:]
			}
			k, err := pr.agent.EnterPasskey(ctx, a)
			if err != nil || k > 999999 {
				return OpUserPasskeyNegReply, a.B[:]
			}
			return OpUserPasskeyReply, binary.LittleEndian.AppendUint32(append([]byte(nil), a.B[:]...), k)
		})
	case evUserPasskeyNotify:
		if len(p) < 10 {
			return
		}
		a, k := addrAt(0), binary.LittleEndian.Uint32(p[6:])
		h.mu.Lock()
		pr := h.bpair[a.B]
		h.mu.Unlock()
		if pr != nil && pr.agent != nil {
			pr.agent.DisplayPasskey(a, k)
		}
	case evPINCodeRequest:
		// Pre-2.1 devices: a PIN. A keyboard is given a random one to type
		// (shown through the agent); anything else gets 0000, what old
		// mice and headsets have fixed.
		if len(p) < 6 {
			return
		}
		a := addrAt(0)
		h.mu.Lock()
		pr := h.bpair[a.B]
		h.mu.Unlock()
		h.userAnswer(a, func(ctx context.Context) (uint16, []byte) {
			if pr == nil {
				return OpPINCodeNegReply, a.B[:]
			}
			pin := "0000"
			if pr.agent != nil {
				var b [4]byte
				rand.Read(b[:])
				k := binary.LittleEndian.Uint32(b[:]) % 1000000
				pr.agent.DisplayPasskey(a, k)
				pin = fmt.Sprintf("%06d", k)
			}
			reply := make([]byte, 23)
			copy(reply, a.B[:])
			reply[6] = byte(len(pin))
			copy(reply[7:], pin)
			return OpPINCodeReply, reply
		})
	case evSimplePairingDone:
		if len(p) < 7 {
			return
		}
		h.mu.Lock()
		if pr := h.bpair[addrAt(1).B]; pr != nil {
			pr.status = p[0]
		}
		h.mu.Unlock()
	case evLinkKeyNotify:
		if len(p) < 23 {
			return
		}
		a, key, typ := addrAt(0), append([]byte(nil), p[6:22]...), p[22]
		h.mu.Lock()
		pr := h.bpair[a.B]
		if pr != nil {
			pr.key, pr.keyType = key, typ
		}
		b := h.classicBondLocked(a)
		if pr == nil && b != nil { // a bonded device changed the key
			b.LinkKey, b.KeyType = hex.EncodeToString(key), int(typ)
		}
		h.mu.Unlock()
		if pr == nil && b != nil {
			h.later(func(ctx context.Context) { h.save(ctx) })
		}
	}
}

// userAnswer runs ask (which may wait for the user) on its own goroutine
// and sends the HCI reply it returns.
func (h *Host) userAnswer(a Addr, ask func(ctx context.Context) (op uint16, params []byte)) {
	ok := h.cfg.Go(func(ctx context.Context) {
		actx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		op, params := ask(actx)
		h.Command(ctx, op, params)
	})
	if !ok {
		h.cfg.Logf("bluetooth: %s: can't ask the user", a)
	}
}

// classicBondLocked is a's BR/EDR bond, or nil. h.mu held.
func (h *Host) classicBondLocked(a Addr) *Bond {
	for id, b := range h.bonds {
		if id.B == a.B && b.Classic() {
			return b
		}
	}
	return nil
}

// createConn pages peer and makes an ACL link.
func (h *Host) createConn(ctx context.Context, peer Addr) (*Conn, error) {
	if c := h.connTo(peer); c != nil && c.bredr {
		return c, nil
	}
	psrm, clock := byte(0x01), uint16(0)
	h.mu.Lock()
	if a := h.adv[peer]; a != nil && a.Classic {
		psrm, clock = a.psrm, a.clock|0x8000
	}
	h.mu.Unlock()
	p := make([]byte, 13)
	copy(p, peer.B[:])
	binary.LittleEndian.PutUint16(p[6:], 0xcc18) // DM1/DH1/DM3/DH3/DM5/DH5
	p[8] = psrm
	binary.LittleEndian.PutUint16(p[10:], clock)
	p[12] = 1 // the peer may switch roles
	h.mu.Lock()
	h.paging[peer.B]++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.paging[peer.B]--; h.paging[peer.B] <= 0 {
			delete(h.paging, peer.B)
		}
		h.mu.Unlock()
	}()
	w := h.expect(func(e event) bool {
		return e.code == evConnComplete && len(e.params) >= 11 && [6]byte(e.params[3:9]) == peer.B
	})
	if _, err := h.Command(ctx, OpCreateConn, p); err != nil {
		h.unexpect(w)
		return nil, err
	}
	e, err := h.wait(ctx, w, 30*time.Second)
	if err != nil {
		return nil, fmt.Errorf("paging %s: %w", peer, err)
	}
	if e.params[0] != 0 {
		return nil, fmt.Errorf("paging %s: %w", peer, &StatusError{Status: e.params[0]})
	}
	c := h.conn(binary.LittleEndian.Uint16(e.params[1:]) & 0x0fff)
	if c == nil {
		return nil, errors.New("bluetooth: connection vanished")
	}
	return c, nil
}

// authenticate asks the controller to authenticate the link: with a link
// key we have (Link Key Request), else by pairing.
func (c *Conn) authenticate(ctx context.Context) error {
	w := c.h.expect(func(e event) bool {
		return e.code == evAuthComplete && len(e.params) >= 3 && binary.LittleEndian.Uint16(e.params[1:])&0x0fff == c.Handle
	})
	if _, err := c.h.Command(ctx, OpAuthRequested, binary.LittleEndian.AppendUint16(nil, c.Handle)); err != nil {
		c.h.unexpect(w)
		return err
	}
	e, err := c.waitEvent(ctx, w, 90*time.Second)
	if err != nil {
		return err
	}
	if e.params[0] != 0 {
		return &StatusError{Status: e.params[0]}
	}
	return nil
}

// encryptBREDR turns on encryption with the link key.
func (c *Conn) encryptBREDR(ctx context.Context) error {
	if c.Encrypted() {
		return nil
	}
	w := c.h.expect(func(e event) bool {
		return e.code == evEncryptionChange && len(e.params) >= 4 && binary.LittleEndian.Uint16(e.params[1:])&0x0fff == c.Handle
	})
	if _, err := c.h.Command(ctx, OpSetConnEncryption, append(binary.LittleEndian.AppendUint16(nil, c.Handle), 1)); err != nil {
		c.h.unexpect(w)
		return err
	}
	e, err := c.waitEvent(ctx, w, 10*time.Second)
	if err != nil {
		return err
	}
	if e.params[0] != 0 {
		return &StatusError{Status: e.params[0]}
	}
	if e.params[3] == 0 {
		return errors.New("bluetooth: encryption stayed off")
	}
	return nil
}

// waitEncrypted waits until the link is encrypted.
func (c *Conn) waitEncrypted(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-c.encOn:
		return nil
	case <-c.closed:
		return c.Err()
	case <-t.C:
		return errors.New("bluetooth: the link wasn't encrypted in time")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waitEvent is h.wait that also ends when the connection does.
func (c *Conn) waitEvent(ctx context.Context, w *waiter, d time.Duration) (event, error) {
	e, err := c.h.waitOr(ctx, w, d, c.closed)
	if err != nil && c.Err() != nil {
		return e, c.Err()
	}
	return e, err
}

// PairClassic pages peer, pairs (Secure Simple Pairing; agent shows or
// asks for a passkey or number, nil: Just Works), reads its HID
// descriptor over SDP, saves the bond and connects its HID channels.
func (h *Host) PairClassic(ctx context.Context, peer Addr, name string, agent Agent) (*Bond, error) {
	pr := &bredrPairing{agent: agent}
	h.mu.Lock()
	if !h.classic {
		h.mu.Unlock()
		return nil, errors.New("bluetooth: the controller has no BR/EDR")
	}
	h.bpair[peer.B] = pr
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.bpair, peer.B)
		h.mu.Unlock()
	}()
	if c := h.connTo(peer); c != nil {
		c.Disconnect(ctx)
		sleep(ctx, 500*time.Millisecond)
	}
	c, err := h.createConn(ctx, peer)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Bond, error) {
		c.Disconnect(ctx)
		return nil, err
	}
	if err := c.authenticate(ctx); err != nil {
		return fail(fmt.Errorf("pairing: %w", err))
	}
	h.mu.Lock()
	key, typ, status := pr.key, pr.keyType, pr.status
	h.mu.Unlock()
	if status != 0 {
		return fail(fmt.Errorf("pairing: %w", &StatusError{Status: status}))
	}
	if len(key) != 16 {
		return fail(errors.New("pairing: the controller gave no link key"))
	}
	if err := c.encryptBREDR(ctx); err != nil {
		return fail(fmt.Errorf("encrypting: %w", err))
	}
	b := &Bond{Addr: peer.String(), AddrType: "bredr", Name: name, LinkKey: hex.EncodeToString(key), KeyType: int(typ),
		Auth: authenticatedKey(typ), SC: typ >= 0x07, From: "pairing"}
	if b.Name == "" {
		h.mu.Lock()
		if a := h.adv[peer]; a != nil {
			b.Name = a.Name
		}
		h.mu.Unlock()
	}
	desc, err := c.sdpHIDDescriptor(ctx)
	if err != nil {
		return fail(fmt.Errorf("reading its HID descriptor (SDP): %w", err))
	}
	b.HIDDesc = hex.EncodeToString(desc)
	h.mu.Lock()
	for old := range h.bonds {
		if old.B == peer.B {
			delete(h.bonds, old)
		}
	}
	h.bonds[peer] = b
	h.mu.Unlock()
	serr := h.save(ctx)
	if err := c.connectHID(ctx); err != nil {
		return b, fmt.Errorf("paired, but HID: %w", err)
	}
	return b, serr
}

// connectClassic connects a bonded classic device from this side (most
// connect to us themselves when used).
func (h *Host) connectClassic(ctx context.Context, peer Addr) error {
	c, err := h.createConn(ctx, peer)
	if err != nil {
		return err
	}
	return h.attachClassic(ctx, c, true)
}

// attachClassic secures a link to a bonded classic device and sets up
// HID: from this side (we paged it) or by accepting the device's channels.
func (h *Host) attachClassic(ctx context.Context, c *Conn, ours bool) error {
	err := func() error {
		h.mu.Lock()
		b := h.classicBondLocked(c.Peer)
		var bc Bond
		if b != nil {
			bc = *b
		}
		h.mu.Unlock()
		if b == nil {
			return errors.New("not bonded")
		}
		if err := c.authenticate(ctx); err != nil {
			var se *StatusError
			if errors.As(err, &se) && se.Status == errKeyMissing {
				return fmt.Errorf("it no longer has our key (pair again: bt pair %s): %w", c.Peer, err)
			}
			// the device may have authenticated the link itself at the same
			// time (ours is then refused): what counts is encryption
			if c.waitEncrypted(ctx, 10*time.Second) != nil {
				return fmt.Errorf("authenticating: %w", err)
			}
		}
		if err := c.encryptBREDR(ctx); err != nil {
			return fmt.Errorf("encrypting: %w", err)
		}
		if bc.HIDDesc == "" { // an imported bond: ask the device once
			desc, err := c.sdpHIDDescriptor(ctx)
			if err != nil {
				return fmt.Errorf("reading its HID descriptor (SDP): %w", err)
			}
			bc.HIDDesc = hex.EncodeToString(desc)
			h.mu.Lock()
			if b := h.classicBondLocked(c.Peer); b != nil {
				b.HIDDesc = bc.HIDDesc
			}
			h.mu.Unlock()
			h.save(ctx)
			c.maybeStartHID() // its channels may have opened meanwhile
		}
		if ours {
			return c.connectHID(ctx)
		}
		return c.waitHID(ctx)
	}()
	if err != nil {
		h.cfg.Logf("bluetooth: %s: %v", c.Peer, err)
		c.Disconnect(ctx)
	}
	return err
}

// Classic reports whether the bond is a BR/EDR one.
func (b *Bond) Classic() bool { return b.AddrType == "bredr" }

// ScanClassic runs an inquiry for d: what answers goes into the scan
// results (h.adv) as classic devices.
func (h *Host) scanClassic(ctx context.Context, d time.Duration) error {
	n := byte((d + 1279*time.Millisecond) / (1280 * time.Millisecond))
	n = max(1, min(n, 0x30))
	w := h.expect(func(e event) bool { return e.code == evInquiryComplete })
	if _, err := h.Command(ctx, OpInquiry, []byte{0x33, 0x8b, 0x9e, n, 0}); err != nil { // general inquiry
		h.unexpect(w)
		return err
	}
	_, err := h.wait(ctx, w, time.Duration(n)*1280*time.Millisecond+5*time.Second)
	if ctx.Err() != nil {
		cctx, cancel := h.background()
		defer cancel()
		h.Command(cctx, OpInquiryCancel, nil)
		return nil
	}
	return err
}

// inquiryResults records inquiry answers (Linux's inquiry_info* layouts:
// one record after another). Runs on the reader.
func (h *Host) inquiryResults(e event) {
	p := e.params
	if len(p) < 1 {
		return
	}
	n, p := int(p[0]), p[1:]
	size := map[byte]int{evInquiryResult: 14, evInquiryResultRSSI: 14, evExtInquiryResult: 254}[e.code]
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.scanning == 0 {
		return
	}
	changed := false
	for i := 0; i < n && len(p) >= size; i++ {
		r := p[:size]
		p = p[size:]
		var a Addr
		copy(a.B[:], r[:6])
		adv := h.adv[a]
		if adv == nil {
			adv = &Adv{Addr: a}
			h.adv[a] = adv
		}
		adv.Classic, adv.Connectable, adv.Seen = true, true, time.Now()
		adv.psrm = r[6]
		switch e.code {
		case evInquiryResult: // psrm, period, mode, class, clock
			adv.Class = uint32(r[9]) | uint32(r[10])<<8 | uint32(r[11])<<16
			adv.clock = binary.LittleEndian.Uint16(r[12:])
		default: // psrm, period, class, clock, rssi[, EIR]
			adv.Class = uint32(r[8]) | uint32(r[9])<<8 | uint32(r[10])<<16
			adv.clock = binary.LittleEndian.Uint16(r[11:])
			adv.RSSI = int8(r[13])
			if e.code == evExtInquiryResult {
				parseAD(adv, r[14:])
			}
		}
		if adv.Bonded == "" {
			if b := h.classicBondLocked(a); b != nil {
				adv.Bonded = a.String()
			}
		}
		changed = true
	}
	if changed {
		h.advChangedLocked()
	}
}

// ClassName is what a class of device says the device is ("keyboard",
// "mouse", "phone", ...); "" if nothing useful.
func ClassName(cod uint32) string {
	switch cod >> 8 & 0x1f {
	case 0x01:
		return "computer"
	case 0x02:
		return "phone"
	case 0x04:
		return "audio"
	case 0x05:
		switch cod >> 6 & 3 {
		case 1:
			return "keyboard"
		case 2:
			return "mouse"
		case 3:
			return "keyboard+mouse"
		}
		switch cod >> 2 & 0xf {
		case 1:
			return "joystick"
		case 2:
			return "gamepad"
		}
		return "peripheral"
	}
	return ""
}
