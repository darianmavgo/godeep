package brcmfmac

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"
)

// Firmware event types carried in a D2H MsgEvent item (brcmfmac fweh.h).
// The record this driver parses is 8 bytes into the control-ring item:
// event type at byte 8, status at byte 12. Link status 1 is up, 0 is down.
const (
	EventLink     uint32 = 16
	EventDeauth   uint32 = 5
	EventDisassoc uint32 = 11

	maxRejoins = 3
)

// Event is one firmware link notification.
type Event struct {
	Type   uint32
	Status uint16
}

// ParseEvent decodes a D2H control item of type MsgEvent.
func ParseEvent(b []byte) (Event, error) {
	if len(b) < 14 || b[0] != MsgEvent {
		return Event{}, fmt.Errorf("brcmfmac: not an event")
	}
	return Event{
		Type:   binary.LittleEndian.Uint32(b[8:]),
		Status: binary.LittleEndian.Uint16(b[12:]),
	}, nil
}

// serve handles link events until ctx is cancelled, then asks the firmware
// to shut the radio down. A link-down while a join is remembered is retried
// up to maxRejoins times.
func (w *Device) serve(ctx context.Context) error {
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, _ = w.Ioctl(c, WLC_DOWN, nil, 0)
		cancel()
	}()
	for {
		w.drainEvents()
		if ssid, pass, ok := w.takeRejoin(); ok {
			_ = w.Connect(ctx, ssid, pass)
		}
		t := time.NewTimer(2 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

func (w *Device) drainEvents() {
	for {
		w.ioctlMu.Lock()
		if w.d2hCtrl == nil {
			w.ioctlMu.Unlock()
			return
		}
		raw, ok := w.d2hCtrl.Peek()
		if !ok || raw[0] != MsgEvent {
			w.ioctlMu.Unlock()
			return
		}
		raw, _ = w.d2hCtrl.Pop()
		w.ioctlMu.Unlock()
		w.noteEvent(raw)
	}
}

func (w *Device) noteEvent(raw []byte) {
	ev, err := ParseEvent(raw)
	if err != nil {
		return
	}
	up := ev.Status == 1
	w.mu.Lock()
	defer w.mu.Unlock()
	switch ev.Type {
	case EventLink:
		w.linkUp = up
		w.associated = up
		if up {
			w.rejoins = 0
			w.pendingRejoin = false
			if w.ssid != "" {
				w.state = fmt.Sprintf("connected to %q (%s)", w.ssid, netHardware(w.mac))
			}
		} else {
			w.state = "link down"
			if w.joinSSID != "" && w.rejoins < maxRejoins {
				w.pendingRejoin = true
			}
		}
	case EventDeauth, EventDisassoc:
		w.linkUp = false
		w.associated = false
		w.state = "link down"
		if w.joinSSID != "" && w.rejoins < maxRejoins {
			w.pendingRejoin = true
		}
	}
}

func (w *Device) takeRejoin() (ssid, pass string, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.pendingRejoin || w.joinSSID == "" || w.rejoins >= maxRejoins {
		w.pendingRejoin = false
		return "", "", false
	}
	w.pendingRejoin = false
	w.rejoins++
	return w.joinSSID, w.joinPass, true
}
