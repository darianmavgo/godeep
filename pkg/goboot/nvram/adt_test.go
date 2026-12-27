package nvram

import (
	"encoding/binary"
	"testing"

	"godeep/kernel/adt"
)

func u32le(vals ...uint32) []byte {
	out := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[4*i:], v)
	}
	return out
}

func u64le(vals ...uint64) []byte {
	out := make([]byte, 8*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint64(out[8*i:], v)
	}
	return out
}

func cs(s string) []byte { return append([]byte(s), 0) }

func TestFindInADT(t *testing.T) {
	// Model the t6000/J316s ADT layout: /arm-io/spi1/spinor/anvram.
	root := &adt.Node{
		Name: "device-tree",
		Path: "/",
		Props: []adt.Prop{
			{Name: "name", Value: cs("device-tree")},
			{Name: "#address-cells", Value: u32le(2)},
			{Name: "#size-cells", Value: u32le(2)},
		},
	}
	armIO := &adt.Node{
		Name:   "arm-io",
		Path:   "/arm-io",
		Parent: root,
		Props: []adt.Prop{
			{Name: "name", Value: cs("arm-io")},
			{Name: "#address-cells", Value: u32le(2)},
			{Name: "#size-cells", Value: u32le(2)},
			{Name: "ranges", Value: u64le(0, 0x380000000, 0x80000000)},
		},
	}
	spi1 := &adt.Node{
		Name:   "spi1",
		Path:   "/arm-io/spi1",
		Parent: armIO,
		Props: []adt.Prop{
			{Name: "name", Value: cs("spi1")},
			{Name: "#address-cells", Value: u32le(1)},
			{Name: "#size-cells", Value: u32le(0)},
			{Name: "reg", Value: u64le(0x1b104000, 0x4000)},
		},
	}
	spinor := &adt.Node{
		Name:   "spinor",
		Path:   "/arm-io/spi1/spinor",
		Parent: spi1,
		Props: []adt.Prop{
			{Name: "name", Value: cs("spinor")},
			{Name: "#address-cells", Value: u32le(1)},
			{Name: "#size-cells", Value: u32le(1)},
		},
	}
	anvram := &adt.Node{
		Name:   "anvram",
		Path:   "/arm-io/spi1/spinor/anvram",
		Parent: spinor,
		Props: []adt.Prop{
			{Name: "name", Value: cs("anvram")},
			{Name: "reg", Value: u32le(0x700000, 0x100000)},
		},
	}
	spinor.Children = []*adt.Node{anvram}
	spi1.Children = []*adt.Node{spinor}
	armIO.Children = []*adt.Node{spi1}
	root.Children = []*adt.Node{armIO}

	loc, err := FindInADT(root)
	if err != nil {
		t.Fatalf("FindInADT: %v", err)
	}
	if loc.SPINode != spi1 {
		t.Fatalf("SPINode = %v, want spi1", loc.SPINode)
	}
	if loc.SPIBase != 0x39b104000 {
		t.Fatalf("SPIBase = %#x, want 0x39b104000", loc.SPIBase)
	}
	if loc.Offset != 0x700000 || loc.Size != 0x100000 {
		t.Fatalf("NVRAM = %#x+%#x, want 0x700000+0x100000", loc.Offset, loc.Size)
	}
}
