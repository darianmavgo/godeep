//go:build !unix && !godeep

package hosted

import (
	"errors"
	"io"
	"os"
)

// uiLink: the UI link is an inherited AF_UNIX socketpair, which only the
// Unix hosts have here (docs/os/UILink.md).
func uiLink() (io.ReadWriteCloser, error) {
	if os.Getenv("GODEEP_UI_FD") != "" {
		return nil, errors.New("GODEEP_UI_FD: no UI link on this host OS yet")
	}
	return nil, nil
}
