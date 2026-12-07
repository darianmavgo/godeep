//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"godeep/assets/logo"
	"godeep/kernel"
	"godeep/kernel/proc"
	"godeep/pkg/hostipc"
)

// spawnKthread runs the hostipc client's read loop as a kernel thread.
func spawnKthread(fn func(context.Context)) bool {
	proc.Kthread("test-ipc-client", func() { fn(context.Background()) })
	return true
}

func TestControlSocketSingleInstance(t *testing.T) {
	dir := t.TempDir()
	ln, err := listenControlAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := listenControlAt(dir); !errors.Is(err, ErrDaemonRunning) {
		t.Fatalf("second listener: got %v, want ErrDaemonRunning", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %v, want 0600", fi.Mode().Perm())
	}
	ln.Close()
	if _, err := os.Stat(filepath.Join(dir, "control.sock")); !os.IsNotExist(err) {
		t.Errorf("socket left behind after Close: %v", err)
	}
	// The lock is free again.
	ln2, err := listenControlAt(dir)
	if err != nil {
		t.Fatalf("relisten after close: %v", err)
	}
	ln2.Close()
}

func TestControlSocketReplacesStaleSocket(t *testing.T) {
	dir := t.TempDir()
	// A crashed daemon leaves its socket but not its lock.
	stale, err := net.Listen("unix", filepath.Join(dir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()
	ln, err := listenControlAt(dir)
	if err != nil {
		t.Fatalf("listen over stale socket: %v", err)
	}
	ln.Close()
}

// The real kernel, booted with the control socket as its Control listener,
// answers a hostipc client over the socket.
func TestControlSocketServesKernel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	ln, err := listenControlAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	shut := make(chan struct{})
	booted := make(chan error, 1)
	proc.Kthread("test-boot", func() {
		booted <- kernel.Boot(ctx, kernel.Board{
			Info:     "test-control-socket",
			Console:  kernel.Console{In: make(chan byte), Out: io.Discard},
			Shutdown: shut,
			NoNet:    true,
			Control:  ln,
			UIHub:    hostipc.NewUIHub(),
			HostPID:  os.Getpid(),
		})
	})
	defer func() {
		close(shut)
		<-booted
	}()

	var conn net.Conn
	for range 100 {
		if conn, err = net.Dial("unix", filepath.Join(dir, "control.sock")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	c := hostipc.NewClient(conn, spawnKthread)
	defer c.Close()

	var ping hostipc.PingResult
	if err := c.Call(ctx, "daemon.ping", nil, &ping); err != nil {
		t.Fatal(err)
	}
	if ping.HostPID != os.Getpid() {
		t.Errorf("ping over the control socket: host_pid %d, want %d", ping.HostPID, os.Getpid())
	}

	_, data, _, err := c.OpenStream(ctx, "exec.run", hostipc.ExecParams{Cmd: "echo over-the-socket"})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for chunk := range data {
		out.Write(chunk)
		if strings.Contains(out.String(), "over-the-socket") {
			break
		}
	}
	if !strings.Contains(out.String(), "over-the-socket") {
		t.Errorf("exec.run output %q", out.String())
	}
}

func TestPeerUIDIsOurs(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c0, err := net.Dial("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer c0.Close()
	c, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid, err := peerUID(c)
	if err != nil || uid != os.Getuid() {
		t.Fatalf("peerUID = %d, %v; want %d", uid, err, os.Getuid())
	}
}

func TestTrayIconPixmaps(t *testing.T) {
	pix := iconPixmaps(logo.PNG192, 22, 64)
	if len(pix) != 2 {
		t.Fatalf("%d pixmaps, want 2", len(pix))
	}
	for _, p := range pix {
		if len(p.Data) != int(p.W*p.H*4) {
			t.Errorf("%dx%d pixmap has %d bytes", p.W, p.H, len(p.Data))
		}
	}
	if got := dbus.SignatureOf(pix).String(); got != "a(iiay)" {
		t.Errorf("IconPixmap signature %s, want a(iiay)", got)
	}
	if got := dbus.SignatureOf(sniToolTip{}).String(); got != "(sa(iiay)ss)" {
		t.Errorf("ToolTip signature %s, want (sa(iiay)ss)", got)
	}
}

func TestTrayMenuLayout(t *testing.T) {
	m := &dbusMenu{t: &systemTray{}}
	rev, root, derr := m.GetLayout(0, -1, nil)
	if derr != nil {
		t.Fatal(derr)
	}
	if rev == 0 || len(root.Children) != len(trayMenu) {
		t.Fatalf("revision %d, %d children; want >0, %d", rev, len(root.Children), len(trayMenu))
	}
	if got := dbus.SignatureOf(root).String(); got != "(ia{sv}av)" {
		t.Errorf("layout signature %s, want (ia{sv}av)", got)
	}
	first := root.Children[0].Value().(menuLayout)
	if first.Props["label"].Value() != "Open GoDeep" {
		t.Errorf("first item %v", first.Props)
	}
	quit := make(chan struct{})
	m.t.onQuit = func() { close(quit) }
	m.Event(6, "clicked", dbus.MakeVariant(""), 0)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Error("Quit GoDeep did not call onQuit")
	}
}
