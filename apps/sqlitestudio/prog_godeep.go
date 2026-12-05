//go:build godeep

package sqlitestudio

import (
	"context"
	"fmt"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "sqlitestudio",
		Usage: "sqlitestudio [PATH]: local SQLite editor (Gio GUI on hosted)",
		Main:  mainProc,
	})
}

func mainProc(_ context.Context, _ *proc.Proc) error {
	return fmt.Errorf("sqlitestudio: Gio GUI requires hosted mode; use 'sqlite' on bare metal")
}
