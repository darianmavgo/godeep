package godev

import (
	"fmt"
	"os"
	"os/exec"
)

func init() {
	add("hooks", "install repo git hooks and the sqldiff SQLite diff/merge drivers (tools/githooks/install.sh; needs sqldiff + sqlite3 on PATH)", func(r *Run, _ []string) error {
		script := r.Path("tools/githooks/install.sh")
		cmd := exec.Command(script)
		cmd.Dir = r.root
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Env = os.Environ()
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("make hooks: %w", err)
		}
		return nil
	})
}
