package bluetooth

import (
	"bytes"
	"context"
	"testing"
)

// seq wraps items in a data element sequence with a one-byte length.
func seq(items ...[]byte) []byte {
	var b []byte
	for _, it := range items {
		b = append(b, it...)
	}
	return append([]byte{0x35, byte(len(b))}, b...)
}

func u16(v uint16) []byte { return []byte{0x09, byte(v >> 8), byte(v)} }
func u8(v byte) []byte    { return []byte{0x08, v} }
func text(b []byte) []byte {
	return append([]byte{0x25, byte(len(b))}, b...)
}

// A boot mouse's report descriptor, as a device would list it.
var mouseDesc = []byte{0x05, 0x01, 0x09, 0x02, 0xa1, 0x01, 0x09, 0x01, 0xa1, 0x00, 0x05, 0x09, 0x19, 0x01, 0x29, 0x03,
	0x15, 0x00, 0x25, 0x01, 0x95, 0x03, 0x75, 0x01, 0x81, 0x02, 0x95, 0x01, 0x75, 0x05, 0x81, 0x01, 0x05, 0x01,
	0x09, 0x30, 0x09, 0x31, 0x15, 0x81, 0x25, 0x7f, 0x75, 0x08, 0x95, 0x02, 0x81, 0x06, 0xc0, 0xc0}

func hidRecord(desc []byte) []byte {
	return seq(
		u16(0x0000), []byte{0x0a, 0, 1, 0, 0}, // record handle (uint32)
		u16(0x0001), seq([]byte{0x19, 0x11, 0x24}), // service class: HID
		u16(0x0100), text([]byte("Keyboard")),
		u16(attrHIDDescriptorLst), seq(seq(u8(0x22), text(desc))),
	)
}

