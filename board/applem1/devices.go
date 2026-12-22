//go:build godeep && arm64 && applem1

package applem1

import (
	"image"
	"time"

	"errors"
	"fmt"
	"unsafe"

	"godeep/drivers/apple/acio"
	"godeep/drivers/apple/admac"
	"godeep/drivers/apple/agx"
	"godeep/drivers/apple/aic"
	"godeep/drivers/apple/ane"
	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/audio"
	"godeep/drivers/apple/avd"
	"godeep/drivers/apple/ave"
	"godeep/drivers/apple/cd321x"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/dp855"
	"godeep/drivers/apple/dwc3"
	"godeep/drivers/apple/fpwm"
	"godeep/drivers/apple/gpio"
	"godeep/drivers/apple/i2c"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/jpeg"
	"godeep/drivers/apple/macaudio"
	"godeep/drivers/apple/mca"
	"godeep/drivers/apple/nco"
	"godeep/drivers/apple/pcie"
	"godeep/drivers/apple/pmgr"
	"godeep/drivers/apple/pmp"
	"godeep/drivers/apple/prores"
	"godeep/drivers/apple/scaler"
	"godeep/drivers/apple/sio"
	"godeep/drivers/apple/smc"
	"godeep/drivers/apple/spihid"
	"godeep/drivers/apple/spmi"
	"godeep/drivers/apple/tmp103"
	"godeep/drivers/apple/uart"
	"godeep/drivers/simplefb"
	"godeep/drivers/usb/xhci"
	"godeep/drivers/xnufb"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/irq"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
)

// framebuffer finds m1n1's "simple-framebuffer" (under /chosen).
// The second result is the XNU-style encoding of that buffer when the
// format is one XNU's boot framebuffer stores (32-bit xRGB, 30-bit).
func framebuffer(root *fdt.Node) (*simplefb.Framebuffer, *xnufb.FB, error) {
	var node *fdt.Node
	root.Walk(func(n *fdt.Node) {
		for _, c := range n.Strings("compatible") {
			if c == "simple-framebuffer" && node == nil {
				node = n
			}
		}
	})
	if node == nil {
		return nil, nil, errors.New("no simple-framebuffer in the device tree")
	}
	reg := node.Reg()
	w, h, s := node.U32s("width"), node.U32s("height"), node.U32s("stride")
	format := node.Strings("format")
	if len(reg) == 0 || len(w) != 1 || len(h) != 1 || len(s) != 1 || len(format) == 0 {
		return nil, nil, errors.New("incomplete simple-framebuffer node")
	}
	fb := &simplefb.Framebuffer{
		Pix:    unsafe.Slice((*byte)(unsafe.Pointer(uintptr(reg[0].Base))), reg[0].Size),
		Width:  int(w[0]),
		Height: int(h[0]),
		Stride: int(s[0]),
		Format: simplefb.Format(format[0]),
	}
	depth, ok := xnufb.DepthOf(format[0])
	if !ok {
		return fb, nil, nil
	}
	x, err := xnufb.Open(fb.Pix, xnufb.Video{
		Base: reg[0].Base, RowBytes: int(s[0]), Width: int(w[0]), Height: int(h[0]),
		Depth: xnufb.Pack(depth, 0, 0, 1),
	})
	if err != nil {
		return nil, nil, err
	}
	fb.UseXNU(x.Enc)
	return fb, x, nil
}

// checkMemory verifies that godeep's fixed region (RAM + DMA) lies inside
// the usable memory m1n1 reports and avoids every reserved range.
func checkMemory(root *fdt.Node) string {
	lo, hi := uint64(RAM_START), uint64(DMA_BASE+DMA_SIZE)
	inside := false
	root.Walk(func(n *fdt.Node) {
		if n.Parent == root && len(n.Name) >= 6 && n.Name[:6] == "memory" {
			for _, r := range n.Reg() {
				if lo >= r.Base && hi <= r.Base+r.Size {
					inside = true
				}
			}
		}
	})
	if !inside {
		return fmt.Sprintf("WARNING: memory %#x-%#x is outside the usable RAM the boot loader reported", lo, hi)
	}
	if rm := root.Find("/reserved-memory"); rm != nil {
		for _, c := range rm.Children {
			for _, r := range c.Reg() {
				if r.Base < hi && r.Base+r.Size > lo {
					return fmt.Sprintf("WARNING: memory overlaps reserved %s", c.Name)
				}
			}
		}
	}
	return "memory layout OK"
}

