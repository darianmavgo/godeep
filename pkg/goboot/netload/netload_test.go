package netload

import (
	"bytes"
	"compress/gzip"
	"net"
	"strings"
	"testing"
	"time"

	"godeep/pkg/goboot/netslot"
)

func testARM64Image(t *testing.T) []byte {
	t.Helper()
	img := make([]byte, 128)
	copy(img[0x38:], "ARM\x64")
	return img
}

func TestNetslotParseAndPaths(t *testing.T) {
	s, ok := netslot.Parse("BOOTGODEEP2")
	if !ok || s != netslot.Slot2 {
		t.Fatalf("Parse: %q %v", s, ok)
	}
	if netslot.ImageRel != "godeep/Image.gz" {
		t.Fatal(netslot.ImageRel)
	}
	if got, ok := netslot.ParseActive([]byte("1\n")); !ok || got != netslot.Slot1 {
		t.Fatalf("ParseActive: %q %v", got, ok)
	}
}

func TestFramesRoundTrip(t *testing.T) {
	body := []byte("hello")
	var buf bytes.Buffer
	if err := WriteFrame(&buf, CmdHello, 0, body); err != nil {
		t.Fatal(err)
	}
	h, got, err := ReadFrame(&buf)
	if err != nil || h.Cmd != CmdHello || !bytes.Equal(got, body) {
		t.Fatalf("got %#v %q %v", h, got, err)
	}
	var good bytes.Buffer
	WriteFrame(&good, CmdHello, 0, body)
	raw := good.Bytes()
	raw[len(raw)-1] ^= 0xff
	if _, _, err := ReadFrame(bytes.NewReader(raw)); err == nil {
		t.Fatal("corrupt accepted")
	}
}

func TestPutBody(t *testing.T) {
	img := []byte{1, 2, 3, 4}
	b := EncodePutBody(PutBody{
		Slot: netslot.Slot2, RawSize: 10, GzSize: 4,
		Built: time.Unix(1_700_000_000, 0).UTC(), From: "devbox", Image: img,
	})
	p, err := DecodePutBody(b)
	if err != nil || p.Slot != netslot.Slot2 || p.RawSize != 10 || !bytes.Equal(p.Image, img) || p.From != "devbox" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestInactiveFromStatus(t *testing.T) {
	st := Status{Active: netslot.Slot1, Slots: []SlotInfo{
		{Slot: netslot.Slot1, Present: true, Bytes: 1},
		{Slot: netslot.Slot2, Present: false},
	}}
	text := FormatStatus(st)
	if !strings.Contains(text, "label=BOOTGODEEP1") || !strings.Contains(text, "label=BOOTGODEEP2") {
		t.Fatal(text)
	}
	if ActiveFromStatus(text) != netslot.Slot1 {
		t.Fatal(ActiveFromStatus(text))
	}
	if InactiveSlot(ActiveFromStatus(text)) != netslot.Slot2 {
		t.Fatal("inactive")
	}
}

func TestLoopbackPushSelect(t *testing.T) {
	store := NewMemStore()
	boot := &bootRecorder{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv := &Server{Store: store, Booter: boot, Listen: ln.Addr().String()}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()

	cl, conn, err := Dial(ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	msg, err := cl.Hello()
	if err != nil || msg == "" {
		t.Fatal(msg, err)
	}
	img := testARM64Image(t)
	// First put into slot 1 and select it.
	res, err := cl.Put(img, PushOptions{
		Slot: netslot.Slot1, Select: true, Built: time.Now(), From: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Raw != len(img) || res.Gzipped < 1 {
		t.Fatalf("%+v", res)
	}
	if store.Active() != netslot.Slot1 {
		t.Fatalf("active %q", store.Active())
	}
	got := store.Image(netslot.Slot1)
	zr, err := gzip.NewReader(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := out.ReadFrom(zr); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), img) {
		t.Fatal("round-trip image mismatch")
	}

	// Empty slot => inactive (slot 2).
	res2, err := cl.Put(img, PushOptions{From: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if store.Image(netslot.Slot2) == nil {
		t.Fatal("expected push to inactive slot 2")
	}
	_ = res2

	if err := cl.Select(netslot.Slot2, true); err != nil {
		t.Fatal(err)
	}
	if store.Active() != netslot.Slot2 {
		t.Fatalf("active %q", store.Active())
	}
	<-done
	if boot.n != 1 {
		t.Fatalf("boot calls: %d", boot.n)
	}

	st, err := store.Status()
	if err != nil {
		t.Fatal(err)
	}
	text := FormatStatus(st)
	if !strings.Contains(text, "slot=2 label=BOOTGODEEP2 present=1") {
		t.Fatal(text)
	}
}

func TestRejectBadImage(t *testing.T) {
	store := NewMemStore()
	srv := &Server{Store: store}
	body := EncodePutBody(PutBody{Slot: netslot.Slot1, Image: bytes.Repeat([]byte("x"), 80)})
	h := Header{Magic: Magic, Version: Version, Cmd: CmdPut, BodyLen: uint32(len(body))}
	rep, _, err := srv.handle(h, body)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusBadImg {
		t.Fatalf("status %d %s", rep.Status, rep.Message)
	}
}
