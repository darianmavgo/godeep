//go:build darwin && !ios && !godeep

package hosted

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// runtimeBase is where the per-user control directory goes on macOS: the
// user's private $TMPDIR (/var/folders/…/T, mode 0700, the same one
// NSTemporaryDirectory() returns to GoDeep.app). It is short enough that
// the socket path stays under sun_path's 104 bytes.
func runtimeBase() string { return os.Getenv("TMPDIR") }

// peerUID is the uid of the process on the other end of c (LOCAL_PEERCRED,
// what getpeereid(3) reads).
func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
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
