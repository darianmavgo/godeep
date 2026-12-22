package godev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func init() {
	add("hooks", "install repo git hooks and the sqldiff SQLite diff/merge drivers (tools/githooks/install.sh; needs sqldiff + sqlite3 on PATH)", func(r *Run, _ []string) error {
		script := r.Path("tools/githooks/install.sh")
		cmd := hooksInstallCmd(script)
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

// hooksInstallCmd runs install.sh, via Git Bash on Windows (CreateProcess
// cannot execute a .sh shebang).
func hooksInstallCmd(script string) *exec.Cmd {
	if runtime.GOOS != "windows" {
		return exec.Command(script)
	}
	bash := findGitBash()
	return exec.Command(bash, filepath.ToSlash(script))
}

// findGitBash returns a bash that can run repo .sh scripts on Windows.
// Skips the WindowsApps WSL stub, which fails when no distro is installed.
func findGitBash() string {
	candidates := []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
	}
	if p, err := exec.LookPath("bash"); err == nil {
		lower := strings.ToLower(p)
		if !strings.Contains(lower, "windowsapps") {
			return p
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return "bash"
}