func TestHIDDescriptorFromRecords(t *testing.T) {
	got, err := hidDescriptorFromRecords(seq(hidRecord(mouseDesc)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, mouseDesc) {
		t.Fatalf("descriptor = %x, want %x", got, mouseDesc)
	}
	if _, err := hidDescriptorFromRecords(seq(seq(u16(0x0100), text([]byte("x"))))); err == nil {
		t.Fatal("a record without a descriptor list gave one")
	}
}

func TestParseDataElementLengths(t *testing.T) {
	// a 300-byte text with a 2-byte length (size index 6), inside a
	// sequence with a 4-byte length (size index 7)
	long := bytes.Repeat([]byte{'a'}, 300)
	el := append([]byte{0x26, 0x01, 0x2c}, long...)
	b := append([]byte{0x37, 0, 0, byte(len(el) >> 8), byte(len(el))}, el...)
	d, rest, err := parseDataElement(append(b, 0xff))
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 1 || d.Type != deSeq || len(d.Items) != 1 || !bytes.Equal(d.Items[0].Value, long) {
		t.Fatalf("got %+v, rest %x", d, rest)
	}
	// truncated, oversized and endlessly nested input fails without panicking
	for _, bad := range [][]byte{{0x35, 5, 0x08}, {0x26, 0xff}, {0x37, 0xff, 0xff, 0xff, 0xff}, bytes.Repeat([]byte{0x35, 0x7f}, 40)} {
		if _, _, err := parseDataElement(bad); err == nil {
			t.Errorf("%x parsed", bad)
		}
	}
}

func FuzzParseDataElement(f *testing.F) {
	f.Add(seq(hidRecord(mouseDesc)))
	f.Fuzz(func(t *testing.T, b []byte) {
		parseDataElement(b)
		hidDescriptorFromRecords(b)
	})
}

func TestSearchAttrResponse(t *testing.T) {
	lists := seq(hidRecord(mouseDesc))
	// split in two responses with a continuation state, as servers do
	cut := len(lists) / 2
	rsp := func(tid uint16, part, cont []byte) []byte {
		body := append([]byte{byte(len(part) >> 8), byte(len(part))}, part...)
		body = append(body, byte(len(cont)))
		body = append(body, cont...)
		return append([]byte{sdpSearchAttrRsp, byte(tid >> 8), byte(tid), byte(len(body) >> 8), byte(len(body))}, body...)
	}
	a, c, err := parseSearchAttrResponse(1, rsp(1, lists[:cut], []byte{0x02, 0x00, 0x10}))
	if err != nil || !bytes.Equal(c, []byte{0x02, 0x00, 0x10}) {
		t.Fatalf("first part: cont %x, %v", c, err)
	}
	b, c, err := parseSearchAttrResponse(2, rsp(2, lists[cut:], nil))
	if err != nil || len(c) != 0 {
		t.Fatalf("second part: cont %x, %v", c, err)
	}
	got, err := hidDescriptorFromRecords(append(a, b...))
	if err != nil || !bytes.Equal(got, mouseDesc) {
		t.Fatalf("reassembled: %x, %v", got, err)
	}
	if _, _, err := parseSearchAttrResponse(3, rsp(2, lists, nil)); err == nil {
		t.Fatal("a response to another transaction was taken")
	}
	if _, _, err := parseSearchAttrResponse(1, []byte{sdpErrorRsp, 0, 1, 0, 2, 0, 3}); err == nil {
		t.Fatal("an error response was taken")
	}
}

func TestSearchAttrRequest(t *testing.T) {
	got := sdpSearchAttrRequest(0x0102, uuidHIDP, []byte{0xaa, 0xbb})
	want := []byte{0x06, 0x01, 0x02, 0x00, 0x11,
		0x35, 0x03, 0x19, 0x11, 0x24, 0x10, 0x00, 0x35, 0x05, 0x0a, 0x00, 0x00, 0xff, 0xff, 0x02, 0xaa, 0xbb}
	if !bytes.Equal(got, want) {
		t.Fatalf("request = %x, want %x", got, want)
	}
}

func TestClassName(t *testing.T) {
	for cod, want := range map[uint32]string{
		0x002540: "keyboard", // Apple Magic Keyboard
		0x002580: "mouse",
		0x0025c0: "keyboard+mouse",
		0x002508: "gamepad", // game controllers
		0x5a020c: "phone",
		0x240404: "audio",
		0x000000: "",
	} {
		if got := ClassName(cod); got != want {
			t.Errorf("ClassName(%#06x) = %q, want %q", cod, got, want)
		}
	}
}

func TestEventMask(t *testing.T) {
	// the LE-only mask host.go set before BR/EDR existed
	if got, want := eventMask(evDisconnComplete, evEncryptionChange, evHardwareError, evEncryptionRefresh, evLEMeta),
		uint64(1)<<4|1<<7|1<<15|1<<47|1<<61; got != want {
		t.Fatalf("eventMask = %#x, want %#x", got, want)
	}
}

// The BR/EDR signaling channel parses whatever a peer sends, on the reader.
// A host with no transport and no goroutines: answers are only queued.
func FuzzSignalingBREDR(f *testing.F) {
	f.Add([]byte{sigConnReq, 1, 4, 0, 0x11, 0, 0x40, 0})
	f.Add([]byte{sigConfigReq, 2, 8, 0, 0x40, 0, 0, 0, 1, 2, 0x00, 0x04})
	f.Add([]byte{sigInfoReq, 3, 2, 0, 2, 0, sigEchoReq, 4, 1, 0, 9})
	f.Fuzz(func(t *testing.T, b []byte) {
		h := NewHost(Config{Go: func(func(context.Context)) bool { return false }})
		c := newConn(h, 1)
		c.bredr = true
		c.newChan(psmSDP, nil)
		c.signalingBREDR(b)
		pdu := append([]byte{byte(len(b)), byte(len(b) >> 8), 0x40, 0}, b...)
		c.l2cap(pdu)
		c.hidInput(b)
	})
}