// fromFDT lists enabled device-tree nodes that have registers.
func fromFDT(root *fdt.Node) []dev.Node {
	var out []dev.Node
	root.Walk(func(n *fdt.Node) {
		compat := n.Strings("compatible")
		if n.Parent == nil || len(compat) == 0 || n.Parent.Path == "/cpus" {
			return
		}
		if st := n.Strings("status"); len(st) > 0 && st[0] != "okay" && st[0] != "ok" {
			return
		}
		reg := n.Reg()
		if len(reg) == 0 {
			return
		}
		node := dev.Node{Name: n.Name, Compatible: compat[0]}
		for _, r := range reg {
			node.Reg = append(node.Reg, dev.Range{Base: r.Base, Size: r.Size})
		}
		out = append(out, node)
	})
	return out
}

// keyboard returns the internal keyboard's device node, configured from the
// tree (or carrying the error that explains why it can't be), with its
// bytes going to keys. ok is false if the tree has no SPI HID transport.
func keyboard(root *fdt.Node, keys chan<- byte) (n dev.Node, ok bool) {
	var t *fdt.Node
	root.Walk(func(x *fdt.Node) {
		if t == nil && x.Compatible(spihid.Compatible) {
			t = x
		}
	})
	if t == nil {
		return n, false
	}
	n = dev.Node{Name: t.Name, Compatible: spihid.Compatible}
	cfg, err := spihid.ConfigFromFDT(t)
	if err != nil {
		n.Config = err
		return n, true
	}
	cfg.Keys = keys
	cfg.Trackpad = true // switch it to multitouch mode: one write to the device
	n.Config = cfg
	n.Reg = []dev.Range{{Base: cfg.SPI, Size: 0x4000}}
	return n, true
}

// withNode replaces the node of the same name in nodes, or appends it.
func withNode(nodes []dev.Node, n dev.Node) []dev.Node {
	for i := range nodes {
		if nodes[i].Name == n.Name {
			nodes[i] = n
			return nodes
		}
	}
	return append(nodes, n)
}

