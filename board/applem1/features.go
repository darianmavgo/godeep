//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// Features the Mac leaves off at boot, turned on from the shell with
// `enable NAME` (apps/sh/enable.go): a boot that hangs or crash-loops
// can't be debugged, a shell can. Bootargs turn them on at boot instead:
// godeep.smp, godeep.agx, godeep.dcp, godeep.pcie, …
//
//	smp   release the other 9 cores (smp.go)
//	agx   start the GPU driver (drivers/apple/agx) as gpu0
//	dcp   start the Display Coprocessor as dcp0
//	pcie  start the internal PCIe root complex (Wi-Fi, BT, SD reader)
//	acio  Thunderbolt/USB4 NHI
//	isp   FaceTime HD Camera
//	ane   Apple Neural Engine
//
// make native / make native install leave these off (empty BOOTARGS). A
// crash in one of them (e.g. agx handoff on 2026-12-01) must not stop a
// boot that only needs the console, keyboard, SSD, USB, and sshd.

const featuresCompatible = "godeep,applem1-features"

var bootRoot *fdt.Node // the device tree, for enable smp

// A deferred device: its node, held back from the device list until
// `enable NAME` or its onBoot bootarg (devices.go sets these up).
type deferred struct {
	name, help, onBoot string
	safe               bool      // safe mode (godeep.safe) turns it on too
	present            bool      // the tree has the device
	off                *dev.Node // non-nil while it is off
}

var (
	deferredMu sync.Mutex
	agxDev     = &deferred{name: "agx", help: "start the GPU driver as gpu0 (UAT, firmware boot, compute/render; lsdev gpu0)", onBoot: "godeep.agx"}
	dcpDev     = &deferred{name: "dcp", help: "start the Apple Display Coprocessor as dcp0 (RTKit/DART display backend; lsdev dcp0)", onBoot: "godeep.dcp"}
	pcieDev    = &deferred{name: "pcie", help: "start the internal PCIe root complex as pcie0 (Wi-Fi, Bluetooth, SD reader; lsdev pcie0)", onBoot: "godeep.pcie", safe: true} // Wi-Fi
	acioDev    = &deferred{name: "acio", help: "start Thunderbolt/USB4 NHI host router as acio0 (lsdev acio)", onBoot: "godeep.acio"}
	ispDev     = &deferred{name: "isp", help: "start FaceTime HD Camera ISP as isp0 (RTKit/DART; lsdev isp0)", onBoot: "godeep.isp"}
	aneDev     = &deferred{name: "ane", help: "start Apple Neural Engine as ane0 (DART TQ; lsdev ane0)", onBoot: "godeep.ane"}
	deferreds  = []*deferred{agxDev, dcpDev, pcieDev, acioDev, ispDev, aneDev}
)

// hold parks the device at boot unless its onBoot word is in bootargs.
// godeep.noNAME always wins (keeps it off even next to godeep.NAME).
func (f *deferred) hold(root *fdt.Node, n *dev.Node) {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	f.present = true
	if featureHeldSafe(fdt.Bootargs(root), f.name, f.onBoot, f.safe) {
		off := *n
		if fdt.HasArg(fdt.Bootargs(root), "godeep.rtkittrace") {
			off.Config = rtkitTrace(off.Config)
		}
		f.off = &off
	}
}

// heldNames are the devices NewBoard leaves out of the list.
func heldNames() map[string]bool {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	out := map[string]bool{}
	for _, f := range deferreds {
		if f.off != nil {
			out[f.off.Name] = true
		}
	}
	return out
}

func runFeatures(ctx context.Context, d *dev.Device) error {
	d.Ready(features{d})
	<-ctx.Done()
	return nil
}

type features struct{ d *dev.Device }

func (f features) Features() []dev.Feature {
	out := []dev.Feature{smpFeature{}}
	for _, x := range deferreds {
		out = append(out, deferredFeature{x, f.d})
	}
	deferredMu.Lock()
	defer deferredMu.Unlock()
	if len(safeOff) > 0 {
		out = append(out, safeAll{f.d})
	}
	var listed []*safeHeld
	for _, x := range safeOff {
		if safeListed(x.n) {
			listed = append(listed, x)
		}
	}
	slices.SortFunc(listed, func(a, b *safeHeld) int { return strings.Compare(a.n.Name, b.n.Name) })
	for _, x := range listed {
		out = append(out, safeFeature{x, f.d})
	}
	return out
}

// safeOff: the devices safe mode (godeep.safe) left off, in device-tree
// order; each is a feature named after its node. Guarded by deferredMu.
var safeOff []*safeHeld

type safeHeld struct {
	n  dev.Node
	on bool
}

func holdSafe(nodes []dev.Node) {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	for _, n := range nodes {
		safeOff = append(safeOff, &safeHeld{n: n})
	}
}

type safeFeature struct {
	x *safeHeld
	d *dev.Device
}

func (s safeFeature) Name() string { return s.x.n.Name }
func (s safeFeature) Help() string { return safeHelp(s.x.n) }
func (s safeFeature) State() string {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	if s.x.on {
		return "on"
	}
	return "off"
}
func (s safeFeature) Enable(ctx context.Context) error {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	if !s.x.on {
		s.x.on = true
		blog("safe: enable " + s.x.n.Name + "\n")
		s.d.Add(s.x.n)
	}
	return nil
}

// safeAll starts every device safe mode left off.
type safeAll struct{ d *dev.Device }

func (safeAll) Name() string { return "all" }
func (safeAll) Help() string {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	hidden := 0
	for _, x := range safeOff {
		if !safeListed(x.n) {
			hidden++
		}
	}
	return fmt.Sprintf("start every device safe mode left off, as a normal boot does (listed below, plus %d with no driver of their own: power domains, IOMMUs, mailboxes, firmware memory)", hidden)
}
func (safeAll) State() string {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	n := 0
	for _, x := range safeOff {
		if !x.on {
			n++
		}
	}
	return fmt.Sprintf("%d of %d off", n, len(safeOff))
}
func (a safeAll) Enable(ctx context.Context) error {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	for _, x := range safeOff {
		if !x.on {
			x.on = true
			blog("safe: enable " + x.n.Name + "\n")
			a.d.Add(x.n)
		}
	}
	return nil
}

type smpFeature struct{}

func (smpFeature) Name() string { return "smp" }
func (smpFeature) Help() string {
	return "release the other cores (GOMAXPROCS = cores); can't be undone without a reboot"
}
func (smpFeature) State() string { return SMPInfo() }
func (smpFeature) Enable(ctx context.Context) error {
	if bootRoot == nil {
		return errors.New("no device tree")
	}
	if smpStarted.Load() {
		return nil
	}
	blog("smp: start (enable smp)\n")
	startSMP(bootRoot)
	blog("smp: " + SMPInfo() + "\n")
	return nil
}

// deferredFeature hands a held device to the device manager, once.
type deferredFeature struct {
	f *deferred
	d *dev.Device
}

func (x deferredFeature) Name() string { return x.f.name }
func (x deferredFeature) Help() string { return x.f.help }
func (x deferredFeature) State() string {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	switch {
	case !x.f.present:
		return "not in the device tree"
	case x.f.off != nil:
		return "off"
	}
	return "on"
}

func (x deferredFeature) Enable(ctx context.Context) error {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	switch {
	case !x.f.present:
		return errors.New("not in the device tree")
	case x.f.off == nil:
		return nil // already on
	}
	x.d.Add(*x.f.off)
	x.f.off = nil
	return nil
}
