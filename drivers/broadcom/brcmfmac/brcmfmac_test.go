package brcmfmac

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/netdev"
	"godeep/kernel/proc"
)

type fakeCfg struct {
	window uint32
}

func (c *fakeCfg) ConfigRead32(reg uint64) uint32 {
	if reg == PCI_BAR0_WINDOW {
		return c.window
	}
	return 0
}

func (c *fakeCfg) ConfigWrite32(reg uint64, v uint32) {
	if reg == PCI_BAR0_WINDOW {
		c.window = v
	}
}

func newFakeBCM4387() (*fakeCfg, *mmio.Fake, *mmio.Fake) {
	cfg := &fakeCfg{}
	bar0 := mmio.NewFake()
	tcm := mmio.NewFake()

	const eromBase = 0x1810_0000
	bpMem := map[uint32]uint32{
		ChipCommonBase + CC_CHIPID:       0x4387 | (2 << 16) | (1 << 20),
		ChipCommonBase + CC_CAPABILITIES: 0x1234_5678,
		ChipCommonBase + CC_EROMPTR:      eromBase,

		// Core 0: ChipCommon (0x800), slave base 0x18000000, wrapper 0x18101000
		eromBase + 0x00: eromValid | eromCI | (CoreChipCommon << 8),
		eromBase + 0x04: 5 << 24,
		eromBase + 0x08: eromValid | eromAddr | eromADSlave | 0x1800_0000,
		eromBase + 0x0c: eromValid | eromAddr | eromADWrapS | 0x1810_1000,

		// Core 1: ARM CA7 (0x847), slave base 0x18002000, wrapper 0x18102000
		eromBase + 0x10: eromValid | eromCI | (CoreARMCA7 << 8),
		eromBase + 0x14: 1 << 24,
		eromBase + 0x18: eromValid | eromAddr | eromADSlave | 0x1800_2000,
		eromBase + 0x1c: eromValid | eromAddr | eromADWrapS | 0x1810_2000,

		// Core 2: PCIe2 (0x83c), slave base 0x18003000, wrapper 0x18103000
		eromBase + 0x20: eromValid | eromCI | (CorePCIe2 << 8),
		eromBase + 0x24: 9 << 24,
		eromBase + 0x28: eromValid | eromAddr | eromADSlave | 0x1800_3000,
		eromBase + 0x2c: eromValid | eromAddr | eromADWrapS | 0x1810_3000,
		eromBase + 0x30: eromEnd,
	}

	bar0.OnRead = func(_ *mmio.Fake, off uint64) (uint32, bool) {
		return bpMem[cfg.window+uint32(off)], true
	}
	bar0.OnWrite = func(_ *mmio.Fake, off uint64, v uint32) bool {
		bpMem[cfg.window+uint32(off)] = v
		return true
	}
	return cfg, bar0, tcm
}

func TestBackplaneAndEROM(t *testing.T) {
	cfg, bar0, _ := newFakeBCM4387()
	bp := NewBackplane(cfg, bar0)

	info := bp.ReadChipInfo()
	if info.ID != 0x4387 || info.Rev != 2 || info.Package != 1 {
		t.Fatalf("ChipInfo = %+v", info)
	}
	cores := bp.EnumerateCores(info.EROMPtr)
	if len(cores) != 3 {
		t.Fatalf("cores = %+v, want 3", cores)
	}
	if cores[1].ID != CoreARMCA7 || cores[1].Base != 0x1800_2000 || cores[1].WrapBase != 0x1810_2000 {
		t.Fatalf("core[1] = %+v", cores[1])
	}
	bp.ResetCore(cores[1])
	if got := bp.Read32(cores[1].WrapBase + AI_IOCTRL); got != AI_IOCTRL_CLOCK {
		t.Fatalf("AI_IOCTRL after reset = %#x", got)
	}
}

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

