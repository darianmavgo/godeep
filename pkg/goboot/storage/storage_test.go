package storage

import (
	"encoding/binary"
	"testing"

	"godeep/kernel/adt"
	"godeep/pkg/goboot/pmgr"
)

func u32s(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], x)
	}
	return b
}

func cstr(s string) []byte { return append([]byte(s), 0) }

func record(id uint16, parent uint16, off uint8, name string) []byte {
	r := make([]byte, 48)
	binary.LittleEndian.PutUint16(r[4:], parent)
	r[10] = off
	binary.LittleEndian.PutUint16(r[26:], id)
	copy(r[32:], name)
	return r
}

func node(name string, props ...adt.Prop) *adt.Node {
	return &adt.Node{Props: append([]adt.Prop{{Name: "name", Value: cstr(name)}}, props...)}
}

func TestANSConfig(t *testing.T) {
	cells := []adt.Prop{{Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)}}
	root := node("device-tree", cells...)
	armio := node("arm-io", append(cells, adt.Prop{Name: "ranges", Value: u32s(0, 0, 0, 2, 0, 0x10)})...)
	var devs []byte
	devs = append(devs, record(1, 0, 1, "ANS_SYS")...)
	devs = append(devs, record(2, 1, 2, "ANS2")...)
	armio.Children = []*adt.Node{
		node("pmgr", adt.Prop{Name: "reg", Value: u32s(0x3b700000, 0, 0x14000, 0)},
			adt.Prop{Name: "ps-regs", Value: u32s(0, 0x100, 0)}, adt.Prop{Name: "devices", Value: devs}),
		node("ans", adt.Prop{Name: "reg", Value: u32s(0x7400000, 0, 0x4000, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x7bcc0000, 0, 0x40000, 0)},
			adt.Prop{Name: "clock-gates", Value: u32s(2)}),
		node("sart-ans", adt.Prop{Name: "reg", Value: u32s(0x7bc50000, 0, 0x10000, 0)}),
	}
	root.Children = []*adt.Node{armio}
	tree, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	pm, err := pmgr.FromADT(tree)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ANSConfig(tree, pm)
	if err != nil {
		t.Fatal(err)
	}
	if c.ANS != 0x207400000 || c.Mailbox != 0x207408000 || c.NVMe != 0x27bcc0000 || c.SART != 0x27bc50000 {
		t.Fatalf("%+v", c)
	}
	if len(c.Power) != 2 || c.Power[0].Name != "ANS_SYS" || c.Power[1].Addr != 0x23b700000+0x100+2<<3 {
		t.Fatalf("power %+v", c.Power)
	}
	if c.Reset == nil || c.Reset.Name != "ANS2" {
		t.Fatalf("reset %+v", c.Reset)
	}
}
