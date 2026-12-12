package sh

import (
	"context"
	"fmt"
	"io"
	"strings"

	"godeep/apps/tableshell"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["tableshell"] = builtin{
		usage: "tableshell [-c CMD]: zsh-like SQLite-backed shell (stdin/stdout/stderr rows, 1-level nested tables, 4 GiB LRU cache, command header tabbing)",
		run:   tableshellCmd,
	}
}

func tableshellCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	var store *tableshell.Store
	if vol, err := godeepData(ctx, env); err == nil {
		if st, err := tableshell.OpenVolume(vol, settings.File); err == nil {
			store = st
		}
	}
	if store == nil {
		var err error
		store, err = tableshell.OpenMemory()
		if err != nil {
			return err
		}
	}
	defer store.Close()

	sh := tableshell.New(tableshell.Config{
		Store: store,
		TTY:   env.TTY,
		Out:   env.out(),
		Exec: func(execCtx context.Context, line string, stdout, stderr io.Writer) error {
			sub := env
			sub.Out = stdout
			err := runLine(execCtx, sub, p, line)
			if err != nil {
				fmt.Fprintln(stderr, err.Error())
			}
			return err
		},
	})

	if len(args) >= 2 && args[0] == "-c" {
		return sh.ExecuteLine(ctx, strings.Join(args[1:], " "))
	}
	return sh.Run(ctx)
}
