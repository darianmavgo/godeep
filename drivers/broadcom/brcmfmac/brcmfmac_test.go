package brcmfmac

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"

	"testing"

	"godeep/kernel/dma"

	"godeep/kernel/netdev"
)

func TestPackNVRAMAndTRX(t *testing.T) {
	raw := []byte("# Broadcom NVRAM\n\nmacaddr=00:11:22:33:44:55 # comment\r\nccode=US\n")
	packed := PackNVRAM(raw)
	if len(packed)%4 != 0 || len(packed) < 8 {
		t.Fatalf("packed len = %d", len(packed))
	}
	token := binary.LittleEndian.Uint32(packed[len(packed)-4:])
	words := uint32((len(packed) - 4) / 4)
	if token&0xffff != words || token>>16 != (^words)&0xffff {
		t.Fatalf("bad NVRAM footer token %#x for %d words", token, words)
	}
	if !bytes.Contains(packed, []byte("macaddr=00:11:22:33:44:55\x00ccode=US\x00")) {
		t.Fatalf("unexpected packed NVRAM: %q", packed)
	}

	// If local Mac nvram.txt was extracted via `make wififw`, verify it packs cleanly too.
	if macNV, err := os.ReadFile("fw/nvram.txt"); err == nil {
		p := PackNVRAM(macNV)
		if len(p) < 64 || len(p)%4 != 0 {
			t.Fatalf("local fw/nvram.txt packed to %d bytes", len(p))
		}
	}

	// TRX parsing.
	trx := make([]byte, trxHeaderLen+12)
	binary.LittleEndian.PutUint32(trx[0:], trxMagic)
	binary.LittleEndian.PutUint32(trx[4:], uint32(len(trx)))
	copy(trx[trxHeaderLen:], []byte("ARM_CODE_123"))
	code, err := ParseTRX(trx)
	if err != nil || string(code) != "ARM_CODE_123" {
		t.Fatalf("ParseTRX = %q, %v", code, err)
	}
}

func TestMsgBufRingsAndIoctl(t *testing.T) {
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})

	h2d, err := NewRing(alloc, H2DCtrlItemSize, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h2d.Free()

	req := IoctlReq{IfIdx: 0, Cmd: 0x106, TransID: 42, InputLen: 16, OutputLen: 64, BufAddr: 0x1002_0000}
	if err := h2d.Push(req.Marshal()); err != nil {
		t.Fatal(err)
	}
	raw, ok := h2d.Pop()
	if !ok || raw[0] != MsgIoctlReq || binary.LittleEndian.Uint32(raw[4:]) != IoctlReqPktID ||
		binary.LittleEndian.Uint32(raw[8:]) != 0x106 || binary.LittleEndian.Uint16(raw[12:]) != 42 ||
		binary.LittleEndian.Uint64(raw[24:]) != 0x1002_0000 {
		t.Fatalf("popped = %x, ok=%v", raw, ok)
	}

	respBytes := make([]byte, D2HCtrlItemSize)
	respBytes[0] = MsgIoctlCmplt
	binary.LittleEndian.PutUint32(respBytes[4:], 7) // response buffer id
	binary.LittleEndian.PutUint16(respBytes[12:], 32)
	binary.LittleEndian.PutUint16(respBytes[14:], 42)
	binary.LittleEndian.PutUint32(respBytes[16:], 0x106)
	resp, err := ParseIoctlResp(respBytes)
	if err != nil || resp.TransID != 42 || resp.RespLen != 32 || resp.Cmd != 0x106 || resp.RequestID != 7 {
		t.Fatalf("ParseIoctlResp = %+v, %v", resp, err)
	}
}

