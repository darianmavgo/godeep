//go:build godeep && arm64 && goboot

package goboot

import (
	"errors"
	"fmt"
	"runtime"
	"runtime/godeep"
	"unsafe"

	"godeep/arch/arm64"
	"godeep/drivers/simplefb"
	"godeep/drivers/xnufb"
	"godeep/kernel/pgtable"
	"godeep/kernel/pstore"
	"godeep/pkg/goboot/bootargs"
)

// CPU is the boot core. Phase 1 runs on it alone (gomaxprocs 1: no
// godeep.Task); the others stay where iBoot left them.
var CPU = &arm64.CPU{TimerOffset: 1}

var (
	// written by earlyFault (early_arm64.s)
	faultESR, faultELR, faultFAR, faultDepth uint64

	earlyFB    simplefb.Early
	earlyStage int
	fmtX2R10   = []byte(simplefb.X2R10G10B10)
	fmtX8R8    = []byte(simplefb.X8R8G8B8)
	fmtR5G6B5  = []byte(simplefb.R5G6B5)

	console *simplefb.Console
	pt      pgtable.Builder
	pm      physMem
)

// defined in mmu_arm64.s and early_arm64.s
func read64(addr uint64) uint64
func write64(addr uint64, v uint64)
func fp_enable()
func mmu_switch(ttbr0 uint64)
func tlbi_all()
func earlyFault()
func read_esr() uint64
func read_far() uint64
func dcache_civac(addr uint64)
func park()

type physMem struct{}

func (*physMem) Read64(a uint64) uint64     { return read64(a) }
func (*physMem) Write64(a uint64, v uint64) { write64(a, v) }

const tableArena = 0x4000

// hwinit0 builds the real page tables. No heap yet: boot_args is read word
// by word from the entry code's copy (inside the early map).
//
//go:linkname hwinit0 runtime/godeep.Hwinit0
func hwinit0() {
	fp_enable()
	blog("\nhwinit0: ")
	physBase := read64(BOOTARGS_COPY + bootargs.OffPhysBase)
	memEnd := physBase + read64(BOOTARGS_COPY+bootargs.OffMemSize)
	fbBase := read64(BOOTARGS_COPY + bootargs.OffVideo)
	fbStride := read64(BOOTARGS_COPY + bootargs.OffVideo + 16)
	fbWidth := read64(BOOTARGS_COPY + bootargs.OffVideo + 24)
	fbHeight := read64(BOOTARGS_COPY + bootargs.OffVideo + 32)
	fbDepth := read64(BOOTARGS_COPY + bootargs.OffVideo + 40)
	fbEnd := fbBase + fbStride*fbHeight
	// Clean and invalidate BOOTARGS_COPY, LOADINFO, and BOOTLOG_* before
	// buildTables remaps [DMA_BASE, RAM_END) from Normal write-back
	// (entry_arm64.s) to Normal-NC: on Apple cores, a Normal-NC load hitting
	// a line resident in L1/L2 cache can fault or hang.
	for a := uint64(BOOTARGS_COPY); a < LOADINFO+0x1000; a += 64 {
		dcache_civac(a)
	}
	for a := uint64(BOOTLOG_PREV); a < RAM_END; a += 64 {
		dcache_civac(a)
	}
	ramStart, _ := runtime.MemRegion()
	textStart, _ := runtime.TextRegion()
	check("tables", buildTables(ramStart+tableArena, textStart&^0xfff, memEnd, fbBase, fbEnd, nil))
	initEarlyFB(fbBase, fbStride, fbWidth, fbHeight, fbDepth)
	markStage(1)
	blog("tables up\n")
}

// initEarlyFB sets up allocation-free stage marks and fault reporting on
// iBoot's framebuffer (already mapped Normal-NC by buildTables).
//
//go:nosplit
func initEarlyFB(base, stride, width, height, depth uint64) {
	if base == 0 || stride == 0 || width == 0 || height == 0 {
		return
	}
	var format []byte
	switch depth & 0xff {
	case 30:
		format = fmtX2R10
	case 32:
		format = fmtX8R8
	case 16:
		format = fmtR5G6B5
	default:
		return
	}
	pix := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(base))), stride*height)
	if s, ok := simplefb.NewEarly(pix, int(width), int(height), int(stride), format); ok {
		earlyFB = s
	}
}

