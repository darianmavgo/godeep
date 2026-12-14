package payload

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"testing"

	"godeep/kernel/fdt"
)

func dtb(t *testing.T, compat ...string) []byte {
	t.Helper()
	var b fdt.Builder
	b.Begin("")
	b.PropStrings("compatible", compat...)
	b.PropU32("#address-cells", 2)
	b.Begin("chosen")
	b.PropStrings("compatible", "not-the-root")
	b.End()
	b.End()
	d, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func kernel(body string, size uint64) []byte {
	k := make([]byte, 64, 64+len(body))
	binary.LittleEndian.PutUint64(k[16:], size)
	copy(k[0x38:], "ARM\x64")
	return append(k, body...)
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

const uuid = "dbd76c1b-2935-4bfa-8368-5ae92759252d"

func TestWalk(t *testing.T) {
	var b []byte
	b = append(b, logoMagic...)
	b = append(b, make([]byte, logoSize)...)
	b = append(b, dtb(t, "apple,j314s", "apple,t6000")...)
	b = append(b, dtb(t, "apple,j316s", "apple,t6000")...)
	b = append(b, gz(t, append(dtb(t, "apple,j316s"), kernel("body", 0x100000)...))...)
	b = append(b, "chosen.asahi,efi-system-partition="+uuid+"\n"...)
	b = append(b, "chainload="+uuid+";m1n1/boot.bin\n"...)
	b = append(b, "boot="+uuid+";godeep/latest/Image.gz;godeep/latest/board.dtb;-\n"...)
	b = append(b, "boot=ignored\n"...)
	end := len(b)
	b = append(b, 0, 0, 0, 0, 'x')
	s, err := Walk(b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Logo == nil || len(s.DTBs) != 3 || s.KernelSize != 0x100000 || string(s.Kernel[64:]) != "body" {
		t.Fatalf("logo %v dtbs %d kernel %#x", s.Logo != nil, len(s.DTBs), s.KernelSize)
	}
	if s.End != end || s.ConfigLost {
		t.Fatalf("end %d want %d, lost %v", s.End, end, s.ConfigLost)
	}
	d, ok := s.FindDTB("apple,j316s")
	if !ok || d.Compatible[0] != "apple,j316s" || len(d.Compatible) != 1 {
		t.Fatalf("FindDTB: %v %v (the last match is the unpacked one)", ok, d.Compatible)
	}
	if len(s.Chosen) != 1 || s.Chainload != uuid+";m1n1/boot.bin" || s.Boot[:36] != uuid {
		t.Fatalf("%+v", s)
	}
	c, err := ParseChainload(s.Chainload)
	if err != nil || c.Path != "m1n1/boot.bin" {
		t.Fatal(c, err)
	}
	sp, err := ParseBoot(s.Boot)
	if err != nil || sp.Initrd != "" || sp.DTB != "godeep/latest/board.dtb" {
		t.Fatal(sp, err)
	}
	spBuiltin, err := ParseBoot(uuid + ";godeep/latest/Image.gz;-;-")
	if err != nil || spBuiltin.DTB != "" || spBuiltin.Initrd != "" || spBuiltin.Image != "godeep/latest/Image.gz" {
		t.Fatalf("ParseBoot built-in DTB: %+v %v", spBuiltin, err)
	}
}

func TestBadLines(t *testing.T) {
	s, err := Walk([]byte("no equals sign here\nboot=x\n\x00\x00\x00\x00"))
	if err != nil || !s.ConfigLost || s.Boot != "x" {
		t.Fatalf("%v %+v", err, s)
	}
	for _, v := range []string{"", uuid, uuid + ";../x", uuid + ";a//b", "nope;x"} {
		if _, err := ParseChainload(v); err == nil {
			t.Errorf("chainload=%q accepted", v)
		}
	}
	if _, err := ParseBoot(uuid + ";a;b"); err == nil {
		t.Error("3-field boot= accepted")
	}
	if _, err := Walk(append([]byte{0xfd, '7', 'z', 'X', 'Z', 0}, 0, 0)); err == nil {
		t.Error("xz accepted")
	}
}

func TestReadChunked(t *testing.T) {
	// Spans firstChunk (64 KiB) + multiple chunks.
	want := make([]byte, (5<<20)+12345)
	for i := range want {
		want[i] = byte(i*31 + 7)
	}
	got, err := readChunked(bytes.NewReader(want), len(want))
	if err != nil {
		t.Fatalf("readChunked exact limit: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("readChunked mismatch: got %d bytes, want %d", len(got), len(want))
	}
	if _, err := readChunked(bytes.NewReader(want), len(want)-1); err == nil {
		t.Fatal("readChunked accepted input past limit")
	}
	// Multi-chunk gzip payload through Walk.
	raw := kernel(string(want[:200<<10]), 0x200000)
	z := gz(t, raw)
	s, err := Walk(z)
	if err != nil {
		t.Fatalf("Walk multi-chunk gzip: %v", err)
	}
	if !bytes.Equal(s.Kernel, raw) {
		t.Fatalf("unpacked kernel mismatch: got %d bytes, want %d", len(s.Kernel), len(raw))
	}
	// Truncated gzip stream must return an error, not silently succeed.
	if _, err := Walk(z[:len(z)-16]); err == nil {
		t.Fatal("truncated gzip accepted")
	}
}

func TestWalkZboot(t *testing.T) {
	raw := kernel("linux-zboot-body", 0x100000)
	z := gz(t, raw)
	hdr := make([]byte, 0x40)
	copy(hdr[0:], "MZ")
	copy(hdr[4:], "zimg")
	binary.LittleEndian.PutUint32(hdr[8:], uint32(len(hdr)))
	binary.LittleEndian.PutUint32(hdr[12:], uint32(len(z)))
	copy(hdr[0x18:], "gzip")
	img := append(hdr, z...)
	s, err := Walk(img)
	if err != nil {
		t.Fatalf("Walk zboot: %v", err)
	}
	if !bytes.Equal(s.Kernel, raw) {
		t.Fatalf("zboot unpacked kernel mismatch: got %d want %d", len(s.Kernel), len(raw))
	}
}

// A real boot.bin (GOBOOT_BOOTBIN, e.g. a copy of BOOTGODEEP1:m1n1/boot.bin):
// the payloads after its m1n1 or GoBoot image must walk to an end.
func TestRealBootBin(t *testing.T) {
	path := os.Getenv("GOBOOT_BOOTBIN")
	if path == "" {
		t.Skip("set GOBOOT_BOOTBIN to a boot.bin")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b, []byte("m1n1_logo_256128"))
	if i < 0 {
		t.Skip("no logo payload to start from")
	}
	s, err := Walk(b[i:])
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d DTBs, kernel %d bytes, boot=%q chainload=%q, notes %q", len(s.DTBs), len(s.Kernel), s.Boot, s.Chainload, s.Notes)
}

func FuzzWalk(f *testing.F) {
	f.Add([]byte("boot=x\n\x00\x00\x00\x00"))
	f.Add(append(fdtMagic, 0, 0, 0, 40))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		s, _ := Walk(b)
		if s.End > len(b) {
			t.Fatalf("end %d past %d", s.End, len(b))
		}
	})
}
