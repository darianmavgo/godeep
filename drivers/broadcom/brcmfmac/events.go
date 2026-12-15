package brcmfmac

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Firmware event codes (Linux brcmfmac/fweh.h). The bytes live in the posted
// event buffer, after an Ethernet header and Broadcom's vendor header.
// A WPA join is up when SET_SSID succeeds and PSK_SUP reports the 4-way
// handshake complete. An open join is up on SET_SSID alone.
const (
	EventSetSSID     uint32 = 0
	EventDeauth      uint32 = 5
	EventDeauthInd   uint32 = 6
	EventDisassoc    uint32 = 11
	EventDisassocInd uint32 = 12
	EventLink        uint32 = 16
	EventPSKSup      uint32 = 46

	EventStatusSuccess    uint32 = 0
	EventStatusNoNetworks uint32 = 3
	EventFwsupCompleted   uint32 = 6
	EventFwsupTimeout     uint32 = 7
	EventFlagLink         uint16 = 0x01

	maxRejoins = 3
)

// Event is one firmware link notification.
type Event struct {
	Type   uint32
	Status uint32
	Reason uint32
	Flags  uint16
}

// ParseFirmwareEvent decodes a Broadcom event packet (fweh.h brcmf_event).
// b starts at the Ethernet header, after any rx_dataoffset prefix.
func ParseFirmwareEvent(b []byte) (Event, error) {
	const (
		oui    = 19
		flags  = 26
		typ    = 28
		status = 32
		reason = 36
	)
	if len(b) < reason+4 {
		return Event{}, fmt.Errorf("brcmfmac: short event (%d)", len(b))
	}
	if b[oui] != 0x00 || b[oui+1] != 0x10 || b[oui+2] != 0x18 {
		return Event{}, errors.New("brcmfmac: event packet has no Broadcom OUI")
	}
	return Event{
		Flags:  binary.BigEndian.Uint16(b[flags:]),
		Type:   binary.BigEndian.Uint32(b[typ:]),
		Status: binary.BigEndian.Uint32(b[status:]),
		Reason: binary.BigEndian.Uint32(b[reason:]),
	}, nil
}

// serve handles link events until ctx is cancelled, then asks the firmware
// to shut the radio down. A link-down while a join is remembered is retried
// up to maxRejoins times. The retry goes through join, not Connect, so the
// count takeRejoin just took is kept.
func (w *Device) serve(ctx context.Context) error {
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, _ = w.Ioctl(c, WLC_DOWN, nil, 0)
		cancel()
	}()
	for {
		w.drainEvents()
		if ssid, pass, ok := w.takeRejoin(); ok {
			_ = w.join(ctx, ssid, pass, false)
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
	w.ioctlMu.Lock()
	defer w.ioctlMu.Unlock()
	for {
		raw, ok := w.pull(w.d2hCtrl)
		if !ok {
			return
		}
		if len(raw) == 0 {
			continue
		}
		switch raw[0] {
		case MsgEvent:
			w.deliverEvent(raw)
		case MsgIoctlCmplt:
			if len(raw) >= 8 {
				w.repostCtrl(MsgIoctlRespPost, binary.LittleEndian.Uint32(raw[4:]), w.ioctlBufs)
			}
		}
	}
}

// deliverEvent reads the posted event buffer named by the ring item and
// reposts it. The caller holds ioctlMu.
func (w *Device) deliverEvent(raw []byte) {
	if len(raw) < 14 {
		return
	}
	id := binary.LittleEndian.Uint32(raw[4:])
	n := int(binary.LittleEndian.Uint16(raw[12:]))
	buf := w.eventBufs[id]
	if buf == nil {
		return
	}
	payload := buf.Bytes
	if off := int(w.rxDataOff); off > 0 && off < len(payload) {
		payload = payload[off:]
	}
	if n > 0 && n < len(payload) {
		payload = payload[:n]
	}
	ev, err := ParseFirmwareEvent(payload)
	clear(buf.Bytes)
	w.repostCtrl(MsgEventPost, id, w.eventBufs)
	if err != nil {
		w.log("event: %v", err)
		return
	}
	w.applyEvent(ev)
}

func (w *Device) applyEvent(ev Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch ev.Type {
	case EventSetSSID:
		if ev.Status == EventStatusSuccess {
			w.assocOK = true
		} else {
			w.dropLink()
			return
		}
	case EventPSKSup:
		if ev.Status == EventFwsupCompleted {
			w.eapOK = true
		} else if ev.Status == EventFwsupTimeout {
			w.dropLink()
			return
		}
	case EventDeauth, EventDeauthInd, EventDisassoc, EventDisassocInd:
		w.dropLink()
		return
	case EventLink:
		if ev.Flags&EventFlagLink == 0 || ev.Status == EventStatusNoNetworks {
			w.dropLink()
			return
		}
	}
	if w.assocOK && (w.joinPass == "" || w.eapOK) {
		w.linkUp = true
		w.associated = true
		w.rejoins = 0
		w.pendingRejoin = false
		if w.ssid != "" {
			w.state = fmt.Sprintf("connected to %q (%s)", w.ssid, netHardware(w.mac))
		}
	}
}

func (w *Device) dropLink() {
	w.linkUp = false
	w.associated = false
	w.assocOK = false
	w.eapOK = false
	w.state = "link down"
	if w.joinSSID != "" && w.rejoins < maxRejoins {
		w.pendingRejoin = true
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
