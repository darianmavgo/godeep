//go:build !godeep

// Package hosted provides host-OS shims so the kernel runs as a normal process.
package hosted

import (
	"godeep/fs/hostdir"

	"bufio"
	"crypto/ed25519"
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

// NewConsole returns the host terminal as a console. NewBoard puts a Linux
// terminal in raw mode first (term_linux.go) and passes echo true, so the
// line editor sees Tab, arrows and ^C and echoes them. A cooked terminal
// keeps those keys, and SIGINT still arrives here as ^C.
func NewConsole() kernel.Console { return NewConsoleWith(nil, false) }

// NewConsoleWith is like NewConsole, also merging bytes from extra (e.g. a
// hosted GUI window's keyboard) into Console.In. echo is set when the host
// terminal is raw and this process must echo what is typed.
func NewConsoleWith(extra <-chan byte, echo bool) kernel.Console {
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
	return kernel.Console{In: in, Out: os.Stdout, Echo: echo}
}

// NewBoard returns the host as a board: the terminal is the console, and
// SIGTERM/SIGHUP (e.g. `kill <pid>`, closing the terminal) is a power-off
// request, so godeep shuts its processes down cleanly before exiting.
// On Linux a terminal is taken raw for the shell's own line editor and
// given back in OnExit.
func NewBoard() kernel.Board {
	term := adoptHostTerminal(os.Stdin, os.Stdout)
	b := newBoardWith(nil, nil, nil, term.echo)
	if term.size != nil {
		b.Console.Size = term.size
		b.Console.Resized = term.resized
	}
	b.OnExit = term.restore
	return b
}

func newBoardWith(extraKeys <-chan byte, extraDevs []dev.Node, extraShut <-chan struct{}, echo bool) kernel.Board {
	entropy.HostOS()
	link, err := uiLink()
	if err != nil {
		fmt.Fprintln(os.Stderr, "godeep:", err)
		os.Exit(2)
	}
	if link != nil && extraKeys == nil {
		// Started by a UI, stdin is /dev/null: its EOF must not end the
		// console. The link decides when godeep stops.
		extraKeys = make(chan byte)
	}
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
	b := kernel.Board{Console: NewConsoleWith(extraKeys, echo), Shutdown: shut, UILink: link, Net: hostnet.Net{}, PowerOff: func() { os.Exit(0) }, Devices: devs,
		GoOutsideAddr: hostedGoOutsideAddr(), GoOutsideFallback: hostedGoOutsideIsDefault(), GoOutsideKeys: hostedGoOutsideKeys(), HostWiFi: hostWiFi(), HostBluetooth: hostBluetooth()}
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

// hostedGoOutsideAddr is where this process's GoOutside server listens.
// GODEEP_GOOUTSIDE_ADDR wins (it may be an ephemeral port, 127.0.0.1:0);
// otherwise GOOUTSIDE_ADDR via goOutsideAddr, which defaults to loopback.
// The kernel logs the bound address.
func hostedGoOutsideAddr() string {
	if v := os.Getenv("GODEEP_GOOUTSIDE_ADDR"); v != "" {
		return v
	}
	return goOutsideAddr()
}

func hostedGoOutsideIsDefault() bool {
	return os.Getenv("GODEEP_GOOUTSIDE_ADDR") == "" && strings.TrimSpace(os.Getenv("GOOUTSIDE_ADDR")) == ""
}

// hostedGoOutsideKeys reads GODEEP_GOOUTSIDE_KEYS, an OpenSSH authorized_keys
// file. Empty means no mTLS. A non-loopback listen then refuses to start.
func hostedGoOutsideKeys() []ed25519.PublicKey {
	p := os.Getenv("GODEEP_GOOUTSIDE_KEYS")
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gooutside: read GODEEP_GOOUTSIDE_KEYS %s: %v\n", p, err)
		return nil
	}
	keys, err := gooutside.ParseSSHAuthorizedKeys(b)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gooutside: parse GODEEP_GOOUTSIDE_KEYS: %v\n", err)
		return nil
	}
	if len(keys) == 0 {
		fmt.Fprintf(os.Stderr, "gooutside: GODEEP_GOOUTSIDE_KEYS %s: no ed25519 keys\n", p)
	}
	return keys
}
