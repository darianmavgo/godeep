//go:build linux && !godeep

package hosted

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func TestAdoptHostTerminalLeavesAPipeCooked(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	term := adoptHostTerminal(r, w)
	if term.echo || term.size != nil || term.resized != nil {
		t.Fatalf("a pipe was taken raw: %+v", term)
	}
	term.restore()
}

func TestAdoptHostTerminalRawInputCookedOutput(t *testing.T) {
	master, slave := openPty(t)
	defer master.Close()
	defer slave.Close()
	_ = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	before, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if before.Lflag&unix.ICANON == 0 {
		t.Fatal("pty slave started raw")
	}
	got := adoptHostTerminal(slave, slave)
	defer got.restore()
	if !got.echo || got.size == nil || got.resized == nil {
		t.Fatalf("pty not adopted: echo %v size %v resized %v", got.echo, got.size != nil, got.resized != nil)
	}
	cols, rows := got.size()
	if cols <= 0 || rows <= 0 {
		t.Fatalf("size %d x %d", cols, rows)
	}
	after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if after.Lflag&unix.ICANON != 0 || after.Lflag&unix.ECHO != 0 || after.Lflag&unix.ISIG != 0 {
		t.Fatalf("input still cooked: lflag %#x", after.Lflag)
	}
	if after.Oflag&unix.OPOST == 0 || after.Oflag&unix.ONLCR == 0 {
		t.Fatalf("output processing off: oflag %#x", after.Oflag)
	}
	got.restore()
	got.restore() // twice is the halt path and the return path
	restored, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Lflag&unix.ICANON == 0 {
		t.Fatal("restore left the terminal raw")
	}
	if !term.IsTerminal(int(slave.Fd())) {
		t.Fatal("slave stopped being a terminal")
	}
}

func openPty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	// x/sys only has Grantpt, Unlockpt and Ptsname on z/OS. Linux unlocks
	// the slave with TIOCSPTLCK and numbers it with TIOCGPTN.
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return m, s
}
