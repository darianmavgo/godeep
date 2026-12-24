// Package sqliter is `godeep sqliter FILE.db` on a host: Sqliter's window
// without godeep's desktop around it, on a file of the host.
package sqliter

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"

	"godeep/apps/sqliter"
	"godeep/apps/sqliter/sqlitergio"
	"godeep/pkg/panel"
)

func Main() {
	target := strings.Join(os.Args[1:], " ")
	if b, ok := sqliter.ParseBanquet(target); ok {
		if abs, err := filepath.Abs(b.Dataset); err == nil {
			b.Dataset = filepath.ToSlash(abs)
			target = b.String()
		}
	}
	go func() {
		if err := run(target); err != nil {
			fmt.Fprintln(os.Stderr, "sqliter:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func source(_ context.Context, path string, mode sqliter.Mode) (*sqliter.DB, error) {
	return sqliter.OnHost(path, mode)
}

func run(target string) error {
	win := new(app.Window)
	win.Option(app.Title("Sqliter"), app.Size(1100, 720))
	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	// The colors of godeep's default style, kernel/wm/styles/godeep.gss.
	th := panel.Theme(rgb(0x2b, 0x2d, 0x31), rgb(0xe8, 0xea, 0xed), rgb(0x00, 0xbc, 0xd7), nil, nil)
	w := sqlitergio.New(th, sqlitergio.Options{
		Open: func(ctx context.Context, target string) (*sqliter.Grid, error) {
			return sqliter.Open(ctx, target, source)
		},
		Run: func(ctx context.Context, file, sql string, mode sqliter.Mode) (*sqliter.Grid, error) {
			return sqliter.Run(ctx, file, sql, mode, source)
		},
		New:   func(ctx context.Context, file string) error { return sqliter.New(ctx, file, source) },
		Go:    func(_ string, fn func()) { go fn() },
		Close: func() { win.Perform(system.ActionClose) },
	}, target)
	defer w.Closed()
	go func() {
		for range w.Wake() {
			win.Invalidate()
		}
	}()
	var ops op.Ops
	for {
		switch e := win.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			w.Frame(app.NewContext(&ops, e))
			e.Frame(&ops)
		}
	}
}
