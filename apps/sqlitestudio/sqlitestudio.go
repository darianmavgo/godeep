// Package sqlitestudio registers the sqlitestudio program. The Gio window
// is the separate host program cmd/sqlitestudio, which is the only place
// that can call Gio. Inside the kernel, use the sqlite builtin.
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
		Usage: "sqlitestudio: Gio window is the host program cmd/sqlitestudio; in the kernel use sqlite",
		Main:  mainProc,
	})
}

func mainProc(_ context.Context, _ *proc.Proc) error {
	return fmt.Errorf("sqlitestudio: the Gio window is the host program cmd/sqlitestudio; in the kernel use sqlite")
}
