package brcmfmac

import "encoding/binary"

// Join payloads follow Linux v6.12 brcmfmac (cfg80211.c brcmf_cfg80211_connect,
// fwil.c, fwil_types.h, common.c brcmf_c_set_joinpref_default, fweh.c).
// The primary interface is bsscfg 0, so a bsscfg iovar is a plain iovar
// ("name\0" + value). Offsets were checked against the C structs with the
// platform ABI (ssid 36, scan params 20, ext join without a channel 68,
// wsec_pmk 132).

const (
	// wsecPMKLen is sizeof(struct brcmf_wsec_pmk_le): key_len, flags, key[128].
	wsecPMKLen = 132
	// extJoinLen is the join iovar length with no channel hint:
	// offsetof(ext_join, assoc) + offsetof(assoc, chanspec_list).
	extJoinLen   = 68
	ssidParamLen = 36

	// WPA2 authentication bits (brcmu_wifi.h). WPA2-PSK is 0x80, already
	// WPA_AUTH_WPA2_PSK. Linux sets both, then narrows to PSK.
	wpa2AuthUnspecified uint32 = 0x0040

	// WCC firmware (this Mac's BCM4387) accepts an event_msgs mask of
	// DIV_ROUND_UP(BRCMF_WCC_E_LAST, 8) bytes. BRCMF_WCC_E_LAST is 213.
	wccEventMaskLen = 27

	joinPrefRSSI      = 1
	joinPrefRSSIDelta = 4
	wlcBand5G         = 1
	joinPrefRSSIBoost = 8
)

// encodeWsecPMK is struct brcmf_wsec_pmk_le with flags 0. Linux's
// brcmf_set_pmk sends sizeof(pmk), not a 36-byte prefix, and flags 0
// (the PMK itself, not a passphrase).
func encodeWsecPMK(pmk []byte) ([]byte, error) {
	if len(pmk) > 128 {
		return nil, errPMKTooLong
	}
	b := make([]byte, wsecPMKLen)
	binary.LittleEndian.PutUint16(b[0:], uint16(len(pmk)))
	copy(b[4:], pmk)
	return b, nil
}

// encodeExtJoin is the "join" iovar for an SSID with no BSSID and no
// channel: scan_type and dwells are -1, the BSSID is the broadcast
// address, and chanspec_num is 0. The chanspec list is not included.
func encodeExtJoin(ssid string) []byte {
	b := make([]byte, extJoinLen)
	binary.LittleEndian.PutUint32(b[0:], uint32(len(ssid)))
	copy(b[4:36], ssid)
	b[36] = 0xff // scan_type = -1
	for _, off := range []int{40, 44, 48, 52} {
		binary.LittleEndian.PutUint32(b[off:], 0xffffffff)
	}
	for i := 56; i < 62; i++ {
		b[i] = 0xff // broadcast BSSID
	}
	return b
}

// encodeSSID is struct brcmf_ssid_le. With no channel, Linux's SET_SSID
// fallback sends only this (the broadcast BSSID it writes sits past the
// length it passes to the ioctl).
func encodeSSID(ssid string) []byte {
	b := make([]byte, ssidParamLen)
	binary.LittleEndian.PutUint32(b[0:], uint32(len(ssid)))
	copy(b[4:], ssid)
	return b
}

// encodeJoinPref is Linux's default: prefer 5 GHz by 8 dB, then RSSI.
func encodeJoinPref() []byte {
	return []byte{
		joinPrefRSSIDelta, 2, joinPrefRSSIBoost, wlcBand5G,
		joinPrefRSSI, 2, 0, 0,
	}
}

// wccEventMask enables the events the link state machine reads, plus IF.
// Bits are the Broadcom setbit order: bit i is byte i/8, mask 1<<(i%8).
func wccEventMask() []byte {
	m := make([]byte, wccEventMaskLen)
	for _, bit := range []int{
		int(EventSetSSID),
		int(EventDeauth),
		int(EventDeauthInd),
		int(EventDisassoc),
		int(EventDisassocInd),
		int(EventLink),
		int(EventPSKSup),
		int(EventEscanResult),
		54, // BRCMF_E_IF
	} {
		m[bit/8] |= 1 << (bit % 8)
	}
	return m
}
