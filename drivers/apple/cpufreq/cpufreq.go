// Package cpufreq sets the speed of the M1 Pro's processor clusters
// ("apple,t6000-cluster-cpufreq") and, through the PMP, of the memory,
// after Linux's drivers/cpufreq/apple-soc-cpufreq.c. The boot loader leaves
// the fast cores at 1.98 GHz (pkg/goboot/cpufreq); their normal top is
// 3.04 GHz. The turbo steps above that aren't used.
//
// One goroutine watches how busy the cores are. Work worth more than a good
// half of one core makes everything fast, half a second of quiet slows it
// down again. Hot cores, or temperatures it can't read, keep it slow.
package cpufreq

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

const (
	// Compatible is the one device the board makes of all the clusters.
	Compatible = "godeep,cpufreq"
	nodeCompat = "apple,t6000-cluster-cpufreq"

	regCommand  = 0x20 // 64 bits
	cmdBusy     = 1 << 31
	cmdSet      = 1 << 25
	cmdPS2      = 0xf << 12
	cmdPS1      = 0x1f
	regStatus   = 0x50 // current step in bits 7:4
	busyTimeout = 400 * time.Microsecond

	period  = 25 * time.Millisecond
	demand  = 0.6 // cores' worth of work that makes everything fast
	hold    = 500 * time.Millisecond
	tooHot  = 95 // °C: slow from here
	coolOff = 85 // until here
	// A temperature is good for this long.
	tempEvery = time.Second
)

// Step is an operating point.
type Step struct {
	Level uint32
	Hz    uint64
}

// Cluster is a group of cores with one clock.
type Cluster struct {
	Name  string
	Base  uint64
	Cores []int  // CPU slot indices in this cluster (matching /cpus order)
	Steps []Step // slowest first, without the turbo ones
}

// Config is what the board knows.
type Config struct {
	Clusters  []Cluster
	Idle      func() []time.Duration // each core's idle time since boot
	Core      func() int             // the core this runs on (nil: unknown)
	CoreRegs  func() string          // calling core's SCTLR/TCR/MAIR/HID5 summary (nil: unknown)
	Efficient int                    // how many cores, the first ones, are efficient ones
	// Temperature is the hottest core's, in °C.
	Temperature func(ctx context.Context) (float64, error)
	Memory      string // the device that makes the memory fast (FastMemory)
}

// memory is the PMP.
type memory interface {
	FastMemory(on bool) error
	MemoryState() uint64
}

// ClustersFromFDT reads the clusters and their steps.
func ClustersFromFDT(root *fdt.Node) ([]Cluster, error) {
	var out []Cluster
	var err error
	cpus := root.Find("/cpus")
	if cpus == nil {
		return nil, errors.New("cpufreq: no /cpus")
	}
	root.Walk(func(n *fdt.Node) {
		if err != nil || !n.Compatible(nodeCompat) || len(n.Reg()) == 0 {
			return
		}
		c := Cluster{Name: "P", Base: n.Reg()[0].Base}
		cpuIdx := 0
		cpus.Walk(func(cpu *fdt.Node) {
			if cpu.Parent != cpus || len(cpu.Strings("device_type")) == 0 || cpu.Strings("device_type")[0] != "cpu" {
				return
			}
			idx := cpuIdx
			cpuIdx++
			if d := cpu.U32s("performance-domains"); len(d) == 0 || d[0] != n.Phandle() {
				return
			}
			c.Cores = append(c.Cores, idx)
			if len(c.Steps) > 0 {
				return
			}
			if cpu.Compatible("apple,icestorm") {
				c.Name = "E"
			}
			refs := cpu.U32s("operating-points-v2")
			if len(refs) != 1 {
				return
			}
			table := root.ByPhandle(refs[0])
			if table == nil {
				return
			}
			table.Walk(func(o *fdt.Node) {
				hz, level := o.U32s("opp-hz"), o.U32s("opp-level")
				if _, turbo := o.Props["turbo-mode"]; turbo || len(hz) != 2 || len(level) != 1 {
					return
				}
				c.Steps = append(c.Steps, Step{level[0], uint64(hz[0])<<32 | uint64(hz[1])})
			})
		})
		if len(c.Steps) == 0 {
			err = fmt.Errorf("cpufreq: no steps for %s", n.Path)
		}
		for i, s := range c.Steps {
			if s.Level == 0 || s.Level > 15 || i > 0 && (s.Level <= c.Steps[i-1].Level || s.Hz <= c.Steps[i-1].Hz) {
				err = fmt.Errorf("cpufreq: steps of %s: %v", n.Path, c.Steps)
			}
		}
		out = append(out, c)
	})
	if err == nil && len(out) == 0 {
		err = errors.New("cpufreq: no clusters in the device tree")
	}
	return out, err
}

