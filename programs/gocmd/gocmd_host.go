//go:build !godeep

package gocmd

import (
	"context"
	"errors"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "go",
		Usage: "go [command] [arguments]: the go command, compiled into this kernel",
		Main: func(context.Context, *proc.Proc) error {
			return errors.New("the go command is compiled into the godeep kernel")
		},
	})
}
