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
	WLC_UP                    uint32 = 2
	WLC_DOWN                  uint32 = 3
	WLC_SET_INFRA             uint32 = 20
	WLC_SET_AUTH              uint32 = 22
	WLC_SET_SSID              uint32 = 26
	WLC_DISASSOC              uint32 = 52
	WLC_SET_PM                uint32 = 86
	WLC_SET_WSEC              uint32 = 134
	WLC_SET_WPA_AUTH          uint32 = 165
	WLC_SET_SCAN_CHANNEL_TIME uint32 = 185
	WLC_SET_SCAN_UNASSOC_TIME uint32 = 187
	WLC_SET_FAKEFRAG          uint32 = 219
	WLC_SET_SCAN_PASSIVE_TIME uint32 = 258
	WLC_GET_VAR               uint32 = 262
	WLC_SET_VAR               uint32 = 263
	WLC_SET_WSEC_PMK          uint32 = 268

	WSEC_NONE uint32 = 0
	WSEC_AES  uint32 = 4 // AES_ENABLED

	WPA_AUTH_DISABLED uint32 = 0
	WPA_AUTH_WPA2_PSK uint32 = 0x80 // WPA2_AUTH_PSK

	// PM_OFF. The radio stays awake through the 4-way handshake.
	pmOff uint32 = 0

	rxBufSize = 2048
)

// errPMKTooLong is a PMK that does not fit brcmf_wsec_pmk_le.key.
var errPMKTooLong = errors.New("brcmfmac: PMK longer than 128 bytes")

// errNotJoined is a send attempted before the firmware has associated.
// It is not netdev.ErrDown: the device is still the NIC, it just has no BSS yet.
var errNotJoined = errors.New("brcmfmac: not associated")

var _ netdev.NIC = (*Device)(nil)