// command is v asking for a step.
func command(v uint64, level uint32) uint64 {
	return v&^uint64(cmdPS1|cmdPS2) | uint64(level) | uint64(level)<<12 | cmdSet
}

// busy is how many cores' worth of work there was between two readings of
// the idle times.
func busy(before, after []time.Duration, wall time.Duration) float64 {
	var sum float64
	if wall <= 0 {
		return 0
	}
	for i := range min(len(before), len(after)) {
		idle := after[i] - before[i]
		sum += 1 - min(1, max(0, float64(idle)/float64(wall)))
	}
	return sum
}

// busyCores is how many cores' worth of work occurred on the given core slots.
func busyCores(before, after []time.Duration, wall time.Duration, cores []int) float64 {
	if len(cores) == 0 {
		return busy(before, after, wall)
	}
	if wall <= 0 {
		return 0
	}
	var sum float64
	n := min(len(before), len(after))
	for _, i := range cores {
		if i < 0 || i >= n {
			continue
		}
		idle := after[i] - before[i]
		sum += 1 - min(1, max(0, float64(idle)/float64(wall)))
	}
	return sum
}

// governor decides. Its zero value is slow.
type governor struct {
	fast       bool
	hot        bool
	lastDemand time.Time
}

// step takes a reading and says whether to be fast. temp is NaN if it isn't
// known.
func (g *governor) step(now time.Time, load, temp float64) bool {
	switch {
	case math.IsNaN(temp) || temp >= tooHot:
		g.hot = true
	case temp < coolOff:
		g.hot = false
	}
	if load >= demand {
		g.lastDemand, g.fast = now, true
	} else if now.Sub(g.lastDemand) >= hold {
		g.fast = false
	}
	return g.fast && !g.hot
}

// CPUFreq is the published service.
type CPUFreq struct {
	c     Config
	regs  []mmio.Regs64
	slow  []uint32 // the steps the boot loader chose
	mem   memory   // nil until the PMP is up
	force chan bool
	auto  chan struct{}
	mode  atomic.Pointer[string] // SetPowerMode; nil: automatic
	state atomic.Pointer[state]
}

// state is what Devices shows.
type state struct {
	fast     bool
	low      bool
	load     float64
	temp     float64
	tempErr  error
	memErr   error
	changes  int
	fastTime time.Duration
	err      error
}

// Driver serves the clusters.
func Driver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		if err, ok := d.Config.(error); ok {
			return err
		}
		c, ok := d.Config.(Config)
		if !ok || c.Idle == nil || c.Temperature == nil {
			return errors.New("cpufreq: no configuration from the board")
		}
		f := &CPUFreq{c: c, force: make(chan bool), auto: make(chan struct{})}
		f.state.Store(&state{temp: math.NaN()})
		for _, cl := range c.Clusters {
			r := regs(cl.Base)
			f.regs = append(f.regs, r)
			f.slow = append(f.slow, uint32(r.Read64(regCommand)&cmdPS1))
		}
		for i, s := range f.slow {
			if f.hz(i, s) == 0 {
				return fmt.Errorf("cpufreq: cluster %d is at step %d, which the device tree doesn't have", i, s)
			}
		}
		pmp := make(chan memory, 1)
		if c.Memory != "" {
			d.Proc.Go(func(ctx context.Context) {
				if s, err := d.Lookup(ctx, c.Memory); err == nil {
					if m, ok := s.(memory); ok {
						pmp <- m
					}
				}
			})
		}
		d.Ready(f)
		return f.run(ctx, pmp, d.Logf)
	}}
}

