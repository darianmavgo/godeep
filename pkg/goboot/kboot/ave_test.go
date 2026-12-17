package kboot

import (
	"os"
	"slices"
	"testing"

	"godeep/drivers/apple/ave"
	"godeep/drivers/apple/dart"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
)

// TestAVEHandoff prepares the Mac's built-in tree with the encoder's
// firmware as this Mac's ADT lists it and reads it back as the driver does.
// With ADT set to a dump of the Mac's ADT the segments come from there.
func TestAVEHandoff(t *testing.T) {
	b, err := os.ReadFile("../../../assets/dtb/j316s.dtb")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	f := facts(t, root)
	f.AVE.Segments = []Segment{
		{Phys: 0x100_00b2_8000, IOVA: 0, Remap: 0x100_00b2_8000, Size: 0xd0000, Name: "TEXT"},
		{Phys: 0x100_01a7_4000, IOVA: 0xd0000, Remap: 0x1f0_000d_0000, Size: 0x128000, Name: "DATA"},
	}
	if p := os.Getenv("ADT"); p != "" {
		d, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		tree, err := adt.Parse(d)
		if err != nil {
			t.Fatal(err)
		}
		want := f.AVE.Segments
		f.FromADT(tree)
		if len(f.AVE.Segments) != 2 || f.AVE.Segments[0] != want[0] || f.AVE.Segments[1] != want[1] {
			t.Fatalf("the ADT's segments are %+v", f.AVE.Segments)
		}
		w, err := DAPFWrites(tree.Find("/arm-io/dart-ave0"))
		if err != nil || len(w) == 0 {
			t.Fatalf("no address filter for the encoder: %v", err)
		}
		t.Logf("%d filter registers", len(w))
	} else {
		f.AVE.DART = []Tunable{{0x60, 0xff006100, 0xec006100}, {0x68, 0xf0f0f, 0xf0f0f}, {0x6c, 0xffffff, 0x80808}}
	}
	f.AVE.CRC32 = []uint32{0xe689935f, 0xad4fca51}
	r, err := Prepare(b, f)
	if err != nil {
		t.Fatal(err)
	}
	out, err := fdt.Parse(r.DTB)
	if err != nil {
		t.Fatal(err)
	}
	var wb []uint64
	e := fdt.ScanEarly(r.DTB)
	for _, x := range e.WB[:e.NWB] {
		wb = append(wb, x.Base)
	}
	if !slices.Contains(wb, 0x100_00b2_8000) || !slices.Contains(wb, 0x100_01a7_4000) {
		t.Fatalf("godeep would map only %#x write-back", wb)
	}
	c, err := ave.ConfigFromFDT(byCompatible(out, ave.Compatible))
	if err != nil {
		t.Fatal(err)
	}
	if c.TextCRC != 0xe689935f || c.DataCRC != 0xad4fca51 || c.Firmware[1].Phys != 0x100_01a7_4000 || c.Firmware[1].Bus != 0xd0000 {
		t.Fatalf("handed over as %+v", c)
	}
	if len(c.Tunables) != 3 || c.Tunables[0] != (dart.Tunable{Offset: 0x60, Mask: 0xff006100, Value: 0xec006100}) {
		t.Fatalf("DART tunables %+v", c.Tunables)
	}
	if c.Mbox != 0x4_0d05_0000 || c.Coproc != 0x4_0d80_0000 || c.PowerPage != 0x2_8e58_8000 || len(c.Own) != 6 || c.Own[0].Addr != 0x2_8e58_03b0 {
		t.Fatalf("read as %+v", c)
	}
}
