//go:build !(unix || windows)

package sysfs

import (
	"syscall"

	"github.com/tetratelabs/wazero/experimental/sys"
)

// unlink removes a file, and says EISDIR for a directory: a WebAssembly
// program's os.RemoveAll tries this first and goes into the directory on
// that error only. os.Remove, which this replaces, says ENOTEMPTY.
func unlink(name string) sys.Errno {
	return sys.UnwrapOSError(syscall.Unlink(name))
}
