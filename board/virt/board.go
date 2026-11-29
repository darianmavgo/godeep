//go:build godeep && arm64 && !applem1

package virt

import (
	"fmt"
	"io"
	mbits "math/bits"
	"os"
	"os/signal"
	"runtime/godeep"
	"sync"
	"sync/atomic"
	"unsafe"

	"godeep/arch/arm64"
	"godeep/arch/arm64/gic"

	"godeep/drivers/qemu/fwcfg"
	"godeep/drivers/simplefb"
	"godeep/kernel"
	"godeep/kernel/dev"
	"godeep/kernel/dma"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	kmmio "godeep/kernel/mmio"
	"godeep/kernel/proc"
	"godeep/kernel/pstore"
)

// gicController adapts TamaGo's GICv3 driver to irq.Controller.
//
// Disable does NOT use GIC.DisableInterrupt: TamaGo writes GICD_ICENABLER
// with a read-modify-write, and since that register is write-1-to-clear and
// reads back every enabled interrupt in the bank, disabling one line disables
// all its neighbours (masking the UART silently disabled the power button).
// Writing only the line's bit is the correct use of the register.
// Enable doesn't use TamaGo either: its read-modify-write of ISENABLER can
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
	// route to the boot core, Group 0 (as TamaGo's GIC.Init configures the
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

// NewBoard returns the QEMU virt board.
func NewBoard() kernel.Board {
	proc.Kthread("irq", serviceInterrupts)
	// Interrupts are acknowledged in the exception (irqTop) on per-core IRQ
	// stacks, so all cores keep IRQs unmasked for wake SGIs, preemption SGIs,
	// and active timer ticks (timeslice preemption + CPU profiling).
	godeep.SetProfiler = setProfiler
	arm64.IRQHandlerFlags = irqTop
	irqReady.Store(true)
	armTick()
	CPU.EnableInterrupts()
	// godeep.native (make parallelsnative): boot like the Mac: one core
	// until `enable smp` (or godeep.smp), the Mac's autorun and desktop.
	args := bootargs()
	native := fdt.HasArg(args, "godeep.native")
	if native && !fdt.HasArg(args, "godeep.smp") {
		smpOff()
	} else {
		startSMP()
	}
	if native {
		autorun := kernel.NativeAutorun
		if !fdt.HasArg(args, "godeep.nodesktop") {
			autorun += kernel.DesktopAutorun
		}
		for i := 0; i < len(autorun); i++ {
			consoleIn <- autorun[i] // before the console reads it: 256 bytes of room
		}
	}
	nodes, root, source := devices()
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
	if native {
		info += "; native mode (godeep.native)"
	}
	if args != "" {
		info += "; bootargs: " + args
	}
	con := NewConsole(Bridge)
	if fb, note := framebuffer(nodes, alloc); fb != nil {
		// Text goes to both the framebuffer and the UART; the USB mouse
		// drives the framebuffer console (pointer, scrollback, select/paste).
		con.Out = tee{fb, con.Out}
		con.Input = &simplefb.Mouse{C: fb, Paste: simplefb.PasteTo(consoleIn)}
		nodes = append(nodes, dev.Node{Name: "fbcon", Compatible: simplefb.DeviceCompatible, Config: fb})
		info += "; " + note
	} else if note != "" {
		info += "; " + note
	}
	con.Out = tee{ring, con.Out}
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
	}
}

// Framebuffer size for QEMU's ramfb.
const fbWidth, fbHeight = 1280, 800

// framebuffer sets up a console on QEMU's ramfb (-device ramfb), through
// the fw_cfg device in the tree. No ramfb: nil and no note.
func framebuffer(nodes []dev.Node, a *dma.Allocator) (*simplefb.Console, string) {
	if hasFB { // the loader's (Parallels: UEFI GOP), mapped by hwinit0
		f := earlyFB
		c, err := simplefb.NewConsole(&simplefb.Framebuffer{
			Pix:   unsafe.Slice((*byte)(unsafe.Pointer(uintptr(f.Base))), f.Size),
			Width: int(f.Width), Height: int(f.Height), Stride: int(f.Stride), Format: simplefb.Format(f.Format)}, 0)
		if err != nil {
			return nil, "framebuffer: " + err.Error()
		}
		return c, fmt.Sprintf("framebuffer %dx%d %s console", f.Width, f.Height, f.Format)
	}
	for _, n := range nodes {
		if n.Compatible != fwcfg.Compatible || len(n.Reg) == 0 {
			continue
		}
		f, err := fwcfg.New(kmmio.Window{Base: n.Reg[0].Base}, a)
		if err != nil {
			return nil, "fw_cfg: " + err.Error()
		}
		defer f.Close()
		if _, err := f.Find("etc/ramfb"); err != nil {
			return nil, "" // QEMU started without -device ramfb
		}
		r, err := f.SetupRAMFB(a, fbWidth, fbHeight)
		if err != nil {
			return nil, "ramfb: " + err.Error()
		}
		c, err := simplefb.NewConsole(&simplefb.Framebuffer{Pix: r.Pix, Width: r.Width, Height: r.Height,
			Stride: r.Stride, Format: simplefb.X8R8G8B8}, 0)
		if err != nil {
			return nil, "ramfb: " + err.Error()
		}
		return c, fmt.Sprintf("ramfb %dx%d console", r.Width, r.Height)
	}
	return nil, ""
}

// pstoreRing gets the runtime's output too (printk: panics, throws).
var pstoreRing atomic.Pointer[pstore.Ring]

// tee writes the console to the framebuffer and the UART.
type tee struct{ fb, uart io.Writer }

func (t tee) Write(p []byte) (int, error) {
	t.fb.Write(p)
	return t.uart.Write(p)
}
