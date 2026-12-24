package sh

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"gioui.org/widget/material"

	"godeep/apps/sqliter"
	"godeep/apps/sqliter/sqlitergio"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func init() {
	builtins["gotable"] = builtin{"gotable [FILE.db]: Sqliter, which took the place of GoTable", sqliterCmd}
	builtins["sqliter"] = builtin{
		"sqliter [FILE.db[/TABLE[/COLUMNS]][?COLUMN=VALUE]]: Sqliter, the tables of a SQLite file (a window in the desktop, else text); godeep.db without a file",
		sqliterCmd,
	}
}

// sqliterHome is what Sqliter opens without a target.
const sqliterHome = "/Volumes/GODEEPDATA/godeep/godeep.db"

func sqliterCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	target := sqliterHome
	if len(args) > 0 {
		target = strings.Join(args, " ")
	}
	if env.inWindow() {
		return openSqliterWindow(ctx, env, target, env.OpenGio)
	}
	g, err := sqliter.Open(ctx, target, sqliterSource(env))
	if err != nil {
		return err
	}
	return g.WriteText(env.out())
}

// sqliterSource opens the files that the shell can name.
func sqliterSource(env Env) sqliter.Source {
	return func(ctx context.Context, path string, mode sqliter.Mode) (*sqliter.DB, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		vol, ok := f.(vfs.Volume)
		if !ok {
			return nil, fmt.Errorf("%s: not on a volume", path)
		}
		return sqliter.OnVolume(vol, rel, mode)
	}
}

// openSqliterWindow opens Sqliter on target in a window of the desktop (open
// is Env.OpenGio).
func openSqliterWindow(ctx context.Context, env Env, target string, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	src := sqliterSource(env)
	return open(ctx, "Sqliter", func(th *material.Theme, close func()) GioApp {
		return sqlitergio.New(th, sqlitergio.Options{
			Open: func(ctx context.Context, target string) (*sqliter.Grid, error) {
				return sqliter.Open(ctx, target, src)
			},
			Run: func(ctx context.Context, file, sql string, mode sqliter.Mode) (*sqliter.Grid, error) {
				return sqliter.Run(ctx, file, sql, mode, src)
			},
			New:   func(ctx context.Context, file string) error { return sqliter.New(ctx, file, src) },
			Go:    proc.Kthread,
			Close: close,
		}, target)
	})
}

// openSqliter opens a Sqliter window on target.
func (dk *desktop) openSqliter(ctx context.Context, target string) {
	err := openSqliterWindow(ctx, dk.env, target, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
		return dk.openGioApp(name, mk)
	})
	if err != nil {
		_ = dk.m.SetOverlay(ctx, "Sqliter", []string{"", "  " + err.Error()})
	}
}

// sqliterTarget reports whether target, an address in the browser, is a SQLite
// file that is there, and gives it as Sqliter takes it. Bookmarks and history
// from when the browser showed the tables have "godeep.db" and
// godeep://banquet/ addresses.
func sqliterTarget(ctx context.Context, env Env, target string) (string, bool) {
	target = strings.TrimPrefix(target, "godeep://banquet/")
	if rest, ok := strings.CutPrefix(target, "file://"); ok {
		p, err := url.PathUnescape(rest)
		if err != nil {
			return "", false
		}
		target = p
	}
	if strings.Contains(target, "://") {
		return "", false
	}
	b, ok := sqliter.ParseBanquet(target)
	if !ok {
		return "", false
	}
	if b.Dataset == "godeep.db" {
		b.Dataset = sqliterHome
		return b.String(), true
	}
	f, rel, err := openPath(ctx, env, b.Dataset)
	if err != nil {
		return "", false
	}
	st, err := fs.Stat(f, rel)
	return target, err == nil && !st.IsDir()
}
