package cron

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func init() {
	prog.Register(prog.Program{
		Name:  "cron",
		Usage: "cron list | add EXPR COMMAND... | rm ID | next EXPR [N] | run: scheduled task runner",
		Main:  cronMain,
	})
}

func openSettingsStore(ctx context.Context) *settings.Store {
	ns, ok := vfs.FromContext(ctx)
	if !ok || ns == nil {
		return nil
	}
	for _, volName := range []string{"GODEEPDATA:", "ram:"} {
		vol, _, err := ns.Resolve(ctx, volName)
		if err == nil && vol != nil && vfs.IsWritable(vol) {
			return settings.Open(vol)
		}
	}
	return nil
}

func cronMain(ctx context.Context, p *proc.Proc) error {
	if len(p.Args) == 0 {
		return errors.New("usage: cron list | add EXPR COMMAND... | rm ID | next EXPR [N] | run")
	}

	switch p.Args[0] {
	case "list":
		st := NewStore(openSettingsStore(ctx))
		if err := st.Load(ctx); err != nil {
			return err
		}
		jobs := st.List()
		if len(jobs) == 0 {
			_, err := fmt.Fprintln(p.Stdout, "no cron jobs")
			return err
		}
		for _, j := range jobs {
			state := "enabled"
			if !j.Enabled {
				state = "disabled"
			}
			fmt.Fprintf(p.Stdout, "%d\t%s\t%s\t%s\n", j.ID, state, j.Expr, j.Command)
		}
		return nil

	case "add":
		if len(p.Args) < 3 {
			return errors.New("usage: cron add EXPR COMMAND...")
		}
		st := NewStore(openSettingsStore(ctx))
		if err := st.Load(ctx); err != nil {
			return err
		}
		j, err := st.Add(ctx, p.Args[1], strings.Join(p.Args[2:], " "))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(p.Stdout, "added job %d: %s -> %s\n", j.ID, j.Expr, j.Command)
		return err

	case "rm":
		if len(p.Args) != 2 {
			return errors.New("usage: cron rm ID")
		}
		id, err := strconv.Atoi(p.Args[1])
		if err != nil {
			return fmt.Errorf("cron rm: invalid id %q", p.Args[1])
		}
		st := NewStore(openSettingsStore(ctx))
		if err := st.Load(ctx); err != nil {
			return err
		}
		removed, err := st.Remove(ctx, id)
		if err != nil {
			return err
		}
		if !removed {
			return fmt.Errorf("cron rm: job %d not found", id)
		}
		_, err = fmt.Fprintf(p.Stdout, "removed job %d\n", id)
		return err

	case "next":
		if len(p.Args) < 2 || len(p.Args) > 3 {
			return errors.New("usage: cron next EXPR [N]")
		}
		sc, err := Parse(p.Args[1])
		if err != nil {
			return err
		}
		n := 1
		if len(p.Args) == 3 {
			n, err = strconv.Atoi(p.Args[2])
			if err != nil || n < 1 {
				return fmt.Errorf("cron next: invalid count %q", p.Args[2])
			}
		}
		cur := time.Now()
		for i := 0; i < n; i++ {
			next := sc.Next(cur)
			if next.IsZero() {
				return errors.New("cron next: no upcoming match")
			}
			fmt.Fprintln(p.Stdout, next.Format(time.RFC3339))
			cur = next
		}
		return nil

	case "run":
		return runScheduler(ctx, p, NewStore(openSettingsStore(ctx)), time.Minute)

	default:
		return fmt.Errorf("cron: unknown subcommand %q", p.Args[0])
	}
}

func runScheduler(ctx context.Context, p *proc.Proc, st *Store, tickInterval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := st.Load(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			if err := st.Load(ctx); err != nil {
				return err
			}
			for _, j := range st.List() {
				if !j.Enabled {
					continue
				}
				sc, err := Parse(j.Expr)
				if err != nil {
					continue
				}
				if sc.Matches(now) {
					fmt.Fprintf(p.Stdout, "[cron] %s job #%d: %s\n", now.Format(time.RFC3339), j.ID, j.Command)
				}
			}
		}
	}
}
