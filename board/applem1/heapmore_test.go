package applem1

import (
	"math/rand/v2"
	"strings"
	"testing"

	"godeep/kernel/fdt"
)

func TestMemoryProblem(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("memory@10000000000")
	b.PropRegs(2, 2, fdt.Range{Base: 0x100_0000_0000, Size: 0x3_e000_0000})
	b.End()
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("isp-heap@0")
	b.PropRegs(2, 2, fdt.Range{Base: 0x103_d9e6_0000, Size: 0x25_c000})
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
	for _, c := range []struct {
		lo, hi uint64
		want   string
	}{
		{0x102_c000_0000, 0x103_c000_0000, ""},
		{0x102_c000_0000, 0x103_d9e6_0000, ""}, // up to the reserved range
		{0x102_c000_0000, 0x103_d9e6_0001, "isp-heap"},
		{0x103_d9f0_0000, 0x103_d9f1_0000, "isp-heap"},
		{0x103_dc00_0000, 0x103_f000_0000, "outside"},
		{0x0ff_0000_0000, 0x101_0000_0000, "outside"},
	} {
		got := memoryProblem(root, c.lo, c.hi)
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%#x-%#x: %q, want %q", c.lo, c.hi, got, c.want)
		}
	}
}

// The memory nodes and the larger reserved ranges of this Mac's tree
// (testdata/linuxref/20261202-215842-boot/devicetree.dts), with what GoBoot
// reserves in its own region.
func TestHeapRanges(t *testing.T) {
	var m fdt.EarlyMemory
	m.NUsable = copy(m.Usable[:], []fdt.EarlyRange{{Base: 0x100_0203_0000, Size: 0x3_d7e0_8000}, {Base: 0x103_fff7_0000, Size: 0x4000}})
	m.NReserved = copy(m.Reserved[:], []fdt.EarlyRange{
		{Base: 0x100_00c4_c000, Size: 0x98_0000}, {Base: 0x100_051e_4000, Size: 0x7_0000},
		{Base: 0x103_d9e6_4000, Size: 0x4000}, {Base: 0x102_8000_0000, Size: 0x10_0000}})
	taken := []fdt.EarlyRange{{Base: 0x101_0000_0000, Size: 0x1_3000_0000}, {Base: 0x102_8000_0000, Size: 0x3400_0000}, {}}
	got, n := heapRanges(&m, taken, 0x101_0000_0000)
	want := []fdt.EarlyRange{
		{Base: 0x102_3000_0000, Size: 0x5000_0000},   // up to GoBoot
		{Base: 0x102_b400_0000, Size: 0x1_2400_0000}, // up to the firmware
		{Base: 0x100_0600_0000, Size: 0xfa00_0000},   // below godeep, last
	}
	if n != len(want) {
		t.Fatalf("%d ranges: %#x", n, got[:n])
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("range %d = %#x, want %#x", i, got[i], want[i])
		}
	}
	if a := testing.AllocsPerRun(100, func() { heapRanges(&m, taken, 0x101_0000_0000) }); a != 0 {
		t.Fatalf("allocates (%v per run)", a)
	}
}

// Whatever is reserved, no range may touch it, leave usable RAM or overlap
// another.
func TestHeapRangesRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		var m fdt.EarlyMemory
		m.NUsable = 1
		m.Usable[0] = fdt.EarlyRange{Base: r.Uint64N(1 << 30), Size: r.Uint64N(8 << 30)}
		m.NReserved = r.IntN(20)
		for i := range m.NReserved {
			m.Reserved[i] = fdt.EarlyRange{Base: r.Uint64N(9 << 30), Size: r.Uint64N(1 << (10 + r.IntN(20)))}
		}
		taken := []fdt.EarlyRange{{Base: 4 << 30, Size: 1 << 30}}
		out, n := heapRanges(&m, taken, 4<<30)
		bad := append(append([]fdt.EarlyRange{}, taken...), m.Reserved[:m.NReserved]...)
		for i, h := range out[:n] {
			if h.Base < m.Usable[0].Base || h.Base+h.Size > m.Usable[0].Base+m.Usable[0].Size {
				t.Fatalf("%#x is not usable: %#x", h, m.Usable[0])
			}
			for _, b := range append(bad, out[:i]...) {
				if b.Size != 0 && h.Base < b.Base+b.Size && b.Base < h.Base+h.Size {
					t.Fatalf("%#x overlaps %#x", h, b)
				}
			}
		}
	}
}
