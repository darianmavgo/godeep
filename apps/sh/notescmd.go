package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/apps/edit"
	"godeep/apps/notes"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

func init() {
	builtins["notes"] = builtin{"notes: your notes, kept in godeep.db: a list beside an editor, saved as you type (^N new, ^D delete, Esc list, ^Q quit)", notesCmd}
}

// notesPkg is the notes' namespace in godeep.db (one row per note).
const notesPkg = "godeep/apps/notes"

// notesCmd runs apps/notes on the terminal; the desktop opens it on
// workspace 1 beside the first terminal.
func notesCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: notes")
	}
	if env.TTY == nil || env.In != nil || env.Out != nil {
		return errors.New("notes needs the terminal (not a pipe or redirection)")
	}
	var table *settings.Table[notes.Note]
	var stored []notes.Note
	warn := ""
	if st, err := godeepDB(ctx, env); err != nil {
		warn = "not saving: " + err.Error()
	} else {
		t := settings.ForPackage[notes.Note](st, notesPkg)
		if stored, err = t.All(ctx); err != nil {
			warn = "not saving: " + err.Error()
		} else {
			table = &t
		}
	}

	raw, release, err := env.TTY.Raw()
	if err != nil {
		return err
	}
	defer release()
	t := env.TTY
	cols, rows, early := terminalSize(ctx, env, raw)
	app := notes.New(stored, cols, rows, time.Now())
	if warn != "" {
		app.Message(warn)
	}
	persist := func() {
		save, del := app.Pending()
		if table == nil || len(save)+len(del) == 0 {
			return
		}
		// Still written when ctx ends (the window closed): what was typed is kept.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		for _, n := range save {
			if err := table.Put(ctx, n.ID, n); err != nil {
				app.Message("not saved: " + err.Error())
			}
		}
		for _, id := range del {
			if err := table.Delete(ctx, id); err != nil {
				app.Message("not deleted: " + err.Error())
			}
		}
	}

	var prev []string
	fmt.Fprint(t, "\x1b[0m\x1b[2J")
	draw := func() {
		screen, cr, cc, show := app.Screen()
		var b strings.Builder
		b.WriteString("\x1b[?25l")
		for i, row := range screen {
			if i < len(prev) && prev[i] == row {
				continue
			}
			fmt.Fprintf(&b, "\x1b[%d;1H%s", i+1, row)
		}
		prev = screen
		if show {
			fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", cr+1, cc+1)
		}
		t.Write([]byte(b.String()))
	}
	defer fmt.Fprint(t, "\x1b[0m\x1b[2J\x1b[H\x1b[?25h")
	draw()

	tick := time.NewTicker(250 * time.Millisecond) // autosave and resizes
	defer tick.Stop()
	var dec edit.Decoder
	var flush <-chan time.Time // a lone ESC waits briefly for the rest
	for {
		var keys []edit.Key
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
				app.Key(edit.Key{Code: edit.CtrlQ}, time.Now()) // keep what was typed
				persist()
				return ctx.Err()
			}
		}
		for _, k := range keys {
			if app.Key(k, time.Now()) {
				persist()
				return nil
			}
		}
		app.Tick(time.Now())
		persist()
		if c, r := env.TTY.Size(); c > 0 && (c != cols || r != rows) { // the window was tiled or resized
			cols, rows = c, r
			app.Resize(cols, rows)
			prev = nil
			fmt.Fprint(t, "\x1b[0m\x1b[2J")
		}
		draw()
	}
}
