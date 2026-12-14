package kboot

import (
	"bytes"
	"encoding/binary"
	"testing"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
)

func leU32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

// adtAddr encodes one ADT "reg" entry: two address cells and two size
// cells, little-endian, low word first (adtx.cells).
func adtAddr(addr, size uint64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b[0:], uint32(addr))
	binary.LittleEndian.PutUint32(b[4:], uint32(addr>>32))
	binary.LittleEndian.PutUint32(b[8:], uint32(size))
	binary.LittleEndian.PutUint32(b[12:], uint32(size>>32))
	return b
}

func localRec(off, size uint32, mask, val uint64) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:], off)
	binary.LittleEndian.PutUint32(b[4:], size)
	binary.LittleEndian.PutUint64(b[8:], mask)
	binary.LittleEndian.PutUint64(b[16:], val)
	return b
}

func TestAPCIEFromADT(t *testing.T) {
	cs := func(s string) []byte { return append([]byte(s), 0) }
	pll := localRec(0x10, 4, 0xff, 0x1)
	aus := localRec(0x20, 8, 0xffff, 0xabc)
	cfg := localRec(0x30, 4, 0xf, 0x2)
	// Six shared regs, then we only need indices 2..5. Pad 0 and 1.
	reg := append(adtAddr(0, 0), adtAddr(0, 0)...)
	reg = append(reg, adtAddr(0x5_8008_0000, 0x90000)...)
	reg = append(reg, adtAddr(0x5_800c_0000, 0x20000)...)
	reg = append(reg, adtAddr(0x5_8c00_0000, 0x4000)...)
	reg = append(reg, adtAddr(0x2_3d2b_c000, 0x1000)...)
	root := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cs("device-tree")}}, Children: []*adt.Node{
		{Props: []adt.Prop{
			{Name: "name", Value: cs("arm-io")},
			{Name: "#address-cells", Value: leU32(2)},
			{Name: "#size-cells", Value: leU32(2)},
		}, Children: []*adt.Node{
			{Props: []adt.Prop{
				{Name: "name", Value: cs("apcie")},
				{Name: "compatible", Value: cs("apcie,t6000")},
				{Name: "reg", Value: reg},
				{Name: "apcie-phy-ip-pll-tunables", Value: pll},
				{Name: "apcie-phy-ip-auspma-tunables", Value: aus},
			}, Children: []*adt.Node{
				{Props: []adt.Prop{
					{Name: "name", Value: cs("pci-bridge0")},
					{Name: "apcie-config-tunables", Value: cfg},
					{Name: "maximum-link-speed", Value: leU32(1)},
				}, Children: []*adt.Node{
					{Props: []adt.Prop{
						{Name: "name", Value: cs("wlan")},
						{Name: "target-link-speed", Value: leU32(2)},
					}},
				}},
				{Props: []adt.Prop{
					{Name: "name", Value: cs("pci-bridge1")},
					{Name: "maximum-link-speed", Value: leU32(3)},
				}},
			}},
		}},
	}}
	tree, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	var f Facts
	f.FromADT(tree)
	if f.APCIE == nil {
		t.Fatal("no APCIE facts")
	}
	a := f.APCIE
	if a.PHY != 0x5_8008_0000 || a.PHYIP != 0x5_800c_0000 || a.AXI != 0x5_8c00_0000 || a.Fuse != 0x2_3d2b_c000 {
		t.Fatalf("bases phy %#x phy-ip %#x axi %#x fuse %#x", a.PHY, a.PHYIP, a.AXI, a.Fuse)
	}
	if !bytes.Equal(a.PLL, pll) || !bytes.Equal(a.AUSPMA, aus) {
		t.Fatal("phy-ip blobs not copied raw")
	}
	if len(a.Ports) != 2 || a.Ports[0].Index != 0 || !bytes.Equal(a.Ports[0].Config, cfg) {
		t.Fatalf("port 0: %+v", a.Ports[0])
	}
	if !a.Ports[0].HasSpeed || a.Ports[0].MaxSpeed != 2 {
		t.Fatalf("port 0 speed %d (has %v), want 2 from the child override", a.Ports[0].MaxSpeed, a.Ports[0].HasSpeed)
	}
	if !a.Ports[1].HasSpeed || a.Ports[1].MaxSpeed != 3 {
		t.Fatalf("port 1 speed %d, want 3", a.Ports[1].MaxSpeed)
	}

	// A node that is not t6000 must not arm the kernel bring-up.
	var other Facts
	plain := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cs("device-tree")}}, Children: []*adt.Node{
		{Props: []adt.Prop{{Name: "name", Value: cs("arm-io")}}, Children: []*adt.Node{
			{Props: []adt.Prop{
				{Name: "name", Value: cs("apcie")},
				{Name: "compatible", Value: cs("apcie,t6020")},
			}},
		}},
	}}
	pt, err := adt.Parse(plain.Encode())
	if err != nil {
		t.Fatal(err)
	}
	other.FromADT(pt)
	if other.APCIE != nil {
		t.Fatal("t6020 controller was copied; its sequence is not the t6000 one")
	}
}

func TestSetAPCIE(t *testing.T) {
	pll := localRec(1, 4, 1, 1)
	f := &Facts{APCIE: &APCIEFacts{
		PHY: 0x5_8008_0000, PHYIP: 0x5_800c_0000, AXI: 0x5_8c00_0000, Fuse: 0x2_3d2b_c000,
		PLL: pll,
		Ports: []APCIEPortFacts{{
			Index: 0, Config: localRec(2, 4, 2, 2), HasSpeed: true, MaxSpeed: 2,
		}},
	}}
	pci0 := &fdt.Node{Name: "pci@0,0", Props: map[string][]byte{"reg": u32be(0)}}
	pci2 := &fdt.Node{Name: "pci@2,0", Props: map[string][]byte{
		"reg": u32be(2 << 11), "status": str("disabled"),
	}}
	pcie := &fdt.Node{
		Name: "pcie@590000000",
		Props: map[string][]byte{
			"compatible": str("apple,t6000-pcie"),
		},
		Children: []*fdt.Node{pci0, pci2},
	}
	root := &fdt.Node{Name: "", Path: "/", Children: []*fdt.Node{pcie}}
	pcie.Parent = root
	var notes []string
	setAPCIE(root, f, func(s string, a ...any) {
		notes = append(notes, s)
	})
	if got := binary.BigEndian.Uint64(pcie.Props["apple,apcie-phy"]); got != 0x5_8008_0000 {
		t.Fatalf("phy %#x", got)
	}
	if !bytes.Equal(pcie.Props["apple,tunable-phy-ip-pll"], pll) {
		t.Fatal("pll blob")
	}
	if _, ok := pcie.Props["apple,tunable-axi2af"]; ok {
		t.Fatal("absent optional blob was written")
	}
	if !bytes.Equal(pci0.Props["apple,tunable-config"], f.APCIE.Ports[0].Config) {
		t.Fatal("port 0 config blob")
	}
	if binary.BigEndian.Uint32(pci0.Props["apple,max-link-speed"]) != 2 {
		t.Fatal("port 0 speed")
	}
	if len(pci2.Props) != 2 {
		t.Fatalf("disabled port gained properties: %v", pci2.Props)
	}
	if len(notes) != 1 {
		t.Fatalf("notes %v", notes)
	}
}
