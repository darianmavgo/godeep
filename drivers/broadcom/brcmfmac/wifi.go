package brcmfmac

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"godeep/kernel/dma"
	"godeep/kernel/netdev"
)

// Broadcom FullMAC WLC IOCTL command codes (Linux brcmfmac/fwil.h).
const (
	WLC_UP           uint32 = 2
	WLC_DOWN         uint32 = 3
	WLC_SET_INFRA    uint32 = 20
	WLC_SET_AUTH     uint32 = 22
	WLC_SET_SSID     uint32 = 26
	WLC_SCAN         uint32 = 50
	WLC_DISASSOC     uint32 = 52
	WLC_SET_WSEC     uint32 = 134
	WLC_SET_WPA_AUTH uint32 = 165
	WLC_GET_VAR      uint32 = 262
	WLC_SET_VAR      uint32 = 263
	WLC_SET_WSEC_PMK uint32 = 268

	WSEC_NONE uint32 = 0
	WSEC_AES  uint32 = 4

	WPA_AUTH_DISABLED uint32 = 0
	WPA_AUTH_WPA2_PSK uint32 = 0x80

	rxBufSize = 2048
)

// errNotJoined is a send attempted before the firmware has associated.
// It is not netdev.ErrDown: the device is still the NIC, it just has no BSS yet.
var errNotJoined = errors.New("brcmfmac: not associated")

var _ netdev.NIC = (*Device)(nil)

// BSS describes one Wi-Fi access point discovered by Scan.
type BSS struct {
	SSID    string
	BSSID   [6]byte
	Channel uint8
	RSSI    int8
	WPA2    bool
}

// DerivePMK derives the 32-byte WPA2-PSK Pairwise Master Key using
// PBKDF2-HMAC-SHA1 (4096 iterations, IEEE 802.11i / RFC 2898) in pure Go.
func DerivePMK(passphrase, ssid string) [32]byte {
	var pmk [32]byte
	pass := []byte(passphrase)
	salt := []byte(ssid)
	for block := uint32(1); block <= 2; block++ {
		mac := hmac.New(sha1.New, pass)
		mac.Write(salt)
		var be [4]byte
		binary.BigEndian.PutUint32(be[:], block)
		mac.Write(be[:])
		u := mac.Sum(nil)
		t := append([]byte(nil), u...)
		for iter := 1; iter < 4096; iter++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		off := int(block-1) * 20
		copy(pmk[off:], t)
	}
	return pmk
}

// Ioctl sends a synchronous control-plane IOCTL request over H2D/D2H MsgBuf
// control rings and returns the firmware response bytes.
func (w *Device) Ioctl(ctx context.Context, cmd uint32, payload []byte, outLen int) ([]byte, error) {
	w.ioctlMu.Lock()
	defer w.ioctlMu.Unlock()

	if w.h2dCtrl == nil || w.d2hCtrl == nil || w.alloc == nil {
		return nil, errors.New("brcmfmac: control rings not initialized")
	}
	bufLen := max(len(payload), outLen)
	if bufLen < 64 {
		bufLen = 64
	}
	buf, err := w.alloc.Alloc(bufLen, 64)
	if err != nil {
		return nil, err
	}
	defer buf.Free()
	copy(buf.Bytes, payload)

	w.transID++
	tid := w.transID
	req := IoctlReq{
		IfIdx:      0,
		Cmd:        cmd,
		TransID:    tid,
		InputLen:   uint16(len(payload)),
		OutputLen:  uint16(outLen),
		ReqBufAddr: buf.Bus,
	}
	if err := w.h2dCtrl.Push(req.Marshal()); err != nil {
		return nil, err
	}
	w.ringDoorbell(H2D_RING_CTRL, w.h2dCtrl.WIdx)

	ictx, cancel := context.WithTimeout(ctx, IoctlTimeout)
	defer cancel()
	for {
		if raw, ok := w.d2hCtrl.Pop(); ok {
			if raw[0] == MsgEvent {
				w.noteEvent(raw)
				continue
			}
			resp, err := ParseIoctlResp(raw)
			if err != nil {
				continue
			}
			if resp.TransID != tid {
				continue
			}
			if resp.Status != 0 {
				return nil, fmt.Errorf("brcmfmac: ioctl %d failed: status %d", cmd, resp.Status)
			}
			n := min(int(resp.RespLen), len(buf.Bytes))
			return append([]byte(nil), buf.Bytes[:n]...), nil
		}
		t := time.NewTimer(time.Millisecond)
		select {
		case <-t.C:
		case <-ictx.Done():
			t.Stop()
			return nil, fmt.Errorf("brcmfmac: ioctl %d: %w", cmd, ictx.Err())
		}
	}
}

