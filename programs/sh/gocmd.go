package sh

import (
	"context"
	"strings"

	"godeep/kernel/proc"
	"godeep/programs/gocmd"
)

func init() {
	builtins["go"] = builtin{
		usage: "go <build|run|test|tool|fmt|version|env> ...: run the Go compiler inside godeep",
		run:   goCmd,
	}
}

func goCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	// Cancel promptly on ^C when running interactively in the foreground.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if env.TTY != nil && p != nil {
		intr := env.TTY.Interrupts()
		p.Go(func(gctx context.Context) {
			select {
			case <-intr:
				cancel()
			case <-runCtx.Done():
			case <-gctx.Done():
			}
		})
	}

	envMap := map[string]string{}
	if env.Sh != nil {
		env.Sh.mu.Lock()
		for k, v := range env.Sh.vars {
			envMap[k] = v
		}
		env.Sh.mu.Unlock()
	}
	for _, kv := range env.EnvVars {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			envMap[k] = v
		}
	}

	in, doneIn := env.input(runCtx)
	defer doneIn()

	var spawnGo func(func())
	if p != nil {
		spawnGo = func(fn func()) {
			p.Go(func(context.Context) { fn() })
		}
	}

	err := gocmd.Run(runCtx, gocmd.Config{
		FS:      env.FS,
		WASM:    env.WASM,
		Tools:   env.GoTools,
		Stdout:  env.out(),
		Stderr:  env.out(),
		Stdin:   in,
		Env:     envMap,
		SpawnGo: spawnGo,
	}, args)
	if runCtx.Err() != nil && ctx.Err() == nil {
		return errInterrupted
	}
	return err
}
