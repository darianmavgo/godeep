package cliphist

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "cliphist",
		Usage: "cliphist list [QUERY] | add TEXT | pin ID | rm ID | clear | emoji [QUERY]",
		Main:  Run,
	})
}

// Run is the built-in program entry point for `cliphist`.
func Run(ctx context.Context, p *proc.Proc) error {
	return RunWithStore(ctx, NewStore(nil), p.Args, p.Stdout)
}

// RunWithStore executes a cliphist CLI subcommand against store, writing output to w.
func RunWithStore(ctx context.Context, store *Store, args []string, w io.Writer) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if store == nil {
		store = NewStore(nil)
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	sub := strings.ToLower(args[0])
	rest := args[1:]

	switch sub {
	case "list", "ls":
		query := strings.Join(rest, " ")
		entries := store.Search(query)
		return formatEntries(w, entries)

	case "add":
		text := strings.Join(rest, " ")
		if text == "" {
			return fmt.Errorf("usage: cliphist add TEXT")
		}
		e, err := store.Add(ctx, text)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "added #%d\n", e.ID)
		return nil

	case "pin":
		if len(rest) != 1 {
			return fmt.Errorf("usage: cliphist pin ID")
		}
		id, err := strconv.Atoi(rest[0])
		if err != nil {
			return fmt.Errorf("cliphist: invalid id %q", rest[0])
		}
		pinned, found, err := store.TogglePin(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("cliphist: entry %d not found", id)
		}
		if pinned {
			fmt.Fprintf(w, "pinned #%d\n", id)
		} else {
			fmt.Fprintf(w, "unpinned #%d\n", id)
		}
		return nil

	case "rm", "del", "delete":
		if len(rest) != 1 {
			return fmt.Errorf("usage: cliphist rm ID")
		}
		id, err := strconv.Atoi(rest[0])
		if err != nil {
			return fmt.Errorf("cliphist: invalid id %q", rest[0])
		}
		found, err := store.Remove(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("cliphist: entry %d not found", id)
		}
		fmt.Fprintf(w, "removed #%d\n", id)
		return nil

	case "clear":
		if err := store.Clear(ctx); err != nil {
			return err
		}
		fmt.Fprintln(w, "cleared unpinned entries")
		return nil

	case "emoji":
		query := strings.Join(rest, " ")
		results := SearchEmoji(query, "")
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		for _, em := range results {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", em.Char, em.Name, em.Category)
		}
		return tw.Flush()

	default:
		return fmt.Errorf("usage: cliphist list [QUERY] | add TEXT | pin ID | rm ID | clear | emoji [QUERY]")
	}
}

func formatEntries(w io.Writer, entries []Entry) error {
	if len(entries) == 0 {
		_, err := fmt.Fprintln(w, "(empty)")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tPIN\tTEXT")
	for _, e := range entries {
		pin := ""
		if e.Pinned {
			pin = "📌"
		}
		preview := strings.ReplaceAll(e.Text, "\n", "↵")
		if len(preview) > 80 {
			preview = preview[:77] + "..."
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\n", e.ID, pin, preview)
	}
	return tw.Flush()
}
