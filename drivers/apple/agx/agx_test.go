package agx

import (
	"fmt"
	"math"
	"strings"

	"testing"

	"godeep/kernel/fdt"
)

func TestDecodeFault(t *testing.T) {
	if _, ok := DecodeFault(0); ok {
		t.Fatal("no fault decoded as one")
	}
	addr := uint64(0xffffffa000004000) & (1<<IAS - 1)
	info := addr>>6<<30 | 3<<17 | 0xa2<<9 | 1<<4 | 1<<1 | 1
	f, ok := DecodeFault(info)
	if !ok || f.Addr != addr || f.VMSlot != 3 || f.Unit != "dCDM_KS0" || !f.Read || f.Reason != "access flag" {
		t.Fatalf("%+v", f)
	}
	if f, _ := DecodeFault(0x1e<<9 | 1); f.Unit != "ZLS1" {
		t.Fatalf("unit %s", f.Unit)
	}
}

// gpuTree is the M1 Pro's GPU as Asahi's t600x-die0.dtsi describes it,
// with the regions m1n1 fills in.
func gpuTree(t *testing.T, regions bool) *fdt.Node {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	b.Begin("reserved-memory")
	b.PropU32("#address-cells", 2)
	b.PropU32("#size-cells", 2)
	for i, r := range []struct {
		name string
		base uint64
		size uint64
	}{{"uat-handoff@10", 0x10_0300_0000, 0x4000}, {"uat-pagetables@20", 0x10_0300_4000, 0x10000}, {"uat-ttbs@30", 0x10_0301_4000, 0x4000}} {
		b.Begin(r.name)
		b.PropU32("phandle", uint32(10+i))
		if regions {
			b.PropRegs(2, 2, fdt.Range{Base: r.base, Size: r.size})
			b.PropStrings("status", "okay")
		} else {
			b.PropStrings("status", "disabled")
		}
		b.End()
	}
	b.End()
	b.Begin("power-management@28e080000")
	b.PropRegs(2, 2, fdt.Range{Base: 0x2_8e08_0000, Size: 0x4000})
	b.PropU32("#address-cells", 1)
	b.PropU32("#size-cells", 1)
	b.Begin("power-controller@4b8")
	b.PropStrings("compatible", "apple,t6000-pmgr-pwrstate", "apple,pmgr-pwrstate")
	b.PropU32("reg", 0x4b8, 8)
	b.PropU32("#power-domain-cells", 0)
	b.PropU32("phandle", 1)
	b.End()
	b.End()
	b.Begin("opp-table-gpu")
	b.PropU32("phandle", 20)
	for i, o := range m1ProOPPs {
		b.Begin(fmt.Sprintf("opp%02d", i))
		b.PropU32("opp-hz", 0, o[0])
		b.PropU32("opp-microvolt", o[1], o[1])
		b.PropU32("opp-microwatt", o[2])
		b.End()
	}
	b.End()
	b.Begin("mbox@406408000")
	b.PropRegs(2, 2, fdt.Range{Base: 0x4_0640_8000, Size: 0x4000})
	b.PropU32("#mbox-cells", 0)
	b.PropU32("phandle", 2)
	b.End()
	b.Begin("gpu@406400000")
	b.PropStrings("compatible", Compatible, "apple,agx-g13x")
	b.PropRegs(2, 2, fdt.Range{Base: 0x4_0640_0000, Size: 0x40000}, fdt.Range{Base: 0x4_0400_0000, Size: 0x1000000})
	b.PropStrings("reg-names", "asc", "sgx")
	b.PropU32("mboxes", 2)
	b.PropU32("power-domains", 1)
	b.PropU32("memory-region", 12, 11, 10)
	b.PropStrings("memory-region-names", "ttbs", "pagetables", "handoff")
	b.PropU32("apple,firmware-version", 12, 3, 0)
	b.PropU32("apple,firmware-compat", 12, 3, 0)
	b.PropU32("operating-points-v2", 20)
	for name, v := range m1ProPower {
		b.PropU32(name, v)
	}
	b.PropU32("apple,core-leak-coef", math.Float32bits(1200), math.Float32bits(1200))
	b.PropU32("apple,sram-leak-coef", math.Float32bits(20), math.Float32bits(20))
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
	return root.Find("/gpu@406400000")
}

