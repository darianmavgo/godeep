package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
)

// enable: features the board left off at boot (dev.Features), turned on
// from the shell. The Mac boots on one core without its GPU driver;
// `enable smp` releases the other cores, `enable agx` starts the GPU.

func init() {
	builtins["enable"] = builtin{"enable [FEATURE...]: list the board's optional features (smp, agx...), or turn them on", enableCmd}
	builtins["probe"] = builtin{"probe FEATURE: turn a feature on one step at a time, saving each step to the log disk before taking it (for one that resets the machine: smp)", probeCmd}
}

func boardFeatures(env Env) []dev.Feature {
	if env.Dev == nil {
		return nil
	}
	var fs []dev.Feature
	for _, s := range env.Dev.List() {
		if f, ok := s.Service.(dev.Features); ok && s.State == dev.Ready {
			fs = append(fs, f.Features()...)
		}
	}
	return fs
}

func enableCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	fs := boardFeatures(env)
	if len(args) == 0 {
		if len(fs) == 0 {
			fmt.Fprintln(env.out(), "this board has no optional features")
			return nil
		}
		w := table(env.out())
		fmt.Fprintln(w, "FEATURE\tSTATE\tDESCRIPTION")
		for _, f := range fs {
			fmt.Fprintf(w, "%s\t%s\t%s\n", f.Name(), f.State(), f.Help())
		}
		return w.Flush()
	}
	if env.NoPower {
		return errors.New("not permitted")
	}
	var errs []error
	for _, a := range args {
		var f dev.Feature
		var names []string
		for _, x := range fs {
			names = append(names, x.Name())
			if x.Name() == a {
				f = x
			}
		}
		if f == nil {
			errs = append(errs, fmt.Errorf("%s: no such feature (this board has: %s)", a, dash(strings.Join(names, ", "))))
			continue
		}
		if err := f.Enable(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a, err))
			continue
		}
		fmt.Fprintf(env.out(), "%s: %s\n", a, f.State())
	}
	return errors.Join(errs...)
}

// probeSaveWait is how long probe waits for the log disk (logd mounts it
// a few seconds into the boot) before it refuses to start.
const probeSaveWait = 60 * time.Second

// probeCmd runs a dev.Prober: each step goes into the kernel log and onto
// the log disk before the board takes it, so after a reset the last line
// of godeep/log.txt names the step that did it.
func probeCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: probe FEATURE")
	}
	if env.NoPower {
		return errors.New("not permitted")
	}
	var f dev.Feature
	var names []string
	for _, x := range boardFeatures(env) {
		if _, ok := x.(dev.Prober); ok {
			names = append(names, x.Name())
			if x.Name() == args[0] {
				f = x
			}
		}
	}
	if f == nil {
		return fmt.Errorf("%s: no feature to probe (this board can probe: %s)", args[0], dash(strings.Join(names, ", ")))
	}
	if env.Log == nil || env.SaveLog == nil {
		return errors.New("no log disk: a probe's steps would be lost with the machine")
	}
	name := f.Name()
	save := func(wait time.Duration) error {
		deadline := time.Now().Add(wait)
		for {
			err := env.SaveLog(ctx)
			if err == nil || time.Now().After(deadline) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	step := func(msg string) error {
		env.Log.Printf("probe %s: %s", name, msg)
		return save(5 * time.Second)
	}
	env.Log.Printf("probe %s: waiting for the log disk", name)
	if err := save(probeSaveWait); err != nil {
		return fmt.Errorf("probe %s: can't save the log, not starting: %w", name, err)
	}
	err := f.(dev.Prober).Probe(ctx, step)
	if err != nil {
		step("FAILED: " + err.Error())
		return fmt.Errorf("probe %s: %w", name, err)
	}
	step("DONE: " + f.State())
	return nil
}
