package bluetooth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// L2CAP on BR/EDR links: the signaling channel and connection-oriented
// channels in basic mode, which is all SDP and HID use.

const (
	cidBREDRSignaling = 0x0001
	firstDynamicCID   = 0x0040
	psmSDP            = 0x0001
	psmHIDControl     = 0x0011
	psmHIDInterrupt   = 0x0013
	l2capMTU          = 1024 // what we receive; HID reports and SDP fit
	l2capDefaultMTU   = 672  // the peer's, until it says otherwise
	sigTimeout        = 10 * time.Second
)

// Signaling codes.
const (
	sigCommandReject = 0x01
	sigConnReq       = 0x02
	sigConnRsp       = 0x03
	sigConfigReq     = 0x04
	sigConfigRsp     = 0x05
	sigDisconnReq    = 0x06
	sigDisconnRsp    = 0x07
	sigEchoReq       = 0x08
	sigEchoRsp       = 0x09
	sigInfoReq       = 0x0a
	sigInfoRsp       = 0x0b
)

// Chan is an L2CAP channel on a BR/EDR link.
type Chan struct {
	c             *Conn
	PSM           uint16
	Local, Remote uint16
	rx            chan []byte // SDUs, when onData is nil
	onData        func([]byte)
	open          chan struct{} // closed when configured both ways
	closed        chan struct{}

	// c.mu
	mtu           int // the peer's: the largest SDU we may send
	cfgOut, cfgIn bool
}

func (c *Conn) newChan(psm uint16, onData func([]byte)) *Chan {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.chans == nil {
		c.chans = map[uint16]*Chan{}
	}
	cid := uint16(firstDynamicCID)
	for c.chans[cid] != nil {
		cid++
	}
	ch := &Chan{c: c, PSM: psm, Local: cid, rx: make(chan []byte, 16), onData: onData,
		open: make(chan struct{}), closed: make(chan struct{}), mtu: l2capDefaultMTU}
	c.chans[cid] = ch
	return ch
}

// drop forgets the channel. c.mu held.
func (ch *Chan) dropLocked() {
	if ch.c.chans[ch.Local] == ch {
		delete(ch.c.chans, ch.Local)
	}
	select {
	case <-ch.closed:
	default:
		close(ch.closed)
	}
}

// configured notes one direction's configuration; the channel opens when
// both are done. c.mu held.
func (ch *Chan) configuredLocked(out bool) {
	if out {
		ch.cfgOut = true
	} else {
		ch.cfgIn = true
	}
	if ch.cfgOut && ch.cfgIn {
		select {
		case <-ch.open:
		default:
			close(ch.open)
		}
	}
}

// Send sends one SDU.
func (ch *Chan) Send(ctx context.Context, sdu []byte) error {
	ch.c.mu.Lock()
	mtu := ch.mtu
	ch.c.mu.Unlock()
	if len(sdu) > mtu {
		return fmt.Errorf("l2cap: %d bytes is over the peer's MTU (%d)", len(sdu), mtu)
	}
	select {
	case <-ch.closed:
		return errors.New("l2cap: channel closed")
	default:
	}
	return ch.c.send(ctx, ch.Remote, sdu)
}

// Recv returns the next SDU (channels without an onData handler).
func (ch *Chan) Recv(ctx context.Context, d time.Duration) ([]byte, error) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case p := <-ch.rx:
		return p, nil
	case <-ch.closed:
		return nil, errors.New("l2cap: channel closed")
	case <-ch.c.closed:
		return nil, ch.c.Err()
	case <-t.C:
		return nil, errors.New("l2cap: no answer")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close disconnects the channel.
func (ch *Chan) Close(ctx context.Context) error {
	ch.c.mu.Lock()
	ch.dropLocked()
	ch.c.mu.Unlock()
	if ch.Remote == 0 || ch.c.Err() != nil {
		return nil
	}
	d := make([]byte, 4)
	binary.LittleEndian.PutUint16(d, ch.Remote)
	binary.LittleEndian.PutUint16(d[2:], ch.Local)
	return ch.c.sigRequest(ctx, sigDisconnReq, d, func(code byte, _ []byte) (bool, error) {
		return code == sigDisconnRsp, nil
	})
}

