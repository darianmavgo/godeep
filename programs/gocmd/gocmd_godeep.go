//go:build godeep

package gocmd

import (
	"context"
	"fmt"
	"os"
	"sync"

	"cmd/go/invoke"
	"runtime/godeep"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{
		Name:  "go",
		Usage: "go [command] [arguments]: the go command, compiled into this kernel",
		Main:  goMain,
	})
}

// One go command at a time: it keeps its flags and exit status in package
// globals, the way it does in a fresh process.
var mu sync.Mutex

type exitCode int

// goMain runs the go command's own main in this process. Its stdout and
// stderr come back to this proc. os.Exit comes back as a status instead of
// powering the machine off.
func goMain(ctx context.Context, p *proc.Proc) (err error) {
	mu.Lock()
	defer mu.Unlock()

	prevStdio := godeep.Stdio
	prevHook := os.ExitHook
	godeep.Stdio = func(fd int, b []byte) (int, error, bool) {
		if p.Stdout == nil {
			return len(b), nil, true
		}
		n, werr := p.Stdout.Write(b)
		return n, werr, true
	}
	os.ExitHook = func(code int) { panic(exitCode(code)) }
	defer func() {
		godeep.Stdio = prevStdio
		os.ExitHook = prevHook
	}()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if c, ok := r.(exitCode); ok {
			if c != 0 {
				err = fmt.Errorf("exit status %d", int(c))
			}
			return
		}
		panic(r)
	}()

	invoke.Main(append([]string{"go"}, p.Args...))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}
