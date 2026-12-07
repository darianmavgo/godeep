//go:build linux && !godeep

package hosted

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// runtimeBase is where the per-user control directory goes on Linux.
func runtimeBase() string { return os.Getenv("XDG_RUNTIME_DIR") }

// peerUID is the uid of the process on the other end of c (SO_PEERCRED).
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
