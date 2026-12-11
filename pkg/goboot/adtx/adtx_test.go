package adtx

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

func name(s string) adt.Prop { return adt.Prop{Name: "name", Value: append([]byte(s), 0)} }

// tree mirrors this Mac's shape: / (2 cells) -> arm-io (ranges into
// 0x2_0000_0000) -> wdt (reg relative to arm-io).
func tree(t *testing.T) *adt.Node {
	root := &adt.Node{Props: []adt.Prop{name("device-tree"), {Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)}}}
	armio := &adt.Node{Props: []adt.Prop{name("arm-io"),
		{Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)},
		// child 0x0..0x10_0000_0000 -> parent 0x2_0000_0000
		{Name: "ranges", Value: u32s(0, 0, 0, 2, 0, 0x10)},
		{Name: "compatible", Value: []byte("arm-io,t6000\x00")},
	}}
	wdt := &adt.Node{Props: []adt.Prop{name("wdt"),
		{Name: "reg", Value: u32s(0x2e4000, 0, 0x4000, 0, 0x34000, 0, 0x4000, 0, 0x14, 0, 4, 0)},
		{Name: "wdt-version", Value: u32s(2)},
	}}
	armio.Children = []*adt.Node{wdt}
	root.Children = []*adt.Node{armio}
	p, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReg(t *testing.T) {
	r := tree(t)
	w := r.Find("/arm-io/wdt")
	if w == nil {
		t.Fatal("no wdt")
	}
	a, s, err := Reg(w, "reg", 0)
	if err != nil || a != 0x2002e4000 || s != 0x4000 {
		t.Fatalf("%#x %#x %v", a, s, err)
	}
	a, s, err = Reg(w, "reg", 2)
	if err != nil || a != 0x200000014 || s != 4 {
		t.Fatalf("%#x %#x %v", a, s, err)
	}
	if _, _, err := Reg(w, "reg", 3); err == nil {
		t.Fatal("index past the end accepted")
	}
	if v, ok := U32(w, "wdt-version"); !ok || v != 2 {
		t.Fatal(v)
	}
	if !Compatible(r.Find("/arm-io"), "arm-io,t6000") || Str(w, "name") != "wdt" {
		t.Fatal("compatible/str")
	}
}
