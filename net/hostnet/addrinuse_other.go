//go:build !unix && !windows

package hostnet

func isAddrInUse(error) bool {
	return false
}