// configureNodes configures the SSD (named nvme0), the USB-C controllers (dwc3) and the I2C buses their
// port controllers are on, in place in nodes. Keyboards type into keys.
func configureNodes(root *fdt.Node, nodes []dev.Node, keys chan<- byte, shutdown chan<- struct{}) (extra []dev.Node) {
	names := &xhci.Names{} // usbdisk<N>, usbnet<N>: shared by every port
	byName := map[string]*fdt.Node{}
	root.Walk(func(n *fdt.Node) { byName[n.Name] = n })
	// Each USB-C port's USB4/Thunderbolt host router, by the port
	// controller both are wired to: acio0..2 by their CIO reset bit, the
	// hardware port number.
	acioName := func(c acio.Config) string { return fmt.Sprintf("acio%d", c.ResetID) }
	acioByHPM := map[string]string{}
	root.Walk(func(n *fdt.Node) {
		if n.Compatible(acio.Compatible) || n.Compatible(acio.CompatibleBase) {
			if c, err := acio.ConfigFromFDT(n); err == nil && c.HPM != "" {
				acioByHPM[c.HPM] = acioName(c)
			}
		}
	})
	soundCard, cardErr := macaudio.ConfigFromFDT(root)
	speakers := map[string]macaudio.Amp{}
	if cardErr == nil {
		for _, a := range soundCard.Amps {
			speakers[a.Node] = a
		}
	}
	for i := range nodes {
		n := &nodes[i]
		fn := byName[n.Name]
		if fn == nil {
			continue
		}
		switch n.Compatible {
		case i2c.Compatible:
			doms, err := pmgr.FromFDT(fn)
			if err != nil {
				n.Config = err
				continue
			}
			n.Config = i2c.Config{Power: doms}
		case cd321x.Compatible, cd321x.CompatibleTI, cd321x.CompatibleUSBC:
			if fn.Parent == nil || len(fn.U32s("reg")) == 0 {
				n.Config = fmt.Errorf("cd321x: incomplete node %s", fn.Path)
				continue
			}
			n.Needs = append(n.Needs, fn.Parent.Name)
			n.Config = cd321x.Config{Bus: fn.Parent.Name, Addr: byte(fn.U32s("reg")[0])}
		case tmp103.Compatible, tmp103.CompatibleApple:
			if fn.Parent == nil || len(fn.U32s("reg")) == 0 {
				n.Config = fmt.Errorf("tmp103: incomplete node %s", fn.Path)
				continue
			}
			n.Needs = append(n.Needs, fn.Parent.Name)
			n.Config = tmp103.Config{Bus: fn.Parent.Name, Addr: byte(fn.U32s("reg")[0])}
		case ans.Compatible:
			n.Name = "nvme0" // NVMe disk partitions: nvme0p1, nvme0p2 ...
			if c, err := ans.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				c.Writes = ssdWrites || bootArg(root, "godeep.ssdwrites")
				n.Config = c
			}
		case smc.Compatible:
			n.Name = "smc"
			n.Config = smcConfig(fn, shutdown)
			if rc, err := rtcConfig(fn); err == nil {
				extra = append(extra, dev.Node{Name: "rtc", Compatible: smc.RTCCompatible, Config: rc,
					Needs: []string{"smc", rc.SPMI}})
			}
			if rbc, err := smc.RebootConfigFromFDT(fn); err == nil {
				extra = append(extra, dev.Node{Name: "smc-reboot", Compatible: smc.RebootCompatible, Config: rbc,
					Needs: []string{"smc", rbc.SPMI}})
			}
		case aop.Compatible:
			n.Name = "aop"
			if c, err := aop.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			for _, x := range fn.Children { // no registers of its own
				if !x.Compatible(aop.MicCompatible) {
					continue
				}
				mic := dev.Node{Name: "mic", Compatible: aop.MicCompatible, Needs: []string{"aop"}}
				if c, err := aop.MicConfigFromFDT(x); err != nil {
					mic.Config = err
				} else {
					c.AOP = "aop"
					mic.Config, mic.Needs = c, append(mic.Needs, c.ADMAC)
				}
				extra = append(extra, mic)
			}
		case pmp.Compatible:
			n.Name = "pmp"
			if c, err := pmp.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
		case sio.Compatible, sio.CompatibleBase:
			n.Name = "sio"
			if c, err := sio.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
		case admac.Compatible, admac.CompatibleBase:
			if c, err := admac.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
		case mca.Compatible, mca.CompatibleBase:
			if c, err := mca.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				if refs, err := fn.Refs("dmas", "#dma-cells"); err == nil && len(refs) > 0 {
					c.After = refs[0].Node.Name // its driver resets both
					n.Needs = append(n.Needs, c.After)
				}
				n.Config = c
			}
		case nco.Compatible, nco.CompatibleBase:
			if c, err := nco.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
		case audio.CompatTAS2764, audio.CompatTAS2764Apple, audio.CompatCS42L84, audio.CompatCS42L84Apple, audio.CompatSN012776:
			if n.Compatible == audio.CompatSN012776 && cardErr != nil && !errors.Is(cardErr, macaudio.ErrNoCard) {
				n.Config = fmt.Errorf("audio: no speaker card: %w", cardErr)
				continue
			}
			if fn.Parent == nil || len(fn.U32s("reg")) == 0 {
				n.Config = fmt.Errorf("audio: incomplete I2C node %s", fn.Path)
				continue
			}
			n.Needs = append(n.Needs, fn.Parent.Name)
			ic := audio.I2CConfig{Bus: fn.Parent.Name, Addr: byte(fn.U32s("reg")[0])}
			if refs, err := fn.Refs("reset-gpios", "#gpio-cells"); err == nil && len(refs) > 0 {
				p, err := gpio.PinFromRef(refs[0])
				if err != nil {
					n.Config = fmt.Errorf("audio: %s reset-gpios: %w", fn.Path, err)
					continue
				}
				ic.Reset = &p
			}
			if a, ok := speakers[n.Name]; ok {
				ic.Speaker = true
				ic.Tweeter = a.Tweeter
				ic.Slot = uint8(a.Slot)
				ic.IMon = a.IMon
				ic.VMon = a.VMon
				if a.Shutdown != nil {
					p := *a.Shutdown
					ic.Shutdown = &p
				}
			}
			n.Config = ic
		case dp855.Compatible, dp855.CompatibleHDMI:
			if fn.Parent == nil || len(fn.U32s("reg")) == 0 {
				n.Config = fmt.Errorf("dp855: incomplete I2C node %s", fn.Path)
				continue
			}
			n.Needs = append(n.Needs, fn.Parent.Name)
			n.Config = dp855.Config{Bus: fn.Parent.Name, Addr: byte(fn.U32s("reg")[0])}
		case acio.Compatible, acio.CompatibleBase:
			if c, err := acio.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Name = acioName(c)
				n.Config = c
			}
			// Bound at boot like Linux; it powers nothing until its port
			// finds a USB4/Thunderbolt partner. godeep.noacio leaves it out.
			acioDev.hold(root, n)
		case isp.Compatible, isp.CompatibleBase:
			n.Name = "isp0"
			if c, err := isp.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			ispDev.hold(root, n) // off until enable isp / godeep.isp
		case ane.Compatible, ane.CompatibleBase:
			n.Name = "ane0"
			if c, err := ane.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			aneDev.hold(root, n) // off until enable ane / godeep.ane
		case avd.Compatible:
			n.Name = "avd0"
			if c, err := avd.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			if irqs, err := aic.IRQs(fn); err == nil {
				n.IRQ = irqs
			}
		case ave.Compatible:
			n.Name = "ave0"
			if c, err := ave.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			if irqs, err := aic.IRQs(fn); err == nil {
				n.IRQ = irqs
			}
		case prores.Compatible:
			n.Name = "prores0"
			if c, err := prores.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			if irqs, err := aic.IRQs(fn); err == nil {
				n.IRQ = irqs
			}
		case jpeg.Compatible:
			if c, err := jpeg.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			if irqs, err := aic.IRQs(fn); err == nil {
				n.IRQ = irqs
			}
		case scaler.Compatible:
			n.Name = "scaler0"
			if c, err := scaler.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			if irqs, err := aic.IRQs(fn); err == nil {
				n.IRQ = irqs
			}
		case agx.Compatible:
			n.Name = "gpu0"
			if c, err := agx.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				n.Config = c
			}
			// Off by default: godeep.agx / `enable agx` (features.go).
			// The 12-01 handoff reset was a Normal-NC load of m1n1's
			// write-back UAT pages. Those pages are write-back now.
			// Still opt-in until a boot shows the firmware up.
			agxDev.hold(root, n)
		case dcp.Compatible, dcp.CompatibleBase:
			n.Name = "dcp0"
			var mode image.Point
			if fb, _, err := framebuffer(root); err == nil {
				mode = image.Pt(fb.Width, fb.Height)
			}
			if c, err := dcp.ConfigFromFDT(fn, mode); err != nil {
				n.Config = err
			} else {
				dcpBootFB(root, &c)
				// IOMFB at boot since the 12-08 boots (ready in ~560 ms, swaps
				// complete); if it fails dcp0 stays a plain device and the
				// desktop uses xnufb. godeep.noiomfb keeps it down.
				c.IOMFB = !bootArg(root, "godeep.noiomfb")
				c.After = "pmp"
				n.Config = c
			}
			dcpDev.hold(root, n) // off until enable dcp / godeep.dcp
		case dcp.CompatibleExt:
			// Two external display coprocessors: one for the HDMI port, one
			// for DisplayPort on the USB-C ports (no driver).
			if !dcp.IsHDMI(fn) {
				continue
			}
			n.Name, n.Compatible = "hdmi0", dcp.CompatibleHDMI
			if c, err := dcp.HDMIConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				c.Console = panelBootFB(root) // it mirrors the built-in panel
				c.After = "pmp"
				n.Config = c
			}
			n.Needs = append(n.Needs, pcie.SMCDevice) // its power switches
			hdmiDev.hold(root, n)
		case fpwm.Compatible:
			n.Name = "kbdlight"
			n.Config = fpwmConfig(fn)
		case uart.Compatible:
			if c, err := uart.ConfigFromFDT(fn); err != nil {
				n.Config = err
			} else {
				c.In = keys
				if irqs, err := aic.IRQs(fn); err == nil && len(irqs) > 0 {
					c.IRQ = irqs[0]
				}
				n.Config = c
			}
		case pcie.Compatible:
			n.Name = "pcie0"
			c, err := pcie.ConfigFromFDT(fn)
			if err != nil {
				n.Config = err
				continue
			}
			for _, p := range c.Ports {
				if p.PowerKey != "" { // pwren is an SMC GPIO
					n.Needs = append(n.Needs, pcie.SMCDevice)
					break
				}
			}
			n.Config = c
			pcieDev.hold(root, n) // off until enable pcie / godeep.pcie
		case dwc3.Compatible:
			c, err := dwc3.ConfigFromFDT(fn)
			if err != nil {
				n.Config = err // lsdev shows why
				continue
			}
			c.Keys, c.Names = keys, names
			c.GadgetNCM = !bootArg(root, "godeep.ecm")
			c.ACIO = acioByHPM[c.HPMPath]
			if c.I2C != "" {
				n.Needs = append(n.Needs, c.I2C)
			}
			n.Config = c
		}
		if bootArg(root, "godeep.rtkittrace") {
			n.Config = rtkitTrace(n.Config)
		}
	}
	if cardErr == nil {
		needs := []string{soundCard.MCA, soundCard.ADMAC, soundCard.NCO}
		for _, a := range soundCard.Amps {
			needs = append(needs, a.Node)
		}
		compat := macaudio.Compatible
		if sn := root.Find("/sound"); sn != nil {
			if cs := sn.Strings("compatible"); len(cs) > 0 {
				compat = cs[0]
			}
		}
		extra = append(extra, dev.Node{
			Name: macaudio.ServiceName, Compatible: compat,
			Config: soundCard, Needs: needs,
		})
	} else if !errors.Is(cardErr, macaudio.ErrNoCard) {
		extra = append(extra, dev.Node{
			Name: macaudio.ServiceName, Compatible: macaudio.Compatible, Config: cardErr,
		})
	}
	return extra
}

