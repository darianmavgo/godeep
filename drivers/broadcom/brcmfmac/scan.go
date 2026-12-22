package brcmfmac

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"time"
)

// Scanning is the firmware's "escan", as Linux does it (cfg80211.c
// brcmf_run_escan and brcmf_cfg80211_escan_handler, scan_param.c): the
// iovar starts the scan, then one event per access point (status PARTIAL)
// carries a struct brcmf_bss_info_le, and an event with another status ends
// it. The offsets below come from compiling Linux's structs.
const (
	escanStart     = 1
	escanSyncID    = 0x1234
	escanMaxVer    = 4
	escanTimeout   = 10 * time.Second // Linux's BRCMF_ESCAN_TIMER_INTERVAL_MS
	bssTypeAny     = 2
	eventDataOff   = 72 // Ethernet 14, vendor header 10, event message 48
	eventDataLenAt = 44

	bssFixedLen = 124 // through ie_length

	capPrivacy = 0x0010
	capIBSS    = 0x0002
)

// Security is what an access point asks for.
type Security uint8

const (
	Open Security = iota
	WEP
	WPA1       // the first WPA, TKIP
	WPA2PSK    // a passphrase
	WPA2WPA3   // a passphrase, either way
	WPA3       // SAE only
	Enterprise // a name and password for each person
	OWE        // open, but encrypted
)

func (s Security) String() string {
	return [...]string{"open", "WEP", "WPA", "WPA2", "WPA2/WPA3", "WPA3", "enterprise", "OWE"}[s]
}

// Joinable reports whether Connect can join such a network: the driver
// sets up open networks and WPA2 with a passphrase.
func (s Security) Joinable() bool { return s == Open || s.Passphrase() }

// Passphrase reports whether Connect needs one.
func (s Security) Passphrase() bool { return s == WPA2PSK || s == WPA2WPA3 }

// scanRun is a scan in progress. Device.mu guards it.
type scanRun struct {
	found map[[6]byte]BSS
	bad   int // records that didn't parse
	done  chan struct{}
	err   error
}

// encodeEscan is struct brcmf_escan_params_le for every channel and any
// network, with the scan parameters of version ver (scan_ver).
func encodeEscan(ver uint16) ([]byte, error) {
	var ssid, size int // where the parameters' SSID is, and their length
	switch ver {
	case 1:
		ssid, size = 0, 64
	case 2, 3:
		ssid, size = 4, 72
	case 4:
		ssid, size = 4, 76
	default:
		return nil, fmt.Errorf("brcmfmac: scan parameters version %d", ver)
	}
	le := binary.LittleEndian
	b := make([]byte, 8+size)
	le.PutUint32(b[0:], uint32(ver))
	le.PutUint16(b[4:], escanStart)
	le.PutUint16(b[6:], escanSyncID)
	p := b[8:]
	if ver >= 2 {
		le.PutUint16(p[0:], ver)
		le.PutUint16(p[2:], uint16(size))
	}
	for i := range 6 {
		p[ssid+36+i] = 0xff // any BSSID; the SSID of length 0 is any name
	}
	p[ssid+42] = bssTypeAny
	// scan type 0: active. nprobes, active, passive and home time: the
	// firmware's own. channel_num 0: every channel.
	for at := size - 20; at < size-4; at += 4 {
		le.PutUint32(p[at:], 0xffffffff)
	}
	return b, nil
}

// parseEscan is the access point in one PARTIAL event's data.
func parseEscan(data []byte) (BSS, error) {
	le := binary.LittleEndian
	if len(data) < 12+bssFixedLen {
		return BSS{}, fmt.Errorf("brcmfmac: scan result of %d bytes", len(data))
	}
	if n := le.Uint16(data[10:]); n != 1 {
		return BSS{}, fmt.Errorf("brcmfmac: scan result with %d access points", n)
	}
	buflen := le.Uint32(data)
	b := data[12:]
	length := le.Uint32(b[4:])
	if uint64(buflen) > uint64(len(data)) || length < bssFixedLen || uint64(length)+12 != uint64(buflen) {
		return BSS{}, fmt.Errorf("brcmfmac: scan result lengths %d and %d in %d bytes", buflen, length, len(data))
	}
	b = b[:length]
	slen := int(b[18])
	if slen > 32 {
		return BSS{}, fmt.Errorf("brcmfmac: SSID of %d bytes", slen)
	}
	capab := le.Uint16(b[16:])
	if capab&capIBSS != 0 {
		return BSS{}, errors.New("brcmfmac: not an access point")
	}
	var bss BSS
	copy(bss.BSSID[:], b[8:14])
	bss.SSID = string(b[19 : 19+slen])
	bss.Channel = b[88]
	if bss.Channel == 0 {
		bss.Channel = uint8(le.Uint16(b[72:])) // chanspec
	}
	bss.Band = band(le.Uint16(b[72:]))
	bss.RSSI = int8(max(-128, min(0, int(int16(le.Uint16(b[78:]))))))
	ieOff, ieLen := uint64(le.Uint16(b[116:])), uint64(le.Uint32(b[120:]))
	if ieOff < bssFixedLen || ieOff+ieLen > uint64(len(b)) {
		return BSS{}, fmt.Errorf("brcmfmac: elements at %d+%d in a record of %d bytes", ieOff, ieLen, len(b))
	}
	bss.Security = securityOf(b[ieOff:ieOff+ieLen], capab&capPrivacy != 0)
	bss.WPA2 = bss.Security.Passphrase()
	return bss, nil
}

