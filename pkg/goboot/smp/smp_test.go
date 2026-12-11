package smp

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

func u64s(v ...uint64) []byte {
	b := make([]byte, 8*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint64(b[8*i:], x)
	}
	return b
}

func cstr(s string) []byte { return append([]byte(s), 0) }

// tree: t6000's shape: 2 E cores (cluster 0) and 8 P cores (clusters 1, 2),
// PMGR at arm-io + 0x3b700000 (0x23b700000).
func tree(t *testing.T, running int) *adt.Node {
	root := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("device-tree")}, {Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)}}}
	armio := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("arm-io")}, {Name: "#address-cells", Value: u32s(2)}, {Name: "#size-cells", Value: u32s(2)},
		{Name: "ranges", Value: u32s(0, 0, 0, 2, 0, 0x10)}}}
	pmgr := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("pmgr")}, {Name: "reg", Value: u32s(0x3b700000, 0, 0x14000, 0)}}}
	armio.Children = []*adt.Node{pmgr}
	cpus := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cstr("cpus")}}}
	id := 0
	for cl, n := range []int{2, 4, 4} {
		for core := 0; core < n; core++ {
			state := "waiting"
			if id == running {
				state = "running"
			}
			cpus.Children = append(cpus.Children, &adt.Node{Props: []adt.Prop{
				{Name: "name", Value: cstr("cpu")},
				{Name: "cpu-id", Value: u32s(uint32(id))},
				{Name: "reg", Value: u32s(uint32(cl<<8 | core))},
				{Name: "state", Value: cstr(state)},
				{Name: "cpu-impl-reg", Value: u64s(0x210050000+uint64(cl)<<24+uint64(core)<<20, 0x1000)},
			}})
			id++
		}
	}
	root.Children = []*adt.Node{armio, cpus}
	p, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFromADT(t *testing.T) {
	tb, err := FromADT(tree(t, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.CPUs) != 10 || tb.Boot != 0 || tb.StartBase != 0x23b700000+0x54000 {
		t.Fatalf("%d cpus, boot %d, start %#x", len(tb.CPUs), tb.Boot, tb.StartBase)
	}
	c := tb.CPUs[7] // cluster 2, core 1
	if c.Cluster != 2 || c.Core != 1 || c.StartBit() != 1<<9 || c.ImplReg != 0x210050000+2<<24+1<<20 {
		t.Fatalf("%+v bit %#x", c, c.StartBit())
	}
}

func TestADTErrors(t *testing.T) {
	if _, err := FromADT(tree(t, -1)); err == nil {
		t.Error("no running CPU accepted")
	}
}
