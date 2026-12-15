package kboot

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"godeep/assets/dtb"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
)

// The j316s tree Linux and godeep boot with (a real file, as m1n1 hands
// it over: drivers/apple/acio/testdata).
func real(t *testing.T) []byte {
	b, err := os.ReadFile("../../../drivers/apple/acio/testdata/j316s-linux.dtb")
	if err != nil {
		t.Skip(err)
	}
	return b
}

func TestEncodeRoundTrip(t *testing.T) {
	b := real(t)
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	out := Encode(root, []Range{{0x1000, 0x2000}})
	again, err := fdt.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	var n1, n2, p1, p2 int
	root.Walk(func(n *fdt.Node) { n1++; p1 += len(n.Props) })
	again.Walk(func(n *fdt.Node) { n2++; p2 += len(n.Props) })
	if n1 != n2 || p1 != p2 {
		t.Fatalf("nodes %d->%d props %d->%d", n1, n2, p1, p2)
	}
	if r := MemReserve(out); len(r) != 1 || r[0] != (Range{0x1000, 0x2000}) {
		t.Fatal(r)
	}
	if !bytes.Equal(Encode(again, MemReserve(out)), out) {
		t.Fatal("encoding is not reproducible")
	}
}

func facts(t *testing.T, root *fdt.Node) *Facts {
	f := &Facts{
		PhysBase: 0x10000000000, MemSize: 0x7_f000_0000, VirtBase: 0xfffffe0007004000,
		Notch: true, Serial: "SERIAL", IBoot1: "iBoot-11881.1.1", IBoot2: "iBoot-11881.1.1",
		Version: "goboot-test", Chosen: [][2]string{{"asahi,efi-system-partition", "dbd76c1b-2935-4bfa-8368-5ae92759252d"}},
		RandomSeed: bytes.Repeat([]byte{7}, 64),
		MACs:       map[string][6]byte{"bluetooth0": {1, 2, 3, 4, 5, 6}, "wifi0": {1, 2, 3, 4, 5, 6}},
		WifiCal:    []byte("cal"), WifiAntenna: "X200",
		BTCal: []byte("btcal"), BTCalBF: []byte("btcalbf"),
		Release: map[uint64]uint64{},
		Reserve: []Range{{0x10280100000, 0x400000}},
	}
	f.Video.Base, f.Video.Stride, f.Video.Width, f.Video.Height, f.Video.Depth = 0x10fe0000000, 3456*4, 3456, 2234, 30|0x10000
	// Every core but the last starts; cpu@0 boots.
	var all []uint64
	for _, c := range root.Find("/cpus").Children {
		if strings.HasPrefix(c.Name, "cpu@") {
			all = append(all, binary.BigEndian.Uint64(c.Props["reg"]))
		}
	}
	if len(all) < 3 {
		t.Fatalf("j316s tree has %d cpus", len(all))
	}
	f.BootMPIDR = all[0]
	for i, m := range all[1 : len(all)-1] {
		f.Release[m] = 0x10290005010 + uint64(i)*64
	}
	return f
}