//go:nosplit
func markStage(n int) {
	earlyStage = n
	earlyFB.Mark(n)
}

// buildTables lays out the whole map in [arena, arenaEnd) and switches to
// it. holes (sorted, page aligned, outside GoBoot's region) stay unmapped.
// No allocation: hwinit0 calls it before the heap exists.
func buildTables(arena, arenaEnd, memEnd, fbBase, fbEnd uint64, holes [][2]uint64) error {
	ramStart, ramEnd := runtime.MemRegion()
	_, textEnd := runtime.TextRegion()
	textEnd = (textEnd + 0xfff) &^ 0xfff
	// Apple M1 (t6000) faults at level 1 on 1 GB memory blocks in the EL2&0
	// regime (confirmed native 2026-12-11/13: PAR 0x803/0x903), so always
	// split memory to 2 MB blocks and 4 KB pages.
	pt = pgtable.Builder{Mem: &pm, ArenaNext: arena, ArenaEnd: arenaEnd, Limit: 1 << 41, SplitMemoryGB: true}
	tablesLo := arena
	if err := pt.Add(0, pgtable.NilGuard, pgtable.Unmapped); err != nil {
		return err
	}
	fbStart, fbStop := fbBase&^0xfff, (fbEnd+0xfff)&^0xfff
	hasFB := fbBase != 0 && fbEnd > fbBase && fbStop > fbStart
	if hasFB && fbStop <= DRAM_BASE && fbStart >= pgtable.NilGuard {
		if err := pt.Add(fbStart, fbStop, pgtable.NormalNC); err != nil {
			return err
		}
	}
	// iBoot's kernelcache, boot_args, the ADT, this image as loaded and its
	// payloads, the previous stage: all below GoBoot's region. Write-back,
	// as m1n1 maps RAM: the previous stage leaves lines of this memory in
	// the caches (its set/way clean doesn't reach them all), and on Apple
	// cores a Normal-NC load that meets such a line faults or resets the
	// machine. GoBoot's first ADT read faulted that way (screens/
	// IMG_2462.JPG, 2026-12-11), as godeep's NC loads of m1n1's spin table
	// (12-04) and UAT pages (12-01) did. What GoBoot writes here for the
	// next stage is cleaned before it jumps (Jump, Clean).
	if err := addRAM(DRAM_BASE, ramStart, holes); err != nil {
		return err
	}
	if err := pt.Add(ramStart, textEnd, pgtable.NormalExec); err != nil {
		return err
	}
	if err := pt.Add(textEnd, ramEnd, pgtable.Normal); err != nil {
		return err
	}
	if err := pt.Add(DMA_BASE, RAM_END, pgtable.NormalNC); err != nil {
		return err
	}
	// RAM above GoBoot's region (up to boot_args.mem_size in hwinit0, and up
	// to DRAM_BASE+mem_size_actual in Remap once MCC TZ carveouts are known,
	// matching m1n1's memory.c). iBoot's framebuffer sits in a carve-out above
	// mem_size and stays Normal-NC (no cleans needed); split Normal RAM around
	// it so iBoot carve-outs above the framebuffer (e.g. /chosen/boot-object-
	// manifests lpol/ibot) are mapped Normal write-back rather than falling
	// back to Device-nGnRnE (where unaligned memmove loads fault with DFSC=0x21).
	ramTop := memEnd &^ 0xfff
	switch {
	case hasFB && fbStart >= RAM_END && fbStart < ramTop:
		if fbStart > RAM_END {
			if err := addRAM(RAM_END, fbStart, holes); err != nil {
				return err
			}
		}
		if err := pt.Add(fbStart, fbStop, pgtable.NormalNC); err != nil {
			return err
		}
		if fbStop < ramTop {
			if err := addRAM(fbStop, ramTop, holes); err != nil {
				return err
			}
		}
	default:
		if ramTop > RAM_END {
			if err := addRAM(RAM_END, ramTop, holes); err != nil {
				return err
			}
		}
		if hasFB && fbStart >= max(RAM_END, ramTop) {
			if err := pt.Add(fbStart, fbStop, pgtable.NormalNC); err != nil {
				return err
			}
		}
	}
	root, err := pt.Build()
	if err != nil {
		return err
	}
	for a := tablesLo &^ 63; a < pt.ArenaNext; a += 64 {
		dcache_civac(a)
	}
	mmu_switch(root)
	tlbi_all()
	return nil
}

