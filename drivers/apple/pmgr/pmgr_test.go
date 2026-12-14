package pmgr

import (
	"testing"

	"godeep/kernel/fdt"
)

func TestFromFDT(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("soc")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)
	b.Begin("power-management@28e080000")
	b.PropStrings("compatible", "apple,t6000-pmgr", "apple,pmgr", "syscon", "simple-mfd")
	b.PropRegs(2, 2, fdt.Range{Base: 0x2_8e08_0000, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 1)
	dom := func(name string, ph, off uint32, parents ...uint32) {
		b.Begin(name)
		b.PropStrings("compatible", "apple,t6000-pmgr-pwrstate", "apple,pmgr-pwrstate")
		b.PropU32("reg", off, 4)
		b.PropU32("phandle", ph)
		b.PropU32("#power-domain-cells", 0)
		if len(parents) > 0 {
			b.PropU32("power-domains", parents...)
		}
		b.End()
	}
	dom("power-controller@1d8", 1, 0x1d8)
	dom("power-controller@180", 2, 0x180, 1)
	dom("power-controller@1e8", 3, 0x1e8, 2)
	dom("power-controller@208", 4, 0x208, 3)
	dom("power-controller@120", 5, 0x120, 1, 2) // shares parents
	b.End()
	b.Begin("spi@39b10c000")
	b.PropU32("power-domains", 4, 5)
	b.End()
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
	got, err := FromFDT(root.Find("/soc/spi@39b10c000"))
	if err != nil {
		t.Fatal(err)
	}
	want := []uint64{0x2_8e08_01d8, 0x2_8e08_0180, 0x2_8e08_01e8, 0x2_8e08_0208, 0x2_8e08_0120}
	if len(got) != len(want) {
		t.Fatalf("domains: %+v", got)
	}
	for i := range want {
		if got[i].Addr != want[i] {
			t.Fatalf("domain %d: %+v, want %#x", i, got[i], want[i])
		}
	}
}

func TestFromFDTPMPReportWrapper(t *testing.T) {
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("soc")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)

	b.Begin("power-management@28e080000")
	b.PropStrings("compatible", "apple,t6000-pmgr", "apple,pmgr", "syscon", "simple-mfd")
	b.PropRegs(2, 2, fdt.Range{Base: 0x2_8e08_0000, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 1)
	b.Begin("power-controller@340")
	b.PropStrings("compatible", "apple,t6000-pmgr-pwrstate", "apple,pmgr-pwrstate")
	b.PropU32("reg", 0x340, 4)
	b.PropU32("phandle", 1)
	b.PropU32("#power-domain-cells", 0)
	b.End()
	b.Begin("power-controller@350")
	b.PropStrings("compatible", "apple,t6000-pmgr-pwrstate", "apple,pmgr-pwrstate")
	b.PropU32("reg", 0x350, 4)
	b.PropU32("phandle", 2)
	b.PropU32("#power-domain-cells", 0)
	b.PropU32("power-domains", 1)
	b.End()
	b.End()

	b.Begin("pmp_report@28e3c0000")
	b.PropStrings("compatible", "apple,t6000-pmp-v2-report")
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 0)
	b.Begin("report@c")
	b.PropStrings("compatible", "apple,t6000-pmp-v2-report-entry")
	b.PropU32("reg", 0xc)
	b.PropU32("phandle", 10)
	b.PropU32("#power-domain-cells", 0)
	b.PropU32("power-domains", 2)
	b.Prop("apple,always-on", nil)
	b.End()
	b.End()

	b.Begin("dcp@38bc00000")
	b.PropU32("power-domains", 10)
	b.End()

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
	dcp := root.Find("/soc/dcp@38bc00000")
	got, err := FromFDT(dcp)
	if err != nil {
		t.Fatal(err)
	}
	want := []uint64{0x2_8e08_0340, 0x2_8e08_0350}
	if len(got) != len(want) || got[0].Addr != want[0] || got[1].Addr != want[1] {
		t.Fatalf("FromFDT = %+v, want addrs %#x", got, want)
	}
	listed, err := Listed(dcp)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Addr != 0x2_8e08_0350 || !listed[0].Keep {
		t.Fatalf("Listed = %+v, want 0x28e080350 Keep=true", listed)
	}
}
