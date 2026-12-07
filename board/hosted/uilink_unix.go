//go:build unix && !godeep

package hosted

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
)

// uiLinkEnv names the inherited descriptor of the native UI's link
// (godeep-hosted -ui-fd N sets it). docs/os/UILink.md.
const uiLinkEnv = "GODEEP_UI_FD"

// uiLink returns the UI's link: the inherited end of an AF_UNIX
// socketpair. nil if none was given. A descriptor that is not a Unix
// socket is refused, so a mistyped fd can't turn a file or a terminal
// into the link.
func uiLink() (io.ReadWriteCloser, error) {
	v := os.Getenv(uiLinkEnv)
	if v == "" {
		return nil, nil
	}
	os.Unsetenv(uiLinkEnv) // only this process holds the link
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("%s=%q: want a descriptor number >= 3", uiLinkEnv, v)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		return nil, fmt.Errorf("ui link fd %d: %w", fd, err)
	}
	if _, ok := sa.(*syscall.SockaddrUnix); !ok {
		return nil, fmt.Errorf("ui link fd %d is not a Unix-domain socket", fd)
	}
	syscall.CloseOnExec(fd)
	// Non-blocking makes the file pollable, so closing it wakes a blocked
	// Read: that is how the kernel stops the link.
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("ui link fd %d: %w", fd, err)
	}
	return os.NewFile(uintptr(fd), "uilink"), nil
}