func TestPlanRingsHostIndices(t *testing.T) {
	info := make([]byte, 60)
	binary.LittleEndian.PutUint32(info[0:], 0x1000) // ringmem
	binary.LittleEndian.PutUint16(info[52:], 8)     // max flow
	binary.LittleEndian.PutUint16(info[54:], 10)    // max submit
	binary.LittleEndian.PutUint16(info[56:], 5)     // max complete
	plan, err := PlanRings(7, 4, info)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.DMAIdx || plan.IdxSize != (10+5)*4*2 || plan.Stride != 4 || plan.MaxFlow != 8 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Common[0].Mem != 0x1000 || plan.Common[0].ItemSize != 40 || plan.Common[0].W != 0 || plan.Common[0].R != 40 {
		t.Fatalf("h2d ctrl = %+v", plan.Common[0])
	}
	if plan.Common[3].ItemSize != 24 || plan.Common[4].ItemSize != 40 {
		t.Fatalf("v7 sizes tx %d rx %d", plan.Common[3].ItemSize, plan.Common[4].ItemSize)
	}
	if plan.Common[2].W != 80 || plan.FlowW != 8 || plan.FlowR != 48 {
		t.Fatalf("d2h W %d flow W %d R %d", plan.Common[2].W, plan.FlowW, plan.FlowR)
	}
	// version 5 derives the counts from one field, and keeps the smaller item sizes
	binary.LittleEndian.PutUint16(info[52:], 6)
	binary.LittleEndian.PutUint32(info[4:], 0x2000)
	binary.LittleEndian.PutUint32(info[8:], 0x3000)
	binary.LittleEndian.PutUint32(info[12:], 0x4000)
	old, err := PlanRings(5, 0, info)
	if err != nil {
		t.Fatal(err)
	}
	if old.DMAIdx || old.Submit != 6 || old.MaxFlow != 4 || old.Complete != 3 || old.Common[3].ItemSize != 16 {
		t.Fatalf("v5 plan = %+v tx size %d", old, old.Common[3].ItemSize)
	}
	if old.Common[0].W != 0x2000 || old.Common[0].R != 0x3000 || old.FlowW != 0x2008 || old.Common[2].W != 0x4000 {
		t.Fatalf("v5 TCM indices: %+v flowW %#x", old.Common[0], old.FlowW)
	}
}

func TestParseSharedInfo(t *testing.T) {
	b := make([]byte, 80)
	binary.LittleEndian.PutUint32(b[0:], 7|SharedDMAIndex|SharedHostReady1)
	binary.LittleEndian.PutUint32(b[20:], 0x1111)
	binary.LittleEndian.PutUint32(b[36:], 8)
	binary.LittleEndian.PutUint32(b[48:], 0xabc0)
	sh, err := ParseSharedInfo(b)
	if err != nil || sh.Version != 7 || sh.MaxRxPost != 255 || sh.RxDataOffset != 8 || sh.RingInfoPtr != 0xabc0 || sh.idxSize() != 4 {
		t.Fatalf("%+v %v", sh, err)
	}
	b[0] = 4
	if _, err := ParseSharedInfo(b); err == nil {
		t.Fatal("version 4 accepted")
	}
}

func TestFirmwareEventAndTxPost(t *testing.T) {
	pkt := make([]byte, 40)
	pkt[19], pkt[20], pkt[21] = 0x00, 0x10, 0x18
	binary.BigEndian.PutUint16(pkt[26:], EventFlagLink)
	binary.BigEndian.PutUint32(pkt[28:], EventLink)
	binary.BigEndian.PutUint32(pkt[32:], EventStatusSuccess)
	ev, err := ParseFirmwareEvent(pkt)
	if err != nil || ev.Type != EventLink || ev.Flags != EventFlagLink || ev.Status != 0 {
		t.Fatalf("event = %+v %v", ev, err)
	}
	if _, err := ParseFirmwareEvent(pkt[:20]); err == nil {
		t.Fatal("short event accepted")
	}
	frame := []byte{1, 2, 3, 4, 5, 6, 9, 9, 9, 9, 9, 9, 0x08, 0x00, 0xaa, 0xbb}
	item, err := txPostItem(3, 0, frame, 0x2000)
	if err != nil || item[0] != MsgTxPost || binary.LittleEndian.Uint32(item[4:]) != 4 ||
		item[23] != 1 || binary.LittleEndian.Uint16(item[42:]) != 2 || binary.LittleEndian.Uint64(item[32:]) != 0x2000 {
		t.Fatalf("tx post %x %v", item, err)
	}
	rx := rxPostItem(9, 0x3000, 2048)
	if rx[0] != MsgRxBufPost || binary.LittleEndian.Uint32(rx[4:]) != 9 ||
		binary.LittleEndian.Uint16(rx[10:]) != 2048 || binary.LittleEndian.Uint64(rx[24:]) != 0x3000 {
		t.Fatalf("rx post %x", rx)
	}
}

