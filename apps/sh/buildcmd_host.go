//go:build !godeep

package sh

import (
	"context"
	"os"
	"os/exec"

	"godeep/kernel/proc"
)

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

// buildKernel builds the Mac kernel with the host's go tool and returns the
// image's path.
func buildKernel(ctx context.Context, env Env, _ *proc.Proc) (string, error) {
	if err := runHostGo(ctx, env, "run", "./cmd/godeep", "godev", "image", "BOARD=applem1"); err != nil {
		return "", err
	}
	return "host:/bin/godeep-arm64/godeep-applem1.img", nil
}

// testSource runs go test with the host's go tool.
func testSource(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	return runHostGo(ctx, env, append([]string{"test"}, args...)...)
}
