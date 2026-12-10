package sh

import (
	"context"
	"errors"

	"godeep/kernel/proc"
)

// build is one command on every target (skill one-app): it needs the host's
// go tool, so on bare metal it says so (runHostGo in buildcmd_godeep.go).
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
