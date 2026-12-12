//go:build !windows && !godeep

package gooutside

import (
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

func reuseSocketControl(_, _ string, c syscall.RawConn) error {
	var sockErr error
	if err := c.Control(func(fd uintptr) {
		// SO_REUSEADDR lets two peers on one machine bind DiscoveryPort.
		// SO_REUSEPORT must stay off: Linux then delivers each datagram to
		// only one of the sockets, so one peer never sees the other.
		sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
		// macOS and the BSDs are the other way round: a second bind of the
		// port fails with SO_REUSEADDR alone, and with SO_REUSEPORT every
		// socket gets a copy of each multicast and broadcast datagram.
		if sockErr == nil && runtime.GOOS != "linux" {
			sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		}
		_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1)
	}); err != nil {
		return err
	}
	return sockErr
}