// GetVar reads a named firmware iovar (WLC_GET_VAR).
func (w *Device) GetVar(ctx context.Context, name string, outLen int) ([]byte, error) {
	req := append([]byte(name), 0)
	return w.Ioctl(ctx, WLC_GET_VAR, req, outLen)
}

// SetVar writes a named firmware iovar (WLC_SET_VAR).
func (w *Device) SetVar(ctx context.Context, name string, val []byte) error {
	req := make([]byte, len(name)+1+len(val))
	copy(req, name)
	copy(req[len(name)+1:], val)
	_, err := w.Ioctl(ctx, WLC_SET_VAR, req, 0)
	return err
}

// ReadMAC queries the firmware's cur_etheraddr iovar and caches the MAC.
func (w *Device) ReadMAC(ctx context.Context) ([6]byte, error) {
	b, err := w.GetVar(ctx, "cur_etheraddr", 6)
	if err != nil {
		return [6]byte{}, err
	}
	if len(b) < 6 {
		return [6]byte{}, errors.New("brcmfmac: short MAC address")
	}
	var mac [6]byte
	copy(mac[:], b[:6])
	w.mu.Lock()
	w.mac = mac
	w.mu.Unlock()
	return mac, nil
}

// Scan issues WLC_SCAN and decodes compact BSS records returned by firmware:
// each record is 42 bytes: [0:6] BSSID, [6] channel, [7] rssi (int8),
// [8] flags (bit 0 = WPA2), [9] ssidLen, [10:42] ssid.
func (w *Device) Scan(ctx context.Context) ([]BSS, error) {
	raw, err := w.Ioctl(ctx, WLC_SCAN, nil, 1024)
	if err != nil {
		return nil, err
	}
	var out []BSS
	for off := 0; off+42 <= len(raw); off += 42 {
		rec := raw[off : off+42]
		slen := int(rec[9])
		if slen > 32 {
			slen = 32
		}
		var bss BSS
		copy(bss.BSSID[:], rec[0:6])
		bss.Channel = rec[6]
		bss.RSSI = int8(rec[7])
		bss.WPA2 = rec[8]&1 != 0
		bss.SSID = string(rec[10 : 10+slen])
		out = append(out, bss)
	}
	return out, nil
}

