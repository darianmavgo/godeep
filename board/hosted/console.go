//go:build !godeep

// Package hosted provides host-OS shims so the kernel runs as a normal process.
package hosted

import (
	"godeep/fs/hostdir"

	"bufio"
	"fmt"
	"godeep/kernel/entropy"
	"os"
	"os/signal"
	"strings"

	"godeep/kernel"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/net/hostnet"
	"godeep/pkg/gooutside"
)

// NewConsole returns the host terminal as a console. The terminal stays in
// cooked mode (it echoes and edits lines itself); SIGINT is delivered as ^C.
func NewConsole() kernel.Console { return NewConsoleWith(nil) }

// NewConsoleWith is like NewConsole, also merging bytes from extra (e.g. a
// hosted GUI window's keyboard) into Console.In.
func NewConsoleWith(extra <-chan byte) kernel.Console {
	in := make(chan byte, 256)
	stdin := make(chan byte)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)

	proc.Kthread("stdin", func() {
		r := bufio.NewReader(os.Stdin)
		for {
			b, err := r.ReadByte()
			if err != nil {
				close(stdin)
				return
			}
			stdin <- b
		}
	})
	// One driver goroutine owns `in`, merging keyboard bytes and signals.
	proc.Kthread("console", func() {
		for {
			select {
			case b, ok := <-stdin:
				if !ok {
					if extra == nil {
						close(in)
						return
					}
					stdin = nil
					continue
				}
				in <- b
			case b, ok := <-extra:
				if !ok {
					if stdin == nil {
						close(in)
						return
					}
					extra = nil
					continue
				}
				in <- b
			case <-sig:
				in <- tty.CtrlC
			}
		}
	})
	return kernel.Console{In: in, Out: os.Stdout, Echo: false}
}

// NewBoard returns the host as a board: the terminal is the console, and
// SIGTERM/SIGHUP (e.g. `kill <pid>`, closing the terminal) is a power-off
// request, so godeep shuts its processes down cleanly before exiting.
func NewBoard() kernel.Board { return newBoardWith(nil, nil, nil) }

func newBoardWith(extraKeys <-chan byte, extraDevs []dev.Node, extraShut <-chan struct{}) kernel.Board {
	entropy.HostOS()
	shut := make(chan struct{})
	term := make(chan os.Signal, 1)
	signal.Notify(term, shutdownSignals...)
	proc.Kthread("power", func() {
		select {
		case <-term:
		case <-extraShut:
		}
		close(shut)
	})
	devs := append(hciDevices(), extraDevs...)
	b := kernel.Board{Console: NewConsoleWith(extraKeys), Shutdown: shut, Net: hostnet.Net{}, PowerOff: func() { os.Exit(0) }, Devices: devs,
		GoOutsideAddr: goOutsideAddr(), HostWiFi: hostWiFi(), HostBluetooth: hostBluetooth()}
	// host: the directory godeep was started in (GODEEP_HOST_DIR: another),
	// for the dev station (docs/mac/DevStation.md)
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

// goOutsideAddr returns the UDP address for hosted godeep's GoOutside service.
// It defaults to loopback (127.0.0.1:5640) so unauthenticated hosts are not
// exposed to the LAN; set GOOUTSIDE_ADDR (e.g. a Tailscale IP) to override.
func goOutsideAddr() string {
	addr := strings.TrimSpace(os.Getenv("GOOUTSIDE_ADDR"))
	if addr == "" {
		return fmt.Sprintf("127.0.0.1:%d", gooutside.DefaultPort)
	}
	if !strings.Contains(addr, ":") {
		return fmt.Sprintf("%s:%d", addr, gooutside.DefaultPort)
	}
	return addr
}
