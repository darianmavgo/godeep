//go:build !godeep && (linux || (darwin && !ios))

package focus

import (
	"context"
	"os"
	"os/exec"
)

// elevateHosts rewrites the hosts file with sudo -n (no password prompt).
// A password prompt would stall the shell, so a missing cached credential
// comes back as an error and the in-process block stands on its own.
func elevateHosts(ctx context.Context, path string, names []string) (bool, error) {
	if _, err := exec.LookPath("sudo"); err != nil {
		return false, os.ErrPermission
	}
	prev, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	next := RewriteHosts(string(prev), names)
	if string(prev) == next {
		return false, nil
	}
	f, err := os.CreateTemp("", "godeep-focus-hosts-")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(next); err != nil {
		f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	cmd := exec.CommandContext(ctx, "sudo", "-n", "cp", tmp, path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) == 0 {
			return false, err
		}
		return false, &sudoError{err: err, out: string(out)}
	}
	return true, nil
}

type sudoError struct {
	err error
	out string
}

func (e *sudoError) Error() string { return e.err.Error() + ": " + e.out }
func (e *sudoError) Unwrap() error { return e.err }
