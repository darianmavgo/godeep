package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/bootslot"
	"godeep/tools/m1n1boot"
)

func testARM64Image() []byte {
	img := make([]byte, 128)
	copy(img[0x38:0x3c], "ARM\x64")
	return img
}

func testM1n1Base(t *testing.T, partUUID string) []byte {
	t.Helper()
	dtb := make([]byte, 64)
	binary.BigEndian.PutUint32(dtb[0:], 0xd00dfeed)
	binary.BigEndian.PutUint32(dtb[4:], uint32(len(dtb)))
	binary.BigEndian.PutUint32(dtb[20:], 17)
	base := append([]byte("AURALOAD\x00\x00\x00\x00\x00\x00\x00\x00"), dtb...)
	spec := partUUID + ";godeep/latest/Image.gz;godeep/latest/board.dtb;-"
	loader, _, _, err := m1n1boot.BuildBoot(append(base, "boot="+spec+"\n\x00\x00\x00\x00"...), spec, "", nil)
	if err != nil {
		t.Fatalf("BuildBoot fixture: %v", err)
	}
	return loader
}

func TestSlotRingAlternatesWithoutOverwritingRunning(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const partUUID = "dbd76c1b-2935-4bfa-8368-5ae92759252d"
	ns := vfs.New(ctx, nil)
	dataVol := memfs.New("GODEEPDATA")
	bootVol := memfs.New("BOOTGODEEP1")
	ramVol := memfs.New("ram")
	ns.Mount("GODEEPDATA", dataVol)
	ns.Mount("BOOTGODEEP1", bootVol)
	ns.Mount("ram", ramVol)

	dtb := make([]byte, 64)
	binary.BigEndian.PutUint32(dtb[0:], 0xd00dfeed)
	binary.BigEndian.PutUint32(dtb[4:], uint32(len(dtb)))
	binary.BigEndian.PutUint32(dtb[20:], 17)
	mkdirAllVFS(dataVol, "godeep/latest")
	_ = dataVol.WriteFile("godeep/latest/board.dtb", dtb)
	mkdirAllVFS(dataVol, "godeep/slot-a")
	_ = dataVol.WriteFile("godeep/slot-a/Image.gz", []byte("slot-a-sentinel"))
	_ = dataVol.WriteFile("godeep/slot-a/board.dtb", dtb)

	mkdirAllVFS(bootVol, "godeep")
	mkdirAllVFS(bootVol, "m1n1")
	baseLoader := testM1n1Base(t, partUUID)
	_ = bootVol.WriteFile("godeep/latest.bin", baseLoader)
	_ = bootVol.WriteFile("m1n1/boot.bin", baseLoader)

	img := testARM64Image()
	if err := ramVol.WriteFile("kernel-update", img); err != nil {
		t.Fatal(err)
	}

	// While running slot-a, slot install targets slot-b and leaves slot-a untouched.
	var out bytes.Buffer
	envA := Env{FS: ns, BootSlot: "a", Out: &out}
	if err := slotInstallCmd(ctx, envA, "ram:/kernel-update"); err != nil {
		t.Fatalf("slotInstallCmd from a: %v", err)
	}
	if !strings.Contains(out.String(), "installed slot-b") {
		t.Fatalf("unexpected output from a: %q", out.String())
	}
	if gotA, err := readVFSFile(ctx, dataVol, bootslot.SlotImage(bootslot.SlotA)); err != nil || string(gotA) != "slot-a-sentinel" {
		t.Fatalf("slot-a image modified: %q (%v)", gotA, err)
	}
	if _, err := readVFSFile(ctx, dataVol, bootslot.SlotImage(bootslot.SlotB)); err != nil {
		t.Fatalf("slot-b image missing: %v", err)
	}
	active, _ := readVFSFile(ctx, bootVol, "m1n1/boot.bin")
	spec, _, ok := m1n1boot.FindBootSpec(active)
	if !ok || !strings.Contains(spec, "godeep/slot-b/Image.gz") {
		t.Fatalf("active boot.bin spec = %q (ok=%v), want slot-b", spec, ok)
	}

	// While running slot-b, slot install targets slot-a cleanly.
	out.Reset()
	envB := Env{FS: ns, BootSlot: "b", Out: &out}
	if err := slotInstallCmd(ctx, envB, "ram:/kernel-update"); err != nil {
		t.Fatalf("slotInstallCmd from b: %v", err)
	}
	if !strings.Contains(out.String(), "installed slot-a") {
		t.Fatalf("unexpected output from b: %q", out.String())
	}
	active, _ = readVFSFile(ctx, bootVol, "m1n1/boot.bin")
	spec, _, ok = m1n1boot.FindBootSpec(active)
	if !ok || !strings.Contains(spec, "godeep/slot-a/Image.gz") {
		t.Fatalf("active boot.bin spec = %q (ok=%v), want slot-a", spec, ok)
	}
}
