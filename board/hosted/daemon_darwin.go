//go:build darwin && !ios && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"godeep/kernel"
	"github.com/darianmavgo/hostui/hostipc"
)

// uiBundleID is GoDeep.app's (mac-app/) bundle identifier: the native
// macOS window and the owner of godeep's menu bar icon.
const uiBundleID = "com.github.darianmavgo.godeep.ui"

// Run boots godeep on the host terminal. When no daemon owns this user's
// control socket, the terminal godeep takes it, so GoDeep.app can attach to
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

// RunTray boots godeep as the user's background daemon, serving hostipc on
// $TMPDIR/godeep/control.sock. On macOS the menu bar icon belongs to
// GoDeep.app, not to this process: an NSStatusItem needs AppKit on the main
// thread, which the cgo-free hosted build can't reach, and the app is the
// thing a Mac user expects to own an icon (docs/mac/TargetMacUI.md). The
// app starts this daemon when nothing answers on the socket, and its "Quit
// GoDeep" sends daemon.shutdown. If a daemon is already running it returns
// nil at once, as godeep.exe --tray does.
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
	b := newDaemonBoard("hosted/tray (macOS background daemon)", ln, hub, power.shut)
	return boot(ctx, b)
}

// uiCommand opens GoDeep.app: the bundle this binary sits in when it is
// GoDeep.app/Contents/Helpers/godeep, else the app Launch Services knows by
// its bundle id. A running app gets the page over ui.listen instead, so
// --args only matters for a fresh launch.
func uiCommand(page string) (*exec.Cmd, error) {
	args := []string{"-b", uiBundleID}
	if exe, err := os.Executable(); err == nil {
		if app := enclosingApp(exe); app != "" {
			args = []string{app}
		}
	}
	if extra := uiArgs(page); len(extra) > 0 {
		args = append(args, "--args")
		args = append(args, extra...)
	}
	cmd := exec.Command("/usr/bin/open", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, nil
}

// enclosingApp returns the .app directory exe is inside, or "".
func enclosingApp(exe string) string {
	for dir := filepath.Dir(exe); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
	}
	return ""
}
