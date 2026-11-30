package brcmfmac

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"godeep/drivers/pci"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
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
