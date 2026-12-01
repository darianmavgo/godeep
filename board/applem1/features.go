//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"sync"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// Features the Mac leaves off at boot, turned on from the shell with
// `enable NAME` (programs/sh/enable.go): a boot that hangs or crash-loops
// can't be debugged, a shell can. Bootargs turn them on at boot instead:
// godeep.smp, godeep.agx, godeep.dcp, godeep.pcie, godeep.acio,
// godeep.isp, godeep.ane. A godeep.minimal boot (make native) also drops
// every non-USB-net device from the list (board/bootpolicy).
//
//	smp   release the other 9 cores (smp.go)
//	agx   start the GPU driver (drivers/apple/agx) as gpu0
//	dcp   start the Display Coprocessor as dcp0
//	pcie  start the internal PCIe root complex (Wi-Fi, Bluetooth, SD)
//	acio  Thunderbolt/USB4 NHI
//	isp   FaceTime HD Camera
//	ane   Neural Engine

const featuresCompatible = "godeep,applem1-features"

var bootRoot *fdt.Node // the device tree, for enable smp

// A deferred device: its node, held back from the device list until
// `enable NAME` (devices.go sets these up).
type deferred struct {
	name, help, onBoot string
	present            bool      // the tree has the device
	off                *dev.Node // non-nil while it is off
}

var (
	deferredMu sync.Mutex
	agxDev     = &deferred{name: "agx", help: "start the GPU driver as gpu0 (UAT, firmware boot, compute/render; lsdev gpu0)", onBoot: "godeep.agx"}
	dcpDev     = &deferred{name: "dcp", help: "start the Apple Display Coprocessor as dcp0 (RTKit/DART display backend; lsdev dcp0)", onBoot: "godeep.dcp"}
	pcieDev    = &deferred{name: "pcie", help: "start the internal PCIe root complex as pcie0 (Wi-Fi, Bluetooth, SD reader; lsdev pcie0)", onBoot: "godeep.pcie"}
	acioDev    = &deferred{name: "acio", help: "start Thunderbolt/USB4 NHI host router as acio0 (lsdev acio)", onBoot: "godeep.acio"}
	ispDev     = &deferred{name: "isp", help: "start FaceTime HD Camera ISP as isp0 (RTKit/DART; lsdev isp0)", onBoot: "godeep.isp"}
	aneDev     = &deferred{name: "ane", help: "start Apple Neural Engine as ane0 (DART TQ; lsdev ane0)", onBoot: "godeep.ane"}
	deferreds  = []*deferred{agxDev, dcpDev, pcieDev, acioDev, ispDev, aneDev}
)

// hold decides at boot: n stays in the device list only if the bootargs
// turn the feature on (and force doesn't hold it anyway); otherwise it is
// held for `enable`. godeep.noNAME still forces a hold even when
// godeep.NAME is also set.
func (f *deferred) hold(root *fdt.Node, n *dev.Node, force bool) {
	deferredMu.Lock()
	defer deferredMu.Unlock()
	f.present = true
	if force || bootArg(root, "godeep.no"+f.name) || !bootArg(root, f.onBoot) {
		off := *n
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
	return out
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
