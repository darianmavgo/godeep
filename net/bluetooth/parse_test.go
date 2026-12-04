package bluetooth

import (
	"bytes"
	"testing"
)

func TestParseBlueZInfo(t *testing.T) {
	info := []byte(`[General]
Name=MX Master 3S
Appearance=0x03c2
AddressType=static
SupportedTechnologies=LE;
Trusted=true

[IdentityResolvingKey]
Key=00112233445566778899AABBCCDDEEFF

[PeripheralLongTermKey]
Key=0F0E0D0C0B0A09080706050403020100
Authenticated=2
EncSize=16
EDiv=0
Rand=0
`)
	b, err := ParseBlueZInfo("d9:db:fc:07:93:16", info)
	if err != nil {
		t.Fatal(err)
	}
	if b.Addr != "D9:DB:FC:07:93:16" || b.AddrType != "random" || b.Name != "MX Master 3S" {
		t.Errorf("identity: %+v", b)
	}
	if b.LTK != "0f0e0d0c0b0a09080706050403020100" || !b.SC || b.EDiv != 0 || b.Rand != 0 {
		t.Errorf("key: %+v", b)
	}
	if b.IRK != "00112233445566778899aabbccddeeff" {
		t.Errorf("irk: %q", b.IRK)
	}
	a, err := b.address()
	if err != nil || !a.Random || a.B[0] != 0x16 || a.B[5] != 0xd9 {
		t.Errorf("address %v %v", a, err)
	}
	if _, err := ParseBlueZInfo("D9:DB:FC:07:93:16", []byte("[General]\nName=x\n")); err == nil {
		t.Error("no key: want an error")
	}
}

func TestLegacyBlueZKey(t *testing.T) {
	info := []byte("[General]\nAddressType=public\n[LongTermKey]\nKey=000102030405060708090A0B0C0D0E0F\nAuthenticated=0\nEDiv=4660\nRand=1311768467463790320\n")
	b, err := ParseBlueZInfo("00:11:22:33:44:55", info)
	if err != nil {
		t.Fatal(err)
	}
	if b.SC || b.EDiv != 4660 || b.Rand != 1311768467463790320 || b.AddrType != "public" {
		t.Errorf("%+v", b)
	}
}

