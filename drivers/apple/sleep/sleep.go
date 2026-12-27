package sleep

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Compatible is the board-synthesized device node name for the opt-in
// t6000 deep sleep (S2R) controller.
const Compatible = "godeep,t6000-sleep"

// Config holds hardware register bases resolved from the device tree for
// t6000 S2R preflight and opt-in execution.
type Config struct {
	Enabled  bool // true only when bootargs contain godeep.s2r
	PMGR     uint64
	PMGREast uint64
	PMGRMini uint64
	MCC      uint64
	WDT      uint64
	AIC      uint64
	SMC      uint64
	ACCs     [NumACCs]uint64
	SleepReg uint64 // optional explicit S2R node reg (from newer DTBs)
	WakeReg  uint64 // optional explicit wake-mask reg
	Missing  []string
}

// ConfigFromFDT locates the t6000 S2R hardware windows from root without
// touching hardware. Any missing optional block is recorded in Config.Missing.
func ConfigFromFDT(root *fdt.Node, enabled bool) (Config, error) {
	if root == nil {
		return Config{}, errors.New("sleep: nil device tree")
	}
	c := Config{Enabled: enabled}
	var accIdx int
	root.Walk(func(n *fdt.Node) {
		reg := n.Reg()
		if len(reg) == 0 {
			return
		}
		base := reg[0].Base
		switch {
		case n.Compatible("apple,t6000-pmgr"):
			switch {
			case n.Name == "pmgr" || base == 0x28e080000:
				c.PMGR = base
			case n.Name == "pmgr-east" || base == 0x28e580000:
				c.PMGREast = base
			case n.Name == "pmgr-mini" || base == 0x292280000:
				c.PMGRMini = base
			}
		case n.Compatible("apple,t6000-mcc"):
			c.MCC = base
		case n.Compatible("apple,t6000-wdt"):
			c.WDT = base
		case n.Compatible("apple,t6000-aic"):
			c.AIC = base
		case n.Compatible("apple,t6000-smc"):
			c.SMC = base
		case n.Compatible("apple,t6000-cluster-cpufreq") && accIdx < NumACCs:
			c.ACCs[accIdx] = base
			accIdx++
		case n.Compatible("apple,t6000-sleep"):
			c.SleepReg = base
			for i, name := range n.Strings("reg-names") {
				if name == "wake" && i < len(reg) {
					c.WakeReg = reg[i].Base
				}
			}
		}
	})
	check := func(name string, v uint64) {
		if v == 0 {
			c.Missing = append(c.Missing, name)
		}
	}
	check("pmgr", c.PMGR)
	check("pmgr-mini", c.PMGRMini)
	check("mcc", c.MCC)
	check("wdt", c.WDT)
	check("aic", c.AIC)
	check("smc", c.SMC)
	for i := 0; i < NumACCs; i++ {
		check(fmt.Sprintf("acc%d", i), c.ACCs[i])
	}
	return c, nil
}

type hook struct {
	name    string
	suspend func(context.Context) error
	resume  func(context.Context) error
}

// Controller manages opt-in S2R preflight, subsystem suspend/resume hooks,
// and state tracking.
type Controller struct {
	cfg  Config
	regs func(uint64) mmio.Regs64

	mu       sync.Mutex
	hooks    []hook
	attempts uint64
	lastErr  string
}

// Driver registers the opt-in t6000 S2R controller. It never enters sleep on
// its own; it only exposes Preflight and EnterDeepSleep.
func Driver(regs func(base uint64) mmio.Regs64) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		c, ok := d.Config.(Config)
		if !ok {
			if err, ok := d.Config.(error); ok {
				return err
			}
			return errors.New("sleep: no configuration from the board")
		}
		ctrl := &Controller{cfg: c, regs: regs}
		d.Ready(ctrl)
		<-ctx.Done()
		return nil
	}}
}

// RegisterHook adds suspend/resume callbacks for a device or subsystem.
func (c *Controller) RegisterHook(name string, suspend, resume func(context.Context) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hooks = append(c.hooks, hook{name: name, suspend: suspend, resume: resume})
}

