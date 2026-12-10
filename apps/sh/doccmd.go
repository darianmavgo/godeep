package sh

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/doc"
	"godeep/apps/doc/docgio"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["doc"] = builtin{"doc [TITLE|ID] | doc new TITLE | doc rm ID: documents kept as tables in godeep.db (a row per line, a SQLite table per multi-column table); in a desktop terminal it opens a window, else it edits on the terminal. No argument lists them", docCmd}
}

func docCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	out := env.out()
	if len(args) == 0 {
		all, err := st.Docs(ctx)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			fmt.Fprintln(out, "no documents yet: doc TITLE makes one")
			return nil
		}
		for _, d := range all {
			fmt.Fprintf(out, "%4d  %-40s %-16s %s\n", d.ID, d.Title, d.LinesTable, d.Updated.Local().Format("2006-01-02 15:04"))
		}
		return nil
	}
	var d *settings.Doc
	switch {
	case args[0] == "rm" && len(args) == 2:
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return fmt.Errorf("doc rm: %q is not an id (doc lists them)", args[1])
		}
		return st.DeleteDoc(ctx, id)
	case args[0] == "new" && len(args) > 1:
		if d, err = st.NewDoc(ctx, strings.Join(args[1:], " ")); err != nil {
			return err
		}
	default:
		title := strings.Join(args, " ")
		if id, err := strconv.ParseInt(title, 10, 64); err == nil {
			if d, err = st.Doc(ctx, id); err != nil {
				return err
			}
			break
		}
		var ok bool
		if d, ok, err = st.FindDoc(ctx, title); err != nil {
			return err
		} else if !ok {
			if d, err = st.NewDoc(ctx, title); err != nil {
				return err
			}
		}
	}
	if env.OpenGio != nil && env.In == nil && env.Out == nil {
		return openDocWindow(ctx, st, d, env.OpenGio)
	}
	ed := doc.New(d)
	save := func(ctx context.Context) error {
		d.Title = ed.Title()
		return st.SaveDoc(ctx, d)
	}
	return docTerminal(ctx, env, ed, save)
}

// openDocWindow shows d in a Gio window of the desktop (open is
// Env.OpenGio), saving as it is edited and when the window closes.
func openDocWindow(ctx context.Context, st *settings.Store, d *settings.Doc, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	ed := doc.New(d)
	return open(ctx, "doc · "+d.Title, func(th *material.Theme, close func()) GioApp {
		return docgio.New(th, ed, func() error {
			// Still written while the window closes.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			d.Title = ed.Title()
			return st.SaveDoc(ctx, d)
		}, close)
	})
}

// latestDoc is the document changed last, or a new one when there is none
// (the App Menu's Doc).
func latestDoc(ctx context.Context, st *settings.Store) (*settings.Doc, error) {
	all, err := st.Docs(ctx)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return st.NewDoc(ctx, "Untitled")
	}
	return st.Doc(ctx, all[0].ID)
}

// docTerminal edits on the terminal: ^S saves, ^Q quits (saving), and it
// saves a second after the last change.
func docTerminal(ctx context.Context, env Env, ed *doc.Editor, save func(context.Context) error) error {
	if env.TTY == nil || env.In != nil || env.Out != nil {
		return errors.New("doc needs the terminal or a desktop (not a pipe or redirection)")
	}
	raw, release, err := env.TTY.Raw()
	if err != nil {
		return err
	}
	defer release()
	t := env.TTY
	cols, rows, early := terminalSize(ctx, env, raw)
	saveErr := ""
	persist := func() {
		if !ed.Dirty {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := save(ctx); err != nil {
			saveErr = err.Error()
			return
		}
		saveErr = ""
		ed.MarkSaved()
	}
	defer persist()

	var prev []string
	top := 0
	fmt.Fprint(t, "\x1b[0m\x1b[2J")
	draw := func() {
		g := doc.GutterWidth(len(ed.Doc.Lines))
		v := ed.Layout(func(string) int { return max(8, cols-g) })
		top = doc.Scroll(top, v.CurRow, rows-1, len(v.Rows))
		ed.Page = max(1, rows-2)
		state := "saved"
		if ed.Dirty {
			state = "edited"
		}
		if saveErr != "" {
			state = "not saved: " + saveErr
		}
		status := fmt.Sprintf(" %s · %s · ^S save ^Q quit ^T table · Alt+1-3 headings", ed.Title(), state)
		if ed.Note != "" {
			status += " · " + ed.Note
		}
		screen, cr, cc := doc.Screen(v, len(ed.Doc.Lines), cols, rows, top, status)
		var b strings.Builder
		b.WriteString("\x1b[?25l")
		for i, row := range screen {
			if i < len(prev) && prev[i] == row {
				continue
			}
			fmt.Fprintf(&b, "\x1b[%d;1H%s", i+1, row)
		}
		prev = screen
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", cr+1, cc+1)
		t.Write([]byte(b.String()))
	}
	defer fmt.Fprint(t, "\x1b[0m\x1b[2J\x1b[H\x1b[?25h")
	draw()

	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var dec doc.Decoder
	var flush <-chan time.Time
	var changed time.Time
	for {
		var keys []doc.Key
		if len(early) > 0 {
			for _, b := range early {
				keys = append(keys, dec.Feed(b)...)
			}
			early = nil
		} else {
			select {
			case b := <-raw:
				keys = dec.Feed(b)
				if b == 0x1b {
					flush = time.After(50 * time.Millisecond)
				}
			case <-flush:
				flush = nil
				keys = dec.Flush()
			case <-tick.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		for _, k := range keys {
			switch {
			case k.Ctrl && !k.Shift && k.Rune == 's':
				persist()
			case k.Ctrl && k.Rune == 'q', k.Ctrl && k.Rune == 'c':
				return nil // the deferred persist saves
			case k.Name == "Escape":
			default:
				ed.Key(k)
				if ed.Dirty {
					changed = time.Now()
				}
			}
		}
		if ed.Dirty && time.Since(changed) >= time.Second {
			persist()
		}
		if c, r := env.TTY.Size(); c > 0 && (c != cols || r != rows) {
			cols, rows = c, r
			prev = nil
			fmt.Fprint(t, "\x1b[0m\x1b[2J")
		}
		draw()
	}
}