// addRAM maps [lo, hi) Normal write-back except the holes in it, which
// stay unmapped.
func addRAM(lo, hi uint64, holes [][2]uint64) error {
	for _, h := range holes {
		hs, he := h[0]&^0xfff, (h[1]+0xfff)&^0xfff
		if he <= lo || hs >= hi {
			continue
		}
		if hs > lo {
			if err := pt.Add(lo, hs, pgtable.Normal); err != nil {
				return err
			}
		}
		if err := pt.Add(max(hs, lo), min(he, hi), pgtable.Unmapped); err != nil {
			return err
		}
		lo = min(he, hi)
	}
	if lo < hi {
		return pt.Add(lo, hi, pgtable.Normal)
	}
	return nil
}

// Init (Hwinit1): vectors, caches, timers. Exit parks: there's nothing to
// return to, and iBoot's watchdog is off until GoBoot arms it.
//
//go:linkname Init runtime/godeep.Hwinit1
func Init() {
	CPU.Init()
	CPU.EnableCache()
	CPU.InitGenericTimers()
	godeep.Exit = func(int32) {
		if console == nil && earlyFB.Valid() {
			earlyFB.Fault(earlyStage, read_esr(), 0, read_far())
		}
		park()
	}
	markStage(2)
	blog("hwinit1: cpu, caches, timers\n")
}

//go:linkname nanotime runtime/godeep.Nanotime
func nanotime() int64 { return CPU.GetTime() }

//go:linkname printk runtime/godeep.Printk
func printk(c byte) {
	if console != nil {
		console.Write([]byte{c})
	}
}

// check: no console this early. Log the step and park; the next boot (or
// godeep, after a handover) shows GoBoot's previous boot log.
func check(what string, err error) {
	if err != nil {
		blog("FAILED: " + what + "\n")
		park()
	}
}

//go:nosplit
func logHalf(base uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(base))), pstore.BootLogSize)
}

// blog appends to this boot's log and writes it back to memory, so it
// survives a warm reset.
//
//go:nosplit
func blog(s string) {
	lo, hi := pstore.BootLogAppend(logHalf(BOOTLOG_CUR), s)
	for a := uint64(lo) &^ 63; a < uint64(hi); a += 64 {
		dcache_civac(BOOTLOG_CUR + a)
	}
	if console != nil {
		console.Write([]byte(s))
	}
}

//go:nosplit
func earlyFaultGo() {
	earlyFB.Fault(earlyStage, faultESR, faultELR, faultFAR)
	blog("early fault: esr ")
	blogHex(faultESR)
	blog(" elr ")
	blogHex(faultELR)
	blog(" far ")
	blogHex(faultFAR)
	blog("\n")
}

//go:nosplit
func blogHex(v uint64) {
	var b [18]byte
	b[0], b[1] = '0', 'x'
	for i := 0; i < 16; i++ {
		b[17-i] = "0123456789abcdef"[v&15]
		v >>= 4
	}
	blog(unsafe.String(&b[0], len(b)))
}

// --- what cmd/goboot uses ---

// Log appends a line to the boot log (and the console, once up).
func Log(s string) { blog(s) }

// BootLog is this boot's log so far and the previous boot's.
func BootLog() (cur, prev string) {
	c, _, _ := pstore.BootLogText(logHalf(BOOTLOG_CUR))
	p, _, _ := pstore.BootLogText(logHalf(BOOTLOG_PREV))
	return string(c), string(p)
}

