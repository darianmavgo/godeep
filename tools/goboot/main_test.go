package goboot

import (
	"bytes"
	"encoding/binary"
	"godeep/kernel/fdt"
	"os"
	"strings"
	"testing"

	"godeep/pkg/goboot/image"
)

func kernelImage() []byte {
	b := make([]byte, 0x200)
	binary.LittleEndian.PutUint64(b[16:], 0x200)
	binary.LittleEndian.PutUint32(b[0x38:], 0x644d5241)
	return b
}

// m1n1Like is a raw loader with an AURALOAD header, footprint 0x4000, and
// payloads: config lines and a device tree header.
func m1n1Like(payloads []byte) []byte {
	b := make([]byte, 0x4000)
	copy(b[image.LoadHdrOffset:], image.LoadHdrMagic)
	binary.LittleEndian.PutUint32(b[image.LoadHdrOffset+8:], 1)
	binary.LittleEndian.PutUint64(b[image.LoadHdrOffset+16:], 0x4000)
	return append(b, payloads...)
}

func TestRebase(t *testing.T) {
	g, err := image.Wrap(kernelImage(), 0x102800ff000)
	if err != nil {
		t.Fatal(err)
	}
	var fb fdt.Builder
	fb.Begin("")
	fb.PropStrings("compatible", "apple,j316s", "apple,t6000")
	fb.End()
	dt, err := fb.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	pl := append(dt, "boot=x;y;z;-\n\x00\x00\x00\x00"...)
	out, err := Rebase(g, m1n1Like(pl))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out[:len(g)], g) || !bytes.Equal(out[len(g):], pl) {
		t.Fatal("rebased file isn't GoBoot followed by the same payloads")
	}
	s, err := Describe(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "GoBoot") || !strings.Contains(s, "device trees 1") || !strings.Contains(s, "boot=x;y;z;-") {
		t.Fatal(s)
	}
	// Rebasing again (GoBoot over GoBoot) keeps the payloads too.
	again, err := Rebase(g, out)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("second rebase: %v", err)
	}
}

func TestRebaseRejects(t *testing.T) {
	g, _ := image.Wrap(kernelImage(), 0x102800ff000)
	if _, err := Rebase(m1n1Like(nil), m1n1Like([]byte("x"))); err == nil {
		t.Error("an m1n1 image accepted as -goboot")
	}
	if _, err := Rebase(append(g, 1), m1n1Like([]byte("x"))); err == nil {
		t.Error("-goboot with payloads accepted")
	}
	if _, err := Rebase(g, m1n1Like(nil)); err == nil {
		t.Error("boot.bin without payloads accepted")
	}
	if _, err := Rebase(g, make([]byte, 0x5000)); err == nil {
		t.Error("boot.bin without a load header accepted")
	}
}

// TestRealBootBin runs Rebase on a real boot.bin when one is at hand
// (GOBOOT_BOOTBIN=path, e.g. a copy of Omarchy's /boot/efi/m1n1/boot.bin).
func TestRealBootBin(t *testing.T) {
	path := os.Getenv("GOBOOT_BOOTBIN")
	if path == "" {
		t.Skip("GOBOOT_BOOTBIN not set")
	}
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	g, _ := image.Wrap(kernelImage(), 0x102800ff000)
	out, err := Rebase(g, base)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := Describe(out)
	t.Log(s)
}
