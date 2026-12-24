//go:build godeep && arm64 && !applem1

package virt

import (
	"fmt"
	"godeep/kernel/entropy"
	"io"
	mbits "math/bits"
	"os"
	"os/signal"
	"runtime/godeep"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"
	"godeep/arch/arm64/gic"

	"godeep/drivers/simplefb"
	"godeep/drivers/xnufb"
	"godeep/kernel"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/pstore"
)

// gicController adapts arch/arm64's GICv3 driver to irq.Controller.
//
// Disable does NOT use GIC.DisableInterrupt: it writes GICD_ICENABLER
// with a read-modify-write, and since that register is write-1-to-clear and
// reads back every enabled interrupt in the bank, disabling one line disables
// all its neighbours (masking the UART silently disabled the power button).
// Writing only the line's bit is the correct use of the register.
// Enable doesn't use the gic package either: its read-modify-write of ISENABLER can
// write back the enable bit of a line the IRQ exception (irqTop) masked in
// between, on this core or another.
type gicController struct{}

const (
	gicdIGROUPR   = 0x080
	gicdISENABLER = 0x100
	gicdICENABLER = 0x180
	gicdIROUTER   = 0x6000
	gicrSGIBase   = 0x10000
)

func (gicController) Enable(id int) {
	bank, bit := uint64(id/32), uint32(1)<<(id%32)
	if id < gic.FirstSPI {
		w32(GICR_BASE+gicrSGIBase+gicdISENABLER+4*bank, bit)
		return
	}
	// route to the boot core, Group 0 (as GIC.Init configures the
	// CPU interface); then set only this line's enable bit
	w64(GICD_BASE+gicdIROUTER+8*uint64(id), bootMPIDR)
	gicMu.Lock()
	w32(GICD_BASE+gicdIGROUPR+4*bank, r32(GICD_BASE+gicdIGROUPR+4*bank)&^bit)
	gicMu.Unlock()
	w32(GICD_BASE+gicdISENABLER+4*bank, bit)
}

// gicMu serializes read-modify-writes of the group registers (nothing in an
// exception touches them).
var gicMu sync.Mutex

func (gicController) Disable(id int) {
	bank, bit := uint64(id/32), uint32(1)<<(id%32)
	if id < gic.FirstSPI { // SGIs/PPIs live in this CPU's redistributor
		w32(GICR_BASE+gicrSGIBase+gicdICENABLER+4*bank, bit)
	} else {
		w32(GICD_BASE+gicdICENABLER+4*bank, bit)
	}
}

// Bridge is the interrupt bridge for this board.
var Bridge = irq.NewBridge(gicController{})

// serviceInterrupts is the "irq" kernel thread. The IRQ exception itself
// (irqTop, on the core the GIC routed the interrupt to) acknowledges it,
// masks the line and records it; this goroutine, on whichever core it runs,
// hands each recorded line to the bridge, which signals its driver. The
// driver's line.Done() unmasks the line again.
func serviceInterrupts() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, arm64.IRQ_SIGNAL)
	for {
		for i := range pendingIRQ {
			bits := atomic.SwapUint32(&pendingIRQ[i], 0)
			for bits != 0 {
				b := mbits.TrailingZeros32(bits)
				bits &^= 1 << b
				Bridge.Dispatch(32*i + b)
			}
		}
		<-c
	}
}

// shutdown is closed by the power-button driver.
var shutdown = make(chan struct{})

