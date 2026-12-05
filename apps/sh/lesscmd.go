package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"godeep/apps/less"
	"godeep/kernel/proc"
)

func init() {
	builtins["less"] = builtin{
		"less [-NSiIRFXE] [+N|+G|+/PATTERN] [FILE...]: page through files or stdin (j/k, Space/b, /search, g/G, h help, q quit)",
		lessCmd,
	}
}

func lessCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	opts, files, showHelp, err := less.ParseArgs(args)
	if err != nil {
		return err
	}
	if showHelp {
		_, err := io.WriteString(env.out(), less.UsageText)
		return err
	}

	var docs []less.Doc
	if len(files) == 0 {
		if env.In == nil {
			return errors.New(`missing filename ("less --help" for help)`)
		}
		data, err := io.ReadAll(env.In)
		if err != nil {
			return err
		}
		docs = append(docs, less.Doc{Name: "", Text: data})
	} else {
		for _, f := range files {
			if f == "-" {
				if env.In == nil {
					return errors.New("cannot read stdin from terminal")
				}
				data, err := io.ReadAll(env.In)
				if err != nil {
					return err
				}
				docs = append(docs, less.Doc{Name: "(stdin)", Text: data})
				continue
			}
			fsys, rel, err := openPath(ctx, env, f)
			if err != nil {
				return err
			}
			data, err := fs.ReadFile(fsys, rel)
			if err != nil {
				return err
			}
			docs = append(docs, less.Doc{Name: f, Text: data})
		}
	}

	// Like Linux less: if stdout is not a terminal (piped or redirected),
	// pass the contents straight through without entering interactive mode.
	isTTY := env.TTY != nil && (env.Out == nil || env.Out == env.TTY)
	if !isTTY {
		out := env.out()
		for _, d := range docs {
			if _, err := out.Write(d.Text); err != nil {
				return err
			}
		}
		return nil
	}

	raw, release, err := env.TTY.Raw()
	if err != nil {
		return err
	}
	defer release()

	t := env.TTY
	cols, rows, early := terminalSize(ctx, env, raw)
	pg := less.New(docs, opts, cols, rows)

	if opts.QuitIfOne && pg.FitsOneScreen() {
		for _, d := range docs {
			if _, err := t.Write(d.Text); err != nil {
				return err
			}
		}
		return nil
	}

	prev := make([]string, rows)
	fmt.Fprint(t, "\x1b[0m\x1b[2J")
	draw := func() {
		screen, cr, cc := pg.Screen()
		var b strings.Builder
		b.WriteString("\x1b[?25l")
		for i, row := range screen {
			if i < len(prev) && prev[i] == row {
				continue
			}
			fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[K", i+1, row)
			if i < len(prev) {
				prev[i] = row
			}
		}
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", cr+1, cc+1)
		t.Write([]byte(b.String()))
	}
	if opts.NoInit {
		defer fmt.Fprintf(t, "\x1b[%d;1H\x1b[0m\x1b[K\r\n", rows)
	} else {
		defer fmt.Fprint(t, "\x1b[0m\x1b[2J\x1b[H")
	}
	draw()

	var dec less.Decoder
	var flush <-chan time.Time
	for {
		var keys []less.Key
		if len(early) > 0 {
			for _, b := range early {
				keys = append(keys, dec.Feed(b)...)
			}
			early = nil
		} else {
			select {
			case b, ok := <-raw:
				if !ok {
					return nil
				}
				keys = dec.Feed(b)
				if b == 0x1b {
					flush = time.After(50 * time.Millisecond)
				}
			case <-flush:
				flush = nil
				keys = dec.Flush()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		for _, k := range keys {
			switch pg.Key(k) {
			case less.Quit:
				return nil
			case less.Redraw:
				prev = make([]string, rows)
				fmt.Fprint(t, "\x1b[2J")
			}
		}
		if c, r := env.TTY.Size(); c > 0 && (c != cols || r != rows) {
			cols, rows = c, r
			pg.Resize(cols, rows)
			prev = make([]string, rows)
			fmt.Fprint(t, "\x1b[2J")
		}
		draw()
	}
}
