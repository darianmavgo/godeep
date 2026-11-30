package media

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

func fakeMediaReg() *mmio.Fake {
	f := mmio.NewFake()
	f.OnWrite = func(f *mmio.Fake, off uint64, v uint32) bool {
		if off == REG_CTRL && v&CTRL_START != 0 {
			f.Set(REG_OUTSIZE, 4096)
			f.Set(REG_STATUS, STATUS_DONE)
			return true
		}
		if off == REG_STATUS {
			f.Set(REG_STATUS, f.Get(REG_STATUS)&^v)
			return true
		}
		return false
	}
	return f
}

func TestAllMediaEngines(t *testing.T) {
	f := fakeMediaReg()
	for _, d := range Drivers(func(uint64) mmio.Regs { return f }) {
		dev.Register(d)
	}
	mem := make([]byte, 1<<18)
	alloc := dma.New(dma.Region{Base: 0x1000_0000, Mem: mem})
	src, _ := alloc.Alloc(4096, 64)
	dst, _ := alloc.Alloc(4096, 64)
	defer src.Free()
	defer dst.Free()

	mgr := dev.NewManager(proc.NewTable(), nil, alloc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx, []dev.Node{
		{Name: "avd0", Compatible: CompatAVD, Reg: []dev.Range{{Base: 0x2_7000_0000, Size: 0x4000}}},
		{Name: "ave0", Compatible: CompatAVE, Reg: []dev.Range{{Base: 0x2_7100_0000, Size: 0x4000}}},
		{Name: "jpeg0", Compatible: CompatJPEG, Reg: []dev.Range{{Base: 0x2_7200_0000, Size: 0x4000}}},
		{Name: "scaler0", Compatible: CompatScaler, Reg: []dev.Range{{Base: 0x2_7300_0000, Size: 0x4000}}},
	})

	avdSvc, err := mgr.Get(ctx, "avd0")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := avdSvc.(*Engine).DecodeVideo(ctx, CodecHEVC, src, dst, 2048); err != nil || n != 4096 {
		t.Fatalf("DecodeVideo = %d, %v", n, err)
	}
	aveSvc, _ := mgr.Get(ctx, "ave0")
	if n, err := aveSvc.(*Engine).EncodeVideo(ctx, CodecH264, src, dst, 1920, 1080, 8_000_000); err != nil || n != 4096 {
		t.Fatalf("EncodeVideo = %d, %v", n, err)
	}
	jpegSvc, _ := mgr.Get(ctx, "jpeg0")
	if n, err := jpegSvc.(*Engine).EncodeJPEG(ctx, src, dst, 1280, 720, 85); err != nil || n != 4096 {
		t.Fatalf("EncodeJPEG = %d, %v", n, err)
	}
	scalerSvc, _ := mgr.Get(ctx, "scaler0")
	if n, err := scalerSvc.(*Engine).Scale2D(ctx, src, dst, 3456, 2234, 1728, 1117); err != nil || n != 4096 {
		t.Fatalf("Scale2D = %d, %v", n, err)
	}
	if d := jpegSvc.(*Engine).Devices()[0]; !strings.Contains(d, "JPEG") || !strings.Contains(d, "jobs 1") {
		t.Fatalf("Devices = %q", d)
	}
}
