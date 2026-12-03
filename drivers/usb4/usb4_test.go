package usb4

import (
	"errors"
	"hash/crc32"
	"testing"
)

// This Mac's host DROMs, as m1n1 put them in the device tree
// (testdata/linuxref/20261202-215842-boot/devicetree.dts, the NHI under
// cio@701ac0000 and cio@b01ac0000).
var macDROMs = [][]uint32{
	{0xe3d0834f, 0x72ef58ac, 0x5a5437a, 0x3a013d00, 0x1000f00, 0x1000881, 0x80028000, 0x882, 0x90018000, 0x383,
		0x20028405, 0x85090100, 0x5860901, 0x2870d, 0x1417070, 0x6c652049, 0x6e632e00, 0x602694f, 0x53000000},
	{0xc5d2834f, 0x72ef58ac, 0x5b8c412, 0x98013d00, 0x1000f00, 0x1000881, 0x82028200, 0x882, 0x92018200, 0x383,
		0x20028405, 0x85090100, 0x5860901, 0x2870d, 0x1417070, 0x6c652049, 0x6e632e00, 0x602694f, 0x53000000},
}

func TestDROMThisMac(t *testing.T) {
	for i, cells := range macDROMs {
		d, err := ParseDROM(DROMFromCells(cells))
		if err != nil {
			t.Fatalf("DROM %d: %v", i, err)
		}
		if !d.DataCRCMatches {
			t.Errorf("DROM %d: data CRC32C doesn't match", i)
		}
		if d.Revision != 1 || d.VendorName != "Apple Inc." || d.ModelName != "iOS" {
			t.Errorf("DROM %d: %+v", i, d)
		}
		if len(d.Ports) == 0 {
			t.Errorf("DROM %d: no lane adapters", i)
		}
	}
	// a flipped UID bit fails the CRC8
	b := DROMFromCells(macDROMs[0])
	b[3] ^= 1
	if _, err := ParseDROM(b); err == nil {
		t.Error("corrupt UID accepted")
	}
}

func TestCRC32CVector(t *testing.T) {
	if c := crc32.Checksum([]byte("123456789"), castagnoli); c != 0xe3069283 {
		t.Fatalf("crc32c check value %#x", c)
	}
}

