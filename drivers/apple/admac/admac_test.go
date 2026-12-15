package admac

import (
	"testing"

	"godeep/kernel/fdt"
)

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("admac@29b400000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x29b400000, Size: 0x34000})
	b.PropU32("apple,nchannels", 16)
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
	cfg, err := ConfigFromFDT(root.Find("/admac@29b400000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NChannels != 16 {
		t.Fatalf("NChannels = %d, want 16", cfg.NChannels)
	}
}

func TestDMAChannelsPreferred(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("dma-controller@39b400000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b400000, Size: 0x34000})
	b.PropU32("dma-channels", 16)
	b.PropU32("apple,nchannels", 24)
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
	cfg, err := ConfigFromFDT(root.Find("/dma-controller@39b400000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NChannels != 16 {
		t.Fatalf("NChannels = %d, want 16 from dma-channels", cfg.NChannels)
	}
}

func TestSpeakerDMAOffsets(t *testing.T) {
	if DescWriteOff(4) != 0x10008 {
		t.Fatalf("desc = %#x, want 0x10008", DescWriteOff(4))
	}
	if ReportReadOff(4) != 0x10108 {
		t.Fatalf("report = %#x, want 0x10108", ReportReadOff(4))
	}
	if FIFOControl(4) != 0x00c00060 {
		t.Fatalf("fifo = %#x, want 0x00c00060", FIFOControl(4))
	}
}