func TestFirmwareUploadAndDriver(t *testing.T) {
	cfg, bar0, tcm := newFakeBCM4387()
	// Build a fake PCI config window with our BCM4387 at bus 1 dev 0 fn 0.
	ecam := mmio.NewFake()
	ecam.OnWrite = func(_ *mmio.Fake, off uint64, v uint32) bool {
		cfg.ConfigWrite32(off, v)
		return true
	}
	ecam.OnRead = func(_ *mmio.Fake, off uint64) (uint32, bool) {
		return cfg.ConfigRead32(off), true
	}

	// Probe through Backplane + Device directly (Driver requires *pci.Function
	// with private cfg set by drivers/pci, so verify both Device.UploadFirmware
	// and Driver's vendor validation).
	bp := NewBackplane(cfg, bar0)
	svc := &Device{
		fn:    &pci.Function{Vendor: VendorBroadcom, Device: DeviceBCM4387},
		bp:    bp,
		tcm:   tcm,
		chip:  bp.ReadChipInfo(),
		cores: bp.EnumerateCores(bp.ReadChipInfo().EROMPtr),
		state: "probed",
	}
	if err := svc.UploadFirmware(Firmware{
		Image: []byte("0123456789abcdef"),
		NVRAM: []byte("macaddr=aa:bb:cc:dd:ee:ff\n"),
	}, 0x10000); err != nil {
		t.Fatal(err)
	}
	if got := tcm.Get(0); got != binary.LittleEndian.Uint32([]byte("0123")) {
		t.Fatalf("TCM[0] = %#x", got)
	}
	if d := svc.Devices()[0]; !strings.Contains(d, "BCM4387") || !strings.Contains(d, "firmware loaded") {
		t.Fatalf("Devices = %q", d)
	}

	// Reject non-Broadcom class 028000 device cleanly.
	dev.Register(Driver(func(uint64) mmio.Regs { return bar0 }))
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	mgr.Backoff = 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{{
		Name:       "net_other",
		Compatible: Compatible,
		Config:     &pci.Function{Vendor: 0x8086, Device: 0x1234},
	}})
	if _, err := mgr.Get(ctx, "net_other"); err == nil || !strings.Contains(err.Error(), "unsupported vendor") {
		t.Fatalf("want unsupported vendor error, got %v", err)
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

func TestFullWiFiBootConnectAndNIC(t *testing.T) {
	const dmaBase = 0x1000_0000
	const tcmSize = 0x20000
	dmaMem := make([]byte, 2<<20)
	alloc := dma.New(dma.Region{Base: dmaBase, Mem: dmaMem})

	cfg, bar0, tcm := newFakeBCM4387()
	bp := NewBackplane(cfg, bar0)
	chip := bp.ReadChipInfo()
	cores := bp.EnumerateCores(chip.EROMPtr)

	svc := &Device{
		fn:    &pci.Function{Vendor: VendorBroadcom, Device: DeviceBCM4387, DMA: alloc},
		bp:    bp,
		tcm:   tcm,
		alloc: alloc,
		chip:  chip,
		cores: cores,
		state: "probed",
	}
	defer svc.CloseRings()

	// Simulated BCM4387 firmware hooks:
	// 1. When ARM CA7 reset is released (AI_RESETCTRL=0), populate SharedInfo in TCM.
	// 2. When PCIe2 H2D doorbell rings, process H2D control IOCTLs and TX/RX data frames!
	var fwMu sync.Mutex
	var joinedSSID string
	var gotPMK [32]byte
	var txSeen [][]byte
	origWrite := bar0.OnWrite
	bar0.OnWrite = func(f *mmio.Fake, off uint64, v uint32) bool {
		addr := cfg.window + uint32(off)
		origWrite(f, off, v)

		// ARM CA7 reset released -> firmware publishes SharedInfo in TCM.
		if addr == 0x1810_2000+AI_RESETCTRL && v == 0 {
			const sharedOff = 0x10000
			const ringInfoOff = 0x10100
			tcm.Set(sharedOff+20, 0x4387_cafe) // FWID
			tcm.Set(sharedOff+24, ringInfoOff) // RingInfoPtr
			tcm.Set(tcmSize-4, sharedOff)
			return true
		}

		// PCIe2 doorbell -> service H2D Ctrl / TX Flow rings.
		if addr == 0x1800_3000+PCIE2_H2D_RING_DB {
			ringID := uint16(v >> 16)
			fwMu.Lock()
			defer fwMu.Unlock()
			switch ringID {
			case H2D_RING_CTRL:
				for {
					raw, ok := svc.h2dCtrl.Pop()
					if !ok {
						break
					}
					cmd := binary.LittleEndian.Uint32(raw[16:])
					tid := binary.LittleEndian.Uint16(raw[20:])
					inLen := binary.LittleEndian.Uint16(raw[22:])
					bufBus := binary.LittleEndian.Uint64(raw[32:])
					buf := dmaMem[bufBus-dmaBase:]
					var respLen uint16
					switch cmd {
					case WLC_GET_VAR:
						if bytes.HasPrefix(buf[:inLen], []byte("cur_etheraddr\x00")) {
							copy(buf, []byte{0x02, 0x43, 0x87, 0xaa, 0xbb, 0xcc})
							respLen = 6
						}
					case WLC_SCAN:
						var rec [42]byte
						copy(rec[0:6], []byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01})
						rec[6] = 36
						rssi := int8(-48)
						rec[7] = byte(rssi)
						rec[8] = 1 // WPA2
						rec[9] = 6
						copy(rec[10:], "GoDeep")
						copy(buf, rec[:])
						respLen = 42
					case WLC_SET_WSEC_PMK:
						copy(gotPMK[:], buf[4:36])
					case WLC_SET_SSID:
						slen := binary.LittleEndian.Uint32(buf[0:])
						joinedSSID = string(buf[4 : 4+slen])
					}
					resp := make([]byte, D2HCtrlItemSize)
					resp[0] = MsgIoctlResp
					binary.LittleEndian.PutUint16(resp[14:], respLen)
					binary.LittleEndian.PutUint16(resp[16:], tid)
					binary.LittleEndian.PutUint32(resp[20:], cmd)
					_ = svc.d2hCtrl.Push(resp)
				}
			case H2D_RING_TXFLOW:
				for {
					raw, ok := svc.h2dTxFlow.Pop()
					if !ok {
						break
					}
					pktID := binary.LittleEndian.Uint32(raw[8:])
					flen := int(binary.LittleEndian.Uint16(raw[12:]))
					bufBus := binary.LittleEndian.Uint64(raw[24:])
					frame := append([]byte(nil), dmaMem[bufBus-dmaBase:bufBus-dmaBase+uint64(flen)]...)
					txSeen = append(txSeen, frame)

					// Acknowledge TX completion.
					txCpl := make([]byte, D2HTxCplSize)
					txCpl[0] = MsgTxStatus
					binary.LittleEndian.PutUint32(txCpl[8:], pktID)
					_ = svc.d2hTxCpl.Push(txCpl)

					// Loop the frame back into an RX buffer so Recv() verifies the data path!
					if rxPost, ok := svc.h2dRxPost.Pop(); ok {
						rxID := binary.LittleEndian.Uint32(rxPost[8:])
						rxBus := binary.LittleEndian.Uint64(rxPost[16:])
						copy(dmaMem[rxBus-dmaBase:], frame)
						rxCpl := make([]byte, D2HRxCplSize)
						rxCpl[0] = MsgRxComplete
						binary.LittleEndian.PutUint32(rxCpl[8:], rxID)
						binary.LittleEndian.PutUint16(rxCpl[12:], uint16(len(frame)))
						rxCpl[14], rxCpl[15] = 0, 0
						_ = svc.d2hRxCpl.Push(rxCpl)
					}
				}
			}
			return true
		}
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.Boot(ctx, Firmware{
		Image: []byte("ARM_FIRMWARE_IMAGE_0123456789"),
		NVRAM: []byte("ccode=US\nmacaddr=02:43:87:aa:bb:cc\n"),
	}, tcmSize); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadBlob(ctx, "clmload", BlobCLM, bytes.Repeat([]byte{0x11}, blobChunk+8)); err != nil {
		t.Fatal(err)
	}
	mac, err := svc.ReadMAC(ctx)
	if err != nil || mac != [6]byte{0x02, 0x43, 0x87, 0xaa, 0xbb, 0xcc} {
		t.Fatalf("ReadMAC = %x, %v", mac, err)
	}
	bsss, err := svc.Scan(ctx)
	if err != nil || len(bsss) != 1 || bsss[0].SSID != "GoDeep" || bsss[0].Channel != 36 || !bsss[0].WPA2 {
		t.Fatalf("Scan = %+v, %v", bsss, err)
	}
	if err := svc.Connect(ctx, "GoDeep", "supersecret"); err != nil {
		t.Fatal(err)
	}
	fwMu.Lock()
	if joinedSSID != "GoDeep" || gotPMK != DerivePMK("supersecret", "GoDeep") {
		t.Fatalf("Connect state: ssid=%q pmk match=%v", joinedSSID, gotPMK == DerivePMK("supersecret", "GoDeep"))
	}
	fwMu.Unlock()

	// Exercise netdev.NIC Send & Recv end-to-end.
	wantFrame := bytes.Repeat([]byte{0x5a}, 64)
	if err := svc.Send(ctx, wantFrame); err != nil {
		t.Fatal(err)
	}
	gotFrame, err := svc.Recv(ctx)
	if err != nil || !bytes.Equal(gotFrame, wantFrame) {
		t.Fatalf("Recv = %x, %v", gotFrame, err)
	}
	if d := svc.Devices()[0]; !strings.Contains(d, `connected to "GoDeep"`) || !strings.Contains(d, "rx 1 frames, tx 1 frames") {
		t.Fatalf("Devices = %q", d)
	}
	if err := svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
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
	if binary.LittleEndian.Uint16(b[0:]) != dlBegin|dlEnd || binary.LittleEndian.Uint16(b[2:]) != BlobCLM {
		t.Fatalf("flags/type = %x", b[:4])
	}
	if binary.LittleEndian.Uint32(b[4:]) != uint32(len(data)) || binary.LittleEndian.Uint32(b[8:]) != crc32.ChecksumIEEE(data) {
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
	if !w.linkUp || w.rejoins != 0 {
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
