package brcmfmac

import (
	"encoding/binary"
	"strings"
	"testing"
)

// record builds one escan result as the firmware sends it: the offsets come
// from compiling Linux's struct brcmf_escan_result_le and brcmf_bss_info_le.
func record(ssid string, mac byte, rssi int16, chanspec uint16, ch uint8, capab uint16, ies []byte) []byte {
	le := binary.LittleEndian
	b := make([]byte, 12+128+len(ies)) // the record is longer than its known fields
	le.PutUint32(b[0:], uint32(len(b)))
	le.PutUint16(b[8:], escanSyncID)
	le.PutUint16(b[10:], 1)
	r := b[12:]
	le.PutUint32(r[0:], 109)
	le.PutUint32(r[4:], uint32(len(r)))
	r[8], r[13] = 2, mac
	le.PutUint16(r[16:], capab)
	r[18] = byte(len(ssid))
	copy(r[19:], ssid)
	le.PutUint16(r[72:], chanspec)
	le.PutUint16(r[78:], uint16(rssi))
	r[88] = ch
	le.PutUint16(r[116:], 128)
	le.PutUint32(r[120:], uint32(len(ies)))
	copy(r[128:], ies)
	return b
}

func rsn(suites ...byte) []byte {
	v := []byte{1, 0, 0, 0x0f, 0xac, 4, 1, 0, 0, 0x0f, 0xac, 4, byte(len(suites)), 0}
	for _, s := range suites {
		v = append(v, 0, 0x0f, 0xac, s)
	}
	v = append(v, 0, 0)
	return append([]byte{48, byte(len(v))}, v...)
}

func TestParseEscan(t *testing.T) {
	ies := append([]byte{0, 4, 'h', 'o', 'm', 'e'}, rsn(2, 8)...)
	b, err := parseEscan(record("home", 7, -51, 0xe02a, 149, capPrivacy, ies))
	if err != nil || b.SSID != "home" || b.RSSI != -51 || b.Channel != 149 || b.Band != 5 || b.BSSID != [6]byte{2, 0, 0, 0, 0, 7} || b.Security != WPA2WPA3 || !b.WPA2 {
		t.Fatalf("%+v %v", b, err)
	}
	for _, c := range []struct {
		ies     []byte
		privacy bool
		want    Security
	}{
		{nil, false, Open},
		{nil, true, WEP},
		{rsn(2), true, WPA2PSK},
		{rsn(6), true, WPA2PSK},
		{rsn(8), true, WPA3},
		{rsn(1), true, Enterprise},
		{rsn(18), true, OWE},
		{[]byte{221, 4, 0, 0x50, 0xf2, 1}, true, WPA1},
		{append([]byte{221, 4, 0, 0x50, 0xf2, 1}, rsn(2)...), true, WPA2PSK},
		{[]byte{48, 3, 1, 0, 0}, true, WEP}, // cut short: not understood
		{[]byte{48, 200, 1}, false, Open},
	} {
		if got := securityOf(c.ies, c.privacy); got != c.want {
			t.Errorf("%x: %v, want %v", c.ies, got, c.want)
		}
	}
}

// What comes over the air is anyone's: no length in it may lead outside it.
func FuzzParseEscan(f *testing.F) {
	f.Add(record("home", 1, -40, 0x1006, 6, capPrivacy, rsn(2)))
	f.Add(record("", 1, -90, 0x1006, 0, 0, nil))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = parseEscan(b) })
}