// OpenChan connects a channel to psm on the peer and configures it.
func (c *Conn) OpenChan(ctx context.Context, psm uint16, onData func([]byte)) (*Chan, error) {
	ch := c.newChan(psm, onData)
	fail := func(err error) (*Chan, error) {
		c.mu.Lock()
		ch.dropLocked()
		c.mu.Unlock()
		return nil, fmt.Errorf("l2cap: PSM %#x: %w", psm, err)
	}
	req := make([]byte, 4)
	binary.LittleEndian.PutUint16(req, psm)
	binary.LittleEndian.PutUint16(req[2:], ch.Local)
	err := c.sigRequest(ctx, sigConnReq, req, func(code byte, d []byte) (bool, error) {
		if code != sigConnRsp || len(d) < 8 {
			return false, nil
		}
		switch result := binary.LittleEndian.Uint16(d[4:]); result {
		case 0:
			c.mu.Lock()
			ch.Remote = binary.LittleEndian.Uint16(d)
			c.mu.Unlock()
			return true, nil
		case 1: // pending: the final answer follows
			return false, nil
		default:
			return true, fmt.Errorf("connection refused (%s)", connResult(result))
		}
	})
	if err != nil {
		return fail(err)
	}
	if err := c.configure(ctx, ch); err != nil {
		return fail(err)
	}
	return ch, nil
}

func connResult(r uint16) string {
	switch r {
	case 2:
		return "PSM not supported"
	case 3:
		return "security block"
	case 4:
		return "no resources"
	}
	return fmt.Sprintf("result %d", r)
}

