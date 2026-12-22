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
	EventEscanResult uint32 = 69

	EventStatusSuccess    uint32 = 0
	EventStatusNoNetworks uint32 = 3
	EventStatusAbort      uint32 = 4
	EventStatusPartial    uint32 = 8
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
	Data   []byte // what comes after the header, a part of the packet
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
		Data:   eventData(b),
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
	if err == nil {
		w.applyEvent(ev) // before the buffer its Data is in goes back
	}
	clear(buf.Bytes)
	w.repostCtrl(MsgEventPost, id, w.eventBufs)
	if err != nil {
		w.log("event: %v", err)
	}
}

func (w *Device) applyEvent(ev Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ev.Type != EventEscanResult {
		w.linkEvents++
	}
	switch ev.Type {
	case EventEscanResult:
		w.scanEvent(ev)
		return
	case EventSetSSID:
		if ev.Status == EventStatusSuccess {
			w.assocOK = true
		} else if ev.Status == EventStatusAbort {
			return // another command ended that join, not the network
		} else {
			w.joinFailed(ev)
			w.dropLink()
			return
		}
	case EventPSKSup:
		if ev.Status == EventFwsupCompleted {
			w.eapOK = true
		} else if ev.Status == EventFwsupTimeout {
			w.joinFailed(ev)
			w.dropLink()
			return
		}
	case EventDeauth, EventDeauthInd, EventDisassoc, EventDisassocInd:
		w.joinFailed(ev)
		w.dropLink()
		return
	case EventLink:
		if ev.Flags&EventFlagLink == 0 || ev.Status == EventStatusNoNetworks {
			w.joinFailed(ev)
			w.dropLink()
			return
		}
	}
	if w.assocOK && (w.joinPass == "" || w.eapOK) {
		if !w.associated {
			w.joins++
		}
		w.joinFail = ""
		w.linkUp = true
		w.associated = true
		w.rejoins = 0
		w.pendingRejoin = false
		if w.ssid != "" {
			w.state = fmt.Sprintf("connected to %q (%s)", w.ssid, netHardware(w.mac))
		}
	}
}

// eventData is what follows the event's header, as long as it says.
func eventData(b []byte) []byte {
	if len(b) < eventDataOff {
		return nil
	}
	n := binary.BigEndian.Uint32(b[eventDataLenAt:])
	return b[eventDataOff:][:min(uint64(n), uint64(len(b)-eventDataOff))]
}

// joinFailed notes why a join under way didn't work. The access point lets
// a station associate before it checks the passphrase, so a link lost
// between the two is most likely a wrong one.
func (w *Device) joinFailed(ev Event) {
	if w.associated || w.joinSSID == "" {
		return
	}
	switch {
	case w.joinPass != "" && (w.assocOK || ev.Type != EventSetSSID && keyReason(ev.Reason)):
		w.joinFail = "the password was not accepted"
	case ev.Status == EventStatusNoNetworks:
		w.joinFail = "no network of that name answered"
	default:
		w.joinFail = fmt.Sprintf("the network refused (event %d, status %d, reason %d)", ev.Type, ev.Status, ev.Reason)
	}
}

// keyReason says whether an 802.11 reason is what a station with the wrong
// key is sent away with: 2 (this Mac's router, after 8 s), 14 and 15 (the
// handshake failed or timed out), 23 (802.1X failed).
func keyReason(reason uint32) bool {
	return reason == 2 || reason == 14 || reason == 15 || reason == 23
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