func TestPrepareReal(t *testing.T) {
	b := real(t)
	root, _ := fdt.Parse(b)
	f := facts(t, root)
	r, err := Prepare(b, f)
	if err != nil {
		t.Fatal(err)
	}
	out, err := fdt.Parse(r.DTB)
	if err != nil {
		t.Fatal(err)
	}
	ch := out.Find("/chosen")
	if got := strings.TrimRight(string(ch.Props["asahi,efi-system-partition"]), "\x00"); got != f.Chosen[0][1] {
		t.Fatalf("chosen var: %q", got)
	}
	if len(ch.Props["rng-seed"]) != 64 || len(ch.Props["kaslr-seed"]) != 8 {
		t.Fatal("seeds")
	}
	var fb *fdt.Node
	for _, c := range ch.Children {
		if strings.HasPrefix(c.Name, "framebuffer@") {
			fb = c
		}
	}
	if fb == nil {
		t.Fatal("no framebuffer")
	}
	reg := fb.Props["reg"]
	if binary.BigEndian.Uint64(reg) != f.Video.Base+74*f.Video.Stride || fb.U32s("height")[0] != 2160 ||
		strings.TrimRight(string(fb.Props["format"]), "\x00") != "x2r10g10b10" {
		t.Fatalf("framebuffer %x %v", reg, fb.U32s("height"))
	}
	if _, ok := fb.Props["status"]; ok {
		t.Fatal("framebuffer status kept")
	}
	before := strings.TrimRight(string(root.Find("/chosen").Props["stdout-path"]), "\x00")
	if path := strings.TrimRight(string(ch.Props["stdout-path"]), "\x00"); path != before {
		t.Fatalf("stdout-path changed on a GoDeep boot: %q -> %q", before, path)
	}
	f.ConsoleOnFB = true
	rFB, err := Prepare(b, f)
	if err != nil {
		t.Fatal(err)
	}
	outFB, err := fdt.Parse(rFB.DTB)
	if err != nil {
		t.Fatal(err)
	}
	want := "/chosen/" + fb.Name
	if path := strings.TrimRight(string(outFB.Find("/chosen").Props["stdout-path"]), "\x00"); path != want {
		t.Fatalf("stdout-path %q, want %q", path, want)
	}
	// CPUs: the last was removed, the others got release addresses.
	n, rel := 0, 0
	for _, c := range out.Find("/cpus").Children {
		if strings.HasPrefix(c.Name, "cpu@") {
			n++
			if _, ok := c.Props["cpu-release-addr"]; ok {
				rel++
			}
		}
	}
	if n != len(f.Release)+1 || rel < len(f.Release) {
		t.Fatalf("%d cpus, %d with release addresses (want %d started + boot)", n, rel, len(f.Release))
	}
	if strings.TrimRight(string(out.Props["serial-number"]), "\x00") != "SERIAL" {
		t.Fatal("serial")
	}
	if w := alias(out, "wifi0"); w != nil && string(w.Props["brcm,cal-blob"]) != "cal" {
		t.Fatal("wifi cal")
	}
	if bt := alias(out, "bluetooth0"); bt != nil {
		if !bytes.Equal(bt.Props["local-bd-address"], []byte{6, 5, 4, 3, 2, 1}) {
			t.Fatal("bluetooth address not swapped")
		}
		if string(bt.Props["brcm,taurus-cal-blob"]) != "btcal" || string(bt.Props["brcm,taurus-bf-cal-blob"]) != "btcalbf" {
			t.Fatal("bluetooth cal blobs missing")
		}
	}
	found := false
	for _, x := range MemReserve(r.DTB) {
		if x == f.Reserve[0] {
			found = true
		}
	}
	if !found {
		t.Fatal("reservation missing")
	}
	t.Logf("notes: %q", r.Notes)
}

func TestNotchless(t *testing.T) {
	f := &Facts{Notch: true}
	f.Video.Base, f.Video.Stride, f.Video.Width, f.Video.Height = 0x1000, 100, 3456, 2234
	if b, h := f.Notchless(); h != 2160 || b != 0x1000+74*100 {
		t.Fatal(b, h)
	}
	f.ShowNotch = true
	if _, h := f.Notchless(); h != 2234 {
		t.Fatal(h)
	}
}

func TestFromADT(t *testing.T) {
	cs := func(s string) []byte { return append([]byte(s), 0) }
	root := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cs("device-tree")}, {Name: "serial-number", Value: cs("C02XYZ")}}}
	root.Children = []*adt.Node{
		{Props: []adt.Prop{{Name: "name", Value: cs("product")}, {Name: "partially-occluded-display", Value: []byte{1, 0, 0, 0}}}},
		{Props: []adt.Prop{{Name: "name", Value: cs("chosen")}, {Name: "firmware-version", Value: cs("iBoot-2")},
			{Name: "system-firmware-version", Value: cs("iBoot-1")}, {Name: "random-seed", Value: bytes.Repeat([]byte{9}, 64)},
			{Name: "mac-address-wifi0", Value: []byte{1, 2, 3, 4, 5, 6}},
			{Name: "apfs-preboot-uuid", Value: []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 1, 2, 3, 4, 5, 6, 7, 8}}}},
	}
	tree, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	var f Facts
	f.FromADT(tree)
	if f.Serial != "C02XYZ" || !f.Notch || f.IBoot1 != "iBoot-1" || f.IBoot2 != "iBoot-2" || len(f.RandomSeed) != 64 {
		t.Fatalf("%+v", f)
	}
	if f.MACs["wifi0"] != [6]byte{1, 2, 3, 4, 5, 6} || f.PrebootUUID != "12345678-9abc-def0-0102-030405060708" {
		t.Fatalf("%v %q", f.MACs, f.PrebootUUID)
	}
}

