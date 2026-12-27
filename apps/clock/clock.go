package clock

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
		Name:  "clock",
		Usage: "clock [cal [YYYY-MM] | event list|add|rm | timer DURATION]: clock, calendar, and countdown timer",
		Main:  clockMain,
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

func clockMain(ctx context.Context, p *proc.Proc) error {
	now := time.Now()
	if len(p.Args) == 0 {
		_, err := fmt.Fprintln(p.Stdout, now.Format("Mon 2006-01-02 15:04:05 MST"))
		return err
	}

	switch p.Args[0] {
	case "cal":
		year, month := now.Year(), now.Month()
		if len(p.Args) > 2 {
			return errors.New("usage: clock cal [YYYY-MM]")
		}
		if len(p.Args) == 2 {
			t, err := time.Parse("2006-01", p.Args[1])
			if err != nil {
				return fmt.Errorf("clock cal: invalid month %q (want YYYY-MM)", p.Args[1])
			}
			year, month = t.Year(), t.Month()
		}
		_, err := fmt.Fprint(p.Stdout, FormatCalendar(year, month, now))
		return err

	case "event":
		return runEventCLI(ctx, p, p.Args[1:])

	case "timer":
		if len(p.Args) != 2 {
			return errors.New("usage: clock timer DURATION")
		}
		d, err := time.ParseDuration(p.Args[1])
		if err != nil || d < 0 {
			return fmt.Errorf("clock timer: invalid duration %q", p.Args[1])
		}
		return runTimerCLI(ctx, p, d)

	default:
		return fmt.Errorf("clock: unknown subcommand %q (want cal, event, timer)", p.Args[0])
	}
}

func runEventCLI(ctx context.Context, p *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: clock event list [YYYY-MM-DD] | add YYYY-MM-DD TITLE [TIME] | rm ID")
	}
	es := NewEventStore(openSettingsStore(ctx))
	if err := es.Load(ctx); err != nil {
		return err
	}

	switch args[0] {
	case "list":
		var list []Event
		if len(args) >= 2 {
			list = es.ListByDate(args[1])
		} else {
			list = es.List()
		}
		if len(list) == 0 {
			_, err := fmt.Fprintln(p.Stdout, "no events")
			return err
		}
		for _, ev := range list {
			if ev.Time != "" {
				fmt.Fprintf(p.Stdout, "%d\t%s\t%s\t%s\n", ev.ID, ev.Date, ev.Time, ev.Title)
			} else {
				fmt.Fprintf(p.Stdout, "%d\t%s\t%s\n", ev.ID, ev.Date, ev.Title)
			}
		}
		return nil

	case "add":
		if len(args) < 3 {
			return errors.New("usage: clock event add YYYY-MM-DD TITLE [TIME]")
		}
		date := args[1]
		var title, evTime string
		if len(args) >= 4 && strings.Contains(args[len(args)-1], ":") {
			evTime = args[len(args)-1]
			title = strings.Join(args[2:len(args)-1], " ")
		} else {
			title = strings.Join(args[2:], " ")
		}
		ev, err := es.Add(ctx, date, title, evTime)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(p.Stdout, "added event %d: %s %s\n", ev.ID, ev.Date, ev.Title)
		return err

	case "rm":
		if len(args) != 2 {
			return errors.New("usage: clock event rm ID")
		}
		id, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("clock event rm: invalid id %q", args[1])
		}
		removed, err := es.Remove(ctx, id)
		if err != nil {
			return err
		}
		if !removed {
			return fmt.Errorf("clock event rm: event %d not found", id)
		}
		_, err = fmt.Fprintf(p.Stdout, "removed event %d\n", id)
		return err

	default:
		return fmt.Errorf("clock event: unknown action %q (want list, add, rm)", args[0])
	}
}

func runTimerCLI(ctx context.Context, p *proc.Proc, d time.Duration) error {
	if d == 0 {
		_, err := fmt.Fprintln(p.Stdout, "timer done!")
		return err
	}
	fmt.Fprintf(p.Stdout, "timer started: %s\n", d)
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		_, err := fmt.Fprintln(p.Stdout, "timer done!")
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
