//go:build linux

// gosmc runs godeep's SMC driver (drivers/apple/smc on drivers/apple/asc
// and kernel/rtkit) against this Mac's real SMC from Linux userspace, with
// Linux's macsmc and the SMC's apple-mailbox unbound. Run it through
// tools/omarchy/gosmc.sh, which unbinds Linux's drivers, runs this, and binds
// them back. Registers are mapped from /dev/mem (mmio.DevMem); the mailbox is
// polled, as on native godeep before AIC2 interrupts.
//
// It does what the driver's Run does (start the ASC CPU, Wake, endpoint
// 0x20, INIT, shared buffer), reads keys like lsdev, turns on notifications
// (NTAP, as Linux's probe does) and prints events for -listen, then hands the
// SMC back as Linux's unbind leaves it: NTAP off, AP and IOP power
// QUIESCED (apple_rtkit_quiesce), so macsmc's probe can wake it again.
//
// Every mailbox message is printed as "smc: mbox +Nms > ep ..." for
// tools/linuxref rtkitdiff -dev smc. Nothing is written but NTAP and the
// power states: no power-off, no GPIO.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/smc"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

const platform = "/sys/bus/platform/devices"

func main() {
	listen := flag.Duration("listen", 10*time.Second, "how long to print SMC notifications (open/close the lid, plug/unplug power)")
	flag.Parse()
	if err := run(*listen); err != nil {
		fmt.Fprintln(os.Stderr, "gosmc: FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("gosmc: PASS")
}

func say(f string, a ...any) { fmt.Printf("gosmc: "+f+"\n", a...) }

func run(listen time.Duration) error {
	if os.Geteuid() != 0 {
		return errors.New("needs root (/dev/mem): run tools/omarchy/gosmc.sh")
	}
	c, smcDev, mboxDev, err := config()
	if err != nil {
		return err
	}
	for _, d := range []string{smcDev, mboxDev} {
		if _, err := os.Stat(filepath.Join(platform, d, "driver")); err == nil {
			return fmt.Errorf("%s still has a Linux driver bound: run tools/omarchy/gosmc.sh", d)
		}
	}
	say("SMC %s: CPU %#x, mailbox %#x (%s), SRAM %#x+%#x", smcDev, c.CPU, c.Mailbox, mboxDev, c.SRAM, c.SRAMSize)

	cpu, err := mmio.MapDevMem(c.CPU, 0x4000)
	if err != nil {
		return err
	}
	defer cpu.Close()
	mbw, err := mmio.MapDevMem(c.Mailbox, 0x4000)
	if err != nil {
		return err
	}
	defer mbw.Close()
	sram, err := mmio.MapDevMem(c.SRAM, c.SRAMSize)
	if err != nil {
		return err
	}
	defer sram.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	mb := asc.New(mbw)
	mb.SetTrace(func(l string) { fmt.Println("smc: mbox", l) })
	go mb.Run(ctx, nil)                  // polled
	rk := rtkit.New("smc", mb, nil, nil) // the SMC's buffers live in its SRAM
	rkDone := make(chan error, 1)
	go func() { rkDone <- rk.Run(ctx) }()

	// As the driver: set the CPU's run bit whatever it reads, then Wake.
	was := cpu.Read32(asc.CPU_CONTROL)
	asc.StartCPU(cpu)
	say("CPU_CONTROL was %#x, now %#x", was, cpu.Read32(asc.CPU_CONTROL))
	t0 := time.Now()
	s, err := smc.Start(ctx, rk, sram, c.SRAM, c.SRAMSize)
	if err != nil {
		err = fmt.Errorf("%w (CPU control was %#x; %s)", err, was, mb.Diag())
		// A firmware left mid-handshake doesn't answer macsmc's wake (run 1,
		// 2026-12-02: "endpoint discovery failed: -62", then a reboot).
		// Asking it to quiesce may bring it back to where Linux's unbind
		// left it; if it doesn't answer, nothing is lost.
		say("start failed; asking the SMC to quiesce anyway, so macsmc can wake it")
		handBack(rk, nil)
		return err
	}
	in := rk.Info()
	say("ready in %v: RTKit v%d, endpoints %x", time.Since(t0).Round(time.Millisecond), in.Version, in.Endpoints)
	s.StartPump(func(f func(context.Context)) bool { go f(ctx); return true })

	failed := 0
	check := func(what string, err error) {
		if err != nil {
			failed++
			say("✗ %s: %v", what, err)
		}
	}
	if b, err := s.Read(ctx, "#KEY", 4); err == nil {
		say("keys: %d", binary.BigEndian.Uint32(b))
	} else {
		check("#KEY", err)
	}
	for _, l := range s.Devices() {
		say("%s", l)
	}
	if ctr, err := s.Clock(ctx); err == nil {
		say("CLKM %#x (%.0f s)", ctr, float64(ctr)/32768)
	} else {
		check("CLKM", err)
	}

	check("NTAP on", s.WriteFlag(ctx, "NTAP", true))
	if listen > 0 {
		say("listening %v for notifications: open/close the lid, plug/unplug power", listen)
		end := time.After(listen)
	loop:
		for {
			select {
			case ev := <-s.Events():
				say("event %#08x kind %d pressed %v", ev.Raw, ev.Kind, ev.Pressed)
			case err := <-rkDone:
				return fmt.Errorf("rtkit stopped: %v (%s)", err, mb.Diag())
			case <-end:
				break loop
			case <-ctx.Done():
				break loop
			}
		}
	}

	failed += handBack(rk, s)
	say("%s", mb.Diag())
	if failed > 0 {
		return fmt.Errorf("%d step(s) failed", failed)
	}
	return nil
}

// handBack leaves the SMC as Linux's unbind does (apple_rtkit_quiesce):
// notifications off (if the SMC endpoint is up), AP and IOP power
// QUIESCED, so macsmc's probe can wake it. Each step has its own 2 s, and
// a Ctrl-C doesn't skip them. It returns how many failed.
func handBack(rk *rtkit.RTKit, s *smc.SMC) (failed int) {
	step := func(what string, f func(context.Context) error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := f(ctx); err != nil {
			failed++
			say("✗ %s: %v", what, err)
		}
	}
	if s != nil {
		step("NTAP off", func(ctx context.Context) error { return s.WriteFlag(ctx, "NTAP", false) })
	}
	step("AP power quiesced", func(ctx context.Context) error { return rk.SetAPPower(ctx, rtkit.PwrQuiesced) })
	step("IOP power quiesced", func(ctx context.Context) error { return rk.SetIOPPower(ctx, rtkit.PwrQuiesced) })
	if failed == 0 {
		say("handed back (quiesced)")
	}
	return failed
}

// config finds the SMC and its mailbox in the device tree Linux booted
// with, as board/applem1's smcConfig does: reg-names "smc" (ASC CPU
// control) and "sram", and the first mboxes reference.
func config() (c smc.Config, smcDev, mboxDev string, err error) {
	ds, _ := filepath.Glob(filepath.Join(platform, "*"))
	var phandle []byte
	for _, d := range ds {
		if strings.Contains(prop(d, "compatible"), smc.Compatible) {
			smcDev = filepath.Base(d)
			regs, err := reg(d)
			if err != nil {
				return c, "", "", err
			}
			for i, n := range strings.Split(strings.TrimRight(prop(d, "reg-names"), "\x00"), "\x00") {
				if i >= len(regs) {
					break
				}
				switch n {
				case "smc":
					c.CPU = regs[i][0]
				case "sram":
					c.SRAM, c.SRAMSize = regs[i][0], regs[i][1]
				}
			}
			mb := []byte(prop(d, "mboxes"))
			if len(mb) >= 4 {
				phandle = mb[:4]
			}
		}
	}
	if smcDev == "" || c.CPU == 0 || c.SRAM == 0 || phandle == nil {
		return c, "", "", fmt.Errorf("no %s node with smc, sram and mboxes in %s", smc.Compatible, platform)
	}
	for _, d := range ds {
		if p := prop(d, "phandle"); p != "" && p == string(phandle) {
			regs, err := reg(d)
			if err != nil || len(regs) == 0 {
				return c, "", "", fmt.Errorf("mailbox %s: no reg (%v)", d, err)
			}
			mboxDev, c.Mailbox = filepath.Base(d), regs[0][0]
		}
	}
	if mboxDev == "" {
		return c, "", "", errors.New("the SMC's mailbox isn't a platform device")
	}
	return c, smcDev, mboxDev, nil
}

func prop(dev, name string) string {
	b, _ := os.ReadFile(filepath.Join(dev, "of_node", name))
	return string(b)
}

// reg decodes a node's reg with its parent's #address-cells/#size-cells.
func reg(dev string) ([][2]uint64, error) {
	cells := func(name string) int {
		b, err := os.ReadFile(filepath.Join(dev, "of_node", "..", name))
		if err != nil || len(b) != 4 {
			return 2
		}
		return int(binary.BigEndian.Uint32(b))
	}
	ac, sc := cells("#address-cells"), cells("#size-cells")
	b := []byte(prop(dev, "reg"))
	w := 4 * (ac + sc)
	if w == 0 || len(b)%w != 0 {
		return nil, fmt.Errorf("%s: reg of %d bytes for %d+%d cells", dev, len(b), ac, sc)
	}
	num := func(b []byte, n int) (v uint64) {
		for i := 0; i < n; i++ {
			v = v<<32 | uint64(binary.BigEndian.Uint32(b[4*i:]))
		}
		return v
	}
	var out [][2]uint64
	for ; len(b) > 0; b = b[w:] {
		out = append(out, [2]uint64{num(b, ac), num(b[4*ac:], sc)})
	}
	return out, nil
}
