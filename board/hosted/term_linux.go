//go:build linux && !godeep

package hosted

import (
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"godeep/kernel/proc"
)

// hostTerm is how the Linux console is handed to the kernel. A real
// terminal is raw on input (Tab, arrows and ^C reach the line editor) and
// still cooks output, so a plain \n starts a new line. restore gives the
// terminal back; it is safe to call more than once.
type hostTerm struct {
	echo    bool
	size    func() (int, int)
	resized <-chan [2]int
	restore func()
}

func adoptHostTerminal(in, out *os.File) hostTerm {
	none := hostTerm{restore: func() {}}
	if in == nil || out == nil {
		return none
	}
	fd := int(in.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(out.Fd())) {
		return none
	}
	state, err := term.GetState(fd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "godeep: terminal:", err)
		return none
	}
	if _, err := term.MakeRaw(fd); err != nil {
		fmt.Fprintln(os.Stderr, "godeep: terminal:", err)
		return none
	}
	// MakeRaw turns output processing off, so \n would not return the
	// cursor. Put that back; input stays raw.
	if tio, err := unix.IoctlGetTermios(fd, unix.TCGETS); err == nil {
		tio.Oflag |= unix.OPOST | unix.ONLCR
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, tio)
	}
	// Save the host shell's title, then name the window. Restored on the way out.
	_, _ = out.Write([]byte("\033[22;0t\033]0;godeep\a"))

	cols, rows := 0, 0
	if c, r, err := term.GetSize(fd); err == nil {
		cols, rows = c, r
	}
	var cur atomic.Int64
	cur.Store(int64(uint64(uint32(cols))<<32 | uint64(uint32(rows))))
	ch := make(chan [2]int, 1)
	sig := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(sig, unix.SIGWINCH)
	proc.Kthread("winsize", func() {
		for {
			select {
			case <-done:
				return
			case <-sig:
				c, r, err := term.GetSize(fd)
				if err != nil || c <= 0 || r <= 0 {
					continue
				}
				cur.Store(int64(uint64(uint32(c))<<32 | uint64(uint32(r))))
				select {
				case ch <- [2]int{c, r}:
				default:
					select {
					case <-ch:
					default:
					}
					select {
					case ch <- [2]int{c, r}:
					default:
					}
				}
			}
		}
	})
	var once sync.Once
	return hostTerm{
		echo: true,
		size: func() (int, int) {
			v := uint64(cur.Load())
			return int(v >> 32), int(uint32(v))
		},
		resized: ch,
		restore: func() {
			once.Do(func() {
				close(done)
				signal.Stop(sig)
				_, _ = out.Write([]byte("\033[23;0t"))
				_ = term.Restore(fd, state)
			})
		},
	}
}