// The power modes.
const (
	Automatic = "auto"
	Low       = "low"  // always minimum frequency
	High      = "high" // always fast, unless it's hot
)

// SetPowerMode chooses between speed and battery.
func (f *CPUFreq) SetPowerMode(mode string) error {
	switch mode {
	case Automatic, Low, High:
		f.mode.Store(&mode)
		return nil
	}
	return fmt.Errorf("cpufreq: no power mode %q", mode)
}

// PowerMode is the mode in use.
func (f *CPUFreq) PowerMode() string {
	if m := f.mode.Load(); m != nil {
		return *m
	}
	return Automatic
}

// choose is whether to be fast: governor says what the load asks for,
// forced is the self test's.
func choose(mode string, governor, hot bool, forced *bool) bool {
	switch {
	case forced != nil:
		return *forced && !hot
	case mode == Low:
		return false
	case mode == High:
		return !hot
	}
	return governor
}

// targetLevel chooses the OPP level for a cluster: top non-turbo when fast,
// and the lowest valid FDT step (e.g. 600 MHz) when idle or in Low power mode.
func targetLevel(c Cluster, bootSlow uint32, fast, _ bool) uint32 {
	if len(c.Steps) == 0 {
		return bootSlow
	}
	if fast {
		return max(bootSlow, c.Steps[len(c.Steps)-1].Level)
	}
	return c.Steps[0].Level
}

// wantFastMemory reports whether PMP's high-speed memory/fabric floor should
// be active: only when a Firestorm P-cluster is fast (so E-core background
// work never pulls LPDDR5/fabric up to max power).
func wantFastMemory(clusters []Cluster, fast []bool) bool {
	hasP := false
	for i, c := range clusters {
		if c.Name != "E" {
			hasP = true
			if i < len(fast) && fast[i] {
				return true
			}
		}
	}
	if !hasP {
		for _, on := range fast {
			if on {
				return true
			}
		}
	}
	return false
}

func (f *CPUFreq) run(ctx context.Context, pmp <-chan memory, logf func(string, ...any)) error {
	var (
		govs     = make([]governor, len(f.c.Clusters))
		clFast   = make([]bool, len(f.c.Clusters))
		clSet    = make([]bool, len(f.c.Clusters))
		memFast  bool
		st       = state{temp: math.NaN()}
		forced   *bool
		tempAt   time.Time
		before   = f.c.Idle()
		at       = time.Now()
		fastFrom time.Time
	)
	defer f.setAll(false)
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-pmp:
			f.mem = m
			if memFast {
				st.memErr = m.FastMemory(true)
			}
			continue
		case v := <-f.force:
			forced = &v
		case <-f.auto:
			forced = nil
		case <-tick.C:
		}
		now, idle := time.Now(), f.c.Idle()
		dt := now.Sub(at)
		if dt < period/2 && forced == nil {
			continue
		}
		st.load = busy(before, idle, dt)
		mode := f.PowerMode()
		needTemp := st.fast || st.load >= demand || forced != nil || mode == High
		if needTemp && now.Sub(tempAt) >= tempEvery {
			tctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			st.temp, st.tempErr = f.c.Temperature(tctx)
			cancel()
			if st.tempErr != nil {
				st.temp = math.NaN()
			}
			tempAt = now
		}
		anyFast := false
		for i, cl := range f.c.Clusters {
			clLoad := busyCores(before, idle, dt, cl.Cores)
			govFast := govs[i].step(now, clLoad, st.temp)
			want := choose(mode, govFast, govs[i].hot, forced)
			if want {
				anyFast = true
			}
			if !clSet[i] || want != clFast[i] {
				clSet[i] = true
				clFast[i] = want
				st.changes++
				if e := setStep(f.regs[i], targetLevel(cl, f.slow[i], want, mode == Low)); e != nil && st.err == nil {
					st.err = fmt.Errorf("cpufreq: cluster %d: %w", i, e)
					logf("%v", st.err)
				}
			}
		}
		before, at = idle, now
		wantMem := wantFastMemory(f.c.Clusters, clFast)
		if wantMem != memFast {
			memFast = wantMem
			if f.mem != nil {
				st.memErr = f.mem.FastMemory(memFast)
			}
		}
		if anyFast != st.fast {
			if st.fast {
				st.fastTime += now.Sub(fastFrom)
			}
			fastFrom = now
			st.fast = anyFast
		}
		st.low = !anyFast && mode == Low
		s := st
		if s.fast {
			s.fastTime += now.Sub(fastFrom)
		}
		f.state.Store(&s)
	}
}

