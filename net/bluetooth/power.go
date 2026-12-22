package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrOff is what scans, pairing and connecting say while Bluetooth is off.
var ErrOff = errors.New("Bluetooth is turned off")

// SetPower turns Bluetooth off (devices disconnect, nothing connects or
// scans) or on again (bonded devices reconnect). The controller itself
// keeps running.
func (h *Host) SetPower(ctx context.Context, on bool) error {
	h.powerMu.Lock()
	defer h.powerMu.Unlock()
	h.mu.Lock()
	if h.off == !on {
		h.mu.Unlock()
		return nil
	}
	h.off = !on
	classic := h.classic
	h.mu.Unlock()
	if on {
		h.mu.Lock()
		release := h.offHold
		h.offHold = nil
		h.parked = nil
		h.mu.Unlock()
		if release != nil {
			release() // autoconnect goes on
		}
		if classic {
			if _, err := h.Command(ctx, OpWriteScanEnable, []byte{0x02}); err != nil {
				return fmt.Errorf("bluetooth: page scan: %w", err)
			}
		}
		return nil
	}
	release := h.holdKeeper()
	h.mu.Lock()
	h.offHold = release
	var conns []*Conn
	for _, c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	var err error
	if classic {
		_, err = h.Command(ctx, OpWriteScanEnable, []byte{0})
	}
	for _, c := range conns {
		if e := c.Disconnect(ctx); e != nil && err == nil {
			err = e
		}
	}
	// Off is when they are gone, not when they were told to go.
	gone := time.NewTimer(2 * time.Second)
	defer gone.Stop()
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	for {
		h.mu.Lock()
		left := len(h.conns)
		h.mu.Unlock()
		if left == 0 {
			return err
		}
		select {
		case <-t.C:
		case <-gone.C:
			return errors.Join(err, fmt.Errorf("bluetooth: %d devices didn't disconnect", left))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (h *Host) isOff() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.off
}

// park keeps autoconnect from a device the person disconnected, until they
// connect it again (or turn Bluetooth off and on).
func (h *Host) park(peer Addr, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !on {
		delete(h.parked, peer.B)
		return
	}
	if h.parked == nil {
		h.parked = map[[6]byte]bool{}
	}
	h.parked[peer.B] = true
}

// Rename gives a bonded device another name.
func (h *Host) Rename(ctx context.Context, peer Addr, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 248 {
		return errors.New("bluetooth: a name has 1 to 248 characters")
	}
	h.mu.Lock()
	found := false
	for a, b := range h.bonds {
		if a.B == peer.B {
			nb := *b // Bonds hands out copies; attach may be reading this one
			nb.Name = name
			h.bonds[a] = &nb
			found = true
		}
	}
	h.mu.Unlock()
	if !found {
		return fmt.Errorf("bluetooth: %s isn't bonded", peer)
	}
	return h.save(ctx)
}
