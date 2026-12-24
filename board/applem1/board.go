//go:build godeep && arm64 && applem1

package applem1

import (
	"fmt"
	"godeep/kernel/entropy"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"

	"godeep/drivers/apple/cpufreq"
	"godeep/drivers/apple/wdt"
	"godeep/drivers/arm/pl011"
	"godeep/drivers/simplefb"
	"godeep/drivers/xnufb"
	"godeep/kernel"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/klog"
	"godeep/kernel/lastwords"
	"godeep/kernel/mmio"
	"godeep/kernel/pstore"
	"godeep/pkg/bootslot"
)

// set by cpuinit (entry_arm64.s). bootVHE: 1 when godeep.el2 kept the kernel
// at EL2 as a VHE host (HCR_EL2.E2H=1, TGE=1) instead of dropping to EL1.
var bootFDT, bootEL, bootE2H, bootVHE uint64

// Autorun is run by init at boot, alongside the desktop (kernel/autorun.go;
// shared with Parallels' godeep.native boots).
var Autorun = kernel.NativeAutorun

// Typeahead from the keyboard beyond this is dropped (counted in lsdev).
const keyBuffer = 256

var console *simplefb.Console

//go:linkname printk runtime/godeep.Printk
func printk(c byte) {
	lastwords.Put(c)
	if console != nil && !lastwords.Dying() { // a lock another core may hold
		console.Write([]byte{c})
	}
	if uartBase != 0 {
		uartPut(c)
	}
	pstoreRing.Load().WriteByte(c) // nil until NewBoard: no-op
}

// consoleTape is everything the console prints this boot, as UTF-8 text,
// up to klog.TapeSize: the boot screen keeps it off the screen, and logd
// writes it to GODEEPDATA's godeep/console.txt as soon as the disk is up.
// (The runtime's own prints, printk, stay out: they can come from inside
// a panic, where nothing may allocate; pstore keeps those.)
var consoleTape = klog.NewTape(klog.TapeSize)

// pstoreRing records the console and runtime output across resets.
var pstoreRing atomic.Pointer[pstore.Ring]

