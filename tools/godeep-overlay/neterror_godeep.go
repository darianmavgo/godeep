//go:build godeep

package neterror

import (
	"errors"
	"io"
	"io/fs"
)

// IsBadSocketError works around tailscale.com/net/neterror/neterror_wasm.go
// limiting its OS-neutral fallback to js/wasip1/wasm.
func IsBadSocketError(err error) bool {
	return false
}

// IsClosedPipeError reports whether err resulted from reading or writing to a
// closed or broken pipe.
func IsClosedPipeError(err error) bool {
	return errors.Is(err, fs.ErrClosed) ||
		errors.Is(err, io.ErrClosedPipe)
}