// Connect joins an 802.11 infrastructure network (open or WPA2-PSK).
func (w *Device) Connect(ctx context.Context, ssid, passphrase string) error {
	if len(ssid) == 0 || len(ssid) > 32 {
		return fmt.Errorf("brcmfmac: invalid SSID length %d", len(ssid))
	}
	u32 := func(v uint32) []byte {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		return b[:]
	}
	if _, err := w.Ioctl(ctx, WLC_UP, nil, 0); err != nil {
		return err
	}
	if _, err := w.Ioctl(ctx, WLC_SET_INFRA, u32(1), 0); err != nil {
		return err
	}
	if passphrase != "" {
		if _, err := w.Ioctl(ctx, WLC_SET_WSEC, u32(WSEC_AES), 0); err != nil {
			return err
		}
		if _, err := w.Ioctl(ctx, WLC_SET_WPA_AUTH, u32(WPA_AUTH_WPA2_PSK), 0); err != nil {
			return err
		}
		pmk := DerivePMK(passphrase, ssid)
		// wsec_pmk_t: [0:2] key_len (32), [2:4] flags (1=passphrase/pmk), [4:36] PMK.
		var pmkReq [36]byte
		binary.LittleEndian.PutUint16(pmkReq[0:], 32)
		binary.LittleEndian.PutUint16(pmkReq[2:], 1)
		copy(pmkReq[4:], pmk[:])
		if _, err := w.Ioctl(ctx, WLC_SET_WSEC_PMK, pmkReq[:], 0); err != nil {
			return err
		}
	} else {
		if _, err := w.Ioctl(ctx, WLC_SET_WSEC, u32(WSEC_NONE), 0); err != nil {
			return err
		}
		if _, err := w.Ioctl(ctx, WLC_SET_WPA_AUTH, u32(WPA_AUTH_DISABLED), 0); err != nil {
			return err
		}
	}
	// wlc_ssid_t: [0:4] len, [4:36] ssid bytes.
	var ssidReq [36]byte
	binary.LittleEndian.PutUint32(ssidReq[0:], uint32(len(ssid)))
	copy(ssidReq[4:], ssid)
	if _, err := w.Ioctl(ctx, WLC_SET_SSID, ssidReq[:], 0); err != nil {
		return err
	}
	w.mu.Lock()
	w.ssid = ssid
	w.joinSSID = ssid
	w.joinPass = passphrase
	w.linkUp = true
	w.associated = false // until the firmware's link-up event
	w.rejoins = 0
	w.state = fmt.Sprintf("connected to %q (%s)", ssid, net.HardwareAddr(w.mac[:]))
	w.mu.Unlock()
	return nil
}

// Disconnect leaves the current Wi-Fi network.
func (w *Device) Disconnect(ctx context.Context) error {
	_, err := w.Ioctl(ctx, WLC_DISASSOC, nil, 0)
	w.mu.Lock()
	w.linkUp = false
	w.associated = false
	w.ssid = ""
	w.joinSSID = ""
	w.joinPass = ""
	w.pendingRejoin = false
	w.state = "disconnected"
	w.mu.Unlock()
	return err
}

func (w *Device) postRXBuffers(alloc *dma.Allocator, count int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rxSlots == nil {
		w.rxSlots = make(map[uint32]*dma.Buffer)
	}
	if w.txSlots == nil {
		w.txSlots = make(map[uint32]*dma.Buffer)
	}
	for i := 0; i < count; i++ {
		if err := w.postOneRXLocked(alloc); err != nil {
			return err
		}
	}
	w.ringDoorbell(H2D_RING_RXPOST, w.h2dRxPost.WIdx)
	return nil
}

func (w *Device) postOneRXLocked(alloc *dma.Allocator) error {
	buf, err := alloc.Alloc(rxBufSize, 64)
	if err != nil {
		return err
	}
	w.nextPktID++
	id := w.nextPktID
	item := make([]byte, H2DRxPostSize)
	item[0] = MsgRxBufPost
	binary.LittleEndian.PutUint32(item[8:], id)
	binary.LittleEndian.PutUint16(item[12:], rxBufSize)
	binary.LittleEndian.PutUint64(item[16:], buf.Bus)
	if err := w.h2dRxPost.Push(item); err != nil {
		buf.Free()
		return err
	}
	w.rxSlots[id] = buf
	return nil
}

// MAC implements netdev.NIC.
func (w *Device) MAC() [6]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mac
}

// LinkUp implements netdev.Link: joined to a network.
func (w *Device) LinkUp() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.linkUp
}

// Associated reports whether the firmware has said the join worked (a
// link-up event since the last Connect): what `wifi auto` waits for
// before it says it is connected.
func (w *Device) Associated() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.associated
}

