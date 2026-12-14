package pcie

import (
	"encoding/binary"
	"testing"

	"godeep/drivers/pci"
	"godeep/kernel/fdt"
)

// tree is the M1 Pro's pcie0 as Asahi's t600x-die0.dtsi and
// t600x-j314-j316.dtsi describe it (two ports enabled, two disabled).
func tree(t *testing.T) *fdt.Node {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("soc")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)

	b.Begin("interrupt-controller@28e100000")
	b.PropStrings("compatible", "apple,t6000-aic", "apple,aic2")
	b.PropU32("#interrupt-cells", 4)
	b.PropU32("phandle", 1)
	b.End()

	b.Begin("pinctrl@39b028000")
	b.PropStrings("compatible", "apple,t6000-pinctrl", "apple,pinctrl")
	b.PropRegs(2, 2, fdt.Range{Base: 0x3_9b02_8000, Size: 0x4000})
	b.PropU32("#gpio-cells", 2)
	b.PropU32("apple,npins", 255)
	b.PropU32("phandle", 2)
	b.Begin("pcie-pins")
	b.PropU32("pinmux", 0x10000|0, 0x10000|1)
	b.PropU32("phandle", 3)
	b.End()
	b.End()

	b.Begin("smc@290400000")
	b.PropStrings("compatible", "apple,t6000-smc", "apple,smc")
	b.Begin("gpio")
	b.PropStrings("compatible", "apple,smc-gpio")
	b.PropU32("#gpio-cells", 2)
	b.PropU32("phandle", 4)
	b.End()
	b.End()

	for i := 0; i < 4; i++ {
		b.Begin("iommu@58100" + string(rune('8'+i)) + "000")
		b.PropStrings("compatible", "apple,t6000-dart")
		b.PropRegs(2, 2, fdt.Range{Base: 0x5_8100_8000 + uint64(i)*0x1000000, Size: 0x4000})
		b.PropU32("#iommu-cells", 1)
		b.PropU32("phandle", uint32(10+i))
		b.End()
	}

	b.Begin("pcie@590000000")
	b.PropStrings("compatible", "apple,t6000-pcie", "apple,pcie")
	b.PropRegs(2, 2,
		fdt.Range{Base: 0x5_9000_0000, Size: 0x1000000},
		fdt.Range{Base: 0x5_8000_0000, Size: 0x100000},
		fdt.Range{Base: 0x5_8100_0000, Size: 0x4000},
		fdt.Range{Base: 0x5_8200_0000, Size: 0x4000},
		fdt.Range{Base: 0x5_8300_0000, Size: 0x4000},
		fdt.Range{Base: 0x5_8400_0000, Size: 0x4000})
	b.PropStrings("reg-names", "config", "rc", "port0", "port1", "port2", "port3")
	b.PropU32("msi-ranges", 1, 0, 0, 1581, 1, 32)
	b.PropU32("iommu-map", 0x100, 10, 1, 1, 0x200, 11, 1, 1, 0x300, 12, 1, 1, 0x400, 13, 1, 1)
	b.PropU32("bus-range", 0, 4)
	b.PropU32("#address-cells", 3)
	b.PropU32("#size-cells", 2)
	b.PropU32("ranges",
		0x43000000, 0x5, 0xa0000000, 0x5, 0xa0000000, 0x0, 0x20000000,
		0x02000000, 0x0, 0xc0000000, 0x5, 0xc0000000, 0x0, 0x40000000)
	b.PropU32("pinctrl-0", 3)
	for i, pwren := range []uint32{13, 26, 0, 0} {
		b.Begin("pci@" + string(rune('0'+i)) + ",0")
		b.PropU32("reg", uint32(i)<<11, 0, 0, 0, 0)
		b.PropU32("reset-gpios", 2, uint32(4+i), 1) // GPIO_ACTIVE_LOW
		b.PropU32("bus-range", uint32(i+1), uint32(i+1))
		if pwren != 0 {
			b.PropU32("pwren-gpios", 4, pwren, 0)
		}
		if i >= 2 {
			b.PropStrings("status", "disabled")
		}
		b.End()
	}
	b.End()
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
	return root.Find("/soc/pcie@590000000")
}

