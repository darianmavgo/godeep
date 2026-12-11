// Package bootargs decodes iBoot's boot_args, the structure iBoot passes in
// x0 to the kernelcache it starts (XNU, or GoBoot/m1n1 standing in for it),
// and that m1n1 and GoBoot pass on to the next stage they chainload.
//
// Ported from m1n1 (src/xnuboot.h, src/startup.c). Layout, little-endian,
// with C alignment:
//
//	0    u16 revision          2  u16 version
//	8    u64 virt_base         16 u64 phys_base
//	24   u64 mem_size          32 u64 top_of_kernel_data
//	40   boot_video {base, display, stride, width, height, depth} 6 x u64
//	88   u32 machine_type
//	96   u64 devtree           (a virtual address: - virt_base + phys_base)
//	104  u32 devtree_size
//	112  cmdline[256|608|1024] (revision 1|2|3), then u64 boot_flags,
//	     u64 mem_size_actual
//
// The revision field doesn't always pick the layout: iBoot before 5540
// (iOS 13) used the revision 1 layout whatever it said, so callers that know
// the firmware version pass it to Parse (m1n1's dump_boot_args does this
// with /chosen/firmware-version).
package bootargs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Field offsets (m1n1 start.S: BOOTARGS_PHYS_BASE 16, BOOTARGS_MEM_SIZE 24,
// BOOTARGS_TOP_OF_KDATA 32; board/goboot's entry reads the same three).
const (
	OffRevision    = 0
	OffVersion     = 2
	OffVirtBase    = 8
	OffPhysBase    = 16
	OffMemSize     = 24
	OffTopOfKData  = 32
	OffVideo       = 40
	OffMachineType = 88
	OffDevtree     = 96
	OffDevtreeSize = 104
	OffCmdline     = 112
)

// Command line lengths per revision (xnuboot.h CMDLINE_LENGTH_RV*).
var cmdlineLen = map[int]int{1: 256, 2: 608, 3: 1024}

// Size is the size of a revision's structure.
func Size(revision int) int {
	n, ok := cmdlineLen[revision]
	if !ok {
		return 0
	}
	return OffCmdline + n + 16
}

// MaxSize is the largest structure (revision 3): read this many bytes at
// x0 and let Parse decide.
const MaxSize = OffCmdline + 1024 + 16

// Video is struct boot_video: the framebuffer iBoot left on the panel.
// Depth's low byte is bits per pixel; the rest is packed rotation and scale
// (drivers/xnufb Decode).
type Video struct {
	Base, Display, Stride, Width, Height, Depth uint64
}

// Args is a decoded boot_args.
type Args struct {
	Revision, Version uint16
	Layout            int // the cmdline layout used: 1, 2 or 3
	VirtBase          uint64
	PhysBase          uint64
	MemSize           uint64
	TopOfKernelData   uint64
	Video             Video
	MachineType       uint32
	Devtree           uint64 // virtual address, as iBoot wrote it
	DevtreeSize       uint32
	Cmdline           string
	BootFlags         uint64
	MemSizeActual     uint64
}

// iBoot 5540 (iOS 13) is the first that honours the revision field.
const ibootLayoutV1Max = 5539

// Parse decodes b, the bytes at boot_args. firmware is /chosen's
// firmware-version from the ADT ("iBoot-7429.61.2"), or "" if not known
// yet; it only matters for iBoot older than 5540.
func Parse(b []byte, firmware string) (*Args, error) {
	if len(b) < OffCmdline {
		return nil, fmt.Errorf("bootargs: %d bytes, want at least %d", len(b), OffCmdline)
	}
	le := binary.LittleEndian
	a := &Args{
		Revision:        le.Uint16(b[OffRevision:]),
		Version:         le.Uint16(b[OffVersion:]),
		VirtBase:        le.Uint64(b[OffVirtBase:]),
		PhysBase:        le.Uint64(b[OffPhysBase:]),
		MemSize:         le.Uint64(b[OffMemSize:]),
		TopOfKernelData: le.Uint64(b[OffTopOfKData:]),
		MachineType:     le.Uint32(b[OffMachineType:]),
		Devtree:         le.Uint64(b[OffDevtree:]),
		DevtreeSize:     le.Uint32(b[OffDevtreeSize:]),
	}
	v := b[OffVideo:]
	a.Video = Video{le.Uint64(v), le.Uint64(v[8:]), le.Uint64(v[16:]), le.Uint64(v[24:]), le.Uint64(v[32:]), le.Uint64(v[40:])}

	a.Layout = int(a.Revision)
	if major, ok := ibootMajor(firmware); ok && major <= ibootLayoutV1Max {
		a.Layout = 1
	}
	n, ok := cmdlineLen[a.Layout]
	if !ok {
		return nil, fmt.Errorf("bootargs: unsupported revision %d", a.Revision)
	}
	if len(b) < Size(a.Layout) {
		return nil, fmt.Errorf("bootargs: revision %d needs %d bytes, have %d", a.Layout, Size(a.Layout), len(b))
	}
	cl := b[OffCmdline : OffCmdline+n]
	if i := bytes.IndexByte(cl, 0); i >= 0 {
		cl = cl[:i]
	}
	a.Cmdline = string(cl)
	a.BootFlags = le.Uint64(b[OffCmdline+n:])
	a.MemSizeActual = le.Uint64(b[OffCmdline+n+8:])
	return a, a.Check()
}

// Check reports values no real iBoot hands over: an empty RAM range, a
// kernel data top outside it, or a device tree outside it.
func (a *Args) Check() error {
	end := a.PhysBase + a.MemSize
	switch {
	case a.MemSize == 0 || end < a.PhysBase:
		return fmt.Errorf("bootargs: RAM range %#x+%#x", a.PhysBase, a.MemSize)
	case a.TopOfKernelData < a.PhysBase || a.TopOfKernelData > end:
		return fmt.Errorf("bootargs: top_of_kernel_data %#x outside RAM %#x-%#x", a.TopOfKernelData, a.PhysBase, end)
	}
	if a.DevtreeSize != 0 {
		p, err := a.DevtreePhys()
		if err != nil {
			return err
		}
		if p < a.PhysBase || p+uint64(a.DevtreeSize) > end {
			return fmt.Errorf("bootargs: device tree %#x+%#x outside RAM", p, a.DevtreeSize)
		}
	}
	return nil
}

// DevtreePhys is the ADT's physical address (startup.c: devtree - virt_base
// + phys_base).
func (a *Args) DevtreePhys() (uint64, error) {
	if a.Devtree < a.VirtBase {
		return 0, errors.New("bootargs: device tree below virt_base")
	}
	return a.Devtree - a.VirtBase + a.PhysBase, nil
}

// End is the end of the RAM iBoot handed over.
func (a *Args) End() uint64 { return a.PhysBase + a.MemSize }

// Encode writes a back in its layout, for handing to the next stage
// (chainload.c copies cur_boot_args and moves top_of_kernel_data).
func (a *Args) Encode() []byte {
	layout := a.Layout
	if layout == 0 {
		layout = int(a.Revision)
	}
	n := cmdlineLen[layout]
	b := make([]byte, Size(layout))
	le := binary.LittleEndian
	le.PutUint16(b[OffRevision:], a.Revision)
	le.PutUint16(b[OffVersion:], a.Version)
	le.PutUint64(b[OffVirtBase:], a.VirtBase)
	le.PutUint64(b[OffPhysBase:], a.PhysBase)
	le.PutUint64(b[OffMemSize:], a.MemSize)
	le.PutUint64(b[OffTopOfKData:], a.TopOfKernelData)
	v := []uint64{a.Video.Base, a.Video.Display, a.Video.Stride, a.Video.Width, a.Video.Height, a.Video.Depth}
	for i, x := range v {
		le.PutUint64(b[OffVideo+8*i:], x)
	}
	le.PutUint32(b[OffMachineType:], a.MachineType)
	le.PutUint64(b[OffDevtree:], a.Devtree)
	le.PutUint32(b[OffDevtreeSize:], a.DevtreeSize)
	copy(b[OffCmdline:OffCmdline+n-1], a.Cmdline)
	le.PutUint64(b[OffCmdline+n:], a.BootFlags)
	le.PutUint64(b[OffCmdline+n+8:], a.MemSizeActual)
	return b
}

// String is the summary m1n1 prints at startup (dump_boot_args).
func (a *Args) String() string {
	var s strings.Builder
	fmt.Fprintf(&s, "  revision:     %d (layout %d)\n", a.Revision, a.Layout)
	fmt.Fprintf(&s, "  version:      %d\n", a.Version)
	fmt.Fprintf(&s, "  virt_base:    %#x\n", a.VirtBase)
	fmt.Fprintf(&s, "  phys_base:    %#x\n", a.PhysBase)
	fmt.Fprintf(&s, "  mem_size:     %#x\n", a.MemSize)
	fmt.Fprintf(&s, "  top_of_kdata: %#x\n", a.TopOfKernelData)
	fmt.Fprintf(&s, "  video:        base %#x stride %#x %dx%d depth %dbpp density %d\n",
		a.Video.Base, a.Video.Stride, a.Video.Width, a.Video.Height, a.Video.Depth&0xff, a.Video.Depth>>16)
	fmt.Fprintf(&s, "  machine_type: %d\n", a.MachineType)
	fmt.Fprintf(&s, "  devtree:      %#x size %#x\n", a.Devtree, a.DevtreeSize)
	fmt.Fprintf(&s, "  cmdline:      %s\n", a.Cmdline)
	fmt.Fprintf(&s, "  boot_flags:   %#x\n", a.BootFlags)
	fmt.Fprintf(&s, "  mem_size_act: %#x\n", a.MemSizeActual)
	return s.String()
}

// ibootMajor is the first number of "iBoot-7429.61.2" (m1n1
// firmware_parse_version).
func ibootMajor(fw string) (int, bool) {
	fw, ok := strings.CutPrefix(fw, "iBoot-")
	if !ok {
		return 0, false
	}
	if i := strings.IndexByte(fw, '.'); i >= 0 {
		fw = fw[:i]
	}
	n, err := strconv.Atoi(fw)
	return n, err == nil
}
