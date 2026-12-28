//go:build (linux || (darwin && !ios)) && !godeep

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

	"godeep/kernel"
	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/hostipc"
)

// spawnKthread runs the hostipc client's read loop as a kernel thread.
func spawnKthread(fn func(context.Context)) bool {
	proc.Kthread("test-ipc-client", func() { fn(context.Background()) })
	return true
}

func TestControlSocketSingleInstance(t *testing.T) {
	dir := shortTempDir(t)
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
	dir := shortTempDir(t)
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
	dir := shortTempDir(t)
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
	if ping.HostPid != int32(os.Getpid()) {
		t.Errorf("ping over the control socket: host_pid %d, want %d", ping.HostPid, os.Getpid())
	}

	_, data, _, err := c.OpenStream(ctx, "exec.run", &hostipc.ExecParams{Cmd: "echo over-the-socket"})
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
	dir := shortTempDir(t)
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

// shortTempDir is a fresh directory with a short path: macOS caps a socket
// path at 104 bytes, and t.TempDir() under /var/folders comes close to it.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "gd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestControlDirIsPrivate(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", shortTempDir(t))
	t.Setenv("TMPDIR", shortTempDir(t))
	dir, err := controlDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != runtimeBase() {
		t.Errorf("control dir %s is not under %s", dir, runtimeBase())
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("control dir mode %v, want 0700", fi.Mode().Perm())
	}
}