func TestConfigFromFDT(t *testing.T) {
	c, err := ConfigFromFDT(tree(t))
	if err != nil {
		t.Fatal(err)
	}
	if c.Host.ECAM != 0x5_9000_0000 || c.RC != 0x5_8000_0000 {
		t.Errorf("ECAM %#x RC %#x", c.Host.ECAM, c.RC)
	}
	if c.MSIBase != 1581 || c.MSICount != 32 {
		t.Errorf("MSI base %d count %d", c.MSIBase, c.MSICount)
	}
	if len(c.Ports) != 2 {
		t.Fatalf("%d ports, want 2 (two disabled)", len(c.Ports))
	}
	p0, p1 := c.Ports[0], c.Ports[1]
	if p0.Index != 0 || p0.Base != 0x5_8100_0000 || p0.PHY != 0x5_8008_4000 || p0.PowerKey != "gP0d" ||
		p0.DART != 0x5_8100_8000 || p0.SID != 1 || len(p0.Resets) != 1 || p0.Resets[0].Pin != 4 || p0.Resets[0].Flags != 1 {
		t.Errorf("port 0: %+v", p0)
	}
	if p1.Index != 1 || p1.PowerKey != "gP1a" || p1.DART != 0x5_8200_8000 {
		t.Errorf("port 1: %+v", p1)
	}
	if len(c.Pins) != 2 || len(c.Host.Windows) != 2 {
		t.Errorf("pins %v windows %v", c.Pins, c.Host.Windows)
	}
	if c.Bringup != nil {
		t.Error("m1n1 tree has no apple,apcie-phy; bring-up must stay off")
	}
}

func TestConfigFromFDTBringup(t *testing.T) {
	n := tree(t)
	u64p := func(v uint64) []byte {
		b := make([]byte, 8)
		binary.BigEndian.PutUint64(b, v)
		return b
	}
	n.Props["apple,apcie-phy"] = u64p(0x5_8008_0000)
	n.Props["apple,apcie-phy-ip"] = u64p(0x5_800c_0000)
	n.Props["apple,apcie-fuse"] = u64p(0x2_3d2b_c000)
	n.Props["apple,tunable-phy-ip-pll"] = []byte{1, 2, 3}
	var port0 *fdt.Node
	for _, c := range n.Children {
		if c.Name == "pci@0,0" {
			port0 = c
		}
	}
	if port0 == nil {
		t.Fatal("no pci@0,0")
	}
	port0.Props["apple,tunable-config"] = []byte{9, 9}
	port0.Props["apple,max-link-speed"] = []byte{0, 0, 0, 2}
	c, err := ConfigFromFDT(n)
	if err != nil {
		t.Fatal(err)
	}
	if c.Bringup == nil || c.Bringup.PHY != 0x5_8008_0000 || c.Bringup.PHYIP != 0x5_800c_0000 || c.Bringup.Fuse != 0x2_3d2b_c000 {
		t.Fatalf("bring-up %+v", c.Bringup)
	}
	if string(c.Bringup.PLL) != "\x01\x02\x03" {
		t.Fatalf("pll %x", c.Bringup.PLL)
	}
	p0 := c.Ports[0]
	if string(p0.ConfigTun) != "\x09\x09" || !p0.HasSpeed || p0.MaxSpeed != 2 {
		t.Fatalf("port 0 tunables %+v speed %d", p0.ConfigTun, p0.MaxSpeed)
	}
}

func TestMSIPool(t *testing.T) {
	m := newMSI(1581, 32)
	addr, data, irqs, err := m.Alloc(1)
	if err != nil || addr != DoorbellAddr || data != 0 || len(irqs) != 1 || irqs[0] != 1581 {
		t.Fatalf("%#x %d %v %v", addr, data, irqs, err)
	}
	_, data, irqs, err = m.Alloc(4) // aligned to 4
	if err != nil || data != 4 || irqs[3] != 1581+7 {
		t.Fatalf("%d %v %v", data, irqs, err)
	}
	_, data, _, _ = m.Alloc(3) // rounds to 4: next aligned free block
	if data != 8 {
		t.Fatalf("3 vectors at %d, want 8", data)
	}
	m.Free(4, 4)
	if _, data, _, _ = m.Alloc(2); data != 2 {
		t.Fatalf("2 vectors at %d, want 2", data)
	}
	if _, _, _, err := m.Alloc(64); err == nil {
		t.Fatal("64 vectors from 32")
	}
}

func TestRootPortRID(t *testing.T) {
	rp := &pci.Function{Bus: 0, Dev: 1, Bridge: true, Secondary: 2, Subordinate: 2}
	f := &pci.Function{Bus: 2, Dev: 0, Fn: 1}
	if pci.RootPort([]*pci.Function{rp, f}, f) != rp || f.RID() != 0x201 {
		t.Fatal("root port or RID")
	}
}
