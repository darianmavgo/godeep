package ans

import (
	"testing"

	"godeep/kernel/fdt"
)

const (
	nvmeBase = 0x3_93cc_0000
	ansBase  = 0x3_8f40_0000
	mboxBase = 0x3_8f40_8000
	sartBase = 0x3_93c5_0000
)

func TestConfigFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("power-management@28e080000")
	b.PropRegs(2, 2, fdt.Range{Base: 0x2_8e08_0000, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 1)
	b.Begin("power-controller@3c8")
	b.PropStrings("compatible", "apple,pmgr-pwrstate")
	b.PropU32("reg", 0x3c8, 8)
	b.PropU32("#power-domain-cells", 0)
	b.PropU32("#reset-cells", 0)
	b.PropU32("phandle", 1)
	b.End()
	b.End()
	b.Begin("mbox@38f408000")
	b.PropRegs(2, 2, fdt.Range{Base: mboxBase, Size: 0x4000})
	b.PropU32("#mbox-cells", 0)
	b.PropU32("power-domains", 1)
	b.PropU32("phandle", 2)
	b.End()
	b.Begin("sart@393c50000")
	b.PropRegs(2, 2, fdt.Range{Base: sartBase, Size: 0x10000})
	b.PropU32("power-domains", 1)
	b.PropU32("phandle", 3)
	b.End()
	b.Begin("nvme@393cc0000")
	b.PropStrings("compatible", Compatible, "apple,nvme-ans2")
	b.PropRegs(2, 2, fdt.Range{Base: nvmeBase, Size: 0x40000}, fdt.Range{Base: ansBase, Size: 0x4000})
	b.PropStrings("reg-names", "nvme", "ans")
	b.PropU32("mboxes", 2)
	b.PropU32("apple,sart", 3)
	b.PropU32("power-domains", 1)
	b.PropU32("resets", 1)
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
	c, err := ConfigFromFDT(root.Find("/nvme@393cc0000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.NVMe != nvmeBase || c.ANS != ansBase || c.Mailbox != mboxBase || c.SART != sartBase {
		t.Fatalf("%+v", c)
	}
	if len(c.Power) != 1 || c.Reset == nil || c.Reset.Addr != 0x2_8e08_03c8 {
		t.Fatalf("power %+v reset %+v", c.Power, c.Reset)
	}
}
