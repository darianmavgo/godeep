package sh

import (
	"context"

	"godeep/apps/gofar"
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
	opts, err := gofar.ParseWebTermArgs(args)
	if err != nil {
		return err
	}
	read, _ := gofarIO(env)
	var st *settings.Store
	if !opts.NoDB {
		st, _ = godeepDB(ctx, env)
	}
	return gofar.RunWebTerm(ctx, opts, gofar.WebTermEnv{
		In:        env.In,
		Out:       env.out(),
		Err:       env.errOut(),
		ReadFile:  read,
		WriteFile: func(p string, data []byte) error { return writeShellFile(ctx, env, p, data) },
		Dial:      gofarDial(env),
		Now:       wallNow(env),
		Store:     st,
		TTY:       env.TTY != nil,
		Spawn:     spawnOn(p),
	})
}

// spawnOn starts background work on p, or as the callee likes without one.
func spawnOn(p *proc.Proc) func(func(context.Context)) {
	if p == nil {
		return nil
	}
	return func(fn func(context.Context)) { p.Go(fn) }
}
