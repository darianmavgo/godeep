package image

import (
	"encoding/binary"
	"strings"
	"testing"
)

// kernelImage is the 64-byte header of an arm64 Image (tools/mkimage's
// layout) followed by some bytes, with image_size covering bss.
func kernelImage(file, size int) []byte {
	b := make([]byte, file)
	binary.LittleEndian.PutUint32(b[0:], 0x14000010) // code0: a branch
	binary.LittleEndian.PutUint64(b[16:], uint64(size))
	binary.LittleEndian.PutUint32(b[0x38:], armImageMagic)
	for i := 64; i < file; i++ {
		b[i] = byte(i)
	}
	return b
}

func TestWrapParse(t *testing.T) {
	k := kernelImage(0x12345, 0x20000)
	out, err := Wrap(k, 0x10280100000-0x1000)
	if err != nil {
		t.Fatal(err)
	}
	in, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !in.GoBoot || in.ImageOff != ImageOffset || in.ImageSize != 0x20000 || in.LinkBase != 0x10280100000-0x1000 {
		t.Fatalf("%+v", in)
	}
	if in.Footprint != 0x24000 || uint64(len(out)) != in.Footprint {
		t.Fatalf("footprint %#x, file %#x", in.Footprint, len(out))
	}
	if string(out[ImageOffset:ImageOffset+len(k)]) != string(k) {
		t.Fatal("Image not copied at 0x4000")
	}
	if in.Payloads(out) != nil {
		t.Fatal("payloads in a bare image")
	}
	if p := in.Payloads(append(out, "chainload=x\n"...)); string(p) != "chainload=x\n" {
		t.Fatalf("payloads %q", p)
	}
	if !strings.Contains(in.String(), "GoBoot") {
		t.Fatal(in.String())
	}
}

func TestBranchEncoding(t *testing.T) {
	// b +0x3800 from 0x800: imm26 = 0xe00
	if got := branch(0x800, 0x4000); got != 0x14000e00 {
		t.Fatalf("%#x", got)
	}
	// b .-4: imm26 = -1
	if got := branch(4, 0); got != 0x17ffffff {
		t.Fatalf("%#x", got)
	}
}

func TestResetPageParks(t *testing.T) {
	out, err := Wrap(kernelImage(0x100, 0x100), 0x10000000000)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	for slot := 0; slot < 16; slot++ {
		o := slot * 0x80
		if le.Uint32(out[o:]) != insnWFE || le.Uint32(out[o+4:]) != 0x17ffffff {
			t.Fatalf("slot %d doesn't park", slot)
		}
	}
}

func TestM1n1Header(t *testing.T) {
	// An m1n1 raw image: load header only, no GoBoot block.
	b := make([]byte, 0x8000)
	copy(b[LoadHdrOffset:], LoadHdrMagic)
	binary.LittleEndian.PutUint32(b[LoadHdrOffset+8:], 1)
	binary.LittleEndian.PutUint32(b[LoadHdrOffset+12:], FlagRunBase)
	binary.LittleEndian.PutUint64(b[LoadHdrOffset+16:], 0x4000)
	in, err := Parse(b)
	if err != nil || in.GoBoot || in.Footprint != 0x4000 {
		t.Fatalf("%+v %v", in, err)
	}
}

func TestRejects(t *testing.T) {
	if _, err := Wrap(make([]byte, 64), 0); err == nil {
		t.Error("Wrap accepted a non-Image")
	}
	good, _ := Wrap(kernelImage(0x100, 0x100), 0x10000000000)
	mods := map[string]func([]byte){
		"no magic":       func(b []byte) { b[LoadHdrOffset] = 'X' },
		"version":        func(b []byte) { b[LoadHdrOffset+8] = 2 },
		"odd footprint":  func(b []byte) { b[LoadHdrOffset+16] = 1 },
		"run_base set":   func(b []byte) { b[LoadHdrOffset+24] = 1 },
		"entry":          func(b []byte) { b[EntryOffset+1] = 0 },
		"no Image":       func(b []byte) { b[ImageOffset+0x38] = 0 },
		"image too big":  func(b []byte) { binary.LittleEndian.PutUint64(b[BlockOffset+24:], 1<<30) },
		"block version":  func(b []byte) { b[BlockOffset+8] = 7 },
		"unaligned link": func(b []byte) { b[BlockOffset+32] = 1 },
	}
	for name, mod := range mods {
		b := append([]byte(nil), good...)
		mod(b)
		if _, err := Parse(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse(good[:len(good)-1]); err == nil {
		t.Error("truncated file accepted")
	}
	if _, err := Parse(good[:16]); err == nil {
		t.Error("tiny file accepted")
	}
}

func FuzzParse(f *testing.F) {
	good, _ := Wrap(kernelImage(0x100, 0x100), 0x10000000000)
	f.Add(good)
	f.Fuzz(func(t *testing.T, b []byte) {
		if in, err := Parse(b); err == nil {
			_ = in.String()
			_ = in.Payloads(b)
		}
	})
}
