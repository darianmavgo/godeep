package btbcm

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// The offsets below are the C structs' (hci_bcm4377.c), checked by hand.

func TestRingStateOffsets(t *testing.T) {
	if complTail(0) != 12 || xferHead(0) != 24 || xferTail(0) != 42 || ringStateSize != 60 {
		t.Fatalf("ring state: %d %d %d %d", complTail(0), xferHead(0), xferTail(0), ringStateSize)
	}
	// Every index the host writes (completion tails 0-4, transfer heads
	// 0-6) must share its 32-bit word only with other host-written
	// indexes: the driver updates them with a 32-bit read-modify-write.
	host := map[int]bool{}
	for i := 0; i < nComplRings; i++ {
		host[complTail(i)] = true
	}
	for i := 0; i < nXferRings; i++ {
		host[xferHead(i)] = true
	}
	for _, off := range []int{complTail(0), complTail(4), xferHead(0), xferHead(6)} {
		w := off &^ 3
		if !host[w] || !host[w+2] {
			t.Errorf("index at %d shares word %d with a controller-written index", off, w)
		}
	}
}

func TestContext(t *testing.T) {
	b := make([]byte, contextSize)
	encodeContext(b, contextAddrs{peripheralInfo: 0x1000, ringState: 0x2000, controlCompl: 0x3000, controlXfer: 0x4000})
	le := binary.LittleEndian
	for _, c := range []struct {
		off  int
		got  uint64
		want uint64
	}{
		{0, uint64(le.Uint16(b[0:])), 1},
		{2, uint64(le.Uint16(b[2:])), 0x68},
		{8, le.Uint64(b[8:]), 0x1000},
		{16, le.Uint64(b[16:]), 0x2000},      // completion heads
		{24, le.Uint64(b[24:]), 0x2000 + 42}, // transfer tails
		{32, le.Uint64(b[32:]), 0x2000 + 12}, // completion tails
		{40, le.Uint64(b[40:]), 0x2000 + 24}, // transfer heads
		{48, uint64(le.Uint16(b[48:])), 6},
		{50, uint64(le.Uint16(b[50:])), 9},
		{52, le.Uint64(b[52:]), 0x3000},
		{60, le.Uint64(b[60:]), 0x4000},
		{68, uint64(le.Uint16(b[68:])), 128},
		{70, uint64(le.Uint16(b[70:])), 32},
		{74, uint64(le.Uint16(b[74:])), 0xffff},
		{81, uint64(b[81]), 13},
	} {
		if c.got != c.want {
			t.Errorf("context +%d = %#x, want %#x", c.off, c.got, c.want)
		}
	}
}

func TestControlMessages(t *testing.T) {
	m := createXferMsg(xferSpecs[xferACLD2H], 0xabc000)
	le := binary.LittleEndian
	if len(m) != 0x34 || m[0] != 1 || le.Uint16(m[4:]) != 6 || le.Uint16(m[6:]) != 6 || le.Uint64(m[8:]) != 0xabc000 ||
		le.Uint16(m[24:]) != 128 || le.Uint16(m[26:]) != 2 || le.Uint16(m[28:]) != 4 || le.Uint16(m[30:]) != 0 {
		t.Errorf("create ACL D2H: %x", m)
	}
	if m := createXferMsg(xferSpecs[xferSCOD2H], 0); le.Uint16(m[30:]) != 0x180 {
		t.Errorf("SCO D2H flags %#x", le.Uint16(m[30:]))
	}
	if m := createXferMsg(xferSpecs[xferHCIH2D], 0); m[2] != 264/4 {
		t.Errorf("HCI H2D footer %d", m[2])
	}
	c := createComplMsg(complSpecs[complHCIACLEvt], 0x5000)
	if len(c) != 0x34 || c[0] != 2 || c[2] != 66 || le.Uint16(c[4:]) != 2 || le.Uint64(c[8:]) != 0x5000 ||
		le.Uint16(c[16:]) != 256 || le.Uint32(c[18:]) != 0xffffffff || le.Uint16(c[30:]) != 1000 || le.Uint32(c[32:]) != 0xffffffff {
		t.Errorf("create HCI/ACL event ring: %x", c)
	}
}

func TestEntries(t *testing.T) {
	b := make([]byte, 16)
	putXferEntry(b, flagMapped, 1500, 0x11223344, 0x0105)
	want := []byte{1, 0xdc, 0x05, 0, 0x44, 0x33, 0x22, 0x11, 0, 0, 0, 0, 0x05, 0x01, 0, 0}
	if !bytes.Equal(b, want) {
		t.Errorf("entry %x", b)
	}
	e := parseComplEntry([]byte{2, 0, 6, 0, 0x07, 0x01, 0x2a, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if e.flags != 2 || e.xfer != 6 || e.msgid != 0x107 || e.length != 42 {
		t.Errorf("%+v", e)
	}
}

func TestParseOTP(t *testing.T) {
	rec := append([]byte{8, 0, 0, 0}, []byte("s=C2 x=1\x00M=foo V=u\x00")...)
	otp := append([]byte{0x80, 2, 9, 9, otpSysVendor, byte(len(rec))}, rec...)
	otp = append(otp, 0, 0, 0)
	s, v, err := parseOTP(otp)
	if err != nil || s != "c2" || v != "u" {
		t.Fatalf("%q %q %v", s, v, err)
	}
	if _, _, err := parseOTP([]byte{0x80, 1, 0}); err == nil {
		t.Error("no SYS_VENDOR: no error")
	}
	if _, _, err := parseOTP([]byte{otpSysVendor, 6, 8, 0, 0, 0, 's', '='}); err == nil {
		t.Error("unterminated: no error")
	}
	if got := firmwareNames(s, "apple,madagascar", v, "bin")[0]; got != "brcmbt4387c2-apple,madagascar-u.bin" {
		t.Errorf("firmware %q", got)
	}
}

func TestSetupCommands(t *testing.T) {
	cal := make([]byte, 6360) // this Mac's taurus blobs: 28 chunks, the last partial
	for i := range cal {
		cal[i] = byte(i)
	}
	cmds := calibrationCommands(cal)
	if len(cmds) != 28 || len(cmds[0]) != 233 || cmds[0][0] != 3 || binary.LittleEndian.Uint16(cmds[0][1:]) != 27 ||
		binary.LittleEndian.Uint16(cmds[27][1:]) != 0 || cmds[1][3] != byte(0xe6) {
		t.Errorf("calibration: %d chunks", len(cmds))
	}
	ptb := ptbCommands(make([]byte, 786)) // apple,madagascar's .ptb
	if len(ptb) != 4 || len(ptb[0]) != 209 || binary.LittleEndian.Uint16(ptb[0]) != 3 {
		t.Errorf("ptb: %d chunks", len(ptb))
	}
	if !defaultAddress([]byte{0x93, 0x76, 0x00, 0x12, 0x87, 0x43}) || defaultAddress([]byte{0x12, 0x26, 0xf3, 0xeb, 0xb1, 0x34}) {
		t.Error("default address check")
	}
}
