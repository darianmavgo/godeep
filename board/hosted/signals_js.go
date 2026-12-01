//go:build !godeep && js

package hosted

import (
	"os"
	"syscall"
)

// shutdownSignals: js/wasm has no SIGHUP.
var shutdownSignals = []os.Signal{syscall.SIGTERM}
