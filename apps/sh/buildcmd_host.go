//go:build !godeep

package sh

import (
	"context"
	"os"
	"os/exec"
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
