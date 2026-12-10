package sh

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"godeep/apps/focus"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["focus"] = builtin{"focus [status | ls | block HOST... | unblock HOST... | allow HOST... | unallow HOST... | start DURATION|until TIME | stop | check HOST]: block sites until a time you set; the lists and the timer are in godeep.db, and the block cannot be weakened before then", focusCmd}
}

func focusCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	_ = focus.SeedConfig(ctx, st)
	out := env.out()
	if len(args) == 0 || args[0] == "status" {
		return focusStatus(ctx, out, st)
	}
	now := time.Now()
	switch args[0] {
	case "ls", "list":
		if len(args) != 1 {
			return fmt.Errorf("usage: focus ls")
		}
		return focusColumns(ctx, out, st)
	case "block":
		if len(args) < 2 {
			return focusList(ctx, out, st, settings.FocusBlock, "block")
		}
		for _, h := range args[1:] {
			name, err := focus.AddBlock(ctx, st, h)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "block %s\n", name)
		}
		return focusApply(ctx, out, st)
	case "unblock":
		if len(args) < 2 {
			return fmt.Errorf("usage: focus unblock HOST...")
		}
		for _, h := range args[1:] {
			name, err := focus.RemoveBlock(ctx, st, h, now)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "unblocked %s\n", name)
		}
		return focusApply(ctx, out, st)
	case "allow":
		if len(args) < 2 {
			return focusList(ctx, out, st, settings.FocusAllow, "allow")
		}
		for _, h := range args[1:] {
			name, err := focus.AddAllow(ctx, st, h, now)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "allow %s\n", name)
		}
		return focusApply(ctx, out, st)
	case "unallow":
		if len(args) < 2 {
			return fmt.Errorf("usage: focus unallow HOST...")
		}
		for _, h := range args[1:] {
			name, err := focus.RemoveAllow(ctx, st, h)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "unallowed %s\n", name)
		}
		return focusApply(ctx, out, st)
	case "start":
		if len(args) < 2 {
			return fmt.Errorf("usage: focus start 45m | focus start until 17:00")
		}
		end, err := focus.ParseEnd(strings.Join(args[1:], " "), now)
		if err != nil {
			return err
		}
		before, err := focus.Load(ctx, st)
		if err != nil {
			return err
		}
		fresh := !before.Active || !now.Before(before.End)
		p, err := focus.Begin(ctx, st, now, end)
		if err != nil {
			return err
		}
		msg, aerr := focus.ApplyIfNeeded(ctx, st)
		if aerr != nil && fresh {
			_ = focus.AbandonStart(ctx, st)
			return aerr
		}
		fmt.Fprintf(out, "on until %s (%s left)\n", p.End.Local().Format("2006-01-02 15:04"), p.End.Sub(now).Truncate(time.Second))
		fmt.Fprintln(out, "focus stop will refuse before then")
		if msg != "" {
			fmt.Fprintln(out, msg)
		}
		if aerr != nil {
			fmt.Fprintln(out, aerr.Error())
		}
		return nil
	case "stop":
		if err := focus.End(ctx, st, now); err != nil {
			return err
		}
		fmt.Fprintln(out, "off")
		return focusApply(ctx, out, st)
	case "check":
		if len(args) != 2 {
			return fmt.Errorf("usage: focus check HOST")
		}
		p, err := focus.Load(ctx, st)
		if err != nil {
			return err
		}
		return focusCheck(out, p, args[1])
	default:
		return fmt.Errorf("usage: focus [status | ls | block HOST... | unblock HOST... | allow HOST... | unallow HOST... | start DURATION | stop | check HOST]")
	}
}

func focusStatus(ctx context.Context, out io.Writer, st *settings.Store) error {
	p, err := focus.Load(ctx, st)
	if err != nil {
		return err
	}
	now := time.Now()
	if p.Active {
		fmt.Fprintf(out, "on until %s (%s left)\n", p.End.Local().Format("2006-01-02 15:04"), p.End.Sub(now).Truncate(time.Second))
	} else if !p.End.IsZero() {
		fmt.Fprintf(out, "off (last block ended %s)\n", p.End.Local().Format("2006-01-02 15:04"))
	} else {
		fmt.Fprintln(out, "off")
	}
	fmt.Fprintf(out, "block (%d)", len(p.Block))
	if len(p.Block) == 0 {
		fmt.Fprintln(out, ": empty")
	} else {
		fmt.Fprintln(out, ": "+strings.Join(p.Block, " "))
	}
	fmt.Fprintf(out, "allow (%d)", len(p.Allow))
	if len(p.Allow) == 0 {
		fmt.Fprintln(out, ": empty")
	} else {
		fmt.Fprintln(out, ": "+strings.Join(p.Allow, " "))
	}
	fmt.Fprintln(out, focus.HostNoteStore(ctx, st))
	if ips := focus.AddressBlocks(p); len(ips) > 0 {
		fmt.Fprintf(out, "addresses, blocked in godeep's network: %s\n", strings.Join(ips, " "))
	}
	return nil
}

// focusColumns prints the block list and the allow list side by side.
func focusColumns(ctx context.Context, out io.Writer, st *settings.Store) error {
	p, err := focus.Load(ctx, st)
	if err != nil {
		return err
	}
	tw := table(out)
	fmt.Fprintln(tw, "BLOCK\tALLOW")
	n := len(p.Block)
	if len(p.Allow) > n {
		n = len(p.Allow)
	}
	for i := 0; i < n; i++ {
		var blocked, allowed string
		if i < len(p.Block) {
			blocked = p.Block[i]
		}
		if i < len(p.Allow) {
			allowed = p.Allow[i]
		}
		fmt.Fprintf(tw, "%s\t%s\n", blocked, allowed)
	}
	return tw.Flush()
}

func focusList(ctx context.Context, out io.Writer, st *settings.Store, ns, label string) error {
	items, err := st.List(ctx, ns)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintf(out, "%s list: empty\n", label)
		return nil
	}
	for _, it := range items {
		fmt.Fprintln(out, it.Key)
	}
	return nil
}

func focusCheck(out io.Writer, p focus.Policy, host string) error {
	name, err := focus.Canonical(host)
	if err != nil {
		return err
	}
	switch {
	case p.Blocks(name):
		fmt.Fprintf(out, "%s: blocked until %s\n", name, p.End.Local().Format("2006-01-02 15:04"))
	case p.Listed(name):
		fmt.Fprintf(out, "%s: on the block list, and the block is off\n", name)
	default:
		fmt.Fprintf(out, "%s: allowed\n", name)
	}
	return nil
}

// focusApply makes the whole computer match the block when this database
// has one that the computer does not. Editing a list while focus is off
// does not prompt.
func focusApply(ctx context.Context, out io.Writer, st *settings.Store) error {
	msg, err := focus.ApplyIfNeeded(ctx, st)
	if msg != "" {
		fmt.Fprintln(out, msg)
	}
	if err != nil {
		fmt.Fprintln(out, err.Error())
	}
	return nil
}