// PowerButtonHold is how long the Touch ID / power button must be held
// continuously before requesting a clean OS shutdown. A short press is left
// to the desktop to toggle light sleep / wake, matching macOS.
const PowerButtonHold = 2 * time.Second

// smcConfig resolves the SMC node: "smc" (ASC CPU control), "sram", and
// its mailbox.
func smcConfig(n *fdt.Node, shutdown chan<- struct{}) any {
	var c smc.Config
	if shutdown != nil {
		btnCh := make(chan bool, 8)
		proc.Kthread("pwrbtn", func() {
			var timer *time.Timer
			var timerC <-chan time.Time
			stopTimer := func() {
				if timer != nil {
					timer.Stop()
					timer = nil
					timerC = nil
				}
			}
			for {
				select {
				case pressed := <-btnCh:
					stopTimer()
					if pressed {
						timer = time.NewTimer(PowerButtonHold)
						timerC = timer.C
					}
				case <-timerC:
					timer = nil
					timerC = nil
					select {
					case shutdown <- struct{}{}:
					default:
					}
				}
			}
		})
		c.OnEvent = func(ev smc.Event) {
			if ev.Kind == smc.EventPowerButton {
				select {
				case btnCh <- ev.Pressed:
				default:
				}
			}
		}
	}
	reg := n.Reg()
	for i, name := range n.Strings("reg-names") {
		if i < len(reg) {
			switch name {
			case "smc":
				c.CPU = reg[i].Base
			case "sram":
				c.SRAM, c.SRAMSize = reg[i].Base, reg[i].Size
			}
		}
	}
	mb, err := n.Refs("mboxes", "#mbox-cells")
	if err != nil || len(mb) == 0 || len(mb[0].Node.Reg()) == 0 || c.CPU == 0 || c.SRAM == 0 {
		return fmt.Errorf("smc: incomplete node %s (%v)", n.Path, err)
	}
	c.Mailbox = mb[0].Node.Reg()[0].Base
	c.MailboxIRQs, _ = aic.IRQs(mb[0].Node)
	return c
}

