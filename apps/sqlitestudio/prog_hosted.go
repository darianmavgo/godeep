//go:build !godeep

package sqlitestudio

import (
	"context"
	"fmt"

	"godeep/apps/sqlitestudio/ui/app"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "sqlitestudio",
		Usage: "sqlitestudio [PATH]: local SQLite editor (Gio GUI)",
		Main:  mainProc,
	})
}

func mainProc(ctx context.Context, p *proc.Proc) error {
	var initialPath string
	if len(p.Args) > 0 {
		initialPath = p.Args[0]
	}

	errCh := make(chan error, 1)
	p.Go(func(_ context.Context) {
		errCh <- app.Run(initialPath)
	})

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("sqlitestudio: %w", err)
		}
		return nil
	}
}
