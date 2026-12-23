package fdt

import (
	"encoding/binary"
	"testing"
)

func memoryTree(t testing.TB) []byte {
	var b Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("memory@10000000000")
	b.PropStrings("device_type", "memory")
	b.PropRegs(2, 2, Range{Base: 0x100_0203_0000, Size: 0x3_d7e0_8000}, Range{Base: 0x103_fff7_0000, Size: 0x4000})
	b.End()
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("flash@100051e4000")
	b.PropRegs(2, 2, Range{Base: 0x100_051e_4000, Size: 0x7_0000})
	b.End()
	b.Begin("no-reg-yet")
	b.End()
	b.Begin("globals")
	b.PropRegs(2, 2, Range{Base: 0x103_d9e6_8000, Size: 0x1_4000})
	b.End()
	b.End()
	b.Begin("soc")
	b.Begin("reserved-memory") // only the one at the root counts
	b.Begin("x")
	b.PropRegs(2, 1, Range{Base: 0x1000, Size: 0x1000})
	b.End()
	b.End()
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return reserve(blob, EarlyRange{Base: 0x102_8000_0000, Size: 0x10_0000})
}

// reserve puts r in blob's memory reservation block, which moves to the end.
func reserve(blob []byte, r EarlyRange) []byte {
	be := binary.BigEndian
	out := append([]byte{}, blob...)
	for len(out)%8 != 0 {
		out = append(out, 0)
	}
	be.PutUint32(out[16:], uint32(len(out)))
	out = be.AppendUint64(out, r.Base)
	out = be.AppendUint64(out, r.Size)
	out = append(out, make([]byte, 16)...)
	be.PutUint32(out[4:], uint32(len(out)))
	return out
}

func TestScanMemory(t *testing.T) {
	blob := memoryTree(t)
	var m EarlyMemory
	if !ScanMemory(blob, &m) {
		t.Fatal("not complete")
	}
	usable := []EarlyRange{{0x100_0203_0000, 0x3_d7e0_8000}, {0x103_fff7_0000, 0x4000}}
	reserved := []EarlyRange{{0x102_8000_0000, 0x10_0000}, {0x100_051e_4000, 0x7_0000}, {0x103_d9e6_8000, 0x1_4000}}
	if m.NUsable != len(usable) || m.NReserved != len(reserved) {
		t.Fatalf("%d usable, %d reserved: %#x", m.NUsable, m.NReserved, m.Reserved[:m.NReserved])
	}
	for i, r := range usable {
		if m.Usable[i] != r {
			t.Errorf("usable %d = %#x", i, m.Usable[i])
		}
	}
	for i, r := range reserved {
		if m.Reserved[i] != r {
			t.Errorf("reserved %d = %#x", i, m.Reserved[i])
		}
	}
	if n := testing.AllocsPerRun(100, func() { ScanMemory(blob, &m) }); n != 0 {
		t.Fatalf("allocates (%v per run)", n)
	}
}

// More than it can hold must never look complete.
func TestScanMemoryTooMany(t *testing.T) {
	var b Builder
	b.Begin("")
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	for i := range 97 {
		b.Begin("r")
		b.PropRegs(2, 2, Range{Base: uint64(i+1) << 20, Size: 0x1000})
		b.End()
	}
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var m EarlyMemory
	if ScanMemory(blob, &m) {
		t.Fatal("97 reservations look complete")
	}
}

func TestScanMemoryGarbage(t *testing.T) {
	blob := memoryTree(t)
	var m EarlyMemory
	for i := range blob {
		if ScanMemory(blob[:i], &m) {
			t.Fatalf("the first %d bytes look complete", i)
		}
		c := append([]byte{}, blob...)
		c[i] ^= 0xff
		ScanMemory(c, &m)
	}
}

func FuzzScanMemory(f *testing.F) {
	f.Add(memoryTree(f))
	f.Fuzz(func(t *testing.T, b []byte) {
		var m EarlyMemory
		ScanMemory(b, &m)
	})
}
