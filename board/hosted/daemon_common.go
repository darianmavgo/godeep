//go:build (windows || linux || (darwin && !ios)) && !godeep

package hosted

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"

	"godeep/fs/hostdir"
	"godeep/kernel"
	"godeep/kernel/entropy"
	"godeep/kernel/proc"
	"godeep/net/hostnet"
	"github.com/darianmavgo/hostui/hostipc"
)

// daemonPower is the shutdown path of a background daemon: SIGTERM/SIGHUP or
// the tray's Quit both close Shutdown, once.
type daemonPower struct {
	shut chan struct{}
	once sync.Once
}

func newDaemonPower() *daemonPower {
	p := &daemonPower{shut: make(chan struct{})}
	term := make(chan os.Signal, 1)
	signal.Notify(term, shutdownSignals...)
	proc.Kthread("power", func() {
		select {
		case <-term:
			p.request()
		case <-p.shut:
		}
	})
	return p
}

func (p *daemonPower) request() { p.once.Do(func() { close(p.shut) }) }

// newDaemonBoard is the board of a background (tray) daemon: no terminal,
// the control listener ln serving the native UI, and hub for tray -> UI
// navigation. Shared by Windows (godeep.exe --tray), Linux and macOS
// (godeep --tray).
func newDaemonBoard(info string, ln net.Listener, hub *hostipc.UIHub, shut <-chan struct{}) kernel.Board {
	entropy.HostOS()
	// No host console; keep Console.In open so initd's fallback console shell
	// idles instead of seeing EOF and powering off.
	idleIn := make(chan byte)
	b := kernel.Board{
		Info:              info,
		Console:           kernel.Console{In: idleIn, Out: io.Discard, Echo: false},
		Shutdown:          shut,
		Net:               hostnet.Net{},
		Devices:           hciDevices(),
		GoOutsideAddr:     hostedGoOutsideAddr(),
		GoOutsideFallback: hostedGoOutsideIsDefault(),
		GoOutsideKeys:     hostedGoOutsideKeys(),
		HostWiFi:          hostWiFi(),
		HostBluetooth:     hostBluetooth(),
		Control:           ln,
		UIHub:             hub,
		HostPID:           os.Getpid(),
	}
	dir := os.Getenv("GODEEP_HOST_DIR")
	if dir == "" {
		dir, _ = os.Getwd()
	}
	b.Volumes = hostedExtraVolumes()
	if h, err := hostdir.Open(dir); err == nil {
		b.Volumes["host"] = h
	} else {
		fmt.Fprintf(os.Stderr, "godeep: no host: volume: %v\n", err)
	}
	return b
}

// openOrActivateUI asks a connected native UI to come forward (on page, if
// set). With no UI subscribed to ui.listen, it starts one.
func openOrActivateUI(hub *hostipc.UIHub, page string) {
	ev := &hostipc.UIEvent{Event: "activate", Page: page}
	if page != "" {
		ev.Event = "open_page"
	}
	if hub != nil && hub.Notify(ev) {
		return
	}
	cmd, err := uiCommand(page)
	if err != nil {
		fmt.Fprintln(os.Stderr, "godeep: open UI:", err)
		return
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "godeep: open UI:", err)
		return
	}
	// Reap it when it exits, so no zombie is left beside the daemon.
	proc.Kthread("ui-reaper", func() { _ = cmd.Wait() })
}

func uiArgs(page string) []string {
	if page == "" {
		return nil
	}
	return []string{"--page", page}
}
