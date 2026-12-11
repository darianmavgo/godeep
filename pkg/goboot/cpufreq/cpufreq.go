// Package cpufreq sets the CPU clusters' performance states and features
// before the kernel runs (m1n1 src/cpufreq.c cpufreq_init, for t6000):
// each cluster goes to its APSC p-state, gets its pmgr-selected features,
// the APSC snooze bits, then its default p-state. Without this the cores run
// at whatever iBoot left, which is slow.
package cpufreq

import (
	"fmt"
	"time"

	"godeep/kernel/mmio"
)

const (
	clusterPState = 0x20020

	psFixedFreqPLLRelock = 1 << 42
	psBusy               = 1 << 31
	psSet                = 1 << 25
	psM1APSCDis          = 1 << 22
	psDesired2           = 0xf << 12
	psAPSCBusy           = 1 << 7
	psDesired1           = 0x1f

	switchTimeout = 400 * time.Microsecond
)

// Cluster is one CPU cluster's ACC block (t6000_clusters).
type Cluster struct {
	Name     string
	Base     uint64
	PCluster bool
	APSC     uint32 // p-state while switching features
	Default  uint32
}

// T6000 is this Mac's clusters.
var T6000 = []Cluster{
	{"ECPU0", 0x210e00000, false, 1, 5},
	{"PCPU0", 0x211e00000, true, 1, 7},
	{"PCPU1", 0x212e00000, true, 1, 7},
}

// feature is one row of t8103_features (t6000 uses it).
type feature struct {
	name             string
	offset           uint64
	clear, set, wait uint64
}

var t8103Features = []feature{
	{"cpu-apsc", clusterPState, psM1APSCDis, 0, psAPSCBusy},
	{"ppt-thrtl", 0x48400, 0, 1 << 63, 0},
	{"llc-thrtl", 0x40240, 0, 1 << 63, 0},
	{"amx-thrtl", 0x40250, 0, 1 << 63, 0},
	{"cpu-fixed-freq-pll-relock", clusterPState, 0, psFixedFreqPLLRelock, 0},
}

// PState is the p-state field of a CLUSTER_PSTATE value.
func PState(v uint64) uint32 { return uint32(v & psDesired1) }

// withPState is v asking for p-state ps (t6000 sets both desired fields).
func withPState(v uint64, ps uint32) uint64 {
	v = v&^psDesired2 | psSet | uint64(ps)<<12
	return v&^psDesired1 | psSet | uint64(ps)
}

func poll64(bus mmio.Regs64, addr, mask, want uint64) error {
	deadline := time.Now().Add(switchTimeout)
	for bus.Read64(addr)&mask != want {
		if time.Now().After(deadline) {
			return fmt.Errorf("cpufreq: %#x timed out (%#x)", addr, bus.Read64(addr))
		}
	}
	return nil
}

func setPState(bus mmio.Regs64, c Cluster, ps uint32) error {
	a := c.Base + clusterPState
	v := bus.Read64(a)
	if PState(v) == ps {
		return nil
	}
	bus.Write64(a, withPState(v, ps))
	if err := poll64(bus, a, psBusy, 0); err != nil {
		return fmt.Errorf("cluster %s p-state %d: %v", c.Name, ps, err)
	}
	return nil
}

// Init runs cpufreq_init_cluster on every cluster. feature reports the
// pmgr feature properties (pmgr.PMGR.Feature).
func Init(bus mmio.Regs64, clusters []Cluster, feature func(string) uint32) error {
	var first error
	for _, c := range clusters {
		if err := initCluster(bus, c, feature); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func initCluster(bus mmio.Regs64, c Cluster, feature func(string) uint32) error {
	if c.APSC != 0 {
		if err := setPState(bus, c, c.APSC); err != nil {
			return err
		}
	}
	for _, f := range t8103Features {
		a := c.Base + f.offset
		v := bus.Read64(a)
		if feature(f.name) != 0 {
			v = v&^f.clear | f.set
		} else {
			v = v&^f.set | f.clear
		}
		bus.Write64(a, v)
		if f.wait != 0 {
			deadline := time.Now().Add(switchTimeout)
			for uint64(bus.Read32(a))&f.wait != 0 {
				if time.Now().After(deadline) {
					return fmt.Errorf("cpufreq: feature %s on %s timed out", f.name, c.Name)
				}
			}
		}
	}
	bus.Write64(c.Base+0x440f8, 1)                               // unknown (m1n1)
	bus.Write64(c.Base+0x200f8, bus.Read64(c.Base+0x200f8)|1<<40) // APSC snooze
	if c.Default != 0 {
		return setPState(bus, c, c.Default)
	}
	return nil
}
