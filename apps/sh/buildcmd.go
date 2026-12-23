package sh

import (
	"context"
	"errors"

	"godeep/kernel/proc"
)

// build is one command on every target (skill one-app). Hosted, the host's
// go tool builds the checkout; on bare metal the go command in this kernel
// builds the source tree on GODEEPDATA (buildcmd_godeep.go).
func init() {
	builtins["build"] = builtin{
		"build image | install | push | test PACKAGE...: build the Mac kernel (BOARD=applem1). install also puts it in the other boot slot of this machine; push sends it to the peer and reboots that; test runs go test. In a checkout it builds that",
		buildCmd,
	}
}

func buildCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if len(args) > 1 && args[0] == "test" {
		return testSource(ctx, env, p, args[1:])
	}
	if len(args) != 1 || (args[0] != "image" && args[0] != "install" && args[0] != "push") {
		return errors.New("usage: build image | build install | build push | build test PACKAGE...")
	}
	img, err := buildKernel(ctx, env, p)
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return slotInstallCmd(ctx, env, img)
	case "push":
		return targetCmd(ctx, env, p, []string{"push", "-reboot", img})
	}
	return nil
}