// interrupts finds the AIC2, masks every line and enables it, and starts
// the "irq" kernel thread, which dispatches to the bridge: polled every
// IRQPoll at first, then from exceptions (irq.go). nil if the tree has no AIC.
func interrupts(root *fdt.Node, prevLog string) (*irq.Bridge, string) {
	var n *fdt.Node
	root.Walk(func(x *fdt.Node) {
		if n == nil && x.Compatible(aic.Compatible) {
			n = x
		}
	})
	if n == nil {
		return nil, "no AIC in the device tree: drivers poll"
	}
	reg := n.Reg()
	var core, event uint64
	for i, name := range n.Strings("reg-names") {
		if i < len(reg) {
			switch name {
			case "core":
				core = reg[i].Base
			case "event":
				event = reg[i].Base
			}
		}
	}
	if core == 0 || event == 0 {
		return nil, "AIC node lacks core/event registers: drivers poll"
	}
	a, err := aic.New(mmio.Window{Base: core}, mmio.Window{Base: event})
	if err != nil {
		return nil, err.Error() + ": drivers poll"
	}
	a.Init()
	b := irq.NewBridge(a)
	exceptions, why := irqPolicy(fdt.Bootargs(root), prevLog)
	proc.Kthread("irq", func() { irqThread(a, b, event, exceptions, why) })
	how := "exceptions once the watchdog is armed"
	if !exceptions {
		how = fmt.Sprintf("events polled every %v (%s)", IRQPoll, why)
	}
	return b, fmt.Sprintf("AIC2: %d IRQs, %d dies, %s", a.NrIRQ, a.NrDie, how)
}