func TestEncodeEscan(t *testing.T) {
	le := binary.LittleEndian
	for ver, size := range map[uint16]int{1: 64, 2: 72, 3: 72, 4: 76} {
		b, err := encodeEscan(ver)
		if err != nil || len(b) != 8+size || le.Uint32(b) != uint32(ver) || le.Uint16(b[4:]) != 1 {
			t.Fatalf("version %d: %x %v", ver, b, err)
		}
		p := b[8:]
		at := 36
		if ver > 1 {
			at = 40
			if le.Uint16(p) != ver || int(le.Uint16(p[2:])) != size {
				t.Errorf("version %d: header %x", ver, p[:4])
			}
		}
		if string(p[at:at+6]) != strings.Repeat("\xff", 6) || p[at+6] != bssTypeAny {
			t.Errorf("version %d: bssid %x", ver, p[at:at+7])
		}
		if le.Uint32(p[size-24:]) == 0xffffffff || le.Uint32(p[size-20:]) != 0xffffffff || le.Uint32(p[size-8:]) != 0xffffffff || le.Uint32(p[size-4:]) != 0 {
			t.Errorf("version %d: times %x", ver, p[size-24:])
		}
	}
	if _, err := encodeEscan(5); err == nil {
		t.Error("version 5 accepted")
	}
	if m := wccEventMask(); m[69/8]&(1<<(69%8)) == 0 {
		t.Error("the mask leaves the scan's events out")
	}
}

func TestScanEvents(t *testing.T) {
	run := &scanRun{found: map[[6]byte]BSS{}, done: make(chan struct{})}
	w := &Device{scan: run}
	for _, r := range [][]byte{
		record("home", 1, -60, 0x1006, 6, 0, nil),
		record("home", 1, -50, 0x1006, 6, 0, nil), // heard again, stronger
		record("cafe", 2, -70, 0x1001, 1, 0, nil),
		{1, 2, 3},
	} {
		w.applyEvent(Event{Type: EventEscanResult, Status: EventStatusPartial, Data: r})
	}
	select {
	case <-run.done:
		t.Fatal("ended before the last event")
	default:
	}
	w.applyEvent(Event{Type: EventEscanResult, Status: EventStatusSuccess})
	w.applyEvent(Event{Type: EventEscanResult, Status: EventStatusSuccess}) // must not close twice
	<-run.done
	if len(run.found) != 2 || run.found[[6]byte{2, 0, 0, 0, 0, 1}].RSSI != -50 || run.bad != 1 || run.err != nil {
		t.Fatalf("%+v", run)
	}
	if w.linkUp || w.associated {
		t.Fatal("a scan changed the link")
	}
}

func TestJoinFailures(t *testing.T) {
	w := &Device{}
	w.noteJoin("home", "secret12", true)
	if s := w.Snapshot(); !s.Joining || s.Failed != "" {
		t.Fatalf("%+v", s)
	}
	w.applyEvent(Event{Type: EventSetSSID})
	w.applyEvent(Event{Type: EventDeauthInd, Reason: 15})
	if s := w.Snapshot(); s.Joining || !strings.Contains(s.Failed, "password") {
		t.Fatalf("%+v", s)
	}
	w.noteJoin("home", "secret12", true)
	w.applyEvent(Event{Type: EventSetSSID, Status: EventStatusNoNetworks})
	if s := w.Snapshot(); !strings.Contains(s.Failed, "answered") {
		t.Fatalf("%+v", s)
	}
	for pass, want := range map[string]string{"secret12": "password", "": "refused"} {
		w.noteJoin("home", pass, true)
		w.applyEvent(Event{Type: EventLink, Reason: 2})
		if s := w.Snapshot(); !strings.Contains(s.Failed, want) {
			t.Fatalf("%q: %+v", pass, s)
		}
	}
	w.noteJoin("home", "secret12", true)
	n := w.linkEvents
	w.applyEvent(Event{Type: EventSetSSID, Status: EventStatusAbort}) // the join before this one
	if s := w.Snapshot(); !s.Joining || s.Failed != "" || w.linkEvents != n+1 {
		t.Fatalf("%+v", s)
	}
	w.applyEvent(Event{Type: EventSetSSID})
	w.applyEvent(Event{Type: EventPSKSup, Status: EventFwsupCompleted})
	if s := w.Snapshot(); s.Failed != "" || !s.Associated || w.Joins() != 1 {
		t.Fatalf("%+v %d", s, w.Joins())
	}
	w.applyEvent(Event{Type: EventLink, Flags: EventFlagLink})
	if w.Joins() != 1 {
		t.Fatal("one join counted twice")
	}
	w.applyEvent(Event{Type: EventLink}) // lost after it worked: no failed join
	if s := w.Snapshot(); s.Failed != "" {
		t.Fatalf("%+v", s)
	}
}