// configure sends our configuration (our MTU) and waits until the peer's
// has arrived too.
func (c *Conn) configure(ctx context.Context, ch *Chan) error {
	req := make([]byte, 8)
	binary.LittleEndian.PutUint16(req, ch.Remote)
	req[4], req[5] = 0x01, 2 // MTU option
	binary.LittleEndian.PutUint16(req[6:], l2capMTU)
	err := c.sigRequest(ctx, sigConfigReq, req, func(code byte, d []byte) (bool, error) {
		if code != sigConfigRsp || len(d) < 6 {
			return false, nil
		}
		if r := binary.LittleEndian.Uint16(d[4:]); r != 0 {
			return true, fmt.Errorf("the peer refused our configuration (result %d)", r)
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	ch.configuredLocked(true)
	c.mu.Unlock()
	t := time.NewTimer(sigTimeout)
	defer t.Stop()
	select {
	case <-ch.open:
		return nil
	case <-ch.closed:
		return errors.New("closed while configuring")
	case <-c.closed:
		return c.Err()
	case <-t.C:
		return errors.New("the peer sent no configuration")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// sigRequest sends a signaling request and passes each answer with its
// identifier to accept until it says done. A Command Reject fails it.
func (c *Conn) sigRequest(ctx context.Context, code byte, data []byte, accept func(code byte, data []byte) (bool, error)) error {
	c.mu.Lock()
	c.sigID++
	if c.sigID == 0 {
		c.sigID = 1
	}
	id := c.sigID
	w := make(chan []byte, 4)
	if c.sigWait == nil {
		c.sigWait = map[byte]chan []byte{}
	}
	c.sigWait[id] = w
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.sigWait, id)
		c.mu.Unlock()
	}()
	if err := c.sendSig(ctx, code, id, data); err != nil {
		return err
	}
	t := time.NewTimer(sigTimeout)
	defer t.Stop()
	for {
		select {
		case p := <-w:
			if p[0] == sigCommandReject {
				return errors.New("the peer rejected the request")
			}
			done, err := accept(p[0], p[1:])
			if done || err != nil {
				return err
			}
			t.Reset(sigTimeout) // pending: wait again
		case <-c.closed:
			return c.Err()
		case <-t.C:
			return errors.New("no answer")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Conn) sendSig(ctx context.Context, code, id byte, data []byte) error {
	p := make([]byte, 4+len(data))
	p[0], p[1] = code, id
	binary.LittleEndian.PutUint16(p[2:], uint16(len(data)))
	copy(p[4:], data)
	return c.send(ctx, cidBREDRSignaling, p)
}

// reply queues a signaling answer for the worker (the reader never sends).
func (c *Conn) reply(code, id byte, data []byte) {
	c.h.later(func(ctx context.Context) { c.sendSig(ctx, code, id, data) })
}

// signalingBREDR handles the BR/EDR signaling channel. It runs on the
// reader.
func (c *Conn) signalingBREDR(p []byte) {
	for len(p) >= 4 {
		code, id := p[0], p[1]
		n := int(binary.LittleEndian.Uint16(p[2:]))
		if len(p) < 4+n {
			return
		}
		d := p[4 : 4+n]
		p = p[4+n:]
		switch code {
		case sigCommandReject, sigConnRsp, sigConfigRsp, sigDisconnRsp, sigEchoRsp, sigInfoRsp:
			c.mu.Lock()
			w := c.sigWait[id]
			c.mu.Unlock()
			if w != nil {
				select {
				case w <- append([]byte{code}, d...):
				default:
				}
			}
		case sigConnReq:
			if len(d) >= 4 {
				c.incomingChan(id, binary.LittleEndian.Uint16(d), binary.LittleEndian.Uint16(d[2:]))
			}
		case sigConfigReq:
			c.configReq(id, d)
		case sigDisconnReq:
			if len(d) < 4 {
				continue
			}
			local := binary.LittleEndian.Uint16(d)
			c.mu.Lock()
			if ch := c.chans[local]; ch != nil {
				ch.dropLocked()
			}
			c.mu.Unlock()
			c.reply(sigDisconnRsp, id, append([]byte(nil), d[:4]...))
		case sigEchoReq:
			c.reply(sigEchoRsp, id, append([]byte(nil), d...))
		case sigInfoReq:
			if len(d) < 2 {
				continue
			}
			typ := binary.LittleEndian.Uint16(d)
			switch typ {
			case 2: // extended features: none (basic mode only)
				c.reply(sigInfoRsp, id, []byte{2, 0, 0, 0, 0, 0, 0, 0})
			case 3: // fixed channels: signaling only
				c.reply(sigInfoRsp, id, []byte{3, 0, 0, 0, 0x02, 0, 0, 0, 0, 0, 0, 0})
			default:
				c.reply(sigInfoRsp, id, []byte{byte(typ), byte(typ >> 8), 1, 0}) // not supported
			}
		default:
			c.reply(sigCommandReject, id, []byte{0, 0}) // not understood
		}
	}
}

// configReq answers the peer's configuration of one of our channels: we
// take its MTU and accept everything else (basic mode is all either side
// of an HID or SDP link asks for).
func (c *Conn) configReq(id byte, d []byte) {
	if len(d) < 4 {
		return
	}
	local := binary.LittleEndian.Uint16(d)
	c.mu.Lock()
	ch := c.chans[local]
	if ch == nil {
		c.mu.Unlock()
		rej := make([]byte, 6) // invalid CID
		rej[0] = 2
		binary.LittleEndian.PutUint16(rej[2:], local)
		c.reply(sigCommandReject, id, rej)
		return
	}
	opts := d[4:]
	for len(opts) >= 2 {
		typ, n := opts[0]&0x7f, int(opts[1])
		if len(opts) < 2+n {
			break
		}
		if typ == 0x01 && n == 2 {
			ch.mtu = int(binary.LittleEndian.Uint16(opts[2:]))
		}
		opts = opts[2+n:]
	}
	remote := ch.Remote
	continued := binary.LittleEndian.Uint16(d[2:])&1 != 0
	if !continued {
		ch.configuredLocked(false)
	}
	c.mu.Unlock()
	rsp := make([]byte, 6)
	binary.LittleEndian.PutUint16(rsp, remote)
	binary.LittleEndian.PutUint16(rsp[2:], binary.LittleEndian.Uint16(d[2:])&1)
	c.reply(sigConfigRsp, id, rsp)
}

// incomingChan answers a peer opening a channel. Only a bonded device's
// HID channels are taken, once the link is encrypted (the answer is
// "pending" until then). Runs on the reader.
func (c *Conn) incomingChan(id byte, psm, remote uint16) {
	rsp := func(local uint16, result, status uint16) []byte {
		d := make([]byte, 8)
		binary.LittleEndian.PutUint16(d, local)
		binary.LittleEndian.PutUint16(d[2:], remote)
		binary.LittleEndian.PutUint16(d[4:], result)
		binary.LittleEndian.PutUint16(d[6:], status)
		return d
	}
	c.h.mu.Lock()
	bonded := c.h.classicBondLocked(c.Peer) != nil
	c.h.mu.Unlock()
	if !c.bredr || psm != psmHIDControl && psm != psmHIDInterrupt {
		c.reply(sigConnRsp, id, rsp(0, 2, 0)) // PSM not supported
		return
	}
	if !bonded {
		c.reply(sigConnRsp, id, rsp(0, 3, 0)) // security block
		return
	}
	var onData func([]byte)
	if psm == psmHIDInterrupt {
		onData = c.hidInput
	} else {
		onData = c.hidControl
	}
	ch := c.newChan(psm, onData)
	c.mu.Lock()
	ch.Remote = remote
	c.mu.Unlock()
	accept := func(ctx context.Context) {
		if !c.Encrypted() {
			c.sendSig(ctx, sigConnRsp, id, rsp(ch.Local, 1, 1)) // pending: authentication
			if err := c.waitEncrypted(ctx, 30*time.Second); err != nil {
				c.sendSig(ctx, sigConnRsp, id, rsp(ch.Local, 3, 0))
				c.mu.Lock()
				ch.dropLocked()
				c.mu.Unlock()
				return
			}
		}
		if err := c.sendSig(ctx, sigConnRsp, id, rsp(ch.Local, 0, 0)); err != nil {
			return
		}
		if err := c.configure(ctx, ch); err != nil {
			c.h.cfg.Logf("bluetooth: %s: HID channel %#x: %v", c.Peer, psm, err)
			ch.Close(ctx)
			return
		}
		c.hidChanOpen(ch)
	}
	if !c.h.cfg.Go(accept) {
		c.reply(sigConnRsp, id, rsp(0, 4, 0)) // no resources
	}
}