// setAll moves every cluster and the memory together (used on exit).
func (f *CPUFreq) setAll(fast bool) (err, memErr error) {
	for i, c := range f.c.Clusters {
		level := targetLevel(c, f.slow[i], fast, !fast)
		if e := setStep(f.regs[i], level); e != nil && err == nil {
			err = fmt.Errorf("cpufreq: cluster %d: %w", i, e)
		}
	}
	if f.mem != nil {
		memErr = f.mem.FastMemory(fast)
	}
	return err, memErr
}

func setStep(r mmio.Regs64, level uint32) error {
	v := r.Read64(regCommand)
	for end := time.Now().Add(busyTimeout); v&cmdBusy != 0; v = r.Read64(regCommand) {
		if time.Now().After(end) {
			return fmt.Errorf("still busy with its last change (%#x)", v)
		}
	}
	if uint32(v&cmdPS1) != level {
		r.Write64(regCommand, command(v, level))
	}
	return nil
}

// hz is a step's clock, 0 if there is no such step.
func (f *CPUFreq) hz(cluster int, level uint32) uint64 {
	for _, s := range f.c.Clusters[cluster].Steps {
		if s.Level == level {
			return s.Hz
		}
	}
	return 0
}

// current is each cluster's step, as its status says.
func (f *CPUFreq) current() string {
	var out []string
	for i, r := range f.regs {
		l := r.Read32(regStatus) >> 4 & 15
		out = append(out, fmt.Sprintf("%s %.2f GHz", f.c.Clusters[i].Name, float64(f.hz(i, l))/1e9))
	}
	return strings.Join(out, ", ")
}

// CoreID returns the calling core's slot index, or -1 if unknown.
func (f *CPUFreq) CoreID() int {
	if f.c.Core == nil {
		return -1
	}
	return f.c.Core()
}

// CoreRegs returns a one-line summary of the calling core's memory/prefetch
// control registers (SCTLR_EL1, TCR_EL1, MAIR_EL1, and P-core HID5), or "".
func (f *CPUFreq) CoreRegs() string {
	if f.c.CoreRegs == nil {
		return ""
	}
	return f.c.CoreRegs()
}

// EfficientCores returns how many low-numbered cores are efficiency cores.
func (f *CPUFreq) EfficientCores() int { return f.c.Efficient }

// MemoryState returns the PMP's current memory/fabric state word, or 0 if unavailable.
func (f *CPUFreq) MemoryState() uint64 {
	if f.mem == nil {
		return 0
	}
	return f.mem.MemoryState()
}

// ClusterSummary returns a one-line summary of each cluster's live clock.
func (f *CPUFreq) ClusterSummary() string { return f.current() }

// Devices is for lsdev.
func (f *CPUFreq) Devices() []string {
	s := f.state.Load()
	how := "slow"
	if s.fast {
		how = "fast"
	}
	out := []string{fmt.Sprintf("%s: %s; %.1f cores busy, hottest %.0f °C, %d changes, fast for %v in all", how, f.current(), s.load, s.temp, s.changes, s.fastTime.Round(time.Second))}
	for _, err := range []error{s.err, s.memErr, s.tempErr} {
		if err != nil {
			out = append(out, err.Error())
		}
	}
	return out
}
