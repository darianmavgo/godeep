package pmgr

import (
	"encoding/binary"
	"testing"

	"godeep/kernel/adt"
)

func u32s(v ...uint32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], x)
	}
	return b
}

func cstr(s string) []byte { return append([]byte(s), 0) }

// record is one 48-byte "devices" entry with u16 IDs.
func record(flags uint8, id uint16, parents [2]uint16, psreg, addrOff uint8, name string) []byte {
	r := make([]byte, recordSize)
	r[0] = flags
	r[3] = byte(id) // id1 equal across records => u16 IDs in use
	r[3] = 0
	binary.LittleEndian.PutUint16(r[4:], parents[0])
	binary.LittleEndian.PutUint16(r[6:], parents[1])
	r[10], r[11] = addrOff, psreg
	binary.LittleEndian.PutUint16(r[26:], id)
	copy(r[32:], name)
	return r
}

func tree(t *testing.T, devs ...[]byte) *adt.Node {
	root := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("device-tree")}, {Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)}}}
	armio := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("arm-io")}, {Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)},
		{Name: "ranges", Value: u32s(0, 0, 0, 2, 0, 0x10)}}}
	var all []byte
	for _, d := range devs {
		all = append(all, d...)
	}
	pmgr := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("pmgr")},
		{Name: "reg", Value: u32s(0x3b700000, 0, 0x14000, 0, 0x3b000000, 0, 0x10000, 0)},
		// ps-reg 0: window 0 + 0x100; ps-reg 1: window 1 + 0x8000
		{Name: "ps-regs", Value: u32s(0, 0x100, 0, 1, 0x8000, 0)},
		{Name: "devices", Value: all},
		{Name: "cpu-apsc", Value: u32s(1)},
	}}
	armio.Children = []*adt.Node{pmgr}
	root.Children = []*adt.Node{armio}
	p, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTable(t *testing.T) {
	r := tree(t,
		record(0, 1, [2]uint16{}, 0, 0, "SOC_DPE"),
		record(0, 2, [2]uint16{1, 0}, 0, 3, "SIO_BUSIF"),
		record(0, 3, [2]uint16{2, 0}, 1, 5, "DISP0_CPU0"),
		record(flagVirtual, 4, [2]uint16{3, 0}, 0, 0, "DISP0_SYS"),
	)
	p, err := FromADT(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Devices) != 4 || p.u8id {
		t.Fatalf("%d devices, u8id %v", len(p.Devices), p.u8id)
	}
	d, ok := p.ByName("DISP0_CPU0")
	if !ok || p.ID(d) != 3 {
		t.Fatal("ByName")
	}
	a, err := p.Addr(0, d)
	if err != nil || a != 0x23b000000+0x8000+5<<3 {
		t.Fatalf("%#x %v", a, err)
	}
	d2, _ := p.ByID(2)
	if a, _ := p.Addr(0, d2); a != 0x23b700000+0x100+3<<3 {
		t.Fatalf("%#x", a)
	}
	if p.Feature("cpu-apsc") != 1 || p.Feature("nope") != 0 {
		t.Fatal("Feature")
	}
	if _, err := p.Addr(1, d); err == nil {
		t.Fatal("die 1 on a one-die chip accepted")
	}
}

func TestLoops(t *testing.T) {
	if _, err := FromADT(tree(t,
		record(0, 1, [2]uint16{2, 0}, 0, 0, "A"),
		record(0, 2, [2]uint16{1, 0}, 0, 1, "B"),
	)); err == nil {
		t.Fatal("parent loop accepted")
	}
	if _, err := FromADT(tree(t,
		record(0, 1, [2]uint16{}, 0, 0, "A"),
		record(0, 1, [2]uint16{}, 0, 1, "B"),
	)); err == nil {
		t.Fatal("repeated ID accepted")
	}
	// A parent the table doesn't list is ignored (Apple's tables do this).
	if _, err := FromADT(tree(t,
		record(0, 1, [2]uint16{81, 0}, 0, 0, "C0-USBCTL-V"),
		record(0, 2, [2]uint16{}, 0, 1, "B"),
	)); err != nil {
		t.Fatal(err)
	}
}
