package mca

import (
	"context"
	"strings"
	"testing"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

func TestMCAConfigureAndStart(t *testing.T) {
	clusters := mmio.NewFake()
	sw := mmio.NewFake()
	regs := func(base uint64) mmio.Regs {
		if base == 0x2_9b60_0000 {
			return clusters
		}
		return sw
	}
	for _, d := range Drivers(regs) {
		dev.Register(d)
	}
	mgr := dev.NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mgr.Start(ctx, []dev.Node{{
		Name:       "mca0",
		Compatible: Compatible,
		Reg: []dev.Range{
			{Base: 0x2_9b60_0000, Size: 6 * ClusterStride},
			{Base: 0x2_9b80_0000, Size: 6 * SwitchStride},
		},
		Config: Config{NClusters: 6, MCLKHz: 24_576_000},
	}})
	svc, err := mgr.Get(ctx, "mca0")
	if err != nil {
		t.Fatal(err)
	}
	ctl := svc.(*Controller)

	if err := ctl.ConfigureI2S(2, Format{SampleRateHz: 48000, BitWidth: 32, Slots: 2}); err != nil {
		t.Fatal(err)
	}
	// BCLK = 48000 * 32 * 2 = 3,072,000 Hz; div = 24,576,000 / 3,072,000 = 8 -> hi=4, lo=4 -> regs=3,3.
	if hi := clusters.Get(clOff(2, REG_SYNCGEN_HI_PERIOD)); hi != 3 {
		t.Fatalf("HI_PERIOD = %d, want 3", hi)
	}
	if lo := clusters.Get(clOff(2, REG_SYNCGEN_LO_PERIOD)); lo != 3 {
		t.Fatalf("LO_PERIOD = %d, want 3", lo)
	}
	if bs := clusters.Get(clOff(2, SERDES_TXA+SERDES_BITSTART)); bs != 1 {
		t.Fatalf("BITSTART = %d, want 1", bs)
	}
	if da := sw.Get(2*SwitchStride + REG_DMA_ADAPTER_A); da != 2 {
		t.Fatalf("DMA_ADAPTER_A = %d, want 2", da)
	}

	if err := ctl.StartTX(2); err != nil {
		t.Fatal(err)
	}
	if clusters.Get(clOff(2, SERDES_TXA+SERDES_STATUS)) != SERDES_STATUS_EN {
		t.Fatal("TXA not enabled")
	}
	if d := ctl.Devices()[0]; !strings.Contains(d, "running mask 0x4") {
		t.Fatalf("Devices = %q", d)
	}
	if err := ctl.StopTX(2); err != nil {
		t.Fatal(err)
	}
	if clusters.Get(clOff(2, SERDES_TXA+SERDES_STATUS)) != 0 {
		t.Fatal("TXA not stopped")
	}
}

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("mca@29b600000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2,
		fdt.Range{Base: 0x29b600000, Size: 6 * ClusterStride},
		fdt.Range{Base: 0x29b800000, Size: 6 * SwitchStride},
	)
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ConfigFromFDT(root.Find("/mca@29b600000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NClusters != 6 {
		t.Fatalf("NClusters = %d, want 6", cfg.NClusters)
	}
}
