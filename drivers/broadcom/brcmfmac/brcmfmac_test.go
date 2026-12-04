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

	req := IoctlReq{IfIdx: 0, Cmd: 0x106, TransID: 42, InputLen: 16, OutputLen: 64, ReqBufAddr: 0x1002_0000}
	if err := h2d.Push(req.Marshal()); err != nil {
		t.Fatal(err)
	}
	raw, ok := h2d.Pop()
	if !ok || raw[0] != MsgIoctlReq || binary.LittleEndian.Uint32(raw[16:]) != 0x106 {
		t.Fatalf("popped = %x, ok=%v", raw, ok)
	}

	respBytes := make([]byte, D2HCtrlItemSize)
	respBytes[0] = MsgIoctlResp
	binary.LittleEndian.PutUint16(respBytes[14:], 32)
	binary.LittleEndian.PutUint16(respBytes[16:], 42)
	binary.LittleEndian.PutUint32(respBytes[20:], 0x106)
	resp, err := ParseIoctlResp(respBytes)
	if err != nil || resp.TransID != 42 || resp.RespLen != 32 || resp.Cmd != 0x106 {
		t.Fatalf("ParseIoctlResp = %+v, %v", resp, err)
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
	w := &Device{joinSSID: "GoDeep", joinPass: "secret", linkUp: true, ssid: "GoDeep"}
	var raw [24]byte
	raw[0] = MsgEvent
	binary.LittleEndian.PutUint32(raw[8:], EventLink)
	w.noteEvent(raw[:])
	if w.linkUp || !w.pendingRejoin {
		t.Fatalf("after link down: up=%v rejoin=%v", w.linkUp, w.pendingRejoin)
	}
	ssid, pass, ok := w.takeRejoin()
	if !ok || ssid != "GoDeep" || pass != "secret" || w.rejoins != 1 {
		t.Fatalf("rejoin = %q %q %v (n=%d)", ssid, pass, ok, w.rejoins)
	}
	raw[12], raw[13] = 1, 0
	w.noteEvent(raw[:])
	if !w.linkUp || w.rejoins != 0 || !w.Associated() {
		t.Fatalf("link up did not clear the retry count: %+v", w)
	}
}

func TestSendBeforeAssociation(t *testing.T) {
	alloc := dma.New(dma.Region{Base: 0x1000, Mem: make([]byte, 4096)})
	w := &Device{booted: true, alloc: alloc, h2dTxFlow: &Ring{ItemSize: 48, MaxItems: 4}}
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