// NewBoard returns the arm64 virt board (Parallels Desktop).
func NewBoard() kernel.Board {
	proc.Kthread("irq", serviceInterrupts)
	// Interrupts are acknowledged in the exception (irqTop) on per-core IRQ
	// stacks, so all cores keep IRQs unmasked for wake SGIs, preemption SGIs,
	// and active timer ticks (timeslice preemption + CPU profiling).
	godeep.SetProfiler = setProfiler
	arm64.IRQHandlerFlags = irqTop
	irqReady.Store(true)
	armTick(int(coreIndex(affinity(read_mpidr()))))
	CPU.EnableInterrupts()
	// godeep.native (make parallels BOOTARGS=godeep.native): boot like the Mac: one core
	// until `enable smp` (or godeep.smp), the Mac's autorun and desktop.
	args := bootargs()
	// godeep.macsched: schedule like the Mac, which has no timer
	// interrupt yet: no tick preemption and no preemption IPI; idle cores
	// run godeep.Retake about every millisecond (as the Mac's WFE event
	// stream makes them) and GOEXPERIMENT=preemptibleloops does the rest.
	// So the Mac's SMP scheduling can be tested here, with ssh and logs.
	macSched = fdt.HasArg(args, "godeep.macsched")
	native := fdt.HasArg(args, "godeep.native")
	if native && !fdt.HasArg(args, "godeep.smp") {
		smpOff()
	} else {
		startSMP()
	}
	var autorun [][]string
	desktop := ""
	if native {
		autorun = kernel.NativeAutorun // run by init alongside the desktop
		desktop = kernel.NativeDesktop
	}
	nodes, root, source := devices()
	// Seed crypto/rand before any driver or sshd: /chosen/rng-seed (mkdtb
	// writes 64 bytes from the Mac's crypto/rand) plus CPU jitter.
	entropyNote := entropy.Seed(entropy.Chosen(root, mixSeed), CPU.Counter, mixSeed)
	noteVirtio(nodes)
	for _, n := range nodes {
		if n.Compatible == "arm,pl011" && len(n.Reg) > 0 && uintptr(n.Reg[0].Base) == UART0.Base && len(n.IRQ) > 0 {
			uart0IRQ = n.IRQ[0]
		}
	}
	// The first FDT_RESERVE bytes hold the boot device tree (entry_arm64.s).
	alloc := dma.New(dma.Region{
		Base: DMA_BASE + FDT_RESERVE,
		Mem:  unsafe.Slice((*byte)(unsafe.Pointer(uintptr(DMA_BASE+FDT_RESERVE))), DMA_SIZE-FDT_RESERVE-PSTORE_SIZE),
	})
	ring := pstore.Open(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(PSTORE_BASE))), PSTORE_SIZE))
	pstoreRing.Store(ring) // runtime output (printk) from now on
	totalMB := (DMA_BASE + DMA_SIZE - DRAM_BASE) >> 20
	info := fmt.Sprintf("%s; %s; %.1f GB RAM (%.2f GB heap, %d MB JIT)",
		BootInfo(source), SMPInfo(), float64(totalMB)/1024, float64(ramSize)/(1<<30), EXEC_SIZE>>20)
	nodes = append(nodes, dev.Node{Name: "cpus", Compatible: "godeep,cpus"},
		dev.Node{Name: "features", Compatible: featuresCompatible})
	info += "; " + entropyNote
	if native {
		info += "; native mode (godeep.native)"
	}
	if args != "" {
		info += "; bootargs: " + args
	}
	con := NewConsole(Bridge)
	if fb, xfb, note := framebuffer(nodes, alloc); fb != nil {
		// Text goes to both the framebuffer and the UART; the USB mouse
		// drives the framebuffer console (pointer, scrollback, select/paste).
		con.Out = tee{fb, con.Out}
		con.Input = &simplefb.Mouse{C: fb, Paste: simplefb.PasteTo(consoleIn)}
		nodes = append(nodes, dev.Node{Name: "fbcon", Compatible: simplefb.DeviceCompatible, Config: fb})
		if xfb != nil {
			nodes = append(nodes, dev.Node{Name: "xnufb", Compatible: xnufb.Compatible, Config: xfb})
		}
		info += "; " + note
	} else if note != "" {
		info += "; " + note
	}
	con.Out = tee{ring, con.Out}
	// Everything the console prints, as UTF-8 text, for godeep/console.txt
	// (as on the Mac; Parallels has no boot screen: its console is
	// mirrored to virtio-gpu).
	tape := klog.NewTape(klog.TapeSize)
	con.Out = tee{tape, con.Out}
	return kernel.Board{
		Info:       info,
		Console:    con,
		Shutdown:   shutdown,
		PowerOff:   psciPowerOff,
		IRQ:        Bridge,
		DMA:        alloc,
		Devices:    nodes,
		DeviceTree: root,
		LogLabel:   "GODEEPDATA", // like the Mac: a disk with that FAT32 label gets the log
		Pstore:     ring,
		KexecCheck: kexecCheck,
		Kexec:      kexec,
		NoNet:      fdt.HasArg(args, "godeep.nonet"),
		Debug:      debugConfig(args),
		Autorun:    autorun,
		Desktop:    desktop,
		ConsoleLog: tape,
	}
}

func debugConfig(args string) kernel.DebugConfig {
	if fdt.HasArg(args, "godeep.nodebug") {
		return kernel.DebugConfig{}
	}
	host := "10.211.55.2:5642"
	for _, f := range strings.Fields(args) {
		if v, ok := strings.CutPrefix(f, "godeep.debug="); ok && v != "" {
			host = v
		}
	}
	return kernel.DebugConfig{Enabled: true, Host: host, Label: "GODEEPDATA"}
}

// Default framebuffer size.
const fbWidth, fbHeight = 1280, 800

// framebuffer sets up a console on the firmware framebuffer, through
// the fw_cfg device in the tree. No ramfb: nil and no note.
// The XNU framebuffer is the same pixels, stored the way XNU's boot
// console stores them, when the format is one it has a depth for.
func framebuffer(nodes []dev.Node, a *dma.Allocator) (*simplefb.Console, *xnufb.FB, string) {
	if hasFB { // the loader's (Parallels: UEFI GOP), mapped by hwinit0
		f := earlyFB
		sfb := &simplefb.Framebuffer{
			Pix:    unsafe.Slice((*byte)(unsafe.Pointer(uintptr(f.Base))), f.Size),
			Width:  int(f.Width),
			Height: int(f.Height),
			Stride: int(f.Stride),
			Format: simplefb.Format(f.Format),
		}
		var xfb *xnufb.FB
		note := fmt.Sprintf("framebuffer %dx%d %s console", f.Width, f.Height, f.Format)
		if depth, ok := xnufb.DepthOf(string(f.Format)); ok {
			x, err := xnufb.Open(sfb.Pix, xnufb.Video{
				Base: f.Base, RowBytes: int(f.Stride), Width: int(f.Width), Height: int(f.Height),
				Depth: xnufb.Pack(depth, 0, 0, 1),
			})
			if err != nil {
				return nil, nil, "framebuffer: " + err.Error()
			}
			sfb.UseXNU(x.Enc)
			xfb = x
			note += fmt.Sprintf(", xnufb depth %d", x.Enc.Depth)
		}
		c, err := simplefb.NewConsole(sfb, 0)
		if err != nil {
			return nil, nil, "framebuffer: " + err.Error()
		}
		c.SetHeader(kernel.Header())
		return c, xfb, note
	}
	return nil, nil, ""
}

// pstoreRing gets the runtime's output too (printk: panics, throws).
var pstoreRing atomic.Pointer[pstore.Ring]

// tee writes the console to the framebuffer and the UART.
type tee struct{ fb, uart io.Writer }

func (t tee) Write(p []byte) (int, error) {
	t.fb.Write(p)
	return t.uart.Write(p)
}
