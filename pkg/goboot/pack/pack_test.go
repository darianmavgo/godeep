package pack

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"godeep/assets/dtb"
	"godeep/assets/logo"
	"godeep/pkg/goboot/image"
)

const testUUID = "dbd76c1b-2935-4bfa-8368-5ae92759252d"

func testKernelImage() []byte {
	b := make([]byte, 0x400)
	binary.LittleEndian.PutUint64(b[16:], uint64(len(b)))
	copy(b[0x38:0x3c], "ARM\x64")
	copy(b[0x80:], "godeep-test-kernel")
	return b
}

func testBareGoBoot(t *testing.T) []byte {
	t.Helper()
	g, err := image.Wrap(testKernelImage(), 0x102800ff000)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestPackBootSpec(t *testing.T) {
	bare := testBareGoBoot(t)
	spec := testUUID + ";godeep/latest/Image.gz;-;-"
	out, err := Pack(bare, Options{
		Logo:     logo.GoBoot,
		BootArgs: "godeep.debug",
		BootSpec: spec,
	})
	if err != nil {
		t.Fatalf("Pack(BootSpec): %v", err)
	}
	gotSpec, gotArgs, ok := FindBootSpec(out)
	if !ok || gotSpec != spec || gotArgs != "godeep.debug" {
		t.Fatalf("FindBootSpec = (%q, %q, %v), want (%q, %q, true)", gotSpec, gotArgs, ok, spec, "godeep.debug")
	}
	if PartUUIDFromSpec(gotSpec) != testUUID {
		t.Fatalf("PartUUIDFromSpec = %q", PartUUIDFromSpec(gotSpec))
	}
	if HasKernel(out) {
		t.Fatal("HasKernel true for boot= image")
	}
	sum, err := ShortSummary(out)
	if err != nil || !strings.Contains(sum, "GoBoot") || !strings.Contains(sum, spec) {
		t.Fatalf("ShortSummary = %q (%v)", sum, err)
	}

	// Repack onto the packed image replaces boot= and bootargs cleanly.
	spec2 := testUUID + ";godeep/slot-b/Image.gz;-;-"
	out2, err := Repack(out, Options{
		Logo:     logo.GoBoot,
		BootArgs: "godeep.slot=b",
		BootSpec: spec2,
	})
	if err != nil {
		t.Fatalf("Repack: %v", err)
	}
	gotSpec2, gotArgs2, ok := FindBootSpec(out2)
	if !ok || gotSpec2 != spec2 || gotArgs2 != "godeep.slot=b" {
		t.Fatalf("Repack FindBootSpec = (%q, %q, %v)", gotSpec2, gotArgs2, ok)
	}
}

func TestPackEmbeddedKernel(t *testing.T) {
	bare := testBareGoBoot(t)
	k := testKernelImage()
	out, err := Pack(bare, Options{
		Logo:     logo.GoBoot,
		DTB:      dtb.J316s,
		BootArgs: "godeep.safe",
		Kernel:   k,
	})
	if err != nil {
		t.Fatalf("Pack(Kernel): %v", err)
	}
	if !HasKernel(out) {
		t.Fatal("HasKernel false for embedded kernel image")
	}
	info, err := Inspect(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.Payloads.Kernel, k) {
		t.Fatal("unpacked kernel mismatch")
	}
	if len(info.Payloads.DTBs) != 1 || info.BootArgs != "godeep.safe" {
		t.Fatalf("dtbs=%d bootargs=%q", len(info.Payloads.DTBs), info.BootArgs)
	}
}

func TestPackRejectsInvalid(t *testing.T) {
	bare := testBareGoBoot(t)
	if _, err := Pack(bare, Options{}); err == nil {
		t.Error("accepted empty options")
	}
	if _, err := Pack(bare, Options{BootSpec: testUUID + ";a;-;-", Kernel: testKernelImage()}); err == nil {
		t.Error("accepted both BootSpec and Kernel")
	}
	if _, err := Pack(bare, Options{BootSpec: "bad-spec"}); err == nil {
		t.Error("accepted invalid boot spec")
	}
	if _, err := Pack(bare, Options{BootSpec: testUUID + ";a;-;-", BootArgs: "a\nb"}); err == nil {
		t.Error("accepted multiline bootargs")
	}
	if _, err := Pack(append(append([]byte{}, bare...), 0), Options{BootSpec: testUUID + ";a;-;-"}); err == nil {
		t.Error("accepted non-bare goboot image")
	}
}
