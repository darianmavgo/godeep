// Package image is GoBoot's raw image format: the shape of a file that
// iBoot starts as a kernelcache (kmutil configure-boot --raw --entry-point
// 2048) and that m1n1 or GoBoot chainload as a next stage.
//
// It follows m1n1's contract (src/start.S, src/chainload.h), so either
// loader can start either image:
//
//	0x0000  reset page: the secondary cores' reset vector. iBoot locks
//	        RVBAR to the image's load address, so a core that is started
//	        or reset begins here, at offset 0. 16 slots of 0x80, like
//	        m1n1's _vectors_start.
//	0x0800  entry: iBoot and chainloaders jump here with x0 = boot_args.
//	        One branch over the load header, to the kernel Image at 0x4000.
//	0x0808  load header: "AURALOAD", version 1, flags, footprint, run_base.
//	        footprint (16 KB aligned) is where payloads start.
//	0x0840  GoBoot block: "GOBOOT\x00\x00", version, the Image's offset,
//	        size and link address. m1n1 images don't have it.
//	0x4000  a godeep arm64 Image (tools/mkimage): code0 branches to the
//	        board/goboot entry, which relocates the Image to its link
//	        address and records where it was loaded (to find payloads).
//	foot-   payloads, appended by tools/m1n1boot as for m1n1.
//	print
package image

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	EntryOffset    = 0x800 // kmutil --entry-point 2048; CHAINLOAD_ENTRY_OFFSET
	LoadHdrOffset  = 0x808 // CHAINLOAD_HDR_OFFSET
	LoadHdrMagic   = "AURALOAD"
	LoadHdrVersion = 1
	LoadHdrSize    = 0x20
	FlagRunBase    = 1 // CHAINLOAD_HDR_F_RUN_BASE: the image can move itself to run_base

	BlockOffset = 0x840
	BlockMagic  = "GOBOOT\x00\x00"
	BlockVer    = 1
	BlockSize   = 0x28

	ImageOffset = 0x4000 // the kernel Image starts here
	Align       = 0x4000 // footprint alignment (16 KB pages; chainload.c)

	armImageMagic = 0x644d5241 // "ARM\x64" at 0x38 of an arm64 Image
)

// Instruction words used in the reset page and entry.
const (
	insnWFE = 0xd503205f
	insnB   = 0x14000000 // b imm26
)

// branch encodes "b" from pc to target (byte offsets in the image).
func branch(pc, target int) uint32 {
	return insnB | uint32((target-pc)/4)&0x03ffffff
}

// Info describes a raw image.
type Info struct {
	Footprint uint64 // where payloads start
	Flags     uint32
	RunBase   uint64
	GoBoot    bool // has the GoBoot block
	ImageOff  uint64
	ImageSize uint64 // the Image's size, bss included
	LinkBase  uint64 // the Image's link address
}

// Wrap builds a GoBoot raw image around a godeep arm64 Image (whose header
// gives its size, bss included) linked at linkBase.
func Wrap(img []byte, linkBase uint64) ([]byte, error) {
	if len(img) < 64 || binary.LittleEndian.Uint32(img[0x38:]) != armImageMagic {
		return nil, errors.New("image: not an arm64 Image (no ARM\\x64 magic)")
	}
	size := binary.LittleEndian.Uint64(img[16:])
	if size < uint64(len(img)) {
		size = uint64(len(img))
	}
	foot := (ImageOffset + size + Align - 1) &^ (Align - 1)
	out := make([]byte, foot)
	le := binary.LittleEndian

	// Reset page. Phase 1 starts no secondary core, so a core arriving here
	// parks: wfe; b .-4 in every slot. (Phase 2 puts the spin-table
	// reset code here: board/goboot smp.)
	for slot := 0; slot < 16; slot++ {
		o := slot * 0x80
		le.PutUint32(out[o:], insnWFE)
		le.PutUint32(out[o+4:], branch(o+4, o))
	}
	// Entry: over the headers to the Image.
	le.PutUint32(out[EntryOffset:], branch(EntryOffset, ImageOffset))
	h := out[LoadHdrOffset:]
	copy(h, LoadHdrMagic)
	le.PutUint32(h[8:], LoadHdrVersion)
	le.PutUint32(h[12:], 0) // no run_base support: GoBoot relocates itself
	le.PutUint64(h[16:], foot)
	le.PutUint64(h[24:], 0)
	g := out[BlockOffset:]
	copy(g, BlockMagic)
	le.PutUint32(g[8:], BlockVer)
	le.PutUint64(g[16:], ImageOffset)
	le.PutUint64(g[24:], size)
	le.PutUint64(g[32:], linkBase)
	copy(out[ImageOffset:], img)
	return out, nil
}

