//go:build windows && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"

	"godeep/apps/cliphist"
	"godeep/fs/hostdir"
	"godeep/kernel"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
	"godeep/pkg/winshell"
	"github.com/darianmavgo/hostui/hostipc"
)

// Run boots godeep on Windows on the terminal console (and attaches the
// Named Pipe control listener if no background daemon already owns it).
func Run(ctx context.Context, _ bool, boot func(context.Context, kernel.Board) error) error {
	b := NewBoard()
	b.Info = "hosted (Windows 11)"
	b.HostPID = os.Getpid()
	b.UIHub = hostipc.NewUIHub()
	if ln, err := ListenControlPipe(); err == nil {
		defer ln.Close()
		b.Control = ln
	}
	return boot(ctx, b)
}

// RunTray boots godeep as a persistent background Windows System Tray daemon
// listening on `\\.\pipe\godeep-<UserSID>` with single-instance mutex protection.
func RunTray(ctx context.Context, boot func(context.Context, kernel.Board) error) error {
	// Detach from any inherited console window so godeep.exe --tray runs purely in the background.
	procFreeConsole.Call()

	mutexName, _ := windows.UTF16PtrFromString(`Local\GoDeepDaemon`)
	hMutex, err := windows.CreateMutex(nil, false, mutexName)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			if hMutex != 0 {
				windows.CloseHandle(hMutex)
			}
			// Daemon is already running in the system tray; nothing more to do.
			return nil
		}
		return fmt.Errorf("create daemon mutex: %w", err)
	}
	defer windows.CloseHandle(hMutex)

	ln, err := ListenControlPipe()
	if err != nil {
		return fmt.Errorf("listen control pipe: %w", err)
	}
	defer ln.Close()

	hub := hostipc.NewUIHub()
	power := newDaemonPower()
	tray := startSystemTray(hub, power.request)
	defer tray.Stop()

	b := newDaemonBoard("hosted/tray (Windows 11 background daemon)", ln, hub, power.shut)
	b.Notify = tray.Notify
	var dataVol vfs.Volume
	if b.Volumes != nil {
		dataVol = b.Volumes["GODEEPDATA"]
	}
	if dataVol == nil {
		if h, err := hostdir.OpenUserData(); err == nil {
			dataVol = h
		}
	}
	if dataVol != nil {
		st := settings.Open(dataVol)
		mgr := winshell.Default()
		mgr.AttachStore(ctx, st)
		clipStore := cliphist.NewStore(st)
		_ = clipStore.Load(ctx)
		mgr.SetCallbacks(
			func(action string) {
				if !hub.Notify(&hostipc.UIEvent{Event: action}) {
					// If GoDeepUI.exe is not open yet, start it and send the surface event once connected.
					tray.openOrActivateUI("winshell")
				}
			},
			func(text string) {
				_, _ = clipStore.Add(context.Background(), text)
			},
		)
		_ = mgr.StartHostHooks(ctx)
		defer func() {
			mgr.StopHostHooks()
			_ = mgr.RestoreDesktopShell(context.Background())
		}()
	}
	proc.Kthread("win-startup-scripts", func() {
		runWindowsStartupScripts(ctx, dataVol)
	})

	return boot(ctx, b)
}
