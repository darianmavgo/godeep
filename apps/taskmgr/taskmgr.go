package taskmgr

import (
	"context"
	"fmt"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "taskmgr",
		Usage: "taskmgr [--once] [--sort pid|name|goroutines] [--filter TEXT]: inspect running processes and goroutines",
		Main:  Run,
	})
}

// Run is the built-in program entry point for `taskmgr`.
func Run(ctx context.Context, p *proc.Proc) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	sortKey := SortByPID
	desc := false
	filter := ""

	for i := 0; i < len(p.Args); i++ {
		arg := p.Args[i]
		switch {
		case arg == "--once" || arg == "-1":
			// Default in CLI mode.
		case arg == "--desc":
			desc = true
		case arg == "--sort" && i+1 < len(p.Args):
			i++
			var ok bool
			sortKey, ok = parseSortKey(p.Args[i])
			if !ok {
				return fmt.Errorf("taskmgr: unknown sort key %q (use pid, name, or goroutines)", p.Args[i])
			}
		case strings.HasPrefix(arg, "--sort="):
			val := strings.TrimPrefix(arg, "--sort=")
			var ok bool
			sortKey, ok = parseSortKey(val)
			if !ok {
				return fmt.Errorf("taskmgr: unknown sort key %q (use pid, name, or goroutines)", val)
			}
		case arg == "--filter" && i+1 < len(p.Args):
			i++
			filter = p.Args[i]
		case strings.HasPrefix(arg, "--filter="):
			filter = strings.TrimPrefix(arg, "--filter=")
		default:
			return fmt.Errorf("usage: taskmgr [--once] [--sort pid|name|goroutines] [--desc] [--filter TEXT]")
		}
	}

	rows := Collect(nil, proc.Snapshot())
	rows = FilterAndSort(rows, filter, sortKey, desc)
	return FormatTable(p.Stdout, rows)
}

func parseSortKey(s string) (SortKey, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pid":
		return SortByPID, true
	case "name":
		return SortByName, true
	case "goroutines", "g", "gr":
		return SortByGoroutines, true
	default:
		return SortByPID, false
	}
}
