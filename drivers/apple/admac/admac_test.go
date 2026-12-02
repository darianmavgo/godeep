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
