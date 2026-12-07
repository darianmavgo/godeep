//go:build windows && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"

	"golang.org/x/sys/windows"

	"godeep/fs/hostdir"
	"godeep/kernel"
	"godeep/kernel/entropy"
	"godeep/kernel/proc"
	"godeep/net/hostnet"
	"godeep/pkg/gooutside"
	"godeep/pkg/hostipc"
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
	shut := make(chan struct{})
	var shutOnce sync.Once
	requestShut := func() {
		shutOnce.Do(func() { close(shut) })
	}

	term := make(chan os.Signal, 1)
	signal.Notify(term, shutdownSignals...)
	proc.Kthread("power", func() {
		select {
		case <-term:
			requestShut()
		case <-shut:
		}
	})

	tray := startSystemTray(hub, requestShut)
	defer tray.Stop()

	entropy.HostOS()
	// Background daemon has no host stdin/stdout console; keep Console.In open
	// so initd's fallback console shell idles cleanly instead of seeing EOF.
	idleIn := make(chan byte)
	b := kernel.Board{
		Info:          "hosted/tray (Windows 11 background daemon)",
		Console:       kernel.Console{In: idleIn, Out: io.Discard, Echo: false},
		Shutdown:      shut,
		Net:           hostnet.Net{},
		Devices:       hciDevices(),
		GoOutsideAddr: fmt.Sprintf("127.0.0.1:%d", gooutside.DefaultPort),
		HostWiFi:      hostWiFi(),
		HostBluetooth: hostBluetooth(),
		Control:       ln,
		UIHub:         hub,
		HostPID:       os.Getpid(),
	}
	dir := os.Getenv("GODEEP_HOST_DIR")
	if dir == "" {
		dir, _ = os.Getwd()
	}
	b.Volumes = hostedExtraVolumes()
	if h, herr := hostdir.Open(dir); herr == nil {
		b.Volumes["host"] = h
	}
	return boot(ctx, b)
}