// IRQPoll is how often the irq thread reads the AIC's event register while
// interrupts aren't exceptions.
// 200µs keeps DCP swap_start/swap_submit/swap_complete IPC and AGX compute
// completions well inside the 8.33ms 120 Hz ProMotion frame budget at
// negligible CPU cost (one MMIO read per tick).
const IRQPoll = 200 * time.Microsecond

// rtcConfig follows the SMC's rtc child to the PMIC cell holding the RTC
// offset: nvmem-cells -> rtc-offset@1411 (reg: address, size) inside
// pmic@f (reg: slave ID) on the SPMI bus.
func rtcConfig(smcNode *fdt.Node) (smc.RTCConfig, error) {
	var c smc.RTCConfig
	var rtc *fdt.Node
	for _, ch := range smcNode.Children {
		if ch.Name == "rtc" {
			rtc = ch
		}
	}
	if rtc == nil {
		return c, errors.New("rtc: no rtc under the SMC")
	}
	cells := rtc.U32s("nvmem-cells")
	if len(cells) == 0 {
		return c, errors.New("rtc: no nvmem-cells")
	}
	cell := rtc.ByPhandle(cells[0])
	if cell == nil || len(cell.U32s("reg")) < 2 {
		return c, errors.New("rtc: bad rtc-offset cell")
	}
	var pmic *fdt.Node
	for p := cell.Parent; p != nil; p = p.Parent {
		if p.Parent != nil && p.Parent.Compatible(spmi.Compatible) {
			pmic = p
			break
		}
	}
	if pmic == nil || len(pmic.U32s("reg")) == 0 {
		return c, errors.New("rtc: the cell is not on an SPMI PMIC")
	}
	c.SPMI, c.SID, c.Addr = pmic.Parent.Name, byte(pmic.U32s("reg")[0]), uint16(cell.U32s("reg")[0])
	return c, nil
}