func TestWPA2JoinLayout(t *testing.T) {
	pmk := bytes.Repeat([]byte{0xab}, 32)
	body, err := encodeWsecPMK(pmk)
	if err != nil || len(body) != wsecPMKLen {
		t.Fatalf("pmk len %d %v", len(body), err)
	}
	if binary.LittleEndian.Uint16(body[0:]) != 32 || binary.LittleEndian.Uint16(body[2:]) != 0 {
		t.Fatalf("pmk header %x", body[:4])
	}
	if !bytes.Equal(body[4:36], pmk) || bytes.Contains(body[36:], []byte{0xab}) {
		t.Fatal("PMK bytes are not at offset 4 of the 132-byte struct")
	}
	if _, err := encodeWsecPMK(make([]byte, 129)); err == nil {
		t.Fatal("a 129-byte PMK was accepted")
	}

	join := encodeExtJoin("GoDeep")
	if len(join) != extJoinLen || binary.LittleEndian.Uint32(join[0:]) != 6 || string(join[4:10]) != "GoDeep" {
		t.Fatalf("join ssid %x", join[:36])
	}
	if join[36] != 0xff || join[37] != 0 || join[38] != 0 || join[39] != 0 {
		t.Fatalf("scan_type %x", join[36:40])
	}
	for _, off := range []int{40, 44, 48, 52} {
		if binary.LittleEndian.Uint32(join[off:]) != 0xffffffff {
			t.Fatalf("dwell at %d = %x", off, join[off:off+4])
		}
	}
	if !bytes.Equal(join[56:62], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}) || binary.LittleEndian.Uint32(join[64:]) != 0 {
		t.Fatalf("bssid/chanspec %x", join[56:])
	}

	ssid := encodeSSID("GoDeep")
	if len(ssid) != ssidParamLen || binary.LittleEndian.Uint32(ssid) != 6 || string(ssid[4:10]) != "GoDeep" {
		t.Fatalf("SET_SSID fallback %x", ssid)
	}
	if !bytes.Equal(encodeJoinPref(), []byte{4, 2, 8, 1, 1, 2, 0, 0}) {
		t.Fatalf("join_pref %x", encodeJoinPref())
	}
	mask := wccEventMask()
	if len(mask) != wccEventMaskLen || mask[0] != 0x61 || mask[1] != 0x18 || mask[2] != 0x01 || mask[5] != 0x40 || mask[6] != 0x40 {
		t.Fatalf("event mask %x", mask)
	}
}

func TestDerivePMKVector(t *testing.T) {
	// IEEE 802.11i / RFC 6070 standard test vector:
	// passphrase="password", ssid="IEEE" -> f42c6fc52df0ebef9ebb4b90b38a5f902e83fe1b135a70e23aed762e9710a12e
	got := DerivePMK("password", "IEEE")
	const want = "f42c6fc52df0ebef9ebb4b90b38a5f902e83fe1b135a70e23aed762e9710a12e"
	if h := hex.EncodeToString(got[:]); h != want {
		t.Fatalf("DerivePMK = %s, want %s", h, want)
	}
}

func TestLoadFirmwareOptional(t *testing.T) {
	fw, err := LoadFirmware()
	if err != nil {
		t.Fatal(err)
	}
	if len(fw.Image) == 0 && (len(fw.NVRAM) != 0 || len(fw.CLM) != 0 || len(fw.TxCap) != 0) {
		t.Fatal("regulatory or nvram blob without firmware.bin")
	}
}

func TestBlobChunkHeader(t *testing.T) {
	data := []byte{1, 2, 3, 4}
	b := encodeBlobChunk(dlBegin|dlEnd, BlobCLM, data)
	// Linux: flag | DLOAD_HANDLER_VER<<12, type DL_TYPE_CLM (2), crc 0
	if binary.LittleEndian.Uint16(b[0:]) != 0x1006 || binary.LittleEndian.Uint16(b[2:]) != 2 {
		t.Fatalf("flags/type = %x", b[:4])
	}
	if binary.LittleEndian.Uint32(b[4:]) != uint32(len(data)) || binary.LittleEndian.Uint32(b[8:]) != 0 {
		t.Fatalf("len/crc header = %x", b[:12])
	}
	if !bytes.Equal(b[12:], data) {
		t.Fatalf("payload = %x", b[12:])
	}
}