func TestBondsRoundTrip(t *testing.T) {
	in := []Bond{{Addr: "D9:DB:FC:07:93:16", AddrType: "random", LTK: "000102030405060708090a0b0c0d0e0f", SC: true}}
	data, err := EncodeBonds(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeBonds(data)
	if err != nil || len(out) != 1 || out[0] != in[0] {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := DecodeBonds([]byte(`{"bonds":[{"addr":"D9:DB:FC:07:93:16","ltk":"00"}]}`)); err == nil {
		t.Error("short key accepted")
	}
}

func TestParseAddr(t *testing.T) {
	a, err := ParseAddr("34:B1:EB:F3:26:12")
	if err != nil || a.Random || a.String() != "34:B1:EB:F3:26:12" || a.B[0] != 0x12 {
		t.Errorf("%v %v", a, err)
	}
	for _, s := range []string{"", "34:B1:EB:F3:26", "34:B1:EB:F3:26:1", "zz:B1:EB:F3:26:12"} {
		if _, err := ParseAddr(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestParseAD(t *testing.T) {
	var a Adv
	// flags, 16-bit UUIDs (0x1812, 0x180f), appearance mouse (0x03c2), short name
	parseAD(&a, []byte{2, 0x01, 0x06, 5, 0x03, 0x12, 0x18, 0x0f, 0x18, 3, 0x19, 0xc2, 0x03, 3, 0x08, 'M', 'X'})
	// scan response: complete name; then garbage that must be ignored
	parseAD(&a, []byte{13, 0x09, 'M', 'X', ' ', 'M', 'a', 's', 't', 'e', 'r', ' ', '3', 'S', 9, 0xff})
	if a.Name != "MX Master 3S" || a.Appearance != 0x03c2 || len(a.Services) != 2 || !a.HID() {
		t.Errorf("%+v", a)
	}
}

func TestAdvReports(t *testing.T) {
	h := NewHost(Config{})
	h.scanning = 1
	// one report: ADV_IND, random, address, 3 bytes of AD, RSSI -60
	h.advReports([]byte{1, 0x00, 0x01, 0x16, 0x93, 0x07, 0xfc, 0xdb, 0xd9, 3, 2, 0x01, 0x06, 0xc4})
	if len(h.adv) != 1 {
		t.Fatalf("%d devices", len(h.adv))
	}
	for a, v := range h.adv {
		if a.String() != "D9:DB:FC:07:93:16" || !a.Random || v.RSSI != -60 || !v.Connectable {
			t.Errorf("%v %+v", a, v)
		}
	}
	h.advReports([]byte{1, 0x00, 0x01, 1, 2, 3, 4, 5, 6, 40}) // truncated
}

func TestReassemble(t *testing.T) {
	c := &Conn{}
	pdu := []byte{7, 0, 4, 0, 0x1b, 0x20, 0x00, 1, 2, 3, 4}
	if got := c.reassemble(0, pdu[:5]); got != nil {
		t.Fatal("early PDU")
	}
	if got := c.reassemble(1, pdu[5:8]); got != nil {
		t.Fatal("early PDU")
	}
	if got := c.reassemble(1, pdu[8:]); !bytes.Equal(got, pdu) {
		t.Fatalf("got %x", got)
	}
	if got := c.reassemble(1, []byte{1}); got != nil { // stray continuation
		t.Fatal("continuation without a start")
	}
	if got := c.reassemble(2, []byte{1, 0}); got != nil { // short header
		t.Fatal("short start")
	}
	if got := c.reassemble(2, []byte{0, 0, 5, 0}); got == nil || len(got) != 4 {
		t.Fatalf("empty PDU: %x", got)
	}
}

func TestParseEvent(t *testing.T) {
	e, err := parseEvent([]byte{PktEvent, evCommandComplete, 4, 1, 0x03, 0x0c, 0})
	if err != nil {
		t.Fatal(err)
	}
	op, ret, ok := e.commandReply()
	if !ok || op != OpReset || !bytes.Equal(ret, []byte{0}) {
		t.Errorf("%#x %x %v", op, ret, ok)
	}
	e, _ = parseEvent([]byte{PktEvent, evCommandStatus, 4, 0x0c, 1, 0x0d, 0x20})
	if op, ret, ok := e.commandReply(); !ok || op != OpLECreateConn || ret[0] != 0x0c {
		t.Errorf("status: %#x %x %v", op, ret, ok)
	}
	if _, err := parseEvent([]byte{PktEvent, 0x0e, 9, 1}); err == nil {
		t.Error("truncated event accepted")
	}
}

func TestParseBlueZInfoClassic(t *testing.T) {
	info := []byte(`[General]
Name=Magic Keyboard
Class=0x002540
SupportedTechnologies=BR/EDR;
Trusted=true

[LinkKey]
Key=0F0E0D0C0B0A09080706050403020100
Type=5
PINLength=0
`)
	b, err := ParseBlueZInfo("04:4b:ed:00:11:22", info)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Classic() || b.Addr != "04:4B:ED:00:11:22" || b.Name != "Magic Keyboard" {
		t.Errorf("identity: %+v", b)
	}
	if b.LinkKey != "0f0e0d0c0b0a09080706050403020100" || b.KeyType != 5 || !b.Auth || b.SC {
		t.Errorf("key: %+v", b)
	}
	if k, err := b.key(); err != nil || k[0] != 0x0f {
		t.Errorf("key(): %x, %v", k, err)
	}
	a, err := b.address()
	if err != nil || a.Random {
		t.Errorf("address: %v (random %v)", err, a.Random)
	}
}
