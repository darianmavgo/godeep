//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/dcp"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// Features the shell can turn on and off with `enable NAME`
// (apps/sh/enable.go), and the bootargs godeep.NAME / godeep.noNAME.
//
// The Mac's default follows Linux on this machine: every device Asahi Linux
// binds starts at boot (testdata/linuxref/*/bindings.tsv), and so does agx
// since the 12-07 20:24 boot showed its firmware up (handoff answered,
// RTKit up) with the UAT pages mapped write-back:
//
//	smp   on:  every core at boot, GOMAXPROCS = cores that come up
//	           (smp.go, smppolicy.go). godeep.nosmp stays on one,
//	           godeep.smp=N caps them, and a boot that died in SMP
//	           stays on one until godeep.smp. Preemption without
//	           interrupts: preemptibleloops + godeep.Retake from idle
//	agx   on   the GPU as gpu0 (12-07: handoff + RTKit up on the Mac)
//	dcp   on   the Display Coprocessor as dcp0
//	hdmi  on   the HDMI port as hdmi0 (its own display coprocessor)
//	pcie  on   the internal PCIe root complex (Wi-Fi, BT, SD reader)
//	acio  on   USB4/Thunderbolt host routers (acio0..2): bound, but each
//	           powered only while its port has a USB4/Thunderbolt partner
//	isp   on   FaceTime HD Camera
//	ane   on   Apple Neural Engine
//
// godeep.noNAME keeps one off; safe mode (godeep.safe) starts only what it
// needs. A driver that fails is restarted and then left failed by devmgr,
// without stopping the boot; a fault kills only its Proc.

const featuresCompatible = "godeep,applem1-features"

var bootRoot *fdt.Node // the device tree, for enable smp

// A deferred device: its node, held back from the device list until
// `enable NAME` or its onBoot bootarg (devices.go sets these up).
type deferred struct {
	name, help, onBoot string
	safe               bool       // safe mode (godeep.safe) turns it on too
	defaultOn          bool       // starts at boot (Linux binds it on this Mac); godeep.noNAME keeps it off
	present            bool       // the tree has the device
	off                []dev.Node // its devices while it is off (one per controller: three ACIOs)
}

var (
	deferredMu sync.Mutex
	agxDev     = &deferred{name: "agx", help: "start the GPU driver as gpu0 (UAT, firmware boot, compute/render; lsdev gpu0)", onBoot: "godeep.agx", defaultOn: true}
	dcpDev     = &deferred{name: "dcp", help: "start the Apple Display Coprocessor as dcp0 (RTKit/DART display backend; lsdev dcp0)", onBoot: "godeep.dcp", defaultOn: true}
	hdmiDev    = &deferred{name: "hdmi", help: "start the HDMI port as hdmi0 (external display coprocessor, test picture; lsdev hdmi0)", onBoot: "godeep.hdmi", defaultOn: true}
	pcieDev    = &deferred{name: "pcie", help: "start the internal PCIe root complex as pcie0 (Wi-Fi, Bluetooth, SD reader; lsdev pcie0)", onBoot: "godeep.pcie", safe: true, defaultOn: true} // Wi-Fi
	acioDev    = &deferred{name: "acio", help: "bind the USB4/Thunderbolt host routers as acio0..2 (powered only while a USB4/Thunderbolt cable is in; lsdev acio0)", onBoot: "godeep.acio", defaultOn: true}
	ispDev     = &deferred{name: "isp", help: "start the FaceTime HD camera as isp0 (firmware, command processor, NV12 capture; hw demo camera)", onBoot: "godeep.isp", defaultOn: true}
	aneDev     = &deferred{name: "ane", help: "start Apple Neural Engine as ane0 (task manager at engine+0x20000; lsdev ane0)", onBoot: "godeep.ane", defaultOn: true}
	deferreds  = []*deferred{agxDev, dcpDev, hdmiDev, pcieDev, acioDev, ispDev, aneDev}
)

// hold parks the device at boot unless its onBoot word is in bootargs.
// godeep.noNAME always wins (keeps it off even next to godeep.NAME).
func (f *deferred) hold(root *fdt.Node, n *dev.Node) {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	f.present = true
	if featureHeldSafe(fdt.Bootargs(root), f.name, f.onBoot, f.safe, f.defaultOn) {
		off := *n
		if fdt.HasArg(fdt.Bootargs(root), "godeep.rtkittrace") {
			off.Config = rtkitTrace(off.Config)
		}
		f.off = append(f.off, off)
	}
}

// heldNames are the devices NewBoard leaves out of the list.
func heldNames() map[string]bool {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	out := map[string]bool{}
	for _, f := range deferreds {
		for _, n := range f.off {
			out[n.Name] = true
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
	out := []dev.Feature{smpFeature{}, dcpRestart{f.d}}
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
	if smpHeld.CompareAndSwap(true, false) {
		blog("smp: parked cores get Ms (enable smp)\n")
		finishSMP()
		blog("smp: " + SMPInfo() + "\n")
		return nil
	}
	if smpStarted.Load() {
		return nil
	}
	blog("smp: start (enable smp)\n")
	startSMP(bootRoot, 0, nil)
	blog("smp: " + SMPInfo() + "\n")
	return nil
}

// panelNode is dcp0 as devices.go made it.
var panelNode dev.Node

// dcpRestart tries dcp0 again after its firmware stayed silent, now with a
// restart of the firmware's processor. Not done at boot until it has worked
// on the Mac: what the firmware does to the picture then isn't known.
type dcpRestart struct{ d *dev.Device }

func (dcpRestart) Name() string { return "dcp-restart" }
func (dcpRestart) Help() string {
	return "after dcp0 failed (no HELLO): start it again, restarting its firmware's processor; the screen may go dark until a restart"
}
func (dcpRestart) State() string { return "off" }
func (x dcpRestart) Enable(ctx context.Context) error {
	c, ok := panelNode.Config.(dcp.FDTConfig)
	if !ok {
		return errors.New("no display coprocessor")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	switch _, err := x.d.Lookup(ctx, panelNode.Name); {
	case err == nil:
		return errors.New("dcp0 works: nothing to restart")
	case ctx.Err() != nil:
		return errors.New("dcp0 is still trying: wait until lsdev says failed")
	}
	c.Restart = true
	n := panelNode
	n.Config = c
	if !x.d.Replace(n) {
		return errors.New("dcp0 can't be started again")
	}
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
	case len(x.f.off) > 0:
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
	case len(x.f.off) == 0:
		return nil // already on
	}
	for _, n := range x.f.off {
		x.d.Add(n)
	}
	x.f.off = nil
	return nil
}
