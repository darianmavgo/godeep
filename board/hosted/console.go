//go:build !godeep

// Package hosted provides host-OS shims so the kernel runs as a normal process.
package hosted

import (
	"bufio"
	"fmt"
	"godeep/kernel/entropy"
	"os"
	"os/signal"

	"godeep/kernel"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/net/hostnet"
	"godeep/pkg/qlink"
)

// NewConsole returns the host terminal as a console. The terminal stays in
// cooked mode (it echoes and edits lines itself); SIGINT is delivered as ^C.
func NewConsole() kernel.Console {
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
					close(in)
					return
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
func NewBoard() kernel.Board {
	entropy.HostOS()
	shut := make(chan struct{})
	term := make(chan os.Signal, 1)
	signal.Notify(term, shutdownSignals...)
	proc.Kthread("power", func() {
		<-term
		close(shut)
	})
	b := kernel.Board{Console: NewConsole(), Shutdown: shut, Net: hostnet.Net{}, PowerOff: func() { os.Exit(0) }, Devices: hciDevices(),
		QlinkAddr: fmt.Sprintf("127.0.0.1:%d", qlink.DefaultPort)}
	// host: the directory godeep was started in (GODEEP_HOST_DIR: another),
	// for the dev station (docs/mac/DevStation.md)
	dir := os.Getenv("GODEEP_HOST_DIR")
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if h, err := OpenHostDir(dir); err == nil {
		b.Volumes = map[string]vfs.Volume{"host": h}
	} else {
		fmt.Fprintf(os.Stderr, "godeep: no host: volume: %v\n", err)
	}
	return b
}