func TestConfigFromFDT(t *testing.T) {
	c, err := ConfigFromFDT(gpuTree(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if c.ASC != 0x4_0640_0000 || c.SGX != 0x4_0400_0000 || c.Mailbox != 0x4_0640_8000 {
		t.Fatalf("windows %+v", c)
	}
	if c.Handoff.Base != 0x10_0300_0000 || c.PageTables.Base != 0x10_0300_4000 || c.TTBs.Base != 0x10_0301_4000 {
		t.Fatalf("regions %+v %+v %+v", c.Handoff, c.PageTables, c.TTBs)
	}
	if len(c.Power) != 1 || c.Power[0].Addr != 0x2_8e08_04b8 {
		t.Fatalf("power %+v", c.Power)
	}
	if c.Compat != [3]uint32{12, 3, 0} || !SupportedFirmware(c.Compat) {
		t.Fatalf("compat %v", c.Compat)
	}
	// A tree m1n1 didn't fill in (or a loader that isn't m1n1).
	if _, err := ConfigFromFDT(gpuTree(t, false)); err == nil || !strings.Contains(err.Error(), "handoff") {
		t.Fatalf("missing regions: %v", err)
	}
}

// m1ProOPPs are the M1 Pro's GPU operating points (Asahi t600x-common.dtsi;
// m1n1 fills in the device's own voltages and power): Hz, µV, µW.
var m1ProOPPs = [][3]uint32{{0, 400000, 0}, {388800000, 634000, 25011450}, {486000000, 650000, 31681170},
	{648000000, 668000, 41685750}, {777600000, 715000, 56692620}, {972000000, 778000, 83371500},
	{1296000000, 903000, 166743000}}

// m1ProPower are t600x-die0.dtsi's power properties (floats as IEEE bits,
// as m1n1 writes them).
var m1ProPower = map[string]uint32{
	"apple,perf-base-pstate": 1, "apple,min-sram-microvolt": 790000, "apple,avg-power-filter-tc-ms": 1000,
	"apple,avg-power-ki-only": math.Float32bits(2.4), "apple,avg-power-kp": math.Float32bits(1.5),
	"apple,avg-power-min-duty-cycle": 40, "apple,avg-power-target-filter-tc": 125,
	"apple,fast-die0-integral-gain": math.Float32bits(500), "apple,fast-die0-proportional-gain": math.Float32bits(72),
	"apple,perf-boost-ce-step": 50, "apple,perf-boost-min-util": 90, "apple,perf-filter-drop-threshold": 0,
	"apple,perf-filter-time-constant": 5, "apple,perf-filter-time-constant2": 50,
	"apple,perf-integral-gain": math.Float32bits(6.3), "apple,perf-integral-gain2": math.Float32bits(0.197392),
	"apple,perf-integral-min-clamp": 0, "apple,perf-proportional-gain": math.Float32bits(15.75),
	"apple,perf-proportional-gain2": math.Float32bits(6.853981), "apple,perf-tgt-utilization": 85,
	"apple,power-sample-period": 8, "apple,ppm-filter-time-constant-ms": 100,
	"apple,ppm-ki": math.Float32bits(30), "apple,ppm-kp": math.Float32bits(1.5),
	"apple,pwr-filter-time-constant": 313, "apple,pwr-integral-gain": math.Float32bits(0.0202129),
	"apple,pwr-integral-min-clamp": 0, "apple,pwr-min-duty-cycle": 40,
	"apple,pwr-proportional-gain": math.Float32bits(5.2831855),
}
