//go:build godeep

package main

import (
	"fmt"
	"strings"

	"godeep/board/goboot"
	"godeep/kernel/adt"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/bootargs"
	"godeep/pkg/goboot/cpufreq"
	"godeep/pkg/goboot/mcc"
	"godeep/pkg/goboot/pmgr"
	"godeep/pkg/goboot/smp"
	"godeep/pkg/goboot/wdt"
)

// platform is what phase 2 found and set up, for later phases.
type platform struct {
	tree      *adt.Node
	ba        *bootargs.Args
	pmgr      *pmgr.PMGR
	smp       *smp.Table
	mcc       *mcc.MCC
	wdt       *wdt.WDT
	carveouts []mcc.Carveout
	ramEnd    uint64 // end of mapped Normal DRAM (includes iBoot carveouts after Remap)
	started   map[int]bool // secondaries in their spin tables
}

// initPlatform is m1n1_main's order (main.c) up to the display: CPU init,
// MCC and the carveouts out of the map, the watchdog off, PMGR, SMP table.
// Secondary cores start later, right before the hand-off (payload.c).
func initPlatform(tree *adt.Node, ba *bootargs.Args) (*platform, error) {
	bus := goboot.Bus()
	pl := &platform{tree: tree, ba: ba}

	part, rev, ecore, n, err := goboot.InitBootCPU()
	if err != nil {
		return nil, err
	}
	say("cpu: part %#x rev %#x (ecore %v): %d chicken/init edits applied\n", part, rev, ecore, n)

	if pl.mcc, err = mcc.FromADT(tree); err != nil {
		return nil, err
	}
	pl.carveouts = pl.mcc.Carveouts(bus, goboot.DRAM_BASE)
	var holes [][2]uint64
	for _, c := range pl.carveouts {
		say("mcc: TZ carveout %#x-%#x unmapped\n", c.Base, c.Base+c.Size)
		holes = append(holes, [2]uint64{c.Base, c.Base + c.Size})
	}
	sortHoles(holes)
	ramEnd := ba.End()
	memActual := ba.MemSizeActual
	if memActual == 0 {
		if ch := tree.Find("/chosen"); ch != nil {
			if u := adtx.U64s(ch, "dram-size"); len(u) > 0 {
				memActual = u[0]
			}
		}
	}
	if memActual > 0 && memActual <= (1<<41)-goboot.DRAM_BASE {
		if actual := goboot.DRAM_BASE + memActual; actual > ramEnd {
			ramEnd = actual
		}
	}
	pl.ramEnd = ramEnd
	if err := goboot.Remap(ramEnd, holes); err != nil {
		return nil, fmt.Errorf("remap: %v", err)
	}
	say("mcc: %d instances\n", len(pl.mcc.Bases))

	if pl.wdt, err = wdt.FromADT(tree); err != nil {
		return nil, err
	}
	pl.wdt.Disable(bus)
	say("wdt: off (%#x)\n", pl.wdt.Base)

	if pl.pmgr, err = pmgr.FromADT(tree); err != nil {
		return nil, err
	}
	if err := pl.pmgr.Init(bus); err != nil {
		return nil, err
	}
	say("pmgr: %d devices\n", len(pl.pmgr.Devices))

	if pl.smp, err = smp.FromADT(tree); err != nil {
		return nil, err
	}
	say("smp: %d cpus, boot cpu %d, start registers at %#x\n", len(pl.smp.CPUs), pl.smp.Boot, pl.smp.StartBase)
	return pl, nil
}

// beforeHandoff is payload.c's sequence right before kboot: cpufreq, the
// secondaries into their spin tables, the system-level cache on.
func (pl *platform) beforeHandoff() error {
	bus := goboot.Bus()
	if err := cpufreq.Init(bus, cpufreq.T6000, pl.pmgr.Feature); err != nil {
		say("cpufreq: %v\n", err)
	} else {
		say("cpufreq: clusters at default p-states\n")
	}
	started, err := goboot.StartSecondaries(pl.smp, goboot.Log)
	pl.started = map[int]bool{}
	for _, i := range started {
		pl.started[i] = true
	}
	say("smp: %d secondaries in their spin tables\n", len(started))
	if err != nil {
		say("smp: %v\n", err)
	}
	if err := pl.mcc.EnableCache(bus); err != nil {
		return err
	}
	say("mcc: system level cache on\n")
	return nil
}

func sortHoles(h [][2]uint64) {
	for i := 1; i < len(h); i++ {
		for j := i; j > 0 && h[j][0] < h[j-1][0]; j-- {
			h[j], h[j-1] = h[j-1], h[j]
		}
	}
}

// compat is the device tree compatible m1n1 expects: "apple," and the
// lowercase target-type ("apple,j316s").
func (pl *platform) compat() string {
	t, _ := pl.tree.Prop("target-type")
	return "apple," + strings.ToLower(strings.TrimRight(string(t), "\x00"))
}
