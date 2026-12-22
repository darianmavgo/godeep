package fdt

import (
	"os"
	"testing"
)

// m1n1Like builds a tree shaped like m1n1's: the framebuffer under /chosen
// with 2/2 cells, plus a PL011 at the root.
func m1n1Like(t testing.TB) []byte {
	var b Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.PropStrings("model", "Apple MacBook Pro (16-inch, M1 Pro, 2021)")
	b.Begin("chosen")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Prop("ranges", nil)
	b.PropStrings("stdout-path", "/pl011@60000000")
	b.PropStrings("bootargs", "quiet godeep.testfault=3")
	b.Begin("framebuffer@103e0000000")
	b.PropStrings("compatible", "apple,simple-framebuffer", "simple-framebuffer")
	b.PropRegs(2, 2, Range{Base: 0x103_e000_0000, Size: 3456 * 2234 * 4})
	b.PropU32("width", 3456)
	b.PropU32("height", 2234)
	b.PropU32("stride", 3456*4)
	b.PropStrings("format", "x2r10g10b10")
	b.End()
	b.End()
	b.Begin("memory@10000000000")
	b.PropStrings("device_type", "memory")
	b.PropRegs(2, 2, Range{Base: 0x100_0000_0000, Size: 0x3_e000_0000})
	b.End()
	b.Begin("pl011@60000000")
	b.PropStrings("compatible", "arm,pl011", "arm,primecell")
	b.PropRegs(2, 2, Range{Base: 0x6000_0000, Size: 0x1000})
	b.End()
	b.Begin("serial@39b200000")
	b.PropStrings("compatible", "apple,s5l-uart")
	b.PropRegs(2, 2, Range{Base: 0x3_9b20_0000, Size: 0x4000})
	b.End()
	b.Begin("cpus")
	for _, rel := range []uint64{0, 0x100_04e3_c2a8, 0x100_04e3_c268, 0x100_04e3_c2e8} {
		b.Begin("cpu")
		b.PropStrings("enable-method", "spin-table")
		b.PropU32("cpu-release-addr", uint32(rel>>32), uint32(rel)) // 0 on the boot core
		b.End()
	}
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func TestBuilderRoundTrip(t *testing.T) {
	root, err := Parse(m1n1Like(t))
	if err != nil {
		t.Fatal(err)
	}
	if m := root.Strings("model"); len(m) != 1 || m[0] != "Apple MacBook Pro (16-inch, M1 Pro, 2021)" {
		t.Fatalf("model = %q", m)
	}
	fb := root.Find("/chosen/framebuffer@103e0000000")
	if fb == nil {
		t.Fatal("framebuffer node missing")
	}
	if r := fb.Reg(); len(r) != 1 || r[0].Base != 0x103_e000_0000 || r[0].Size != 3456*2234*4 {
		t.Fatalf("reg = %+v", r)
	}
	if c := fb.Strings("compatible"); len(c) != 2 || c[1] != "simple-framebuffer" {
		t.Fatalf("compatible = %q", c)
	}
}

func TestBuilderErrors(t *testing.T) {
	var b Builder
	b.Begin("")
	if _, err := b.Bytes(); err == nil {
		t.Error("unclosed node accepted")
	}
	var c Builder
	c.End()
	if _, err := c.Bytes(); err == nil {
		t.Error("End without Begin accepted")
	}
}

func TestScanEarlyM1n1(t *testing.T) {
	e := ScanEarly(m1n1Like(t))
	if !e.HasFB {
		t.Fatal("no framebuffer found")
	}
	f := e.FB
	if f.Base != 0x103_e000_0000 || f.Size != 3456*2234*4 || f.Width != 3456 || f.Height != 2234 ||
		f.Stride != 3456*4 || string(f.Format) != "x2r10g10b10" {
		t.Fatalf("fb = %+v %q", e.FB, e.FB.Format)
	}
	if e.UART != 0x6000_0000 {
		t.Fatalf("uart = %#x", e.UART)
	}
	if e.AppleUART != 0x3_9b20_0000 {
		t.Fatalf("apple uart = %#x", e.AppleUART)
	}
	if string(e.Bootargs) != "quiet godeep.testfault=3" {
		t.Fatalf("bootargs = %q", e.Bootargs)
	}
	if e.SpinLo != 0x100_04e3_c268 || e.SpinHi != 0x100_04e3_c2e8 {
		t.Fatalf("spin = %#x..%#x", e.SpinLo, e.SpinHi)
	}
}

func TestScanEarlyGPURegions(t *testing.T) {
	// This Mac's reserved-memory nodes (testdata/linuxref/.../devicetree.dts).
	want := []EarlyRange{
		{0x103_fff7_0000, 0x4000},   // uat-handoff
		{0x103_fff7_8000, 0x4_0000}, // uat-pagetables
		{0x103_fffb_8000, 0x4000},   // uat-ttbs
		{0x103_d9e8_0000, 0x8000},   // hw-cal-a
		{0x103_d9e7_c000, 0x4000},   // hw-cal-b
		{0x103_d9e6_8000, 0x1_4000}, // globals
		{0x100_00b2_8000, 0xd_0000}, // the video encoder's firmware
		{0x100_01a7_4000, 0x12_8000},
	}
	var b Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	names := []string{"uat-handoff@10", "uat-pagetables@20", "uat-ttbs@30", "hw-cal-a", "hw-cal-b", "globals", "ave-firmware@10000b28000", "ave-firmware@10001a74000"}
	for i, r := range want {
		b.Begin(names[i])
		b.PropRegs(2, 2, Range{Base: r.Base, Size: r.Size})
		b.PropStrings("status", "okay")
		b.End()
	}
	b.Begin("globals-extra")
	b.PropRegs(2, 2, Range{Base: 0x103_0000_0000, Size: 0x1000})
	b.End()
	b.Begin("uat-handoff-old@1")
	b.PropRegs(2, 2, Range{Base: 0x103_1000_0000, Size: 0x1000})
	b.End()
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	e := ScanEarly(blob)
	if e.NWB != len(want) {
		t.Fatalf("NWB = %d, want %d", e.NWB, len(want))
	}
	for i, r := range want {
		if e.WB[i] != r {
			t.Errorf("WB[%d] = %#x+%#x, want %#x+%#x", i, e.WB[i].Base, e.WB[i].Size, r.Base, r.Size)
		}
	}
	if n := testing.AllocsPerRun(100, func() { ScanEarly(blob) }); n != 0 {
		t.Fatalf("ScanEarly allocates (%v per run)", n)
	}
}

func TestScanEarlyVirtDTB(t *testing.T) {
	blob, err := os.ReadFile("testdata/virt.dtb")
	if err != nil {
		t.Fatal(err)
	}
	e := ScanEarly(blob)
	if e.HasFB {
		t.Error("virt.dtb has no framebuffer, found one")
	}
	if e.UART != 0x0900_0000 {
		t.Errorf("uart = %#x, want 0x9000000", e.UART)
	}
	if e.GICD != 0x0800_0000 || e.GICR != 0x080a_0000 {
		t.Errorf("gic = %#x, %#x, want 0x8000000, 0x80a0000", e.GICD, e.GICR)
	}
	if e.RTC != 0x0901_0000 {
		t.Errorf("rtc = %#x, want 0x9010000", e.RTC)
	}
	if string(e.PSCI) != "hvc" && string(e.PSCI) != "smc" {
		t.Errorf("psci method = %q", e.PSCI)
	}
}

func TestScanEarlyNoAllocs(t *testing.T) {
	blob := m1n1Like(t)
	if n := testing.AllocsPerRun(100, func() { ScanEarly(blob) }); n != 0 {
		t.Fatalf("ScanEarly allocates (%v per run); it must not, it runs before the heap exists", n)
	}
}

// Every truncation and every single-byte corruption must give a result
// without panicking.
func TestScanEarlyGarbage(t *testing.T) {
	blob := m1n1Like(t)
	for i := 0; i < len(blob); i++ {
		ScanEarly(blob[:i])
		c := append([]byte{}, blob...)
		c[i] ^= 0xff
		ScanEarly(c)
	}
}

func FuzzScanEarly(f *testing.F) {
	f.Add(m1n1Like(f))
	f.Fuzz(func(t *testing.T, b []byte) { ScanEarly(b) })
}
