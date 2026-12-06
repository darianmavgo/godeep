// Package gotable registers the gotable program (GoTable). The Gio window
// is the separate host program cmd/gotable, which is the only place
// that can call Gio. Inside the kernel, use the sqlite builtin.
package gotable

import (
	"context"
	"fmt"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "gotable",
		Usage: "gotable: Gio window is the host program cmd/gotable; in the kernel use sqlite",
		Main:  mainProc,
	})
}

func mainProc(_ context.Context, _ *proc.Proc) error {
	return fmt.Errorf("gotable: the Gio window is the host program cmd/gotable; in the kernel use sqlite")
}
