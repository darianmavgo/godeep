//go:build !godeep

package sh

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"godeep/kernel/proc"
)

func init() {
	builtins["build"] = builtin{
		"build image | build push: build the Mac kernel with the host go (BOARD=applem1). push also sends it and reboots the peer",
		buildCmd,
	}
}

func buildCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) != 1 || (args[0] != "image" && args[0] != "push") {
		return errors.New("usage: build image | build push")
	}
	if err := runHostGo(ctx, env, "run", "./cmd/godev", "image", "BOARD=applem1"); err != nil {
		return err
	}
	if args[0] == "push" {
		return targetCmd(ctx, env, p, []string{"push", "-reboot"})
	}
	return nil
}

// runHostGo runs the host go tool in the directory godeep-hosted was started
// in (GODEEP_HOST_DIR, else the process working directory). The context
// cancels the process.
func runHostGo(ctx context.Context, env Env, args ...string) error {
	dir := os.Getenv("GODEEP_HOST_DIR")
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Stdout = env.out()
	cmd.Stderr = env.out()
	return cmd.Run()
}
