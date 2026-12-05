package pci

import (
	"testing"

	"godeep/kernel/fdt"
)

var windows = []Window{
	{Space: SpaceIO, PCI: 0, CPU: 0x3eff0000, Size: 0x10000},
	{Space: SpaceMem32, PCI: 0x10000000, CPU: 0x10000000, Size: 0x2eff0000},
	{Space: SpaceMem64, PCI: 0x80_0000_0000, CPU: 0x80_0000_0000, Size: 0x80_0000_0000},
}

func TestConfigFromFDT(t *testing.T) {
	// as virt virt describes its PCIe host (highmem ECAM)
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("pcie@10000000")
	b.PropStrings("compatible", Compatible)
	b.PropU32("#address-cells", 3)
	b.PropU32("#size-cells", 2)
	b.PropU32("bus-range", 0, 0xff)
	b.PropRegs(2, 2, fdt.Range{Base: 0x40_1000_0000, Size: 0x1000_0000})
	b.PropU32("ranges",
		0x01000000, 0, 0, 0, 0x3eff0000, 0, 0x10000,
		0x02000000, 0, 0x10000000, 0, 0x10000000, 0, 0x2eff0000,
		0x43000000, 0x80, 0, 0x80, 0, 0x80, 0)
	b.End()
	b.End()
	dtb, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(dtb)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFromFDT(root.Find("/pcie@10000000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.ECAM != 0x40_1000_0000 || len(c.Windows) != 3 {
		t.Fatalf("%+v", c)
	}
	if w := c.Windows[1]; w.Space != SpaceMem32 || w.PCI != 0x10000000 || w.CPU != 0x10000000 || w.Size != 0x2eff0000 {
		t.Fatalf("mem32 %+v", w)
	}
	if w := c.Windows[2]; w.Space != SpaceMem64 || !w.Prefetch || w.CPU != 0x80_0000_0000 {
		t.Fatalf("mem64 %+v", w)
	}
}

// TestPlaceOrderMatchesLinux places the Mac's bus 1 (BCM4387 Wi-Fi and
// Bluetooth) the way Linux does on the same machine (lspci under Omarchy:
// Wi-Fi BAR2 5c0000000, Bluetooth BAR2 5c1000000, Wi-Fi BAR0 5c1400000,
// Bluetooth BAR0 5c1410000).
func TestPlaceOrderMatchesLinux(t *testing.T) {
	wlan, bt := &Function{Name: "wlan0"}, &Function{Name: "bt0"}
	reqs := []barReq{ // scan order
		{f: wlan, i: 0, size: 0x10000}, {f: wlan, i: 2, size: 0x1000000},
		{f: bt, i: 0, size: 0x8000}, {f: bt, i: 2, size: 0x400000},
	}
	placeOrder(reqs)
	a := &allocator{w: Window{Space: SpaceMem32, CPU: 0x5c0000000, PCI: 0xc0000000, Size: 0x40000000}, next: 0xc0000000}
	want := []struct {
		f   *Function
		i   int
		cpu uint64
	}{{wlan, 2, 0x5c0000000}, {bt, 2, 0x5c1000000}, {wlan, 0, 0x5c1400000}, {bt, 0, 0x5c1410000}}
	for k, r := range reqs {
		addr, ok := a.alloc(r.size)
		if !ok {
			t.Fatalf("%s BAR%d didn't fit", r.f.Name, r.i)
		}
		if r.f != want[k].f || r.i != want[k].i || a.w.CPU+addr-a.w.PCI != want[k].cpu {
			t.Errorf("#%d: %s BAR%d at %#x, want %s BAR%d at %#x", k, r.f.Name, r.i, a.w.CPU+addr-a.w.PCI, want[k].f.Name, want[k].i, want[k].cpu)
		}
	}
}
