package bluetooth

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/usb"
)

// HID over BR/EDR (HIDP): a control channel (PSM 0x11) and an interrupt
// channel (PSM 0x13). Input reports arrive on the interrupt channel as
// DATA|Input (0xa1) followed by the report, report ID included.

const (
	hidpDataInput  = 0xa1
	hidpCtrlUnplug = 0x15 // HID_CONTROL, VIRTUAL_CABLE_UNPLUG
)

// connectHID opens the device's HID channels from this side (after
// pairing, or when we paged it) and starts its reports.
func (c *Conn) connectHID(ctx context.Context) error {
	ctrl, err := c.OpenChan(ctx, psmHIDControl, c.hidControl)
	if err != nil {
		return err
	}
	intr, err := c.OpenChan(ctx, psmHIDInterrupt, c.hidInput)
	if err != nil {
		ctrl.Close(ctx)
		return err
	}
	c.hidChanOpen(ctrl)
	c.hidChanOpen(intr)
	return c.waitHID(ctx)
}

// waitHID waits until reports flow (the device opens its channels itself
// when it connected to us).
func (c *Conn) waitHID(ctx context.Context) error {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	select {
	case <-c.hidUp:
		return nil
	case <-c.closed:
		return c.Err()
	case <-t.C:
		return errors.New("its HID channels never opened")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// hidChanOpen notes an open HID channel.
func (c *Conn) hidChanOpen(ch *Chan) {
	c.mu.Lock()
	switch ch.PSM {
	case psmHIDControl:
		c.hidCtrl = ch
	case psmHIDInterrupt:
		c.hidIntr = ch
	}
	c.mu.Unlock()
	c.maybeStartHID()
}

// maybeStartHID starts reports once both channels are open and the bond
// has the report descriptor (an imported bond gets it over SDP first).
func (c *Conn) maybeStartHID() {
	h := c.h
	h.mu.Lock()
	var raw, name string
	if b := h.classicBondLocked(c.Peer); b != nil {
		raw, name = b.HIDDesc, b.Name
	}
	h.mu.Unlock()
	c.mu.Lock()
	ready := c.hidCtrl != nil && c.hidIntr != nil && !c.hidStarted && raw != ""
	if ready {
		c.hidStarted = true
	}
	c.mu.Unlock()
	if !ready {
		return
	}
	if err := c.startHIDP(raw, name); err != nil {
		h.cfg.Logf("bluetooth: %s: %v", c.Peer, err)
		h.later(func(ctx context.Context) { c.Disconnect(ctx) })
	}
}

// startHIDP routes the interrupt channel's reports, decoded with the
// report descriptor (hex), to the device's input source.
func (c *Conn) startHIDP(raw, name string) error {
	h := c.h
	m, err := hex.DecodeString(raw)
	if err != nil || len(m) == 0 {
		return errors.New("HID: bad report descriptor in the bond")
	}
	desc, err := usb.ParseReportDesc(m)
	if err != nil {
		return fmt.Errorf("HID report descriptor (%d bytes): %w", len(m), err)
	}
	kind := "mouse"
	if k := desc.Kind(); k != "" && !hasRelativeXY(desc) {
		kind = k
	}
	src := h.source(c.Peer, name, kind)
	dev := &usb.HIDDevice{Desc: desc, Events: &src.Broadcaster}
	c.mu.Lock()
	c.hidIn = func(r []byte) { dev.Report(r, time.Now()) }
	c.hid = fmt.Sprintf("HID %s (BR/EDR)", kind)
	c.mu.Unlock()
	select {
	case <-c.hidUp:
	default:
		close(c.hidUp)
	}
	h.cfg.Logf("bluetooth: %s %s ready (%s)", c.Peer, name, c.hidLine())
	return nil
}

// hidInput takes an interrupt channel SDU. It runs on the reader.
func (c *Conn) hidInput(p []byte) {
	if len(p) < 2 || p[0] != hidpDataInput {
		return
	}
	c.mu.Lock()
	in := c.hidIn
	c.mu.Unlock()
	if in != nil {
		in(p[1:])
	}
}

// hidControl takes a control channel SDU: a virtual cable unplug means the
// device dropped its bond with us, so we drop ours. It runs on the reader.
func (c *Conn) hidControl(p []byte) {
	if len(p) >= 1 && p[0] == hidpCtrlUnplug {
		h, peer := c.h, c.Peer
		h.cfg.Logf("bluetooth: %s unplugged itself (forgetting the bond)", peer)
		h.later(func(ctx context.Context) { h.Forget(ctx, peer) })
	}
}