// band is a chanspec's: 2, 5 or 6 (GHz). BCM4387 has the 802.11ac encoding.
func band(chanspec uint16) uint8 {
	switch chanspec & 0xc000 {
	case 0x0000:
		return 2
	case 0x4000:
		return 6
	case 0xc000:
		return 5
	}
	return 0
}

// securityOf reads the RSN and WPA elements (IEEE 802.11 9.4.2).
func securityOf(ies []byte, privacy bool) Security {
	var wpa1 bool
	for len(ies) >= 2 {
		id, n := ies[0], int(ies[1])
		if 2+n > len(ies) {
			break
		}
		v := ies[2 : 2+n]
		ies = ies[2+n:]
		switch {
		case id == 48:
			if s, ok := rsnSecurity(v); ok {
				return s
			}
		case id == 221 && n >= 4 && v[0] == 0x00 && v[1] == 0x50 && v[2] == 0xf2 && v[3] == 1:
			wpa1 = true
		}
	}
	switch {
	case wpa1:
		return WPA1
	case privacy:
		return WEP
	}
	return Open
}

// rsnSecurity reads an RSN element's key management suites.
func rsnSecurity(v []byte) (Security, bool) {
	le := binary.LittleEndian
	at := 2 + 4 // version, group cipher
	if len(v) < at+2 {
		return 0, false
	}
	at += 2 + 4*int(le.Uint16(v[at:])) // pairwise ciphers
	if len(v) < at+2 {
		return 0, false
	}
	n := int(le.Uint16(v[at:]))
	at += 2
	var psk, sae, owe, other bool
	for ; n > 0 && len(v) >= at+4; n, at = n-1, at+4 {
		if v[at] != 0x00 || v[at+1] != 0x0f || v[at+2] != 0xac {
			other = true
			continue
		}
		switch v[at+3] {
		case 2, 4, 6:
			psk = true
		case 8, 9, 24, 25:
			sae = true
		case 18:
			owe = true
		default:
			other = true
		}
	}
	switch {
	case psk && sae:
		return WPA2WPA3, true
	case psk:
		return WPA2PSK, true
	case sae:
		return WPA3, true
	case owe:
		return OWE, true
	case other:
		return Enterprise, true
	}
	return 0, false
}

var errScanBusy = errors.New("brcmfmac: a scan is already running")

// Scan finds the access points in range: about two seconds. The strongest
// first; one name can have several.
func (w *Device) Scan(ctx context.Context) ([]BSS, error) {
	w.mu.Lock()
	if w.off {
		w.mu.Unlock()
		return nil, ErrOff
	}
	if w.joinSSID != "" && !w.associated && time.Since(w.joinAt) < joinPatience {
		w.mu.Unlock()
		return nil, errors.New("brcmfmac: joining a network, can't scan now")
	}
	if w.scan != nil {
		w.mu.Unlock()
		return nil, errScanBusy
	}
	run := &scanRun{found: map[[6]byte]BSS{}, done: make(chan struct{})}
	w.scan = run
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.scan = nil
		w.mu.Unlock()
	}()

	ver := uint16(1)
	if b, err := w.GetVar(ctx, "scan_ver", 64); err == nil && len(b) >= 6 {
		if v := binary.LittleEndian.Uint16(b[4:]); v >= 1 && v <= escanMaxVer {
			ver = v
		}
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	req, err := encodeEscan(ver)
	if err != nil {
		return nil, err
	}
	// Linux keeps the radio from sleeping between channels.
	_ = w.setVarInt(ctx, "mpc", 0)
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), IoctlTimeout)
		_ = w.setVarInt(c, "mpc", 1)
		cancel()
	}()
	if err := w.SetVar(ctx, "escan", req); err != nil {
		return nil, fmt.Errorf("brcmfmac: escan (parameters version %d): %w", ver, err)
	}
	t := time.NewTimer(escanTimeout)
	defer t.Stop()
	select {
	case <-run.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		err = errors.New("brcmfmac: the firmware didn't end the scan")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil {
		err = run.err
	}
	out := make([]BSS, 0, len(run.found))
	for _, b := range run.found {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RSSI != out[j].RSSI {
			return out[i].RSSI > out[j].RSSI
		}
		return out[i].SSID < out[j].SSID
	})
	w.log("scan (parameters version %d): %d access points, %d records not understood", ver, len(out), run.bad)
	if len(out) > 0 {
		err = nil // what was heard is good, however the scan ended
	}
	return out, err
}

// scanEvent takes an ESCAN_RESULT event. The caller holds mu.
func (w *Device) scanEvent(ev Event) {
	run := w.scan
	if run == nil {
		return
	}
	if ev.Status == EventStatusPartial {
		bss, err := parseEscan(ev.Data)
		if err != nil {
			run.bad++
			return
		}
		if old, ok := run.found[bss.BSSID]; !ok || bss.RSSI > old.RSSI || old.SSID == "" {
			run.found[bss.BSSID] = bss
		}
		return
	}
	select {
	case <-run.done:
		return
	default:
	}
	if ev.Status != EventStatusSuccess {
		run.err = fmt.Errorf("brcmfmac: the scan ended with status %d", ev.Status)
	}
	close(run.done)
}
