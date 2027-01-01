// Package initd is PID 1: it starts sshd (if there is a network) and
// supervises the console shell, respawning it.
package initd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	_ "godeep/apps/calc"
	_ "godeep/apps/cliphist"
	_ "godeep/apps/clock"
	_ "godeep/apps/cron"
	_ "godeep/apps/pdfview"
	"godeep/apps/sh"
	"godeep/apps/sshd"
	_ "godeep/apps/taskmgr"
	_ "godeep/apps/winshell"
	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// consoleDesktop reports whether PID 1 should take the console for the
// graphical desktop. godeep.nodesktop leaves the console shell on the
// serial port (make check-parallels types its steps there, then starts the desktop).
func consoleDesktop(bootargs string) bool {
	return !fdt.HasArg(bootargs, "godeep.nodesktop")
}

// stepLabel is what the boot screen says while init runs an autorun line:
// a friendly name for the steps the Mac's boot runs, else the command.
func stepLabel(line string) string {
	cmd, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	switch cmd {
	case "lsdev":
		return "Counting devices"
	case "ps":
		return "Taking attendance"
	case "mem":
		return "Measuring memory"
	case "uptime":
		return "Checking the clock"
	case "sleep":
		return "Letting the gopher stretch"
	case "selftest":
		return "Testing myself"
	case "enable":
		return "Switching things on"
	case "bt":
		return "Calling Bluetooth friends"
	case "wifi":
		return "Joining Wi-Fi"
	case "":
		return "Getting ready"
	}
	return "Running " + cmd
}