// Parse reads a raw image's headers: m1n1's or GoBoot's.
func Parse(b []byte) (*Info, error) {
	if len(b) < LoadHdrOffset+LoadHdrSize {
		return nil, fmt.Errorf("image: %d bytes, too short for a load header", len(b))
	}
	h := b[LoadHdrOffset:]
	if !bytes.Equal(h[:8], []byte(LoadHdrMagic)) {
		return nil, errors.New("image: no AURALOAD load header at 0x808 (an m1n1 build without it, or not a raw image)")
	}
	le := binary.LittleEndian
	if v := le.Uint32(h[8:]); v != LoadHdrVersion {
		return nil, fmt.Errorf("image: load header version %d", v)
	}
	in := &Info{Flags: le.Uint32(h[12:]), Footprint: le.Uint64(h[16:]), RunBase: le.Uint64(h[24:])}
	switch {
	case in.Footprint == 0 || in.Footprint%Align != 0:
		return nil, fmt.Errorf("image: footprint %#x not a multiple of 16 KB", in.Footprint)
	case in.RunBase != 0:
		return nil, fmt.Errorf("image: run_base %#x set in a file (only a loader's staged copy has one)", in.RunBase)
	}
	if len(b) >= BlockOffset+BlockSize && bytes.Equal(b[BlockOffset:BlockOffset+8], []byte(BlockMagic)) {
		g := b[BlockOffset:]
		if v := le.Uint32(g[8:]); v != BlockVer {
			return nil, fmt.Errorf("image: GoBoot block version %d", v)
		}
		in.GoBoot = true
		in.ImageOff, in.ImageSize, in.LinkBase = le.Uint64(g[16:]), le.Uint64(g[24:]), le.Uint64(g[32:])
		if err := in.checkGoBoot(b); err != nil {
			return nil, err
		}
	}
	return in, nil
}

func (in *Info) checkGoBoot(b []byte) error {
	le := binary.LittleEndian
	switch {
	case in.ImageOff != ImageOffset:
		return fmt.Errorf("image: Image at %#x, want %#x", in.ImageOff, ImageOffset)
	case in.ImageOff+in.ImageSize > in.Footprint:
		return fmt.Errorf("image: Image (%#x+%#x) runs past the footprint %#x", in.ImageOff, in.ImageSize, in.Footprint)
	case uint64(len(b)) < in.Footprint:
		return fmt.Errorf("image: file is %#x bytes, shorter than its footprint %#x", len(b), in.Footprint)
	case le.Uint32(b[ImageOffset+0x38:]) != armImageMagic:
		return errors.New("image: no arm64 Image at 0x4000")
	case le.Uint32(b[EntryOffset:]) != branch(EntryOffset, ImageOffset):
		return errors.New("image: entry at 0x800 doesn't branch to the Image")
	case in.LinkBase%0x1000 != 0:
		return fmt.Errorf("image: link address %#x not page aligned", in.LinkBase)
	}
	return nil
}

// Payloads is what follows the footprint: m1n1's payload area.
func (in *Info) Payloads(b []byte) []byte {
	if uint64(len(b)) <= in.Footprint {
		return nil
	}
	return b[in.Footprint:]
}

// String summarizes the image for `goboot -info`.
func (in *Info) String() string {
	kind := "m1n1 (AURALOAD)"
	if in.GoBoot {
		kind = "GoBoot"
	}
	s := fmt.Sprintf("%s raw image: entry 0x800, footprint %#x (payloads start there), flags %#x", kind, in.Footprint, in.Flags)
	if in.GoBoot {
		s += fmt.Sprintf("\n  Image at %#x, %#x bytes with bss, linked at %#x", in.ImageOff, in.ImageSize, in.LinkBase)
	}
	return s
}
