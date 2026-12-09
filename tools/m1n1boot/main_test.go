package m1n1boot

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"strings"
	"testing"

	"godeep/kernel/fdt"
)

func dtb(t *testing.T, compat ...string) []byte {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.PropStrings("compatible", compat...)
	b.PropU32("#address-cells", 2)
	b.End()
	d, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// image is the 64-byte arm64 Image header and a body.
func image(body string) []byte {
	img := make([]byte, imageHdrBytes, imageHdrBytes+len(body))
	binary.LittleEndian.PutUint32(img[0x38:], imageMagic)
	return append(img, body...)
}

func gz(t *testing.T, b []byte) []byte {
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	zw.Write(b)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// base is the shape of Omarchy's m1n1/boot.bin: m1n1, device trees,
// gzip(U-Boot).
func base(t *testing.T) []byte {
	var b []byte
	b = append(b, "m1n1 stage 2 code........"...)
	b = append(b, dtb(t, "apple,j314s", "apple,t6000", "apple,arm-platform")...)
	b = append(b, dtb(t, "apple,j316s", "apple,t6000", "apple,arm-platform")...)
	return append(b, gz(t, image("U-Boot"))...)
}

const spec = "dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/latest/Image.gz;godeep/latest/board.dtb;-"

func TestFindDTB(t *testing.T) {
	b := base(t)
	d, err := findDTB(b, "apple,j316s")
	if err != nil {
		t.Fatal(err)
	}
	root, err := fdt.Parse(d)
	if err != nil || !root.Compatible("apple,j316s") || root.Compatible("apple,j314s") {
		t.Fatalf("got the wrong tree (%v)", err)
	}
	if _, err := findDTB(b, "apple,j293"); err == nil || !strings.Contains(err.Error(), "among 2") {
		t.Fatalf("want no tree among 2, got %v", err)
	}
}

func TestBuildBoot(t *testing.T) {
	b := base(t)
	out, kept, _, err := buildBoot(b, spec, "godeep.safe", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := findKernel(b)
	if kept != p.Off || !bytes.HasPrefix(out, b[:p.Off]) {
		t.Fatal("m1n1 and the device trees weren't kept as they were")
	}
	if !bytes.HasSuffix(out, []byte("chosen.bootargs=godeep.safe\nboot="+spec+"\n\x00\x00\x00\x00")) {
		t.Fatalf("tail %q", out[p.Off:])
	}
	if _, err := findKernel(out); err == nil {
		t.Fatal("a boot= boot.bin has a kernel")
	}
	got, off, ok := findBootSpec(out)
	if !ok || got != spec || off != len(out)-len("boot="+spec+"\n")-4 {
		t.Fatalf("findBootSpec = %q, %d, %v", got, off, ok)
	}
	if _, _, ok := findBootSpec(b); ok {
		t.Fatal("found boot= in a base without one")
	}
}

func TestBuildStillEmbedsTheKernel(t *testing.T) {
	out, _, _, err := build(base(t), image("godeep kernel"), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := findKernel(out)
	if err != nil || identify(p.Image) != "godeep" {
		t.Fatalf("kernel payload: %v", err)
	}
	if _, _, ok := findBootSpec(out); ok {
		t.Fatal("an embedded-kernel boot.bin reads as boot=")
	}
}

func TestCheckBootSpec(t *testing.T) {
	for _, bad := range []string{
		"",
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;Image;dtb",            // 3 fields
		"dbd76c1b-2935-4bfa-8368-5ae92759252;Image;dtb;-",           // short UUID
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;a//b;dtb;-",           // empty part
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;a/../b;dtb;-",         // ..
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;Image;-;-",            // dtb can't be "-"
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;Image;dtb;-;x",        // 5 fields
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;Im\\age;dtb;-",        // backslash
		"dbd76c1b-2935-4bfa-8368-5ae92759252d;Image;dtb;initrd\x01", // control
	} {
		if checkBootSpec(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := checkBootSpec(spec); err != nil {
		t.Fatal(err)
	}
	if err := checkBootSpec("DBD76C1B-2935-4BFA-8368-5AE92759252D;a/Image;a/b.dtb;a/initrd.gz"); err != nil {
		t.Fatal(err)
	}
}

func TestRebaseBootSpec(t *testing.T) {
	b := base(t)
	first, _, _, err := BuildBoot(b, spec, "godeep.slot=a", nil)
	if err != nil {
		t.Fatalf("first BuildBoot: %v", err)
	}
	specB := "dbd76c1b-2935-4bfa-8368-5ae92759252d;godeep/slot-b/Image.gz;godeep/slot-b/board.dtb;-"
	second, _, _, err := BuildBoot(first, specB, "godeep.debug godeep.slot=b", nil)
	if err != nil {
		t.Fatalf("rebase BuildBoot: %v", err)
	}
	gotSpec, off, ok := FindBootSpec(second)
	if !ok || gotSpec != specB {
		t.Fatalf("FindBootSpec = (%q, %v), want %q", gotSpec, ok, specB)
	}
	if uuid := PartUUIDFromSpec(gotSpec); uuid != "dbd76c1b-2935-4bfa-8368-5ae92759252d" {
		t.Fatalf("PartUUIDFromSpec = %q", uuid)
	}
	if bytes.Count(second[:off], []byte("chosen.bootargs=")) != 1 {
		t.Fatalf("expected 1 chosen.bootargs line after rebase, got %d", bytes.Count(second[:off], []byte("chosen.bootargs=")))
	}
	if !bytes.Contains(second[:off], []byte("chosen.bootargs=godeep.debug godeep.slot=b\n")) {
		t.Fatal("missing updated chosen.bootargs line")
	}
}
