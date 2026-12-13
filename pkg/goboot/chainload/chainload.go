// Package chainload lays out the next boot stage the way m1n1 does
// (src/chainload.c chainload_image, aurora bc79acc): the image goes where
// this stage was loaded, its config lines (key=value\n) right after it, then
// 4 zero bytes, all padded to 16 KB; then a firmware block holding a copy of
// SEPFW and, 16 KB aligned after it, the new boot_args with
// top_of_kernel_data raised past everything. The ADT's
// /chosen/memory-map SEPFW entry is moved to the copy. The next stage is
// entered at base + 0x800 with x0 = the new boot_args.
//
// It is pure arithmetic and copying into a byte slice: the board writes the
// result to memory and jumps.
package chainload

import (
	"bytes"
	"errors"
	"fmt"
)

const (
	align       = 0x4000
	EntryOffset = 0x800
)

// In is what a chainload starts from.
type In struct {
	Base         uint64 // where this stage was loaded: the next one goes there
	PhysBase     uint64 // boot_args phys_base
	MemSize      uint64 // boot_args mem_size
	InheritedTop uint64 // boot_args top_of_kernel_data
	SEPFW        [2]uint64
	Image        []byte
	Vars         []string // "key=value", one line each
}

// Layout is where everything goes.
type Layout struct {
	ImageSize  uint64 // image + vars + 4 zero bytes, 16 KB aligned
	FWBase     uint64 // the firmware block: SEPFW copy at +0
	FWSize     uint64
	BootArgs   uint64 // new boot_args (FWBase + aligned SEPFW size)
	HighWater  uint64 // new top_of_kernel_data
	Entry      uint64
	NewSEPFW   [2]uint64
	Total      uint64 // bytes from Base that Build fills
	bootArgOff uint64
}

func up(v uint64) uint64 { return (v + align - 1) &^ (align - 1) }

// trimmedImage removes a trailing 4-byte zero end-of-payloads marker after a
// config line (e.g. boot=...\n\x00\x00\x00\x00 written by tools/m1n1boot) when
// stage 1 is appending config lines, so stage 2's payload walk reaches them
// before hitting the 4 zero bytes Build writes at the end.
func trimmedImage(img []byte, hasVars bool) []byte {
	if !hasVars {
		return img
	}
	trimmed := bytes.TrimRight(img, "\x00")
	if len(img)-len(trimmed) >= 4 && bytes.HasSuffix(trimmed, []byte{'\n'}) {
		return trimmed
	}
	return img
}

// Plan checks In and computes the layout. protect lists [lo, hi) ranges the
// result must stay clear of: GoBoot's own region and the ADT, which the next
// stage still reads where iBoot put it.
func Plan(in In, protect ...[2]uint64) (Layout, error) {
	var l Layout
	if len(in.Image) < EntryOffset+4 || in.Base%align != 0 {
		return l, errors.New("chainload: image too short or unaligned base")
	}
	if in.PhysBase > ^uint64(0)-in.MemSize {
		return l, errors.New("chainload: boot_args memory wraps")
	}
	ramEnd := in.PhysBase + in.MemSize
	if in.Base < in.PhysBase || in.Base >= ramEnd || in.InheritedTop > ramEnd {
		return l, fmt.Errorf("chainload: base %#x outside RAM %#x-%#x", in.Base, in.PhysBase, ramEnd)
	}
	img := trimmedImage(in.Image, len(in.Vars) > 0)
	size := uint64(len(img))
	for _, v := range in.Vars {
		size += uint64(len(v)) + 1
	}
	l.ImageSize = up(size + 4)
	s := in.SEPFW
	if s[1] == 0 || s[0] < in.PhysBase || s[0] > ramEnd || s[1] > ramEnd-s[0] {
		return l, fmt.Errorf("chainload: SEPFW %#x+%#x outside RAM", s[0], s[1])
	}
	l.bootArgOff = up(s[1])
	l.FWSize = l.bootArgOff + align
	l.FWBase = in.Base + l.ImageSize
	l.BootArgs = l.FWBase + l.bootArgOff
	l.Total = l.ImageSize + l.FWSize
	end := in.Base + l.Total
	if end > ramEnd {
		return l, errors.New("chainload: image and firmware block run past RAM")
	}
	for _, p := range protect {
		if p[1] > p[0] && in.Base < p[1] && end > p[0] {
			return l, fmt.Errorf("chainload: %#x-%#x overlaps protected memory %#x-%#x", in.Base, end, p[0], p[1])
		}
	}
	// SEPFW's current bytes may lie inside the new span: the caller reads
	// them into Build's sepfw argument before writing anything.
	l.HighWater = max(end, in.InheritedTop)
	l.Entry = in.Base + EntryOffset
	l.NewSEPFW = [2]uint64{l.FWBase, s[1]}
	return l, nil
}

// Build fills dst (Total bytes, to be written at Base) with the image, the
// vars, the SEPFW copy (sepfw: its current bytes, read before anything is
// written) and the new boot_args (encoded by the caller with HighWater).
func (l Layout) Build(dst []byte, in In, sepfw, bootArgs []byte) error {
	if uint64(len(dst)) < l.Total || uint64(len(sepfw)) != in.SEPFW[1] || uint64(len(bootArgs)) > align {
		return errors.New("chainload: Build buffers have the wrong size")
	}
	clear(dst[:l.Total])
	n := copy(dst, trimmedImage(in.Image, len(in.Vars) > 0))
	for _, v := range in.Vars {
		n += copy(dst[n:], v)
		dst[n] = '\n'
		n++
	}
	fw := dst[l.ImageSize:]
	copy(fw, sepfw)
	copy(fw[l.bootArgOff:], bootArgs)
	return nil
}
