//go:build godeep && arm64 && !applem1

package virt

import (
	"context"

	"godeep/kernel/dev"
)

// Features this board can turn on from the shell (`enable`): the other
// cores, when a godeep.native boot left them off like the Mac does
// (docs/parallels/Parallels.md, "Booting like the Mac").

const featuresCompatible = "godeep,virt-features"

func runFeatures(ctx context.Context, d *dev.Device) error {
	d.Ready(features{})
	<-ctx.Done()
	return nil
}

type features struct{}

func (features) Features() []dev.Feature { return []dev.Feature{smpFeature{}} }

type smpFeature struct{}

func (smpFeature) Name() string { return "smp" }
func (smpFeature) Help() string {
	return "start the other cores (GOMAXPROCS = cores); can't be undone without a reboot"
}
func (smpFeature) State() string { return SMPInfo() }
func (smpFeature) Enable(context.Context) error {
	startSMP() // once only; later calls do nothing
	return nil
}
