//go:build !godeep

package netstack

// InstallStdNet is a no-op on hosted OSes, which use the host kernel's sockets.
func (st *Stack) InstallStdNet() {}

func (st *Stack) installStdNetLocked(Config) {}