func TestLinkDownSchedulesRejoin(t *testing.T) {
	w := &Device{joinSSID: "GoDeep", joinPass: "secret", linkUp: true, associated: true, ssid: "GoDeep", assocOK: true, eapOK: true}
	w.applyEvent(Event{Type: EventLink}) // flag clear: the link dropped
	if w.linkUp || w.Associated() || !w.pendingRejoin {
		t.Fatalf("after link down: up=%v assoc=%v rejoin=%v", w.linkUp, w.Associated(), w.pendingRejoin)
	}
	ssid, pass, ok := w.takeRejoin()
	if !ok || ssid != "GoDeep" || pass != "secret" || w.rejoins != 1 {
		t.Fatalf("rejoin = %q %q %v (n=%d)", ssid, pass, ok, w.rejoins)
	}
	w.applyEvent(Event{Type: EventSetSSID, Status: EventStatusSuccess})
	if w.Associated() {
		t.Fatal("WPA join must wait for the 4-way handshake")
	}
	w.applyEvent(Event{Type: EventPSKSup, Status: EventFwsupCompleted})
	if !w.linkUp || w.rejoins != 0 || !w.Associated() {
		t.Fatalf("handshake did not finish the join: %+v", w)
	}
	open := &Device{joinSSID: "cafe", ssid: "cafe"}
	open.applyEvent(Event{Type: EventSetSSID, Status: EventStatusSuccess})
	if !open.Associated() {
		t.Fatal("an open network is up on SET_SSID")
	}
}

// A retry must keep the count takeRejoin already incremented. Zeroing it
// inside the join (as Connect used to) made the cap of maxRejoins unreachable
// and the serve loop joined on every link-down forever.
func TestRejoinBudgetSurvivesRetry(t *testing.T) {
	w := &Device{joinSSID: "GoDeep", joinPass: "secret", linkUp: true, associated: true, ssid: "GoDeep", assocOK: true, eapOK: true}
	for i := 1; i <= maxRejoins; i++ {
		w.applyEvent(Event{Type: EventLink})
		ssid, pass, ok := w.takeRejoin()
		if !ok || ssid != "GoDeep" || pass != "secret" || w.rejoins != i {
			t.Fatalf("rejoin %d: ok=%v n=%d", i, ok, w.rejoins)
		}
		if got := w.noteJoin(ssid, pass, false); w.rejoins != i || w.pendingRejoin {
			t.Fatalf("retry %d cleared the budget: n=%d pending=%v (%s)", i, w.rejoins, w.pendingRejoin, got)
		}
	}
	w.applyEvent(Event{Type: EventLink})
	if _, _, ok := w.takeRejoin(); ok || w.pendingRejoin {
		t.Fatalf("rejoin past %d: pending=%v n=%d", maxRejoins, w.pendingRejoin, w.rejoins)
	}
	if got := w.noteJoin("GoDeep", "secret", true); w.rejoins != 0 || got != `joining "GoDeep" (00:00:00:00:00:00)` {
		t.Fatalf("fresh join = %q rejoins=%d", got, w.rejoins)
	}
	w.applyEvent(Event{Type: EventLink})
	if _, _, ok := w.takeRejoin(); !ok || w.rejoins != 1 {
		t.Fatalf("fresh join did not restart the budget: ok=%v n=%d", ok, w.rejoins)
	}
}

func TestSendBeforeAssociation(t *testing.T) {
	alloc := dma.New(dma.Region{Base: 0x1000, Mem: make([]byte, 4096)})
	w := &Device{booted: true, alloc: alloc}
	err := w.Send(context.Background(), []byte{1, 2, 3, 4})
	if !errors.Is(err, errNotJoined) {
		t.Fatalf("Send = %v, want not associated", err)
	}
	var nic netdev.NIC = w
	if _, ok := any(unbooted{w}).(netdev.NIC); ok || nic.MTU() != 1500 {
		t.Fatal("unbooted must not be a NIC")
	}
}

// Linux brcmf_alloc_rtlv for the random seed: footer {0x100, 0xfeedc0de}
// in the 8 bytes below the NVRAM, the 256 seed bytes below the footer.
func TestSeedFooter(t *testing.T) {
	footerAt, footer, seedAt := seedFooter(0x7c0000)
	if footerAt != 0x7bfff8 || seedAt != 0x7bfef8 {
		t.Fatalf("footer at %#x, seed at %#x", footerAt, seedAt)
	}
	if binary.LittleEndian.Uint32(footer[0:]) != 0x100 || binary.LittleEndian.Uint32(footer[4:]) != 0xfeedc0de {
		t.Fatalf("footer = %x", footer)
	}
	if ramBaseFor(t, 0x4387) != 0x740000 || !needsSeed(0x4387) {
		t.Fatal("BCM4387: RAM base 0x740000 and a seed, as Linux")
	}
}

func ramBaseFor(t *testing.T, chip uint16) uint32 {
	b, ok := ramBase(chip)
	if !ok {
		t.Fatalf("no RAM base for %#x", chip)
	}
	return b
}
