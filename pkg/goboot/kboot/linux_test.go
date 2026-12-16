package kboot

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"godeep/assets/dtb"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
)

func TestLinuxKbootFixupsOnJ316s(t *testing.T) {
	cs := func(s string) []byte { return append([]byte(s), 0) }
	u32le := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}
	u64le := func(vals ...uint64) []byte {
		b := make([]byte, 8*len(vals))
		for i, v := range vals {
			binary.LittleEndian.PutUint64(b[i*8:], v)
		}
		return b
	}

	adtRoot := &adt.Node{
		Props: []adt.Prop{
			{Name: "name", Value: cs("device-tree")},
			{Name: "manufacturer", Value: cs("Apple Inc.")},
			{Name: "model", Value: cs("MacBookPro18,1")},
			{Name: "serial-number", Value: cs("TESTSERIAL")},
			{Name: "target-type", Value: cs("J316s")},
		},
		Children: []*adt.Node{
			{
				Props: []adt.Prop{
					{Name: "name", Value: cs("chosen")},
					{Name: "board-id", Value: u32le(0x0a)},
					{Name: "dram-vendor-id", Value: u32le(0x03)},
				},
				Children: []*adt.Node{
					{
						Props: []adt.Prop{
							{Name: "name", Value: cs("memory-map")},
							{Name: "SEPFW", Value: u64le(0x100_0500_0000, 0x200000)},
						},
					},
				},
			},
			{
				Props: []adt.Prop{
					{Name: "name", Value: cs("arm-io")},
					{Name: "#address-cells", Value: u32le(2)},
					{Name: "#size-cells", Value: u32le(1)},
				},
				Children: []*adt.Node{
					{
						Props: []adt.Prop{{Name: "name", Value: cs("spi3")}},
						Children: []*adt.Node{
							{
								Props: []adt.Prop{
									{Name: "name", Value: cs("ipd")},
									{Name: "kblang-calibration", Value: []byte{0x00, 5}}, // U.S. ANSI
								},
							},
						},
					},
					{
						Props: []adt.Prop{{Name: "name", Value: cs("pmp")}},
						Children: []*adt.Node{
							{
								Props: []adt.Prop{
									{Name: "name", Value: cs("iop-pmp-nub")},
									{Name: "dram-capacity", Value: u32le(16)},
									{Name: "soc-tunable", Value: u32le(0x1234)},
									{Name: "compatible", Value: cs("pmp,t6000")},
								},
							},
						},
					},
					{
						Props: []adt.Prop{{Name: "name", Value: cs("aop")}},
						Children: []*adt.Node{{
							Props: []adt.Prop{{Name: "name", Value: cs("iop-aop-nub")}},
							Children: []*adt.Node{{
								Props: []adt.Prop{
									{Name: "name", Value: cs("accel")},
									{Name: "accel-range-intr-cal", Value: []byte("INTR")},
									{Name: "accel-range-extr-cal", Value: []byte("EXTR")},
								},
							}},
						}},
					},
					{
						Props: []adt.Prop{{Name: "name", Value: cs("spi1")}},
						Children: []*adt.Node{
							{
								Props: []adt.Prop{
									{Name: "name", Value: cs("spinor")},
									{Name: "#address-cells", Value: u32le(1)},
									{Name: "#size-cells", Value: u32le(1)},
								},
								Children: []*adt.Node{
									{
										Props: []adt.Prop{
											{Name: "name", Value: cs("anvram")},
											{Name: "reg", Value: append(u32le(0x700000), u32le(0x100000)...)},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	tree, err := adt.Parse(adtRoot.Encode())
	if err != nil {
		t.Fatal(err)
	}
	baseRoot, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatal(err)
	}
	f := facts(t, baseRoot)
	f.FromADT(tree)
	f.SEP.LocalPolicy = []byte("LPOL-TEST")
	f.SEP.IBootManifest = []byte("IBOT-TEST")
	f.ADTPhys = 0x100_051e_4000
	f.ADTSize = 0x1a000

	res, err := Prepare(dtb.J316s, f)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	out, err := fdt.Parse(res.DTB)
	if err != nil {
		t.Fatal(err)
	}

	// SMBIOS
	sys := out.Find("/smbios/smbios/system")
	if sys == nil || strings.TrimRight(string(sys.Props["product"]), "\x00") != "MacBookPro18,1" {
		t.Fatalf("smbios system missing or wrong: %+v", sys)
	}
	ch := out.Find("/smbios/smbios/chassis")
	if ch == nil || binary.BigEndian.Uint32(ch.Props["chassis-type"]) != 0x09 {
		t.Fatalf("smbios chassis-type wrong: %+v", ch)
	}

	// Keyboard layout
	chosen := out.Find("/chosen")
	if got := binary.BigEndian.Uint32(chosen.Props["asahi,kblang-code"]); got != 5 {
		t.Fatalf("asahi,kblang-code = %d, want 5", got)
	}
	if kb := alias(out, "keyboard"); kb != nil {
		if got := binary.BigEndian.Uint32(kb.Props["hid-country-code"]); got != layoutANSI {
			t.Fatalf("hid-country-code = %d, want %d", got, layoutANSI)
		}
	}

	// SEP firmware + manifests
	if sep := alias(out, "sep"); sep != nil {
		if !bytes.Equal(sep.Props["local-policy-manifest"], []byte("LPOL-TEST")) {
			t.Fatalf("sep local-policy-manifest = %q", sep.Props["local-policy-manifest"])
		}
		if !bytes.Equal(sep.Props["iboot-manifest"], []byte("IBOT-TEST")) {
			t.Fatalf("sep iboot-manifest = %q", sep.Props["iboot-manifest"])
		}
		if out.Find("/reserved-memory/sep-firmware") == nil {
			t.Fatal("/reserved-memory/sep-firmware missing")
		}
	}

	// Motion sensor calibration
	cal := map[string]string{}
	out.Walk(func(n *fdt.Node) {
		if n.Compatible("apple,aop-accel") {
			for _, p := range []string{"apple,range-intrinsic-cal", "apple,nominal-extrinsic-cal", "apple,range-extrinsic-cal"} {
				if v, ok := n.Props[p]; ok {
					cal[p] = string(v)
				}
			}
		}
	})
	if len(cal) != 2 || cal["apple,range-intrinsic-cal"] != "INTR" || cal["apple,range-extrinsic-cal"] != "EXTR" {
		t.Fatalf("accel calibration = %q", cal)
	}

	// NVRAM
	if nv := alias(out, "nvram"); nv != nil {
		if strings.TrimRight(string(nv.Props["status"]), "\x00") != "okay" {
			t.Fatalf("nvram status = %q", nv.Props["status"])
		}
	}

	// ADT phram
	phram := out.Find("/reserved-memory/flash@100051e4000")
	if phram == nil || strings.TrimRight(string(phram.Props["label"]), "\x00") != "adt" {
		t.Fatalf("adt phram node missing or wrong: %+v", phram)
	}
}
