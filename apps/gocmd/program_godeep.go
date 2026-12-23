//go:build godeep

package gocmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"github.com/tetratelabs/wazero/sys"

	"godeep/apps/wasm"
	"godeep/kernel/proc"
)

// testMemory caps a program's memory when its process has no limit: a
// runaway test then fails instead of taking the machine's memory.
const testMemory = 1 << 30

// programRunner runs what the go command built, a test binary or go run's
// program, as WebAssembly (GOOS=wasip1): each is a child Proc of the go
// command, so ps shows it, kill stops it, and its memory has a limit. It
// sees the go command's files, as a program go starts elsewhere would.
func programRunner(p *proc.Proc) func(ctx context.Context, dir string, env, args []string, in io.Reader, out io.Writer) error {
	return func(ctx context.Context, dir string, env, args []string, in io.Reader, out io.Writer) error {
		module, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		if len(module) < 4 || string(module[:4]) != "\x00asm" {
			return fmt.Errorf("%s: godeep runs programs built with GOOS=wasip1 GOARCH=wasm", args[0])
		}
		if dir == "" {
			if dir, err = os.Getwd(); err != nil {
				return err
			}
		}
		env = append(env[:len(env):len(env)], "PWD="+dir)
		child := p.Spawn(proc.Spec{Name: path.Base(args[0]), Args: args[1:], Dir: dir, Env: env, Stdin: in, Stdout: out,
			Main: func(ctx context.Context, tp *proc.Proc) error {
				mem := tp.Limits.Memory
				if mem == 0 {
					mem = testMemory
				}
				err := wasm.Run(ctx, module, wasm.Config{
					Name: tp.Name, Args: tp.Args, Env: tp.Env, Stdin: tp.Stdin, Stdout: tp.Stdout,
					MemoryBytes: mem, Files: true, Compiler: os.Getenv("GODEEP_WASM") == "compiler",
				})
				var exit *sys.ExitError
				if errors.As(err, &exit) && ctx.Err() == nil {
					return fmt.Errorf("exit status %d", exit.ExitCode())
				}
				return err
			}})
		stop := context.AfterFunc(ctx, child.Kill)
		defer stop()
		return child.Wait(context.Background())
	}
}
