package applem1

import (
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