// WiFiSnap is a copy of the radio's link. The tray reads this; it does not
// send ioctls. RSSI is not here: the firmware reports it on scan records,
// not on the associated link.
type WiFiSnap struct {
	Booted     bool
	LinkUp     bool
	Associated bool
	SSID       string
	State      string
}

// Snapshot copies the link under the device lock.
func (w *Device) Snapshot() WiFiSnap {
	w.mu.Lock()
	defer w.mu.Unlock()
	return WiFiSnap{
		Booted: w.booted, LinkUp: w.linkUp, Associated: w.associated,
		SSID: w.ssid, State: w.state,
	}
}

// MTU implements netdev.NIC.
func (w *Device) MTU() int { return 1500 }

// Send implements netdev.NIC by posting an Ethernet frame to the H2D TX flow ring.
func (w *Device) Send(ctx context.Context, frame []byte) error {
	w.mu.Lock()
	if !w.booted || w.h2dTxFlow == nil || w.alloc == nil {
		w.mu.Unlock()
		return netdev.ErrDown
	}
	if !w.linkUp {
		w.mu.Unlock()
		return errNotJoined
	}
	// Reclaim completed TX slots first.
	for w.d2hTxCpl != nil {
		raw, ok := w.d2hTxCpl.Pop()
		if !ok {
			break
		}
		if raw[0] == MsgTxStatus {
			pktID := binary.LittleEndian.Uint32(raw[8:])
			if b, ok := w.txSlots[pktID]; ok {
				b.Free()
				delete(w.txSlots, pktID)
			}
		}
	}
	buf, err := w.alloc.Alloc(max(len(frame), 64), 64)
	if err != nil {
		w.mu.Unlock()
		return err
	}
	copy(buf.Bytes, frame)
	w.nextPktID++
	id := w.nextPktID
	item := make([]byte, 48)
	item[0] = MsgTxPost
	binary.LittleEndian.PutUint32(item[8:], id)
	binary.LittleEndian.PutUint16(item[12:], uint16(len(frame)))
	binary.LittleEndian.PutUint64(item[24:], buf.Bus)
	if err := w.h2dTxFlow.Push(item); err != nil {
		buf.Free()
		w.mu.Unlock()
		return err
	}
	w.txSlots[id] = buf
	w.txFrames.Add(1)
	widx := w.h2dTxFlow.WIdx
	w.mu.Unlock()

	w.ringDoorbell(H2D_RING_TXFLOW, widx)
	return nil
}

// Recv implements netdev.NIC by polling D2H RX completions and reposting buffers.
func (w *Device) Recv(ctx context.Context) ([]byte, error) {
	for {
		w.mu.Lock()
		if !w.booted || w.d2hRxCpl == nil {
			w.mu.Unlock()
			return nil, netdev.ErrDown
		}
		if raw, ok := w.d2hRxCpl.Pop(); ok && raw[0] == MsgRxComplete {
			pktID := binary.LittleEndian.Uint32(raw[8:])
			dataLen := int(binary.LittleEndian.Uint16(raw[12:]))
			dataOff := int(binary.LittleEndian.Uint16(raw[14:]))
			if buf, exists := w.rxSlots[pktID]; exists {
				delete(w.rxSlots, pktID)
				var frame []byte
				if dataOff+dataLen <= len(buf.Bytes) && dataLen > 0 {
					frame = append([]byte(nil), buf.Bytes[dataOff:dataOff+dataLen]...)
					w.rxFrames.Add(1)
				}
				buf.Free()
				_ = w.postOneRXLocked(w.alloc)
				widx := w.h2dRxPost.WIdx
				w.mu.Unlock()
				w.ringDoorbell(H2D_RING_RXPOST, widx)
				if len(frame) > 0 {
					return frame, nil
				}
				continue
			}
		}
		w.mu.Unlock()

		t := time.NewTimer(time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
}