// BootArgs is the entry code's copy of boot_args (bootargs.MaxSize bytes;
// bootargs.Parse decides how many are meaningful).
func BootArgs() []byte { return append([]byte(nil), Phys(BOOTARGS_COPY, bootargs.MaxSize)...) }

// Load is what the entry code recorded about how GoBoot started.
type Load struct {
	BootArgs uint64 // boot_args' address as passed in x0
	Image    uint64 // where the Image (image offset 0x4000) was loaded
	EL       int    // exception level at entry
	VHE      bool   // HCR_EL2.E2H read back as 1
}

// LoadInfo reads the entry code's record (LOADINFO).
func LoadInfo() Load {
	return Load{
		BootArgs: read64(LOADINFO),
		Image:    read64(LOADINFO + 8),
		EL:       int(read64(LOADINFO + 16)),
		VHE:      read64(LOADINFO+24) == 1,
	}
}

// Phys is physical memory [addr, addr+n): identity mapped (hwinit0, extended
// to full DRAM minus MCC TZ carveouts by Remap). RAM (write-back), GoBoot's
// region and the framebuffer (Normal-NC) are mapped as memory; anything else
// below 2 TB is Device. Memory written through Phys for the next stage must be
// cleaned (Clean) before Jump.
// Mapping says how the live page tables map addr, for diagnostics: the
// physical address, the attribute and the level of the leaf, or "unmapped".
func Mapping(addr uint64) string {
	pa, a, lvl, ok := pgtable.Walk(&pm, readTTBR(), addr)
	if !ok {
		return fmt.Sprintf("%#x unmapped (level %d)", addr, lvl)
	}
	names := [...]string{pgtable.Device: "Device", pgtable.Normal: "Normal", pgtable.NormalExec: "NormalExec", pgtable.Unmapped: "Unmapped", pgtable.NormalNC: "NormalNC"}
	return fmt.Sprintf("%#x -> %#x %s (level %d)", addr, pa, names[a], lvl)
}

func readTTBR() uint64 {
	ttbr, _, _, _ := readMMU()
	return ttbr & pgtable.OutputMask
}

func Phys(addr, n uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(addr))), n)
}

// StartConsole puts a text console on iBoot's framebuffer (boot_args video).
// From then on blog and the runtime print there too.
func StartConsole(v bootargs.Video, header string) (*simplefb.Console, error) {
	markStage(3)
	if v.Base == 0 {
		return nil, errors.New("goboot: no framebuffer in boot_args")
	}
	xv := xnufb.Video{Base: v.Base, RowBytes: int(v.Stride), Width: int(v.Width), Height: int(v.Height), Depth: uint32(v.Depth)}
	pix := Phys(v.Base, v.Stride*v.Height)
	x, err := xnufb.Open(pix, xv)
	if err != nil {
		return nil, err
	}
	var format simplefb.Format
	switch x.Enc.Depth {
	case 30:
		format = simplefb.X2R10G10B10
	case 32:
		format = simplefb.X8R8G8B8
	case 16:
		format = simplefb.R5G6B5
	default:
		return nil, errors.New("goboot: framebuffer depth not drawable")
	}
	fb := &simplefb.Framebuffer{Pix: pix, Width: x.Width, Height: x.Height, Stride: x.Stride, Format: format}
	fb.UseXNU(x.Enc)
	c, err := simplefb.NewConsole(fb, 0)
	if err != nil {
		return nil, err
	}
	c.SetHeader(header)
	screen = fb
	earlyFB = simplefb.Early{}
	cur, _ := BootLog()
	c.Write([]byte("boot log (this boot):\n" + cur))
	console = c
	arm64.FaultPanics = true // a fault in a goroutine panics it, not the machine
	return c, nil
}

var screen *simplefb.Framebuffer

// ShowLogo draws an RGBX image at the top right of the console, under the
// title bar (m1n1 centres it, but GoBoot's console has the whole screen).
func ShowLogo(w, h int, pix []byte) {
	if screen == nil {
		return
	}
	m := screen.Width / 64
	screen.BlitRGBX(screen.Width-w-m, 3*m, w, h, pix)
}

// Halt stops GoBoot: the screen keeps what it shows. Hold the power button.
func Halt() { park() }