// Preflight performs a read-only readiness audit for t6000 deep sleep.
func (c *Controller) Preflight() PreflightReport {
	c.mu.Lock()
	names := make([]string, len(c.hooks))
	for i, h := range c.hooks {
		names[i] = h.name
	}
	c.mu.Unlock()
	return PreflightReport{
		Enabled:  c.cfg.Enabled,
		Ready:    len(c.cfg.Missing) == 0 && c.cfg.SleepReg != 0,
		PMGR:     c.cfg.PMGR,
		PMGREast: c.cfg.PMGREast,
		PMGRMini: c.cfg.PMGRMini,
		MCC:      c.cfg.MCC,
		WDT:      c.cfg.WDT,
		AIC:      c.cfg.AIC,
		SMC:      c.cfg.SMC,
		ACCs:     c.cfg.ACCs,
		Missing:  append([]string(nil), c.cfg.Missing...),
		Hooks:    names,
		Warning:  "t6000 S2R is opt-in (godeep.s2r): Aurora Silicon still tracks an open t6000 suspend-watchdog timeout (~120 s)",
	}
}

// EnterDeepSleep runs registered suspend hooks and verifies all t6000 S2R
// preconditions before attempting deep sleep. Without godeep.s2r (or force)
// or a complete S2R register map, it refuses safely without touching power.
func (c *Controller) EnterDeepSleep(ctx context.Context, force bool) error {
	r := c.Preflight()
	if !c.cfg.Enabled && !force {
		return errors.New("sleep: deep sleep (S2R) is disabled; boot with godeep.s2r or pass --force")
	}
	if len(r.Missing) > 0 {
		return fmt.Errorf("sleep: missing t6000 S2R blocks: %s", strings.Join(r.Missing, ", "))
	}
	if c.cfg.SleepReg == 0 {
		return errors.New("sleep: device tree lacks explicit t6000 sleep/reconfig register block; refusing unsafe S2R entry")
	}

	c.mu.Lock()
	c.attempts++
	hooks := append([]hook(nil), c.hooks...)
	c.mu.Unlock()

	var suspended []hook
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if h.suspend == nil {
			continue
		}
		if err := h.suspend(ctx); err != nil {
			for j := len(suspended) - 1; j >= 0; j-- {
				if suspended[j].resume != nil {
					_ = suspended[j].resume(context.Background())
				}
			}
			c.mu.Lock()
			c.lastErr = fmt.Sprintf("hook %s suspend: %v", h.name, err)
			c.mu.Unlock()
			return fmt.Errorf("sleep: suspend hook %s failed: %w", h.name, err)
		}
		suspended = append(suspended, h)
	}

	// Save ACC DVFS / perf state before commit.
	var saved SavedState
	for i := 0; i < NumACCs; i++ {
		if c.regs != nil && c.cfg.ACCs[i] != 0 {
			r := c.regs(c.cfg.ACCs[i])
			saved.ACCDVFS[i] = r.Read64(ACCDVFSCmd)
			saved.ACCPerf[i] = r.Read64(ACCPerfCtl)
		}
	}
	_ = saved

	// Commit requires the full low-level assembly reconfig/PMU handshake
	// (still gated until Aurora resolves the t6000 ~120s watchdog timeout).
	err := errors.New("sleep: t6000 reconfig commit pending upstream suspend-watchdog fix; hooks resumed cleanly")
	c.mu.Lock()
	c.lastErr = err.Error()
	c.mu.Unlock()
	for j := len(suspended) - 1; j >= 0; j-- {
		if suspended[j].resume != nil {
			_ = suspended[j].resume(context.Background())
		}
	}
	return err
}

// Devices reports opt-in S2R status for lsdev.
func (c *Controller) Devices() []string {
	r := c.Preflight()
	c.mu.Lock()
	att, last := c.attempts, c.lastErr
	c.mu.Unlock()
	state := "disabled (opt-in via godeep.s2r)"
	if r.Enabled {
		state = "enabled (godeep.s2r)"
	}
	line := fmt.Sprintf("t6000 S2R deep sleep: %s, ready=%v, hooks=%d, attempts=%d",
		state, r.Ready, len(r.Hooks), att)
	if len(r.Missing) > 0 {
		line += fmt.Sprintf(", missing=[%s]", strings.Join(r.Missing, ","))
	}
	out := []string{line}
	if last != "" {
		out = append(out, "  last: "+last)
	}
	return out
}