// fpwmConfig resolves the backlight PWM: its clock, power domains, and the
// period the pwm-leds node asks for.
func fpwmConfig(n *fdt.Node) any {
	c := fpwm.Config{ClockHz: 24_000_000, Period: 40 * time.Microsecond}
	if clk, err := n.Refs("clocks", "#clock-cells"); err == nil && len(clk) > 0 {
		if f := clk[0].Node.U32s("clock-frequency"); len(f) == 1 {
			c.ClockHz = uint64(f[0])
		}
	}
	ph := n.Phandle()
	n.Root().Walk(func(x *fdt.Node) {
		if p := x.U32s("pwms"); len(p) >= 3 && p[0] == ph && p[2] > 0 {
			c.Period = time.Duration(p[2])
		}
	})
	doms, err := pmgr.FromFDT(n)
	if err != nil {
		return err
	}
	c.Power = doms
	return c
}

// ssdWrites lets godeep write to the internal SSD, fenced to the FAT32
// partition labelled GODEEPDATA (block.Fence). Turn it on only after a
// boot has shown `lsblk` and `ls nvme0p…:/` reading the SSD correctly.
const ssdWrites = true

// bootArg reports whether word is one of /chosen/bootargs' words.
func bootArg(root *fdt.Node, word string) bool { return fdt.HasArg(fdt.Bootargs(root), word) }

// panelBootFB is iBoot's framebuffer on the built-in panel (zero: unknown).
func panelBootFB(root *fdt.Node) (b dcp.BootFB) {
	root.Walk(func(n *fdt.Node) {
		if b.Phys != 0 || !n.Compatible(dcp.Compatible) {
			return
		}
		if c, err := dcp.ConfigFromFDT(n, image.Point{}); err == nil {
			dcpBootFB(root, &c)
			b = c.Boot
		}
	})
	return b
}

// dcpBootFB describes iBoot's whole-panel framebuffer for the DCP: m1n1's
// simple-framebuffer starts NotchHeight rows into it (this Mac: 74 rows of
// 0x3600 bytes = 0xf9c00), and the rows above it are the ones beside the
// notch. Pix covers only those rows; it is left nil unless the two
// descriptions agree exactly.
func dcpBootFB(root *fdt.Node, c *dcp.FDTConfig) {
	var node *fdt.Node
	root.Walk(func(n *fdt.Node) {
		if node == nil && n.Compatible("simple-framebuffer") {
			node = n
		}
	})
	if node == nil || c.Boot.Phys == 0 || c.NotchHeight <= 0 {
		return
	}
	reg := node.Reg()
	w, h, s := node.U32s("width"), node.U32s("height"), node.U32s("stride")
	format := node.Strings("format")
	if len(reg) == 0 || len(w) != 1 || len(h) != 1 || len(s) != 1 || len(format) == 0 {
		return
	}
	notch := uint64(c.NotchHeight) * uint64(s[0])
	if reg[0].Base != c.Boot.Phys+notch || reg[0].Base+reg[0].Size > c.Boot.Phys+c.Boot.Size {
		return
	}
	c.Boot.Width, c.Boot.Height, c.Boot.Stride = int(w[0]), int(h[0])+c.NotchHeight, int(s[0])
	c.Boot.Format = format[0]
	c.Boot.Pix = unsafe.Slice((*byte)(unsafe.Pointer(uintptr(c.Boot.Phys))), notch)
}
