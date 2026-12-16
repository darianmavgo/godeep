package xhci

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func TestPackSample(t *testing.T) {
	var dst [4]byte
	packSample(dst[:], 2, 1, -1)
	left := int16(binary.LittleEndian.Uint16(dst[0:2]))
	right := int16(binary.LittleEndian.Uint16(dst[2:4]))
	if left != 32767 || right != -32767 {
		t.Fatalf("stereo %d %d", left, right)
	}
	packSample(dst[:], 1, 0.5, 0)
	if got := int16(binary.LittleEndian.Uint16(dst[0:2])); got != 16383 && got != 16384 {
		t.Fatalf("mono %d", got)
	}
}

func TestRetire(t *testing.T) {
	now := time.Now()
	st := &isoStream{}
	for i := range 5 {
		st.flight = append(st.flight, isoPacket{uint64(0x100 + 16*i), i, now})
	}
	ev := func(trb uint64, code int) event { return event{param: trb, status: uint32(code) << 24} }
	if got, c := st.retire(ev(0x100, ccSuccess)); got != 0 || c != (isoCount{ok: 1}) {
		t.Fatal(got, c)
	}
	// An empty ring's event is about no packet, whatever its pointer says.
	if got, c := st.retire(ev(0x110, ccUnderrun)); got != -1 || c != (isoCount{dry: 1}) || len(st.flight) != 4 {
		t.Fatal(got, c, len(st.flight))
	}
	// The controller skipped one.
	if got, c := st.retire(ev(0x120, ccShort)); got != 2 || c != (isoCount{ok: 1, lost: 1}) {
		t.Fatal(got, c)
	}
	if got, c := st.retire(ev(0, ccMissed)); got != -1 || c != (isoCount{}) {
		t.Fatal(got, c)
	}
	if got, c := st.retire(ev(0x130, 4)); got != -1 || c != (isoCount{failed: 1, code: 4}) {
		t.Fatal(got, c)
	}
	if n := st.stale(now.Add(audioStale / 2)); n != 0 {
		t.Fatal(n)
	}
	if n := st.stale(now.Add(2 * audioStale)); n != 1 || len(st.flight) != 0 {
		t.Fatal(n, len(st.flight))
	}
}

func TestToneLevel(t *testing.T) {
	s := make([]int16, 48000)
	for i := range s {
		s[i] = int16(3276.8 * math.Sin(2*math.Pi*1000*float64(i)/48000))
	}
	if got := toneLevel(s, 48000, 1000); math.Abs(got+20) > 0.1 {
		t.Errorf("a -20 dB tone measures %.2f dB", got)
	}
	if got := toneLevel(s, 48000, 3000); got > -60 {
		t.Errorf("%.2f dB at 3 kHz", got)
	}
}
