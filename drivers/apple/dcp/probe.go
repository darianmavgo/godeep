package dcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// crashBus is where the panel's firmware 13.5 writes its crash report: every
// crash it announced named this address.
const crashBus = 0x1f000248000

// probe says how the firmware is without talking to it: in some 6% of starts
// it doesn't answer its wake-up, and this shows since when. It only reads,
// and only from a block that has power.
func (c FDTConfig) probe(regs func(uint64) mmio.Regs64) string {
	for _, p := range c.Power {
		if v := regs(p.Addr).Read32(0); (v&pmgr.PS_ACTUAL)>>4 != pmgr.ACTIVE {
			return fmt.Sprintf("%s is off (%#x)", p.Name, v)
		}
	}
	cpu, mb := regs(c.CPU), regs(c.Mailbox)
	s := []string{fmt.Sprintf("cpu control %#x status %#x, mailbox a2i %#x i2a %#x", cpu.Read32(asc.CPU_CONTROL), cpu.Read32(asc.CPU_STATUS),
		mb.Read32(asc.A2I_CONTROL), mb.Read32(asc.I2A_CONTROL))}
	if c.Counter != nil {
		s = append(s, fmt.Sprintf("counter %d", c.Counter()))
	}
	if c.DART != 0 {
		if f := dart.Fault(regs(c.DART)); f != "" {
			s = append(s, "DART "+f)
		}
	}
	if m := c.crash(regs).Message; m != "" {
		s = append(s, "crash report: "+m)
	}
	return strings.Join(s, ", ")
}

// crash is the report the panel's firmware left, empty if there is none.
// Firmware that crashes before its wake-up can't announce it.
func (c FDTConfig) crash(regs func(uint64) mmio.Regs64) (r rtkit.CrashReport) {
	if c.External {
		return r
	}
	if _, err := rtkit.DecodeCrashlog(readFixed(c.Fixed, regs, crashBus, 32)); err != nil {
		return r
	}
	r, _ = rtkit.DecodeCrashlog(readFixed(c.Fixed, regs, crashBus, 64<<10))
	return r
}

// tellCrash passes the message of a crash report on.
func (c FDTConfig) tellCrash(regs func(uint64) mmio.Regs64) {
	if c.OnCrash == nil {
		return
	}
	if m := c.crash(regs).Message; m != "" {
		c.OnCrash(m)
	}
}

// restartCPU stops the firmware's processor and starts it again. The display
// pipe keeps scanning out its framebuffer meanwhile: it does with crashed
// firmware too.
func restartCPU(ctx context.Context, cpu mmio.Regs) error {
	asc.StopCPU(cpu)
	select {
	case <-time.After(10 * time.Millisecond):
	case <-ctx.Done():
		return ctx.Err()
	}
	asc.StartCPU(cpu)
	return nil
}
