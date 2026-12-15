package mca

import (
	"testing"

	"godeep/kernel/fdt"
)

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

func TestConfigFromFDTJ316Clusters(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("mca@39b600000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2,
		fdt.Range{Base: 0x39b600000, Size: 0x10000},
		fdt.Range{Base: 0x39b500000, Size: 0x20000},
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
	cfg, err := ConfigFromFDT(root.Find("/mca@39b600000"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NClusters != 4 {
		t.Fatalf("NClusters = %d, want 4", cfg.NClusters)
	}
}
