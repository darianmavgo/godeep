package sio

import (
	"testing"

	"godeep/kernel/fdt"
)

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("iommu@39b004000")
	b.PropU32("phandle", 10)
	b.PropU32("#iommu-cells", 1)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39b004000, Size: 0x4000})
	b.End()
	b.Begin("mbox@39bc08000")
	b.PropU32("phandle", 11)
	b.PropU32("#mbox-cells", 0)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc08000, Size: 0x4000})
	b.End()
	b.Begin("sio@39bc00000")
	b.PropStrings("compatible", Compatible)
	b.PropRegs(2, 2, fdt.Range{Base: 0x39bc00000, Size: 0x4000})
	b.PropU32("mboxes", 11)
	b.PropU32("iommus", 10, 2)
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
	c, err := ConfigFromFDT(root.Find("/sio@39bc00000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CPU != 0x39bc00000 || c.Mailbox != 0x39bc08000 || c.DART != 0x39b004000 || c.DARTStream != 2 {
		t.Fatalf("Config = %+v", c)
	}
}