// NewBoard brings up the framebuffer console and describes the machine.
func NewBoard() kernel.Board {
	stage(StageRuntime)
	prevLog := prevBootLog()
	ring := pstore.Open(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(PSTORE_RING))), PSTORE_BASE+PSTORE_SIZE-PSTORE_RING))
	smplogRotate()
	pstoreRing.Store(ring)
	var root *fdt.Node
	info := []string{}
	if bootFDT != 0 {
		hdr := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(bootFDT))), 8)
		size := uint32(hdr[4])<<24 | uint32(hdr[5])<<16 | uint32(hdr[6])<<8 | uint32(hdr[7])
		r, err := fdt.Parse(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(bootFDT))), size))
		if err == nil {
			root = r
			blog("fdt: parsed\n")
		} else {
			blog("fdt: " + err.Error() + "\n")
		}
	}

	var out writer = discard{}
	var xfb *xnufb.FB
	if root != nil {
		if fb, x, err := framebuffer(root); err == nil {
			xfb = x
			if fbCacheable {
				fb.Flush = fbFlush(fb.Pix)
				if x != nil {
					x.Flush = fb.Flush
				}
			}
			if c, err := simplefb.NewConsole(fb, 0); err == nil {
				c.SetHeader(kernel.Header())
				// The boot screen (a logo and a progress bar) in place of
				// the text, unless godeep.verbose asks for the text.
				if root == nil || !bootArg(root, "godeep.verbose") {
					c.StartSplash()
				}
				// The boot log so far goes in the console's text (off
				// screen under the splash; blog writes there from now on)
				// and in the tape.
				early := "boot log (this boot):\n" + curBootLog()
				c.Write([]byte(early))
				consoleTape.Write([]byte(early))
				console, out = c, c
				line := fmt.Sprintf("framebuffer %dx%d %s", fb.Width, fb.Height, fb.Format)
				if x != nil {
					line += fmt.Sprintf(", xnufb depth %d", x.Enc.Depth)
				}
				info = append(info, line)
			} else {
				blog("console: " + err.Error() + "\n")
			}
		} else {
			blog("console: " + err.Error() + "\n")
		}
	}
	if console != nil {
		blog("console: up\n")
		// From now on a fault in a goroutine panics in it (its process
		// dies, the kernel stays: docs/os/UnderstandingGoRoutineFailure.md);
		// before, the fault screen (lateFault) was the only report.
		arm64.FaultPanics = true
	}

	if uartReady {
		out = tee{out, uartWriter{}}
	}
	out = tee{out, ring}
	out = tee{out, consoleTape}

	el := "EL1"
	if bootEL == 2 {
		el = "EL2, dropped to EL1"
		if bootE2H == 1 {
			el = "EL2 (VHE, E2H=1), dropped to EL1"
			if bootVHE == 1 {
				el = "EL2 (VHE, E2H=1), el2vhe: kernel stays at EL2 (TGE=1)"
			}
		}
	}
	model := "unknown model"
	nodes := 0
	// Seed crypto/rand before any driver or sshd: /chosen's seeds (m1n1,
	// from iBoot) plus CPU jitter.
	devices := []string{entropy.Seed(entropy.Chosen(root, mixSeed), CPU.Counter, mixSeed)}
	if root != nil {
		if m := root.Strings("model"); len(m) > 0 {
			model = m[0]
		}
		if ch := root.Find("/chosen"); ch != nil {
			var s1, s2 string
			if v := ch.Strings("asahi,m1n1-stage1-version"); len(v) > 0 {
				s1 = v[0]
			}
			if v := ch.Strings("asahi,m1n1-stage2-version"); len(v) > 0 {
				s2 = v[0]
			}
			if s1 != "" || s2 != "" {
				info = append(info, fmt.Sprintf("loader stage1=%s stage2=%s", s1, s2))
			}
		}
		nodes = len(fromFDT(root))
		devices = append(devices, checkMemory(root))
		devices = append(devices, heapInfo())
		bootRoot = root
		blog("smp: start\n")
		if smpDebug = bootArg(root, "godeep.smpdebug"); smpDebug {
			blog("smp: debug (monitor panel on screen, watchdog off)\n")
			startWatch()
		}
		smpDefault(root)
		blog("smp: " + SMPInfo() + "\n")
		devices = append(devices, SMPInfo())
	} else {
		devices = append(devices, "no device tree from the boot loader")
	}

	// One input stream: the keyboard driver's bytes (and or the serial
	// port's). Never closed.
	in := make(chan byte, keyBuffer)

	shutdown := make(chan struct{}, 1)
	b := kernel.Board{
		Info: fmt.Sprintf("board: %s; entered at %s; %d devices from the device tree; %s; %s",
			model, el, nodes, joinInfo(info), joinInfo(devices)),
		Console:  kernel.Console{In: in, Out: out, Echo: true},
		Shutdown: shutdown,
		Autorun:  Autorun,
		Desktop:  kernel.NativeDesktop,
		BootSlot: string(bootslot.BootSlotFromArgs(fdt.Bootargs(root))),
		// What the console prints, for godeep/console.txt.
		ConsoleLog: consoleTape,
		NetWait:    -1, // until a USB Ethernet adapter is plugged in
		// The kernel log goes to godeep/log.txt on GODEEPDATA (once
		// ssdWrites is on), or on any USB stick formatted FAT32 with that label.
		LogLabel: "GODEEPDATA",
		// After halt has stopped every driver (the SSD shut its firmware
		// down): godeep.Exit powers off through the SMC, or keeps the screen.
		PowerOff: func() { os.Exit(0) },
		Pstore:   ring,
		Debug: kernel.DebugConfig{
			Enabled: root == nil || !bootArg(root, "godeep.nodebug"),
			Host:    fdt.ArgValue(fdt.Bootargs(root), "godeep.debughost"),
			Label:   "GODEEPDATA",
		},
	}
	b.SelfRestart = selfRestart(fdt.Bootargs(root))
	b.ResetNow = func() {
		if w := watchdog.Load(); w != nil {
			w.Reboot()
		}
	}
	if console != nil && console.Splashing() {
		b.Splash = console
		console.Progress(0.05, "Waking the gopher")
	}
	if console != nil && !uartReady {
		b.Console.Size = console.Size // the screen is the only terminal
	}
	if console != nil {
		// The trackpad (and any mouse) drives the console while it is showing:
		// pointer, two-finger scroll, click-drag to select, right click pastes
		// the selection as typed input. The desktop owns the pointer until then.
		b.Console.Input = &simplefb.Mouse{C: console, Paste: simplefb.PasteTo(in)}
	}
	b.DMA = dma.New(dma.Region{
		Base: DMA_BASE + FDT_RESERVE,
		Mem:  unsafe.Slice((*byte)(unsafe.Pointer(uintptr(DMA_BASE+FDT_RESERVE))), DMA_SIZE-FDT_RESERVE-PSTORE_SIZE),
	})
	if root != nil {
		b.DeviceTree = root
		b.Devices = fromFDT(root)
		if kbd, ok := keyboard(root, in); ok {
			b.Devices = withNode(b.Devices, kbd)
		}
		b.Devices = append(b.Devices, configureNodes(root, b.Devices, in, shutdown)...)
		if held := heldNames(); len(held) > 0 { // off until `enable NAME` (features.go)
			b.Devices = slices.DeleteFunc(b.Devices, func(n dev.Node) bool { return held[n.Name] })
		}
		if bootArg(root, safeArg) { // safe mode: safemode.go
			var off []dev.Node
			b.Devices, off = safeSplit(b.Devices)
			holdSafe(off)
			b.Info += fmt.Sprintf("; SAFE MODE (godeep.safe): screen, keyboard, USB-C networking; %d devices off (enable lists them)", len(off))
			blog("board: safe mode\n")
		}
		if bootArg(root, "godeep.selftest") {
			b.Autorun = kernel.NativeSelftestAutorun
			b.Info += "; BOOT SELFTEST (godeep.selftest)"
			blog("board: boot selftest enabled\n")
		}
		if bootArg(root, smpProbeArg) { // smpprobe.go
			b.Autorun = SMPProbeAutorun
			b.Info += "; SMP PROBE (" + smpProbeArg + "): probe smp, selftest SMP, then reboot"
			blog("board: smp probe\n")
		}
		if chains, note := kernel.HWTestAutorun(fdt.Bootargs(root)); chains != nil { // kernel/hwtest.go
			b.Autorun = chains
			b.Info += "; " + note
			blog("board: unattended test\n")
		} else {
			wdt.New(mmio.Window{Base: wdtBase}).Stop() // the entry code's, for test boots only
		}
		b.Devices = append(b.Devices, dev.Node{Name: "cpufreq", Compatible: cpufreq.Compatible, Config: cpufreqConfig(root)})
		if v := fdt.ArgValue(fdt.Bootargs(root), onlyArg); v != "" { // only.go
			var off []dev.Node
			b.Devices, off = onlySplit(b.Devices, append(strings.Split(v, ","), cpufreq.Compatible))
			b.Info += fmt.Sprintf("; ONLY %s: %d devices off", v, len(off))
		}
		var irqInfo string
		b.IRQ, irqInfo = interrupts(root, prevLog)
		b.Info += "; " + irqInfo
		for i := range b.Devices {
			if b.Devices[i].Compatible == pl011.Compatible {
				b.Devices[i].Config = (chan<- byte)(in) // serial input
			}
		}
	}
	b.Devices = append(b.Devices, dev.Node{Name: "idle", Compatible: idleCompatible},
		dev.Node{Name: "smp", Compatible: smpWatchCompatible},
		dev.Node{Name: "features", Compatible: featuresCompatible})
	if console != nil {
		b.Devices = append(b.Devices, dev.Node{Name: "fbcon", Compatible: simplefb.DeviceCompatible, Config: console})
	}
	if xfb != nil {
		// the display programs draw on (desktop, silicon); the console
		// pauses while one of them holds the screen
		scr := &xnufb.Screen{FB: xfb}
		if console != nil {
			scr.Console = console
		}
		b.Devices = append(b.Devices, dev.Node{Name: "xnufb", Compatible: xnufb.Compatible, Config: scr})
	}
	blog("board: ")
	blogDec(uint64(len(b.Devices)))
	blog(" devices, starting the kernel\n")
	b.BootLog, b.PrevBootLog = curBootLog(), prevLog
	return b
}

type writer interface{ Write([]byte) (int, error) }

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// tee writes to the framebuffer console and the serial mirror.
type tee struct{ a, b writer }

func (t tee) Write(p []byte) (int, error) {
	t.b.Write(p)
	return t.a.Write(p)
}

type uartWriter struct{}

func (uartWriter) Write(p []byte) (int, error) {
	for _, c := range p {
		uartPut(c)
	}
	return len(p), nil
}

func joinInfo(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += "; "
		}
		out += x
	}
	return out
}