func TestFrame(t *testing.T) {
	req, err := ReadRequest(0, Address{Length: HeaderDwords, Space: SpaceSwitch, Seq: 1})
	if err != nil {
		t.Fatal(err)
	}
	// offset 12:0, length 18:13, port 24:19, space 26:25, seq 28:27
	if req[2] != 5<<13|2<<25|1<<27 {
		t.Fatalf("address dword %#x", req[2])
	}
	b, err := Frame(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 16 || b[8] != byte(req[2]>>24) {
		t.Fatalf("frame % x", b)
	}
	w, err := Unframe(b)
	if err != nil || len(w) != 3 || w[2] != req[2] {
		t.Fatalf("Unframe: %v %x", err, w)
	}
	b[5] ^= 0x10
	if _, err := Unframe(b); !errors.Is(err, ErrCRC) {
		t.Fatalf("corrupt frame: %v", err)
	}
	if _, err := ReadRequest(Route(1)<<54, Address{Length: 1}); err == nil {
		t.Error("route past 54 bits accepted")
	}
	if _, err := WriteRequest(0, Address{}, make([]uint32, 61)); err == nil {
		t.Error("oversized write accepted")
	}
}

func TestParse(t *testing.T) {
	a := Address{Offset: 0x20, Length: 2, Port: 3, Space: SpacePort, Seq: 2}
	reply := []uint32{1 << 31, 0x0201, a.word(), 0x11, 0x22}
	p, err := Parse(PktRead, reply)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Reply || p.Route != 0x0201 || p.Addr != a || len(p.Data) != 2 || p.Data[1] != 0x22 {
		t.Fatalf("%+v", p)
	}
	if !p.Matches(PktRead, 0x0201, Address{Offset: 0x20, Length: 2, Space: SpacePort, Seq: 2}) {
		t.Error("reply doesn't match its request")
	}
	if p.Matches(PktRead, 0x0201, Address{Offset: 0x20, Length: 2, Space: SpacePort, Seq: 3}) {
		t.Error("reply matches another sequence number")
	}
	if _, err := Parse(PktRead, reply[:4]); err == nil {
		t.Error("short read reply accepted")
	}

	ev, _ := Parse(PktEvent, []uint32{0, 0x01, 1<<31 | 3})
	if ev.Port != 3 || ev.Plug != -1 || ev.Route != 1 {
		t.Errorf("unplug event %+v", ev)
	}
	ack := AckPlug(1, 3, true)
	if ack[2] != 7|3<<8|3<<30 {
		t.Errorf("AckPlug %#x", ack[2])
	}
	e, _ := Parse(PktError, ack)
	if e.Err != ErrAckPlugEvent || e.Port != 3 || e.Plug != -1 {
		t.Errorf("error packet %+v", e)
	}
	if !ErrLinkError.Async() || ErrLock.Async() {
		t.Error("Async")
	}
}

func TestSwitchHeader(t *testing.T) {
	// USB4 v1 host router, first cap at 0x15, 4 ports, depth 0
	w := []uint32{0x81028086, 0x15 | 4<<14 | 0x10<<24, 0, 0, 0x20 << 24}
	h, err := ParseSwitchHeader(w)
	if err != nil {
		t.Fatal(err)
	}
	if h.Vendor != 0x8086 || h.Device != 0x8102 || h.FirstCap != 0x15 || h.MaxPort != 4 || h.USB4Version() != 1 {
		t.Fatalf("%+v", h)
	}
	c := h.Configure().Words()
	if c[0] != w[1] || c[2] != 1<<31 || c[3] != 0xff|CMUVv1<<8|0x20<<24 {
		t.Fatalf("configured %#x", c)
	}
	back, _ := ParseSwitchHeader(append([]uint32{w[0]}, c[:]...))
	if !back.Enabled || back.PlugEventsDelay != 0xff {
		t.Fatalf("round trip %+v", back)
	}
}

func TestFindVSE(t *testing.T) {
	// TMU at 0x10 -> short VSE 0x06 at 0x20 -> long VSE 0x00 at 0x30 -> end
	space := map[uint16][2]uint32{
		0x10: {0x20 | CapTMU<<8},
		0x20: {0x30 | CapVSE<<8 | VSELinkController<<16 | 8<<24},
		0x30: {CapVSE<<8 | VSEApple<<16, 0xffff | 4<<16},
	}
	read := func(off uint16) (uint32, uint32, error) {
		v, ok := space[off]
		if !ok {
			return 0, 0, errors.New("unmapped")
		}
		return v[0], v[1], nil
	}
	if off, err := FindVSE(0x10, VSEApple, read); err != nil || off != 0x30 {
		t.Fatalf("Apple VSE at %#x, %v", off, err)
	}
	if _, err := FindVSE(0x10, VSEPlugEvents, read); !errors.Is(err, ErrNoCap) {
		t.Fatalf("missing cap: %v", err)
	}
}

func TestCableInfo(t *testing.T) {
	// Thunderbolt 3, active cable without link training, 10/20 Gb/s, flipped
	ds := uint32(dsDataConnection | dsTBTConnection | dsActiveCable | 3<<25)
	vid := make([]byte, IntelVIDStatusLen)
	info, m, err := CableInfo(statusUpsideDown, ds, nil, vid)
	if err != nil || m != ModeTBT {
		t.Fatal(m, err)
	}
	if want := uint32(CablePresent | CableTBT23 | CableActive | CableBidirLSRX | Cable20Gbps | CableReversed); info != want {
		t.Errorf("TBT cable info %#x, want %#x", info, want)
	}
	// legacy adapter: bit 16 of the device mode VDO
	vid[7] = 1
	if info, _, _ := CableInfo(0, ds, nil, vid); info&CableLegacyAdapter == 0 {
		t.Errorf("legacy adapter not flagged: %#x", info)
	}
	// USB4 wins over TBT; Gen 3 active cable
	eudo := uint32(1<<19 | 3<<21)
	u := []byte{0, byte(eudo), byte(eudo >> 8), byte(eudo >> 16), byte(eudo >> 24), 0, 0, 0, 0}
	info, m, err = CableInfo(0, ds|dsUSB4Connection, u, vid)
	if err != nil || m != ModeUSB4 || info != CablePresent|CableActive|Cable20Gbps {
		t.Errorf("USB4: %#x %v %v", info, m, err)
	}
	if info, m, _ := CableInfo(0, dsTBTConnection, nil, vid); info != 0 || m != ModeNone {
		t.Errorf("no data connection: %#x %v", info, m)
	}
}

func TestDesc(t *testing.T) {
	b := make([]byte, DescSize)
	d := Desc{Phys: 0x1_2345_6000, Length: 0x40, EOF: 2, SOF: 2, Flags: DescPosted | DescInterrupt}
	d.Put(b)
	w := uint32(b[8]) | uint32(b[9])<<8 | uint32(b[10])<<16 | uint32(b[11])<<24
	got := ParseDescWord(w)
	got.Phys = d.Phys
	if got != d {
		t.Fatalf("%+v != %+v", got, d)
	}
}
