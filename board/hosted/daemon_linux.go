//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"godeep/kernel"
	"github.com/darianmavgo/hostui/hostipc"
)

// Run boots godeep on the host terminal. When no daemon owns this user's
// control socket, the terminal godeep takes it, so godeep-ui can attach to
// it as it does to `godeep --tray`.
func Run(ctx context.Context, _ bool, boot func(context.Context, kernel.Board) error) error {
	b := NewBoard()
	b.HostPID = os.Getpid()
	b.UIHub = hostipc.NewUIHub()
	ln, err := ListenControlSocket()
	switch {
	case err == nil:
		defer ln.Close()
		b.Control = ln
	case errors.Is(err, ErrDaemonRunning):
		// A tray daemon is the UI's engine; this one is just a terminal.
	default:
		fmt.Fprintln(os.Stderr, "godeep: control socket:", err)
	}
	return boot(ctx, b)
}

// RunTray boots godeep as the user's background daemon: an icon in the
// desktop's tray (StatusNotifierItem) and the hostipc control socket
// ($XDG_RUNTIME_DIR/godeep/control.sock) for the native UI. If a daemon is
// already running it returns nil at once, as godeep.exe --tray does.
func RunTray(ctx context.Context, boot func(context.Context, kernel.Board) error) error {
	ln, err := ListenControlSocket()
	if errors.Is(err, ErrDaemonRunning) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("listen control socket: %w", err)
	}
	defer ln.Close()

	hub := hostipc.NewUIHub()
	power := newDaemonPower()
	tray := startSystemTray(hub, power.request)
	defer tray.Stop()

	b := newDaemonBoard("hosted/tray (Linux background daemon)", ln, hub, power.shut)
	return boot(ctx, b)
}

// uiCommand starts godeep-ui: from beside this binary when it is there (a
// build tree or /usr/bin), else from $PATH. It gets its own session, so a
// signal to the daemon's process group doesn't take the window with it.
func uiCommand(page string) (*exec.Cmd, error) {
	ui := ""
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "godeep-ui")
		if _, err := os.Stat(cand); err == nil {
			ui = cand
		}
	}
	if ui == "" {
		p, err := exec.LookPath("godeep-ui")
		if err != nil {
			return nil, fmt.Errorf("godeep-ui not found beside %s or in $PATH", os.Args[0])
		}
		ui = p
	}
	cmd := exec.Command(ui, uiArgs(page)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, nil
}