// BSS describes one Wi-Fi access point discovered by Scan.
type BSS struct {
	SSID     string
	BSSID    [6]byte
	Channel  uint8
	Band     uint8 // 2, 5 or 6 GHz; 0 if not known
	RSSI     int8
	WPA2     bool // Security.Passphrase
	Security Security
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

// Ioctl sends a synchronous control-plane IOCTL request over the H2D control
// ring and returns the firmware response bytes. The response is in the
// posted ioctl-response buffer named by the completion's request id, not
// in the request buffer.
func (w *Device) Ioctl(ctx context.Context, cmd uint32, payload []byte, outLen int) ([]byte, error) {
	w.ioctlMu.Lock()
	defer w.ioctlMu.Unlock()
	return w.ioctlLocked(ctx, cmd, payload, outLen)
}

func (w *Device) ioctlLocked(ctx context.Context, cmd uint32, payload []byte, outLen int) ([]byte, error) {
	if w.h2dCtrl == nil || w.d2hCtrl == nil || w.alloc == nil {
		return nil, errors.New("brcmfmac: control rings not initialized")
	}
	if len(payload) > CtrlBufLen {
		return nil, fmt.Errorf("brcmfmac: ioctl payload %d exceeds %d", len(payload), CtrlBufLen)
	}
	bufLen := max(len(payload), 64)
	buf, err := w.alloc.Alloc(bufLen, 64)
	if err != nil {
		return nil, err
	}
	defer buf.Free()
	copy(buf.Bytes, payload)

	w.transID++
	tid := w.transID
	outN := max(len(payload), outLen)
	if outN > CtrlBufLen {
		outN = CtrlBufLen
	}
	req := IoctlReq{
		Cmd:       cmd,
		TransID:   tid,
		InputLen:  uint16(len(payload)),
		OutputLen: uint16(outN),
		BufAddr:   buf.Bus,
	}
	if err := w.push(w.h2dCtrl, req.Marshal(), true); err != nil {
		return nil, err
	}

	ictx, cancel := context.WithTimeout(ctx, IoctlTimeout)
	defer cancel()
	var got []byte
	err = w.waitCtrl(ictx, func(raw []byte) (bool, error) {
		if raw[0] != MsgIoctlCmplt {
			return false, nil
		}
		resp, perr := ParseIoctlResp(raw)
		if perr != nil || resp.TransID != tid {
			return false, nil
		}
		if resp.Status != 0 {
			return true, fmt.Errorf("brcmfmac: ioctl %d failed: status %d", cmd, resp.Status)
		}
		var terr error
		got, terr = w.takeIoctlResp(resp)
		return true, terr
	})
	if err != nil {
		return nil, fmt.Errorf("brcmfmac: ioctl %d: %w", cmd, err)
	}
	return got, nil
}

// waitCtrl pulls D2H control items until match is done. Events are
// delivered along the way. The caller holds ioctlMu.
func (w *Device) waitCtrl(ctx context.Context, match func(raw []byte) (bool, error)) error {
	for {
		if raw, ok := w.pull(w.d2hCtrl); ok {
			if raw[0] == MsgEvent {
				w.deliverEvent(raw)
			}
			done, err := match(raw)
			if raw[0] == MsgIoctlCmplt && len(raw) >= 8 {
				// The firmware filled this buffer. Put it back whether or not
				// this waiter wanted the completion.
				w.repostCtrl(MsgIoctlRespPost, binary.LittleEndian.Uint32(raw[4:]), w.ioctlBufs)
			}
			if done || err != nil {
				return err
			}
			continue
		}
		t := time.NewTimer(time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

func (w *Device) takeIoctlResp(resp IoctlResp) ([]byte, error) {
	buf := w.ioctlBufs[resp.RequestID]
	if buf == nil {
		if resp.RespLen == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("brcmfmac: ioctl response buffer %d missing", resp.RequestID)
	}
	n := int(resp.RespLen)
	if n > len(buf.Bytes) {
		n = len(buf.Bytes)
	}
	out := append([]byte(nil), buf.Bytes[:n]...)
	clear(buf.Bytes[:n])
	return out, nil
}

func (w *Device) repostCtrl(kind uint8, id uint32, slots map[uint32]*dma.Buffer) {
	buf := slots[id]
	if buf == nil || w.h2dCtrl == nil {
		return
	}
	_ = w.push(w.h2dCtrl, ctrlPostItem(kind, id, buf.Bus, uint16(len(buf.Bytes))), true)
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

// setVarInt writes a little-endian int iovar (WLC_SET_VAR). On bsscfg 0
// this is also what Linux's brcmf_fil_bsscfg_int_set sends.
func (w *Device) setVarInt(ctx context.Context, name string, v uint32) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return w.SetVar(ctx, name, b[:])
}

// cmdInt sends a firmware command with a 4-byte little-endian argument,
// which is what brcmf_fil_cmd_int_set does.
func (w *Device) cmdInt(ctx context.Context, cmd, v uint32) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	_, err := w.Ioctl(ctx, cmd, b[:], 0)
	return err
}

// prepareStation is the station setup Linux does before the first connect:
// radio up, infrastructure mode, power save off, scan dwells, the default
// join preference, and the WCC event mask. It runs once from bringUp.
func (w *Device) prepareStation(ctx context.Context) error {
	steps := []struct {
		name string
		fn   func() error
	}{
		{"up", func() error { return w.cmdInt(ctx, WLC_UP, 0) }},
		{"infra", func() error { return w.cmdInt(ctx, WLC_SET_INFRA, 1) }},
		{"pm", func() error { return w.cmdInt(ctx, WLC_SET_PM, pmOff) }},
		{"scan channel time", func() error { return w.cmdInt(ctx, WLC_SET_SCAN_CHANNEL_TIME, 40) }},
		{"scan unassoc time", func() error { return w.cmdInt(ctx, WLC_SET_SCAN_UNASSOC_TIME, 40) }},
		{"scan passive time", func() error { return w.cmdInt(ctx, WLC_SET_SCAN_PASSIVE_TIME, 120) }},
		{"frameburst", func() error { return w.cmdInt(ctx, WLC_SET_FAKEFRAG, 1) }},
		{"mpc", func() error { return w.setVarInt(ctx, "mpc", 1) }},
		{"join_pref", func() error { return w.SetVar(ctx, "join_pref", encodeJoinPref()) }},
		{"event_msgs", func() error { return w.SetVar(ctx, "event_msgs", wccEventMask()) }},
	}
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return fmt.Errorf("brcmfmac: station %s: %w", s.name, err)
		}
	}
	return nil
}

// Connect joins an 802.11 infrastructure network (open or WPA2-PSK).
// The join target is recorded before the join command so a SET_SSID or
// PSK_SUP event that arrives while that ioctl is completing still counts.
// The link stays down until those events say the join finished.
// A call from the shell or wifi auto starts the rejoin budget over.
func (w *Device) Connect(ctx context.Context, ssid, passphrase string) error {
	if err := w.leaveFirst(ctx); err != nil {
		return err
	}
	return w.join(ctx, ssid, passphrase, true)
}

// How long the firmware may go on about a link that was left: until it says
// nothing for leaveQuiet, at most leaveMost.
const (
	leaveQuiet = 200 * time.Millisecond
	leaveMost  = time.Second
)

// leaveFirst ends the link or join there is and waits for its last events.
// Otherwise its "link down" arrives after the new join was sent and reads
// as that network's refusal (native boot 2026-12-17).
func (w *Device) leaveFirst(ctx context.Context) error {
	w.mu.Lock()
	busy := !w.off && (w.linkUp || w.assocOK || w.joinSSID != "")
	w.mu.Unlock()
	if !busy {
		return nil
	}
	if err := w.GiveUp(ctx); err != nil {
		return err
	}
	start := time.Now()
	last, at := uint64(0), start
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for {
		w.mu.Lock()
		n := w.linkEvents
		w.mu.Unlock()
		if n != last {
			last, at = n, time.Now()
		}
		if time.Since(at) >= leaveQuiet || time.Since(start) >= leaveMost {
			return nil
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// join sends one join. fresh is a new request. serve's retry passes
// fresh=false: takeRejoin has already counted the attempt, and clearing
// rejoins here made every link-down look like the first, so the 2ms serve
// loop joined forever (native console 2026-12-14, log.txt wrapped).
func (w *Device) join(ctx context.Context, ssid, passphrase string, fresh bool) error {
	if len(ssid) == 0 || len(ssid) > 32 {
		return fmt.Errorf("brcmfmac: invalid SSID length %d", len(ssid))
	}
	w.mu.Lock()
	off := w.off
	w.mu.Unlock()
	if off {
		return ErrOff
	}
	if passphrase != "" {
		if err := w.armWPA2(ctx); err != nil {
			return err
		}
		pmk := DerivePMK(passphrase, ssid)
		body, err := encodeWsecPMK(pmk[:])
		if err != nil {
			return err
		}
		if _, err := w.Ioctl(ctx, WLC_SET_WSEC_PMK, body, 0); err != nil {
			return err
		}
	} else if err := w.armOpen(ctx); err != nil {
		return err
	}
	w.log("%s", w.noteJoin(ssid, passphrase, fresh))

	if err := w.SetVar(ctx, "join", encodeExtJoin(ssid)); err != nil {
		w.log("join iovar: %v; trying SET_SSID", err)
		if _, err2 := w.Ioctl(ctx, WLC_SET_SSID, encodeSSID(ssid), 0); err2 != nil {
			w.forgetJoin()
			return err2
		}
	}
	return nil
}

// noteJoin records the join target and returns the line to log. A fresh
// request zeroes the rejoin count. A retry leaves the count takeRejoin set.
func (w *Device) noteJoin(ssid, passphrase string, fresh bool) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ssid = ssid
	w.joinSSID = ssid
	w.joinPass = passphrase
	w.linkUp = false
	w.associated = false // until SET_SSID and, for WPA, PSK_SUP
	w.assocOK = false
	w.eapOK = false
	if fresh {
		w.rejoins = 0
		w.joinFail = ""
		w.joinAt = time.Now()
		w.left = false
	}
	w.pendingRejoin = false
	mac := net.HardwareAddr(w.mac[:])
	if fresh {
		w.state = fmt.Sprintf("joining %q (%s)", ssid, mac)
	} else {
		w.state = fmt.Sprintf("rejoin %d of %d %q (%s)", w.rejoins, maxRejoins, ssid, mac)
	}
	return w.state
}

// armWPA2 enables the firmware's WPA2-PSK supplicant. The order matches
// brcmf_cfg80211_connect: wpa version, open-system auth, AES, then the
// AKM narrowed to WPA2-PSK, then sup_wpa.
func (w *Device) armWPA2(ctx context.Context) error {
	if err := w.setVarInt(ctx, "wpa_auth", WPA_AUTH_WPA2_PSK|wpa2AuthUnspecified); err != nil {
		return err
	}
	if err := w.setVarInt(ctx, "auth", 0); err != nil {
		return err
	}
	if err := w.setVarInt(ctx, "wsec", WSEC_AES); err != nil {
		return err
	}
	if err := w.setVarInt(ctx, "wpa_auth", WPA_AUTH_WPA2_PSK); err != nil {
		return err
	}
	return w.setVarInt(ctx, "sup_wpa", 1)
}

func (w *Device) armOpen(ctx context.Context) error {
	if err := w.setVarInt(ctx, "wpa_auth", WPA_AUTH_DISABLED); err != nil {
		return err
	}
	if err := w.setVarInt(ctx, "auth", 0); err != nil {
		return err
	}
	return w.setVarInt(ctx, "wsec", WSEC_NONE)
}

func (w *Device) forgetJoin() {
	w.mu.Lock()
	w.joinSSID = ""
	w.joinPass = ""
	w.linkUp = false
	w.associated = false
	w.assocOK = false
	w.eapOK = false
	w.pendingRejoin = false
	w.state = "join failed"
	w.mu.Unlock()
}

// joinPatience is how long a join may take before it counts as failed.
const joinPatience = 20 * time.Second

// ErrOff is what Scan and Connect say while the radio is turned off.
var ErrOff = errors.New("Wi-Fi is turned off")

// SetPower turns the radio off (after leaving the network) or on again.
// The firmware keeps running either way.
func (w *Device) SetPower(ctx context.Context, on bool) error {
	w.mu.Lock()
	same := w.off == !on
	if !on {
		w.off = true // nothing joins or scans from here on
	}
	w.mu.Unlock()
	if same {
		return nil
	}
	if !on {
		err := w.GiveUp(ctx)
		if _, e := w.Ioctl(ctx, WLC_DOWN, nil, 0); e != nil {
			err = e
		}
		w.mu.Lock()
		w.state = "turned off"
		w.mu.Unlock()
		return err
	}
	if err := w.prepareStation(ctx); err != nil {
		return err
	}
	w.mu.Lock()
	w.off = false
	w.state = "not associated"
	w.mu.Unlock()
	return nil
}

// Joins counts the joins that worked (netdev.Joiner).
func (w *Device) Joins() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.joins
}

// GiveUp ends a join that didn't work, so the driver stops trying it.
func (w *Device) GiveUp(ctx context.Context) error {
	err := w.Disconnect(ctx)
	w.mu.Lock()
	w.left = false
	w.mu.Unlock()
	return err
}

// Disconnect leaves the current Wi-Fi network.
func (w *Device) Disconnect(ctx context.Context) error {
	_, err := w.Ioctl(ctx, WLC_DISASSOC, nil, 0)
	w.mu.Lock()
	w.linkUp = false
	w.associated = false
	w.assocOK = false
	w.eapOK = false
	w.ssid = ""
	w.joinSSID = ""
	w.joinPass = ""
	w.joinFail = ""
	w.left = true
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
		if err := w.postOneRXLocked(alloc, false); err != nil {
			return err
		}
	}
	w.ringBell()
	return nil
}

func (w *Device) postOneRXLocked(alloc *dma.Allocator, bell bool) error {
	buf, err := alloc.Alloc(rxBufSize, 64)
	if err != nil {
		return err
	}
	id := w.allocPktID()
	item := rxPostItem(id, buf.Bus, rxBufSize)
	if err := w.push(w.h2dRxPost, item, bell); err != nil {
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
	Off        bool   // turned off by the person
	Left       bool   // the person left the network: nothing should join by itself
	Joining    bool   // a join is under way
	Failed     string // why the last join didn't work, for people
}

// Snapshot copies the link under the device lock.
func (w *Device) Snapshot() WiFiSnap {
	w.mu.Lock()
	defer w.mu.Unlock()
	return WiFiSnap{
		Booted: w.booted, LinkUp: w.linkUp, Associated: w.associated,
		SSID: w.ssid, State: w.state, Off: w.off, Left: w.left, Failed: w.joinFail,
		Joining: w.joinSSID != "" && !w.associated && w.joinFail == "" && time.Since(w.joinAt) < joinPatience,
	}
}

// MTU implements netdev.NIC.
func (w *Device) MTU() int { return 1500 }

// Send implements netdev.NIC by posting an Ethernet frame on a TX flow ring.
// The ring for the frame's destination is opened on first use.
func (w *Device) Send(ctx context.Context, frame []byte) error {
	w.mu.Lock()
	booted, up := w.booted, w.linkUp
	mac := w.mac
	w.mu.Unlock()
	if !booted || w.alloc == nil {
		return netdev.ErrDown
	}
	if !up {
		return errNotJoined
	}
	if len(frame) < 14 {
		return errors.New("brcmfmac: short ethernet frame")
	}
	var da [6]byte
	copy(da[:], frame[:6])
	ring, err := w.flowFor(ctx, mac, da)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reclaimTX()
	buf, err := w.alloc.Alloc(max(len(frame), 64), 64)
	if err != nil {
		return err
	}
	copy(buf.Bytes, frame)
	id := w.allocPktID()
	item, err := txPostItem(id, 0, frame, buf.Bus+14)
	if err != nil {
		buf.Free()
		return err
	}
	if err := w.push(ring, item, true); err != nil {
		buf.Free()
		return err
	}
	if w.txSlots == nil {
		w.txSlots = map[uint32]*dma.Buffer{}
	}
	w.txSlots[id] = buf
	w.txFrames.Add(1)
	return nil
}

func (w *Device) reclaimTX() {
	for {
		raw, ok := w.pull(w.d2hTxCpl)
		if !ok {
			return
		}
		if raw[0] != MsgTxStatus || len(raw) < 8 {
			continue
		}
		// Linux stores pktid+1 in request_id and subtracts 1 on completion.
		pktID := binary.LittleEndian.Uint32(raw[4:]) - 1
		if b, ok := w.txSlots[pktID]; ok {
			b.Free()
			delete(w.txSlots, pktID)
		}
	}
}

// flowFor returns the TX flow ring for da, creating it if the firmware has
// not been asked yet. Creation uses the control ring, so it takes ioctlMu
// and must not run while w.mu is held.
func (w *Device) flowFor(ctx context.Context, sa, da [6]byte) (*Ring, error) {
	w.mu.Lock()
	if w.flows != nil {
		if r := w.flows[da]; r != nil {
			w.mu.Unlock()
			return r, nil
		}
	}
	w.mu.Unlock()

	w.ioctlMu.Lock()
	defer w.ioctlMu.Unlock()
	w.mu.Lock()
	if w.flows != nil {
		if r := w.flows[da]; r != nil {
			w.mu.Unlock()
			return r, nil
		}
	}
	if int(w.nextFlow) >= w.maxFlow {
		w.mu.Unlock()
		return nil, errors.New("brcmfmac: no free TX flow ring")
	}
	id := w.nextFlow
	w.mu.Unlock()

	ring, err := NewRing(w.alloc, TxFlowItemSize, 512)
	if err != nil {
		return nil, err
	}
	ring.H2D = true
	ring.WOff = w.flowW + uint32(id)*w.idxStride
	ring.ROff = w.flowR + uint32(id)*w.idxStride
	item := flowCreateItem(id, sa, da, 512, TxFlowItemSize, ring.Buf.Bus)
	if err := w.push(w.h2dCtrl, item, true); err != nil {
		ring.Free()
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, IoctlTimeout)
	defer cancel()
	var status int16 = -1
	err = w.waitCtrl(cctx, func(raw []byte) (bool, error) {
		if raw[0] != MsgFlowCreateCpl || len(raw) < 12 {
			return false, nil
		}
		got := binary.LittleEndian.Uint16(raw[10:])
		if got != id+2 {
			return false, nil
		}
		status = int16(binary.LittleEndian.Uint16(raw[8:]))
		return true, nil
	})
	if err != nil {
		ring.Free()
		return nil, fmt.Errorf("brcmfmac: flow ring: %w", err)
	}
	if status != 0 {
		ring.Free()
		return nil, fmt.Errorf("brcmfmac: flow ring create status %d", status)
	}
	w.mu.Lock()
	if w.flows == nil {
		w.flows = map[[6]byte]*Ring{}
	}
	w.flows[da] = ring
	w.nextFlow++
	w.mu.Unlock()
	return ring, nil
}

// Recv implements netdev.NIC by polling D2H RX completions and reposting buffers.
func (w *Device) Recv(ctx context.Context) ([]byte, error) {
	for {
		w.mu.Lock()
		if !w.booted || w.d2hRxCpl == nil {
			w.mu.Unlock()
			return nil, netdev.ErrDown
		}
		if raw, ok := w.pull(w.d2hRxCpl); ok && raw[0] == MsgRxComplete && len(raw) >= 18 {
			pktID := binary.LittleEndian.Uint32(raw[4:])
			dataLen := int(binary.LittleEndian.Uint16(raw[14:]))
			dataOff := int(binary.LittleEndian.Uint16(raw[16:]))
			if dataOff == 0 {
				dataOff = int(w.rxDataOff)
			}
			if buf, exists := w.rxSlots[pktID]; exists {
				delete(w.rxSlots, pktID)
				var frame []byte
				if dataOff+dataLen <= len(buf.Bytes) && dataLen > 0 {
					frame = append([]byte(nil), buf.Bytes[dataOff:dataOff+dataLen]...)
					w.rxFrames.Add(1)
				}
				buf.Free()
				_ = w.postOneRXLocked(w.alloc, true)
				w.mu.Unlock()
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
