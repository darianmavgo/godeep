//go:build linux && !godeep

package hosted

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// ErrDaemonRunning means another godeep already owns this user's control
// socket (it holds the daemon lock).
var ErrDaemonRunning = errors.New("godeep: a daemon is already running for this user")

// controlDir is the per-user directory holding the control socket and the
// daemon lock: $XDG_RUNTIME_DIR/godeep, else /tmp/godeep-<uid>. It is
// created 0700, so only this user can reach the socket inside it.
func controlDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	var dir string
	if base != "" {
		dir = filepath.Join(base, "godeep")
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("godeep-%d", os.Getuid()))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// MkdirAll leaves an existing directory's mode alone; a directory in
	// /tmp could have been made by someone else.
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("godeep: %s is not a directory owned by uid %d", dir, os.Getuid())
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// ControlSocketPath is the per-user Unix socket shared by the godeep daemon
// and the native UI (godeep-ui), the Linux counterpart of Windows'
// \\.\pipe\godeep-<UserSID>.
func ControlSocketPath() (string, error) {
	dir, err := controlDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "control.sock"), nil
}

// ListenControlSocket makes this process the user's godeep daemon: it takes
// the daemon lock (ErrDaemonRunning if another process holds it), replaces
// any stale socket, and listens on ControlSocketPath. Only connections from
// this user's uid are accepted. Closing the listener releases the lock and
// removes the socket.
func ListenControlSocket() (net.Listener, error) {
	dir, err := controlDir()
	if err != nil {
		return nil, err
	}
	return listenControlAt(dir)
}

func listenControlAt(dir string) (net.Listener, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_RDWR|os.O_CREATE|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrDaemonRunning
		}
		return nil, fmt.Errorf("godeep: lock %s: %w", lock.Name(), err)
	}
	path := filepath.Join(dir, "control.sock")
	// Holding the lock means no live daemon owns a socket here: whatever is
	// left is from one that crashed.
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		lock.Close()
		return nil, err
	}
	ul := ln.(*net.UnixListener)
	ul.SetUnlinkOnClose(true)
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		lock.Close()
		return nil, err
	}
	return &controlListener{UnixListener: ul, lock: lock, uid: os.Getuid()}, nil
}

// controlListener accepts only peers running as uid. The 0700 directory
// already keeps others out; this is the second lock on the door, since the
// socket lets a client run commands and write host: files.
type controlListener struct {
	*net.UnixListener
	lock *os.File
	uid  int
}

func (l *controlListener) Accept() (net.Conn, error) {
	for {
		c, err := l.UnixListener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(c)
		if err == nil && uid == l.uid {
			return c, nil
		}
		fmt.Fprintf(os.Stderr, "godeep: control socket: refused peer uid %d (%v)\n", uid, err)
		c.Close()
	}
}

func (l *controlListener) Close() error {
	err := l.UnixListener.Close()
	l.lock.Close() // releases the flock
	return err
}

func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil {
			credErr = e
			return
		}
		uid = int(cred.Uid)
	})
	if err != nil {
		return -1, err
	}
	return uid, credErr
}

// DialControlSocket connects to the running user's godeep daemon.
func DialControlSocket(ctx context.Context) (net.Conn, error) {
	path, err := ControlSocketPath()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}
