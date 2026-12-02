package uart

import (
	"testing"

	"godeep/kernel/fdt"
)

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("serial@39b200000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b200000, Size: 0x4000})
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
	cfg, err := ConfigFromFDT(root.Find("/serial@39b200000"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Power) != 0 {
		t.Fatalf("Power = %v", cfg.Power)
	}
}