// Main is PID 1: it starts sshd and the board's autorun (chains of lines
// through sh -c, shown like typed commands; see runAutorun), and without
// waiting for them the desktop if there's a display, then the console
// shell for good.
// desktop is the command line that starts the desktop ("": "desktop").
func Main(env sh.Env, version string, autorun [][]string, desktop string) proc.Main {
	if desktop == "" {
		desktop = "desktop"
	}
	return func(ctx context.Context, p *proc.Proc) error {
		if env.Net != nil {
			var log io.Writer = env.TTY
			if env.Log != nil {
				log = env.Log
			}
			cfg := sshd.Config{Net: env.Net, Shell: env, Version: version, Log: log, IPC: env.HostIPC}
			env.Table.Spawn(ctx, p.PID, proc.Spec{Name: "sshd", Stdout: env.TTY, Main: func(ctx context.Context, p *proc.Proc) error {
				err := sshd.Main(cfg)(ctx, p)
				if errors.Is(err, cap.ErrNoNetwork) {
					return nil // nothing to serve on: exit quietly
				}
				if err != nil && ctx.Err() == nil {
					fmt.Fprintf(env.TTY, "sshd: %v\n", err)
				}
				return err
			}})
		}
		// The console's text on the GPU while no program shows anything
		// there (Parallels: the firmware framebuffer is off screen).
		if env.Dev != nil {
			env.Table.Spawn(ctx, p.PID, proc.Spec{Name: "conmirror", Main: func(ctx context.Context, _ *proc.Proc) error {
				return mirrorConsole(ctx, env.Dev)
			}})
		}
		// The board's autorun: each chain in its own process, its lines in
		// order; the chains, the desktop and the console shell don't wait
		// for each other. Lines don't read the keyboard, so the desktop
		// taking it can't swallow them.
		booted := runAutorun(ctx, env, p.PID, autorun)
		// Then the startup services (Wi-Fi, Tailscale, ...): not part of
		// the boot, started once it is done.
		env.Table.Spawn(ctx, p.PID, proc.Spec{Name: "startd", Main: func(ctx context.Context, sp *proc.Proc) error {
			select {
			case <-booted:
			case <-ctx.Done():
				return nil
			}
			return startServices(ctx, env, sp.PID)
		}})
		// Launch the graphical desktop (with a terminal ready inside) by default
		// whenever a display device is present. Exiting the desktop (Super+Q)
		// falls through to the console shell below. godeep.nodesktop skips
		// this so the console shell is the serial prompt.
		if consoleDesktop(fdt.Bootargs(env.DeviceTree)) && waitForDisplay(ctx, env.Dev, 500*time.Millisecond) {
			if env.Splash != nil {
				env.Splash.Progress(0.92, "Opening the desktop") // it takes the screen from the splash
			}
			d := env.Table.Spawn(ctx, p.PID, proc.Spec{
				Name:   "desktop",
				Args:   []string{"-c", desktop},
				Stdout: env.TTY,
				Main:   sh.Main(env),
			})
			_ = d.Wait(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}

		// No desktop (or it ended): the console's text on screen again, for
		// its shell.
		if env.Splash != nil {
			env.Splash.EndSplash()
		}
		for {
			s := env.Table.Spawn(ctx, p.PID, proc.Spec{Name: "sh", Stdout: env.TTY, Main: sh.Main(env)})
			err := s.Wait(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if env.TTY.Closed() {
				return nil // console gone: shut down
			}
			if err != nil {
				fmt.Fprintf(env.TTY, "init: sh (pid %d) exited: %v; respawning\n", s.PID, err)
			} else {
				fmt.Fprintf(env.TTY, "init: sh (pid %d) exited; respawning\n", s.PID)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// runAutorun starts one process per chain and returns at once, with a
// channel closed when every chain has finished. A chain's lines run in
// order, each through sh -c and shown like a typed command; a failing
// line is reported by sh and the chain goes on.
func runAutorun(ctx context.Context, env sh.Env, ppid int, chains [][]string) <-chan struct{} {
	var wg sync.WaitGroup
	done := make(chan struct{})
	for i, chain := range chains {
		if len(chain) == 0 {
			continue
		}
		if env.Splash != nil {
			env.Splash.Progress(0.20+0.68*float64(i)/float64(len(chains)), stepLabel(chain[0]))
		}
		wg.Add(1)
		env.Table.Spawn(ctx, ppid, proc.Spec{Name: "autorun", Main: func(ctx context.Context, p *proc.Proc) error {
			defer wg.Done()
			for _, line := range chain {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if env.TTY != nil {
					fmt.Fprintf(env.TTY, "godeep$ %s\n", line)
				}
				r := env.Table.Spawn(ctx, p.PID, proc.Spec{
					Name:   "autorun",
					Args:   []string{"-c", line},
					Stdout: env.TTY,
					Main:   sh.Main(env),
				})
				_ = r.Wait(ctx)
			}
			return nil
		}})
	}
	// Waiting on the chains' processes isn't kernel work on a device, so a
	// plain goroutine would do; spawning keeps the no-bare-go rule.
	env.Table.Spawn(ctx, ppid, proc.Spec{Name: "autorun-wait", Main: func(ctx context.Context, _ *proc.Proc) error {
		wg.Wait()
		close(done)
		return nil
	}})
	return done
}

// startServices runs the startup_services table (pkg/settings
// startup.go) in waves: every service of a wave at once, each one after
// its own delay; a service waits only for the one it names in after.
func startServices(ctx context.Context, env sh.Env, ppid int) error {
	if env.FS == nil {
		return nil
	}
	st, err := sh.Store(ctx, env)
	if err != nil {
		return nil // no godeep.db: nothing to start
	}
	all, err := st.StartupServices(ctx)
	if err != nil {
		logf(env, "startd: %v", err)
		return nil
	}
	waves, skipped := settings.StartupOrder(all)
	for name, why := range skipped {
		logf(env, "startd: %s not started: %s", name, why)
	}
	finished := map[string]chan struct{}{}
	for _, wave := range waves {
		for _, v := range wave {
			finished[v.Name] = make(chan struct{})
		}
	}
	var wg sync.WaitGroup
	for _, wave := range waves {
		for _, v := range wave {
			wg.Add(1)
			env.Table.Spawn(ctx, ppid, proc.Spec{Name: "start/" + v.Name, Main: func(ctx context.Context, p *proc.Proc) error {
				defer wg.Done()
				defer close(finished[v.Name])
				if v.After != "" {
					select {
					case <-finished[v.After]:
					case <-ctx.Done():
						return nil
					}
				}
				if v.Delay > 0 {
					t := time.NewTimer(v.Delay)
					select {
					case <-t.C:
					case <-ctx.Done():
						t.Stop()
						return nil
					}
				}
				if env.TTY != nil {
					fmt.Fprintf(env.TTY, "godeep$ %s\n", v.Run)
				}
				r := env.Table.Spawn(ctx, p.PID, proc.Spec{Name: v.Name, Args: []string{"-c", v.Run}, Stdout: env.TTY, Main: sh.Main(env)})
				return r.Wait(ctx)
			}})
		}
	}
	wg.Wait()
	return nil
}

func logf(env sh.Env, format string, args ...any) {
	if env.Log != nil {
		env.Log.Printf(format, args...)
	} else if env.TTY != nil {
		fmt.Fprintf(env.TTY, format+"\n", args...)
	}
}

// mirrorer is the framebuffer console's device service (simplefb).
type mirrorer interface {
	Mirror(ctx context.Context, d gpu.Display) error
}

// mirrorConsole mirrors the console onto a display that keeps a
// background (virtio-gpu), finding them again after either restarts.
func mirrorConsole(ctx context.Context, mgr *dev.Manager) error {
	for {
		var con mirrorer
		var disp gpu.Display
		for _, s := range mgr.List() {
			if s.State != dev.Ready {
				continue
			}
			if m, ok := s.Service.(mirrorer); ok {
				con = m
			} else if d, ok := s.Service.(gpu.Display); ok {
				if _, bg := d.(gpu.Backgrounder); bg {
					disp = d
				}
			}
		}
		if con != nil && disp != nil {
			_ = con.Mirror(ctx, disp)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

func waitForDisplay(ctx context.Context, mgr *dev.Manager, timeout time.Duration) bool {
	if mgr == nil || len(mgr.List()) == 0 {
		return false
	}
	deadline := time.Now().Add(timeout)
	for {
		for _, s := range mgr.List() {
			if _, ok := s.Service.(gpu.Display); ok && s.State == dev.Ready {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}
