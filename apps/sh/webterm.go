package sh

import (
	"context"

	"godeep/apps/gomium"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["webterm"] = builtin{
		"webterm [FLAGS] [URL]: pure-Go browser dev-loop & JS console terminal (eval, console, errors, net, dom, click, type, shot, cookies, storage)",
		webtermCmd,
	}
}

func webtermCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	opts, err := gomium.ParseWebTermArgs(args)
	if err != nil {
		return err
	}
	return gomium.RunWebTerm(ctx, opts, webTermEnv(ctx, env, p, opts.NoDB))
}

// webTermEnv is what a page without a window uses of the shell.
func webTermEnv(ctx context.Context, env Env, p *proc.Proc, noDB bool) gomium.WebTermEnv {
	var st *settings.Store
	if !noDB {
		st, _ = godeepDB(ctx, env)
	}
	return gomium.WebTermEnv{
		In:        env.In,
		Out:       env.out(),
		Err:       env.errOut(),
		ReadFile:  gomiumRead(env),
		WriteFile: func(p string, data []byte) error { return writeShellFile(ctx, env, p, data) },
		Dial:      gomiumDial(env),
		Now:       wallNow(env),
		Store:     st,
		TTY:       env.TTY != nil,
		Spawn:     spawnOn(p),
	}
}

// spawnOn starts background work on p, or as the callee likes without one.
func spawnOn(p *proc.Proc) func(func(context.Context)) {
	if p == nil {
		return nil
	}
	return func(fn func(context.Context)) { p.Go(fn) }
}
