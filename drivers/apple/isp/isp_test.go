package isp

import (
	"encoding/binary"
	"testing"
)

func TestRestoreRVBAR(t *testing.T) {
	cases := []struct {
		saved, live uint64
		want        uint64
		write       bool
	}{
		{0x10000c4c000, 0, 0x10000c4c000, true},
		{0x10000c4c000, 0x10000c4c000, 0x10000c4c000, false},
		{0, 0, 0, false},
		{0, 0x10000c4c000, 0x10000c4c000, false},
	}
	for _, c := range cases {
		got, write := restoreRVBAR(c.saved, c.live)
		if got != c.want || write != c.write {
			t.Errorf("restoreRVBAR(%#x, %#x) = %#x, %v; want %#x, %v", c.saved, c.live, got, write, c.want, c.write)
		}
	}
}

func TestBootArgsLayout(t *testing.T) {
	a := BootArgs{IPCIOVA: 0xf00000, SharedBase: 0xf00000, SharedSize: 0xf100000, ExtraIOVA: 0xf40000,
		ExtraSize: 0x8000, PlatformID: 3, IPCSize: 0x1c000, UnkIOVA1: 0x1234}
	b := a.Encode()
	if len(b) != bootArgsSize {
		t.Fatalf("len %#x", len(b))
	}
	le := binary.LittleEndian
	for _, c := range []struct {
		off  int
		want uint64
		w    int
	}{{0x08, 0xf00000, 8}, {0x10, 0xf00000, 8}, {0x18, 0xf100000, 8}, {0x20, 0xf40000, 8}, {0x28, 0x8000, 8},
		{0x30, 3, 4}, {0x50, 0x1c000, 4}, {0x68, 0x40, 4}, {0xa4, 1, 4}, {0xbc, 0x1234, 4}, {0x17c, 3, 4}} {
		var got uint64
		if c.w == 8 {
			got = le.Uint64(b[c.off:])
		} else {
			got = uint64(le.Uint32(b[c.off:]))
		}
		if got != c.want {
			t.Errorf("offset %#x: %#x, want %#x", c.off, got, c.want)
		}
	}
}

func TestParseChannels(t *testing.T) {
	raw := make([]byte, 2*chanDescSize)
	copy(raw, "TERMINAL")
	le := binary.LittleEndian
	le.PutUint32(raw[0x40:], chanReport)
	le.PutUint32(raw[0x44:], 2)
	le.PutUint32(raw[0x48:], 768)
	le.PutUint64(raw[0x50:], 0xf04000)
	d := raw[chanDescSize:]
	copy(d, "IO")
	le.PutUint32(d[0x48:], 8)
	chans, err := ParseChannels(raw, 2)
	if err != nil {
		t.Fatal(err)
	}
	if chans[0] != (Channel{"TERMINAL", chanReport, 2, 768, 0xf04000}) || chans[1].Name != "IO" || chans[1].Type != chanCommand {
		t.Fatalf("%+v", chans)
	}
	le.PutUint32(d[0x40:], 7)
	if _, err := ParseChannels(raw, 2); err == nil {
		t.Fatal("bad type accepted")
	}
	if _, err := ParseChannels(raw[:chanDescSize], 2); err == nil {
		t.Fatal("short table accepted")
	}
}