// Unpatched Linux Apple DTBs (like t6000-j316s.dtb / board.dtb) carry
// zero-length placeholder nodes in /reserved-memory (uat-handoff@10 with
// reg=<0 0x10 0 0>, uat-pagetables@20, uat-ttbs@30) that m1n1's dt_set_gpu
// fills in. Without dt_set_gpu, Prepare must disable and skip them instead
// of failing the page-alignment check.
func TestPrepareUnpatchedPlaceholders(t *testing.T) {
	b := real(t)
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	rm := root.Find("/reserved-memory")
	if rm == nil {
		t.Fatal("no /reserved-memory")
	}
	rm.Children = []*fdt.Node{
		{Name: "globals", Parent: rm, Props: map[string][]byte{"status": str("disabled")}},
		{Name: "uat-handoff@10", Parent: rm, Props: map[string][]byte{"reg": u64be(0x10, 0)}},
		{Name: "uat-pagetables@20", Parent: rm, Props: map[string][]byte{"reg": u64be(0x20, 0)}},
		{Name: "uat-ttbs@30", Parent: rm, Props: map[string][]byte{"reg": u64be(0x30, 0)}},
		{Name: "isp-heap@0", Parent: rm, Props: map[string][]byte{"reg": u64be(0, 0), "no-map": {}}},
	}
	unpatched := Encode(root, nil)
	f := facts(t, root)
	r, err := Prepare(unpatched, f)
	if err != nil {
		t.Fatalf("Prepare on unpatched reserved-memory: %v", err)
	}
	out, err := fdt.Parse(r.DTB)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"uat-handoff@10", "uat-pagetables@20", "uat-ttbs@30"} {
		n := out.Find("/reserved-memory/" + name)
		if n == nil {
			t.Fatalf("missing %s", name)
		}
		if st := strings.TrimRight(string(n.Props["status"]), "\x00"); st != "disabled" {
			t.Fatalf("%s status = %q, want disabled", name, st)
		}
	}
	// /memory should contain only the main usable RAM region (no bogus 0x10..0x30 entries).
	var mem *fdt.Node
	for _, c := range out.Children {
		if c.Name == "memory" || strings.HasPrefix(c.Name, "memory@") {
			mem = c
		}
	}
	if mem == nil || len(mem.Props["reg"]) != 16 {
		t.Fatalf("/memory reg len = %d, want 16", len(mem.Props["reg"]))
	}
}

func TestFromADTAPCIERadioCalibration(t *testing.T) {
	cs := func(s string) []byte { return append([]byte(s), 0) }
	sku := make([]byte, 16)
	copy(sku[8:], "X0\x00")
	root := &adt.Node{Props: []adt.Prop{{Name: "name", Value: cs("device-tree")}}, Children: []*adt.Node{
		{Props: []adt.Prop{{Name: "name", Value: cs("arm-io")}}, Children: []*adt.Node{
			{Props: []adt.Prop{{Name: "name", Value: cs("apcie")}}, Children: []*adt.Node{
				{Props: []adt.Prop{{Name: "name", Value: cs("pci-bridge0")}}, Children: []*adt.Node{
					{Props: []adt.Prop{
						{Name: "name", Value: cs("wlan")},
						{Name: "wifi-antenna-sku-info", Value: sku},
						{Name: "wifi-calibration-msf", Value: []byte("WIFICAL")},
					}},
					{Props: []adt.Prop{
						{Name: "name", Value: cs("bluetooth")},
						{Name: "bluetooth-taurus-calibration", Value: []byte("BTCAL")},
						{Name: "bluetooth-taurus-calibration-bf", Value: []byte("BTCALBF")},
					}},
				}},
			}},
		}},
	}}
	tree, err := adt.Parse(root.Encode())
	if err != nil {
		t.Fatal(err)
	}
	var f Facts
	f.FromADT(tree)
	if f.WifiAntenna != "X0" || string(f.WifiCal) != "WIFICAL" {
		t.Fatalf("wifi cal = (%q, %q), want (X0, WIFICAL)", f.WifiAntenna, f.WifiCal)
	}
	if string(f.BTCal) != "BTCAL" || string(f.BTCalBF) != "BTCALBF" {
		t.Fatalf("bt cal = (%q, %q), want (BTCAL, BTCALBF)", f.BTCal, f.BTCalBF)
	}
}

func TestPrepareBuiltinJ316s(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatalf("parse built-in j316s DTB: %v", err)
	}
	f := facts(t, root)
	r, err := Prepare(dtb.J316s, f)
	if err != nil {
		t.Fatalf("Prepare(dtb.J316s): %v", err)
	}
	out, err := fdt.Parse(r.DTB)
	if err != nil {
		t.Fatalf("re-parse prepared DTB: %v", err)
	}
	if ch := out.Find("/chosen"); ch == nil || len(ch.Props["rng-seed"]) != 64 {
		t.Fatalf("prepared /chosen missing rng-seed")
	}
}
