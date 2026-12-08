//go:build (darwin || linux || ios) && !godeep

package hosted

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// ConnectFD opens a fresh AF_UNIX SOCK_STREAM socketpair, hands one end to
// the embedded kernel's hostipc service, and returns the caller's descriptor
// (intended for Swift's HostIPCClient.attach(fd:)).
func (e *Embedded) ConnectFD() (int, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	_ = setNoSigPipe(fds[0])
	_ = setNoSigPipe(fds[1])

	f := os.NewFile(uintptr(fds[0]), "godeep-ipc-srv")
	conn, err := net.FileConn(f)
	// net.FileConn duplicates fds[0], so close the wrapper immediately.
	_ = f.Close()
	if err != nil {
		_ = unix.Close(fds[1])
		return -1, err
	}
	if err := e.AcceptConn(conn); err != nil {
		_ = conn.Close()
		_ = unix.Close(fds[1])
		return -1, err
	}
	return fds[1], nil
}
