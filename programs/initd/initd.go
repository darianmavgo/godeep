// Package initd is PID 1: it starts sshd (if there is a network) and
// supervises the console shell, respawning it.
package initd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"godeep/kernel/cap"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/programs/sh"
	"godeep/programs/sshd"
)

func Main(env sh.Env, version string) proc.Main {
	return func(ctx context.Context, p *proc.Proc) error {
		if env.Net != nil {
			var log io.Writer = env.TTY
			if env.Log != nil {
				log = env.Log
			}
			cfg := sshd.Config{Net: env.Net, Shell: env, Version: version, Log: log}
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
		// Launch the graphical desktop (with a terminal ready inside) by default
		// whenever a display device is present. Exiting the desktop (Super+Q)
		// falls through to the console shell below.
		if waitForDisplay(ctx, env.Dev, 500*time.Millisecond) {
			d := env.Table.Spawn(ctx, p.PID, proc.Spec{
				Name:   "desktop",
				Args:   []string{"-c", "desktop"},
				Stdout: env.TTY,
				Main:   sh.Main(env),
			})
			_ = d.Wait(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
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
